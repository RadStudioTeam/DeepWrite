package writing

import (
	"strings"
	"testing"
	"unicode/utf8"

	"deepwrite/api/internal/providers"
)

func TestComposeMessagesReferenceHints(t *testing.T) {
	msgs := ComposeMessages(ComposeInput{
		Action:      ActionCustom,
		Instruction: "写一段",
		ReferenceHints: []ReferenceHint{
			{Key: "smith2024", Summary: "John Smith (2024) Attention"},
			{Key: "lee2023", Summary: strings.Repeat("长", 400)},
		},
	}, nil)
	if len(msgs) != 2 {
		t.Fatalf("got %d messages", len(msgs))
	}
	if !strings.Contains(msgs[0].Content, `\cite{`) {
		t.Fatalf("system prompt missing cite instruction: %s", msgs[0].Content)
	}
	user := msgs[1].Content
	if !strings.Contains(user, "【可引用文献库】") || !strings.Contains(user, "- smith2024：John Smith (2024) Attention") || !strings.Contains(user, "- lee2023：") {
		t.Fatalf("user prompt missing reference hints: %s", user)
	}
	if utf8.RuneCountInString(user) > MaxComposeTextRunes+maxTotalReferenceRunes+maxTotalSourceRunes+2000 {
		t.Fatalf("reference block not bounded: %d runes", utf8.RuneCountInString(user))
	}
	// Empty library still renders the section with the explicit no-reference marker.
	empty := ComposeMessages(ComposeInput{Action: ActionCustom, Instruction: "x"}, nil)
	if !strings.Contains(empty[1].Content, "【可引用文献库】\n（无）") {
		t.Fatalf("empty reference block missing marker: %s", empty[1].Content)
	}
}

func TestNormalizeComposeDefaultsAndValidation(t *testing.T) {
	defaults := map[string]int{
		ActionContinue: 800,
		ActionCustom:   800,
		ActionOutline:  1200,
		ActionRewrite:  1000,
		ActionPolish:   1000,
	}
	for action, want := range defaults {
		in := ComposeInput{Action: action, Instruction: "写点东西", Text: "原文内容", ContextBefore: "前文"}
		if err := NormalizeCompose(&in); err != nil {
			t.Errorf("%s: unexpected validation error: %v", action, err)
			continue
		}
		if in.MaxTokens != want {
			t.Errorf("%s: default max_tokens = %d, want %d", action, in.MaxTokens, want)
		}
	}
	// Explicit max_tokens within [64,2000] is preserved; trimming is applied.
	in := ComposeInput{Action: "  REWRITE ", Text: "原文", MaxTokens: 2000}
	if err := NormalizeCompose(&in); err != nil || in.Action != ActionRewrite || in.MaxTokens != 2000 {
		t.Errorf("explicit max_tokens: %+v err=%v", in, err)
	}
	in = ComposeInput{Action: ActionContinue, ContextBefore: "前文", MaxTokens: 64}
	if err := NormalizeCompose(&in); err != nil || in.MaxTokens != 64 {
		t.Errorf("min max_tokens should be valid: %+v err=%v", in, err)
	}

	invalid := []struct {
		name string
		in   ComposeInput
	}{
		{"unknown action", ComposeInput{Action: "translate", Text: "x"}},
		{"custom without instruction", ComposeInput{Action: ActionCustom}},
		{"custom with blank instruction", ComposeInput{Action: ActionCustom, Instruction: "   "}},
		{"rewrite without text", ComposeInput{Action: ActionRewrite, Instruction: "改"}},
		{"polish without text", ComposeInput{Action: ActionPolish}},
		{"continue with nothing", ComposeInput{Action: ActionContinue}},
		{"outline with nothing", ComposeInput{Action: ActionOutline}},
		{"instruction too long", ComposeInput{Action: ActionCustom, Instruction: strings.Repeat("长", MaxInstructionRunes+1)}},
		{"text too long", ComposeInput{Action: ActionRewrite, Text: strings.Repeat("长", MaxComposeTextRunes+1)}},
		{"context_before too long", ComposeInput{Action: ActionContinue, ContextBefore: strings.Repeat("长", MaxContextRunes+1)}},
		{"context_after too long", ComposeInput{Action: ActionContinue, ContextAfter: strings.Repeat("长", MaxContextRunes+1)}},
		{"too many kb ids", ComposeInput{Action: ActionCustom, Instruction: "x", KBIDs: make([]string, MaxKBIDs+1)}},
		{"max_tokens below min", ComposeInput{Action: ActionContinue, ContextBefore: "前文", MaxTokens: 63}},
		{"max_tokens above max", ComposeInput{Action: ActionContinue, ContextBefore: "前文", MaxTokens: 2001}},
	}
	for _, tc := range invalid {
		err := NormalizeCompose(&tc.in)
		if err == nil {
			t.Errorf("%s: expected a validation error", tc.name)
			continue
		}
		if !IsValidation(err) {
			t.Errorf("%s: error %v is not a ValidationError", tc.name, err)
		}
	}
	// Boundary lengths are accepted.
	ok := ComposeInput{Action: ActionRewrite, Text: strings.Repeat("长", MaxComposeTextRunes), Instruction: strings.Repeat("长", MaxInstructionRunes)}
	if err := NormalizeCompose(&ok); err != nil {
		t.Errorf("boundary lengths should be accepted: %v", err)
	}
}

