/**
 * Pure reference-library helpers: citation style formatting, \cite resolution
 * for preview/PDF/TeX export, and per-document citation style persistence.
 * No DOM/network dependencies (except guarded localStorage helpers).
 */
import type {
  CitationStyle,
  Reference,
  ReferenceAuthor,
  ReferenceInput,
  ReferenceType,
} from '~/types/reference'

export const CITATION_STYLES: Array<{ value: CitationStyle; label: string; description: string }> = [
  { value: 'gb7714', label: 'GB/T 7714', description: '国标顺序编码制（[1]）' },
  { value: 'apa', label: 'APA 7', description: '作者-年份制（(Smith, 2024)）' },
  { value: 'ieee', label: 'IEEE', description: '工程类顺序编码制（[1]）' },
]

export function parseCitationStyle(raw: string | null | undefined): CitationStyle {
  return raw === 'apa' || raw === 'ieee' ? raw : 'gb7714'
}

const STYLE_STORAGE_PREFIX = 'deepwrite.citationStyle.'

export function loadDocumentCitationStyle(documentId: string): CitationStyle {
  try {
    if (typeof window === 'undefined' || !documentId) return 'gb7714'
    return parseCitationStyle(window.localStorage.getItem(STYLE_STORAGE_PREFIX + documentId))
  } catch {
    return 'gb7714'
  }
}

export function saveDocumentCitationStyle(documentId: string, style: CitationStyle): void {
  try {
    if (typeof window === 'undefined' || !documentId) return
    window.localStorage.setItem(STYLE_STORAGE_PREFIX + documentId, style)
  } catch {
    // Storage can be unavailable (private mode); style still applies in memory.
  }
}

export function emptyReferenceInput(): ReferenceInput {
  return {
    key: '',
    type: 'article',
    title: '',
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
  }
}

export function isCjkText(s: string): boolean {
  return /[\u3400-\u9fff\u3040-\u30ff\uac00-\ud7af]/.test(s)
}

export function authorPlain(a: ReferenceAuthor): string {
  if (a.literal) return a.literal
  if (!a.family && !a.given) return ''
  if (isCjkText(`${a.family}${a.given ?? ''}`)) return `${a.family}${a.given ?? ''}`
  return [a.given, a.family].filter(Boolean).join(' ')
}

export function authorShort(a: ReferenceAuthor): string {
  if (a.literal) return a.literal
  if (isCjkText(a.family)) return `${a.family}${a.given ?? ''}`
  return a.family || (a.given ?? '')
}

function initials(given: string, withDots: boolean): string {
  return given
    .split(/[\s.-]+/)
    .filter(Boolean)
    .map((part) => {
      const first = Array.from(part)[0] ?? ''
      return withDots ? `${first.toUpperCase()}.` : first.toUpperCase()
    })
    .join(' ')
}

function formatGbtAuthors(authors: ReferenceAuthor[]): string {
  const list = authors.filter((a) => authorPlain(a))
  if (list.length === 0) return ''
  const shown = list.slice(0, 3).map((a) => {
    if (a.literal) return a.literal
    if (isCjkText(`${a.family}${a.given ?? ''}`)) return `${a.family}${a.given ?? ''}`
    return `${a.family.toUpperCase()}${a.given ? ' ' + initials(a.given, false) : ''}`
  })
  if (list.length > 3) {
    shown.push(isCjkText(authorPlain(list[0]!)) ? '等' : 'et al.')
  }
  return shown.join(', ')
}

function formatApaAuthors(authors: ReferenceAuthor[]): string {
  const list = authors.filter((a) => authorPlain(a))
  if (list.length === 0) return ''
  const one = (a: ReferenceAuthor) => {
    if (a.literal) return a.literal
    if (isCjkText(`${a.family}${a.given ?? ''}`)) return `${a.family}${a.given ?? ''}`
    return a.given ? `${a.family}, ${initials(a.given, true)}` : a.family
  }
  if (list.length === 1) return one(list[0]!)
  if (list.length === 2) return `${one(list[0]!)}, & ${one(list[1]!)}`
  if (list.length > 20) {
    const first19 = list.slice(0, 19).map(one).join(', ')
    return `${first19}, ... ${one(list[list.length - 1]!)}`
  }
  return `${list
    .slice(0, -1)
    .map(one)
    .join(', ')}, & ${one(list[list.length - 1]!)}`
}

