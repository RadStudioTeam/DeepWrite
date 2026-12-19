import { describe, expect, it } from 'vitest'
import { formatLatex, formatLatexWithMapping } from '../app/utils/latexFormat'

describe('formatLatex', () => {
  it('indents nested environments and trims whitespace/blank lines', () => {
    const src = [
      '',
      '\\begin{document}',
      '   ',
      '\\section{引言}   ',
      '正文   ',
      '\\begin{itemize}',
      '\\item 第一条',
      '    \\begin{enumerate}',
      '\\item 子项',
      '   \\end{enumerate}',
      '\\item 第二条',
      '\\end{itemize}',
      '',
      '',
      '',
      '\\end{document}',
      '',
      '',
    ].join('\n')
    const out = formatLatex(src)
    expect(out).toBe(
      [
        '\\begin{document}',
        '',
        '\\section{引言}',
        '正文',
        '\\begin{itemize}',
        '  \\item 第一条',
        '  \\begin{enumerate}',
        '    \\item 子项',
        '  \\end{enumerate}',
        '  \\item 第二条',
        '\\end{itemize}',
        '',
        '\\end{document}',
      ].join('\n'),
    )
    expect(formatLatex(out)).toBe(out)
  })

  it('does not touch verbatim content', () => {
    const src = [
      '\\begin{itemize}',
      '\\begin{verbatim}',
      '    indented  line  ',
      '',
      '',
      '  more code',
      '\\end{verbatim}',
      '\\end{itemize}',
    ].join('\n')
    const out = formatLatex(src)
    expect(out).toBe(
      [
        '\\begin{itemize}',
        '  \\begin{verbatim}',
        '    indented  line  ',
        '',
        '',
        '  more code',
        '  \\end{verbatim}',
        '\\end{itemize}',
      ].join('\n'),
    )
    expect(formatLatex(out)).toBe(out)
  })

  it('handles single-line environments and comments', () => {
    const src = [
      '% \\begin{itemize}',
      '\\begin{itemize}\\item 单行\\end{itemize}',
      '\\begin{quote}',
      '',
      '引用',
      '',
      '\\end{quote}',
    ].join('\n')
    const out = formatLatex(src)
    expect(out).toBe(
      [
        '% \\begin{itemize}',
        '\\begin{itemize}\\item 单行\\end{itemize}',
        '\\begin{quote}',
        '  引用',
        '\\end{quote}',
      ].join('\n'),
    )
  })

  it('formats empty or whitespace-only input to empty string', () => {
    expect(formatLatex('')).toBe('')
    expect(formatLatex('   \n\n\t  ')).toBe('')
  })

  it('maps cursor positions through indentation and blank-line changes', () => {
    const src = '  \\begin{itemize}\n      \\item 一\n\n\n    \\end{itemize}'
    const result = formatLatexWithMapping(src)
    expect(result.text).toBe('\\begin{itemize}\n  \\item 一\n\\end{itemize}')
    const pos = result.mapPosition(src.indexOf('一'))
    expect(result.text[pos]).toBe('一')
    expect(result.mapPosition(0)).toBe(0)
    expect(result.mapPosition(src.length)).toBe(result.text.length)
  })
})
