package extract

import (
	"strings"
	"testing"
)

func TestStripLatex(t *testing.T) {
	src := `\documentclass{article}
\usepackage{ctex}
\title{论文标题}
\begin{document}
\maketitle
\section{引言}
这是\textbf{加粗}的文字，含 100\% 与 \& 符号。% 行内注释
\cite{ref1,ref2}

\begin{itemize}
  \item 第一条
  \item 第二条
\end{itemize}

\href{https://example.com}{链接文字}
\label{sec:intro}
\end{document}`
	plain := StripLatex(src)
	for _, forbidden := range []string{`\documentclass`, `\usepackage`, `\begin{document}`, `\textbf`, `\cite`, `\label`, `sec:intro`, `% 行内注释`, `https://example.com`} {
		if strings.Contains(plain, forbidden) {
			t.Errorf("StripLatex kept %q in:\n%s", forbidden, plain)
		}
	}
	for _, want := range []string{"引言", "这是加粗的文字", "100%", "&", "[ref1, ref2]", "· 第一条", "链接文字"} {
		if !strings.Contains(plain, want) {
			t.Errorf("StripLatex missing %q in:\n%s", want, plain)
		}
	}
}

func TestDocumentWordCount(t *testing.T) {
	tex := `\section{引言}
本研究提出\textbf{新方法}，准确率为 95\%。`
	// 引言(2) + 本研究提出新方法(8) + 准确率为(4) + 95(1) = 15
	if got := DocumentWordCount(tex, ""); got != 15 {
		t.Errorf("DocumentWordCount(tex) = %d, want 15", got)
	}
	// Legacy Markdown keeps the historical raw-source count.
	if got := DocumentWordCount("", "# 标题\n\n正文 Hello world"); got != 6 {
		t.Errorf("DocumentWordCount(legacy) = %d, want 6", got)
	}
	// LaTeX wins when both are present.
	if got := DocumentWordCount(`\section{标题}`, "legacy body"); got != 2 {
		t.Errorf("DocumentWordCount(tex wins) = %d, want 2", got)
	}
	if got := DocumentPlainText(`\section{标题}`, "legacy body"); got != "标题" {
		t.Errorf("DocumentPlainText = %q, want 标题", got)
	}
}

func TestLatexFromMarkdown(t *testing.T) {
	md := `# 研究背景

这是**加粗**与*斜体*，以及 ` + "`代码`" + ` 和 [链接](https://example.com/a_b)。

> 引用一句。

- 列表一
- 列表二
  - 嵌套项

1. 第一步
2. 第二步

` + "```go\nfmt.Println(\"hi\")\n```" + `

特殊字符 100% & #1 _x_`
	tex := LatexFromMarkdown(md)

	for _, want := range []string{
		`\section{研究背景}`,
		`\textbf{加粗}`,
		`\textit{斜体}`,
		`\texttt{代码}`,
		`\href{https://example.com/a_b}{链接}`,
		`\begin{quote}`,
		`\begin{itemize}`,
		`\item 列表一`,
		`\begin{enumerate}`,
		`\item 第一步`,
		`\begin{verbatim}`,
		`\end{verbatim}`,
		`100\%`,
		`\&`,
		`\#1`,
	} {
		if !strings.Contains(tex, want) {
			t.Errorf("LatexFromMarkdown missing %q in:\n%s", want, tex)
		}
	}
	// Converting back to plain text should preserve the prose.
	plain := StripLatex(tex)
	for _, want := range []string{"研究背景", "这是加粗与斜体", "链接", "列表一", "嵌套项", "第一步", "fmt.Println"} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain projection missing %q in:\n%s", want, plain)
		}
	}
	// Plain prose without Markdown stays valid LaTeX text.
	if got := LatexFromMarkdown("纯文本，没有标记。"); got != "纯文本，没有标记。" {
		t.Errorf("plain markdown conversion = %q", got)
	}
}
