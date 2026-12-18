package aiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/extract"
	"deepwrite/api/internal/infra/queue"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/search"
	"deepwrite/api/internal/service/writing"
)

// maxIngestFileBytes is a hard safety cap on the bytes read from storage for a
// single source (the upload limit already bounds what can be stored).
const maxIngestFileBytes = 64 << 20

// ingestError carries a user-readable failure message plus the internal cause.
type ingestError struct {
	user string
	err  error
}

func (e *ingestError) Error() string {
	if e.err != nil {
		return e.user + ": " + e.err.Error()
	}
	return e.user
}

func (e *ingestError) Unwrap() error { return e.err }

func ingestUserError(msg string, err error) error { return &ingestError{user: msg, err: err} }

// handleIngestJob is the queue handler: it runs the ingestion pipeline for one
// source. See ingestSource for the state machine.
func (m *Module) handleIngestJob(ctx context.Context, job queue.Job) error {
	if job.Type != queue.JobIngestSource {
		return nil
	}
	return m.ingestSource(ctx, job)
}

// ingestSource runs the full pipeline for one pending source:
//
//	pending -> processing -> extract -> chunk -> embed -> replace chunks -> ready
//
// Failures mark the source failed with a user-readable error and finish the
// ingest run failed without usage; embedding failures are metered only on
// success. A shutdown cancellation leaves the source processing so Start's
// recovery resets and retries it. Duplicate jobs are serialized per source and
// skipped once the source is no longer pending.
func (m *Module) ingestSource(ctx context.Context, job queue.Job) error {
	unlock := m.ingestLocks.Lock(job.SourceID)
	defer unlock()

	src, err := m.store.GetSource(ctx, job.SpaceID, job.SourceID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if src.KBID != job.KBID {
		return nil
	}
	// Only pending work is processed. ready/failed sources are skipped, and a
	// source that somehow went back to processing (a duplicate job while the
	// first is still running) is left to the job that owns it.
	if src.Status != domain.SourcePending {
		return nil
	}
	src.Status = domain.SourceProcessing
	src.Error = ""
	src.UpdatedAt = nowUTC()
	if err := m.store.UpdateSource(ctx, src); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}

	t0 := time.Now()
	runID := uuid.NewString()
	run := &domain.Run{
		ID:            runID,
		SpaceID:       src.SpaceID,
		UserID:        "", // ingestion is system-triggered; source has no creator
		Kind:          domain.RunKindIngest,
		Status:        domain.RunRunning,
		Provider:      m.embed.Name(),
		Model:         m.embed.Model(),
		TraceID:       runID,
		InputSnapshot: sourceSnapshot(src),
		CreatedAt:     t0,
	}
	runCreated := true
	if cerr := m.store.CreateRun(ctx, run); cerr != nil {
		if ctx.Err() != nil {
			// Shutdown before the run was persisted: leave the source for recovery.
			return ctx.Err()
		}
		m.logger.Warn("ingest: cannot create run", "source_id", src.ID, "error", cerr)
		runCreated = false
	}

	trace := make([]domain.TraceSpan, 0, 4)
	span := func(name string, start time.Time, attrs map[string]any) domain.TraceSpan {
		return domain.TraceSpan{
			Name:          name,
			StartOffsetMS: start.Sub(t0).Milliseconds(),
			DurationMS:    time.Since(start).Milliseconds(),
			Attributes:    attrs,
		}
	}

	// fail finalizes a failed (or, when the worker context was cancelled, a
	// cancelled) run. Source failures are marked unless a retry was requested
	// while processing, in which case the source stays pending for the queued
	// retry job. All finalization uses a detached context.
	fail := func(msg string, cause error) error {
		now := time.Now().UTC()
		status := domain.RunFailed
		if ctx.Err() != nil {
			status = domain.RunCancelled
			msg = "处理已取消"
		}
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if runCreated {
			run.Status = status
			run.Error = msg
			run.PromptTokens = 0
			run.CompletionTokens = 0
			run.TotalTokens = 0
			run.CostMicros = 0
			run.LatencyMS = time.Since(t0).Milliseconds()
			run.Trace = trace
			run.OutputSnapshot = mustJSON(map[string]any{"status": status, "error": msg})
			run.FinishedAt = &now
			if ferr := m.store.FinishRun(fctx, run); ferr != nil {
				m.logger.Warn("ingest: cannot finish run", "run_id", run.ID, "error", ferr)
			}
		}
		// Mark the source failed only after its ingest run is finalized, so
		// observers that see SourceFailed can rely on the run already being
		// terminal (and tests are not racing the run persistence).
		if status == domain.RunFailed {
			if cur, gerr := m.store.GetSource(fctx, src.SpaceID, src.ID); gerr == nil {
				if cur.Status != domain.SourcePending { // pending => retry requested
					cur.Status = domain.SourceFailed
					cur.Error = msg
					cur.UpdatedAt = now
					if uerr := m.store.UpdateSource(fctx, cur); uerr != nil {
						m.logger.Warn("ingest: cannot mark source failed", "source_id", src.ID, "error", uerr)
					}
				}
			}
		}
		recordRun(domain.RunKindIngest, status)
		if status == domain.RunCancelled {
			return ctx.Err()
		}
		if cause != nil {
			return cause
		}
		return errors.New(msg)
	}

	// --- extract -------------------------------------------------------------
	extractStart := time.Now()
	text, pageTitle, mimeType, sizeBytes, xerr := m.extractSource(ctx, src)
	trace = append(trace, span("extract", extractStart, map[string]any{"type": src.Type}))
	if xerr != nil {
		return fail(sourceFailureMessage(src, xerr), xerr)
	}
	// URL sources adopt the fetched page's title when the title was only the
	// provisional hostname; mime/size reflect what was actually extracted.
	if src.Type == domain.SourceTypeURL && pageTitle != "" {
		if src.Title == "" || src.Title == urlFallbackTitle(src.URI) {
			src.Title = truncateRunesStr(pageTitle, maxSourceTitleRunes)
		}
	}
	if mimeType != "" {
		src.MimeType = mimeType
	}
	if sizeBytes > 0 {
		src.SizeBytes = sizeBytes
	}

	// --- chunk ---------------------------------------------------------------
	chunkStart := time.Now()
	chunks := extract.Chunk(text, extract.ChunkSize, extract.ChunkOverlap)
	trace = append(trace, span("chunk", chunkStart, map[string]any{"count": len(chunks)}))
	if len(chunks) == 0 {
		xerr := ingestUserError("未能从来源中提取到可用文本", nil)
		return fail(sourceFailureMessage(src, xerr), xerr)
	}

	// --- embed ---------------------------------------------------------------
	embedStart := time.Now()
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c
	}
	res, eerr := m.embed.Embed(ctx, texts)
	trace = append(trace, span("embed", embedStart, map[string]any{"provider": m.embed.Name(), "model": m.embed.Model(), "inputs": len(texts)}))
	if eerr != nil {
		msg := "文本向量化失败，请稍后重试"
		var pe *providers.Error
		if errors.As(eerr, &pe) || errors.Is(eerr, providers.ErrUnavailable) {
			msg = "嵌入服务暂时不可用，请稍后重试"
		}
		return fail(msg, eerr)
	}
	if res == nil || len(res.Vectors) != len(texts) {
		xerr := ingestUserError("文本向量化失败，请稍后重试", errors.New("embedder returned a mismatched vector count"))
		return fail(xerr.Error(), xerr)
	}
	dim := len(res.Vectors[0])
	if dim == 0 {
		xerr := ingestUserError("文本向量化失败，请稍后重试", errors.New("embedder returned empty vectors"))
		return fail(xerr.Error(), xerr)
	}
	for i, v := range res.Vectors {
		if len(v) != dim {
			xerr := ingestUserError("文本向量化失败，请稍后重试", fmt.Errorf("vector %d has dimension %d, want %d", i, len(v), dim))
			return fail(xerr.Error(), xerr)
		}
	}
	tokens := res.Usage.PromptTokens
	if tokens <= 0 {
		for _, c := range chunks {
			tokens += writing.EstimateTokens(c)
		}
	}
	cost := writing.EmbedCostMicros(tokens, m.cfg.Embed.InputPricePerM)

	// --- store ---------------------------------------------------------------
	storeStart := time.Now()
	domainChunks := make([]domain.Chunk, len(chunks))
	for i, c := range chunks {
		domainChunks[i] = domain.Chunk{
			ID:         uuid.NewString(),
			KBID:       src.KBID,
			SourceID:   src.ID,
			SpaceID:    src.SpaceID,
			Ordinal:    i, // 0-based
			Content:    c,
			TokenCount: writing.EstimateTokens(c),
			Embedding:  res.Vectors[i],
		}
	}
	serr := m.store.ReplaceSourceChunks(ctx, src.SpaceID, src.KBID, src.ID, domainChunks)
	trace = append(trace, span("store", storeStart, map[string]any{"chunks": len(domainChunks)}))
	if serr != nil {
		if errors.Is(serr, domain.ErrNotFound) {
			return fail("来源已被删除", serr)
		}
		return fail("保存知识片段失败，请稍后重试", serr)
	}

	// --- finalize success ----------------------------------------------------
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	now := time.Now().UTC()

	// Mark the source ready. If the source vanished while we were embedding,
	// finish the run as cancelled and leave no trace.
	if cur, gerr := m.store.GetSource(fctx, src.SpaceID, src.ID); gerr == nil {
		cur.Status = domain.SourceReady
		cur.Error = ""
		cur.ChunkCount = len(domainChunks)
		cur.Title = src.Title
		cur.MimeType = src.MimeType
		cur.SizeBytes = src.SizeBytes
		cur.UpdatedAt = now
		if uerr := m.store.UpdateSource(fctx, cur); uerr != nil {
			m.logger.Warn("ingest: cannot mark source ready", "source_id", src.ID, "error", uerr)
		}
	} else if errors.Is(gerr, domain.ErrNotFound) {
		if runCreated {
			run.Status = domain.RunCancelled
			run.Error = "来源已被删除"
			run.LatencyMS = time.Since(t0).Milliseconds()
			run.Trace = trace
			run.FinishedAt = &now
			if ferr := m.store.FinishRun(fctx, run); ferr != nil {
				m.logger.Warn("ingest: cannot finish run", "run_id", run.ID, "error", ferr)
			}
		}
		recordRun(domain.RunKindIngest, domain.RunCancelled)
		return nil
	}

	run.Status = domain.RunSucceeded
	run.PromptTokens = tokens
	run.CompletionTokens = 0
	run.TotalTokens = tokens
	run.CostMicros = cost
	run.LatencyMS = time.Since(t0).Milliseconds()
	run.Trace = trace
	run.OutputSnapshot = mustJSON(map[string]any{
		"status":      "ready",
		"chunk_count": len(domainChunks),
		"tokens":      tokens,
		"cost_micros": cost,
	})
	run.FinishedAt = &now
	usage := &domain.UsageRecord{
		ID:               uuid.NewString(),
		SpaceID:          src.SpaceID,
		UserID:           "",
		RunID:            run.ID,
		Kind:             "embedding",
		Provider:         m.embed.Name(),
		Model:            m.embed.Model(),
		PromptTokens:     tokens,
		CompletionTokens: 0,
		TotalTokens:      tokens,
		CostMicros:       cost,
		CreatedAt:        now,
	}

	// If the run could not be persisted before generation, retry now so usage
	// can still be attached to a run row.
	if !runCreated {
		if cerr := m.store.CreateRun(fctx, run); cerr == nil {
			runCreated = true
		} else {
			m.logger.Warn("ingest: cannot create run at finish", "source_id", src.ID, "error", cerr)
		}
	}
	var ferr error
	if runCreated {
		ferr = m.store.FinishRunWithUsage(fctx, run, usage)
	} else {
		ferr = m.store.InsertUsage(fctx, usage)
	}
	if ferr != nil {
		m.logger.Warn("ingest: cannot finish run with usage", "run_id", run.ID, "error", ferr)
		if runCreated {
			if ferr2 := m.store.FinishRun(fctx, run); ferr2 == nil {
				if uerr := m.store.InsertUsage(fctx, usage); uerr != nil {
					m.logger.Warn("ingest: cannot insert usage", "run_id", run.ID, "error", uerr)
				}
			}
		}
	}
	m.rag.Invalidate(fctx, src.SpaceID)
	recordRun(domain.RunKindIngest, domain.RunSucceeded)
	recordTokens(m.embed.Name(), "ingest", tokens, 0)
	return nil
}