function formatIeeeAuthors(authors: ReferenceAuthor[]): string {
  const list = authors.filter((a) => authorPlain(a))
  if (list.length === 0) return ''
  const shown = list.slice(0, 6).map((a) => {
    if (a.literal) return a.literal
    if (isCjkText(`${a.family}${a.given ?? ''}`)) return `${a.family}${a.given ?? ''}`
    return a.given ? `${initials(a.given, true)} ${a.family}` : a.family
  })
  if (list.length > 6) shown.push('et al.')
  if (shown.length === 1) return shown[0]!
  if (shown.length === 2) return `${shown[0]} and ${shown[1]}`
  return `${shown.slice(0, -1).join(', ')}, and ${shown[shown.length - 1]}`
}

function pagesDash(pages: string): string {
  return pages
    .replace(/\s*[-–—]{2,}\s*/g, '–')
    .replace(/(\d)\s*-\s*(?=\d)/g, '$1–')
    .trim()
}

function cleanTitle(title: string): string {
  return title.trim().replace(/\s+/g, ' ').replace(/[.。]+$/, '')
}

function cleanText(s: string): string {
  return s.trim().replace(/\s+/g, ' ')
}

function joinNonEmpty(parts: string[], sep = ' '): string {
  return parts.map((p) => p.trim()).filter(Boolean).join(sep)
}

function ensurePeriod(s: string): string {
  const trimmed = s.trim()
  if (!trimmed) return ''
  return /[.!?。！？]$/.test(trimmed) ? trimmed : `${trimmed}.`
}

const TYPE_CODE: Record<ReferenceType, string> = {
  article: 'J',
  book: 'M',
  inproceedings: 'C',
  incollection: 'C',
  thesis: 'D',
  report: 'R',
  misc: 'Z',
}

function doiUrl(doi: string): string {
  const clean = doi.trim()
  if (!clean) return ''
  return /^https?:\/\//i.test(clean) ? clean : `https://doi.org/${clean}`
}

