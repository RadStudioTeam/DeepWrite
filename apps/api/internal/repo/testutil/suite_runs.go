package testutil

import (
	"testing"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testRuns(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "runs", at(0))
	other := bootstrap(t, st, "runs-other", at(0))

	doc := createDoc(t, st, w.space.ID, w.user.ID, "Run Doc", "content", at(0), at(0))
	conv := &domain.Conversation{ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Title: "Run conv", CreatedAt: at(0), UpdatedAt: at(0)}
	must(t, st.CreateConversation(ctx(), conv))

	// --- create + get full run ----------------------------------------------
	run1 := &domain.Run{
		ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning,
		Provider: "mock", Model: "deepseek-mock", TraceID: "req-1",
		InputSnapshot: rawJSON(`{"text":"hello","opts":{"n":1}}`),
		DocumentID:    doc.ID, ConversationID: conv.ID, CreatedAt: at(0),
	}
	must(t, st.CreateRun(ctx(), run1))
	gotRun, err := st.GetRun(ctx(), w.space.ID, run1.ID)
	must(t, err)
	if gotRun.ID != run1.ID || gotRun.SpaceID != w.space.ID || gotRun.UserID != w.user.ID ||
		gotRun.Kind != domain.RunKindCompose || gotRun.Status != domain.RunRunning ||
		gotRun.Provider != "mock" || gotRun.Model != "deepseek-mock" || gotRun.TraceID != "req-1" ||
		gotRun.DocumentID != doc.ID || gotRun.ConversationID != conv.ID ||
		gotRun.PromptTokens != 0 || gotRun.CompletionTokens != 0 || gotRun.TotalTokens != 0 ||
		gotRun.CostMicros != 0 || gotRun.LatencyMS != 0 || gotRun.Error != "" ||
		!gotRun.CreatedAt.Equal(at(0)) || gotRun.FinishedAt != nil || gotRun.Trace != nil {
		t.Fatalf("GetRun mismatch: %+v", gotRun)
	}
	mustJSONEqual(t, gotRun.InputSnapshot, run1.InputSnapshot, "run input snapshot")
	if gotRun.OutputSnapshot != nil {
		t.Fatalf("fresh run output snapshot = %s, want nil", gotRun.OutputSnapshot)
	}
	_, err = st.GetRun(ctx(), other.space.ID, run1.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetRun(ctx(), w.space.ID, uid())
	mustErr(t, err, domain.ErrNotFound)

	// CreateRun errors: duplicate id, invalid kind/status, missing space, unknown
	// user/document/conversation.
	dupRun := *run1
	dupRun.CreatedAt = at(1)
	mustErr(t, st.CreateRun(ctx(), &dupRun), domain.ErrConflict)
	mustErr(t, st.CreateRun(ctx(), &domain.Run{ID: uid(), SpaceID: w.space.ID, Kind: "embedding", Status: domain.RunRunning, CreatedAt: at(1)}), domain.ErrConflict)
	mustErr(t, st.CreateRun(ctx(), &domain.Run{ID: uid(), SpaceID: w.space.ID, Kind: domain.RunKindCompose, Status: "queued", CreatedAt: at(1)}), domain.ErrConflict)
	mustErr(t, st.CreateRun(ctx(), &domain.Run{ID: uid(), SpaceID: uid(), Kind: domain.RunKindCompose, Status: domain.RunRunning, CreatedAt: at(1)}), domain.ErrNotFound)
	mustErr(t, st.CreateRun(ctx(), &domain.Run{ID: uid(), SpaceID: w.space.ID, UserID: uid(), Kind: domain.RunKindCompose, Status: domain.RunRunning, CreatedAt: at(1)}), domain.ErrNotFound)
	mustErr(t, st.CreateRun(ctx(), &domain.Run{ID: uid(), SpaceID: w.space.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning, DocumentID: uid(), CreatedAt: at(1)}), domain.ErrNotFound)
	mustErr(t, st.CreateRun(ctx(), &domain.Run{ID: uid(), SpaceID: w.space.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning, ConversationID: uid(), CreatedAt: at(1)}), domain.ErrNotFound)

	// Empty user is allowed (system/worker rows); ingest kind allowed.
	anon := &domain.Run{ID: uid(), SpaceID: w.space.ID, Kind: domain.RunKindIngest, Status: domain.RunRunning, CreatedAt: at(1)}
	must(t, st.CreateRun(ctx(), anon))
	gotAnon, err := st.GetRun(ctx(), w.space.ID, anon.ID)
	must(t, err)
	if gotAnon.UserID != "" || gotAnon.DocumentID != "" || gotAnon.ConversationID != "" || gotAnon.Kind != domain.RunKindIngest {
		t.Fatalf("anonymous run: %+v", gotAnon)
	}

	// --- FinishRun: full terminal state, nil snapshot preserves stored input -
	fin := *gotRun
	fin.Status = domain.RunSucceeded
	fin.PromptTokens = 100
	fin.CompletionTokens = 50
	fin.TotalTokens = 150
	fin.CostMicros = 1234
	fin.LatencyMS = 850
	fin.InputSnapshot = nil // must NOT erase the stored input snapshot
	fin.OutputSnapshot = rawJSON(`{"text":"done","citations":[{"index":1}]}`)
	fin.Error = ""
	fin.FinishedAt = nil
	fin.Trace = []domain.TraceSpan{
		{Name: "retrieval", StartOffsetMS: 0, DurationMS: 12, Attributes: map[string]any{"k": 3, "ok": true}},
		{Name: "generation", StartOffsetMS: 12, DurationMS: 800},
	}
	beforeFinish := time.Now().UTC().Add(-time.Second)
	must(t, st.FinishRun(ctx(), &fin))
	afterFinish := time.Now().UTC().Add(time.Second)
	gotFin, err := st.GetRun(ctx(), w.space.ID, run1.ID)
	must(t, err)
	if gotFin.Status != domain.RunSucceeded || gotFin.PromptTokens != 100 || gotFin.CompletionTokens != 50 ||
		gotFin.TotalTokens != 150 || gotFin.CostMicros != 1234 || gotFin.LatencyMS != 850 || gotFin.Error != "" {
		t.Fatalf("FinishRun terminal fields: %+v", gotFin)
	}
	mustJSONEqual(t, gotFin.InputSnapshot, run1.InputSnapshot, "input snapshot preserved across FinishRun")
	mustJSONEqual(t, gotFin.OutputSnapshot, fin.OutputSnapshot, "output snapshot")
	if len(gotFin.Trace) != 2 || gotFin.Trace[0].Name != "retrieval" || gotFin.Trace[0].DurationMS != 12 ||
		gotFin.Trace[1].Name != "generation" || gotFin.Trace[1].StartOffsetMS != 12 {
		t.Fatalf("trace round trip: %+v", gotFin.Trace)
	}
	mustJSONEqual(t, gotFin.Trace, fin.Trace, "trace attributes")
	if gotFin.FinishedAt == nil || gotFin.FinishedAt.Before(beforeFinish) || gotFin.FinishedAt.After(afterFinish) {
		t.Fatalf("FinishedAt not filled with now: %v (expected within [%v, %v])", gotFin.FinishedAt, beforeFinish, afterFinish)
	}
	if !gotFin.CreatedAt.Equal(at(0)) || gotFin.DocumentID != doc.ID || gotFin.ConversationID != conv.ID {
		t.Fatalf("FinishRun changed immutable run fields: %+v", gotFin)
	}

	// FinishRun is scoped and reports missing runs.
	wrongRun := *gotFin
	wrongRun.SpaceID = other.space.ID
	wrongRun.Status = domain.RunFailed
	mustErr(t, st.FinishRun(ctx(), &wrongRun), domain.ErrNotFound)
	missingRun := *gotFin
	missingRun.ID = uid()
	mustErr(t, st.FinishRun(ctx(), &missingRun), domain.ErrNotFound)
	unchanged, err := st.GetRun(ctx(), w.space.ID, run1.ID)
	must(t, err)
	if unchanged.Status != domain.RunSucceeded || unchanged.Error != "" {
		t.Fatalf("failed FinishRun calls changed the run: %+v", unchanged)
	}

	// Invalid status on finish is rejected and leaves the run unchanged.
	badFin := *gotFin
	badFin.Status = "weird"
	mustErr(t, st.FinishRun(ctx(), &badFin), domain.ErrConflict)
	unchanged, err = st.GetRun(ctx(), w.space.ID, run1.ID)
	must(t, err)
	if unchanged.Status != domain.RunSucceeded {
		t.Fatalf("invalid FinishRun status leaked: %+v", unchanged)
	}

	// Empty status keeps the stored status; nil output/trace keep stored values;
	// explicit FinishedAt is respected; error and cost are replaced.
	fin2 := *gotFin
	fin2.Status = ""
	fin2.InputSnapshot = nil
	fin2.OutputSnapshot = nil
	fin2.Trace = nil
	fin2.Error = "late failure"
	fin2.CostMicros = 77
	fin2.FinishedAt = ptrTime(at(60))
	must(t, st.FinishRun(ctx(), &fin2))
	gotFin2, err := st.GetRun(ctx(), w.space.ID, run1.ID)
	must(t, err)
	if gotFin2.Status != domain.RunSucceeded || gotFin2.Error != "late failure" || gotFin2.CostMicros != 77 ||
		gotFin2.FinishedAt == nil || !gotFin2.FinishedAt.Equal(at(60)) {
		t.Fatalf("second FinishRun: %+v", gotFin2)
	}
	mustJSONEqual(t, gotFin2.InputSnapshot, run1.InputSnapshot, "input snapshot preserved on second finish")
	mustJSONEqual(t, gotFin2.OutputSnapshot, fin.OutputSnapshot, "output snapshot preserved on second finish")
	if len(gotFin2.Trace) != 2 {
		t.Fatalf("trace not preserved on second finish: %+v", gotFin2.Trace)
	}
	// Final transition to cancelled: trace/output still preserved.
	cancel := *gotFin2
	cancel.Status = domain.RunCancelled
	cancel.FinishedAt = ptrTime(at(70))
	cancel.OutputSnapshot = nil
	cancel.Trace = nil
	must(t, st.FinishRun(ctx(), &cancel))
	gotCancel, err := st.GetRun(ctx(), w.space.ID, run1.ID)
	must(t, err)
	if gotCancel.Status != domain.RunCancelled || gotCancel.FinishedAt == nil || !gotCancel.FinishedAt.Equal(at(70)) {
		t.Fatalf("cancelled run: %+v", gotCancel)
	}
	if len(gotCancel.Trace) != 2 {
		t.Fatalf("trace lost on cancel: %+v", gotCancel.Trace)
	}

	// --- FinishRunWithUsage: atomic finish + usage ---------------------------
	run3 := &domain.Run{ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Kind: domain.RunKindChat, Status: domain.RunRunning, Provider: "mock", Model: "m", CreatedAt: at(10)}
	must(t, st.CreateRun(ctx(), run3))
	u3 := &domain.UsageRecord{
		ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, RunID: run3.ID, Kind: "chat",
		Provider: "mock", Model: "m", PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30, CostMicros: 5, CreatedAt: at(12),
	}
	f3 := *run3
	f3.Status = domain.RunSucceeded
	f3.PromptTokens, f3.CompletionTokens, f3.TotalTokens, f3.CostMicros = 10, 20, 30, 5
	f3.FinishedAt = ptrTime(at(13))
	f3.OutputSnapshot = rawJSON(`{"text":"ok"}`)
	must(t, st.FinishRunWithUsage(ctx(), &f3, u3))
	g3, err := st.GetRun(ctx(), w.space.ID, run3.ID)
	must(t, err)
	if g3.Status != domain.RunSucceeded || g3.FinishedAt == nil || !g3.FinishedAt.Equal(at(13)) || g3.TotalTokens != 30 || g3.CostMicros != 5 {
		t.Fatalf("FinishRunWithUsage run: %+v", g3)
	}
	mustJSONEqual(t, g3.OutputSnapshot, f3.OutputSnapshot, "FinishRunWithUsage output snapshot")

	sum, err := st.UsageSummary(ctx(), w.space.ID, at(0), at(100), "UTC")
	must(t, err)
	if sum.PromptTokens != 10 || sum.CompletionTokens != 20 || sum.TotalTokens != 30 || sum.CostMicros != 5 || sum.Runs != 1 {
		t.Fatalf("usage after FinishRunWithUsage: %+v", sum)
	}
	if sum.From != "2026-01-15" || sum.To != "2026-01-15" || len(sum.Daily) != 1 {
		t.Fatalf("UsageSummary labels: %+v", sum)
	}
	if d := sum.Daily[0]; d.Date != "2026-01-15" || d.PromptTokens != 10 || d.CompletionTokens != 20 || d.TotalTokens != 30 || d.CostMicros != 5 || d.Runs != 1 {
		t.Fatalf("daily after FinishRunWithUsage: %+v", d)
	}

	// Empty usage fields default from the run; zero CreatedAt becomes now.
	run4 := &domain.Run{ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Kind: domain.RunKindIngest, Status: domain.RunRunning, CreatedAt: at(20)}
	must(t, st.CreateRun(ctx(), run4))
	f4 := *run4
	f4.Status = domain.RunSucceeded
	f4.FinishedAt = ptrTime(at(25))
	u4 := &domain.UsageRecord{ID: uid(), Kind: "embedding", PromptTokens: 5, TotalTokens: 5, CostMicros: 1}
	beforeNow := time.Now().UTC().Add(-time.Minute)
	must(t, st.FinishRunWithUsage(ctx(), &f4, u4))
	afterNow := time.Now().UTC().Add(time.Minute)
	if u4.SpaceID != w.space.ID || u4.RunID != run4.ID || u4.UserID != w.user.ID {
		t.Fatalf("usage defaults not applied: %+v", u4)
	}
	if u4.CreatedAt.IsZero() || u4.CreatedAt.Before(beforeNow) || u4.CreatedAt.After(afterNow) {
		t.Fatalf("usage CreatedAt not filled with now: %v", u4.CreatedAt)
	}
	nowSum, err := st.UsageSummary(ctx(), w.space.ID, beforeNow, afterNow, "UTC")
	must(t, err)
	if nowSum.PromptTokens != 5 || nowSum.TotalTokens != 5 || nowSum.CostMicros != 1 || nowSum.Runs != 1 {
		t.Fatalf("usage around now: %+v", nowSum)
	}

	// A duplicate usage id rolls the run update back atomically.
	manualID := uid()
	must(t, st.InsertUsage(ctx(), &domain.UsageRecord{ID: manualID, SpaceID: w.space.ID, UserID: w.user.ID, RunID: "manual-run", Kind: "compose", PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2, CostMicros: 1, CreatedAt: at(30)}))
	run5 := &domain.Run{ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning, CreatedAt: at(31)}
	must(t, st.CreateRun(ctx(), run5))
	f5 := *run5
	f5.Status = domain.RunSucceeded
	f5.PromptTokens, f5.TotalTokens = 9, 9
	f5.OutputSnapshot = rawJSON(`{"text":"rolled back"}`)
	f5.FinishedAt = ptrTime(at(35))
	u5 := &domain.UsageRecord{ID: manualID, SpaceID: w.space.ID, UserID: w.user.ID, RunID: run5.ID, Kind: "compose", PromptTokens: 9, TotalTokens: 9, CostMicros: 9, CreatedAt: at(35)}
	mustErr(t, st.FinishRunWithUsage(ctx(), &f5, u5), domain.ErrConflict)
	g5, err := st.GetRun(ctx(), w.space.ID, run5.ID)
	must(t, err)
	if g5.Status != domain.RunRunning || g5.FinishedAt != nil || g5.OutputSnapshot != nil || g5.PromptTokens != 0 || g5.TotalTokens != 0 {
		t.Fatalf("failed FinishRunWithUsage was not atomic: %+v", g5)
	}
	sum, err = st.UsageSummary(ctx(), w.space.ID, at(0), at(100), "UTC")
	must(t, err)
	if sum.PromptTokens != 11 || sum.CompletionTokens != 21 || sum.TotalTokens != 32 || sum.CostMicros != 6 || sum.Runs != 2 {
		t.Fatalf("usage changed by failed FinishRunWithUsage: %+v", sum)
	}
	if len(sum.Daily) != 1 || sum.Daily[0].Runs != 2 {
		t.Fatalf("daily runs after failed FinishRunWithUsage: %+v", sum.Daily)
	}

	// InsertUsage validation: duplicate id, missing space, unknown user; empty
	// user allowed; zero CreatedAt filled.
	mustErr(t, st.InsertUsage(ctx(), &domain.UsageRecord{ID: manualID, SpaceID: w.space.ID, Kind: "x"}), domain.ErrConflict)
	mustErr(t, st.InsertUsage(ctx(), &domain.UsageRecord{ID: uid(), SpaceID: uid(), Kind: "x"}), domain.ErrNotFound)
	mustErr(t, st.InsertUsage(ctx(), &domain.UsageRecord{ID: uid(), SpaceID: w.space.ID, UserID: uid(), Kind: "x"}), domain.ErrNotFound)
	zero := &domain.UsageRecord{ID: uid(), SpaceID: w.space.ID, Kind: "x"}
	must(t, st.InsertUsage(ctx(), zero))
	if zero.CreatedAt.IsZero() {
		t.Fatal("InsertUsage did not fill zero CreatedAt")
	}
	emptyUser := &domain.UsageRecord{ID: uid(), SpaceID: other.space.ID, Kind: "x", RunID: "system-run", PromptTokens: 2, TotalTokens: 2, CreatedAt: at(5)}
	must(t, st.InsertUsage(ctx(), emptyUser))

	// --- ListRuns: ordering, filters, pagination, summaries ------------------
	lw := bootstrap(t, st, "runs-list", at(0))
	newRun := func(kind, status, provider, model string, created int, finish bool) *domain.Run {
		r := &domain.Run{ID: uid(), SpaceID: lw.space.ID, UserID: lw.user.ID, Kind: kind, Status: status, Provider: provider, Model: model, TraceID: "trace-" + kind, CreatedAt: at(created)}
		if finish {
			r.FinishedAt = ptrTime(at(created + 1))
		}
		must(t, st.CreateRun(ctx(), r))
		return r
	}
	rA := newRun(domain.RunKindCompose, domain.RunSucceeded, "mock", "model-a", 100, true)
	rA.PromptTokens, rA.CompletionTokens, rA.TotalTokens, rA.CostMicros, rA.LatencyMS = 100, 50, 150, 123, 900
	must(t, st.FinishRun(ctx(), rA))
	rB := newRun(domain.RunKindChat, domain.RunFailed, "mock", "model-b", 200, false)
	rB.Error = "boom"
	rB.PromptTokens, rB.TotalTokens, rB.CostMicros, rB.LatencyMS = 7, 7, 3, 45
	must(t, st.FinishRun(ctx(), rB))
	rC := newRun(domain.RunKindCompose, domain.RunRunning, "mock", "model-c", 300, false)
	rD := newRun(domain.RunKindIngest, domain.RunSucceeded, "mock", "model-d", 400, true)

	list, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{}, 10, 0)
	must(t, err)
	if total != 4 || len(list) != 4 {
		t.Fatalf("ListRuns: total=%d len=%d", total, len(list))
	}
	if list[0].ID != rD.ID || list[1].ID != rC.ID || list[2].ID != rB.ID || list[3].ID != rA.ID {
		t.Fatalf("ListRuns order: %v", runIDsOf(list))
	}
	if s := list[3]; s.ID != rA.ID || s.Kind != domain.RunKindCompose || s.Status != domain.RunSucceeded ||
		s.Provider != "mock" || s.Model != "model-a" || s.PromptTokens != 100 || s.CompletionTokens != 50 ||
		s.TotalTokens != 150 || s.CostMicros != 123 || s.LatencyMS != 900 || s.Error != "" || !s.CreatedAt.Equal(at(100)) {
		t.Fatalf("RunSummary fields: %+v", s)
	}
	if s := list[2]; s.ID != rB.ID || s.Kind != domain.RunKindChat || s.Status != domain.RunFailed || s.Error != "boom" || s.CostMicros != 3 || s.LatencyMS != 45 {
		t.Fatalf("failed RunSummary fields: %+v", s)
	}

	compose, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{Kind: domain.RunKindCompose}, 10, 0)
	must(t, err)
	if total != 2 || len(compose) != 2 || compose[0].ID != rC.ID || compose[1].ID != rA.ID {
		t.Fatalf("kind filter: total=%d %v", total, runIDsOf(compose))
	}
	failed, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{Status: domain.RunFailed}, 10, 0)
	must(t, err)
	if total != 1 || len(failed) != 1 || failed[0].ID != rB.ID {
		t.Fatalf("status filter: total=%d %v", total, runIDsOf(failed))
	}
	combo, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{Kind: domain.RunKindCompose, Status: domain.RunRunning}, 10, 0)
	must(t, err)
	if total != 1 || len(combo) != 1 || combo[0].ID != rC.ID {
		t.Fatalf("kind+status filter: total=%d %v", total, runIDsOf(combo))
	}
	noMatch, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{Kind: domain.RunKindIngest, Status: domain.RunFailed}, 10, 0)
	must(t, err)
	if total != 0 || len(noMatch) != 0 || noMatch == nil {
		t.Fatalf("no-match filter: total=%d %#v", total, noMatch)
	}
	otherSpaceRuns, total, err := st.ListRuns(ctx(), other.space.ID, repo.RunFilter{}, 10, 0)
	must(t, err)
	if total != 0 || len(otherSpaceRuns) != 0 || otherSpaceRuns == nil {
		t.Fatalf("other space runs: total=%d %#v", total, otherSpaceRuns)
	}

	// Pagination.
	p1, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{}, 2, 0)
	must(t, err)
	if total != 4 || len(p1) != 2 || p1[0].ID != rD.ID || p1[1].ID != rC.ID {
		t.Fatalf("runs page1: total=%d %v", total, runIDsOf(p1))
	}
	p2, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{}, 2, 2)
	must(t, err)
	if total != 4 || len(p2) != 2 || p2[0].ID != rB.ID || p2[1].ID != rA.ID {
		t.Fatalf("runs page2: total=%d %v", total, runIDsOf(p2))
	}
	pEnd, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{}, 2, 10)
	must(t, err)
	if total != 4 || len(pEnd) != 0 || pEnd == nil {
		t.Fatalf("runs page beyond end: total=%d %#v", total, pEnd)
	}
	allRuns, total, err := st.ListRuns(ctx(), lw.space.ID, repo.RunFilter{}, 0, 0)
	must(t, err)
	if total != 4 || len(allRuns) != 4 {
		t.Fatalf("runs limit<=0 should mean no limit: total=%d len=%d", total, len(allRuns))
	}

	// GetRun exposes what RunSummary deliberately omits.
	fullA, err := st.GetRun(ctx(), lw.space.ID, rA.ID)
	must(t, err)
	if fullA.TraceID != "trace-compose" || fullA.FinishedAt == nil || !fullA.FinishedAt.Equal(at(101)) {
		t.Fatalf("GetRun full fields: %+v", fullA)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func runIDsOf(runs []domain.RunSummary) []string {
	out := make([]string, 0, len(runs))
	for _, r := range runs {
		out = append(out, r.ID)
	}
	return out
}

func testUsageSummary(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "usage", at(0))
	other := bootstrap(t, st, "usage-other", at(0))
	third := bootstrap(t, st, "usage-third", at(0))

	// Instants chosen so the same rows fall on different calendar days in
	// Asia/Shanghai (+08) and UTC. The +08 range below is
	// [2026-01-15 00:00 +08, 2026-01-19 00:00 +08).
	jan14_1600 := time.Date(2026, 1, 14, 16, 0, 0, 0, time.UTC)
	jan15_0000 := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	jan15_1559 := time.Date(2026, 1, 15, 15, 59, 59, 0, time.UTC)
	jan15_1600 := time.Date(2026, 1, 15, 16, 0, 0, 0, time.UTC)
	jan16_1559 := time.Date(2026, 1, 16, 15, 59, 59, 0, time.UTC)
	jan16_1600 := time.Date(2026, 1, 16, 16, 0, 0, 0, time.UTC)
	jan17_1600 := time.Date(2026, 1, 17, 16, 0, 0, 0, time.UTC)
	jan18_1600 := time.Date(2026, 1, 18, 16, 0, 0, 0, time.UTC)
	jan19_0000 := time.Date(2026, 1, 19, 0, 0, 0, 0, time.UTC)

	insert := func(spaceID, userID, runID, kind string, p, c, total int, cost int64, created time.Time) *domain.UsageRecord {
		u := &domain.UsageRecord{ID: uid(), SpaceID: spaceID, UserID: userID, RunID: runID, Kind: kind, Provider: "mock", Model: "m", PromptTokens: p, CompletionTokens: c, TotalTokens: total, CostMicros: cost, CreatedAt: created}
		must(t, st.InsertUsage(ctx(), u))
		return u
	}
	// A: run-a, Jan 15 00:00 +08 (Jan 14 UTC)
	insert(w.space.ID, w.user.ID, "run-a", "chat", 10, 5, 15, 100, jan14_1600)
	// B: run-a again (same run, e.g. an embedding row), Jan 15 23:59:59 +08
	insert(w.space.ID, w.user.ID, "run-a", "embedding", 20, 0, 20, 50, jan15_1559)
	// C: run-b, Jan 16 00:00 +08 (Jan 15 UTC)
	insert(w.space.ID, w.user.ID, "run-b", "chat", 1, 1, 2, 3, jan15_1600)
	// D: run-c, Jan 16 23:59:59 +08 (Jan 16 UTC)
	insert(w.space.ID, w.user.ID, "run-c", "compose", 2, 3, 5, 11, jan16_1559)
	// E: empty run id, Jan 18 00:00 +08 (Jan 17 UTC)
	insert(w.space.ID, w.user.ID, "", "ingest", 5, 5, 10, 7, jan17_1600)
	// F: run-after, exactly at the +08 exclusive end (Jan 18 16:00 UTC)
	insert(w.space.ID, w.user.ID, "run-after", "chat", 7, 0, 7, 9, jan18_1600)
	// G: before the +08 range
	insert(w.space.ID, w.user.ID, "run-before", "chat", 100, 0, 100, 1000, jan14_1600.Add(-time.Second))
	// Other space at a time inside the range must never leak.
	insert(other.space.ID, other.user.ID, "run-x", "chat", 99, 99, 198, 999, jan15_1600)

	// --- Asia/Shanghai range: 2026-01-15 .. 2026-01-18, zero-filled days -----
	sum, err := st.UsageSummary(ctx(), w.space.ID, jan14_1600, jan18_1600, "Asia/Shanghai")
	must(t, err)
	if sum.From != "2026-01-15" || sum.To != "2026-01-18" {
		t.Fatalf("+08 labels: from=%q to=%q", sum.From, sum.To)
	}
	if sum.PromptTokens != 38 || sum.CompletionTokens != 14 || sum.TotalTokens != 52 || sum.CostMicros != 171 || sum.Runs != 3 {
		t.Fatalf("+08 totals: %+v", sum)
	}
	if len(sum.Daily) != 4 {
		t.Fatalf("+08 daily len = %d, want 4: %+v", len(sum.Daily), sum.Daily)
	}
	wantDaily := []domain.DailyUsage{
		{Date: "2026-01-15", PromptTokens: 30, CompletionTokens: 5, TotalTokens: 35, CostMicros: 150, Runs: 1},
		{Date: "2026-01-16", PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7, CostMicros: 14, Runs: 2},
		{Date: "2026-01-17", PromptTokens: 0, CompletionTokens: 0, TotalTokens: 0, CostMicros: 0, Runs: 0},
		{Date: "2026-01-18", PromptTokens: 5, CompletionTokens: 5, TotalTokens: 10, CostMicros: 7, Runs: 0},
	}
	for i, want := range wantDaily {
		if sum.Daily[i] != want {
			t.Fatalf("+08 daily[%d] = %+v, want %+v", i, sum.Daily[i], want)
		}
	}

	// --- UTC range: same data grouped by UTC days ------------------------------
	utcSum, err := st.UsageSummary(ctx(), w.space.ID, jan15_0000, jan19_0000, "UTC")
	must(t, err)
	if utcSum.From != "2026-01-15" || utcSum.To != "2026-01-18" {
		t.Fatalf("UTC labels: from=%q to=%q", utcSum.From, utcSum.To)
	}
	if utcSum.PromptTokens != 35 || utcSum.CompletionTokens != 9 || utcSum.TotalTokens != 44 || utcSum.CostMicros != 80 || utcSum.Runs != 4 {
		t.Fatalf("UTC totals: %+v", utcSum)
	}
	wantUTC := []domain.DailyUsage{
		{Date: "2026-01-15", PromptTokens: 21, CompletionTokens: 1, TotalTokens: 22, CostMicros: 53, Runs: 2},
		{Date: "2026-01-16", PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5, CostMicros: 11, Runs: 1},
		{Date: "2026-01-17", PromptTokens: 5, CompletionTokens: 5, TotalTokens: 10, CostMicros: 7, Runs: 0},
		{Date: "2026-01-18", PromptTokens: 7, CompletionTokens: 0, TotalTokens: 7, CostMicros: 9, Runs: 1},
	}
	if len(utcSum.Daily) != len(wantUTC) {
		t.Fatalf("UTC daily len = %d, want %d: %+v", len(utcSum.Daily), len(wantUTC), utcSum.Daily)
	}
	for i, want := range wantUTC {
		if utcSum.Daily[i] != want {
			t.Fatalf("UTC daily[%d] = %+v, want %+v", i, utcSum.Daily[i], want)
		}
	}

	// Empty timezone behaves as UTC.
	emptyTZ, err := st.UsageSummary(ctx(), w.space.ID, jan15_0000, jan19_0000, "")
	must(t, err)
	mustJSONEqual(t, emptyTZ, utcSum, "empty timezone behaves as UTC")

	// A single +08 day with an instant-level range: only rows inside
	// [from, to) count, yet the day bucket is the whole calendar day label.
	day, err := st.UsageSummary(ctx(), w.space.ID, jan15_1600, jan16_1600, "Asia/Shanghai")
	must(t, err)
	if day.From != "2026-01-16" || day.To != "2026-01-16" || len(day.Daily) != 1 {
		t.Fatalf("single-day labels: %+v", day)
	}
	if day.PromptTokens != 3 || day.CompletionTokens != 4 || day.TotalTokens != 7 || day.CostMicros != 14 || day.Runs != 2 {
		t.Fatalf("single-day totals: %+v", day)
	}
	if day.Daily[0] != (domain.DailyUsage{Date: "2026-01-16", PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7, CostMicros: 14, Runs: 2}) {
		t.Fatalf("single-day daily: %+v", day.Daily[0])
	}

	// A non-UTC, non-Asian timezone: America/New_York (-05 in January) shifts
	// the labels and the buckets.
	ny, err := st.UsageSummary(ctx(), w.space.ID, jan14_1600, jan18_1600, "America/New_York")
	must(t, err)
	if ny.From != "2026-01-14" || ny.To != "2026-01-18" || len(ny.Daily) != 5 {
		t.Fatalf("NY labels: from=%q to=%q daily=%d", ny.From, ny.To, len(ny.Daily))
	}
	wantNY := []domain.DailyUsage{
		{Date: "2026-01-14", PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, CostMicros: 100, Runs: 1},
		{Date: "2026-01-15", PromptTokens: 21, CompletionTokens: 1, TotalTokens: 22, CostMicros: 53, Runs: 2},
		{Date: "2026-01-16", PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5, CostMicros: 11, Runs: 1},
		{Date: "2026-01-17", PromptTokens: 5, CompletionTokens: 5, TotalTokens: 10, CostMicros: 7, Runs: 0},
		{Date: "2026-01-18", PromptTokens: 0, CompletionTokens: 0, TotalTokens: 0, CostMicros: 0, Runs: 0},
	}
	for i, want := range wantNY {
		if ny.Daily[i] != want {
			t.Fatalf("NY daily[%d] = %+v, want %+v", i, ny.Daily[i], want)
		}
	}
	if ny.PromptTokens != 38 || ny.CompletionTokens != 14 || ny.TotalTokens != 52 || ny.CostMicros != 171 || ny.Runs != 3 {
		t.Fatalf("NY totals: %+v", ny)
	}

	// Empty range (from == to at a non-midnight instant): zero totals; From and
	// To are both that day (To = to-1ns), so Daily still has one zero day.
	emptyRange, err := st.UsageSummary(ctx(), w.space.ID, jan16_1600, jan16_1600, "UTC")
	must(t, err)
	if emptyRange.From != "2026-01-16" || emptyRange.To != "2026-01-16" {
		t.Fatalf("empty range labels: from=%q to=%q", emptyRange.From, emptyRange.To)
	}
	if emptyRange.PromptTokens != 0 || emptyRange.TotalTokens != 0 || emptyRange.CostMicros != 0 || emptyRange.Runs != 0 ||
		len(emptyRange.Daily) != 1 || emptyRange.Daily[0] != (domain.DailyUsage{Date: "2026-01-16"}) {
		t.Fatalf("empty range: %+v", emptyRange)
	}
	// Reversed range behaves like empty as well.
	reversed, err := st.UsageSummary(ctx(), w.space.ID, jan19_0000, jan15_0000, "UTC")
	must(t, err)
	if reversed.PromptTokens != 0 || reversed.Runs != 0 || len(reversed.Daily) != 0 || reversed.Daily == nil {
		t.Fatalf("reversed range: %+v", reversed)
	}

	// Another space's usage is isolated, but days are still zero-filled.
	otherSum, err := st.UsageSummary(ctx(), other.space.ID, jan14_1600, jan18_1600, "Asia/Shanghai")
	must(t, err)
	if otherSum.PromptTokens != 99 || otherSum.CompletionTokens != 99 || otherSum.TotalTokens != 198 || otherSum.CostMicros != 999 || otherSum.Runs != 1 {
		t.Fatalf("other space totals: %+v", otherSum)
	}
	// The other space's single row is at Jan 15 16:00 UTC = Jan 16 00:00 +08.
	if len(otherSum.Daily) != 4 || otherSum.Daily[0].Date != "2026-01-15" || otherSum.Daily[0].PromptTokens != 0 ||
		otherSum.Daily[1].Date != "2026-01-16" || otherSum.Daily[1].PromptTokens != 99 || otherSum.Daily[2].PromptTokens != 0 {
		t.Fatalf("other space daily: %+v", otherSum.Daily)
	}
	noUsage, err := st.UsageSummary(ctx(), third.space.ID, jan14_1600, jan18_1600, "Asia/Shanghai")
	must(t, err)
	if noUsage.PromptTokens != 0 || noUsage.Runs != 0 || len(noUsage.Daily) != 4 {
		t.Fatalf("space without usage: %+v", noUsage)
	}
	for _, d := range noUsage.Daily {
		if d.PromptTokens != 0 || d.CompletionTokens != 0 || d.TotalTokens != 0 || d.CostMicros != 0 || d.Runs != 0 {
			t.Fatalf("zero-filled day is not zero: %+v", d)
		}
	}
	if noUsage.Daily[0].Date != "2026-01-15" || noUsage.Daily[3].Date != "2026-01-18" {
		t.Fatalf("zero-filled day labels: %+v", noUsage.Daily)
	}

	// Invalid timezone is an error rather than silently falling back.
	if _, err := st.UsageSummary(ctx(), w.space.ID, jan14_1600, jan18_1600, "Not/AZone"); err == nil {
		t.Fatal("UsageSummary with an invalid timezone should fail")
	}
}
