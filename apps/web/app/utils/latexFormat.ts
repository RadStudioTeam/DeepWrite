/**
 * Pure LaTeX source formatter used by the editor's "格式化" command.
 *
 * The formatter is intentionally conservative and idempotent: it only adjusts
 * whitespace (indentation, trailing spaces, blank lines) so the document's
 * semantics and KaTeX rendering stay unchanged. Verbatim-like environments are
 * copied through untouched because their indentation is part of the content.
 */

export const LATEX_INDENT = '  '

/** Environments whose body is block structure and can be safely indented. */
const INDENT_ENVS = new Set([
  'itemize',
  'enumerate',
  'description',
  'quote',
  'quotation',
  'abstract',
  'verse',
  'figure',
  'figure*',
  'table',
  'table*',
  'tabular',
  'tabular*',
  'tabularx',
  'longtable',
  'array',
  'center',
  'flushleft',
  'flushright',
  'minipage',
  'titlepage',
  'frame',
  'columns',
  'column',
  'theorem',
  'lemma',
  'proposition',
  'corollary',
  'definition',
  'proof',
  'example',
  'remark',
])

/** Environments whose inner lines are literal and must not be re-indented. */
const VERBATIM_ENVS = new Set(['verbatim', 'verbatim*', 'lstlisting', 'minted', 'Verbatim', 'alltt', 'comment'])

const ENV_TOKEN_RE = /\\(begin|end)\{([A-Za-z*]+)\}/g
const LEADING_END_RE = /\\end\{([A-Za-z*]+)\}/y
const PURE_BEGIN_RE = /^\\begin\{([A-Za-z*]+)\}\s*$/
const PURE_END_RE = /^\\end\{([A-Za-z*]+)\}\s*$/
const VERBATIM_BEGIN_RE = /^\\begin\{([A-Za-z*]+)\}/

interface FormattedLine {
  text: string
  /** 0-based line index in the normalized input. */
  sourceLine: number
  blank: boolean
  verbatim: boolean
  /** Set when this line opens/closes an indenting environment on its own. */
  blockBeginEnv: string | null
  blockEndEnv: string | null
}

export interface FormatLatexResult {
  text: string
  /** Map an offset in the original source to the closest offset in `text`. */
  mapPosition(position: number): number
}

function popEnv(stack: string[], env: string): void {
  const idx = stack.lastIndexOf(env)
  if (idx >= 0) stack.length = idx
}

function leadingWhitespaceLength(line: string): number {
  let i = 0
  while (i < line.length && (line[i] === ' ' || line[i] === '\t')) i++
  return i
}