func TestNormalizeChat(t *testing.T) {
	in := ChatInput{Message: "研究问题"}
	if err := NormalizeChat(&in); err != nil || in.MaxTokens != 1400 {
		t.Fatalf("chat default: %+v err=%v", in, err)
	}
	for _, msg := range []string{"", "   ", "\n\t"} {
		in := ChatInput{Message: msg}
		if err := NormalizeChat(&in); err == nil || !IsValidation(err) {
			t.Errorf("blank message %q should be a validation error", msg)
		}
	}
	in = ChatInput{Message: strings.Repeat("长", MaxChatMessageRunes+1)}
	if err := NormalizeChat(&in); err == nil {
		t.Errorf("message over limit should fail")
	}
	in = ChatInput{Message: "hi", KBIDs: make([]string, MaxKBIDs+1)}
	if err := NormalizeChat(&in); err == nil {
		t.Errorf("too many kb ids should fail")
	}
	in = ChatInput{Message: "hi", MaxTokens: 10}
	if err := NormalizeChat(&in); err == nil {
		t.Errorf("max_tokens below 64 should fail")
	}
	in = ChatInput{Message: "hi", MaxTokens: 2000}
	if err := NormalizeChat(&in); err != nil || in.MaxTokens != 2000 {
		t.Errorf("max_tokens 2000 should pass: %v", err)
	}
}

func TestChatTitle(t *testing.T) {
	if got := ChatTitle("  注意力机制\n是什么？  "); got != "注意力机制 是什么？" {
		t.Errorf("ChatTitle = %q", got)
	}
	if got := ChatTitle("   "); got != "新对话" {
		t.Errorf("blank title = %q", got)
	}
	long := strings.Repeat("研", 45)
	got := ChatTitle(long)
	if utf8.RuneCountInString(got) != 40 || got != strings.Repeat("研", 40) {
		t.Errorf("ChatTitle truncation = %q (%d runes)", got, utf8.RuneCountInString(got))
	}
	// Rune-aware, not byte-aware.
	mixed := "AI" + strings.Repeat("教", 40) + "育"
	if n := utf8.RuneCountInString(ChatTitle(mixed)); n != 40 {
		t.Errorf("mixed ChatTitle runes = %d, want 40", n)
	}
}

