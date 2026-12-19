/**
 * Parse LaTeX source into a small block model for the text-based PDF export.
 * Pure TypeScript (no DOM/KaTeX) so it can be unit-tested in Node.
 */

export interface RunStyle {
  bold?: boolean
  italic?: boolean
  code?: boolean
  script?: 'sup' | 'sub'
}

export interface InlineRun extends RunStyle {
  text: string
}

export type PdfBlock =
  | { type: 'title'; title: InlineRun[]; author?: InlineRun[]; date?: InlineRun[] }
  | { type: 'heading'; level: 1 | 2 | 3 | 4; runs: InlineRun[] }
  | { type: 'paragraph'; runs: InlineRun[]; align?: 'center' }
  | { type: 'quote'; blocks: PdfBlock[] }
  | { type: 'abstract'; blocks: PdfBlock[] }
  | { type: 'list'; ordered: boolean; items: PdfBlock[][] }
  | { type: 'code'; lines: string[] }
  | { type: 'math'; lines: InlineRun[][] }
  | { type: 'table'; rows: InlineRun[][][] }
  | { type: 'pagebreak' }

export interface ParsedLatexDocument {
  blocks: PdfBlock[]
  warnings: string[]
}

interface Meta {
  title?: string
  author?: string
  date?: string
}

interface ParseContext {
  meta: Meta
  docTitle: string
  state: { hasTitleBlock: boolean }
}

/* ------------------------------ Low-level helpers ------------------------------ */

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

const VERBATIM_NAMES = ['verbatim', 'verbatim*', 'lstlisting', 'minted', 'Verbatim', 'alltt', 'comment']
const VERBATIM_BEGIN_RE = new RegExp(`^\\\\begin\\{(${VERBATIM_NAMES.map((n) => n.replace('*', '\\*')).join('|')})\\}`)
const VERBATIM_END_RE = new RegExp(`^\\\\end\\{(${VERBATIM_NAMES.map((n) => n.replace('*', '\\*')).join('|')})\\}`)

/** Remove unescaped `%` comments while leaving verbatim environments intact. */
function stripComments(src: string): string {
  const lines = src.split('\n')
  const out: string[] = []
  let inVerbatim = false
  for (let line of lines) {
    const trimmed = line.trim()
    if (VERBATIM_BEGIN_RE.test(trimmed)) inVerbatim = true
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
    if (VERBATIM_END_RE.test(trimmed)) inVerbatim = false
    out.push(line)
  }
  return out.join('\n')
}

function readDocumentMeta(preamble: string): Meta {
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
  return { title: readArg('title'), author: readArg('author'), date: readArg('date') }
}

/* ---------------------------------- Runs ---------------------------------- */

function appendRaw(out: InlineRun[], text: string, style: RunStyle): void {
  if (!text) return
  const last = out[out.length - 1]
  const same =
    last !== undefined &&
    Boolean(last.bold) === Boolean(style.bold) &&
    Boolean(last.italic) === Boolean(style.italic) &&
    Boolean(last.code) === Boolean(style.code) &&
    last.script === style.script
  if (same) {
    last.text += text
    return
  }
  const run: InlineRun = { text }
  if (style.bold) run.bold = true
  if (style.italic) run.italic = true
  if (style.code) run.code = true
  if (style.script) run.script = style.script
  out.push(run)
}

function appendCollapsed(out: InlineRun[], text: string, style: RunStyle): void {
  if (!text) return
  let value = text.replace(/[ \t\r\n]+/g, ' ')
  if (!value) return
  if (out.length === 0) {
    value = value.replace(/^ +/, '')
    if (!value) return
  } else {
    const last = out[out.length - 1]!
    if (value.startsWith(' ') && / $/.test(last.text)) value = value.slice(1)
    if (!value) return
  }
  appendRaw(out, value, style)
}

function appendRunList(out: InlineRun[], runs: InlineRun[], base: RunStyle = {}): void {
  for (const run of runs) {
    appendRaw(out, run.text, {
      bold: Boolean(base.bold) || Boolean(run.bold),
      italic: Boolean(base.italic) || Boolean(run.italic),
      code: Boolean(base.code) || Boolean(run.code),
      script: run.script ?? base.script,
    })
  }
}

function cleanupRuns(runs: InlineRun[]): InlineRun[] {
  const out = runs.filter((run) => run.text.length > 0)
  if (out.length === 0) return []
  const first = out[0]!
  if (!first.code) first.text = first.text.replace(/^ +/, '')
  const last = out[out.length - 1]!
  if (!last.code) last.text = last.text.replace(/ +$/, '')
  return out.filter((run) => run.text.length > 0)
}

/* ---------------------------------- Math ---------------------------------- */

