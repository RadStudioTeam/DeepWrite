/**
 * Text-based PDF export for LaTeX documents.
 *
 * The PDF contains real, selectable and copyable text (not page images). Chinese
 * and Latin text use the PDF standard Simplified Chinese CID font
 * `STSong-Light` with the `UniGB-UCS2-H` CMap, so no font file has to be
 * embedded or downloaded. Text is laid out into A4 pages (headings, paragraphs,
 * lists, quotes, code blocks, tables and Unicode math) and written directly as
 * PDF content streams.
 */
import {
  parseLatexDocument,
  type InlineRun,
  type ParsedLatexDocument,
  type PdfBlock,
} from '~/utils/pdfLatex'
import { normalizeTypography, type DocumentTypographyOptions } from '~/utils/typography'
import { resolveCitationsForPdf } from '~/utils/references'
import type { CitationStyle, Reference } from '~/types/reference'

const PAGE_WIDTH = 595.28
const PAGE_HEIGHT = 841.89
const MARGIN_X = 64
const MARGIN_TOP = 64
const MARGIN_BOTTOM = 68
const CONTENT_WIDTH = PAGE_WIDTH - MARGIN_X * 2
const CONTENT_BOTTOM = PAGE_HEIGHT - MARGIN_BOTTOM

interface LayoutMetrics {
  bodySize: number
  bodyLineHeight: number
  lineSpacing: number
  scale: number
  codeSize: number
  codeLineHeight: number
  tableSize: number
  tableLineHeight: number
  mathSize: number
  mathLineHeight: number
  firstLineIndent: boolean
  firstLineIndentWidth: number
}

function createMetrics(options?: Partial<DocumentTypographyOptions>): LayoutMetrics {
  const typo = normalizeTypography(options ?? {})
  const scale = typo.bodySize / 12
  return {
    bodySize: typo.bodySize,
    bodyLineHeight: typo.bodySize * typo.lineSpacing,
    lineSpacing: typo.lineSpacing,
    scale,
    codeSize: 10 * scale,
    codeLineHeight: 10 * scale * 1.45,
    tableSize: 10 * scale,
    tableLineHeight: 10 * scale * 1.55,
    mathSize: typo.bodySize,
    mathLineHeight: Math.max(typo.bodySize * typo.lineSpacing, typo.bodySize * 1.55),
    firstLineIndent: typo.firstLineIndent,
    firstLineIndentWidth: typo.firstLineIndent ? typo.bodySize * 2 : 0,
  }
}

const COLOR_INK = '0.125 0.113 0.094'
const COLOR_INK_2 = '0.227 0.208 0.176'
const COLOR_MUTED = '0.42 0.392 0.349'
const COLOR_ACCENT = '0.725 0.29 0.184'
const COLOR_RULE = '0.867 0.839 0.784'
const COLOR_CODE_BG = '0.965 0.949 0.918'
const COLOR_TABLE_HEAD = '0.965 0.949 0.918'

/** Times-like advance widths for ASCII 32..126 (1/1000 em). */
const ASCII_WIDTHS: number[] = [
  250, 333, 408, 500, 500, 833, 778, 180, 333, 333, 500, 564, 250, 333, 250, 278,
  500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
  278, 278, 564, 564, 564, 444, 921,
  722, 667, 667, 722, 611, 556, 722, 722, 333, 389, 722, 611, 889, 722, 722, 556, 722, 667, 556, 611, 722, 722, 944, 722, 722, 611,
  333, 278, 333, 469, 500, 333,
  444, 500, 444, 500, 444, 333, 500, 500, 278, 278, 500, 278, 778, 500, 500, 500, 500, 333, 389, 278, 500, 500, 722, 500, 500, 444,
  480, 200, 480, 541,
]

/**
 * Characters missing from the Adobe-GB1 CMap are replaced with readable
 * equivalents that are guaranteed to render and copy in STSong-Light.
 */