// extractSource pulls plain text out of a source. Extraction failures are
// returned as ingestError with user-readable messages for the common cases.
func (m *Module) extractSource(ctx context.Context, src *domain.Source) (text, pageTitle, mimeType string, sizeBytes int64, err error) {
	switch src.Type {
	case domain.SourceTypeFile:
		if src.URI == "" {
			return "", "", "", 0, ingestUserError("来源文件信息缺失，请重新上传", nil)
		}
		rc, oerr := m.storage.Get(ctx, src.URI)
		if oerr != nil {
			return "", "", "", 0, ingestUserError("读取来源文件失败，请重新上传", oerr)
		}
		defer rc.Close()
		data, rerr := io.ReadAll(io.LimitReader(rc, maxIngestFileBytes+1))
		if rerr != nil {
			return "", "", "", 0, ingestUserError("读取来源文件失败，请重新上传", rerr)
		}
		if len(data) > maxIngestFileBytes {
			return "", "", "", 0, ingestUserError("来源文件过大，无法处理", nil)
		}
		ext := strings.ToLower(filepath.Ext(src.URI))
		if ext == "" {
			ext = strings.ToLower(filepath.Ext(src.Title))
		}
		res, xerr := extract.Extract(ext, data)
		if xerr != nil {
			return "", "", "", 0, extractionError(ext, xerr)
		}
		out := extract.Normalize(res.Text)
		if strings.TrimSpace(out) == "" {
			return "", "", "", 0, emptyTextError(ext)
		}
		return out, "", res.MimeType, int64(len(data)), nil

	case domain.SourceTypeNote:
		key := noteStorageKey(src.SpaceID, src.ID)
		rc, oerr := m.storage.Get(ctx, key)
		if oerr != nil {
			return "", "", "", 0, ingestUserError("笔记内容读取失败，请重新创建该来源", oerr)
		}
		defer rc.Close()
		data, rerr := io.ReadAll(io.LimitReader(rc, maxIngestFileBytes+1))
		if rerr != nil {
			return "", "", "", 0, ingestUserError("笔记内容读取失败，请重新创建该来源", rerr)
		}
		if len(data) > maxIngestFileBytes {
			return "", "", "", 0, ingestUserError("笔记内容过大，无法处理", nil)
		}
		plain, perr := extract.PlainText(data)
		if perr != nil {
			return "", "", "", 0, ingestUserError("笔记内容无法解析，请确认文本编码", perr)
		}
		out := extract.Normalize(plain)
		if strings.TrimSpace(out) == "" {
			return "", "", "", 0, ingestUserError("笔记内容为空，无法生成知识片段", nil)
		}
		return out, "", "text/plain", int64(len(data)), nil

	case domain.SourceTypeURL:
		fstart := time.Now()
		page, ferr := m.search.Fetch(ctx, src.URI)
		observeProvider(m.search.Name(), "fetch", time.Since(fstart), ferr)
		if ferr != nil {
			return "", "", "", 0, ferr
		}
		out := extract.Normalize(page.Text)
		if strings.TrimSpace(out) == "" {
			return "", "", "", 0, ingestUserError("网页中没有可提取的文本，无法导入", nil)
		}
		return out, page.Title, page.ContentType, int64(len(out)), nil

	default:
		return "", "", "", 0, ingestUserError("不支持的来源类型", nil)
	}
}

