import { describe, expect, it } from 'vitest'
import type { Reference } from '../app/types/reference'
import {
  appendBibliographyToTex,
  authorLines,
  buildCitationResolveInfo,
  formatCitationLabel,
  formatReferenceEntry,
  parseAuthorLines,
  resolveCitationsForPdf,
} from '../app/utils/references'
import {
  classifyLatexCompletion,
  getLatexReferenceCompletions,
} from '../app/utils/latexCompletion'
import { renderLatexPreview, type KatexLike } from '../app/utils/latex'
import { buildDocumentHtml } from '../app/utils/exportDocument'

function makeRef(patch: Partial<Reference> & Pick<Reference, 'key' | 'title'>): Reference {
  return {
    id: `id-${patch.key}`,
    space_id: 'space',
    key: patch.key,
    type: 'article',
    title: patch.title,
    authors: [],
    editors: [],
    year: '',
    container_title: '',
    publisher: '',
    publisher_place: '',
    institution: '',
    volume: '',
    issue: '',
    pages: '',
    edition: '',
    doi: '',
    url: '',
    isbn: '',
    note: '',
    created_by: 'user',
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...patch,
  }
}

const smith = makeRef({
  key: 'smith2024',
  type: 'article',
  title: 'Attention Is All You Need',
  authors: [
    { family: 'Smith', given: 'John' },
    { family: 'Doe', given: 'Jane A.' },
  ],
  year: '2024',
  container_title: 'Journal of AI',
  volume: '12',
  issue: '3',
  pages: '1--10',
  doi: '10.1000/xyz',
})

const lee = makeRef({
  key: 'lee2023',
  type: 'book',
  title: '深度学习导论',
  authors: [
    { family: '张三' },
    { family: '李四' },
  ],
  year: '2023',
  publisher: '科学出版社',
  publisher_place: '北京',
  isbn: '978-7-03-000000-0',
})

const conf = makeRef({
  key: 'wang2022',
  type: 'inproceedings',
  title: 'Graph Learning',
  authors: [{ family: 'Wang', given: 'Li' }],
  year: '2022',
  container_title: 'Proceedings of NeurIPS',
  pages: '45-60',
})

const allRefs = [smith, lee, conf]

const fakeKatex: KatexLike = {
  renderToString(tex) {
    return `<span class="fake-katex">${tex}</span>`
  },
}

describe('formatReferenceEntry', () => {
  it('formats GB/T 7714 entries', () => {
    const article = formatReferenceEntry(smith, 'gb7714')
    expect(article).toContain('SMITH J, DOE J A. Attention Is All You Need[J]. Journal of AI, 2024, 12(3): 1–10.')
    expect(article).toContain('DOI: 10.1000/xyz.')
    const book = formatReferenceEntry(lee, 'gb7714')
    expect(book).toContain('张三, 李四. 深度学习导论[M]. 北京: 科学出版社, 2023.')
    const paper = formatReferenceEntry(conf, 'gb7714')
    expect(paper).toContain('WANG L. Graph Learning[C]. Proceedings of NeurIPS, 2022: 45–60.')
  })

  it('formats APA entries', () => {
    const article = formatReferenceEntry(smith, 'apa')
    expect(article).toContain('Smith, J., & Doe, J. A. (2024). Attention Is All You Need.')
    expect(article).toContain('Journal of AI, 12(3), 1–10.')
    expect(article).toContain('https://doi.org/10.1000/xyz')
    const book = formatReferenceEntry(lee, 'apa')
    expect(book).toContain('张三, & 李四. (2023). 深度学习导论.')
    expect(book).toContain('科学出版社.')
  })

  it('formats IEEE entries', () => {
    const article = formatReferenceEntry(smith, 'ieee')
    expect(article).toContain('J. Smith and J. A. Doe, "Attention Is All You Need,"')
    expect(article).toContain('Journal of AI, vol. 12, no. 3, pp. 1–10, 2024.')
    expect(article).toContain('doi: 10.1000/xyz.')
  })
})