const GLYPH_FALLBACKS: Record<string, string> = {
  '•': '・',
  '·': '*',
  '∙': '*',
  '⋅': '*',
  '◦': 'o',
  '²': '^2',
  '³': '^3',
  '¹': '^1',
  '⁰': '^0',
  '⁴': '^4',
  '⁵': '^5',
  '⁶': '^6',
  '⁷': '^7',
  '⁸': '^8',
  '⁹': '^9',
  '₀': '0',
  '₁': '1',
  '₂': '2',
  '₃': '3',
  '₄': '4',
  '₅': '5',
  '₆': '6',
  '₇': '7',
  '₈': '8',
  '₉': '9',
  '∂': 'd',
  '∇': 'grad ',
  '∀': 'for all ',
  '∃': 'exists ',
  '∉': 'not in ',
  '⊂': 'subset of ',
  '⊆': 'subset of ',
  '⊃': 'superset of ',
  '⊇': 'superset of ',
  '↔': '<->',
  '⇒': '=>',
  '⇔': '<=>',
  '⊗': '(x)',
  '∼': '~',
  '≃': '~',
  '≅': '~',
  '∘': 'o',
  '↦': '->',
  '∓': '-/+',
  '∅': '空集',
  '✓': '[v]',
  '✔': '[v]',
  '▸': '>',
  '▶': '>',
  '¶': 'P',
  '†': '+',
  '‡': '++',
  '✕': 'x',
  '✖': 'x',
  'ℓ': 'l',
  'ℏ': 'h',
  'ℜ': 'Re',
  'ℑ': 'Im',
  'ℝ': 'R',
  'ℕ': 'N',
  'ℤ': 'Z',
  'ℚ': 'Q',
  'ℂ': 'C',
  'ϑ': 'θ',
  'ϖ': 'π',
  'ς': 'σ',
  '\u00a0': ' ',
}

const CLOSING_PUNCTUATION = new Set(
  Array.from('、。，．；：？！）】》」』”’…—·%.,;:!?)]}>〉'),
)

function fmt(value: number): string {
  return (Math.round(value * 100) / 100).toString()
}

function sanitizeForPdf(text: string): string {
  let out = ''
  for (const ch of text) {
    const mapped = GLYPH_FALLBACKS[ch]
    if (mapped !== undefined) {
      out += mapped
      continue
    }
    const cp = ch.codePointAt(0)!
    if (cp === 0x09) {
      out += '  '
      continue
    }
    if (cp === 0x0a || cp === 0x0d) {
      out += ' '
      continue
    }
    if (cp < 32 || cp === 0xfe0f || cp === 0x200b) continue
    if (cp > 0xffff) {
      out += '?'
      continue
    }
    out += ch
  }
  return out
}

function charWidth(ch: string, fontSize: number): number {
  const cp = ch.codePointAt(0)!
  if (cp >= 32 && cp <= 126) {
    return ((ASCII_WIDTHS[cp - 32] ?? 500) / 1000) * fontSize
  }
  return fontSize
}

/** Measure sanitized text width in points. */
export function measurePdfText(text: string, fontSize: number): number {
  let width = 0
  for (const ch of sanitizeForPdf(text)) width += charWidth(ch, fontSize)
  return width
}

function hexEncode(text: string): string {
  let out = ''
  for (const ch of text) {
    const cp = ch.codePointAt(0)!
    const unit = cp > 0xffff ? 0x3f : cp
    out += unit.toString(16).toUpperCase().padStart(4, '0')
  }
  return out
}

/* --------------------------------- Tokens --------------------------------- */

interface Token {
  text: string
  width: number
  fontSize: number
  rise: number
  bold: boolean
  italic: boolean
  code: boolean
  script?: 'sup' | 'sub'
  isSpace: boolean
}

function runMetrics(run: InlineRun, baseSize: number): { fontSize: number; rise: number } {
  const fontSize = baseSize * (run.code ? 0.92 : 1) * (run.script ? 0.72 : 1)
  const rise = run.script === 'sup' ? baseSize * 0.34 : run.script === 'sub' ? -baseSize * 0.12 : 0
  return { fontSize, rise }
}

function runsToTokens(runs: InlineRun[], baseSize: number): Token[] {
  const tokens: Token[] = []
  for (const run of runs) {
    const text = sanitizeForPdf(run.text)
    if (!text) continue
    const { fontSize, rise } = runMetrics(run, baseSize)
    let i = 0
    while (i < text.length) {
      const ch = text[i]!
      if (/\s/.test(ch)) {
        let j = i + 1
        while (j < text.length && /\s/.test(text[j]!)) j++
        tokens.push({
          text: ' ',
          width: charWidth(' ', fontSize),
          fontSize,
          rise,
          bold: Boolean(run.bold),
          italic: Boolean(run.italic),
          code: Boolean(run.code),
          script: run.script,
          isSpace: true,
        })
        i = j
        continue
      }
      const cp = ch.codePointAt(0)!
      if (cp >= 33 && cp <= 126) {
        let j = i + 1
        while (j < text.length) {
          const next = text[j]!
          const nextCp = next.codePointAt(0)!
          if (nextCp < 33 || nextCp > 126) break
          j++
        }
        const word = text.slice(i, j)
        tokens.push({
          text: word,
          width: measurePdfText(word, fontSize),
          fontSize,
          rise,
          bold: Boolean(run.bold),
          italic: Boolean(run.italic),
          code: Boolean(run.code),
          script: run.script,
          isSpace: false,
        })
        i = j
        continue
      }
      tokens.push({
        text: ch,
        width: charWidth(ch, fontSize),
        fontSize,
        rise,
        bold: Boolean(run.bold),
        italic: Boolean(run.italic),
        code: Boolean(run.code),
        script: run.script,
        isSpace: false,
      })
      i++
    }
  }
  return tokens
}

