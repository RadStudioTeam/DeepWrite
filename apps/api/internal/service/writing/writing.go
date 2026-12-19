// Package writing holds the pure business logic of AI writing: request
// validation, prompt construction for each compose action and the research
// chat, token estimation and cost arithmetic. It depends only on the provider
// ports, so it can be unit-tested without HTTP, store or cache.
package writing

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"deepwrite/api/internal/providers"
)

// Compose actions (API.md).
const (
	ActionContinue = "continue"
	ActionRewrite  = "rewrite"
	ActionPolish   = "polish"
	ActionOutline  = "outline"
	ActionCustom   = "custom"
)

// Validation limits from API.md plus conversation-derived bounds.
const (
	MaxInstructionRunes = 2000
	MaxComposeTextRunes = 12000
	MaxContextRunes     = 8000
	MaxChatMessageRunes = 8000
	MaxKBIDs            = 10

	MinMaxTokens = 64
	MaxMaxTokens = 2000

	DefaultMaxTokensCompose = 800
	DefaultMaxTokensOutline = 1200
	DefaultMaxTokensRewrite = 1000
	DefaultMaxTokensPolish  = 1000
	DefaultMaxTokensChat    = 1400
)

// Prompt-budget guards so a prompt stays bounded even with many sources.
const (
	maxSourceContentRunes = 900
	maxTotalSourceRunes   = 14000
	maxHistoryMessages    = 10
	maxHistoryRunesEach   = 1500
	maxHistoryRunesTotal  = 8000
)

// ValidationError is a user-facing validation failure. The HTTP layer maps it
// to 400 validation_error.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// IsValidation reports whether err is a ValidationError.
func IsValidation(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}

func invalid(field, msg string) error {
	return &ValidationError{Field: field, Message: msg}
}

// Source is one numbered reference injected into a prompt (RAG chunk or web
// result).
type Source struct {
	Index   int
	Title   string
	URL     string
	Content string
}

// ReferenceHint is one bibliographic entry from the space's reference library,
// surfaced to the model so it can cite real \cite{key} entries.
type ReferenceHint struct {
	Key     string
	Summary string
}

// ComposeInput is the validated compose request.
type ComposeInput struct {
	Action         string
	Instruction    string
	Text           string
	ContextBefore  string
	ContextAfter   string
	DocumentID     string
	KBIDs          []string
	UseSearch      bool
	MaxTokens      int
	ReferenceHints []ReferenceHint
}

// ChatInput is the validated chat request.
type ChatInput struct {
	ConversationID string
	Message        string
	KBIDs          []string
	UseSearch      bool
	MaxTokens      int
}

// NormalizeCompose validates a compose request and fills defaults. It mutates
// in (trimmed action, default max_tokens).
func NormalizeCompose(in *ComposeInput) error {
	in.Action = strings.ToLower(strings.TrimSpace(in.Action))
	switch in.Action {
	case ActionContinue, ActionRewrite, ActionPolish, ActionOutline, ActionCustom:
	default:
		return invalid("action", "不支持的写作操作")
	}
	if n := utf8.RuneCountInString(in.Instruction); n > MaxInstructionRunes {
		return invalid("instruction", "写作要求不能超过 2000 字")
	}
	if n := utf8.RuneCountInString(in.Text); n > MaxComposeTextRunes {
		return invalid("text", "选中文本不能超过 12000 字")
	}
	if n := utf8.RuneCountInString(in.ContextBefore); n > MaxContextRunes {
		return invalid("context_before", "光标前文不能超过 8000 字")
	}
	if n := utf8.RuneCountInString(in.ContextAfter); n > MaxContextRunes {
		return invalid("context_after", "光标后文不能超过 8000 字")
	}
	if len(in.KBIDs) > MaxKBIDs {
		return invalid("kb_ids", "最多同时选择 10 个知识库")
	}
	if in.MaxTokens == 0 {
		switch in.Action {
		case ActionOutline:
			in.MaxTokens = DefaultMaxTokensOutline
		case ActionRewrite, ActionPolish:
			in.MaxTokens = DefaultMaxTokensRewrite
		default:
			in.MaxTokens = DefaultMaxTokensCompose
		}
	} else if in.MaxTokens < MinMaxTokens || in.MaxTokens > MaxMaxTokens {
		return invalid("max_tokens", "max_tokens 需在 64–2000 之间")
	}
	instruction := strings.TrimSpace(in.Instruction)
	text := strings.TrimSpace(in.Text)
	hasContext := strings.TrimSpace(in.ContextBefore) != "" || strings.TrimSpace(in.ContextAfter) != ""
	switch in.Action {
	case ActionCustom:
		if instruction == "" {
			return invalid("instruction", "请填写自定义写作要求")
		}
	case ActionRewrite, ActionPolish:
		if text == "" {
			return invalid("text", "请先选中需要处理的文字")
		}
	case ActionContinue:
		if text == "" && !hasContext && instruction == "" {
			return invalid("text", "请提供需要续写的内容")
		}
	case ActionOutline:
		if text == "" && instruction == "" {
			return invalid("text", "请提供需要整理成提纲的内容")
		}
	}
	return nil
}

