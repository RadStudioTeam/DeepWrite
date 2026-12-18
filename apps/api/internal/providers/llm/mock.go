// Package llm implements the LLM provider port for upstream chat models.
// Adapters: mock (deterministic demo), openai (OpenAI-compatible streaming and
// non-streaming) and anthropic (Messages API). Each adapter normalizes upstream
// failures into providers.Error so the resilience wrapper can retry them.
package llm

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"deepwrite/api/internal/providers"
)

// Prompt protocol markers. The writing service builds prompts with these
// markers; the mock adapter uses them to produce context-aware demo output
// without coupling the provider layer to service code.
const (
	markMode        = "【模式】"
	markTask        = "【任务类型】"
	markInstruction = "【写作要求】"
	markText        = "【待处理文本】"
	markBefore      = "【光标前文】"
	markAfter       = "【光标后文】"
	markSources     = "【参考资料】"
	markQuestion    = "【研究问题】"
	emptyValue      = "（无）"
)

// Mock is the deterministic built-in demo LLM. It produces genuinely useful
// Chinese drafts based on the action, the user's text/instruction and any
// numbered sources, with a short visible streaming cadence. Token usage is
// estimated because no upstream is involved.
type Mock struct {
	model    string
	chunkLen int
	delay    time.Duration
}

// MockOptions tunes the demo adapter (mainly for tests).
type MockOptions struct {
	Model      string
	ChunkRunes int
	Delay      time.Duration
}

// NewMock returns the built-in demo LLM.
func NewMock(model string) *Mock {
	return NewMockWithOptions(MockOptions{Model: model})
}

// NewMockWithOptions builds a mock with explicit cadence settings.
func NewMockWithOptions(opts MockOptions) *Mock {
	model := opts.Model
	if model == "" {
		model = "deepwrite-mock"
	}
	chunk := opts.ChunkRunes
	if chunk <= 0 {
		chunk = 14
	}
	delay := opts.Delay
	if delay <= 0 {
		delay = 15 * time.Millisecond
	}
	return &Mock{model: model, chunkLen: chunk, delay: delay}
}

func (m *Mock) Name() string  { return "mock" }
func (m *Mock) Model() string { return m.model }

// Stream emits the deterministic draft in small chunks. It honors ctx
// cancellation between chunks.
func (m *Mock) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	text := m.generate(req)
	runes := []rune(text)
	for start := 0; start < len(runes); start += m.chunkLen {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := start + m.chunkLen
		if end > len(runes) {
			end = len(runes)
		}
		if onDelta != nil {
			if err := onDelta(string(runes[start:end])); err != nil {
				return nil, err
			}
		}
		if end < len(runes) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(m.delay):
			}
		}
	}
	return m.result(req, text), nil
}

// Complete returns the full deterministic draft without a cadence delay.
func (m *Mock) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text := m.generate(req)
	return m.result(req, text), nil
}

func (m *Mock) result(req providers.ChatRequest, text string) *providers.ChatResult {
	prompt := 0
	for _, msg := range req.Messages {
		prompt += estimateTokens(msg.Content) + 4
	}
	completion := estimateTokens(text)
	return &providers.ChatResult{
		Text:         text,
		Usage:        providers.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion},
		FinishReason: "stop",
		Provider:     m.Name(),
		Model:        m.model,
	}
}

// --- deterministic generation -------------------------------------------------

type mockSource struct {
	index   int
	title   string
	url     string
	content string
}

type mockContext struct {
	mode        string // compose | research_chat
	action      string
	instruction string
	text        string
	before      string
	after       string
	question    string
	sources     []mockSource
	history     int
}

var taskRe = regexp.MustCompile(`【任务类型】\s*([a-z]+)`)
var sourceHeadRe = regexp.MustCompile(`^\[(\d+)\]\s*《([^》]*)》(?:｜(\S+))?\s*$`)