function trimLineTokens(tokens: Token[]): Token[] {
  let end = tokens.length
  while (end > 0 && tokens[end - 1]!.isSpace) end--
  return tokens.slice(0, end)
}

function wrapTokens(tokens: Token[], maxWidth: number, firstLineIndent = 0): Token[][] {
  const lines: Token[][] = []
  let line: Token[] = []
  let lineWidth = firstLineIndent
  const hasContent = () => line.some((token) => !token.isSpace)

  for (const token of tokens) {
    if (token.isSpace) {
      if (line.length === 0) continue
      line.push(token)
      lineWidth += token.width
      continue
    }
    if (lineWidth + token.width > maxWidth && hasContent()) {
      if (CLOSING_PUNCTUATION.has(token.text) && lineWidth + token.width <= maxWidth + token.fontSize * 1.05) {
        line.push(token)
        lines.push(trimLineTokens(line))
        line = []
        lineWidth = 0
        continue
      }
      lines.push(trimLineTokens(line))
      line = []
      lineWidth = 0
    }
    if (token.width > maxWidth) {
      // Very long unbroken token (URL, long number): split by characters.
      let chunk = ''
      for (const ch of token.text) {
        const next = chunk + ch
        if (chunk && measurePdfText(next, token.fontSize) > maxWidth) {
          const part: Token = { ...token, text: chunk, width: measurePdfText(chunk, token.fontSize) }
          line.push(part)
          lineWidth += part.width
          lines.push(trimLineTokens(line))
          line = []
          lineWidth = 0
          chunk = ch
        } else {
          chunk = next
        }
      }
      if (chunk) {
        const part: Token = { ...token, text: chunk, width: measurePdfText(chunk, token.fontSize) }
        line.push(part)
        lineWidth += part.width
      }
      continue
    }
    line.push(token)
    lineWidth += token.width
  }
  if (line.length > 0) {
    const trimmed = trimLineTokens(line)
    if (trimmed.length > 0) lines.push(trimmed)
  }
  return lines
}

/* ------------------------------- PDF drawing ------------------------------- */

interface PdfPage {
  ops: string[]
}

interface LayoutState {
  pages: PdfPage[]
  pageIndex: number
  cursorTop: number
  metrics: LayoutMetrics
}

function newPage(state: LayoutState): void {
  state.pages.push({ ops: [] })
  state.pageIndex = state.pages.length - 1
  state.cursorTop = MARGIN_TOP
}

function ensureSpace(state: LayoutState, height: number): void {
  if (state.cursorTop + height > CONTENT_BOTTOM + 0.01) newPage(state)
}

function addSpacing(state: LayoutState, gap: number): void {
  if (state.cursorTop > MARGIN_TOP + 0.1) {
    state.cursorTop = Math.min(state.cursorTop + gap, CONTENT_BOTTOM)
  }
}

function baselineY(top: number, fontSize: number, lineHeight: number): number {
  return PAGE_HEIGHT - (top + (lineHeight - fontSize) / 2 + fontSize * 0.88)
}

function isLatinAscii(ch: string): boolean {
  const cp = ch.codePointAt(0)!
  return cp >= 32 && cp <= 126
}

function encodeLatinAscii(text: string): string {
  let out = ''
  for (const ch of text) {
    out += ch.charCodeAt(0).toString(16).toUpperCase().padStart(2, '0')
  }
  return out
}

function latinFontResource(bold: boolean, italic: boolean): string {
  if (bold && italic) return '/F5'
  if (bold) return '/F3'
  if (italic) return '/F4'
  return '/F2'
}

interface EmitTextOptions {
  bold?: boolean
  italic?: boolean
  /** Use Courier for ASCII text (code blocks). */
  monospace?: boolean
}