// NormalizeChat validates a chat request and fills the default max_tokens.
func NormalizeChat(in *ChatInput) error {
	if strings.TrimSpace(in.Message) == "" {
		return invalid("message", "请输入研究问题")
	}
	if n := utf8.RuneCountInString(in.Message); n > MaxChatMessageRunes {
		return invalid("message", "问题不能超过 8000 字")
	}
	if len(in.KBIDs) > MaxKBIDs {
		return invalid("kb_ids", "最多同时选择 10 个知识库")
	}
	if in.MaxTokens == 0 {
		in.MaxTokens = DefaultMaxTokensChat
	} else if in.MaxTokens < MinMaxTokens || in.MaxTokens > MaxMaxTokens {
		return invalid("max_tokens", "max_tokens 需在 64–2000 之间")
	}
	return nil
}

// ChatTitle derives a new conversation title from the first 40 characters of
// the first message.
func ChatTitle(message string) string {
	title := strings.Join(strings.Fields(message), " ")
	if title == "" {
		return "新对话"
	}
	r := []rune(title)
	if len(r) > 40 {
		r = r[:40]
	}
	return strings.TrimSpace(string(r))
}

// --- prompts -----------------------------------------------------------------

const composeSystemPrompt = `你是 DeepWrite 的学术写作助手，负责帮助用户完成论文、研究笔记与学术文档的写作任务。文档正文采用 LaTeX 源码编辑，请严格遵守以下规则：
1. 只输出可以直接插入文档正文的 LaTeX 片段（例如 \section{...}、\subsection{...}、\textbf{...}、\textit{...}、\begin{itemize}...\end{itemize}、行内公式 $...$、行间公式 \[...\]）；不要输出 \documentclass、\usepackage 等导言区，不要输出 Markdown 代码围栏、寒暄、解释或“以下是”之类的引导语。
2. 如果提供了【参考资料】，只能将其作为事实与论据来源；引用时在相关句末用 [n] 标注资料编号（n 为资料编号）。不得编造资料、数据、文献或作者；资料不足时请明确说明，不要虚构。
3. 不要大段复制参考资料原文；需要引用时请用自己的语言概括并标注 [n]。
4. 保持学术写作的严谨、克制与连贯；使用与用户输入相同的语言作答（用户用中文则用中文，用英文则用英文）。
5. 不要输出 Markdown 语法（如 **加粗**、# 标题、- 列表）；正文中的 %、&、_、# 等特殊字符请按 LaTeX 规则转义。
6. 如果【可引用文献库】列出了文献，正文需要引用文献时请使用 \cite{键名}（多个键用逗号分隔，例如 \cite{smith2024} 或 \cite{smith2024,lee2023}）；只能引用列出的键名，不得编造键名、作者或条目。文献库为空或未列出时不要输出 \cite。
【模式】compose`

const chatSystemPrompt = `你是 DeepWrite 的研究助手，负责基于用户的知识库资料与检索结果回答研究问题。请严格遵守以下规则：
1. 优先依据【参考资料】作答，引用时在相关句末用 [n] 标注资料编号（n 为资料编号）。不得编造资料、数据、文献或作者；资料不足时明确说明，并区分“资料显示”与“一般性推断”。
2. 不要大段复制参考资料原文；请用自己的语言概括并标注 [n]。
3. 回答结构清晰、论证审慎，使用与用户提问相同的语言（用户用中文则用中文，用英文则用英文）。
4. 如果没有任何参考资料，请说明当前没有检索到可引用的资料，再给出一般性的分析。
【模式】research_chat`