func parseContext(messages []providers.ChatMessage) mockContext {
	ctx := mockContext{mode: "compose", action: "custom"}
	for _, msg := range messages {
		if msg.Role == "system" {
			if strings.Contains(msg.Content, markMode+"research_chat") {
				ctx.mode = "research_chat"
			}
			if mm := taskRe.FindStringSubmatch(msg.Content); mm != nil {
				ctx.action = mm[1]
			}
		}
	}
	// The user prompt body is the last user message; history messages count
	// toward "this is a conversation".
	for _, msg := range messages {
		if msg.Role == "user" {
			ctx.history++
		}
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		body := messages[i].Content
		if mm := taskRe.FindStringSubmatch(body); mm != nil {
			ctx.action = mm[1]
		}
		src, rest := splitSources(body)
		ctx.sources = src
		_ = rest
		ctx.instruction = section(body, markInstruction)
		ctx.text = section(body, markText)
		ctx.before = section(body, markBefore)
		ctx.after = section(body, markAfter)
		if ctx.mode == "research_chat" {
			if q := section(body, markQuestion); q != "" {
				ctx.question = q
			} else {
				ctx.question = stripSources(body)
			}
		}
		break
	}
	ctx.instruction = cleanValue(ctx.instruction)
	ctx.text = cleanValue(ctx.text)
	ctx.before = cleanValue(ctx.before)
	ctx.after = cleanValue(ctx.after)
	ctx.question = cleanValue(ctx.question)
	return ctx
}

// splitSources finds the 【参考资料】 section and parses numbered sources.
func splitSources(body string) ([]mockSource, string) {
	idx := strings.Index(body, markSources)
	if idx < 0 {
		return nil, body
	}
	start := idx + len(markSources)
	end := len(body)
	// Sources precede the research question in chat prompts.
	if q := strings.Index(body[start:], markQuestion); q >= 0 {
		end = start + q
	}
	if t := strings.Index(body[start:], markTask); t >= 0 && start+t < end {
		end = start + t
	}
	block := body[start:end]
	lines := strings.Split(block, "\n")
	var sources []mockSource
	cur := -1
	for _, raw := range lines {
		ln := strings.TrimSpace(raw)
		if ln == "" || ln == emptyValue {
			continue
		}
		if mm := sourceHeadRe.FindStringSubmatch(ln); mm != nil {
			idx := 0
			fmt.Sscanf(mm[1], "%d", &idx)
			sources = append(sources, mockSource{index: idx, title: mm[2], url: mm[3]})
			cur = len(sources) - 1
			continue
		}
		if cur >= 0 {
			if sources[cur].content != "" {
				sources[cur].content += " "
			}
			sources[cur].content += ln
		}
	}
	rest := body[:idx] + body[end:]
	return sources, rest
}

func stripSources(body string) string {
	src, rest := splitSources(body)
	_ = src
	return strings.TrimSpace(rest)
}

// section returns the value following a marker up to the next known marker.
func section(body, marker string) string {
	idx := strings.Index(body, marker)
	if idx < 0 {
		return ""
	}
	rest := body[idx+len(marker):]
	cut := len(rest)
	for _, m := range []string{markTask, markInstruction, markText, markBefore, markAfter, markSources, markQuestion, markMode} {
		if p := strings.Index(rest, m); p >= 0 && p < cut {
			cut = p
		}
	}
	return strings.TrimSpace(rest[:cut])
}

func cleanValue(s string) string {
	s = strings.TrimSpace(s)
	if s == emptyValue || s == "（空）" {
		return ""
	}
	return s
}

// generate builds the full deterministic demo answer.
func (m *Mock) generate(req providers.ChatRequest) string {
	ctx := parseContext(req.Messages)
	if ctx.mode == "research_chat" {
		return mockChat(ctx)
	}
	switch ctx.action {
	case "continue":
		return mockContinue(ctx)
	case "rewrite":
		return mockRewrite(ctx)
	case "polish":
		return mockPolish(ctx)
	case "outline":
		return mockOutline(ctx)
	default:
		return mockCustom(ctx)
	}
}