/** Emit text using Times (Latin/numbers), STSong (Chinese) and Courier (code). */
function emitText(
  page: PdfPage,
  text: string,
  x: number,
  y: number,
  fontSize: number,
  opts: EmitTextOptions = {},
  color = COLOR_INK,
): void {
  if (!text) return
  let cursor = x
  let i = 0
  while (i < text.length) {
    const ch = text[i]!
    const latin = isLatinAscii(ch)
    let j = i + 1
    while (j < text.length && isLatinAscii(text[j]!) === latin) j++
    const segment = text.slice(i, j)
    if (latin) {
      const useMono = Boolean(opts.monospace)
      const resource = useMono ? '/F6' : latinFontResource(Boolean(opts.bold), Boolean(opts.italic))
      const hex = encodeLatinAscii(segment)
      const parts = [
        'BT',
        `${resource} ${fmt(fontSize)} Tf`,
        `${color} rg`,
        '0 Tr',
        `1 0 0 1 ${fmt(cursor)} ${fmt(y)} Tm`,
        `<${hex}> Tj`,
        'ET',
      ]
      page.ops.push(parts.join('\n'))
      cursor += useMono ? segment.length * fontSize * 0.6 : measurePdfText(segment, fontSize)
    } else {
      const hex = hexEncode(segment)
      const boldWidth = Math.max(0.22, fontSize * 0.032)
      const parts = ['BT', `/F1 ${fmt(fontSize)} Tf`, `${color} rg`]
      if (opts.bold) {
        parts.push(`${color} RG`, `${fmt(boldWidth)} w`, '2 Tr')
      } else {
        parts.push('0 Tr')
      }
      if (opts.italic) {
        parts.push(`1 0 0.18 1 ${fmt(cursor)} ${fmt(y)} Tm`)
      } else {
        parts.push(`1 0 0 1 ${fmt(cursor)} ${fmt(y)} Tm`)
      }
      parts.push(`<${hex}> Tj`)
      if (opts.bold) parts.push('0 Tr')
      parts.push('ET')
      page.ops.push(parts.join('\n'))
      for (const cjk of segment) cursor += charWidth(cjk, fontSize)
    }
    i = j
  }
}

function drawRule(page: PdfPage, top: number, x1: number, x2: number, color: string, width = 0.6): void {
  const y = PAGE_HEIGHT - top
  page.ops.push(`${color} RG\n${fmt(width)} w\n${fmt(x1)} ${fmt(y)} m\n${fmt(x2)} ${fmt(y)} l\nS`)
}

function drawVerticalBar(page: PdfPage, top: number, bottom: number, x: number, color: string, width = 2): void {
  if (bottom <= top) return
  const y1 = PAGE_HEIGHT - bottom
  const y2 = PAGE_HEIGHT - top
  page.ops.push(`${color} RG\n${fmt(width)} w\n${fmt(x + width / 2)} ${fmt(y1)} m\n${fmt(x + width / 2)} ${fmt(y2)} l\nS`)
}

function drawRect(page: PdfPage, left: number, top: number, width: number, height: number, color: string): void {
  page.ops.push(
    `${color} rg\n${fmt(left)} ${fmt(PAGE_HEIGHT - top - height)} ${fmt(width)} ${fmt(height)} re\nf`,
  )
}

function drawTokenLine(
  state: LayoutState,
  line: Token[],
  left: number,
  top: number,
  lineHeight: number,
  baseSize: number,
  color: string,
  align: 'left' | 'center',
  maxWidth: number,
): void {
  if (line.length === 0) return
  let totalWidth = 0
  for (const token of line) totalWidth += token.width
  let x = align === 'center' ? left + Math.max(0, (maxWidth - totalWidth) / 2) : left
  const baseLine = baselineY(top, baseSize, lineHeight)
  let idx = 0
  while (idx < line.length) {
    const first = line[idx]!
    let text = first.text
    let width = first.width
    idx++
    while (idx < line.length) {
      const next = line[idx]!
      if (
        next.fontSize !== first.fontSize ||
        next.rise !== first.rise ||
        next.bold !== first.bold ||
        next.italic !== first.italic
      ) {
        break
      }
      text += next.text
      width += next.width
      idx++
    }
    emitText(state.pages[state.pageIndex]!, text, x, baseLine + first.rise, first.fontSize, {
      bold: first.bold,
      italic: first.italic,
    }, color)
    x += width
  }
}

/* ------------------------------- Layout blocks ------------------------------- */

function writeParagraph(
  state: LayoutState,
  runs: InlineRun[],
  left: number,
  width: number,
  opts: { align?: 'left' | 'center'; color?: string; size?: number; firstLineIndent?: number } = {},
): void {
  const size = opts.size ?? state.metrics.bodySize
  const lineHeight = size * state.metrics.lineSpacing
  const indent = opts.firstLineIndent ?? 0
  const tokens = runsToTokens(runs, size)
  if (tokens.length === 0) return
  const lines = wrapTokens(tokens, width, indent)
  lines.forEach((line, lineIndex) => {
    ensureSpace(state, lineHeight)
    const lineIndent = lineIndex === 0 ? indent : 0
    drawTokenLine(
      state,
      line,
      left + lineIndent,
      state.cursorTop,
      lineHeight,
      size,
      opts.color ?? COLOR_INK,
      opts.align ?? 'left',
      width - lineIndent,
    )
    state.cursorTop += lineHeight
  })
}