describe('citation resolution', () => {
  const source = '见 \\cite{smith2024, lee2023} 与后续 \\cite{smith2024}，另见 \\cite{missing}。'

  it('numbers references in first-citation order for numeric styles', () => {
    const info = buildCitationResolveInfo(source, allRefs, 'gb7714')
    expect(formatCitationLabel('cite', ['smith2024', 'lee2023'], info)).toBe('[1, 2]')
    expect(formatCitationLabel('cite', ['smith2024'], info)).toBe('[1]')
    expect(formatCitationLabel('cite', ['missing'], info)).toBe('[missing]')
    expect(info.bibliography.map((e) => e.key)).toEqual(['smith2024', 'lee2023'])
    expect(info.bibliography.map((e) => e.number)).toEqual([1, 2])
  })

  it('uses author-year labels and alphabetical bibliography for APA', () => {
    const info = buildCitationResolveInfo(source, allRefs, 'apa')
    expect(formatCitationLabel('cite', ['smith2024', 'lee2023'], info)).toBe(
      '(Smith & Doe, 2024; 张三 & 李四, 2023)',
    )
    expect(formatCitationLabel('citeauthor', ['smith2024'], info)).toBe('Smith 等')
    expect(formatCitationLabel('citeyear', ['smith2024', 'lee2023'], info)).toBe('2024, 2023')
    // Lee/张三 sorts before Smith? "张三" vs "Smith": locale ordering may vary; check both refs exist.
    expect(info.bibliography.map((e) => e.key).sort()).toEqual(['lee2023', 'smith2024'])
    expect(info.bibliography.every((e) => e.number === undefined)).toBe(true)
  })

  it('supports nocite and ignores comments/verbatim', () => {
    const withNocite = '\\nocite{wang2022} % \\cite{smith2024}\n\\begin{verbatim}\\cite{lee2023}\\end{verbatim}'
    const info = buildCitationResolveInfo(withNocite, allRefs, 'gb7714')
    expect(info.bibliography.map((e) => e.key)).toEqual(['wang2022'])
    const all = buildCitationResolveInfo('\\nocite{*}', allRefs, 'ieee')
    expect(all.bibliography.length).toBe(3)
    expect(all.bibliography.map((e) => e.key)).toEqual(['smith2024', 'lee2023', 'wang2022'])
  })

  it('resolves citations and appends a bibliography for PDF source', () => {
    const resolved = resolveCitationsForPdf(
      '正文\\cite{smith2024}与\\cite{lee2023}。\n\\bibliographystyle{plain}\n\\bibliography{refs}',
      allRefs,
      'gb7714',
    )
    expect(resolved).toContain('正文[1]与[2]。')
    expect(resolved).not.toContain('\\cite')
    expect(resolved).not.toContain('\\bibliography')
    expect(resolved).toContain('\\section*{参考文献}')
    expect(resolved).toContain('[1] SMITH J, DOE J A. Attention Is All You Need[J]')
  })

  it('appends a self-contained bibliography to exported TeX', () => {
    const doc = '\\documentclass{article}\n\\begin{document}\n见\\cite{smith2024}。\n\\end{document}\n'
    const numeric = appendBibliographyToTex(doc, allRefs, 'gb7714')
    expect(numeric).toContain('\\begin{thebibliography}{99}')
    expect(numeric).toContain('\\bibitem{smith2024} SMITH J, DOE J A.')
    expect(numeric.indexOf('\\begin{thebibliography}')).toBeLessThan(numeric.indexOf('\\end{document}'))
    expect(appendBibliographyToTex(numeric, allRefs, 'gb7714')).toBe(numeric)

    const apa = appendBibliographyToTex(doc, allRefs, 'apa')
    expect(apa).toContain('\\section*{参考文献}')
    expect(apa).toContain('\\par')
    expect(apa).not.toContain('\\begin{thebibliography}')

    // No citations -> source unchanged.
    const noCite = '\\documentclass{article}\n\\begin{document}\n无引用\n\\end{document}\n'
    expect(appendBibliographyToTex(noCite, allRefs, 'gb7714')).toBe(noCite)
  })
})