/** Remove an unescaped `%` comment from a single source line. */
function stripLineComment(line: string): string {
  for (let i = 0; i < line.length; i++) {
    if (line[i] === '\\') {
      i++
      continue
    }
    if (line[i] === '%') return line.slice(0, i)
  }
  return line
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function buildLines(source: string): { rawLines: string[]; result: FormattedLine[] } {
  const rawLines = source.split('\n')
  const records: FormattedLine[] = []
  const stack: string[] = []
  let verbatimEnv: string | null = null

  for (let lineIndex = 0; lineIndex < rawLines.length; lineIndex++) {
    const rawLine = rawLines[lineIndex]!
    const trimmed = rawLine.trim()

    // Inside verbatim-like environments: copy lines through untouched until the
    // matching \end{...} line, which is handled like a normal end line below.
    if (verbatimEnv !== null) {
      const endRe = new RegExp(`^\\\\end\\{${escapeRegExp(verbatimEnv)}\\}`)
      if (endRe.test(trimmed)) {
        verbatimEnv = null
      } else {
        records.push({
          text: rawLine,
          sourceLine: lineIndex,
          blank: trimmed === '',
          verbatim: true,
          blockBeginEnv: null,
          blockEndEnv: null,
        })
        continue
      }
    }

    if (trimmed === '') {
      records.push({
        text: '',
        sourceLine: lineIndex,
        blank: true,
        verbatim: false,
        blockBeginEnv: null,
        blockEndEnv: null,
      })
      continue
    }

    // Leading \end{...} tokens close environments before this line's indent is
    // computed, so a closing line aligns with its \begin{...}.
    let leadEndLength = 0
    for (;;) {
      LEADING_END_RE.lastIndex = leadEndLength
      const match = LEADING_END_RE.exec(trimmed)
      if (!match) break
      popEnv(stack, match[1]!)
      leadEndLength = LEADING_END_RE.lastIndex
    }

    const indent = LATEX_INDENT.repeat(stack.length)
    const pureBegin = PURE_BEGIN_RE.exec(trimmed)
    const pureEnd = PURE_END_RE.exec(trimmed)
    records.push({
      text: indent + trimmed,
      sourceLine: lineIndex,
      blank: false,
      verbatim: false,
      blockBeginEnv: pureBegin && INDENT_ENVS.has(pureBegin[1]!) ? pureBegin[1]! : null,
      blockEndEnv: pureEnd && INDENT_ENVS.has(pureEnd[1]!) ? pureEnd[1]! : null,
    })

    // Opening environments take effect for following lines. Tokens already
    // consumed as leading \end{...} are skipped.
    const scanText = stripLineComment(trimmed.slice(leadEndLength))
    ENV_TOKEN_RE.lastIndex = 0
    let token: RegExpExecArray | null
    while ((token = ENV_TOKEN_RE.exec(scanText))) {
      const kind = token[1]!
      const env = token[2]!
      if (kind === 'begin') {
        if (INDENT_ENVS.has(env)) stack.push(env)
      } else {
        popEnv(stack, env)
      }
    }

    const verbatimBegin = VERBATIM_BEGIN_RE.exec(trimmed)
    if (verbatimBegin) {
      const env = verbatimBegin[1]!
      if (VERBATIM_ENVS.has(env) && !trimmed.includes(`\\end{${env}}`)) {
        verbatimEnv = env
      }
    }
  }

  // Collapse blank-line runs outside verbatim and trim document edges.
  const collapsed: FormattedLine[] = []
  for (const rec of records) {
    if (rec.blank && !rec.verbatim) {
      if (collapsed.length === 0) continue
      const prev = collapsed[collapsed.length - 1]!
      if (prev.blank && !prev.verbatim) continue
    }
    collapsed.push(rec)
  }

  // Drop blank lines directly inside an indented environment's boundaries.
  const result: FormattedLine[] = []
  for (let i = 0; i < collapsed.length; i++) {
    const rec = collapsed[i]!
    if (rec.blank && !rec.verbatim) {
      const prev = result[result.length - 1]
      const next = collapsed[i + 1]
      if (prev?.blockBeginEnv) continue
      if (next?.blockEndEnv) continue
    }
    result.push(rec)
  }
  while (result.length > 0 && result[0]!.blank && !result[0]!.verbatim) result.shift()
  while (result.length > 0 && result[result.length - 1]!.blank && !result[result.length - 1]!.verbatim) result.pop()

  return { rawLines, result }
}

/** Format LaTeX source and expose offset mapping for cursor/selection restore. */
export function formatLatexWithMapping(source: string): FormatLatexResult {
  const normalized = (source || '').replace(/\r\n?/g, '\n')
  const { rawLines, result } = buildLines(normalized)
  const text = result.map((line) => line.text).join('\n')

  const lineStarts: number[] = [0]
  for (let i = 0; i < rawLines.length - 1; i++) {
    lineStarts.push(lineStarts[i]! + rawLines[i]!.length + 1)
  }
  const outputStarts: number[] = []
  let offset = 0
  for (const line of result) {
    outputStarts.push(offset)
    offset += line.text.length + 1
  }
  const lineMap = new Array<number>(rawLines.length).fill(0)
  let nextSource = 0
  for (let i = 0; i < result.length; i++) {
    const sourceLine = result[i]!.sourceLine
    while (nextSource <= sourceLine && nextSource < rawLines.length) {
      lineMap[nextSource] = i
      nextSource++
    }
  }
  const lastOutput = Math.max(0, result.length - 1)
  while (nextSource < rawLines.length) {
    lineMap[nextSource] = lastOutput
    nextSource++
  }

  function mapPosition(position: number): number {
    if (result.length === 0) return 0
    const clamped = Math.max(0, Math.min(position, normalized.length))
    let oldLine = 0
    while (oldLine + 1 < lineStarts.length && lineStarts[oldLine + 1]! <= clamped) oldLine++
    const col = clamped - (lineStarts[oldLine] ?? 0)
    const newLineIndex = lineMap[oldLine] ?? lastOutput
    const target = result[newLineIndex]!
    const oldLineText = rawLines[oldLine] ?? ''
    const oldLead = leadingWhitespaceLength(oldLineText)
    const newLead = leadingWhitespaceLength(target.text)
    let newCol = col <= oldLead ? newLead : col - oldLead + newLead
    newCol = Math.max(newLead, Math.min(newCol, target.text.length))
    return (outputStarts[newLineIndex] ?? 0) + newCol
  }

  return { text, mapPosition }
}

/** Format LaTeX source (indentation, trailing spaces and blank lines). */
export function formatLatex(source: string): string {
  return formatLatexWithMapping(source).text
}