const MATH_SYMBOLS: Record<string, string> = {
  alpha: 'α',
  beta: 'β',
  gamma: 'γ',
  delta: 'δ',
  epsilon: 'ε',
  varepsilon: 'ε',
  zeta: 'ζ',
  eta: 'η',
  theta: 'θ',
  vartheta: 'θ',
  iota: 'ι',
  kappa: 'κ',
  lambda: 'λ',
  mu: 'μ',
  nu: 'ν',
  xi: 'ξ',
  omicron: 'ο',
  pi: 'π',
  varpi: 'π',
  rho: 'ρ',
  varrho: 'ρ',
  sigma: 'σ',
  varsigma: 'σ',
  tau: 'τ',
  upsilon: 'υ',
  phi: 'φ',
  varphi: 'φ',
  chi: 'χ',
  psi: 'ψ',
  omega: 'ω',
  Gamma: 'Γ',
  Delta: 'Δ',
  Theta: 'Θ',
  Lambda: 'Λ',
  Xi: 'Ξ',
  Pi: 'Π',
  Sigma: 'Σ',
  Upsilon: 'Υ',
  Phi: 'Φ',
  Psi: 'Ψ',
  Omega: 'Ω',
  times: '×',
  div: '÷',
  pm: '±',
  mp: '-/+',
  cdot: '*',
  ast: '*',
  star: '*',
  ldots: '…',
  dots: '…',
  cdots: '⋯',
  vdots: '⋮',
  ddots: '⋱',
  infty: '∞',
  le: '≤',
  leq: '≤',
  ge: '≥',
  geq: '≥',
  ne: '≠',
  neq: '≠',
  approx: '≈',
  equiv: '≡',
  sim: '~',
  simeq: '~',
  cong: '~',
  propto: '∝',
  to: '→',
  rightarrow: '→',
  leftarrow: '←',
  gets: '←',
  leftrightarrow: '<->',
  Rightarrow: '=>',
  Leftarrow: '<=',
  Leftrightarrow: '<=>',
  mapsto: '->',
  in: '∈',
  notin: 'not in ',
  subset: 'subset of ',
  subseteq: 'subset of ',
  supset: 'superset of ',
  supseteq: 'superset of ',
  cup: '∪',
  cap: '∩',
  emptyset: '空集',
  varnothing: '空集',
  forall: 'for all ',
  exists: 'exists ',
  partial: 'd',
  nabla: 'grad ',
  sum: '∑',
  prod: '∏',
  int: '∫',
  oint: '∮',
  iint: '∫∫',
  iiint: '∫∫∫',
  angle: '∠',
  perp: '⊥',
  parallel: '∥',
  triangle: '△',
  degree: '°',
  prime: '′',
  circ: 'o',
  bullet: '・',
  ell: 'l',
  hbar: 'h',
  Re: 'Re',
  Im: 'Im',
  therefore: '∴',
  because: '∵',
  langle: '〈',
  rangle: '〉',
  lceil: '⌈',
  rceil: '⌉',
  lfloor: '⌊',
  rfloor: '⌋',
  lvert: '|',
  rvert: '|',
  vert: '|',
  lVert: '‖',
  rVert: '‖',
  Vert: '‖',
  backslash: '\\',
  sin: 'sin',
  cos: 'cos',
  tan: 'tan',
  cot: 'cot',
  sec: 'sec',
  csc: 'csc',
  arcsin: 'arcsin',
  arccos: 'arccos',
  arctan: 'arctan',
  sinh: 'sinh',
  cosh: 'cosh',
  tanh: 'tanh',
  log: 'log',
  ln: 'ln',
  lg: 'lg',
  exp: 'exp',
  lim: 'lim',
  max: 'max',
  min: 'min',
  det: 'det',
  gcd: 'gcd',
  arg: 'arg',
  dim: 'dim',
  ker: 'ker',
  Pr: 'Pr',
  mod: ' mod ',
  bmod: ' mod ',
  pmod: ' (mod ',
}

const MATH_SPACE_COMMANDS = new Set(['quad', 'qquad', 'enspace', 'thinspace', 'medspace', 'thickspace'])

const MATH_FONT_BOLD = new Set(['mathbf', 'boldsymbol', 'bm', 'pmb'])
const MATH_FONT_ITALIC = new Set(['mathit'])
const MATH_FONT_CODE = new Set(['mathtt', 'texttt'])
const MATH_TEXT_COMMANDS = new Set([
  'text',
  'textrm',
  'textsf',
  'textbf',
  'textit',
  'texttt',
  'textnormal',
  'mbox',
  'hbox',
  'operatorname',
])

const MATH_IGNORE_ARG = new Set(['phantom', 'hphantom', 'vphantom', 'label', 'tag', 'color'])