func mockPrefix() string { return "（演示模式）" }

func citeAll(sources []mockSource, max int) string {
	if len(sources) == 0 {
		return ""
	}
	var parts []string
	for i, s := range sources {
		if i >= max {
			break
		}
		parts = append(parts, fmt.Sprintf("[%d]", s.index))
	}
	return strings.Join(parts, "")
}

func sourceNote(sources []mockSource) string {
	if len(sources) == 0 {
		return ""
	}
	s := sources[0]
	body := snippet(s.content, 70)
	if body == "" {
		body = "其核心观点与本文讨论的主题直接相关"
	}
	return fmt.Sprintf("根据资料[%d]《%s》，%s", s.index, s.title, body)
}

func topicOf(ctx mockContext) string {
	base := ctx.text
	if base == "" {
		base = ctx.before
	}
	if base == "" {
		base = ctx.question
	}
	if base == "" {
		base = ctx.instruction
	}
	topic := lastSentence(base)
	if topic == "" {
		topic = firstSentence(base)
	}
	topic = strings.Join(strings.Fields(topic), " ")
	if topic == "" {
		return "这一主题"
	}
	return snippet(topic, 42)
}

func lastSentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	// Trim trailing whitespace.
	for len(runes) > 0 && unicode.IsSpace(runes[len(runes)-1]) {
		runes = runes[:len(runes)-1]
	}
	start := len(runes) - 1
	for start > 0 {
		r := runes[start-1]
		if strings.ContainsRune("。！？!?；;.\n", r) {
			break
		}
		start--
		if len(runes)-start >= 80 {
			break
		}
	}
	out := strings.TrimSpace(string(runes[start:]))
	out = strings.TrimLeft(out, "。！？!?；;.\n ")
	return out
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	for i, r := range runes {
		if strings.ContainsRune("。！？!?；;\n", r) && i >= 6 {
			return strings.TrimSpace(string(runes[:i+1]))
		}
	}
	return s
}

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

func mockContinue(ctx mockContext) string {
	topic := topicOf(ctx)
	src := sourceNote(ctx.sources)
	var b strings.Builder
	b.WriteString(mockPrefix())
	b.WriteString("承接上文，本段可以围绕「")
	b.WriteString(topic)
	b.WriteString("」继续展开。")
	if src != "" {
		b.WriteString(src)
		if !strings.HasSuffix(src, "。") && !strings.HasSuffix(src, "…") && !strings.HasSuffix(src, "）") {
			b.WriteString("。")
		}
		b.WriteString("这一材料提示我们，进一步讨论时需要把论点建立在可核查的依据之上。")
	} else {
		b.WriteString("可以先明确核心判断，再用具体材料加以支撑，使论证从前提自然过渡到结论。")
	}
	b.WriteString("\n\n")
	b.WriteString("具体而言，可先界定关键概念的内涵与外延，再结合典型例子说明其作用机制；随后补充可能的反例或边界条件，以体现论证的审慎与完整。行文上宜与前文保持同一视角，避免重复已经陈述的内容，并在段末自然引出后文的讨论。")
	if extra := citeAll(ctx.sources, 3); extra != "" && len(ctx.sources) > 1 {
		b.WriteString("\n\n若需要更充分的论据，可对照")
		b.WriteString(extra)
		b.WriteString("所对应的资料进一步展开。")
	}
	if ctx.after != "" {
		b.WriteString("\n\n（过渡提示：后文将转向「")
		b.WriteString(snippet(ctx.after, 30))
		b.WriteString("」，本段结尾可为此留出衔接。）")
	}
	return b.String()
}