/** Format one bibliography entry as plain text in the selected citation style. */
export function formatReferenceEntry(ref: Reference, style: CitationStyle): string {
  const title = cleanTitle(ref.title)
  const year = cleanText(ref.year)
  const pages = pagesDash(ref.pages)
  const venue = cleanText(ref.container_title)
  const publisher = cleanText(ref.publisher || ref.institution)
  const place = cleanText(ref.publisher_place)
  const doi = cleanText(ref.doi)
  const url = cleanText(ref.url)

  if (style === 'apa') {
    const authors = formatApaAuthors(ref.authors)
    const head = joinNonEmpty([authors ? ensurePeriod(authors) : '', year ? `(${year}).` : '(n.d.).', `${title}.`])
    let body = ''
    switch (ref.type) {
      case 'article': {
        const volumeIssue = ref.volume?.trim()
          ? `${ref.volume.trim()}${ref.issue?.trim() ? `(${ref.issue.trim()})` : ''}`
          : ref.issue?.trim()
            ? `(${ref.issue.trim()})`
            : ''
        const tail = [venue, volumeIssue, pages].filter(Boolean).join(', ')
        body = tail ? `${tail}.` : ''
        break
      }
      case 'inproceedings':
      case 'incollection':
        body = ensurePeriod(
          joinNonEmpty([
            `In ${venue || '会议论文集'}`,
            pages ? `(pp. ${pages})` : '',
            publisher,
          ]),
        )
        break
      case 'book':
      case 'thesis':
      case 'report':
        body = publisher ? ensurePeriod([place, publisher].filter(Boolean).join(': ')) : ''
        break
      default:
        body = publisher ? ensurePeriod(publisher) : ''
    }
    const link = doi ? doiUrl(doi) : url
    return joinNonEmpty([head, body, link])
  }

  if (style === 'ieee') {
    const authors = formatIeeeAuthors(ref.authors)
    const head = authors ? `${authors}, "${title},"` : `"${title},"`
    let body = ''
    switch (ref.type) {
      case 'article': {
        const parts = [
          venue,
          ref.volume?.trim() ? `vol. ${ref.volume.trim()}` : '',
          ref.issue?.trim() ? `no. ${ref.issue.trim()}` : '',
          pages ? `pp. ${pages}` : '',
          year,
        ]
        body = ensurePeriod(joinNonEmpty(parts, ', '))
        break
      }
      case 'inproceedings':
      case 'incollection': {
        const parts = [`in ${venue || 'Proceedings'}`, pages ? `pp. ${pages}` : '', year]
        body = ensurePeriod(joinNonEmpty(parts, ', '))
        break
      }
      case 'book':
      case 'thesis':
      case 'report':
      case 'misc':
      default:
        body = ensurePeriod(joinNonEmpty([publisher, year], ', '))
        break
    }
    const link = doi ? `doi: ${doi}.` : url
    return joinNonEmpty([head, body, link])
  }

  // GB/T 7714-2015 (numeric)
  const authors = formatGbtAuthors(ref.authors)
  const code = ref.type === 'misc' && url && !publisher ? 'EB/OL' : TYPE_CODE[ref.type] ?? 'Z'
  const lead = joinNonEmpty([authors ? `${authors}.` : '', `${title}[${code}]`])
  let rest = ''
  switch (ref.type) {
    case 'article': {
      // 刊名, 年, 卷(期): 页码.
      const venuePart = venue ? `${venue}, ` : ''
      let yearVol = year
      if (ref.volume?.trim()) {
        yearVol += year ? `, ${ref.volume.trim()}` : ref.volume.trim()
      }
      if (ref.issue?.trim()) yearVol += `(${ref.issue.trim()})`
      rest = `${venuePart}${yearVol}${pages ? `: ${pages}` : ''}`
      break
    }
    case 'book':
    case 'thesis':
    case 'report': {
      const pub = place && publisher ? `${place}: ${publisher}` : publisher || place
      rest = joinNonEmpty([pub, year], ', ')
      break
    }
    case 'inproceedings':
    case 'incollection':
      rest = joinNonEmpty([venue, year], ', ')
      if (pages) rest += `${rest ? ': ' : ''}${pages}`
      break
    default:
      rest = joinNonEmpty([publisher, year], ', ')
  }
  let out = ensurePeriod(lead)
  if (rest) out += ` ${ensurePeriod(rest)}`
  if (doi) out += ` DOI: ${doi}.`
  else if (url) out += ` ${url}.`
  return out.replace(/\s+/g, ' ').trim()
}

export function formatReferenceAuthorsBrief(ref: Reference): string {
  if (!ref.authors?.length) return ''
  return authorShort(ref.authors[0]!)
}

/** One-line summary for pickers, completion details and lists. */
export function referenceSummary(ref: Reference): string {
  const first = formatReferenceAuthorsBrief(ref)
  const bits = [first, ref.year ? `(${ref.year})` : '', ref.title].filter(Boolean)
  return bits.join(' ')
}

/** Parse one-author-per-line form input into structured authors. */
export function parseAuthorLines(text: string): ReferenceAuthor[] {
  const out: ReferenceAuthor[] = []
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim().replace(/\s+/g, ' ')
    if (!line) continue
    const comma = line.indexOf(',')
    if (comma > 0) {
      const family = line.slice(0, comma).trim()
      const given = line.slice(comma + 1).trim()
      if (family) out.push(given ? { family, given } : { family })
      continue
    }
    // No comma: CJK names and single-token organizations are whole names;
    // Latin "Given Family" splits on the last space.
    if (isCjkText(line) || !line.includes(' ')) {
      out.push({ family: line })
    } else {
      const parts = line.split(' ')
      const family = parts.pop() ?? ''
      out.push({ family, given: parts.join(' ') })
    }
  }
  return out
}

