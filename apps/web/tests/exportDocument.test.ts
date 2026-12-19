import { describe, expect, it } from 'vitest'
import katex from 'katex'
import { buildDocumentHtml } from '../app/utils/exportDocument'
import { escapeHtml, type KatexLike } from '../app/utils/latex'

const fakeKatex: KatexLike = {
  renderToString(tex, options) {
    const output = String(options?.output ?? '')
    return `<math data-output="${output}" data-tex="${escapeHtml(tex)}"></math>`
  },
}

describe('buildDocumentHtml', () => {
  it('builds a standalone HTML document with MathML math and safe content', () => {
    const { html, warnings } = buildDocumentHtml({
      title: '论文 <标题> & "引号"',
      source: '\\section{引言}\n这是\\textbf{正文}，公式 $E=mc^2$。<script>alert(1)</script>',
      katex: fakeKatex,
    })
    expect(warnings).toEqual([])
    expect(html).toContain('<!DOCTYPE html>')
    expect(html).toContain('<html lang="zh-CN">')
    expect(html).toContain('@page')
    expect(html).toContain('<main class="doc-page doc-scope">')
    expect(html).toContain('论文 &lt;标题&gt; &amp; &quot;引号&quot;')
    expect(html).toContain('<h1 class="lp-section">引言</h1>')
    expect(html).toContain('<strong>正文</strong>')
    expect(html).toContain('data-output="mathml"')
    expect(html).toContain('data-tex="E=mc^2"')
    expect(html).not.toContain('<script>')
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;')
  })

  it('does not add a duplicate title header when the source has \\maketitle', () => {
    const { html } = buildDocumentHtml({
      title: '导出标题',
      source: '\\title{文档内标题}\n\\begin{document}\n\\maketitle\n正文\n\\end{document}',
      katex: fakeKatex,
    })
    expect(html).toContain('lp-titleblock')
    expect(html).toContain('文档内标题')
    expect(html).not.toContain('<header class="doc-header">')
  })

  it('uses the document title header when the source has none and marks empty documents', () => {
    const titled = buildDocumentHtml({ title: '我的论文', source: '只有正文', katex: fakeKatex })
    expect(titled.html).toContain('<header class="doc-header"><h1>我的论文</h1></header>')
    expect(titled.html).toContain('只有正文')

    const empty = buildDocumentHtml({ title: '', source: '   ', katex: fakeKatex })
    expect(empty.html).toContain('<title>未命名文档</title>')
    expect(empty.html).toContain('（空文档）')
  })

  it('renders math with real KaTeX as MathML', () => {
    const { html, warnings } = buildDocumentHtml({
      title: '公式',
      source: '行内 $E=mc^2$ 公式。',
      katex,
    })
    expect(warnings).toEqual([])
    expect(html).toContain('<math')
    expect(html).toContain('行内')
  })
})
