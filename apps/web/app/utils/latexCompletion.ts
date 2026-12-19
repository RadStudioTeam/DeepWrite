/**
 * Pure LaTeX completion data and trigger parsing for the CodeMirror editor.
 * No CodeMirror imports here so the logic can be unit-tested in Node.
 *
 * Triggers:
 *   - `\` (optionally followed by letters) → command completions
 *   - `\begin{` / `\end{` → environment completions
 * Templates use CodeMirror snippet syntax: `${}` marks the cursor field.
 */
import type { Reference } from '~/types/reference'
import { referenceSummary } from '~/utils/references'

export interface LatexCompletionEntry {
  /** Completion label shown in the popup and matched against the typed prefix. */
  label: string
  /** Short Chinese description shown next to the label. */
  detail: string
  /** Snippet template; when omitted the label is inserted as-is. */
  template?: string
  /** Whether the entry belongs to math mode (used for ordering/boost). */
  math?: boolean
}

export type LatexCompletionTarget =
  | {
      kind: 'command'
      /** Offset inside the current line where the replacement starts (at `\`). */
      from: number
      /** Letters already typed after the backslash. */
      prefix: string
    }
  | {
      kind: 'environment'
      mode: 'begin' | 'end'
      /** Offset inside the current line where the environment name starts. */
      from: number
      prefix: string
    }
  | {
      kind: 'citation'
      /** Offset inside the current line where the citation key starts. */
      from: number
      /** Key prefix typed after `\cite{` or the last comma. */
      prefix: string
    }

/**
 * Inspect the text of the current line before the caret and decide whether a
 * completion popup should open. Returns null for plain text and for `\\`
 * (line-break) so typing a line break does not pop the command list.
 */