const noReferenceMarker = "（无）"

// actionGuidance is the per-action instruction appended to the compose prompt.
func actionGuidance(action string) string {
	switch action {
	case ActionContinue:
		return "请紧接【光标前文】（若为空则以【待处理文本】为准）续写一段内容，与上文语气、视角和论证脉络保持一致，不要重复已有文字。"
	case ActionRewrite:
		return "请改写【待处理文本】，在保持原意的基础上使表达更清晰、逻辑更连贯；如【写作要求】有额外要求，请一并遵循。"
	case ActionPolish:
		return "请润色【待处理文本】，在不改变原意的前提下使语言更准确、简洁、流畅；如【写作要求】有额外说明，请一并遵循。"
	case ActionOutline:
		return "请根据【待处理文本】或【写作要求】整理出一份层次清晰、可直接用于写作的结构化提纲（使用 \\section{...}、\\subsection{...} 与 \\begin{enumerate}...\\end{enumerate} 等 LaTeX 结构），各条目应具体、可执行。"
	case ActionCustom:
		return "请严格按照【写作要求】完成写作任务；如同时提供了【待处理文本】，请以其为素材处理。"
	default:
		return "请完成用户的写作任务。"
	}
}

// ComposeMessages builds the chat messages for a compose request.
func ComposeMessages(in ComposeInput, sources []Source) []providers.ChatMessage {
	var user strings.Builder
	user.WriteString("【任务类型】")
	user.WriteString(in.Action)
	user.WriteString("\n【写作要求】")
	user.WriteString(orNone(in.Instruction))
	user.WriteString("\n【待处理文本】")
	user.WriteString(orNone(in.Text))
	user.WriteString("\n【光标前文】")
	user.WriteString(orNone(in.ContextBefore))
	user.WriteString("\n【光标后文】")
	user.WriteString(orNone(in.ContextAfter))
	user.WriteString("\n")
	user.WriteString(sourcesBlock(sources))
	user.WriteString("\n")
	user.WriteString(referencesBlock(in.ReferenceHints))

	system := composeSystemPrompt + "\n【任务类型】" + in.Action + "\n" + actionGuidance(in.Action)
	return []providers.ChatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: user.String()},
	}
}

// ChatMessages builds the chat messages for a research-chat turn: system
// prompt, bounded history, then the current question with numbered sources.
func ChatMessages(history []providers.ChatMessage, message string, sources []Source) []providers.ChatMessage {
	msgs := make([]providers.ChatMessage, 0, len(history)+2)
	msgs = append(msgs, providers.ChatMessage{Role: "system", Content: chatSystemPrompt})
	msgs = append(msgs, trimHistory(history)...)
	var user strings.Builder
	user.WriteString(sourcesBlock(sources))
	user.WriteString("\n【研究问题】\n")
	user.WriteString(strings.TrimSpace(message))
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: user.String()})
	return msgs
}

// trimHistory bounds history to the last maxHistoryMessages messages and a
// total rune budget. It drops leading assistant messages so the dialogue
// starts with a user turn, and drops the oldest messages first when over
// budget.
func trimHistory(history []providers.ChatMessage) []providers.ChatMessage {
	if len(history) == 0 {
		return nil
	}
	start := 0
	if len(history) > maxHistoryMessages {
		start = len(history) - maxHistoryMessages
	}
	h := make([]providers.ChatMessage, 0, len(history)-start)
	for _, m := range history[start:] {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		h = append(h, providers.ChatMessage{Role: m.Role, Content: TruncateRunes(m.Content, maxHistoryRunesEach)})
	}
	// Drop a leading assistant message (keep strict user/assistant alternation).
	for len(h) > 0 && h[0].Role != "user" {
		h = h[1:]
	}
	// Enforce the total budget by dropping from the front.
	total := 0
	for _, m := range h {
		total += utf8.RuneCountInString(m.Content)
	}
	for len(h) > 1 && total > maxHistoryRunesTotal {
		total -= utf8.RuneCountInString(h[0].Content)
		h = h[1:]
		for len(h) > 0 && h[0].Role != "user" {
			total -= utf8.RuneCountInString(h[0].Content)
			h = h[1:]
		}
	}
	return h
}