function writeTitle(state: LayoutState, block: Extract<PdfBlock, { type: 'title' }>, left: number, width: number): void {
  const { scale } = state.metrics
  addSpacing(state, 4 * scale)
  const titleSize = 22 * scale
  const titleRuns = block.title.map((run) => ({ ...run, bold: true, italic: false }))
  const tokens = runsToTokens(titleRuns, titleSize)
  const lines = wrapTokens(tokens, width)
  const lineHeight = titleSize * 1.35
  for (const line of lines) {
    ensureSpace(state, lineHeight)
    drawTokenLine(state, line, left, state.cursorTop, lineHeight, titleSize, COLOR_INK, 'center', width)
    state.cursorTop += lineHeight
  }
  addSpacing(state, 4 * scale)
  if (block.author && block.author.length > 0) {
    writeParagraph(state, block.author, left, width, { align: 'center', color: COLOR_INK_2, size: 12 * scale })
  }
  if (block.date && block.date.length > 0) {
    writeParagraph(state, block.date, left, width, { align: 'center', color: COLOR_MUTED, size: 10.5 * scale })
  }
  addSpacing(state, 8 * scale)
  drawRule(state.pages[state.pageIndex]!, state.cursorTop, left, left + width, COLOR_ACCENT, 0.9)
  state.cursorTop += 12 * scale
}

function writeHeading(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'heading' }>,
  left: number,
  width: number,
): void {
  const { scale } = state.metrics
  const sizes: Record<number, number> = { 1: 17 * scale, 2: 15 * scale, 3: 13.5 * scale, 4: 12.5 * scale }
  const before: Record<number, number> = { 1: 16 * scale, 2: 13 * scale, 3: 10 * scale, 4: 8 * scale }
  const after: Record<number, number> = { 1: 8 * scale, 2: 6 * scale, 3: 5 * scale, 4: 4 * scale }
  const size = sizes[block.level] ?? 13.5 * scale
  const lineHeight = size * 1.45
  const runs = block.runs.map((run) => ({ ...run, bold: true }))
  const lines = wrapTokens(runsToTokens(runs, size), width)
  if (lines.length === 0) return
  addSpacing(state, before[block.level] ?? 10 * scale)
  ensureSpace(
    state,
    lineHeight * Math.min(lines.length, 2) + (after[block.level] ?? 5 * scale) + state.metrics.bodyLineHeight * 0.6,
  )
  for (const line of lines) {
    ensureSpace(state, lineHeight)
    drawTokenLine(state, line, left, state.cursorTop, lineHeight, size, COLOR_INK, 'left', width)
    state.cursorTop += lineHeight
  }
  addSpacing(state, after[block.level] ?? 5 * scale)
}

function renderBlocks(
  state: LayoutState,
  blocks: PdfBlock[],
  left: number,
  width: number,
  opts: { allowIndent?: boolean } = {},
): void {
  const allowIndent = opts.allowIndent ?? true
  const scale = state.metrics.scale
  for (const block of blocks) {
    switch (block.type) {
      case 'title':
        writeTitle(state, block, left, width)
        break
      case 'heading':
        writeHeading(state, block, left, width)
        break
      case 'paragraph': {
        const indent =
          allowIndent && block.align !== 'center' && state.metrics.firstLineIndent
            ? state.metrics.firstLineIndentWidth
            : 0
        writeParagraph(state, block.runs, left, width, { align: block.align, firstLineIndent: indent })
        addSpacing(state, 6 * scale)
        break
      }
      case 'quote':
        writeQuote(state, block, left, width)
        break
      case 'abstract':
        writeAbstract(state, block, left, width)
        break
      case 'list':
        writeList(state, block, left, width)
        break
      case 'code':
        writeCode(state, block, left, width)
        break
      case 'math':
        writeMath(state, block, left, width)
        break
      case 'table':
        writeTable(state, block, left, width)
        break
      case 'pagebreak':
        if (state.cursorTop > MARGIN_TOP + 0.1) newPage(state)
        break
    }
  }
}

function writeQuote(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'quote' }>,
  left: number,
  width: number,
): void {
  const indent = 16
  addSpacing(state, 2 * state.metrics.scale)
  const startPage = state.pageIndex
  const startTop = state.cursorTop
  renderBlocks(state, block.blocks, left + indent, width - indent, { allowIndent: false })
  addSpacing(state, 2 * state.metrics.scale)
  for (let p = startPage; p <= state.pageIndex; p++) {
    const top = p === startPage ? startTop : MARGIN_TOP
    const bottom = p === state.pageIndex ? state.cursorTop : CONTENT_BOTTOM
    if (bottom > top + 4) {
      drawVerticalBar(state.pages[p]!, top - 2, bottom - 4, left + 4, COLOR_ACCENT, 2)
    }
  }
  addSpacing(state, 4)
}