export function classifyLatexCompletion(lineBeforeCursor: string): LatexCompletionTarget | null {
  const env = /\\(begin|end)\{([a-zA-Z*]*)$/.exec(lineBeforeCursor)
  if (env) {
    const idx = env.index
    if (idx > 0 && lineBeforeCursor[idx - 1] === '\\') return null
    const prefix = env[2] ?? ''
    return {
      kind: 'environment',
      mode: env[1] === 'begin' ? 'begin' : 'end',
      from: lineBeforeCursor.length - prefix.length,
      prefix,
    }
  }
  // Inside \cite{...} / \citep{key1, ...}: complete citation keys from the library.
  const cite = /\\(?:cite[a-zA-Z]*|autocite|parencite|textcite|nocite)\*?(?:\[[^\]]*\]){0,2}\{([^{}]*)$/.exec(
    lineBeforeCursor,
  )
  if (cite) {
    const inner = cite[1] ?? ''
    const lastComma = inner.lastIndexOf(',')
    const segment = inner.slice(lastComma + 1)
    const prefix = segment.trimStart()
    return {
      kind: 'citation',
      from: lineBeforeCursor.length - prefix.length,
      prefix,
    }
  }
  const cmd = /\\[a-zA-Z@]*$/.exec(lineBeforeCursor)
  if (cmd) {
    const idx = cmd.index
    // `\\` (line break) or an escaped backslash should not trigger commands.
    if (idx > 0 && lineBeforeCursor[idx - 1] === '\\') return null
    return { kind: 'command', from: idx, prefix: cmd[0].slice(1) }
  }
  return null
}

/* ------------------------------ Environments ------------------------------ */

const ENVIRONMENTS: Array<{ name: string; detail: string }> = [
  { name: 'itemize', detail: '无序列表' },
  { name: 'enumerate', detail: '有序列表' },
  { name: 'description', detail: '描述列表' },
  { name: 'quote', detail: '引用块' },
  { name: 'quotation', detail: '长引用' },
  { name: 'abstract', detail: '摘要' },
  { name: 'figure', detail: '图' },
  { name: 'table', detail: '表' },
  { name: 'tabular', detail: '表格' },
  { name: 'equation', detail: '公式环境' },
  { name: 'equation*', detail: '无编号公式' },
  { name: 'align', detail: '多行对齐公式' },
  { name: 'align*', detail: '无编号对齐公式' },
  { name: 'gather', detail: '多行居中公式' },
  { name: 'gather*', detail: '无编号居中公式' },
  { name: 'multline', detail: '长公式折行' },
  { name: 'verbatim', detail: '代码块' },
  { name: 'lstlisting', detail: '代码清单' },
  { name: 'center', detail: '居中' },
  { name: 'minipage', detail: '迷你页' },
  { name: 'proof', detail: '证明' },
  { name: 'theorem', detail: '定理' },
  { name: 'lemma', detail: '引理' },
  { name: 'definition', detail: '定义' },
  { name: 'proposition', detail: '命题' },
  { name: 'corollary', detail: '推论' },
  { name: 'remark', detail: '注记' },
  { name: 'example', detail: '示例' },
]

export function getLatexEnvironmentCompletions(mode: 'begin' | 'end'): LatexCompletionEntry[] {
  return ENVIRONMENTS.map(({ name, detail }) =>
    mode === 'begin'
      ? { label: name, detail, template: `${name}}\n\t\${}\n\\end{${name}}` }
      : { label: name, detail, template: `${name}}` },
  )
}

/* ------------------------------ Commands ------------------------------ */

const TEXT_COMMANDS: LatexCompletionEntry[] = [
  { label: '\\section', detail: '一级标题', template: '\\section{${}}' },
  { label: '\\subsection', detail: '二级标题', template: '\\subsection{${}}' },
  { label: '\\subsubsection', detail: '三级标题', template: '\\subsubsection{${}}' },
  { label: '\\paragraph', detail: '四级标题', template: '\\paragraph{${}}' },
  { label: '\\textbf', detail: '加粗', template: '\\textbf{${}}' },
  { label: '\\textit', detail: '斜体', template: '\\textit{${}}' },
  { label: '\\emph', detail: '强调', template: '\\emph{${}}' },
  { label: '\\underline', detail: '下划线', template: '\\underline{${}}' },
  { label: '\\texttt', detail: '等宽文本', template: '\\texttt{${}}' },
  { label: '\\href', detail: '超链接', template: '\\href{${}}{${}}' },
  { label: '\\url', detail: '网址', template: '\\url{${}}' },
  { label: '\\cite', detail: '引用文献', template: '\\cite{${}}' },
  { label: '\\ref', detail: '交叉引用', template: '\\ref{${}}' },
  { label: '\\label', detail: '标签', template: '\\label{${}}' },
  { label: '\\caption', detail: '图表标题', template: '\\caption{${}}' },
  { label: '\\footnote', detail: '脚注', template: '\\footnote{${}}' },
  { label: '\\includegraphics', detail: '插入图片', template: '\\includegraphics[width=\\linewidth]{${}}' },
  { label: '\\item', detail: '列表项', template: '\\item ${}' },
  { label: '\\maketitle', detail: '生成标题', math: false },
  { label: '\\tableofcontents', detail: '目录' },
  { label: '\\newline', detail: '换行' },
  { label: '\\begin', detail: '开始环境', template: '\\begin{${}}' },
  { label: '\\end', detail: '结束环境', template: '\\end{${}}' },
]

const MATH_COMMANDS: LatexCompletionEntry[] = [
  { label: '\\frac', detail: '分数', template: '\\frac{${}}{${}}', math: true },
  { label: '\\dfrac', detail: '行间分数', template: '\\dfrac{${}}{${}}', math: true },
  { label: '\\sqrt', detail: '平方根', template: '\\sqrt{${}}', math: true },
  { label: '\\sum', detail: '求和', math: true },
  { label: '\\prod', detail: '求积', math: true },
  { label: '\\int', detail: '积分', math: true },
  { label: '\\iint', detail: '二重积分', math: true },
  { label: '\\oint', detail: '环路积分', math: true },
  { label: '\\lim', detail: '极限', math: true },
  { label: '\\infty', detail: '无穷', math: true },
  { label: '\\partial', detail: '偏导', math: true },
  { label: '\\nabla', detail: '梯度算子', math: true },
  { label: '\\pm', detail: '正负号', math: true },
  { label: '\\times', detail: '乘号', math: true },
  { label: '\\cdot', detail: '点乘', math: true },
  { label: '\\div', detail: '除号', math: true },
  { label: '\\leq', detail: '小于等于', math: true },
  { label: '\\geq', detail: '大于等于', math: true },
  { label: '\\neq', detail: '不等于', math: true },
  { label: '\\approx', detail: '约等于', math: true },
  { label: '\\propto', detail: '正比于', math: true },
  { label: '\\rightarrow', detail: '右箭头', math: true },
  { label: '\\leftarrow', detail: '左箭头', math: true },
  { label: '\\Rightarrow', detail: '推出', math: true },
  { label: '\\leftrightarrow', detail: '双向箭头', math: true },
  { label: '\\in', detail: '属于', math: true },
  { label: '\\subset', detail: '子集', math: true },
  { label: '\\cup', detail: '并集', math: true },
  { label: '\\cap', detail: '交集', math: true },
  { label: '\\forall', detail: '任意', math: true },
  { label: '\\exists', detail: '存在', math: true },
  { label: '\\left', detail: '自适应括号', template: '\\left(${}\\right)', math: true },
  { label: '\\text', detail: '公式内文本', template: '\\text{${}}', math: true },
  { label: '\\mathbf', detail: '粗体数学', template: '\\mathbf{${}}', math: true },
  { label: '\\mathrm', detail: '直立体', template: '\\mathrm{${}}', math: true },
  { label: '\\mathbb', detail: '黑板粗体', template: '\\mathbb{${}}', math: true },
  { label: '\\mathcal', detail: '花体', template: '\\mathcal{${}}', math: true },
  ...['alpha', 'beta', 'gamma', 'delta', 'epsilon', 'varepsilon', 'zeta', 'eta', 'theta', 'vartheta', 'iota', 'kappa', 'lambda', 'mu', 'nu', 'xi', 'pi', 'rho', 'sigma', 'tau', 'upsilon', 'phi', 'varphi', 'chi', 'psi', 'omega'].map(
    (name) => ({ label: `\\${name}`, detail: '希腊字母', math: true }),
  ),
  ...['Gamma', 'Delta', 'Theta', 'Lambda', 'Xi', 'Pi', 'Sigma', 'Phi', 'Psi', 'Omega'].map((name) => ({
    label: `\\${name}`,
    detail: '希腊字母（大写）',
    math: true,
  })),
]

/**
 * Command completions ordered by the caret context: math commands first inside
 * math mode, text/sectioning commands first in prose.
 */
export function getLatexCommandCompletions(inMath: boolean): LatexCompletionEntry[] {
  return inMath ? [...MATH_COMMANDS, ...TEXT_COMMANDS] : [...TEXT_COMMANDS, ...MATH_COMMANDS]
}

/**
 * Citation-key completions from the space reference library. Prefix matches
 * sort first; an empty prefix lists every key (bounded to 80).
 */
export function getLatexReferenceCompletions(
  references: Reference[],
  prefix: string,
): LatexCompletionEntry[] {
  const needle = prefix.trim().toLowerCase()
  const list = references.filter((ref) => Boolean(ref?.key))
  list.sort((a, b) => {
    const ak = a.key.toLowerCase()
    const bk = b.key.toLowerCase()
    if (needle) {
      const aStarts = ak.startsWith(needle)
      const bStarts = bk.startsWith(needle)
      if (aStarts !== bStarts) return aStarts ? -1 : 1
    }
    return ak.localeCompare(bk)
  })
  return list
    .filter((ref) => !needle || ref.key.toLowerCase().includes(needle))
    .slice(0, 80)
    .map((ref) => ({
      label: ref.key,
      detail: referenceSummary(ref),
    }))
}