/** Render structured authors for the one-per-line form textarea. */
export function authorLines(authors: ReferenceAuthor[] | undefined): string {
  return (authors ?? [])
    .map((a) => {
      if (a.literal) return a.literal
      if (isCjkText(a.family)) return `${a.family}${a.given ?? ''}`
      return a.given ? `${a.family}, ${a.given}` : a.family
    })
    .filter(Boolean)
    .join('\n')
}

export function referenceInputFrom(ref: Reference): ReferenceInput {
  return {
    key: ref.key,
    type: ref.type,
    title: ref.title,
    authors: ref.authors.map((a) => ({ ...a })),
    editors: ref.editors.map((a) => ({ ...a })),
    year: ref.year,
    container_title: ref.container_title,
    publisher: ref.publisher,
    publisher_place: ref.publisher_place,
    institution: ref.institution,
    volume: ref.volume,
    issue: ref.issue,
    pages: ref.pages,
    edition: ref.edition,
    doi: ref.doi,
    url: ref.url,
    isbn: ref.isbn,
    note: ref.note,
  }
}

/* ------------------------------ Citation resolution ------------------------------ */

export const CITE_COMMANDS = new Set([
  'cite',
  'citep',
  'citet',
  'citealp',
  'citeauthor',
  'citeyear',
  'autocite',
  'parencite',
  'textcite',
  'nocite',
])

const VERBATIM_ENVS = ['verbatim', 'verbatim*', 'lstlisting', 'minted', 'Verbatim', 'alltt', 'comment']

export interface CitationHit {
  command: string
  keys: string[]
  start: number
  end: number
  raw: string
}

/** Find \cite-like commands outside comments and verbatim environments. */
export function findCitationCommands(source: string): CitationHit[] {
  const hits: CitationHit[] = []
  const src = source || ''
  let i = 0
  while (i < src.length) {
    const ch = src[i]!
    if (ch === '%') {
      while (i < src.length && src[i] !== '\n') i++
      continue
    }
    if (ch === '\\') {
      // Skip verbatim environments wholesale.
      const beginMatch = /^\\begin\{([a-zA-Z*]+)\}/.exec(src.slice(i))
      if (beginMatch && VERBATIM_ENVS.includes(beginMatch[1]!)) {
        const env = beginMatch[1]!
        const endToken = `\\end{${env}}`
        const endIdx = src.indexOf(endToken, i + beginMatch[0].length)
        i = endIdx >= 0 ? endIdx + endToken.length : src.length
        continue
      }
      const cmdMatch = /^\\([a-zA-Z]+)(\*?)/.exec(src.slice(i))
      if (!cmdMatch) {
        i += 2
        continue
      }
      const command = cmdMatch[1]!
      if (!CITE_COMMANDS.has(command)) {
        i += cmdMatch[0].length
        continue
      }
      let j = i + cmdMatch[0].length
      // Up to two optional arguments, e.g. \cite[pre][post]{key}.
      for (let n = 0; n < 2; n++) {
        while (j < src.length && /\s/.test(src[j]!)) j++
        if (src[j] !== '[') break
        let depth = 0
        let k = j
        for (; k < src.length; k++) {
          if (src[k] === '\\') {
            k++
            continue
          }
          if (src[k] === '[') depth++
          else if (src[k] === ']') {
            depth--
            if (depth === 0) {
              k++
              break
            }
          }
        }
        j = k
      }
      while (j < src.length && /\s/.test(src[j]!)) j++
      if (src[j] !== '{') {
        i = j
        continue
      }
      let depth = 0
      let k = j
      for (; k < src.length; k++) {
        if (src[k] === '\\') {
          k++
          continue
        }
        if (src[k] === '{') depth++
        else if (src[k] === '}') {
          depth--
          if (depth === 0) break
        }
      }
      if (k >= src.length) {
        i = j + 1
        continue
      }
      const inner = src.slice(j + 1, k)
      const keys = inner
        .split(',')
        .map((part) => part.trim())
        .filter(Boolean)
      hits.push({ command, keys, start: i, end: k + 1, raw: src.slice(i, k + 1) })
      i = k + 1
      continue
    }
    i++
  }
  return hits
}