const MATH_BRACED_INHERIT = new Set([
  'mathrm',
  'mathsf',
  'mathnormal',
  'mathcal',
  'mathbb',
  'mathfrak',
  'mathscr',
  'mathit',
  'mathbf',
  'mathtt',
  'boldsymbol',
  'bm',
  'pmb',
  'underline',
  'overline',
  'widehat',
  'widetilde',
  'hat',
  'bar',
  'tilde',
  'vec',
  'dot',
  'ddot',
  'check',
  'breve',
  'acute',
  'grave',
  'mathring',
])

function readScriptArg(s: string, start: number): { inner: string; next: number } {
  let j = start
  while (j < s.length && (s[j] === ' ' || s[j] === '\t')) j++
  if (s[j] === '{') {
    const group = readGroupAt(s, j, '{', '}')
    return group ?? { inner: '', next: s.length }
  }
  if (s[j] === '\\') {
    const match = /^\\[a-zA-Z]+/.exec(s.slice(j))
    if (match) return { inner: match[0], next: j + match[0].length }
    return { inner: s.slice(j, j + 2), next: Math.min(s.length, j + 2) }
  }
  if (j < s.length) return { inner: s[j]!, next: j + 1 }
  return { inner: '', next: j }
}

function plainTextFromTex(raw: string): string {
  return raw
    .replace(/\\([%&_#${}])/g, '$1')
    .replace(/\\ /g, ' ')
    .replace(/[{}]/g, '')
    .trim()
}

function consumeDelimiter(s: string, start: number): { text: string; next: number } {
  let j = start
  while (j < s.length && (s[j] === ' ' || s[j] === '\t')) j++
  if (j >= s.length) return { text: '', next: j }
  if (s[j] === '\\') {
    const cmd = /^\\([a-zA-Z]+|.)/.exec(s.slice(j))
    if (cmd) {
      const name = cmd[1]!
      if (name === '.' || name === 'left' || name === 'right') return { text: '', next: j + cmd[0].length }
      if (name === '{' || name === 'lbrace') return { text: '{', next: j + cmd[0].length }
      if (name === '}' || name === 'rbrace') return { text: '}', next: j + cmd[0].length }
      if (name === '|' || name === 'vert' || name === 'lvert' || name === 'rvert') {
        return { text: '|', next: j + cmd[0].length }
      }
      if (name === 'Vert' || name === 'lVert' || name === 'rVert') {
        return { text: '‖', next: j + cmd[0].length }
      }
      if (name === 'langle') return { text: '〈', next: j + cmd[0].length }
      if (name === 'rangle') return { text: '〉', next: j + cmd[0].length }
      if (name === 'lceil') return { text: '⌈', next: j + cmd[0].length }
      if (name === 'rceil') return { text: '⌉', next: j + cmd[0].length }
      if (name === 'lfloor') return { text: '⌊', next: j + cmd[0].length }
      if (name === 'rfloor') return { text: '⌋', next: j + cmd[0].length }
      return { text: name, next: j + cmd[0].length }
    }
  }
  if (s[j] === '.') return { text: '', next: j + 1 }
  return { text: s[j]!, next: j + 1 }
}

function parseMathInto(tex: string, out: InlineRun[], style: RunStyle): void {
  let i = 0
  const len = tex.length
  while (i < len) {
    const ch = tex[i]!

    if (ch === '\\') {
      const next = tex[i + 1]
      if (next === undefined) break
      if (!/[a-zA-Z]/.test(next)) {
        switch (next) {
          case '\\':
            appendCollapsed(out, ' ', style)
            break
          case '%':
          case '&':
          case '_':
          case '#':
          case '$':
          case '{':
          case '}':
            appendRaw(out, next, style)
            break
          case '|':
            appendRaw(out, '‖', style)
            break
          case ',':
          case ';':
          case ':':
          case ' ':
            appendCollapsed(out, ' ', style)
            break
          case '!':
          case '(':
          case ')':
          case '[':
          case ']':
            break
          default:
            break
        }
        i += 2
        continue
      }

      let j = i + 1
      while (j < len && /[a-zA-Z]/.test(tex[j]!)) j++
      const cmd = tex.slice(i + 1, j)
      if (tex[j] === '*') j++

      if (cmd === 'left' || cmd === 'right' || cmd === 'bigl' || cmd === 'bigr' || cmd === 'Bigl' || cmd === 'Bigr' || cmd === 'biggl' || cmd === 'biggr' || cmd === 'big' || cmd === 'Big' || cmd === 'bigg' || cmd === 'Bigg') {
        const delim = consumeDelimiter(tex, j)
        if (delim.text) appendRaw(out, delim.text, style)
        i = delim.next
        continue
      }
      if (cmd === 'begin' || cmd === 'end') {
        const group = readGroupAt(tex, j, '{', '}')
        if (group) {
          if (cmd === 'begin' && (group.inner === 'array' || group.inner === 'tabular')) {
            const cols = readGroupAt(tex, group.next, '{', '}')
            i = cols ? cols.next : group.next
          } else {
            i = group.next
          }
        } else {
          i = j
        }
        continue
      }
      if (cmd === 'frac' || cmd === 'dfrac' || cmd === 'tfrac' || cmd === 'cfrac') {
        const num = readGroupAt(tex, j, '{', '}')
        const den = num ? readGroupAt(tex, num.next, '{', '}') : null
        if (num) {
          const simpleNum = /^[A-Za-z0-9\u0370-\u03ff]+$/.test(num.inner.trim())
          if (!simpleNum) appendRaw(out, '(', style)
          parseMathInto(num.inner, out, style)
          if (!simpleNum) appendRaw(out, ')', style)
          appendRaw(out, '/', style)
          if (den) {
            const simpleDen = /^[A-Za-z0-9\u0370-\u03ff]+$/.test(den.inner.trim())
            if (!simpleDen) appendRaw(out, '(', style)
            parseMathInto(den.inner, out, style)
            if (!simpleDen) appendRaw(out, ')', style)
            i = den.next
          } else {
            i = num.next
          }
        } else {
          i = j
        }
        continue
      }
      if (cmd === 'sqrt') {
        let k = j
        let indexRuns: InlineRun[] | null = null
        const opt = readGroupAt(tex, k, '[', ']')
        if (opt) {
          indexRuns = []
          parseMathInto(opt.inner, indexRuns, { ...style, script: 'sup' })
          k = opt.next
        }
        const group = readGroupAt(tex, k, '{', '}')
        if (group) {
          if (indexRuns) appendRunList(out, indexRuns, { ...style, script: 'sup' })
          appendRaw(out, '√(', style)
          parseMathInto(group.inner, out, style)
          appendRaw(out, ')', style)
          i = group.next
        } else {
          appendRaw(out, '√', style)
          i = j
        }
        continue
      }
      if (cmd === 'overset' || cmd === 'stackrel') {
        const above = readGroupAt(tex, j, '{', '}')
        const base = above ? readGroupAt(tex, above.next, '{', '}') : null
        if (above && base) {
          parseMathInto(base.inner, out, style)
          parseMathInto(above.inner, out, { ...style, script: 'sup' })
          i = base.next
        } else {
          i = above ? above.next : j
        }
        continue
      }
      if (cmd === 'underset') {
        const below = readGroupAt(tex, j, '{', '}')
        const base = below ? readGroupAt(tex, below.next, '{', '}') : null
        if (below && base) {
          parseMathInto(base.inner, out, style)
          parseMathInto(below.inner, out, { ...style, script: 'sub' })
          i = base.next
        } else {
          i = below ? below.next : j
        }
        continue
      }
      if (MATH_IGNORE_ARG.has(cmd)) {
        const opt = readGroupAt(tex, j, '[', ']')
        const group = readGroupAt(tex, opt ? opt.next : j, '{', '}')
        i = group ? group.next : opt ? opt.next : j
        continue
      }
      if (cmd === 'textcolor') {
        const color = readGroupAt(tex, j, '{', '}')
        const group = color ? readGroupAt(tex, color.next, '{', '}') : null
        if (group) {
          parseMathInto(group.inner, out, style)
          i = group.next
        } else {
          i = color ? color.next : j
        }
        continue
      }
      if (MATH_TEXT_COMMANDS.has(cmd)) {
        const group = readGroupAt(tex, j, '{', '}')
        if (group) {
          const text = plainTextFromTex(group.inner)
          if (cmd === 'textbf') appendRunList(out, [{ text, bold: true }], style)
          else if (cmd === 'textit') appendRunList(out, [{ text, italic: true }], style)
          else if (cmd === 'texttt') appendRunList(out, [{ text, code: true }], style)
          else appendCollapsed(out, text, style)
          i = group.next
        } else {
          i = j
        }
        continue
      }
      if (MATH_FONT_BOLD.has(cmd) || MATH_FONT_ITALIC.has(cmd) || MATH_FONT_CODE.has(cmd) || MATH_BRACED_INHERIT.has(cmd)) {
        const group = readGroupAt(tex, j, '{', '}')
        if (group) {
          parseMathInto(group.inner, out, {
            ...style,
            bold: Boolean(style.bold) || MATH_FONT_BOLD.has(cmd),
            italic: Boolean(style.italic) || MATH_FONT_ITALIC.has(cmd),
            code: Boolean(style.code) || MATH_FONT_CODE.has(cmd),
          })
          i = group.next
        } else {
          i = j
        }
        continue
      }
      if (MATH_SPACE_COMMANDS.has(cmd)) {
        appendCollapsed(out, ' ', style)
        i = j
        continue
      }
      const symbol = MATH_SYMBOLS[cmd]
      if (symbol !== undefined) {
        if (cmd === 'pmod') {
          const group = readGroupAt(tex, j, '{', '}')
          appendCollapsed(out, ' (mod ', style)
          if (group) {
            parseMathInto(group.inner, out, style)
            i = group.next
          } else {
            i = j
          }
          appendRaw(out, ')', style)
          continue
        }
        appendRaw(out, symbol, style)
        i = j
        continue
      }
      // Unknown command: drop the name; a following brace group still flows as text.
      i = j
      continue
    }

    if (ch === '^' || ch === '_') {
      const arg = readScriptArg(tex, i + 1)
      parseMathInto(arg.inner, out, { ...style, script: ch === '^' ? 'sup' : 'sub' })
      i = arg.next
      continue
    }
    if (ch === '{' || ch === '}') {
      i++
      continue
    }
    if (ch === '&') {
      i++
      continue
    }
    if (ch === '~') {
      appendCollapsed(out, ' ', style)
      i++
      continue
    }
    if (ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r') {
      while (i < len && /[ \t\r\n]/.test(tex[i]!)) i++
      appendCollapsed(out, ' ', style)
      continue
    }
    let j = i
    while (j < len && !'\\^_{}&~ \t\r\n'.includes(tex[j]!)) j++
    if (j === i) j++
    appendCollapsed(out, tex.slice(i, j), style)
    i = j
  }
}

/** Convert a LaTeX math expression into styled inline runs (Unicode text with sup/sub). */
export function mathToRuns(tex: string): InlineRun[] {
  const out: InlineRun[] = []
  parseMathInto(tex, out, {})
  return cleanupRuns(out)
}

function splitMathLines(tex: string): string[] {
  const lines: string[] = []
  let depth = 0
  let cur = ''
  for (let i = 0; i < tex.length; i++) {
    const ch = tex[i]!
    if (ch === '\\') {
      if (tex[i + 1] === '\\' && depth === 0) {
        lines.push(cur)
        cur = ''
        i++
        if (tex[i + 1] === '*') i++
        if (tex[i + 1] === '[') {
          const close = tex.indexOf(']', i + 2)
          if (close >= 0) i = close
        }
        continue
      }
      cur += ch + (tex[i + 1] ?? '')
      i++
      continue
    }
    if (ch === '{') depth++
    else if (ch === '}') depth = Math.max(0, depth - 1)
    cur += ch
  }
  lines.push(cur)
  return lines
}

function mathToLines(tex: string): InlineRun[][] {
  return splitMathLines(tex)
    .map((line) => mathToRuns(line))
    .filter((runs) => runs.some((run) => run.text.trim().length > 0))
}

/* -------------------------------- Inline text -------------------------------- */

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
  'title',
  'author',
  'date',
])

function parseInlineInto(text: string, out: InlineRun[], style: RunStyle): void {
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
            appendCollapsed(out, ' ', style)
            break
          case '(': {
            const end = findUnescaped(text, '\\)', i + 2)
            if (end >= 0) {
              appendRunList(out, mathToRuns(text.slice(i + 2, end)), style)
              i = end + 2
              continue
            }
            break
          }
          case '[': {
            const end = findUnescaped(text, '\\]', i + 2)
            if (end >= 0) {
              appendRunList(out, mathToRuns(text.slice(i + 2, end)), style)
              i = end + 2
              continue
            }
            break
          }
          case '%':
          case '&':
          case '_':
          case '#':
          case '$':
          case '{':
          case '}':
            appendRaw(out, next, style)
            break
          case '~':
            appendRaw(out, '~', style)
            break
          case ' ':
          case ',':
          case ';':
          case ':':
            appendCollapsed(out, ' ', style)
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
        case 'bf': {
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, { ...style, bold: true })
          break
        }
        case 'textit':
        case 'emph':
        case 'it': {
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, { ...style, italic: true })
          break
        }
        case 'underline':
        case 'uline': {
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, style)
          break
        }
        case 'texttt':
        case 'mathtt': {
          const arg = readReq()
          if (arg !== null) {
            appendCollapsed(out, plainTextFromTex(arg), { ...style, code: true })
          }
          break
        }
        case 'textsuperscript': {
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, { ...style, script: 'sup' })
          break
        }
        case 'textsubscript': {
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, { ...style, script: 'sub' })
          break
        }
        case 'textcolor': {
          readReq()
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, style)
          break
        }
        case 'href': {
          const url = readReq()
          const label = readReq()
          if (label !== null) {
            parseInlineInto(label, out, style)
            const trimmed = (url ?? '').trim()
            if (trimmed && !label.includes(trimmed) && /^https?:/i.test(trimmed)) {
              appendCollapsed(out, ` (${trimmed})`, { ...style, code: true })
            }
          }
          break
        }
        case 'url':
        case 'nolinkurl': {
          const url = readReq()
          if (url !== null) appendCollapsed(out, url.trim(), { ...style, code: true })
          break
        }
        case 'cite':
        case 'citep':
        case 'citet':
        case 'citealp':
        case 'autocite': {
          readOpt()
          const key = readReq()
          if (key !== null) {
            const keys = key
              .split(',')
              .map((k) => k.trim())
              .filter(Boolean)
            appendRaw(out, `[${keys.join(', ')}]`, style)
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
          if (key !== null) appendRaw(out, `[${key.trim()}]`, style)
          break
        }
        case 'includegraphics': {
          readOpt()
          const file = readReq()
          const base = (file ?? '').split('/').pop() ?? ''
          appendCollapsed(out, `[图：${base}]`, style)
          break
        }
        case 'multicolumn': {
          readReq()
          readReq()
          const label = readReq()
          if (label !== null) parseInlineInto(label, out, style)
          break
        }
        case 'caption': {
          readOpt()
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, style)
          break
        }
        case 'footnote': {
          const arg = readReq()
          if (arg !== null) {
            appendRaw(out, '（', style)
            parseInlineInto(arg, out, style)
            appendRaw(out, '）', style)
          }
          break
        }
        case 'text':
        case 'textrm':
        case 'textsf':
        case 'textnormal':
        case 'mbox':
        case 'hbox':
        case 'mathbf':
        case 'mathit':
        case 'mathrm':
        case 'mathsf':
        case 'operatorname': {
          const arg = readReq()
          if (arg !== null) parseInlineInto(arg, out, style)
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
        default: {
          if (DROP_ARG_COMMANDS.has(cmd)) {
            readOpt()
            readReq()
          }
          // Unknown command: drop the name; following brace groups flow as text.
          break
        }
      }
      i = j
      continue
    }

    if (ch === '$') {
      if (text.startsWith('$$', i)) {
        const end = findUnescaped(text, '$$', i + 2)
        if (end >= 0) {
          appendRunList(out, mathToRuns(text.slice(i + 2, end)), style)
          i = end + 2
          continue
        }
        appendRaw(out, '$$', style)
        i += 2
        continue
      }
      const end = findClosingDollar(text, i + 1)
      if (end >= 0) {
        appendRunList(out, mathToRuns(text.slice(i + 1, end)), style)
        i = end + 1
        continue
      }
      appendRaw(out, '$', style)
      i++
      continue
    }
    if (ch === '{' || ch === '}') {
      i++
      continue
    }
    if (ch === '~') {
      appendCollapsed(out, ' ', style)
      i++
      continue
    }
    if (ch === '&') {
      appendRaw(out, '&', style)
      i++
      continue
    }
    if (ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r') {
      while (i < len && /[ \t\r\n]/.test(text[i]!)) i++
      appendCollapsed(out, ' ', style)
      continue
    }
    let j = i
    while (j < len && !'\\${}~& \t\r\n'.includes(text[j]!)) j++
    if (j === i) j++
    appendCollapsed(out, text.slice(i, j), style)
    i = j
  }
}

