import { describe, expect, it } from 'vitest'
import katex from 'katex'
import {
  buildLatexCommandEdit,
  detectLatexContext,
  escapeHtml,
  renderLatexPreview,
  stripLatex,
  type KatexLike,
} from '../app/utils/latex'
import { countWords } from '../app/utils/editor'

const fakeKatex: KatexLike = {
  renderToString(tex, options) {
    const display = options?.displayMode ? 'display' : 'inline'
    return `<span class="fake-katex" data-mode="${display}">${escapeHtml(tex)}</span>`
  },
}

describe('stripLatex', () => {
  const tex = `\\documentclass{article}
\\usepackage{ctex}
\\title{论文标题}
\\begin{document}
\\maketitle
\\section{引言}
本文提出\\textbf{新方法}，准确率为 95\\%。% 注释
\\cite{ref1,ref2}
\\begin{itemize}
  \\item 第一条
\\end{itemize}
\\href{https://example.com}{链接文字}
\\label{sec:intro}
\\end{document}`

  it('drops preamble, comments, commands and keeps the prose', () => {
    const plain = stripLatex(tex)
    for (const forbidden of [
      '\\documentclass',
      '\\usepackage',
      '\\begin{document}',
      '\\textbf',
      '\\cite',
      '\\label',
      'sec:intro',
      '注释',
      'https://example.com',
    ]) {
      expect(plain).not.toContain(forbidden)
    }
    for (const want of ['引言', '本文提出新方法，准确率为 95%。', '[ref1, ref2]', '· 第一条', '链接文字']) {
      expect(plain).toContain(want)
    }
  })

  it('counts words from the LaTeX plain projection', () => {
    const short = '\\section{引言}\n本文提出\\textbf{新方法}，准确率为 95\\%。'
    // 引言(2) + 本文提出(4) + 新方法(3) + 准确率为(4) + 95(1)
    expect(countWords(stripLatex(short))).toBe(14)
    expect(countWords(stripLatex('\\section{方法}\n实验设置如下。'))).toBe(8)
  })

  it('handles null/empty input', () => {
    expect(stripLatex(null)).toBe('')
    expect(stripLatex(undefined)).toBe('')
    expect(stripLatex('   ')).toBe('')
  })
})

describe('detectLatexContext', () => {
  it('detects section lines and inline commands', () => {
    const section = '\\section{引言}\n正文'
    expect(detectLatexContext(section, section.indexOf('引言')).block).toBe('h1')
    expect(detectLatexContext(section, section.indexOf('正文')).block).toBe('paragraph')
    const subsection = '\\subsection{方法}\n'
    expect(detectLatexContext(subsection, 3).block).toBe('h2')

    const bold = '前文 \\textbf{加粗文字} 后文'
    const inside = bold.indexOf('文字')
    expect(detectLatexContext(bold, inside).bold).toBe(true)
    expect(detectLatexContext(bold, bold.length).bold).toBe(false)
  })

  it('detects math and environments', () => {
    const math = '公式 $E=mc^2$ 结束'
    expect(detectLatexContext(math, math.indexOf('mc')).math).toBe(true)
    expect(detectLatexContext(math, math.length).math).toBe(false)

    const list = '\\begin{itemize}\n  \\item 第一条\n  \\item 第二条\n\\end{itemize}'
    expect(detectLatexContext(list, list.indexOf('第一条')).list).toBe('bullet')
    expect(detectLatexContext(list, list.length).list).toBe('none')

    const ordered = '\\begin{enumerate}\n  \\item 第一步\n\\end{enumerate}'
    expect(detectLatexContext(ordered, ordered.indexOf('第一步')).list).toBe('ordered')

    const code = '\\begin{verbatim}\nlet x = 1\n\\end{verbatim}'
    const codeCtx = detectLatexContext(code, code.indexOf('let')).code
    expect(codeCtx).toBe(true)
    expect(detectLatexContext(code, code.indexOf('let')).block).toBe('code')
  })
})

describe('buildLatexCommandEdit', () => {
  it('wraps or inserts inline markers', () => {
    const wrap = buildLatexCommandEdit('abc', 0, 3, 'bold')
    expect(wrap.insert).toBe('\\textbf{abc}')
    expect(wrap.selection).toEqual({ anchor: 12, head: 12 })

    const bare = buildLatexCommandEdit('', 0, 0, 'bold')
    expect(bare.insert).toBe('\\textbf{}')
    expect(bare.selection).toEqual({ anchor: 8, head: 8 })

    expect(buildLatexCommandEdit('x', 0, 1, 'math-inline').insert).toBe('$x$')
    expect(buildLatexCommandEdit('', 0, 0, 'italic').insert).toBe('\\textit{}')
    expect(buildLatexCommandEdit('a', 0, 1, 'code').insert).toBe('\\texttt{a}')
  })

  it('turns the current line into a section and relabels existing sections', () => {
    const plain = buildLatexCommandEdit('引言', 0, 0, 'h1')
    expect(plain.from).toBe(0)
    expect(plain.to).toBe(2)
    expect(plain.insert).toBe('\\section{引言}')

    const relabel = buildLatexCommandEdit('\\section{旧标题}', 0, 0, 'h2')
    expect(relabel.insert).toBe('\\subsection{旧标题}')

    const inner = buildLatexCommandEdit('\\section{旧标题}', 12, 12, 'h3')
    expect(inner.insert).toBe('\\subsubsection{旧标题}')
  })

  it('builds list, quote, verbatim and display math blocks', () => {
    const bullet = buildLatexCommandEdit('', 0, 0, 'bullet')
    expect(bullet.insert).toBe('\\begin{itemize}\n  \\item \n\\end{itemize}')
    expect(bullet.selection?.anchor).toBe('\\begin{itemize}\n  \\item '.length)

    const lines = buildLatexCommandEdit('第一行\n第二行', 0, 7, 'ordered')
    expect(lines.insert).toBe('\\begin{enumerate}\n  \\item 第一行\n  \\item 第二行\n\\end{enumerate}')

    const quote = buildLatexCommandEdit('引用句', 0, 3, 'quote')
    expect(quote.insert).toBe('\\begin{quote}\n引用句\n\\end{quote}')

    const code = buildLatexCommandEdit('x = 1', 0, 5, 'code-block')
    expect(code.insert).toBe('\\begin{verbatim}\nx = 1\n\\end{verbatim}')

    const math = buildLatexCommandEdit('', 0, 0, 'math-block')
    expect(math.insert).toBe('\\[\n  \n\\]')
  })
})

