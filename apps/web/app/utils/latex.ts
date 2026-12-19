/**
 * Pure LaTeX helpers shared by the editor wrapper, the live preview and the
 * version history. No CodeMirror, DOM or KaTeX imports here so everything can
 * be unit-tested in Node; KaTeX is injected into `renderLatexPreview`.
 */
import type { EditorLatexContext, EditorToolbarCommand } from '~/types/editor'
import type { CitationStyle, Reference } from '~/types/reference'
import {
  buildCitationResolveInfo,
  formatCitationLabel,
  type CitationResolveInfo,
} from '~/utils/references'

/* ------------------------------ Shared helpers ------------------------------ */

export function escapeHtml(input: string): string {
  return input
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

const HEADING_COMMANDS = new Set([
  'part',
  'chapter',
  'section',
  'subsection',
  'subsubsection',
  'paragraph',
  'subparagraph',
  'caption',
  'title',
  'author',
  'date',
])

const DROP_ARG_COMMANDS = new Set([
  'label',
  'vspace',
  'hspace',
  'setlength',
  'usepackage',
  'documentclass',
  'bibliographystyle',
  'bibliography',
  'pagestyle',
  'thispagestyle',
  'includegraphics',
  'input',
  'include',
  'geometry',
  'hypersetup',
  'graphicspath',
  'captionsetup',
  'nocite',
  'index',
  'setcounter',
  'addtocounter',
  'linespread',
  'pagecolor',
  'newcommand',
  'renewcommand',
  'providecommand',
])

const VERBATIM_BEGIN_RE = /^\\begin\{(verbatim|lstlisting|minted|Verbatim)\}/

function readGroupAt(
  s: string,
  start: number,
  open: string,
  close: string,
): { inner: string; next: number } | null {
  let i = start
  while (i < s.length && (s[i] === ' ' || s[i] === '\t')) i++
  if (s[i] !== open) return null
  let depth = 0
  for (let j = i; j < s.length; j++) {
    const ch = s[j]!
    if (ch === '\\') {
      j++
      continue
    }
    if (ch === open) depth++
    else if (ch === close) {
      depth--
      if (depth === 0) return { inner: s.slice(i + 1, j), next: j + 1 }
    }
  }
  return { inner: s.slice(i + 1), next: s.length }
}

function skipGroupAt(s: string, start: number, open: string, close: string): number | null {
  const group = readGroupAt(s, start, open, close)
  return group ? group.next : null
}

/* ------------------------------ Plain-text projection ------------------------------ */

/** Remove unescaped `%` comments while keeping verbatim environments intact. */
function stripComments(src: string): string {
  const lines = src.split('\n')
  const out: string[] = []
  let inVerbatim = false
  for (let line of lines) {
    const trimmed = line.trim()
    if (VERBATIM_BEGIN_RE.test(trimmed) || /^\\begin\{/.test(trimmed) && /(verbatim|lstlisting|minted|Verbatim)\}/.test(trimmed)) {
      inVerbatim = true
    }
    if (!inVerbatim) {
      let result = ''
      for (let i = 0; i < line.length; i++) {
        const ch = line[i]!
        if (ch === '\\' && i + 1 < line.length) {
          result += ch + line[i + 1]!
          i++
          continue
        }
        if (ch === '%') break
        result += ch
      }
      line = result
    }
    if (/^\\end\{(verbatim|lstlisting|minted|Verbatim)\}/.test(trimmed)) inVerbatim = false
    out.push(line)
  }
  return out.join('\n')
}

function cleanPlainLines(s: string): string {
  const lines: string[] = []
  let blank = 0
  for (const raw of s.split('\n')) {
    const ln = raw.replace(/\s+/g, ' ').trim()
    if (!ln) {
      blank++
      if (blank > 1 || lines.length === 0) continue
      lines.push('')
      continue
    }
    blank = 0
    lines.push(ln)
  }
  while (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
  return lines.join('\n')
}

/**
 * Project LaTeX source onto readable plain text: drops comments, preamble,
 * environment delimiters, commands and grouping braces, keeps prose inside
 * command arguments, renders citations as [key] and list items as "· item".
 * Used for word counts and plain-text previews.
 */
export function stripLatex(tex: string | null | undefined): string {
  let src = (tex || '').replace(/\r\n?/g, '\n')
  src = stripComments(src)
  const docStart = src.indexOf('\\begin{document}')
  if (docStart >= 0) {
    src = src.slice(docStart + '\\begin{document}'.length)
    const docEnd = src.indexOf('\\end{document}')
    if (docEnd >= 0) src = src.slice(0, docEnd)
  }

  let out = ''
  for (let i = 0; i < src.length; ) {
    const ch = src[i]!
    if (ch === '\\') {
      const next = src[i + 1]
      if (next === undefined) {
        i++
        continue
      }
      if (/[a-zA-Z]/.test(next)) {
        let j = i + 1
        while (j < src.length && /[a-zA-Z]/.test(src[j]!)) j++
        const cmd = src.slice(i + 1, j)
        if (src[j] === '*') j++
        if (cmd === 'begin' || cmd === 'end') {
          const k = skipGroupAt(src, j, '{', '}')
          if (k !== null) j = k
          out += '\n'
        } else if (cmd === 'href') {
          const k = skipGroupAt(src, j, '[', ']')
          if (k !== null) j = k
          const k2 = skipGroupAt(src, j, '{', '}')
          if (k2 !== null) j = k2
          if (src[j] === '{') j++
        } else if (cmd === 'url' || cmd === 'nolinkurl') {
          const g = readGroupAt(src, j, '{', '}')
          if (g) {
            out += g.inner
            j = g.next
          }
        } else if (
          cmd === 'cite' ||
          cmd === 'citep' ||
          cmd === 'citet' ||
          cmd === 'citealp' ||
          cmd === 'citeauthor' ||
          cmd === 'citeyear' ||
          cmd === 'autocite'
        ) {
          const k = skipGroupAt(src, j, '[', ']')
          if (k !== null) j = k
          const g = readGroupAt(src, j, '{', '}')
          if (g) {
            out += `[${g.inner.replace(/,/g, ', ')}]`
            j = g.next
          }
        } else if (cmd === 'item') {
          out += '\n· '
          const k = skipGroupAt(src, j, '[', ']')
          if (k !== null) j = k
        } else if (HEADING_COMMANDS.has(cmd)) {
          const k = skipGroupAt(src, j, '[', ']')
          if (k !== null) j = k
          out += '\n'
        } else if (DROP_ARG_COMMANDS.has(cmd)) {
          let k = skipGroupAt(src, j, '[', ']')
          if (k !== null) j = k
          k = skipGroupAt(src, j, '{', '}')
          if (k !== null) j = k
        }
        i = j
        continue
      }
      switch (next) {
        case '\\':
          out += '\n'
          break
        case '%':
        case '&':
        case '_':
        case '#':
        case '$':
        case '{':
        case '}':
          out += next
          break
        case ' ':
        case ',':
        case ';':
        case ':':
        case '~':
          out += ' '
          break
        default:
          break
      }
      i += 2
      continue
    }
    if (ch === '$' || ch === '{' || ch === '}' || ch === '^' || ch === '_') {
      i++
      continue
    }
    if (ch === '~' || ch === '&') {
      out += ' '
      i++
      continue
    }
    out += ch
    i++
  }
  return cleanPlainLines(out)
}

/** Plain-text preview for version history (LaTeX projection). */
export function latexToPlainPreview(tex: string | null | undefined): string {
  return stripLatex(tex)
}

/* ------------------------------ Cursor context ------------------------------ */

function insideCommand(before: string, names: string[]): boolean {
  for (const name of names) {
    const re = new RegExp(`\\\\${name}\\s*\\{`, 'g')
    let last = -1
    let match: RegExpExecArray | null
    while ((match = re.exec(before))) last = match.index
    if (last < 0) continue
    const brace = before.indexOf('{', last)
    if (brace < 0) continue
    let depth = 0
    for (let i = brace; i < before.length; i++) {
      if (before[i] === '\\') {
        i++
        continue
      }
      if (before[i] === '{') depth++
      else if (before[i] === '}') {
        depth--
        if (depth === 0) break
      }
    }
    if (depth > 0) return true
  }
  return false
}

function lastUnescapedIndex(s: string, needle: string): number {
  let found = -1
  let from = 0
  for (;;) {
    const idx = s.indexOf(needle, from)
    if (idx < 0) return found
    let slashes = 0
    for (let i = idx - 1; i >= 0 && s[i] === '\\'; i--) slashes++
    if (slashes % 2 === 0) found = idx
    from = idx + needle.length
  }
}

function insideMath(before: string): boolean {
  const openDisplay = lastUnescapedIndex(before, '\\[')
  const closeDisplay = lastUnescapedIndex(before, '\\]')
  if (openDisplay > closeDisplay) return true

  // Display $$ pairs.
  let doubleDollars = 0
  for (let i = 0; i < before.length; i++) {
    if (before[i] === '\\') {
      i++
      continue
    }
    if (before[i] === '$' && before[i + 1] === '$') {
      doubleDollars++
      i++
    }
  }
  if (doubleDollars % 2 === 1) return true

  // Inline \( ... \) pairs.
  const openParen = lastUnescapedIndex(before, '\\(')
  const closeParen = lastUnescapedIndex(before, '\\)')
  if (openParen > closeParen) return true

  // Inline $ within the current paragraph (a blank line resets it).
  let paragraphStart = 0
  const blankRe = /\n[ \t]*\n/g
  let blankMatch: RegExpExecArray | null
  while ((blankMatch = blankRe.exec(before))) paragraphStart = blankMatch.index + blankMatch[0].length
  const paragraph = before.slice(paragraphStart)
  let inMath = false
  for (let i = 0; i < paragraph.length; i++) {
    const ch = paragraph[i]
    if (ch === '\\') {
      i++
      continue
    }
    if (ch === '$') {
      if (paragraph[i + 1] === '$') {
        i++
        continue
      }
      inMath = !inMath
    }
  }
  return inMath
}

/** Derive toolbar state from the LaTeX source around the caret. */
export function detectLatexContext(source: string, pos: number): EditorLatexContext {
  const ctx: EditorLatexContext = {
    bold: false,
    italic: false,
    code: false,
    math: false,
    block: 'paragraph',
    list: 'none',
  }
  const clamped = Math.max(0, Math.min(pos, source.length))
  const lineStart = source.lastIndexOf('\n', clamped - 1) + 1
  let lineEnd = source.indexOf('\n', clamped)
  if (lineEnd < 0) lineEnd = source.length
  const line = source.slice(lineStart, lineEnd).trimStart()
  if (/^\\(?:chapter|section)\*?\{/.test(line)) ctx.block = 'h1'
  else if (/^\\subsection\*?\{/.test(line)) ctx.block = 'h2'
  else if (/^\\subsubsection\*?\{/.test(line)) ctx.block = 'h3'

  const before = source.slice(0, clamped)
  const stack: string[] = []
  const envRe = /\\(begin|end)\{([a-zA-Z*]+)\}/g
  let match: RegExpExecArray | null
  while ((match = envRe.exec(before))) {
    const env = match[2]!
    if (match[1] === 'begin') {
      stack.push(env)
    } else {
      const idx = stack.lastIndexOf(env)
      if (idx >= 0) stack.splice(idx, 1)
    }
  }
  const env = stack[stack.length - 1]
  if (env === 'itemize' || env === 'description') ctx.list = 'bullet'
  else if (env === 'enumerate') ctx.list = 'ordered'
  else if (env === 'quote' || env === 'quotation') ctx.block = 'quote'
  else if (env === 'verbatim' || env === 'lstlisting' || env === 'minted' || env === 'Verbatim') {
    ctx.code = true
    ctx.block = 'code'
  }

  ctx.bold = insideCommand(before, ['textbf', 'mathbf', 'bf'])
  ctx.italic = insideCommand(before, ['textit', 'emph', 'mathit', 'it'])
  ctx.code = ctx.code || insideCommand(before, ['texttt', 'mathtt'])
  ctx.math = insideMath(before)
  return ctx
}

/* ------------------------------ Toolbar edits ------------------------------ */

export interface LatexEdit {
  from: number
  to: number
  insert: string
  selection?: { anchor: number; head: number }
}

type EditCommand = Exclude<EditorToolbarCommand, 'undo' | 'redo' | 'format' | 'toggle-preview'>

function wrapSelection(from: number, to: number, open: string, close: string, selected: string): LatexEdit {
  if (selected.length > 0) {
    const insert = open + selected + close
    return { from, to, insert, selection: { anchor: from + insert.length, head: from + insert.length } }
  }
  const insert = open + close
  const caret = from + open.length
  return { from, to, insert, selection: { anchor: caret, head: caret } }
}

function lineRangeAt(source: string, pos: number): { start: number; end: number; text: string } {
  const start = source.lastIndexOf('\n', pos - 1) + 1
  let end = source.indexOf('\n', pos)
  if (end < 0) end = source.length
  return { start, end, text: source.slice(start, end) }
}

function indentOf(line: string): string {
  const match = /^[ \t]*/.exec(line)
  return match ? match[0] : ''
}

const SECTION_LEVEL: Record<'h1' | 'h2' | 'h3', string> = {
  h1: 'section',
  h2: 'subsection',
  h3: 'subsubsection',
}

function buildSectionEdit(source: string, from: number, to: number, cmd: string): LatexEdit {
  const selected = source.slice(from, to)
  if (selected.trim().length > 0) {
    const insert = `\\${cmd}{${selected}}`
    return { from, to, insert, selection: { anchor: from + insert.length, head: from + insert.length } }
  }
  const range = lineRangeAt(source, from)
  const indent = indentOf(range.text)
  const content = range.text.slice(indent.length).trim()
  // Re-label an existing section line, otherwise wrap the current line text.
  const existing = /^\\(?:chapter|section|subsection|subsubsection)\*?\{([\s\S]*)\}$/.exec(content)
  const label = existing ? existing[1]! : content
  const insert = `${indent}\\${cmd}{${label}}`
  const caret = range.start + indent.length + `\\${cmd}{`.length + label.length
  return {
    from: range.start,
    to: range.end,
    insert,
    selection: { anchor: caret, head: caret },
  }
}

function buildEnvironmentEdit(
  source: string,
  from: number,
  to: number,
  env: string,
): LatexEdit {
  const selected = source.slice(from, to)
  if (selected.length > 0) {
    if (selected.includes('\n')) {
      const lines = selected.split('\n')
      const body = lines
        .map((line) => {
          const indent = indentOf(line)
          const content = line.slice(indent.length)
          return content.trim().length > 0 ? `${indent}  \\item ${content}` : ''
        })
        .join('\n')
      const insert = `\\begin{${env}}\n${body}\n\\end{${env}}`
      return { from, to, insert, selection: { anchor: from + insert.length, head: from + insert.length } }
    }
    const insert = `\\begin{${env}}\n  \\item ${selected}\n\\end{${env}}`
    return { from, to, insert, selection: { anchor: from + insert.length, head: from + insert.length } }
  }
  const insert = `\\begin{${env}}\n  \\item \n\\end{${env}}`
  const caret = from + `\\begin{${env}}\n  \\item `.length
  return { from, to, insert, selection: { anchor: caret, head: caret } }
}

function buildQuoteEdit(source: string, from: number, to: number): LatexEdit {
  const selected = source.slice(from, to)
  if (selected.trim().length > 0) {
    const insert = `\\begin{quote}\n${selected}\n\\end{quote}`
    return { from, to, insert, selection: { anchor: from + insert.length, head: from + insert.length } }
  }
  const range = lineRangeAt(source, from)
  const indent = indentOf(range.text)
  const content = range.text.slice(indent.length).trim()
  if (content.length > 0) {
    const insert = `${indent}\\begin{quote}\n${indent}${content}\n${indent}\\end{quote}`
    return {
      from: range.start,
      to: range.end,
      insert,
      selection: { anchor: range.start + insert.length, head: range.start + insert.length },
    }
  }
  const insert = `\\begin{quote}\n  \n\\end{quote}`
  const caret = from + `\\begin{quote}\n  `.length
  return { from, to, insert, selection: { anchor: caret, head: caret } }
}

function buildVerbatimEdit(source: string, from: number, to: number): LatexEdit {
  const selected = source.slice(from, to)
  const insert = `\\begin{verbatim}\n${selected}\n\\end{verbatim}`
  const caret = selected.length > 0 ? from + insert.length : from + `\\begin{verbatim}\n`.length
  return { from, to, insert, selection: { anchor: caret, head: caret } }
}

function buildMathBlockEdit(source: string, from: number, to: number): LatexEdit {
  const selected = source.slice(from, to)
  if (selected.trim().length > 0) {
    const insert = `\\[\n${selected.trim()}\n\\]`
    return { from, to, insert, selection: { anchor: from + insert.length, head: from + insert.length } }
  }
  const insert = '\\[\n  \n\\]'
  const caret = from + '\\[\n  '.length
  return { from, to, insert, selection: { anchor: caret, head: caret } }
}

/**
 * Build the text change for a toolbar command. Pure and deterministic so the
 * component only has to dispatch the edit into CodeMirror.
 */
export function buildLatexCommandEdit(
  source: string,
  from: number,
  to: number,
  command: EditCommand,
): LatexEdit {
  const start = Math.max(0, Math.min(from, source.length))
  const end = Math.max(start, Math.min(to, source.length))
  const selected = source.slice(start, end)
  switch (command) {
    case 'bold':
      return wrapSelection(start, end, '\\textbf{', '}', selected)
    case 'italic':
      return wrapSelection(start, end, '\\textit{', '}', selected)
    case 'code':
      return wrapSelection(start, end, '\\texttt{', '}', selected)
    case 'math-inline':
      return wrapSelection(start, end, '$', '$', selected)
    case 'math-block':
      return buildMathBlockEdit(source, start, end)
    case 'h1':
    case 'h2':
    case 'h3':
      return buildSectionEdit(source, start, end, SECTION_LEVEL[command])
    case 'quote':
      return buildQuoteEdit(source, start, end)
    case 'code-block':
      return buildVerbatimEdit(source, start, end)
    case 'bullet':
      return buildEnvironmentEdit(source, start, end, 'itemize')
    case 'ordered':
      return buildEnvironmentEdit(source, start, end, 'enumerate')
    default:
      return { from: start, to: end, insert: selected }
  }
}

/* ------------------------------ Live preview renderer ------------------------------ */

export interface KatexLike {
  renderToString(tex: string, options?: Record<string, unknown>): string
}

export interface LatexPreviewResult {
  html: string
  warnings: string[]
}

export type LatexMathOutput = 'html' | 'mathml' | 'htmlAndMathml'

export interface LatexPreviewOptions {
  /** KaTeX output format. `mathml` is self-contained (no KaTeX CSS/fonts). */
  mathOutput?: LatexMathOutput
  /** Reference library used to resolve \cite{key} and render 参考文献. */
  references?: Reference[]
  /** Citation style for in-text labels and bibliography entries. */
  citationStyle?: CitationStyle
}

interface RenderContext {
  katex: KatexLike
  warnings: string[]
  meta: { title?: string; author?: string; date?: string }
  mathOutput: LatexMathOutput
  citations?: CitationResolveInfo
  bibliographyRendered?: boolean
}

function findUnescaped(s: string, needle: string, from: number): number {
  let idx = s.indexOf(needle, from)
  while (idx >= 0) {
    let slashes = 0
    for (let i = idx - 1; i >= 0 && s[i] === '\\'; i--) slashes++
    if (slashes % 2 === 0) return idx
    idx = s.indexOf(needle, idx + 1)
  }
  return -1
}

function findClosingDollar(s: string, from: number): number {
  for (let i = from; i < s.length; i++) {
    if (s[i] === '\\') {
      i++
      continue
    }
    if (s[i] === '$') return i
  }
  return -1
}

function sanitizeUrl(raw: string): string {
  const url = raw.trim()
  if (!url) return ''
  if (/[\u0000-\u001f<>"']/.test(url)) return ''
  if (/^(https?:|mailto:)/i.test(url)) return url
  if (url.startsWith('#') || url.startsWith('/')) return url
  return ''
}

function renderMath(tex: string, displayMode: boolean, ctx: RenderContext): string {
  const clean = tex.trim()
  if (!clean) return ''
  try {
    return ctx.katex.renderToString(clean, {
      displayMode,
      throwOnError: true,
      strict: 'ignore',
      trust: false,
      output: ctx.mathOutput,
    })
  } catch (error) {
    ctx.warnings.push(error instanceof Error ? error.message : '公式无法渲染')
    return `<code class="lp-math-error">${escapeHtml(clean)}</code>`
  }
}

function readDocumentMeta(preamble: string): RenderContext['meta'] {
  const meta: RenderContext['meta'] = {}
  const readArg = (cmd: string): string | undefined => {
    const re = new RegExp(`\\\\${cmd}(?![a-zA-Z])`, 'g')
    const match = re.exec(preamble)
    if (!match) return undefined
    let i = match.index + match[0].length
    const opt = readGroupAt(preamble, i, '[', ']')
    if (opt) i = opt.next
    const group = readGroupAt(preamble, i, '{', '}')
    return group ? group.inner.trim() : undefined
  }
  meta.title = readArg('title')
  meta.author = readArg('author')
  meta.date = readArg('date')
  return meta
}

function isLineStart(s: string, i: number): boolean {
  let j = i - 1
  while (j >= 0 && (s[j] === ' ' || s[j] === '\t')) j--
  return j < 0 || s[j] === '\n'
}

const BLOCK_COMMANDS = new Set([
  'begin',
  'chapter',
  'section',
  'subsection',
  'subsubsection',
  'paragraph',
  'subparagraph',
  'caption',
  'maketitle',
  'item',
  'bibliography',
  'printbibliography',
])

function isBlockStart(s: string, i: number): boolean {
  if (s[i] !== '\\') return false
  if (s[i + 1] === '[' || s[i + 1] === '(') return true
  if (!isLineStart(s, i)) return false
  const match = /^\\([a-zA-Z]+)/.exec(s.slice(i))
  return Boolean(match && BLOCK_COMMANDS.has(match[1]!))
}

function matchHeadingCommand(
  source: string,
  i: number,
): { cmd: string; arg: string; next: number } | null {
  const match = /^\\(chapter|section|subsection|subsubsection|paragraph|subparagraph|caption|title|author|date)(?![a-zA-Z])\*?/.exec(
    source.slice(i),
  )
  if (!match) return null
  const cmd = match[1]!
  let j = i + match[0].length
  const opt = readGroupAt(source, j, '[', ']')
  if (opt) j = opt.next
  const group = readGroupAt(source, j, '{', '}')
  if (!group) return { cmd, arg: '', next: j }
  return { cmd, arg: group.inner, next: group.next }
}

const HEADING_TAGS: Record<string, string> = {
  chapter: 'h1',
  section: 'h1',
  subsection: 'h2',
  subsubsection: 'h3',
  paragraph: 'h4',
  subparagraph: 'h5',
  caption: 'p',
  title: 'h1',
  author: 'p',
  date: 'p',
}

function parseBeginEnvironment(
  source: string,
  i: number,
): { env: string; args: string[]; inner: string; next: number } | null {
  const match = /^\\begin\{([a-zA-Z*]+)\}/.exec(source.slice(i))
  if (!match) return null
  const env = match[1]!
  let j = i + match[0].length
  const args: string[] = []
  for (let n = 0; n < 3; n++) {
    const bracket = readGroupAt(source, j, '[', ']')
    if (bracket) {
      args.push(bracket.inner)
      j = bracket.next
      continue
    }
    const brace = readGroupAt(source, j, '{', '}')
    if (brace) {
      args.push(brace.inner)
      j = brace.next
      continue
    }
    break
  }
  // Find the matching \end{env}, counting nested environments of the same name.
  const endRe = new RegExp(`\\\\(begin|end)\\{${env.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\}`, 'g')
  endRe.lastIndex = j
  let depth = 1
  let matchEnd: RegExpExecArray | null
  let innerEnd = source.length
  let next = source.length
  while ((matchEnd = endRe.exec(source))) {
    if (matchEnd[1] === 'begin') {
      depth++
    } else {
      depth--
      if (depth === 0) {
        innerEnd = matchEnd.index
        next = matchEnd.index + matchEnd[0].length
        break
      }
    }
  }
  return { env, args, inner: source.slice(j, innerEnd), next }
}

function splitListItems(inner: string): string[] {
  const items: string[] = []
  let current: string | null = null
  let envDepth = 0
  let braceDepth = 0
  for (let i = 0; i < inner.length; ) {
    const ch = inner[i]!
    if (ch === '\\') {
      const envMatch = /^\\(begin|end)\{[a-zA-Z*]+\}/.exec(inner.slice(i))
      if (envMatch) {
        if (envMatch[1] === 'begin') envDepth++
        else envDepth = Math.max(0, envDepth - 1)
        if (current !== null) current += envMatch[0]
        i += envMatch[0].length
        continue
      }
      if (envDepth === 0 && braceDepth === 0 && /^\\item(?![a-zA-Z])/.test(inner.slice(i))) {
        if (current !== null) items.push(current)
        current = ''
        i += 5
        const opt = readGroupAt(inner, i, '[', ']')
        if (opt) i = opt.next
        continue
      }
      const pair = inner.slice(i, Math.min(inner.length, i + 2))
      if (current !== null) current += pair
      i += Math.max(1, pair.length)
      continue
    }
    if (ch === '{') braceDepth++
    else if (ch === '}') braceDepth = Math.max(0, braceDepth - 1)
    if (current !== null) current += ch
    i++
  }
  if (current !== null) items.push(current)
  return items.map((item) => item.trim())
}

function renderBlocks(input: string, ctx: RenderContext): string {
  let out = ''
  let i = 0
  const len = input.length
  while (i < len) {
    while (i < len && /\s/.test(input[i]!)) i++
    if (i >= len) break

    if (/^\\maketitle(?![a-zA-Z])/.test(input.slice(i))) {
      const { title, author, date } = ctx.meta
      if (title || author || date) {
        out += '<header class="lp-titleblock">'
        if (title) out += `<h1 class="lp-doc-title">${renderInline(title, ctx)}</h1>`
        if (author) out += `<p class="lp-doc-author">${renderInline(author, ctx)}</p>`
        if (date) out += `<p class="lp-doc-date">${renderInline(date, ctx)}</p>`
        out += '</header>'
      }
      i += '\\maketitle'.length
      continue
    }

    if (startsWithCommand(input, i, 'bibliography') || startsWithCommand(input, i, 'printbibliography')) {
      const printBib = startsWithCommand(input, i, 'printbibliography')
      i += (printBib ? '\\printbibliography' : '\\bibliography').length
      const bracket = readGroupAt(input, i, '[', ']')
      if (bracket) i = bracket.next
      const group = readGroupAt(input, i, '{', '}')
      if (group) i = group.next
      if (ctx.citations) {
        const html = renderBibliographyHtml(ctx.citations)
        if (html) {
          out += html
          ctx.bibliographyRendered = true
        }
      }
      continue
    }

    if (input.startsWith('\\[', i)) {
      const end = findUnescaped(input, '\\]', i + 2)
      if (end >= 0) {
        out += `<div class="lp-math-block">${renderMath(input.slice(i + 2, end), true, ctx)}</div>`
        i = end + 2
        continue
      }
    }
    if (input.startsWith('$$', i)) {
      const end = findUnescaped(input, '$$', i + 2)
      if (end >= 0) {
        out += `<div class="lp-math-block">${renderMath(input.slice(i + 2, end), true, ctx)}</div>`
        i = end + 2
        continue
      }
    }

    const heading = matchHeadingCommand(input, i)
    if (heading) {
      const tag = HEADING_TAGS[heading.cmd] ?? 'h2'
      out += `<${tag} class="lp-${heading.cmd}">${renderInline(heading.arg, ctx)}</${tag}>`
      i = heading.next
      continue
    }

    if (startsWithCommand(input, i, 'begin')) {
      const env = parseBeginEnvironment(input, i)
      if (env) {
        out += renderEnvironment(env.env, env.inner, ctx)
        i = env.next
        continue
      }
    }

    if (startsWithCommand(input, i, 'item')) {
      i += '\\item'.length
      continue
    }

    // Paragraph: collect until a blank line or a top-level block construct.
    const start = i
    let depth = 0
    while (i < len) {
      const ch = input[i]!
      if (ch === '\\') {
        if (depth === 0 && isBlockStart(input, i)) break
        i += 2
        continue
      }
      if (ch === '{') {
        depth++
        i++
        continue
      }
      if (ch === '}') {
        depth = Math.max(0, depth - 1)
        i++
        continue
      }
      if (depth === 0) {
        if (input.startsWith('$$', i)) {
          if (i > start) break
          break
        }
        if (ch === '$') {
          const close = findClosingDollar(input, i + 1)
          if (close >= 0) {
            i = close + 1
            continue
          }
          i++
          continue
        }
        if (ch === '\n') {
          let j = i + 1
          while (j < len && (input[j] === ' ' || input[j] === '\t')) j++
          if (j < len && input[j] === '\n') {
            if (i > start) break
            i = j + 1
            continue
          }
        }
      }
      i++
    }
    if (i === start) {
      i++
      continue
    }
    const chunk = input.slice(start, i).trim()
    if (chunk) out += `<p>${renderInline(chunk, ctx)}</p>`
  }
  return out
}

function startsWithCommand(s: string, i: number, cmd: string): boolean {
  if (s[i] !== '\\') return false
  if (!s.startsWith(cmd, i + 1)) return false
  const after = s[i + 1 + cmd.length]
  return after === undefined || !/[a-zA-Z]/.test(after)
}

function renderListItem(content: string, ctx: RenderContext): string {
  const rendered = renderBlocks(content, ctx).trim()
  const single = /^<p>([\s\S]*)<\/p>$/.exec(rendered)
  return single ? single[1]! : rendered
}

function renderEnvironment(env: string, inner: string, ctx: RenderContext): string {
  const name = env.toLowerCase()
  const safeName = escapeHtml(name)
  if (name === 'itemize' || name === 'enumerate' || name === 'description' || name === 'itemize*' || name === 'enumerate*') {
    const ordered = name.startsWith('enumerate')
    const tag = ordered ? 'ol' : 'ul'
    const items = splitListItems(inner)
    if (items.length === 0) return ''
    return `<${tag} class="lp-list">${items
      .map((item) => `<li>${renderListItem(item, ctx)}</li>`)
      .join('')}</${tag}>`
  }
  if (name === 'quote' || name === 'quotation') {
    return `<blockquote class="lp-quote">${renderBlocks(inner, ctx)}</blockquote>`
  }
  if (name === 'abstract') {
    return `<section class="lp-abstract"><p class="lp-abstract__label">摘要</p>${renderBlocks(inner, ctx)}</section>`
  }
  if (name === 'verbatim' || name === 'verbatim*' || name === 'lstlisting' || name === 'minted' || name === 'alltt') {
    return `<pre class="lp-verbatim"><code>${escapeHtml(trimBlankLines(inner))}</code></pre>`
  }
  if (name === 'equation' || name === 'equation*' || name === 'displaymath' || name === 'math') {
    return `<div class="lp-math-block">${renderMath(inner, true, ctx)}</div>`
  }
  if (name === 'align' || name === 'align*' || name === 'eqnarray' || name === 'eqnarray*' || name === 'flalign' || name === 'flalign*' || name === 'alignat' || name === 'alignat*') {
    return `<div class="lp-math-block">${renderMath(`\\begin{aligned}${inner}\\end{aligned}`, true, ctx)}</div>`
  }
  if (name === 'gather' || name === 'gather*' || name === 'multline' || name === 'multline*' || name === 'split') {
    return `<div class="lp-math-block">${renderMath(`\\begin{gathered}${inner}\\end{gathered}`, true, ctx)}</div>`
  }
  if (name === 'tabular' || name === 'tabular*' || name === 'tabularx' || name === 'longtable' || name === 'array') {
    return renderTable(inner, ctx)
  }
  return `<div class="lp-env lp-env-${safeName}">${renderBlocks(inner, ctx)}</div>`
}

function trimBlankLines(s: string): string {
  return s.replace(/^\n/, '').replace(/\n\s*$/, '')
}

function renderTable(inner: string, ctx: RenderContext): string {
  const cleaned = inner
    .replace(/\\(?:hline|toprule|midrule|bottomrule)(?![a-zA-Z])/g, '')
    .replace(/\\cline\s*\{[^}]*\}/g, '')
  const rows: string[] = []
  let depth = 0
  let cur = ''
  for (let i = 0; i < cleaned.length; i++) {
    const ch = cleaned[i]!
    if (ch === '\\') {
      if (cleaned[i + 1] === '\\' && depth === 0) {
        rows.push(cur)
        cur = ''
        i++
        if (cleaned[i + 1] === '[') {
          const close = cleaned.indexOf(']', i + 2)
          if (close >= 0) i = close
        }
        continue
      }
      cur += cleaned.slice(i, i + 2)
      i++
      continue
    }
    if (ch === '{') depth++
    else if (ch === '}') depth = Math.max(0, depth - 1)
    cur += ch
  }
  if (cur.trim()) rows.push(cur)

  const htmlRows = rows
    .map((row) => row.trim())
    .filter((row) => row.length > 0)
    .map((row) => {
      const cells: string[] = []
      let d = 0
      let cell = ''
      for (let i = 0; i < row.length; i++) {
        const ch = row[i]!
        if (ch === '\\') {
          cell += row.slice(i, i + 2)
          i++
          continue
        }
        if (ch === '{') d++
        else if (ch === '}') d = Math.max(0, d - 1)
        if (ch === '&' && d === 0) {
          cells.push(cell)
          cell = ''
          continue
        }
        cell += ch
      }
      cells.push(cell)
      return `<tr>${cells.map((c) => `<td>${renderInline(c.trim(), ctx)}</td>`).join('')}</tr>`
    })
    .join('')
  if (!htmlRows) return ''
  return `<div class="lp-table-wrap"><table class="lp-table"><tbody>${htmlRows}</tbody></table></div>`
}

function renderInline(text: string, ctx: RenderContext): string {
  let out = ''
  let i = 0
  const len = text.length
  while (i < len) {
    const ch = text[i]!
    if (ch === '\\') {
      const next = text[i + 1]
      if (next === undefined) break
      if (!/[a-zA-Z@]/.test(next)) {
        switch (next) {
          case '\\':
            out += '<br>'
            break
          case '(': {
            const end = findUnescaped(text, '\\)', i + 2)
            if (end >= 0) {
              out += renderMath(text.slice(i + 2, end), false, ctx)
              i = end + 2
              continue
            }
            break
          }
          case '[': {
            const end = findUnescaped(text, '\\]', i + 2)
            if (end >= 0) {
              out += `<span class="lp-math-inline-block">${renderMath(text.slice(i + 2, end), true, ctx)}</span>`
              i = end + 2
              continue
            }
            break
          }
          case '%':
            out += '%'
            break
          case '&':
            out += '&amp;'
            break
          case '_':
            out += '_'
            break
          case '#':
            out += '#'
            break
          case '$':
            out += '$'
            break
          case '{':
            out += '{'
            break
          case '}':
            out += '}'
            break
          case '~':
            out += '~'
            break
          case ' ':
          case ',':
          case ';':
          case ':':
            out += ' '
            break
          default:
            break
        }
        i += 2
        continue
      }

      let j = i + 1
      while (j < len && /[a-zA-Z@]/.test(text[j]!)) j++
      const cmd = text.slice(i + 1, j)
      if (text[j] === '*') j++

      const readOpt = (): string | null => {
        const group = readGroupAt(text, j, '[', ']')
        if (!group) return null
        j = group.next
        return group.inner
      }
      const readReq = (): string | null => {
        const group = readGroupAt(text, j, '{', '}')
        if (!group) return null
        j = group.next
        return group.inner
      }

      switch (cmd) {
        case 'textbf':
        case 'mathbf':
        case 'bf': {
          const arg = readReq()
          if (arg !== null) out += `<strong>${renderInline(arg, ctx)}</strong>`
          break
        }
        case 'textit':
        case 'emph':
        case 'mathit':
        case 'it': {
          const arg = readReq()
          if (arg !== null) out += `<em>${renderInline(arg, ctx)}</em>`
          break
        }
        case 'underline':
        case 'uline': {
          const arg = readReq()
          if (arg !== null) out += `<u>${renderInline(arg, ctx)}</u>`
          break
        }
        case 'texttt':
        case 'mathtt': {
          const arg = readReq()
          if (arg !== null) out += `<code class="lp-inline-code">${escapeHtml(arg)}</code>`
          break
        }
        case 'textsuperscript': {
          const arg = readReq()
          if (arg !== null) out += `<sup>${renderInline(arg, ctx)}</sup>`
          break
        }
        case 'textsubscript': {
          const arg = readReq()
          if (arg !== null) out += `<sub>${renderInline(arg, ctx)}</sub>`
          break
        }
        case 'textcolor': {
          readReq()
          const arg = readReq()
          if (arg !== null) out += `<span class="lp-textcolor">${renderInline(arg, ctx)}</span>`
          break
        }
        case 'href': {
          const url = readReq()
          const label = readReq()
          if (label === null) break
          const safe = sanitizeUrl(url ?? '')
          out += safe
            ? `<a href="${escapeHtml(safe)}" target="_blank" rel="noopener noreferrer">${renderInline(label, ctx)}</a>`
            : renderInline(label, ctx)
          break
        }
        case 'url':
        case 'nolinkurl': {
          const url = readReq()
          if (url === null) break
          const safe = sanitizeUrl(url)
          out += safe
            ? `<a href="${escapeHtml(safe)}" target="_blank" rel="noopener noreferrer">${escapeHtml(url)}</a>`
            : escapeHtml(url)
          break
        }
        case 'cite':
        case 'citep':
        case 'citet':
        case 'citealp':
        case 'autocite':
        case 'parencite':
        case 'textcite':
        case 'citeauthor':
        case 'citeyear': {
          readOpt()
          readOpt()
          const key = readReq()
          if (key !== null) {
            const rawKeys = key.trim()
            const keys = rawKeys
              .split(',')
              .map((part) => part.trim())
              .filter(Boolean)
            const label = ctx.citations
              ? formatCitationLabel(cmd, keys, ctx.citations)
              : cmd === 'citeauthor' || cmd === 'citeyear'
                ? rawKeys
                : `[${rawKeys}]`
            out += `<span class="lp-cite">${escapeHtml(label)}</span>`
          }
          break
        }
        case 'ref':
        case 'eqref':
        case 'autoref':
        case 'pageref':
        case 'cref':
        case 'Cref': {
          const key = readReq()
          if (key !== null) out += `<span class="lp-ref">[${escapeHtml(key.trim())}]</span>`
          break
        }
        case 'label':
        case 'vspace':
        case 'hspace':
        case 'setlength':
        case 'usepackage':
        case 'documentclass':
        case 'bibliographystyle':
        case 'bibliography':
        case 'pagestyle':
        case 'thispagestyle':
        case 'geometry':
        case 'hypersetup':
        case 'graphicspath':
        case 'captionsetup':
        case 'nocite':
        case 'index':
        case 'setcounter':
        case 'addtocounter':
        case 'linespread':
        case 'pagecolor':
        case 'newcommand':
        case 'renewcommand':
        case 'providecommand': {
          readOpt()
          readReq()
          break
        }
        case 'includegraphics': {
          readOpt()
          const file = readReq()
          const base = (file ?? '').split('/').pop() ?? ''
          out += `<span class="lp-img-placeholder">[图：${escapeHtml(base)}]</span>`
          break
        }
        case 'multicolumn': {
          readReq()
          readReq()
          const label = readReq()
          if (label !== null) out += renderInline(label, ctx)
          break
        }
        case 'caption': {
          readOpt()
          const arg = readReq()
          if (arg !== null) out += `<span class="lp-caption">${renderInline(arg, ctx)}</span>`
          break
        }
        case 'footnote': {
          const arg = readReq()
          if (arg !== null) out += `<span class="lp-footnote">（${renderInline(arg, ctx)}）</span>`
          break
        }
        case 'title':
        case 'author':
        case 'date':
        case 'text':
        case 'textrm':
        case 'textsf':
        case 'textnormal':
        case 'mbox':
        case 'hbox':
        case 'mathrm':
        case 'mathsf':
        case 'operatorname': {
          const arg = readReq()
          if (arg !== null) out += renderInline(arg, ctx)
          break
        }
        case 'begin':
        case 'end': {
          readReq()
          break
        }
        case 'noindent':
        case 'centering':
        case 'newpage':
        case 'clearpage':
        case 'cleardoublepage':
        case 'pagebreak':
        case 'hline':
        case 'hrule':
        case 'toprule':
        case 'midrule':
        case 'bottomrule':
        case 'par':
        case 'medskip':
        case 'smallskip':
        case 'bigskip':
        case 'maketitle':
        case 'tableofcontents':
        case 'item':
        case 'quad':
        case 'qquad':
        case 'displaystyle':
        case 'textstyle':
        case 'scriptstyle':
        case 'vfill':
        case 'hfill':
          break
        default:
          // Unknown command: drop the name; braced arguments keep flowing as text.
          break
      }
      i = j
      continue
    }
    if (ch === '$') {
      if (text.startsWith('$$', i)) {
        const end = findUnescaped(text, '$$', i + 2)
        if (end >= 0) {
          out += `<div class="lp-math-block">${renderMath(text.slice(i + 2, end), true, ctx)}</div>`
          i = end + 2
          continue
        }
        out += '$$'
        i += 2
        continue
      }
      const end = findClosingDollar(text, i + 1)
      if (end >= 0) {
        out += renderMath(text.slice(i + 1, end), false, ctx)
        i = end + 1
        continue
      }
      out += '$'
      i++
      continue
    }
    if (ch === '{' || ch === '}') {
      i++
      continue
    }
    if (ch === '~') {
      out += '\u00a0'
      i++
      continue
    }
    if (ch === '&') {
      out += '&amp;'
      i++
      continue
    }
    if (ch === '\n') {
      out += ' '
      i++
      continue
    }
    if (ch === ' ' || ch === '\t') {
      while (i < len && (text[i] === ' ' || text[i] === '\t')) i++
      out += ' '
      continue
    }
    let j = i
    while (j < len && !'\\${}~& \t\n'.includes(text[j]!)) j++
    if (j === i) {
      j++
    }
    out += escapeHtml(text.slice(i, j))
    i = j
  }
  return out
}

/**
 * Render LaTeX source into a safe HTML fragment for the live preview.
 * All source text is HTML-escaped before insertion; math is delegated to
 * KaTeX with `trust: false`. Supports a pragmatic subset: document body,
 * \maketitle/title/author/date, sectioning, paragraphs, itemize/enumerate/
 * quote/abstract/verbatim, tabular, figure/table wrappers, inline formatting,
 * citations/references and inline/display math.
 */
export function renderLatexPreview(
  source: string,
  katex: KatexLike,
  options: LatexPreviewOptions = {},
): LatexPreviewResult {
  const normalized = (source || '').replace(/\r\n?/g, '\n')
  const raw = stripComments(normalized)
  const docStart = raw.indexOf('\\begin{document}')
  const preamble = docStart >= 0 ? raw.slice(0, docStart) : ''
  let body = docStart >= 0 ? raw.slice(docStart + '\\begin{document}'.length) : raw
  const docEnd = body.indexOf('\\end{document}')
  if (docEnd >= 0) body = body.slice(0, docEnd)
  const warnings: string[] = []
  const citations =
    options.references && options.references.length > 0
      ? buildCitationResolveInfo(body, options.references, options.citationStyle ?? 'gb7714')
      : undefined
  const ctx: RenderContext = {
    katex,
    warnings,
    meta: readDocumentMeta(preamble),
    mathOutput: options.mathOutput ?? 'htmlAndMathml',
    citations,
  }
  let html = renderBlocks(body, ctx)
  if (citations && !ctx.bibliographyRendered && citations.bibliography.length > 0) {
    html += renderBibliographyHtml(citations)
  }
  return { html, warnings }
}

function renderBibliographyHtml(info: CitationResolveInfo): string {
  if (info.bibliography.length === 0) return ''
  const items = info.bibliography
    .map((entry) => {
      const num = entry.number ? `<span class="lp-bib__num">[${entry.number}]</span>` : ''
      return `<li class="lp-bib__item">${num}<span class="lp-bib__text">${escapeHtml(entry.text)}</span></li>`
    })
    .join('')
  return `<section class="lp-bibliography"><h2 class="lp-bibliography__title">参考文献</h2><ul class="lp-bibliography__list">${items}</ul></section>`
}
