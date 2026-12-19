import { describe, expect, it } from 'vitest'
import {
  mathToRuns,
  parseInlineRuns,
  parseLatexDocument,
  type InlineRun,
  type PdfBlock,
} from '../app/utils/pdfLatex'

function flatten(runs: InlineRun[]): string {
  return runs.map((run) => run.text).join('')
}

describe('parseLatexDocument', () => {
  it('parses document structure into PDF blocks', () => {
    const src = [
      '\\title{论文标题}',
      '\\author{张三}',
      '\\date{2026 年}',
      '\\begin{document}',
      '\\maketitle',
      '\\section{引言}',
      '这是\\textbf{加粗}和\\emph{斜体}，引用\\cite{a,b}与公式 $E=mc^2$。',
      '\\begin{itemize}',
      '\\item 第一项',
      '\\item 第二项',
      '\\begin{enumerate}',
      '\\item 嵌套',
      '\\end{enumerate}',
      '\\end{itemize}',
      '\\begin{quote}',
      '引用文本',
      '\\end{quote}',
      '\\begin{tabular}{ll}',
      '名称 & 数值 \\\\',
      '甲 & 1 \\\\',
      '\\end{tabular}',
      '\\begin{equation}',
      '\\frac{a+b}{c} = \\sum_{i=1}^{n} x_i',
      '\\end{equation}',
      '\\begin{verbatim}',
      '  code line',
      '\\end{verbatim}',
      '\\end{document}',
    ].join('\n')
    const doc = parseLatexDocument(src, '外部标题')
    expect(doc.warnings).toEqual([])
    const types = doc.blocks.map((block) => block.type)
    expect(types).toEqual([
      'title',
      'heading',
      'paragraph',
      'list',
      'quote',
      'table',
      'math',
      'code',
    ])

    const title = doc.blocks[0] as Extract<PdfBlock, { type: 'title' }>
    expect(flatten(title.title)).toBe('论文标题')
    expect(flatten(title.author ?? [])).toBe('张三')
    expect(flatten(title.date ?? [])).toBe('2026 年')

    const heading = doc.blocks[1] as Extract<PdfBlock, { type: 'heading' }>
    expect(heading.level).toBe(1)
    expect(flatten(heading.runs)).toBe('引言')

    const paragraph = doc.blocks[2] as Extract<PdfBlock, { type: 'paragraph' }>
    expect(paragraph.runs.some((run) => run.text === '加粗' && run.bold)).toBe(true)
    expect(paragraph.runs.some((run) => run.text === '斜体' && run.italic)).toBe(true)
    expect(flatten(paragraph.runs)).toContain('引用[a, b]与公式 E=mc2。')
    expect(paragraph.runs.some((run) => run.text === '2' && run.script === 'sup')).toBe(true)

    const list = doc.blocks[3] as Extract<PdfBlock, { type: 'list' }>
    expect(list.ordered).toBe(false)
    expect(list.items).toHaveLength(2)
    expect(flatten((list.items[0]![0] as Extract<PdfBlock, { type: 'paragraph' }>).runs)).toBe('第一项')
    // Nested enumerate inside the second item.
    expect(list.items[1]!.some((block) => block.type === 'list')).toBe(true)

    const quote = doc.blocks[4] as Extract<PdfBlock, { type: 'quote' }>
    expect(flatten((quote.blocks[0] as Extract<PdfBlock, { type: 'paragraph' }>).runs)).toBe('引用文本')

    const table = doc.blocks[5] as Extract<PdfBlock, { type: 'table' }>
    expect(table.rows).toHaveLength(2)
    expect(table.rows[0]!.map(flatten)).toEqual(['名称', '数值'])
    expect(table.rows[1]!.map(flatten)).toEqual(['甲', '1'])

    const math = doc.blocks[6] as Extract<PdfBlock, { type: 'math' }>
    expect(math.lines).toHaveLength(1)
    expect(flatten(math.lines[0]!)).toContain('(a+b)/c = ∑')

    const code = doc.blocks[7] as Extract<PdfBlock, { type: 'code' }>
    expect(code.lines).toEqual(['  code line'])
  })

  it('adds a title header for body fragments and strips comments', () => {
    const doc = parseLatexDocument('% 注释\n正文内容 % 行尾注释\n\n\\section{小节}', '我的文档')
    expect(doc.blocks[0]!.type).toBe('title')
    expect(flatten((doc.blocks[0] as Extract<PdfBlock, { type: 'title' }>).title)).toBe('我的文档')
    expect(flatten((doc.blocks[1] as Extract<PdfBlock, { type: 'paragraph' }>).runs)).toBe('正文内容')
    expect(doc.blocks[2]!.type).toBe('heading')
  })

  it('keeps percent signs inside verbatim environments', () => {
    const doc = parseLatexDocument('\\begin{verbatim}\n100% ok\n\\end{verbatim}', '代码')
    const code = doc.blocks[1] as Extract<PdfBlock, { type: 'code' }>
    expect(code.lines).toEqual(['100% ok'])
  })
})

describe('mathToRuns', () => {
  it('converts common math constructs to Unicode text with script runs', () => {
    expect(flatten(mathToRuns('\\alpha + \\beta \\le \\infty'))).toBe('α + β ≤ ∞')
    expect(flatten(mathToRuns('\\frac{1}{2}'))).toBe('1/2')
    expect(flatten(mathToRuns('\\frac{a+b}{c}'))).toBe('(a+b)/c')
    expect(flatten(mathToRuns('\\sqrt{x}'))).toBe('√(x)')
    expect(flatten(mathToRuns('\\sqrt[3]{x}'))).toBe('3√(x)')
    expect(mathToRuns('\\sqrt[3]{x}')[0]).toMatchObject({ text: '3', script: 'sup' })
    const runs = mathToRuns('x_i^2 + y^{n+1}')
    expect(flatten(runs)).toBe('xi2 + yn+1')
    expect(runs.some((run) => run.text === 'i' && run.script === 'sub')).toBe(true)
    expect(runs.some((run) => run.text === '2' && run.script === 'sup')).toBe(true)
    expect(runs.some((run) => run.text === 'n+1' && run.script === 'sup')).toBe(true)
    expect(flatten(mathToRuns('\\text{当 } x > 0'))).toBe('当 x > 0')
    expect(flatten(mathToRuns('\\left( a \\right)'))).toBe('( a )')
  })
})

describe('parseInlineRuns', () => {
  it('handles formatting, links, URLs, footnotes and placeholders', () => {
    const runs = parseInlineRuns(
      'A \\textbf{B \\emph{C}} \\texttt{x_y} \\href{https://example.com}{链接} \\url{https://a.cn} \\footnote{注} \\includegraphics{fig/a.png}',
    )
    expect(flatten(runs)).toBe('A B C x_y 链接 (https://example.com) https://a.cn （注） [图：a.png]')
    expect(runs.some((run) => run.text === 'C' && run.bold && run.italic)).toBe(true)
    expect(runs.some((run) => run.text === 'x_y' && run.code)).toBe(true)
  })

  it('supports superscript/subscript and math delimiters', () => {
    const runs = parseInlineRuns('面积 $x^2$ 与 \\(y_1\\)，上标\\textsuperscript{th}')
    expect(flatten(runs)).toBe('面积 x2 与 y1，上标th')
    expect(runs.some((run) => run.text === '2' && run.script === 'sup')).toBe(true)
    expect(runs.some((run) => run.text === 'th' && run.script === 'sup')).toBe(true)
  })
})