// extractionError maps extractor failures to user-readable ingestError values.
func extractionError(ext string, err error) error {
	switch {
	case errors.Is(err, extract.ErrUnsupported):
		return ingestUserError("不支持的文件类型，无法解析", err)
	case ext == ".pdf":
		return ingestUserError("PDF 文件无法解析，请确认文件未损坏", err)
	case ext == ".docx":
		return ingestUserError("DOCX 文件无法解析，请确认文件未损坏", err)
	case ext == ".html" || ext == ".htm":
		return ingestUserError("HTML 文件无法解析，请确认文件编码与格式", err)
	default:
		return ingestUserError("文件解析失败，请确认文件格式与编码", err)
	}
}

// emptyTextError gives a specific message for sources with no usable text.
func emptyTextError(ext string) error {
	switch ext {
	case ".pdf":
		return ingestUserError("PDF 中没有可提取的文本（可能是扫描件或图片，本服务不支持 OCR）", nil)
	case ".docx":
		return ingestUserError("DOCX 中没有可提取的文本", nil)
	default:
		return ingestUserError("文件中没有可提取的文本", nil)
	}
}

// sourceFailureMessage maps an extraction/fetch error to the safe, user-facing
// message stored on a failed source. Internal details stay in the logs/run.
func sourceFailureMessage(src *domain.Source, err error) string {
	if err == nil {
		return "处理失败，请稍后重试"
	}
	var ie *ingestError
	if errors.As(err, &ie) && ie.user != "" {
		return ie.user
	}
	if src.Type == domain.SourceTypeURL {
		switch {
		case errors.Is(err, search.ErrBlockedURL):
			return "该网址不允许抓取，仅支持公开可访问的 http/https 地址"
		case errors.Is(err, search.ErrBodyTooLarge):
			return "网页内容超过 3 MB 限制，无法导入"
		case errors.Is(err, search.ErrTooManyRedirects):
			return "网页重定向次数过多，无法导入"
		case errors.Is(err, search.ErrUnsupportedContent):
			return "暂不支持该网页的内容类型（支持 HTML、纯文本与 PDF）"
		case errors.Is(err, context.DeadlineExceeded):
			return "抓取网页超时，请稍后重试"
		case errors.Is(err, search.ErrFetchFailed):
			return "抓取网页失败，请检查链接是否可以访问"
		}
		var se *search.StatusError
		if errors.As(err, &se) {
			return fmt.Sprintf("网页返回错误状态（HTTP %d），无法导入", se.StatusCode)
		}
		return "抓取网页失败，请稍后重试"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "处理超时，请稍后重试"
	}
	return "来源解析失败，请确认文件格式正确"
}

// sourceSnapshot is the bounded input snapshot stored on an ingest run.
func sourceSnapshot(src *domain.Source) json.RawMessage {
	return mustJSON(map[string]any{
		"source_id":  src.ID,
		"kb_id":      src.KBID,
		"type":       src.Type,
		"title":      src.Title,
		"uri":        src.URI,
		"mime_type":  src.MimeType,
		"size_bytes": src.SizeBytes,
	})
}

// mustJSON marshals a snapshot value; snapshots are small and internal.
func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}