func mockRewrite(ctx mockContext) string {
	topic := topicOf(ctx)
	original := ctx.text
	if original == "" {
		original = ctx.before
	}
	rewritten := lightRewrite(original)
	if rewritten == "" {
		rewritten = "原文内容为空，请提供需要改写的文字。"
	}
	var b strings.Builder
	b.WriteString(mockPrefix())
	if ctx.instruction != "" {
		b.WriteString("按照「")
		b.WriteString(snippet(ctx.instruction, 60))
		b.WriteString("」的要求，改写如下：\n\n")
	} else {
		b.WriteString("在保持原意的前提下，使表达更清晰、逻辑更连贯：\n\n")
	}
	b.WriteString(rewritten)
	if len(ctx.sources) > 0 {
		b.WriteString("\n\n")
		b.WriteString(sourceNote(ctx.sources))
		b.WriteString("，这一表述可与资料[")
		b.WriteString(fmt.Sprintf("%d", ctx.sources[0].index))
		b.WriteString("]相互印证。")
	}
	_ = topic
	return b.String()
}

func mockPolish(ctx mockContext) string {
	original := ctx.text
	if original == "" {
		original = ctx.before
	}
	polished := lightPolish(original)
	if polished == "" {
		polished = "原文内容为空，请提供需要润色的文字。"
	}
	var b strings.Builder
	b.WriteString(mockPrefix())
	b.WriteString("润色后的文字：\n\n")
	b.WriteString(polished)
	if len(ctx.sources) > 0 {
		b.WriteString("\n\n")
		b.WriteString(sourceNote(ctx.sources))
		b.WriteString("。")
	}
	return b.String()
}

func mockOutline(ctx mockContext) string {
	topic := topicOf(ctx)
	var b strings.Builder
	b.WriteString(mockPrefix())
	b.WriteString("以下为围绕「")
	b.WriteString(topic)
	b.WriteString("」整理的结构化提纲：\n\n")
	b.WriteString("一、引言：问题的提出与研究意义\n")
	b.WriteString("  1. 研究背景与核心问题\n")
	b.WriteString("  2. 本文的切入点与论证目标\n\n")
	b.WriteString("二、概念界定与理论基础\n")
	b.WriteString("  1. 核心概念的界定\n")
	b.WriteString("  2. 相关理论与既有研究述评")
	if len(ctx.sources) > 0 {
		b.WriteString("（可参考资料")
		b.WriteString(citeAll(ctx.sources, 3))
		b.WriteString("）")
	}
	b.WriteString("\n\n")
	b.WriteString("三、现状与问题分析\n")
	b.WriteString("  1. 主要表现与成因\n")
	b.WriteString("  2. 已有解释的不足\n\n")
	b.WriteString("四、对策与建议\n")
	b.WriteString("  1. 针对成因的改进路径\n")
	b.WriteString("  2. 实施条件与可能的风险\n\n")
	b.WriteString("五、结论与展望\n")
	b.WriteString("  1. 主要结论\n")
	b.WriteString("  2. 尚未解决的问题与后续方向\n\n")
	if len(ctx.sources) > 0 {
		s := ctx.sources[0]
		b.WriteString("写作提示：在各节展开时可引用")
		b.WriteString(citeAll(ctx.sources, 3))
		b.WriteString("作为论据；其中资料[")
		b.WriteString(fmt.Sprintf("%d", s.index))
		b.WriteString("]《")
		b.WriteString(s.title)
		b.WriteString("》与第二部分关系最密切。")
	} else {
		b.WriteString("写作提示：可结合具体文献为各部分补充论据；本提纲为演示模式生成的框架，接入真实模型后可进一步细化。")
	}
	if ctx.instruction != "" {
		b.WriteString("\n\n（已尽量遵循要求：「")
		b.WriteString(snippet(ctx.instruction, 40))
		b.WriteString("」）")
	}
	return b.String()
}