function writeAbstract(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'abstract' }>,
  left: number,
  width: number,
): void {
  const scale = state.metrics.scale
  addSpacing(state, 4 * scale)
  const labelSize = state.metrics.bodySize * 0.88
  const labelHeight = labelSize * 1.55
  ensureSpace(state, labelHeight + state.metrics.bodyLineHeight)
  const baseline = baselineY(state.cursorTop, labelSize, labelHeight)
  emitText(state.pages[state.pageIndex]!, '摘要', left, baseline, labelSize, { bold: true }, COLOR_ACCENT)
  state.cursorTop += labelHeight
  renderBlocks(state, block.blocks, left, width, { allowIndent: false })
  addSpacing(state, 3 * scale)
}

function writeList(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'list' }>,
  left: number,
  width: number,
): void {
  const metrics = state.metrics
  const dotIndent = 20 * metrics.scale
  const contentLeft = left + dotIndent
  const contentWidth = width - dotIndent
  addSpacing(state, 1 * metrics.scale)
  block.items.forEach((itemBlocks, index) => {
    if (index > 0) addSpacing(state, 1 * metrics.scale)
    const marker = block.ordered ? `${index + 1}.` : '・'
    let markerDrawn = false
    const drawMarker = () => {
      if (markerDrawn) return
      const size = block.ordered ? metrics.bodySize : metrics.bodySize * 0.8
      const baseline = baselineY(state.cursorTop, metrics.bodySize, metrics.bodyLineHeight)
      emitText(state.pages[state.pageIndex]!, marker, left + 4 * metrics.scale, baseline, size, {}, COLOR_INK_2)
      markerDrawn = true
    }

    let startIndex = 0
    const first = itemBlocks[0]
    if (first && first.type === 'paragraph') {
      const tokens = runsToTokens(first.runs, metrics.bodySize)
      const lines = wrapTokens(tokens, contentWidth)
      lines.forEach((line, lineIndex) => {
        ensureSpace(state, metrics.bodyLineHeight)
        if (lineIndex === 0) drawMarker()
        drawTokenLine(
          state,
          line,
          contentLeft,
          state.cursorTop,
          metrics.bodyLineHeight,
          metrics.bodySize,
          COLOR_INK,
          first.align ?? 'left',
          contentWidth,
        )
        state.cursorTop += metrics.bodyLineHeight
      })
      startIndex = 1
    }
    if (!markerDrawn) {
      ensureSpace(state, metrics.bodyLineHeight)
      drawMarker()
      state.cursorTop += metrics.bodyLineHeight
    }
    if (startIndex < itemBlocks.length) {
      renderBlocks(state, itemBlocks.slice(startIndex), contentLeft, contentWidth, { allowIndent: false })
    }
  })
  addSpacing(state, 5 * metrics.scale)
}

function writeCode(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'code' }>,
  left: number,
  width: number,
): void {
  const metrics = state.metrics
  const codeSize = metrics.codeSize
  const codeLineHeight = metrics.codeLineHeight
  const padX = 8 * metrics.scale
  addSpacing(state, 4 * metrics.scale)
  const innerWidth = width - padX * 2
  const codeCharWidth = (ch: string): number => (isLatinAscii(ch) ? codeSize * 0.6 : codeSize)
  const visualLines: string[] = []
  for (const rawLine of block.lines) {
    const line = sanitizeForPdf(rawLine)
    if (!line) {
      visualLines.push('')
      continue
    }
    let chunk = ''
    let chunkWidth = 0
    for (const ch of line) {
      const w = codeCharWidth(ch)
      if (chunk && chunkWidth + w > innerWidth) {
        visualLines.push(chunk)
        chunk = ch
        chunkWidth = w
      } else {
        chunk += ch
        chunkWidth += w
      }
    }
    visualLines.push(chunk)
  }
  for (const line of visualLines) {
    ensureSpace(state, codeLineHeight)
    drawRect(state.pages[state.pageIndex]!, left, state.cursorTop, width, codeLineHeight, COLOR_CODE_BG)
    if (line) {
      const baseline = baselineY(state.cursorTop, codeSize, codeLineHeight)
      emitText(state.pages[state.pageIndex]!, line, left + padX, baseline, codeSize, { monospace: true }, COLOR_INK_2)
    }
    state.cursorTop += codeLineHeight
  }
  addSpacing(state, 5 * metrics.scale)
}

function writeMath(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'math' }>,
  left: number,
  width: number,
): void {
  const metrics = state.metrics
  addSpacing(state, 4 * metrics.scale)
  for (const runs of block.lines) {
    const tokens = runsToTokens(runs, metrics.mathSize)
    if (tokens.length === 0) continue
    const lines = wrapTokens(tokens, width)
    for (const line of lines) {
      ensureSpace(state, metrics.mathLineHeight)
      drawTokenLine(state, line, left, state.cursorTop, metrics.mathLineHeight, metrics.mathSize, COLOR_INK, 'center', width)
      state.cursorTop += metrics.mathLineHeight
    }
  }
  addSpacing(state, 4 * metrics.scale)
}

