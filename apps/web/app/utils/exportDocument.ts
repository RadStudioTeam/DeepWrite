/**
 * Build a self-contained HTML document from LaTeX source for HTML download and
 * the browser-side PDF export. Uses the same safe renderer as the live preview
 * (`renderLatexPreview`). HTML export uses MathML so it needs no external CSS,
 * fonts or scripts; PDF export reuses the content styles plus KaTeX HTML
 * rendering from the app shell.
 */
import { escapeHtml, renderLatexPreview, type KatexLike, type LatexMathOutput } from '~/utils/latex'
import type { CitationStyle, Reference } from '~/types/reference'

export interface DocumentHtmlInput {
  title: string
  source: string
  katex: KatexLike
  references?: Reference[]
  citationStyle?: CitationStyle
}

export interface DocumentRenderInput extends DocumentHtmlInput {
  mathOutput?: LatexMathOutput
}

export interface DocumentHtmlResult {
  html: string
  warnings: string[]
}

export interface DocumentBodyResult {
  title: string
  bodyHtml: string
  warnings: string[]
}

/** Content styles scoped under `.doc-scope` so they can also be injected in the app for PDF capture. */
export const DOCUMENT_CONTENT_CSS = `
.doc-scope {
  --ink: #23201b;
  --ink-2: #3a352d;
  --ink-3: #6b6459;
  --ink-4: #8c8579;
  --line: #ddd6c8;
  --line-soft: #ebe5d9;
  --paper: #fdfbf7;
  --surface-sunk: #f6f2ea;
  --cinnabar: #b94a2f;
  --cinnabar-ink: #8f3721;
  --cinnabar-soft: #f7e4dd;
  --warn-soft: #fbf1dc;
  --danger-soft: #fbe5e1;
  --danger: #a13a2b;
  --font-serif: "Noto Serif SC Variable", "Noto Serif SC", "Source Han Serif SC", "Songti SC", SimSun, Georgia, serif;
  --font-sans: "Noto Sans SC Variable", "Noto Sans SC", "Source Han Sans SC", "PingFang SC", "Microsoft YaHei", sans-serif;
  --font-mono: "JetBrains Mono", "SFMono-Regular", Consolas, "Liberation Mono", monospace;
  color: var(--ink);
  font-family: var(--font-serif);
  -webkit-font-smoothing: antialiased;
  font-size: 15.5px;
  line-height: 1.9;
  letter-spacing: 0.012em;
  word-break: break-word;
  overflow-wrap: anywhere;
}
.doc-scope, .doc-scope * { box-sizing: border-box; }
.doc-scope .doc-header {
  margin: 0 0 1.6em;
  padding-bottom: 1.1em;
  border-bottom: 1px solid var(--line-soft);
  text-align: center;
}
.doc-scope .doc-header h1 {
  margin: 0;
  font-size: 24px;
  font-weight: 650;
  line-height: 1.4;
  letter-spacing: 0.03em;
}
.doc-scope .doc-empty { color: var(--ink-3); text-align: center; }
.doc-scope .doc-body > :first-child { margin-top: 0; }
.doc-scope .lp-titleblock {
  margin: 0 0 1.6em;
  padding-bottom: 1.1em;
  border-bottom: 1px solid var(--line-soft);
  text-align: center;
}
.doc-scope .lp-doc-title { margin: 0; font-size: 24px; font-weight: 650; line-height: 1.4; letter-spacing: 0.03em; }
.doc-scope .lp-doc-author, .doc-scope .lp-doc-date { margin: 0.5em 0 0; font-size: 13px; color: var(--ink-3); }
.doc-scope h1, .doc-scope h2, .doc-scope h3, .doc-scope h4, .doc-scope h5 {
  font-family: var(--font-serif);
  font-weight: 650;
  color: var(--ink);
  letter-spacing: 0.025em;
}
.doc-scope .lp-chapter, .doc-scope .lp-section { margin: 1.35em 0 0.6em; font-size: 22px; line-height: 1.4; }
.doc-scope .lp-subsection { margin: 1.25em 0 0.5em; font-size: 18px; line-height: 1.45; }
.doc-scope .lp-subsubsection { margin: 1.15em 0 0.45em; font-size: 16px; line-height: 1.5; }
.doc-scope .lp-paragraph, .doc-scope .lp-subparagraph { margin: 1em 0 0.4em; font-size: 15px; color: var(--ink-2); }
.doc-scope p { margin: 0 0 0.95em; }
.doc-scope a { color: var(--cinnabar-ink); text-decoration: underline; text-underline-offset: 3px; }
.doc-scope strong { font-weight: 700; color: var(--ink); }
.doc-scope em { font-style: italic; }
.doc-scope .lp-inline-code {
  padding: 1px 5px;
  border-radius: 5px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 0.86em;
  color: var(--cinnabar-ink);
  letter-spacing: 0;
}
.doc-scope .lp-list { margin: 0 0 0.95em; padding-left: 1.55em; }
.doc-scope ul.lp-list { list-style: disc; }
.doc-scope ol.lp-list { list-style: decimal; }
.doc-scope .lp-list li { margin: 0.22em 0; padding-left: 0.15em; }
.doc-scope .lp-list li > p { margin: 0 0 0.4em; }
.doc-scope .lp-quote {
  margin: 1.1em 0;
  padding: 2px 0 2px 18px;
  border-left: 3px solid var(--cinnabar);
  color: var(--ink-2);
}
.doc-scope .lp-quote p:last-child { margin-bottom: 0; }
.doc-scope .lp-abstract {
  margin: 0 0 1.2em;
  padding: 14px 18px;
  border: 1px solid var(--line-soft);
  border-radius: 10px;
  background: var(--surface-sunk);
  font-size: 14px;
}
.doc-scope .lp-abstract__label {
  margin: 0 0 0.4em;
  font-family: var(--font-sans);
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.14em;
  color: var(--cinnabar-ink);
}
.doc-scope .lp-abstract p:last-child { margin-bottom: 0; }
.doc-scope .lp-verbatim {
  margin: 1.05em 0;
  padding: 12px 15px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 12.5px;
  line-height: 1.75;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-x: auto;
  tab-size: 2;
  letter-spacing: 0;
}
.doc-scope .lp-verbatim code { font-family: inherit; }
.doc-scope .lp-table-wrap { margin: 1.05em 0; overflow-x: auto; }
.doc-scope .lp-table { width: 100%; border-collapse: collapse; font-size: 13.5px; line-height: 1.7; }
.doc-scope .lp-table td { padding: 6px 10px; border-bottom: 1px solid var(--line-soft); vertical-align: top; }
.doc-scope .lp-table tr:first-child td { border-top: 1px solid var(--line); font-weight: 600; color: var(--ink); }
.doc-scope .lp-table tr:last-child td { border-bottom: 1px solid var(--line); }
.doc-scope .lp-caption { display: block; margin-top: 0.4em; font-size: 12.5px; color: var(--ink-3); text-align: center; }
.doc-scope .lp-cite, .doc-scope .lp-ref { color: var(--cinnabar-ink); font-size: 0.92em; }
.doc-scope .lp-bibliography { margin-top: 2em; padding-top: 1.1em; border-top: 1px solid var(--line); }
.doc-scope .lp-bibliography__title { margin: 0 0 0.7em; font-size: 18px; font-weight: 650; letter-spacing: 0.04em; color: var(--ink); }
.doc-scope .lp-bibliography__list { margin: 0; padding: 0; list-style: none; display: flex; flex-direction: column; gap: 0.5em; }
.doc-scope .lp-bib__item { display: flex; gap: 0.45em; font-size: 13px; line-height: 1.7; color: var(--ink-2); padding-left: 1.9em; text-indent: -1.9em; }
.doc-scope .lp-bib__num { flex: none; color: var(--ink-3); font-variant-numeric: tabular-nums; }
.doc-scope .lp-footnote { font-size: 0.82em; color: var(--ink-3); }
.doc-scope .lp-img-placeholder {
  display: inline-block;
  padding: 2px 8px;
  border: 1px dashed var(--line);
  border-radius: 6px;
  background: var(--surface-sunk);
  font-family: var(--font-sans);
  font-size: 12px;
  color: var(--ink-3);
}
.doc-scope .lp-math-block { margin: 1.05em 0; overflow-x: auto; overflow-y: hidden; text-align: center; }
.doc-scope .lp-math-inline-block { display: block; overflow-x: auto; margin: 0.6em 0; text-align: center; }
.doc-scope .lp-math-block math, .doc-scope .lp-math-inline-block math { display: block; margin: 0 auto; }
.doc-scope .lp-math-block .katex-display { margin: 0.4em 0; }
.doc-scope .katex { font-size: 1.06em; }
.doc-scope .lp-math-error {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--danger-soft);
  color: var(--danger);
  font-family: var(--font-mono);
  font-size: 0.86em;
  white-space: pre-wrap;
}
.doc-scope .lp-textcolor { color: var(--cinnabar-ink); }
.doc-scope .lp-env-generic, .doc-scope .lp-env-center { margin: 0.6em 0; }
.doc-scope math { font-size: 1.08em; }
`