func TestComposeMessagesPromptShape(t *testing.T) {
	in := ComposeInput{
		Action:        ActionCustom,
		Instruction:   "写一段引言",
		Text:          "待处理文本",
		ContextBefore: "光标前文",
		ContextAfter:  "光标后文",
		MaxTokens:     800,
	}
	sources := []Source{
		{Index: 1, Title: "资料一", Content: "第一份资料的内容。"},
		{Index: 2, Title: "资料二", URL: "https://example.com/2", Content: "第二份资料的内容。"},
	}
	msgs := ComposeMessages(in, sources)
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[1].Role != "user" {
		t.Fatalf("unexpected message roles: %+v", msgs)
	}
	sys := msgs[0].Content
	for _, want := range []string{"【模式】compose", "【任务类型】custom", "不得编造", "[n]", "【任务类型】custom", "LaTeX", `\section`} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
	if strings.Contains(sys, "不要输出 Markdown 代码围栏或多余标题") {
		t.Errorf("system prompt still contains the pre-LaTeX instruction")
	}
	user := msgs[1].Content
	for _, want := range []string{
		"【任务类型】custom", "【写作要求】写一段引言", "【待处理文本】待处理文本",
		"【光标前文】光标前文", "【光标后文】光标后文", "【参考资料】",
		"[1] 《资料一》\n第一份资料的内容。", "[2] 《资料二》｜https://example.com/2\n第二份资料的内容。",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("user prompt missing %q\ngot:\n%s", want, user)
		}
	}

	// Empty values become the explicit empty marker; no sources marker.
	msgs = ComposeMessages(ComposeInput{Action: ActionContinue, MaxTokens: 800}, nil)
	user = msgs[1].Content
	if !strings.Contains(user, "【写作要求】（无）") || !strings.Contains(user, "【参考资料】\n（无）") {
		t.Errorf("empty fields not marked: %s", user)
	}
	if strings.Contains(user, "[1] 《") {
		t.Errorf("no sources should not render numbered sources")
	}
	// Action guidance is injected per action.
	guidance := map[string]string{
		ActionContinue: "续写",
		ActionRewrite:  "改写",
		ActionPolish:   "润色",
		ActionOutline:  "提纲",
		ActionCustom:   "写作要求",
	}
	for action, want := range guidance {
		sys := ComposeMessages(ComposeInput{Action: action, MaxTokens: 800}, nil)[0].Content
		if !strings.Contains(sys, want) {
			t.Errorf("%s system prompt should guide with %q", action, want)
		}
	}
}

func TestChatMessagesHistoryAndSources(t *testing.T) {
	sources := []Source{{Index: 1, Title: "资料一", Content: "资料内容"}}
	history := []providers.ChatMessage{
		{Role: "assistant", Content: "孤立的助手消息应被丢弃"},
		{Role: "user", Content: "问题一"},
		{Role: "assistant", Content: "回答一"},
	}
	msgs := ChatMessages(history, "问题二", sources)
	if msgs[0].Role != "system" || !strings.Contains(msgs[0].Content, "【模式】research_chat") {
		t.Fatalf("bad chat system prompt: %+v", msgs[0])
	}
	if msgs[1].Role != "user" || msgs[1].Content != "问题一" {
		t.Fatalf("leading assistant message should be dropped: %+v", msgs[1])
	}
	if msgs[2].Role != "assistant" || msgs[2].Content != "回答一" {
		t.Fatalf("history not preserved: %+v", msgs[2])
	}
	last := msgs[len(msgs)-1]
	if last.Role != "user" || !strings.Contains(last.Content, "【参考资料】") || !strings.Contains(last.Content, "[1] 《资料一》") || !strings.Contains(last.Content, "【研究问题】\n问题二") {
		t.Fatalf("final user message malformed: %s", last.Content)
	}

	// History is bounded to the last 10 messages and keeps user/assistant
	// alternation; long messages are truncated.
	var long []providers.ChatMessage
	for i := 0; i < 20; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		long = append(long, providers.ChatMessage{Role: role, Content: strings.Repeat("长", 5000)})
	}
	trimmed := trimHistory(long)
	if len(trimmed) > 10 {
		t.Fatalf("history not bounded: %d messages", len(trimmed))
	}
	total := 0
	for i, m := range trimmed {
		if n := utf8.RuneCountInString(m.Content); n > maxHistoryRunesEach {
			t.Errorf("history message %d has %d runes, want <= %d", i, n, maxHistoryRunesEach)
		}
		total += utf8.RuneCountInString(m.Content)
		if i == 0 && m.Role != "user" {
			t.Errorf("trimmed history must start with a user message")
		}
	}
	if total > maxHistoryRunesTotal {
		t.Errorf("history total %d exceeds budget %d", total, maxHistoryRunesTotal)
	}
	if got := trimHistory(nil); got != nil {
		t.Errorf("empty history should stay empty, got %v", got)
	}
}