func mockCustom(ctx mockContext) string {
	topic := topicOf(ctx)
	var b strings.Builder
	b.WriteString(mockPrefix())
	b.WriteString("按照你的要求「")
	b.WriteString(snippet(ctx.instruction, 60))
	b.WriteString("」，给出如下初稿：\n\n")
	b.WriteString("围绕「")
	b.WriteString(topic)
	b.WriteString("」，可以从概念、依据与影响三个层面展开。首先，明确讨论对象的内涵与范围，避免概念泛化；其次，梳理可核查的证据与已有研究，说明结论的适用条件；最后，结合具体情境提出可操作的建议，并指出仍需进一步验证的问题。")
	if len(ctx.sources) > 0 {
		b.WriteString("\n\n")
		b.WriteString(sourceNote(ctx.sources))
		b.WriteString("。因此，在正式行文中可以将")
		b.WriteString(citeAll(ctx.sources, 3))
		b.WriteString("作为论据，并注明来源以便读者核对。")
	}
	b.WriteString("\n\n如需调整篇幅、语气或结构，可以继续说明具体要求。")
	return b.String()
}

func mockChat(ctx mockContext) string {
	q := ctx.question
	if q == "" {
		q = "你提出的问题"
	}
	topic := snippet(q, 50)
	var b strings.Builder
	b.WriteString(mockPrefix())
	b.WriteString("关于「")
	b.WriteString(topic)
	b.WriteString("」，可以从以下几个方面来梳理：\n\n")
	b.WriteString("1. **核心概念**：先明确问题中的关键术语所指为何，并区分容易混淆的近义概念。概念界定清楚之后，后续的讨论才有共同的参照。\n")
	b.WriteString("2. **依据与证据**：")
	if len(ctx.sources) > 0 {
		b.WriteString(sourceNote(ctx.sources))
		b.WriteString("。")
		if len(ctx.sources) > 1 {
			b.WriteString("此外，")
			b.WriteString(fmt.Sprintf("资料[%d]《%s》", ctx.sources[1].index, ctx.sources[1].title))
			b.WriteString("从另一个角度补充了相关论据，可与前一条资料对照阅读。")
		}
		b.WriteString("在引用上述资料时，建议核对原文的上下文与发表信息。")
	} else {
		b.WriteString("当前没有检索到可直接引用的知识库或网页资料。以下回答仅基于问题本身作一般性的梳理，具体结论请以原始文献为准。")
	}
	b.WriteString("\n3. **进一步探讨**：可以从正反两方面评估不同观点，说明各自的适用条件，并指出目前证据尚不充分之处。")
	if ctx.history > 1 {
		b.WriteString("结合此前对话中已经讨论的内容，可以在既有结论的基础上继续追问，而不必重复已经达成的共识。")
	}
	b.WriteString("\n\n")
	b.WriteString("需要说明的是，以上内容由内置演示模型生成，用于展示产品流程；接入真实模型与知识库后，回答将基于实际检索到的资料并给出更具体的论证。")
	if len(ctx.sources) > 0 {
		b.WriteString("引用标注：")
		b.WriteString(citeAll(ctx.sources, 5))
		b.WriteString("。")
	}
	return b.String()
}

// lightRewrite applies deterministic, conservative edits so the demo rewrite
// stays recognizably tied to the user's original text.
func lightRewrite(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	repl := strings.NewReplacer(
		"但是", "然而",
		"所以", "因此",
		"因为", "由于",
		"而且", "此外",
		"非常", "尤为",
		"很多", "诸多",
		"可以看出", "由此可见",
		"我觉得", "本文认为",
		"我们认为", "本文认为",
	)
	return repl.Replace(s)
}

// lightPolish tightens a few common phrases without changing meaning.
func lightPolish(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	repl := strings.NewReplacer(
		"但是", "然而",
		"所以", "因此",
		"非常", "十分",
		"很多", "较多",
		"进行了", "开展了",
		"总而言之", "总之",
		"与此同时", "同时",
	)
	return repl.Replace(s)
}