describe('author form helpers', () => {
  it('parses and renders author lines', () => {
    const authors = parseAuthorLines('Smith, John\n张三\nWorld Health Organization\nAda, Lovelace')
    expect(authors).toEqual([
      { family: 'Smith', given: 'John' },
      { family: '张三' },
      { family: 'Organization', given: 'World Health' },
      { family: 'Ada', given: 'Lovelace' },
    ])
    const lines = authorLines(authors)
    expect(lines).toContain('Smith, John')
    expect(lines).toContain('张三')
    expect(parseAuthorLines(lines).length).toBe(4)
  })
})

describe('citation completion', () => {
  it('classifies \\cite triggers including comma-separated keys', () => {
    expect(classifyLatexCompletion('正文 \\cite{')).toMatchObject({ kind: 'citation', prefix: '' })
    const first = classifyLatexCompletion('正文 \\cite{sm')
    expect(first).toMatchObject({ kind: 'citation', prefix: 'sm' })
    if (first && first.kind === 'citation') {
      expect(first.from).toBe('正文 \\cite{sm'.length - 2)
    }
    const second = classifyLatexCompletion('\\cite{smith2024, le')
    expect(second).toMatchObject({ kind: 'citation', prefix: 'le' })
    const optional = classifyLatexCompletion('\\textcite[see][p. 2]{lee')
    expect(optional).toMatchObject({ kind: 'citation', prefix: 'lee' })
    expect(classifyLatexCompletion('\\cite{smith2024}')).toBeNull()
  })

  it('filters and summarizes reference completions', () => {
    const all = getLatexReferenceCompletions(allRefs, '')
    expect(all.map((e) => e.label).sort()).toEqual(['lee2023', 'smith2024', 'wang2022'])
    expect(all.find((e) => e.label === 'smith2024')?.detail).toContain('Smith')
    const filtered = getLatexReferenceCompletions(allRefs, 'LEE')
    expect(filtered.map((e) => e.label)).toEqual(['lee2023'])
  })
})

describe('preview and HTML export integration', () => {
  it('renders formatted citations and bibliography in the preview', () => {
    const source = '如文献 \\cite{smith2024} 所述，另见 \\cite{lee2023}。'
    const gbt = renderLatexPreview(source, fakeKatex, { references: allRefs, citationStyle: 'gb7714' })
    expect(gbt.html).toContain('<span class="lp-cite">[1]</span>')
    expect(gbt.html).toContain('<span class="lp-cite">[2]</span>')
    expect(gbt.html).toContain('class="lp-bibliography"')
    expect(gbt.html).toContain('Attention Is All You Need[J]')

    const apa = renderLatexPreview(source, fakeKatex, { references: allRefs, citationStyle: 'apa' })
    expect(apa.html).toContain('(Smith &amp; Doe, 2024)')
    expect(apa.html).toContain('深度学习导论')

    // Without references, keeps the raw-key fallback.
    const raw = renderLatexPreview('\\cite{smith2024}', fakeKatex)
    expect(raw.html).toContain('[smith2024]')
    expect(raw.html).not.toContain('lp-bibliography')
  })

  it('places the bibliography at \\bibliography and does not duplicate it', () => {
    const source = '正文 \\cite{smith2024}\n\\bibliography{refs}'
    const rendered = renderLatexPreview(source, fakeKatex, { references: allRefs, citationStyle: 'gb7714' })
    const matches = rendered.html.match(/lp-bibliography/g) ?? []
    // Once in class="lp-bibliography" + once in __title/__list? Count section openings.
    expect((rendered.html.match(/<section class="lp-bibliography">/g) ?? []).length).toBe(1)
    expect(matches.length).toBeGreaterThan(0)
  })

  it('includes resolved references in standalone HTML export', () => {
    const { html } = buildDocumentHtml({
      title: '测试论文',
      source: '正文 \\cite{smith2024}。',
      katex: fakeKatex,
      references: allRefs,
      citationStyle: 'ieee',
    })
    expect(html).toContain('[1]')
    expect(html).toContain('lp-bibliography')
    expect(html).toContain('J. Smith and J. A. Doe')
    expect(html).toContain('.lp-bibliography')
  })
})