describe('renderLatexPreview', () => {
  const doc = `\\documentclass{article}
\\title{研究标题}
\\author{作者}
\\begin{document}
\\maketitle
\\section{引言}
这是\\textbf{加粗}与\\textit{斜体}，以及\\texttt{code} 和行内公式 $E=mc^2$。% 注释
\\subsection{方法}
\\begin{itemize}
  \\item 第一条
  \\item 第二条
    \\begin{enumerate}
      \\item 子项
    \\end{enumerate}
\\end{itemize}
\\begin{quote}
引用一句。
\\end{quote}
\\begin{equation}
a^2 + b^2 = c^2
\\end{equation}
\\[
\\frac{1}{2}
\\]
\\begin{verbatim}
<script>alert(1)</script>
\\end{verbatim}
\\begin{tabular}{ll}
\\hline
名称 & 数值 \\\\
甲 & 1 \\\\
\\hline
\\end{tabular}
\\href{https://example.com}{外部链接}
\\cite{ref1}
\\end{document}`

  it('renders the common LaTeX subset into semantic HTML', () => {
    const { html, warnings } = renderLatexPreview(doc, fakeKatex)
    expect(warnings).toEqual([])
    expect(html).toContain('<header class="lp-titleblock">')
    expect(html).toContain('研究标题')
    expect(html).toContain('<h1 class="lp-section">引言</h1>')
    expect(html).toContain('<h2 class="lp-subsection">方法</h2>')
    expect(html).toContain('<strong>加粗</strong>')
    expect(html).toContain('<em>斜体</em>')
    expect(html).toContain('<code class="lp-inline-code">code</code>')
    expect(html).toContain('<span class="fake-katex" data-mode="inline">E=mc^2</span>')
    expect(html).toContain('<span class="fake-katex" data-mode="display">a^2 + b^2 = c^2</span>')
    expect(html).toContain('<span class="fake-katex" data-mode="display">\\frac{1}{2}</span>')
    expect(html).toContain('<ul class="lp-list">')
    expect(html).toContain('<ol class="lp-list">')
    expect(html).toContain('<blockquote class="lp-quote">')
    expect(html).toContain('<table class="lp-table">')
    expect(html).toContain('<td>甲</td>')
    expect(html).toContain('href="https://example.com"')
    expect(html).toContain('rel="noopener noreferrer"')
    expect(html).toContain('<span class="lp-cite">[ref1]</span>')
    expect(html).not.toContain('注释')
    expect(html).not.toContain('\\section')
  })

  it('escapes HTML in user text and verbatim blocks', () => {
    const { html } = renderLatexPreview('<script>alert(1)</script>\n\n\\begin{verbatim}\n<img src=x onerror=alert(1)>\n\\end{verbatim}', fakeKatex)
    expect(html).not.toContain('<script>')
    expect(html).not.toContain('<img')
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;')
    expect(html).toContain('&lt;img src=x onerror=alert(1)&gt;')
  })

  it('blocks unsafe URLs but keeps safe links', () => {
    const unsafe = renderLatexPreview('\\href{javascript:alert(1)}{点我}', fakeKatex)
    expect(unsafe.html).not.toContain('javascript:')
    expect(unsafe.html).not.toContain('<a ')
    expect(unsafe.html).toContain('点我')

    const safe = renderLatexPreview('\\href{https://example.org/a?b=1&c=2}{看看}', fakeKatex)
    expect(safe.html).toContain('href="https://example.org/a?b=1&amp;c=2"')
    expect(safe.html).toContain('看看')
  })

  it('falls back to escaped formula source when KaTeX throws', () => {
    const failing: KatexLike = {
      renderToString() {
        throw new Error('ParseError')
      },
    }
    const { html, warnings } = renderLatexPreview('公式 $\\badcommand{$ 结束', failing)
    expect(warnings.length).toBeGreaterThan(0)
    expect(html).toContain('lp-math-error')
    expect(html).toContain('\\badcommand{')
  })

  it('renders math with real KaTeX', () => {
    const { html, warnings } = renderLatexPreview(
      '行内 $E=mc^2$ 公式。\n\n\\[\n\\alpha^2 + \\beta^2 = \\gamma^2\n\\]',
      katex,
    )
    expect(warnings).toEqual([])
    expect(html).toContain('class="katex"')
    expect(html).toContain('katex-display')
    expect(html).toContain('行内')
  })

  it('renders empty source to empty html', () => {
    expect(renderLatexPreview('   ', fakeKatex)).toEqual({ html: '', warnings: [] })
  })
})