// sourcesBlock renders the 【参考资料】 section with numbered sources. Long
// source bodies are truncated, and the total size is capped.
func sourcesBlock(sources []Source) string {
	var b strings.Builder
	b.WriteString("【参考资料】\n")
	if len(sources) == 0 {
		b.WriteString(noReferenceMarker)
		return b.String()
	}
	budget := maxTotalSourceRunes
	for _, s := range sources {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "未命名资料"
		}
		head := fmt.Sprintf("[%d] 《%s》", s.Index, title)
		if s.URL != "" {
			head += "｜" + s.URL
		}
		head += "\n"
		body := strings.Join(strings.Fields(s.Content), " ")
		body = TruncateRunes(body, maxSourceContentRunes)
		// Ensure at least the heading line is present; truncate the body to
		// the remaining budget.
		remaining := budget - utf8.RuneCountInString(head) - 1
		if remaining <= 0 {
			break
		}
		if utf8.RuneCountInString(body) > remaining {
			body = TruncateRunes(body, remaining)
		}
		b.WriteString(head)
		b.WriteString(body)
		b.WriteString("\n\n")
		budget -= utf8.RuneCountInString(head) + utf8.RuneCountInString(body) + 2
	}
	return strings.TrimRight(b.String(), "\n")
}

const (
	maxReferenceSummaryRunes = 240
	maxTotalReferenceRunes   = 6000
)

// referencesBlock renders the 【可引用文献库】 section listing citation keys the
// model may cite with \cite{key}. Total size and per-entry length are bounded.
func referencesBlock(hints []ReferenceHint) string {
	var b strings.Builder
	b.WriteString("【可引用文献库】\n")
	if len(hints) == 0 {
		b.WriteString(noReferenceMarker)
		return b.String()
	}
	budget := maxTotalReferenceRunes
	for _, h := range hints {
		key := strings.TrimSpace(h.Key)
		if key == "" {
			continue
		}
		summary := strings.Join(strings.Fields(h.Summary), " ")
		summary = TruncateRunes(summary, maxReferenceSummaryRunes)
		line := "- " + key
		if summary != "" {
			line += "：" + summary
		}
		line += "\n"
		if utf8.RuneCountInString(line) > budget {
			break
		}
		b.WriteString(line)
		budget -= utf8.RuneCountInString(line)
	}
	if strings.TrimSpace(b.String()) == "【可引用文献库】" {
		b.WriteString(noReferenceMarker)
	}
	return strings.TrimRight(b.String(), "\n")
}

func orNone(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return noReferenceMarker
	}
	return s
}

// TruncateRunes returns at most n runes of s.
func TruncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// --- token estimation & cost -------------------------------------------------

// EstimateTokens approximates token usage (API.md): CJK ≈ 1 token per
// character, other non-space characters ≈ 4 characters per token.
func EstimateTokens(s string) int {
	cjk := 0
	other := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r), unicode.Is(unicode.Hangul, r):
			cjk++
		case unicode.IsSpace(r):
		default:
			other++
		}
	}
	tokens := cjk + (other+3)/4
	if tokens == 0 && strings.TrimSpace(s) != "" {
		tokens = 1
	}
	return tokens
}

// EstimateMessagesTokens estimates the prompt size of chat messages,
// including a small per-message overhead for chat framing.
func EstimateMessagesTokens(messages []providers.ChatMessage) int {
	total := 0
	for _, m := range messages {
		total += EstimateTokens(m.Content) + 4
	}
	return total
}

// EstimateTotalTokens estimates prompt + completion tokens for a call.
func EstimateTotalTokens(messages []providers.ChatMessage, maxTokens int) int {
	return EstimateMessagesTokens(messages) + maxTokens
}

// CostMicros computes USD micro-units: prompt*input_price + completion*
// output_price, where prices are USD per 1M tokens. t is the timezone name
// parameter is intentionally absent: the formula is pure.
func CostMicros(promptTokens, completionTokens int, inputPricePerM, outputPricePerM float64) int64 {
	v := float64(promptTokens)*inputPricePerM + float64(completionTokens)*outputPricePerM
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return int64(math.Round(v))
}

// EmbedCostMicros computes the cost of an embedding call.
func EmbedCostMicros(tokens int, inputPricePerM float64) int64 {
	return CostMicros(tokens, 0, inputPricePerM, 0)
}