/** Parse inline LaTeX into styled runs. */
export function parseInlineRuns(text: string, base: RunStyle = {}): InlineRun[] {
  const out: InlineRun[] = []
  parseInlineInto(text, out, base)
  return cleanupRuns(out)
}

/* ------------------------------- Block parser ------------------------------- */

function isLineStart(s: string, i: number): boolean {
  let j = i - 1
  while (j >= 0 && (s[j] === ' ' || s[j] === '\t')) j--
  return j < 0 || s[j] === '\n'
}

const BLOCK_COMMANDS = new Set([
  'begin',
  'part',
  'chapter',
  'section',
  'subsection',
  'subsubsection',
  'paragraph',
  'subparagraph',
  'caption',
  'maketitle',
  'item',
  'newpage',
  'clearpage',
  'cleardoublepage',
  'pagebreak',
])

function isBlockStart(s: string, i: number): boolean {
  if (s[i] !== '\\') return false
  if (s[i + 1] === '[' || s[i + 1] === '(') return true
  if (!isLineStart(s, i)) return false
  const match = /^\\([a-zA-Z]+)/.exec(s.slice(i))
  return Boolean(match && BLOCK_COMMANDS.has(match[1]!))
}

function startsWithCommand(s: string, i: number, cmd: string): boolean {
  if (s[i] !== '\\') return false
  if (!s.startsWith(cmd, i + 1)) return false
  const after = s[i + 1 + cmd.length]
  return after === undefined || !/[a-zA-Z]/.test(after)
}