func TestSourcesBlockIsBounded(t *testing.T) {
	// A source body longer than the per-source limit is truncated; with many
	// sources the whole block stays within the total budget (+ headings).
	var sources []Source
	for i := 1; i <= 20; i++ {
		sources = append(sources, Source{Index: i, Title: "很长的资料标题" + strings.Repeat("题", 30), Content: strings.Repeat("内容", 2000)})
	}
	block := sourcesBlock(sources)
	if n := utf8.RuneCountInString(block); n > maxTotalSourceRunes+800 {
		t.Errorf("sources block has %d runes, want bounded near %d", n, maxTotalSourceRunes)
	}
	if !strings.Contains(block, "[1]") || !strings.Contains(block, "[2]") {
		t.Errorf("leading sources should be present")
	}
	// A single long source keeps its heading and is capped.
	one := sourcesBlock([]Source{{Index: 1, Title: "标题", Content: strings.Repeat("字", 5000)}})
	if !strings.Contains(one, "[1] 《标题》") {
		t.Errorf("single source heading missing")
	}
	if n := utf8.RuneCountInString(one); n > maxSourceContentRunes+40 {
		t.Errorf("single source not truncated: %d runes", n)
	}
	// No sources -> the explicit empty marker.
	if got := sourcesBlock(nil); got != "【参考资料】\n（无）" {
		t.Errorf("empty sources block = %q", got)
	}
}

func TestTokenEstimationAndCost(t *testing.T) {
	// CJK ≈ 1 token/char; Latin ≈ 4 chars/token.
	if got := EstimateTokens("你好世界"); got != 4 {
		t.Errorf("EstimateTokens(Chinese 4 chars) = %d, want 4", got)
	}
	if got := EstimateTokens("abcdefgh"); got != 2 {
		t.Errorf("EstimateTokens(8 latin chars) = %d, want 2", got)
	}
	if got := EstimateTokens("你好 abcd"); got != 3 {
		t.Errorf("EstimateTokens(mixed) = %d, want 3", got)
	}
	if got := EstimateTokens("   "); got != 0 {
		t.Errorf("EstimateTokens(blank) = %d, want 0", got)
	}
	msgs := []providers.ChatMessage{{Role: "user", Content: "你好"}, {Role: "assistant", Content: "abcd"}}
	if got, want := EstimateMessagesTokens(msgs), 2+4+1+4; got != want {
		t.Errorf("EstimateMessagesTokens = %d, want %d", got, want)
	}
	if got := EstimateTotalTokens(msgs, 800); got != EstimateMessagesTokens(msgs)+800 {
		t.Errorf("EstimateTotalTokens = %d", got)
	}

	// cost_micros = prompt*input_price + completion*output_price.
	if got, want := CostMicros(1000, 500, 3, 15), int64(3000+7500); got != want {
		t.Errorf("CostMicros = %d, want %d", got, want)
	}
	if got := CostMicros(1000, 0, 0, 0); got != 0 {
		t.Errorf("zero prices should cost 0, got %d", got)
	}
	if got := EmbedCostMicros(2000, 0.5); got != 1000 {
		t.Errorf("EmbedCostMicros(2000, 0.5) = %d, want 1000", got)
	}
	if got := CostMicros(10, 10, -1, -1); got != 0 {
		t.Errorf("negative prices should clamp to 0, got %d", got)
	}
	// Rounding: 1 token at 0.5/M = 0.5 micro -> rounds to 1; at 0.4 -> 0.
	if got := CostMicros(1, 0, 0.5, 0); got != 1 {
		t.Errorf("CostMicros rounding = %d, want 1", got)
	}
	if got := CostMicros(1, 0, 0.4, 0); got != 0 {
		t.Errorf("CostMicros rounding = %d, want 0", got)
	}
}

func TestTruncateRunesAndError(t *testing.T) {
	if got := TruncateRunes("你好世界", 2); got != "你好" {
		t.Errorf("TruncateRunes = %q", got)
	}
	if got := TruncateRunes("你好", 10); got != "你好" {
		t.Errorf("TruncateRunes shorter = %q", got)
	}
	if got := TruncateRunes("你好", 0); got != "" {
		t.Errorf("TruncateRunes(0) = %q", got)
	}
	ve := &ValidationError{Field: "text", Message: "bad"}
	if ve.Error() != "bad" || !IsValidation(ve) {
		t.Errorf("ValidationError behavior broken")
	}
	if IsValidation(nil) {
		t.Errorf("nil error must not be a validation error")
	}
}