const STANDALONE_CSS = `
html { background: #f6f2ea; }
body {
  margin: 0;
  color: #23201b;
  background: #f6f2ea;
  font-family: "Noto Sans SC Variable", "Noto Sans SC", "Source Han Sans SC", "PingFang SC", "Microsoft YaHei", sans-serif;
}
.doc-page {
  width: min(820px, calc(100% - 32px));
  margin: 28px auto;
  padding: 48px 56px 64px;
  background: var(--paper);
  border: 1px solid var(--line-soft);
  border-radius: 6px;
  box-shadow: 0 18px 48px -32px rgba(34, 32, 27, 0.35);
}
@page { size: A4; margin: 18mm 16mm; }
@media print {
  html, body { background: #fff; }
  .doc-page {
    width: 100%;
    margin: 0;
    padding: 0;
    border: 0;
    border-radius: 0;
    box-shadow: none;
    font-size: 11pt;
  }
  .doc-scope h1, .doc-scope h2, .doc-scope h3, .doc-scope h4, .doc-scope h5, .doc-scope .lp-titleblock {
    break-after: avoid;
    page-break-after: avoid;
  }
  .doc-scope .lp-verbatim, .doc-scope .lp-table-wrap, .doc-scope .lp-math-block, .doc-scope .lp-quote, .doc-scope .lp-abstract {
    break-inside: avoid;
    page-break-inside: avoid;
  }
  .doc-scope a { color: inherit; }
}
@media (max-width: 640px) {
  .doc-page { width: 100%; margin: 0; padding: 26px 20px 40px; border: 0; border-radius: 0; }
}
`