export interface CitationResolveInfo {
  style: CitationStyle
  numberByKey: Map<string, number>
  refByKey: Map<string, Reference>
  citedRefs: Reference[]
  bibliography: Array<{ key: string; number?: number; text: string }>
  hits: CitationHit[]
}

function normalizeKey(key: string): string {
  return key.trim().toLowerCase()
}

function buildRefLookup(references: Reference[]): Map<string, Reference> {
  const map = new Map<string, Reference>()
  for (const ref of references) {
    if (!ref?.key) continue
    map.set(normalizeKey(ref.key), ref)
  }
  return map
}

export function buildCitationResolveInfo(
  source: string,
  references: Reference[],
  style: CitationStyle,
): CitationResolveInfo {
  const refByKey = buildRefLookup(references)
  const hits = findCitationCommands(source)
  const numberByKey = new Map<string, number>()
  const orderKeys: string[] = []
  const citedRefs: Reference[] = []
  const seen = new Set<string>()
  const addRef = (ref: Reference) => {
    const k = normalizeKey(ref.key)
    if (seen.has(k)) return
    seen.add(k)
    citedRefs.push(ref)
  }
  for (const hit of hits) {
    if (hit.command === 'nocite') continue
    for (const key of hit.keys) {
      const ref = refByKey.get(normalizeKey(key))
      if (!ref) continue
      const k = normalizeKey(ref.key)
      addRef(ref)
      if (!numberByKey.has(k)) {
        orderKeys.push(k)
        numberByKey.set(k, orderKeys.length)
      }
    }
  }
  for (const hit of hits) {
    if (hit.command !== 'nocite') continue
    for (const key of hit.keys) {
      if (key === '*') {
        for (const ref of references) addRef(ref)
        continue
      }
      const ref = refByKey.get(normalizeKey(key))
      if (ref) addRef(ref)
    }
  }
  const isNumeric = style !== 'apa'
  const bibliographyRefs = [...citedRefs]
  if (!isNumeric) {
    bibliographyRefs.sort((a, b) => {
      const fa = a.authors?.[0] ? authorShort(a.authors[0]) : ''
      const fb = b.authors?.[0] ? authorShort(b.authors[0]) : ''
      const cmp = fa.localeCompare(fb, 'zh-Hans-CN')
      if (cmp !== 0) return cmp
      const yc = (a.year || '').localeCompare(b.year || '')
      if (yc !== 0) return yc
      return a.title.localeCompare(b.title, 'zh-Hans-CN')
    })
  }
  const bibliography = bibliographyRefs.map((ref) => {
    const k = normalizeKey(ref.key)
    const num = numberByKey.get(k)
    return {
      key: ref.key,
      number: isNumeric && num ? num : undefined,
      text: formatReferenceEntry(ref, style),
    }
  })
  return { style, numberByKey, refByKey, citedRefs, bibliography, hits }
}

function apaInTextAuthor(ref: Reference): string {
  const names = (ref.authors || []).filter((a) => authorPlain(a))
  if (names.length === 0) return cleanTitle(ref.title).split(/\s+/).slice(0, 2).join(' ') || ref.key
  if (names.length === 1) return authorShort(names[0]!)
  if (names.length === 2) return `${authorShort(names[0]!)} & ${authorShort(names[1]!)}`
  return `${authorShort(names[0]!)} et al.`
}