function matchHeadingCommand(
  source: string,
  i: number,
): { cmd: string; arg: string; next: number } | null {
  const match = /^\\(part|chapter|section|subsection|subsubsection|paragraph|subparagraph|caption|title|author|date)(?![a-zA-Z])\*?/.exec(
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

const HEADING_LEVELS: Record<string, 1 | 2 | 3 | 4> = {
  part: 1,
  chapter: 1,
  section: 1,
  subsection: 2,
  subsubsection: 3,
  paragraph: 4,
  subparagraph: 4,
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
  const endRe = new RegExp(`\\\\(begin|end)\\{${env.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\}`, 'g')
  endRe.lastIndex = j
  let depth = 1
  let matchEnd: RegExpExecArray | null
  let innerEnd = source.length
  let next = source.length
  while ((matchEnd = endRe.exec(source))) {
    if (matchEnd[1] === 'begin') depth++
    else {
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

function splitListItems(inner: string): Array<{ content: string; label?: string }> {
  const items: Array<{ content: string; label?: string }> = []
  let current: string | null = null
  let currentLabel: string | undefined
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
        if (current !== null) items.push({ content: current.trim(), label: currentLabel })
        current = ''
        currentLabel = undefined
        i += 5
        const opt = readGroupAt(inner, i, '[', ']')
        if (opt) {
          currentLabel = opt.inner.trim()
          i = opt.next
        }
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
  if (current !== null) items.push({ content: current.trim(), label: currentLabel })
  return items
}

function parseTableRows(inner: string): InlineRun[][][] {
  const cleaned = inner
    .replace(/\\(?:hline|toprule|midrule|bottomrule)(?![a-zA-Z])/g, '')
    .replace(/\\cline\s*\{[^}]*\}/g, '')
  const rawRows: string[] = []
  let depth = 0
  let cur = ''
  for (let i = 0; i < cleaned.length; i++) {
    const ch = cleaned[i]!
    if (ch === '\\') {
      if (cleaned[i + 1] === '\\' && depth === 0) {
        rawRows.push(cur)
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
  if (cur.trim()) rawRows.push(cur)

  const rows: InlineRun[][][] = []
  for (const rawRow of rawRows) {
    const row = rawRow.trim()
    if (!row) continue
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
    rows.push(cells.map((c) => parseInlineRuns(c.trim())))
  }
  return rows
}

function trimBlankLines(s: string): string {
  return s.replace(/^\n/, '').replace(/\n\s*$/, '')
}

function parseEnvironmentBlocks(env: string, inner: string, ctx: ParseContext): PdfBlock[] {
  const name = env.toLowerCase()
  if (name === 'itemize' || name === 'enumerate' || name === 'description' || name === 'itemize*' || name === 'enumerate*') {
    const ordered = name.startsWith('enumerate')
    const items = splitListItems(inner).map((item) => {
      const blocks = parseBlocks(item.content, ctx)
      if (item.label) {
        const labelRuns = parseInlineRuns(item.label, { bold: true })
        const first = blocks[0]
        if (first && first.type === 'paragraph') {
          const prefix: InlineRun[] = [...labelRuns, { text: ' ' }]
          blocks[0] = { ...first, runs: cleanupRuns([...prefix, ...first.runs]) }
        } else {
          blocks.unshift({ type: 'paragraph', runs: labelRuns })
        }
      }
      return blocks
    })
    return items.length > 0 ? [{ type: 'list', ordered, items }] : []
  }
  if (name === 'quote' || name === 'quotation') {
    return [{ type: 'quote', blocks: parseBlocks(inner, ctx) }]
  }
  if (name === 'abstract') {
    return [{ type: 'abstract', blocks: parseBlocks(inner, ctx) }]
  }
  if (name === 'verbatim' || name === 'verbatim*' || name === 'lstlisting' || name === 'minted' || name === 'Verbatim' || name === 'alltt') {
    const normalized = inner.replace(/\r\n?/g, '\n')
    const lines = trimBlankLines(normalized).split('\n')
    return [{ type: 'code', lines }]
  }
  if (name === 'equation' || name === 'equation*' || name === 'displaymath' || name === 'math') {
    const lines = mathToLines(inner)
    return lines.length > 0 ? [{ type: 'math', lines }] : []
  }
  if (
    name === 'align' ||
    name === 'align*' ||
    name === 'eqnarray' ||
    name === 'eqnarray*' ||
    name === 'flalign' ||
    name === 'flalign*' ||
    name === 'alignat' ||
    name === 'alignat*' ||
    name === 'gather' ||
    name === 'gather*' ||
    name === 'multline' ||
    name === 'multline*' ||
    name === 'split'
  ) {
    const lines = mathToLines(inner.replace(/^\{[^}]*\}/, ''))
    return lines.length > 0 ? [{ type: 'math', lines }] : []
  }
  if (name === 'tabular' || name === 'tabular*' || name === 'tabularx' || name === 'longtable' || name === 'array') {
    const rows = parseTableRows(inner)
    return rows.length > 0 ? [{ type: 'table', rows }] : []
  }
  if (name === 'figure' || name === 'figure*' || name === 'table' || name === 'table*' || name === 'center' || name === 'flushleft' || name === 'flushright' || name === 'minipage' || name === 'document') {
    return parseBlocks(inner, ctx)
  }
  return parseBlocks(inner, ctx)
}

function parseBlocks(input: string, ctx: ParseContext): PdfBlock[] {
  const blocks: PdfBlock[] = []
  let i = 0
  const len = input.length

  while (i < len) {
    while (i < len && /\s/.test(input[i]!)) i++
    if (i >= len) break

    if (/^\\maketitle(?![a-zA-Z])/.test(input.slice(i))) {
      const titleSrc = ctx.meta.title || ctx.docTitle
      const titleRuns = parseInlineRuns(titleSrc)
      if (titleRuns.length > 0 || !ctx.state.hasTitleBlock) {
        blocks.push({
          type: 'title',
          title: titleRuns.length > 0 ? titleRuns : [{ text: ctx.docTitle }],
          author: ctx.meta.author ? parseInlineRuns(ctx.meta.author) : undefined,
          date: ctx.meta.date ? parseInlineRuns(ctx.meta.date) : undefined,
        })
        ctx.state.hasTitleBlock = true
      }
      i += '\\maketitle'.length
      continue
    }

    if (/^\\(?:newpage|clearpage|cleardoublepage|pagebreak)(?![a-zA-Z])\*?/.test(input.slice(i))) {
      const match = /^\\(?:newpage|clearpage|cleardoublepage|pagebreak)(?![a-zA-Z])\*?/.exec(input.slice(i))!
      blocks.push({ type: 'pagebreak' })
      i += match[0].length
      continue
    }

    if (input.startsWith('\\[', i)) {
      const end = findUnescaped(input, '\\]', i + 2)
      if (end >= 0) {
        const lines = mathToLines(input.slice(i + 2, end))
        if (lines.length > 0) blocks.push({ type: 'math', lines })
        i = end + 2
        continue
      }
    }
    if (input.startsWith('$$', i)) {
      const end = findUnescaped(input, '$$', i + 2)
      if (end >= 0) {
        const lines = mathToLines(input.slice(i + 2, end))
        if (lines.length > 0) blocks.push({ type: 'math', lines })
        i = end + 2
        continue
      }
    }

    const heading = matchHeadingCommand(input, i)
    if (heading) {
      if (heading.cmd === 'caption') {
        const runs = parseInlineRuns(heading.arg)
        if (runs.length > 0) blocks.push({ type: 'paragraph', runs, align: 'center' })
      } else if (heading.cmd === 'title' || heading.cmd === 'author' || heading.cmd === 'date') {
        // Preamble metadata outside \begin{document}; skip.
      } else {
        const level = HEADING_LEVELS[heading.cmd] ?? 2
        const runs = parseInlineRuns(heading.arg)
        if (runs.length > 0) blocks.push({ type: 'heading', level, runs })
      }
      i = heading.next
      continue
    }

    if (startsWithCommand(input, i, 'begin')) {
      const env = parseBeginEnvironment(input, i)
      if (env) {
        blocks.push(...parseEnvironmentBlocks(env.env, env.inner, ctx))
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
    if (chunk) {
      const runs = parseInlineRuns(chunk)
      if (runs.length > 0) blocks.push({ type: 'paragraph', runs })
    }
  }
  return blocks
}

/** Parse a full LaTeX document (or body fragment) for PDF layout. */
export function parseLatexDocument(source: string, title: string): ParsedLatexDocument {
  const raw = stripComments((source || '').replace(/\r\n?/g, '\n'))
  const docTitle = (title || '').replace(/\s+/g, ' ').trim() || '未命名文档'
  const docStart = raw.indexOf('\\begin{document}')
  const preamble = docStart >= 0 ? raw.slice(0, docStart) : ''
  let body = docStart >= 0 ? raw.slice(docStart + '\\begin{document}'.length) : raw
  const docEnd = body.indexOf('\\end{document}')
  if (docEnd >= 0) body = body.slice(0, docEnd)

  const ctx: ParseContext = { meta: readDocumentMeta(preamble), docTitle, state: { hasTitleBlock: false } }
  const blocks = parseBlocks(body, ctx)
  if (!ctx.state.hasTitleBlock) {
    blocks.unshift({ type: 'title', title: parseInlineRuns(docTitle) })
  }
  return { blocks, warnings: [] }
}