/**
 * Render the document body fragment (header + rendered LaTeX) shared by HTML,
 * PDF and the empty/error states. The title is shown as a header unless the
 * source already provides one through \maketitle.
 */
export function buildDocumentBodyHtml(input: DocumentRenderInput): DocumentBodyResult {
  const title = (input.title || '').replace(/\s+/g, ' ').trim() || '未命名文档'
  const rendered = renderLatexPreview(input.source || '', input.katex, {
    mathOutput: input.mathOutput ?? 'mathml',
    references: input.references,
    citationStyle: input.citationStyle,
  })
  const hasTitleBlock = rendered.html.includes('lp-titleblock')
  const header = hasTitleBlock ? '' : `<header class="doc-header"><h1>${escapeHtml(title)}</h1></header>`
  const body = rendered.html.trim()
    ? `${header}<div class="doc-body">${rendered.html}</div>`
    : `${header}<p class="doc-empty">（空文档）</p>`
  return { title, bodyHtml: body, warnings: rendered.warnings }
}

/** Render LaTeX source into a complete standalone HTML document (MathML math). */
export function buildDocumentHtml(input: DocumentHtmlInput): DocumentHtmlResult {
  const { title, bodyHtml, warnings } = buildDocumentBodyHtml({ ...input, mathOutput: 'mathml' })
  const html = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="DeepWrite">
<title>${escapeHtml(title)}</title>
<style>${DOCUMENT_CONTENT_CSS}${STANDALONE_CSS}</style>
</head>
<body>
<main class="doc-page doc-scope">
${bodyHtml}
</main>
</body>
</html>
`
  return { html, warnings }
}