function measureRunsWidth(runs: InlineRun[], baseSize: number): number {
  let width = 0
  for (const run of runs) {
    const { fontSize } = runMetrics(run, baseSize)
    const text = sanitizeForPdf(run.text)
    for (const ch of text) width += charWidth(ch, fontSize)
  }
  return width
}

function writeTable(
  state: LayoutState,
  block: Extract<PdfBlock, { type: 'table' }>,
  left: number,
  width: number,
): void {
  const rows = block.rows
  if (rows.length === 0) return
  const cols = Math.max(...rows.map((row) => row.length))
  if (cols === 0) return
  const metrics = state.metrics
  const tableSize = metrics.tableSize
  const tableLineHeight = metrics.tableLineHeight
  const padX = 5 * metrics.scale
  const padY = 5 * metrics.scale

  const natural: number[] = new Array<number>(cols).fill(36 * metrics.scale)
  rows.forEach((row) => {
    row.forEach((cell, c) => {
      const needed = measureRunsWidth(cell, tableSize) + padX * 2
      natural[c] = Math.max(natural[c]!, Math.min(needed, width * 0.56))
    })
  })
  const totalNatural = natural.reduce((sum, value) => sum + value, 0) || 1
  let colWidths = natural.map((value) => Math.max(40 * metrics.scale, (value / totalNatural) * width))
  const totalWidth = colWidths.reduce((sum, value) => sum + value, 0)
  if (totalWidth > 0) colWidths = colWidths.map((value) => (value / totalWidth) * width)

  addSpacing(state, 4 * metrics.scale)
  rows.forEach((row, rowIndex) => {
    const isHeader = rowIndex === 0 && rows.length > 1
    const cellLines = colWidths.map((colWidth, c) => {
      const raw = row[c] ?? []
      const runs = isHeader ? raw.map((run) => ({ ...run, bold: true })) : raw
      const cellWidth = Math.max(10, colWidth - padX * 2)
      return wrapTokens(runsToTokens(runs, tableSize), cellWidth)
    })
    const maxLines = Math.max(1, ...cellLines.map((lines) => lines.length))
    const rowHeight = maxLines * tableLineHeight + padY * 2
    if (state.cursorTop + rowHeight > CONTENT_BOTTOM && state.cursorTop > MARGIN_TOP + 0.1) newPage(state)
    const rowTop = state.cursorTop
    const page = state.pages[state.pageIndex]!
    if (isHeader) drawRect(page, left, rowTop, width, rowHeight, COLOR_TABLE_HEAD)

    let x = left
    cellLines.forEach((lines, c) => {
      const colWidth = colWidths[c]!
      lines.forEach((line, lineIndex) => {
        drawTokenLine(
          state,
          line,
          x + padX,
          rowTop + padY + lineIndex * tableLineHeight,
          tableLineHeight,
          tableSize,
          COLOR_INK,
          'left',
          colWidth - padX * 2,
        )
      })
      x += colWidth
    })

    drawRule(page, rowTop, left, left + width, COLOR_RULE, 0.5)
    drawRule(page, rowTop + rowHeight, left, left + width, COLOR_RULE, 0.5)
    let gx = left
    for (let c = 0; c <= cols; c++) {
      drawVerticalBar(page, rowTop, rowTop + rowHeight, gx, COLOR_RULE, 0.4)
      if (c < cols) gx += colWidths[c]!
    }
    state.cursorTop = rowTop + rowHeight
  })
  addSpacing(state, 6 * metrics.scale)
}

/* -------------------------------- PDF writer -------------------------------- */

