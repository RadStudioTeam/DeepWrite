import { describe, expect, it } from 'vitest'
import {
  classifyLatexCompletion,
  getLatexCommandCompletions,
  getLatexEnvironmentCompletions,
} from '../app/utils/latexCompletion'

describe('classifyLatexCompletion', () => {
  it('detects command triggers after a backslash', () => {
    expect(classifyLatexCompletion('\\')).toEqual({ kind: 'command', from: 0, prefix: '' })
    expect(classifyLatexCompletion('前文 \\sec')).toEqual({ kind: 'command', from: 3, prefix: 'sec' })
    expect(classifyLatexCompletion('公式 \\frac{a}{b} 后 \\al')).toEqual({
      kind: 'command',
      from: '公式 \\frac{a}{b} 后 \\al'.length - 3,
      prefix: 'al',
    })
  })

  it('ignores plain text and line breaks', () => {
    expect(classifyLatexCompletion('plain text')).toBeNull()
    expect(classifyLatexCompletion('第一行\\\\')).toBeNull()
    expect(classifyLatexCompletion('escaped \\\\')).toBeNull()
  })

  it('detects environment triggers inside \\begin{ and \\end{', () => {
    expect(classifyLatexCompletion('\\begin{')).toEqual({
      kind: 'environment',
      mode: 'begin',
      from: 7,
      prefix: '',
    })
    expect(classifyLatexCompletion('\\begin{ite')).toEqual({
      kind: 'environment',
      mode: 'begin',
      from: 7,
      prefix: 'ite',
    })
    expect(classifyLatexCompletion('  \\end{ali')).toEqual({
      kind: 'environment',
      mode: 'end',
      from: 7,
      prefix: 'ali',
    })
  })
})

describe('LaTeX completion data', () => {
  it('offers unique command labels with templates starting with the label', () => {
    const all = getLatexCommandCompletions(false)
    const labels = all.map((entry) => entry.label)
    expect(new Set(labels).size).toBe(labels.length)
    for (const entry of all) {
      expect(entry.label.startsWith('\\')).toBe(true)
      expect(entry.detail.length).toBeGreaterThan(0)
      if (entry.template) expect(entry.template.startsWith(entry.label)).toBe(true)
    }
    const section = all.find((entry) => entry.label === '\\section')
    expect(section?.template).toBe('\\section{${}}')
    const frac = all.find((entry) => entry.label === '\\frac')
    expect(frac?.template).toBe('\\frac{${}}{${}}')
    expect(all.some((entry) => entry.label === '\\alpha')).toBe(true)
  })

  it('orders math commands first inside math mode', () => {
    expect(getLatexCommandCompletions(false)[0]?.label).toBe('\\section')
    expect(getLatexCommandCompletions(true)[0]?.label).toBe('\\frac')
  })

  it('builds environment completions with full blocks for \\begin{', () => {
    const begin = getLatexEnvironmentCompletions('begin')
    const itemize = begin.find((entry) => entry.label === 'itemize')
    expect(itemize?.template).toBe('itemize}\n\t${}\n\\end{itemize}')
    expect(begin.some((entry) => entry.label === 'align*')).toBe(true)

    const end = getLatexEnvironmentCompletions('end')
    expect(end.find((entry) => entry.label === 'itemize')?.template).toBe('itemize}')
  })
})