/** Render one \cite command's inline label (without surrounding span markup). */
export function formatCitationLabel(
  command: string,
  keys: string[],
  info: CitationResolveInfo,
): string {
  const resolved = keys.map((key) => info.refByKey.get(normalizeKey(key)))
  if (command === 'citeauthor') {
    return keys
      .map((key, idx) => {
        const ref = resolved[idx]
        if (!ref) return key
        const names = (ref.authors || []).filter((a) => authorPlain(a))
        if (names.length === 0) return ref.key
        return names.length > 1 ? `${authorShort(names[0]!)} 等` : authorShort(names[0]!)
      })
      .join(', ')
  }
  if (command === 'citeyear') {
    return keys.map((key, idx) => resolved[idx]?.year || key).join(', ')
  }
  if (info.style === 'apa') {
    const labels = keys.map((key, idx) => {
      const ref = resolved[idx]
      if (!ref) return key
      const author = apaInTextAuthor(ref)
      const year = ref.year || 'n.d.'
      return `${author}, ${year}`
    })
    return `(${Array.from(new Set(labels)).join('; ')})`
  }
  const labels: string[] = []
  for (let idx = 0; idx < keys.length; idx++) {
    const key = keys[idx]!
    const ref = resolved[idx]
    if (!ref) {
      labels.push(key)
      continue
    }
    const num = info.numberByKey.get(normalizeKey(ref.key))
    labels.push(num ? String(num) : key)
  }
  return `[${Array.from(new Set(labels)).join(', ')}]`
}

function escapeLatexText(text: string): string {
  return text
    .replace(/\\/g, '')
    .replace(/([&%$#_{}])/g, '\\$1')
    .replace(/~/g, ' ')
    .replace(/\^/g, ' ')
}

/**
 * Resolve citations to plain text and append a bibliography for the
 * text-based PDF parser, which has no knowledge of the reference library.
 */
export function resolveCitationsForPdf(
  source: string,
  references: Reference[],
  style: CitationStyle,
): string {
  const info = buildCitationResolveInfo(source, references, style)
  if (info.hits.length === 0) return source
  let out = ''
  let prev = 0
  for (const hit of info.hits) {
    out += source.slice(prev, hit.start)
    if (hit.command !== 'nocite') {
      const label = formatCitationLabel(hit.command, hit.keys, info)
      // Escape LaTeX-special characters introduced by author names/titles.
      out += label.replace(/([&%$#_])/g, '\\$1')
    }
    prev = hit.end
  }
  out += source.slice(prev)
  // Remove bibliography directives; the generated list is appended below.
  out = out.replace(/\\bibliographystyle\{[^}]*\}/g, '').replace(/\\bibliography\{[^}]*\}/g, '').replace(/\\printbibliography(\[[^\]]*\])?/g, '')
  if (info.bibliography.length > 0) {
    const entries = info.bibliography
      .map((entry) => {
        const prefix = entry.number ? `[${entry.number}] ` : ''
        return `${prefix}${escapeLatexText(entry.text)}`
      })
      .join('\n\n')
    out += `\n\n\\section*{参考文献}\n\n${entries}\n`
  }
  return out
}

/**
 * Append a self-contained bibliography to exported LaTeX source. Numeric
 * styles use thebibliography (LaTeX auto-numbers \bibitem); APA uses plain
 * hanging paragraphs. Does nothing when there are no cited references or a
 * bibliography is already present.
 */
export function appendBibliographyToTex(
  source: string,
  references: Reference[],
  style: CitationStyle,
): string {
  if (!source || /\\begin\{thebibliography\}/.test(source) || /% DeepWrite bibliography/.test(source)) {
    return source
  }
  const info = buildCitationResolveInfo(source, references, style)
  if (info.bibliography.length === 0) return source
  let block = '\n\n% DeepWrite bibliography (generated from reference library)\n'
  if (style === 'apa') {
    block += '\\section*{参考文献}\n\n'
    block += info.bibliography
      .map((entry) => `${escapeLatexText(entry.text)}\\par`)
      .join('\n\n')
    block += '\n'
  } else {
    block += '\\begin{thebibliography}{99}\n'
    for (const entry of info.bibliography) {
      block += `\\bibitem{${entry.key}} ${escapeLatexText(entry.text)}\n`
    }
    block += '\\end{thebibliography}\n'
  }
  const endDoc = source.lastIndexOf('\\end{document}')
  if (endDoc >= 0) {
    return `${source.slice(0, endDoc).replace(/\s+$/, '')}${block}\n${source.slice(endDoc)}`
  }
  return `${source.replace(/\s+$/, '')}${block}`
}

/** Whether the source contains any \cite-like command (used for export hints). */
export function hasCitations(source: string): boolean {
  return findCitationCommands(source).length > 0
}