function assemblePdf(pages: PdfPage[]): Uint8Array {
  const encoder = new TextEncoder()
  const chunks: Uint8Array[] = []
  let length = 0
  const push = (data: string | Uint8Array) => {
    const bytes = typeof data === 'string' ? encoder.encode(data) : data
    chunks.push(bytes)
    length += bytes.length
  }

  push('%PDF-1.4\n')
  push(Uint8Array.from([0x25, 0xe2, 0xe3, 0xcf, 0xd3, 0x0a]))

  const objectOffsets = new Map<number, number>()
  const beginObject = (id: number) => {
    objectOffsets.set(id, length)
    push(`${id} 0 obj\n`)
  }
  const endObject = () => push('endobj\n')

  // 1: catalog, 2: pages, 3: STSong Type0 font, 4: CIDFont, 5: FontDescriptor,
  // 6-9: Times-Roman/Bold/Italic/BoldItalic, 10: Courier.
  const firstPageObject = 11
  const pageObjectId = (index: number) => firstPageObject + index * 2
  const contentObjectId = (index: number) => firstPageObject + index * 2 + 1

  beginObject(1)
  push('<< /Type /Catalog /Pages 2 0 R >>\n')
  endObject()

  beginObject(2)
  push(
    `<< /Type /Pages /Kids [${pages.map((_, index) => `${pageObjectId(index)} 0 R`).join(' ')}] /Count ${pages.length} >>\n`,
  )
  endObject()

  beginObject(3)
  push('<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UCS2-H /DescendantFonts [4 0 R] >>\n')
  endObject()

  const widths = `1 [${ASCII_WIDTHS.join(' ')}]`
  beginObject(4)
  push(
    `<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> /FontDescriptor 5 0 R /DW 1000 /W [${widths}] >>\n`,
  )
  endObject()

  beginObject(5)
  push(
    '<< /Type /FontDescriptor /FontName /STSong-Light /Flags 4 /FontBBox [-25 -254 1000 880] /ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 880 /StemV 93 >>\n',
  )
  endObject()

  const standardFonts: Array<[number, string, string]> = [
    [6, '/F2', '/Times-Roman'],
    [7, '/F3', '/Times-Bold'],
    [8, '/F4', '/Times-Italic'],
    [9, '/F5', '/Times-BoldItalic'],
    [10, '/F6', '/Courier'],
  ]
  for (const [id, , baseFont] of standardFonts) {
    beginObject(id)
    push(`<< /Type /Font /Subtype /Type1 /BaseFont ${baseFont} /Encoding /WinAnsiEncoding >>\n`)
    endObject()
  }
  const fontResources = ['/F1 3 0 R', ...standardFonts.map(([id, name]) => `${name} ${id} 0 R`)].join(' ')

  pages.forEach((page, index) => {
    const pageId = pageObjectId(index)
    const contentId = contentObjectId(index)
    beginObject(pageId)
    push(
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${PAGE_WIDTH} ${PAGE_HEIGHT}] /Resources << /Font << ${fontResources} >> >> /Contents ${contentId} 0 R >>\n`,
    )
    endObject()

    const content = encoder.encode(`${page.ops.join('\n')}\n`)
    beginObject(contentId)
    push(`<< /Length ${content.length} >>\nstream\n`)
    push(content)
    push('\nendstream\n')
    endObject()
  })

  const totalObjects = 10 + pages.length * 2
  const xrefOffset = length
  push(`xref\n0 ${totalObjects + 1}\n0000000000 65535 f \n`)
  for (let id = 1; id <= totalObjects; id++) {
    const offset = objectOffsets.get(id) ?? 0
    push(`${String(offset).padStart(10, '0')} 00000 n \n`)
  }
  push(`trailer\n<< /Size ${totalObjects + 1} /Root 1 0 R >>\nstartxref\n${xrefOffset}\n%%EOF\n`)

  const out = new Uint8Array(length)
  let pos = 0
  for (const chunk of chunks) {
    out.set(chunk, pos)
    pos += chunk.length
  }
  return out
}

function addPageFooters(pages: PdfPage[]): void {
  const total = pages.length
  pages.forEach((page, index) => {
    const text = `第 ${index + 1} 页 / 共 ${total} 页`
    const width = measurePdfText(text, 9)
    emitText(page, text, (PAGE_WIDTH - width) / 2, 30, 9, {}, COLOR_MUTED)
  })
}

/** Layout parsed blocks into pages and produce PDF bytes. */
export function buildPdfBytesFromDocument(
  doc: ParsedLatexDocument,
  typography?: Partial<DocumentTypographyOptions>,
): Uint8Array {
  const state: LayoutState = {
    pages: [],
    pageIndex: -1,
    cursorTop: MARGIN_TOP,
    metrics: createMetrics(typography),
  }
  newPage(state)
  renderBlocks(state, doc.blocks, MARGIN_X, CONTENT_WIDTH)
  addPageFooters(state.pages)
  return assemblePdf(state.pages)
}

export function buildPdfBytes(
  source: string,
  title: string,
  typography?: Partial<DocumentTypographyOptions>,
  citation?: { references?: Reference[]; citationStyle?: CitationStyle },
): { bytes: Uint8Array; warnings: string[] } {
  const resolved =
    citation?.references && citation.references.length > 0
      ? resolveCitationsForPdf(source, citation.references, citation.citationStyle ?? 'gb7714')
      : source
  const doc = parseLatexDocument(resolved, title)
  return { bytes: buildPdfBytesFromDocument(doc, typography), warnings: doc.warnings }
}

/** Build a downloadable PDF Blob (real text, selectable/copyable). */
export async function exportPdfBlob(input: {
  title: string
  source: string
  typography?: Partial<DocumentTypographyOptions>
  references?: Reference[]
  citationStyle?: CitationStyle
}): Promise<{ blob: Blob; warnings: string[] }> {
  const { bytes, warnings } = buildPdfBytes(input.source, input.title, input.typography, {
    references: input.references,
    citationStyle: input.citationStyle,
  })
  return {
    blob: new Blob([bytes.buffer as ArrayBuffer], { type: 'application/pdf' }),
    warnings,
  }
}
