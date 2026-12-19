<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowLeft, ArrowUpRight, BookOpen, Info, Search, X } from 'lucide-vue-next'
import {
  getLatexCommandCompletions,
  getLatexEnvironmentCompletions,
  type LatexCompletionEntry,
} from '~/utils/latexCompletion'

useHead({ title: 'LaTeX 语法与教程' })

/* ------------------------------ 示例代码 ------------------------------ */

const QUICKSTART_SNIPPET = String.raw`\section{引言}
研究的问题从一句话开始。第一次出现的术语可以用 \textbf{加粗} 或 \emph{强调} 标出，需要说明时加上\footnote{脚注说明。}。

\subsection{研究目标}
\begin{enumerate}
  \item 明确问题与假设
  \item 设计可复现的实验
\end{enumerate}`

const LIST_SNIPPET = String.raw`\begin{itemize}
  \item 文献综述
  \item 方法设计
\end{itemize}

\begin{quote}
引用一段前人的结论，保持原意并注明出处。
\end{quote}

\begin{verbatim}
def hello():
    print("hello")
\end{verbatim}`

const MATH_SNIPPET = String.raw`质能方程 $E = mc^2$，也可写成 \(E = mc^2\)。

\[
  \int_{0}^{\infty} e^{-x^2}\,\mathrm{d}x = \frac{\sqrt{\pi}}{2}
\]

\begin{align*}
  \nabla \cdot \mathbf{E} &= \frac{\rho}{\varepsilon_0} \\
  \nabla \cdot \mathbf{B} &= 0
\end{align*}`

const TABLE_SNIPPET = String.raw`\begin{tabular}{|l|c|r|}
\hline
模型 & 准确率 & 耗时 (ms) \\
\hline
基线 & 0.82 & 120 \\
本文方法 & 0.91 & 135 \\
\hline
\end{tabular}`

const REF_SNIPPET = String.raw`\begin{figure}
  \centering
  \includegraphics[width=0.8\linewidth]{figures/result.png}
  \caption{不同方法的实验结果对比}
  \label{fig:result}
\end{figure}

如图~\ref{fig:result} 所示，本文方法在全部指标上均有提升，与文献~\cite{smith2024} 的结论一致。`

const TOC = [
  { id: 'quickstart', label: '快速上手' },
  { id: 'assist', label: '补全与快捷键' },
  { id: 'structure', label: '章节与文本' },
  { id: 'lists', label: '列表、引用与代码' },
  { id: 'math', label: '数学公式' },
  { id: 'tables', label: '表格' },
  { id: 'refs', label: '图表与交叉引用' },
  { id: 'cheatsheet', label: '命令速查' },
  { id: 'tips', label: '常见问题' },
]

const SHORTCUTS = [
  { action: '加粗', keys: 'Ctrl / Cmd + B', syntax: '\\textbf{…}' },
  { action: '斜体', keys: 'Ctrl / Cmd + I', syntax: '\\textit{…}' },
  { action: '行内代码', keys: 'Ctrl / Cmd + E', syntax: '\\texttt{…}' },
  { action: '行内公式', keys: 'Ctrl / Cmd + /', syntax: '$…$' },
  { action: '行间公式', keys: 'Ctrl / Cmd + Shift + M', syntax: '\\[ … \\]' },
  { action: '撤销 / 重做', keys: 'Ctrl / Cmd + Z / Shift + Z', syntax: '—' },
  { action: '格式化文档', keys: 'Shift + Alt + F', syntax: '—' },
  { action: '手动触发补全', keys: 'Ctrl + Space', syntax: '—' },
]

/* ------------------------------ 命令速查 ------------------------------ */

function isGreek(entry: LatexCompletionEntry): boolean {
  return entry.detail.startsWith('希腊字母')
}

function syntaxOf(entry: LatexCompletionEntry): string {
  if (!entry.template) return entry.label
  return entry.template.replace(/\$\{\}/g, '…')
}

const allCommands = getLatexCommandCompletions(false)
const textCommandRows = allCommands.filter((entry) => !entry.math && !isGreek(entry))
const mathCommandRows = allCommands.filter((entry) => entry.math && !isGreek(entry))
const greekRows = allCommands.filter(isGreek)
const environmentRows = getLatexEnvironmentCompletions('begin').map((entry) => ({
  label: entry.label,
  detail: entry.detail,
  syntax: `\\begin{${entry.label}} … \\end{${entry.label}}`,
}))

const query = ref('')

function matches(parts: string[]): boolean {
  const keyword = query.value.trim().toLowerCase()
  if (!keyword) return true
  return parts.some((part) => part.toLowerCase().includes(keyword))
}

const filteredEnvironmentRows = computed(() =>
  environmentRows.filter((row) => matches([row.label, row.detail, row.syntax])),
)

const filteredTextRows = computed(() =>
  textCommandRows
    .filter((entry) => matches([entry.label, entry.detail, syntaxOf(entry)]))
    .map((entry) => ({ label: entry.label, detail: entry.detail, syntax: syntaxOf(entry) })),
)

const filteredMathRows = computed(() =>
  mathCommandRows
    .filter((entry) => matches([entry.label, entry.detail, syntaxOf(entry)]))
    .map((entry) => ({ label: entry.label, detail: entry.detail, syntax: syntaxOf(entry) })),
)

const filteredGreekRows = computed(() =>
  greekRows.filter((entry) => matches([entry.label, entry.detail])),
)

const noCheatResults = computed(
  () =>
    query.value.trim().length > 0 &&
    filteredEnvironmentRows.value.length === 0 &&
    filteredTextRows.value.length === 0 &&
    filteredMathRows.value.length === 0 &&
    filteredGreekRows.value.length === 0,
)

function clearQuery(): void {
  query.value = ''
}
</script>

<template>
  <div class="page lt-page">
    <header class="lt-head">
      <div class="lt-head__main">
        <p class="eyebrow">LaTeX · 语法与教程</p>
        <h1 class="lt-head__title">把想法写成章节、公式与图表<span class="lt-head__period">。</span></h1>
        <p class="lt-head__sub">
          面向 DeepWrite 编辑器的 LaTeX 速查与写作指南：从第一篇文档的结构，到公式、表格、交叉引用，以及补全与快捷键的用法。
        </p>
      </div>
      <div class="lt-head__actions">
        <NuxtLink to="/app/docs" class="btn btn-outline btn-sm">
          <ArrowLeft :size="14" :stroke-width="1.9" aria-hidden="true" />
          返回文档列表
        </NuxtLink>
      </div>
    </header>

    <div class="lt-layout">
      <nav class="lt-toc" aria-label="本页目录">
        <p class="lt-toc__label">本页目录</p>
        <a v-for="item in TOC" :key="item.id" :href="`#${item.id}`" class="lt-toc__link">
          {{ item.label }}
        </a>
      </nav>

      <div class="lt-body">
        <!-- 快速上手 -->
        <section id="quickstart" class="lt-section" aria-labelledby="lt-quickstart-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">01</span>
            <div>
              <h2 id="lt-quickstart-title" class="lt-section__title">快速上手</h2>
              <p class="lt-section__lead">
                在 DeepWrite 里直接书写正文即可，不需要 <code>\documentclass</code> 和
                <code>\begin{document}</code>。空行分段，<code>%</code> 之后到行尾是注释。
              </p>
            </div>
          </div>
          <pre class="lt-code"><code>{{ QUICKSTART_SNIPPET }}</code></pre>
          <p class="lt-note">
            <Info :size="15" :stroke-width="1.8" aria-hidden="true" />
            <span>正文以 LaTeX 保存，右侧实时预览会同步排版章节、列表、公式与引用；导出时选择 LaTeX 可得到完整 <code>.tex</code> 源码。</span>
          </p>
        </section>

        <!-- 补全与快捷键 -->
        <section id="assist" class="lt-section" aria-labelledby="lt-assist-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">02</span>
            <div>
              <h2 id="lt-assist-title" class="lt-section__title">补全与快捷键</h2>
              <p class="lt-section__lead">编辑器内置 LaTeX 命令与环境补全，输入反斜杠即可开始。</p>
            </div>
          </div>

          <ul class="lt-list">
            <li>
              输入 <code>\</code> 后继续输入前缀（如 <code>\sec</code>），会弹出命令补全列表；数学模式下会优先显示公式命令。
            </li>
            <li>
              输入 <code>\begin{</code> 后会补全环境名，回车自动生成
              <code>\begin{环境} … \end{环境}</code> 成对结构；<code>\end{</code> 只补全结束标签。
            </li>
            <li>按 <code>Ctrl + Space</code> 可手动触发补全；在 <code>verbatim</code> 等代码环境中不会弹出补全。</li>
            <li>工具栏按钮与下方快捷键作用于当前选区；没有选区时会插入一对括号并把光标放在中间。</li>
          </ul>

          <div class="lt-table-wrap">
            <table class="lt-table">
              <thead>
                <tr>
                  <th scope="col">操作</th>
                  <th scope="col">快捷键</th>
                  <th scope="col">生成语法</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="item in SHORTCUTS" :key="item.action">
                  <td>{{ item.action }}</td>
                  <td><code>{{ item.keys }}</code></td>
                  <td><code>{{ item.syntax }}</code></td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>

        <!-- 章节与文本 -->
        <section id="structure" class="lt-section" aria-labelledby="lt-structure-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">03</span>
            <div>
              <h2 id="lt-structure-title" class="lt-section__title">章节与文本</h2>
              <p class="lt-section__lead">用层级命令组织标题，用修饰命令处理强调、链接与脚注。命令名后加 <code>*</code> 表示不编号。</p>
            </div>
          </div>

          <div class="lt-grid">
            <div class="lt-mini">
              <p class="lt-mini__title">标题层级</p>
              <p class="lt-mini__text">
                <code>\section</code> → <code>\subsection</code> → <code>\subsubsection</code> →
                <code>\paragraph</code>，例如 <code>\section*{致谢}</code>。
              </p>
            </div>
            <div class="lt-mini">
              <p class="lt-mini__title">文本修饰</p>
              <p class="lt-mini__text">
                <code>\textbf{加粗}</code>、<code>\textit{斜体}</code>、<code>\emph{强调}</code>、
                <code>\underline{下划线}</code>、<code>\texttt{等宽}</code>。
              </p>
            </div>
            <div class="lt-mini">
              <p class="lt-mini__title">链接与脚注</p>
              <p class="lt-mini__text">
                <code>\href{网址}{文字}</code>、<code>\url{网址}</code>、<code>\footnote{说明}</code>。
              </p>
            </div>
            <div class="lt-mini">
              <p class="lt-mini__title">换行与空格</p>
              <p class="lt-mini__text">
                空行分段；<code>\\</code> 强制换行；<code>~</code> 产生不断行空格，如 <code>图~\ref{fig:a}</code>。
              </p>
            </div>
          </div>

          <p class="lt-note">
            <Info :size="15" :stroke-width="1.8" aria-hidden="true" />
            <span>
              以下字符在 LaTeX 中有特殊含义，正文中需要显示原字符时请转义：
              <code>\%</code>、<code>\&amp;</code>、<code>\_</code>、<code>\#</code>、<code>\$</code>、<code>\{</code>、<code>\}</code>。
              特别注意未转义的 <code>%</code> 会把该行后面全部变成注释。
            </span>
          </p>
        </section>

        <!-- 列表、引用与代码 -->
        <section id="lists" class="lt-section" aria-labelledby="lt-lists-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">04</span>
            <div>
              <h2 id="lt-lists-title" class="lt-section__title">列表、引用与代码</h2>
              <p class="lt-section__lead">
                列表与引用都使用成对的环境；代码块使用 <code>verbatim</code>，内容按原样显示，不会解析其中的 LaTeX 命令。
              </p>
            </div>
          </div>
          <pre class="lt-code"><code>{{ LIST_SNIPPET }}</code></pre>
          <ul class="lt-list">
            <li>无序列表用 <code>itemize</code>，有序列表用 <code>enumerate</code>，描述列表用 <code>description</code>（可写 <code>\item[术语] 解释</code>）。</li>
            <li>引用块用 <code>quote</code> 或 <code>quotation</code>；摘要用 <code>abstract</code>。</li>
            <li>代码清单也可以使用 <code>lstlisting</code> 环境；在代码环境内补全会自动关闭。</li>
          </ul>
        </section>

        <!-- 数学公式 -->
        <section id="math" class="lt-section" aria-labelledby="lt-math-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">05</span>
            <div>
              <h2 id="lt-math-title" class="lt-section__title">数学公式</h2>
              <p class="lt-section__lead">行内公式用 <code>$…$</code> 或 <code>\(…\)</code>，行间公式用 <code>\[…\]</code>、<code>$$…$$</code> 或公式环境。</p>
            </div>
          </div>

          <div class="lt-table-wrap">
            <table class="lt-table">
              <thead>
                <tr>
                  <th scope="col">场景</th>
                  <th scope="col">写法</th>
                  <th scope="col">说明</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <td>行内公式</td>
                  <td><code>$a^2 + b^2 = c^2$</code></td>
                  <td>嵌入正文，随文字排版</td>
                </tr>
                <tr>
                  <td>行间公式</td>
                  <td><code>\[ … \]</code> 或 <code>$$ … $$</code></td>
                  <td>单独成行、居中显示</td>
                </tr>
                <tr>
                  <td>编号公式</td>
                  <td><code>\begin{equation} … \end{equation}</code></td>
                  <td>独立编号；加 <code>*</code> 不编号</td>
                </tr>
                <tr>
                  <td>多行对齐</td>
                  <td><code>\begin{align} … \end{align}</code></td>
                  <td>用 <code>&amp;</code> 对齐，<code>\\</code> 换行</td>
                </tr>
                <tr>
                  <td>多行居中 / 折行</td>
                  <td><code>gather</code>、<code>multline</code></td>
                  <td>适合长公式与多行推导</td>
                </tr>
              </tbody>
            </table>
          </div>

          <pre class="lt-code"><code>{{ MATH_SNIPPET }}</code></pre>

          <div class="lt-grid">
            <div class="lt-mini">
              <p class="lt-mini__title">常用结构</p>
              <p class="lt-mini__text">
                <code>\frac{a}{b}</code> 分数、<code>\sqrt{x}</code> 根号、<code>a_i^2</code> 上下标、
                <code>\left( … \right)</code> 自适应括号、<code>\text{中文}</code> 公式内文字。
              </p>
            </div>
            <div class="lt-mini">
              <p class="lt-mini__title">运算与关系</p>
              <p class="lt-mini__text">
                <code>\sum</code>、<code>\prod</code>、<code>\int</code>、<code>\lim</code>、<code>\partial</code>、<code>\nabla</code>；
                <code>\leq</code>、<code>\geq</code>、<code>\neq</code>、<code>\approx</code>、<code>\propto</code>。
              </p>
            </div>
            <div class="lt-mini">
              <p class="lt-mini__title">字母与字体</p>
              <p class="lt-mini__text">
                <code>\alpha</code>、<code>\beta</code>、<code>\pi</code>、<code>\Omega</code>；
                <code>\mathbf{E}</code>、<code>\mathbb{R}</code>、<code>\mathcal{L}</code>。
              </p>
            </div>
            <div class="lt-mini">
              <p class="lt-mini__title">预览说明</p>
              <p class="lt-mini__text">
                公式由 KaTeX 渲染；不支持的宏包命令会按源码显示，不影响保存与导出。
              </p>
            </div>
          </div>
        </section>

        <!-- 表格 -->
        <section id="tables" class="lt-section" aria-labelledby="lt-tables-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">06</span>
            <div>
              <h2 id="lt-tables-title" class="lt-section__title">表格</h2>
              <p class="lt-section__lead">
                使用 <code>tabular</code> 环境：列格式中 <code>l</code>、<code>c</code>、<code>r</code> 分别表示左对齐、居中、右对齐，
                <code>|</code> 画竖线；单元格用 <code>&amp;</code> 分隔，行尾用 <code>\\</code>，<code>\hline</code> 画横线。
              </p>
            </div>
          </div>
          <pre class="lt-code"><code>{{ TABLE_SNIPPET }}</code></pre>
          <p class="lt-note">
            <Info :size="15" :stroke-width="1.8" aria-hidden="true" />
            <span>预览会把表格排版为可读的行列表格；完整对齐与边框效果以导出的 <code>.tex</code> 编译结果为准。</span>
          </p>
        </section>

        <!-- 图表与交叉引用 -->
        <section id="refs" class="lt-section" aria-labelledby="lt-refs-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">07</span>
            <div>
              <h2 id="lt-refs-title" class="lt-section__title">图表与交叉引用</h2>
              <p class="lt-section__lead">
                给图、表、公式加 <code>\label{标签}</code>，用 <code>\ref{标签}</code> 或 <code>\eqref{标签}</code> 引用；文献引用使用 <code>\cite{键名}</code>，先在「文献」页建立文献库并输入 <code>\cite{</code> 即可补全键名。
              </p>
            </div>
          </div>
          <pre class="lt-code"><code>{{ REF_SNIPPET }}</code></pre>
          <ul class="lt-list">
            <li>图片通过 <code>\includegraphics[width=…]{路径}</code> 插入，预览中会显示图片占位。</li>
            <li>标签建议带前缀：<code>fig:</code> 图、<code>tab:</code> 表、<code>eq:</code> 公式，避免冲突。</li>
            <li><code>\caption</code> 提供图表标题；<code>\ref</code> 显示编号，<code>\eqref</code> 显示带括号的公式编号。</li>
            <li>文献库中的条目可在文档页「引用」面板切换 GB/T 7714、APA 或 IEEE 样式；预览与导出的参考文献表自动生成，也可以用 <code>\bibliography{refs}</code> 指定插入位置，或用 <code>\nocite{*}</code> 列出全部文献。</li>
          </ul>
        </section>

        <!-- 命令速查 -->
        <section id="cheatsheet" class="lt-section" aria-labelledby="lt-cheatsheet-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">08</span>
            <div>
              <h2 id="lt-cheatsheet-title" class="lt-section__title">命令速查</h2>
              <p class="lt-section__lead">与编辑器补全词库保持一致，输入关键字（如 <code>section</code>、<code>frac</code>、<code>图表</code>）可快速筛选。</p>
            </div>
          </div>

          <div class="lt-search">
            <Search class="lt-search__icon" :size="15" :stroke-width="1.8" aria-hidden="true" />
            <input
              v-model="query"
              type="search"
              class="lt-search__input"
              placeholder="搜索命令、环境或中文说明…"
              aria-label="搜索 LaTeX 命令与环境"
            />
            <button v-if="query" type="button" class="lt-search__clear" aria-label="清空搜索" @click="clearQuery">
              <X :size="14" :stroke-width="1.9" aria-hidden="true" />
            </button>
          </div>

          <p v-if="noCheatResults" class="lt-empty">
            <BookOpen :size="18" :stroke-width="1.7" aria-hidden="true" />
            没有找到匹配的命令或环境，试试输入 <code>frac</code>、<code>section</code> 或 <code>表格</code>。
          </p>

          <template v-else>
            <div v-if="filteredTextRows.length > 0" class="lt-cheat-group">
              <h3 class="lt-cheat-group__title">文本与结构</h3>
              <div class="lt-table-wrap">
                <table class="lt-table">
                  <thead>
                    <tr>
                      <th scope="col">命令</th>
                      <th scope="col">说明</th>
                      <th scope="col">写法</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="row in filteredTextRows" :key="row.label">
                      <td><code>{{ row.label }}</code></td>
                      <td>{{ row.detail }}</td>
                      <td><code>{{ row.syntax }}</code></td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <div v-if="filteredMathRows.length > 0" class="lt-cheat-group">
              <h3 class="lt-cheat-group__title">数学命令</h3>
              <div class="lt-table-wrap">
                <table class="lt-table">
                  <thead>
                    <tr>
                      <th scope="col">命令</th>
                      <th scope="col">说明</th>
                      <th scope="col">写法</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="row in filteredMathRows" :key="row.label">
                      <td><code>{{ row.label }}</code></td>
                      <td>{{ row.detail }}</td>
                      <td><code>{{ row.syntax }}</code></td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <div v-if="filteredGreekRows.length > 0" class="lt-cheat-group">
              <h3 class="lt-cheat-group__title">希腊字母</h3>
              <div class="lt-chips">
                <code v-for="row in filteredGreekRows" :key="row.label" class="lt-chip" :title="row.detail">{{ row.label }}</code>
              </div>
            </div>

            <div v-if="filteredEnvironmentRows.length > 0" class="lt-cheat-group">
              <h3 class="lt-cheat-group__title">环境</h3>
              <div class="lt-table-wrap">
                <table class="lt-table">
                  <thead>
                    <tr>
                      <th scope="col">环境</th>
                      <th scope="col">说明</th>
                      <th scope="col">写法</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="row in filteredEnvironmentRows" :key="row.label">
                      <td><code>{{ row.label }}</code></td>
                      <td>{{ row.detail }}</td>
                      <td><code>{{ row.syntax }}</code></td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </template>
        </section>

        <!-- 常见问题 -->
        <section id="tips" class="lt-section" aria-labelledby="lt-tips-title">
          <div class="lt-section__head">
            <span class="lt-section__index" aria-hidden="true">09</span>
            <div>
              <h2 id="lt-tips-title" class="lt-section__title">常见问题</h2>
              <p class="lt-section__lead">写作时最容易遇到的几个细节。</p>
            </div>
          </div>
          <ul class="lt-list">
            <li><strong>百分号后面的内容消失了？</strong> 未转义的 <code>%</code> 会注释掉该行剩余内容，显示百分号请写 <code>\%</code>。</li>
            <li><strong>公式里有中文显示不出来？</strong> 数学模式默认不处理中文，请放在 <code>\text{中文}</code> 中，例如 <code>$x_{\text{max}}$</code>。</li>
            <li><strong>环境报错或预览错位？</strong> 检查 <code>\begin{…}</code> 与 <code>\end{…}</code> 是否成对，名称是否一致。</li>
            <li><strong>想要不编号的标题或公式？</strong> 在命令或环境名后加星号，例如 <code>\section*{致谢}</code>、<code>\begin{align*}</code>。</li>
            <li><strong>预览没生效的宏包命令怎么办？</strong> 预览只渲染常用子集，未知命令会保留为源码；保存和导出的 <code>.tex</code> 不受影响。</li>
          </ul>

          <div class="lt-cta">
            <NuxtLink to="/app/docs" class="btn btn-primary btn-sm">
              回到文档写作
              <ArrowUpRight :size="14" :stroke-width="1.9" aria-hidden="true" />
            </NuxtLink>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.lt-page {
  max-width: 1180px;
  padding: 32px 40px 72px;
}

/* ------------------------------ Header ------------------------------ */

.lt-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 14px 24px;
  margin-bottom: 28px;
}

.lt-head__main {
  min-width: 0;
  max-width: 680px;
}

.lt-head__title {
  margin-top: 10px;
  font-size: clamp(26px, 3.2vw, 34px);
  font-weight: 650;
  line-height: 1.35;
  letter-spacing: 0.03em;
}

.lt-head__period {
  color: var(--cinnabar);
}

.lt-head__sub {
  margin-top: 10px;
  font-size: 13.5px;
  line-height: 1.85;
  color: var(--ink-3);
}

.lt-head__actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

/* ------------------------------ Layout ------------------------------ */

.lt-layout {
  display: grid;
  grid-template-columns: 168px minmax(0, 1fr);
  gap: 30px;
  align-items: start;
}

.lt-toc {
  position: sticky;
  top: calc(var(--topbar-h) + 18px);
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 12px 10px;
  border-radius: 12px;
  border: 1px solid var(--line-soft);
  background: rgba(255, 253, 249, 0.6);
}

.lt-toc__label {
  padding: 2px 8px 7px;
  font-size: 10.5px;
  font-weight: 650;
  letter-spacing: 0.16em;
  color: var(--ink-4);
}

.lt-toc__link {
  display: block;
  padding: 5px 8px;
  border-radius: 7px;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--ink-2);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.lt-toc__link:hover {
  background: var(--surface-sunk);
  color: var(--cinnabar-ink);
}

.lt-body {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-width: 0;
}

/* ------------------------------ Sections ------------------------------ */

.lt-section {
  scroll-margin-top: calc(var(--topbar-h) + 18px);
  padding: 22px 24px;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: linear-gradient(180deg, #fffdf9 0%, #fefcf8 100%);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.03), 0 20px 48px -42px rgba(34, 32, 27, 0.35);
}

.lt-section__head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  margin-bottom: 14px;
}

.lt-section__index {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  margin-top: 1px;
  border-radius: 9px;
  border: 1px solid rgba(176, 138, 79, 0.28);
  background: var(--gold-soft);
  color: var(--gold-deep);
  font-family: var(--font-mono);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.lt-section__title {
  font-size: 19px;
  font-weight: 650;
  letter-spacing: 0.025em;
}

.lt-section__lead {
  margin-top: 5px;
  font-size: 12.5px;
  line-height: 1.8;
  color: var(--ink-3);
}

.lt-section code,
.lt-body code {
  font-family: var(--font-mono);
  font-size: 0.9em;
}

/* ------------------------------ Content ------------------------------ */

.lt-code {
  margin: 12px 0;
  padding: 14px 16px;
  border: 1px solid var(--line);
  border-radius: 11px;
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 12.5px;
  line-height: 1.8;
  color: var(--ink-2);
  overflow-x: auto;
  white-space: pre;
  tab-size: 2;
}

.lt-code code {
  font-family: inherit;
  font-size: inherit;
}

.lt-list {
  display: flex;
  flex-direction: column;
  gap: 7px;
  margin: 10px 0 0;
  padding-left: 18px;
  list-style: disc;
  font-size: 13px;
  line-height: 1.85;
  color: var(--ink-2);
}

.lt-list li::marker {
  color: var(--cinnabar);
}

.lt-list code,
.lt-note code,
.lt-empty code {
  padding: 1px 5px;
  border-radius: 5px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  color: var(--cinnabar-ink);
}

.lt-note {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-top: 12px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
  font-size: 12px;
  line-height: 1.75;
  color: #6d5225;
}

.lt-note svg {
  flex: none;
  margin-top: 2px;
  color: var(--gold-deep);
}

.lt-note code {
  border-color: rgba(176, 138, 79, 0.25);
  background: rgba(255, 253, 249, 0.7);
  color: #6d5225;
}

.lt-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-top: 12px;
}

.lt-mini {
  padding: 11px 13px;
  border: 1px solid var(--line-soft);
  border-radius: 10px;
  background: var(--surface);
}

.lt-mini__title {
  font-family: var(--font-serif);
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}

.lt-mini__text {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.75;
  color: var(--ink-3);
  overflow-wrap: anywhere;
}

.lt-mini__text code {
  color: var(--cinnabar-ink);
}

/* Tables */

.lt-table-wrap {
  margin-top: 12px;
  overflow-x: auto;
  border: 1px solid var(--line-soft);
  border-radius: 10px;
}

.lt-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 12.5px;
  line-height: 1.65;
}

.lt-table th {
  padding: 8px 11px;
  text-align: left;
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.06em;
  color: var(--ink-3);
  background: var(--surface-sunk);
  border-bottom: 1px solid var(--line-soft);
  white-space: nowrap;
}

.lt-table td {
  padding: 7px 11px;
  border-bottom: 1px solid var(--line-soft);
  color: var(--ink-2);
  vertical-align: top;
}

.lt-table tr:last-child td {
  border-bottom: 0;
}

.lt-table td:first-child code,
.lt-table td:nth-child(3) code {
  color: var(--cinnabar-ink);
  white-space: nowrap;
}

/* Cheat sheet */

.lt-search {
  position: relative;
  display: flex;
  align-items: center;
  margin-top: 4px;
}

.lt-search__icon {
  position: absolute;
  left: 11px;
  color: var(--ink-4);
  pointer-events: none;
}

.lt-search__input {
  width: 100%;
  height: 36px;
  padding: 0 36px 0 34px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface);
  font-size: 13px;
  color: var(--ink);
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.lt-search__input::placeholder {
  color: var(--ink-4);
}

.lt-search__input:focus {
  outline: none;
  border-color: rgba(185, 74, 47, 0.4);
  box-shadow: var(--shadow-focus);
}

.lt-search__input::-webkit-search-cancel-button {
  display: none;
}

.lt-search__clear {
  position: absolute;
  right: 6px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 7px;
  color: var(--ink-3);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.lt-search__clear:hover {
  background: var(--surface-sunk);
  color: var(--ink);
}

.lt-cheat-group {
  margin-top: 16px;
}

.lt-cheat-group__title {
  font-family: var(--font-sans);
  font-size: 11.5px;
  font-weight: 650;
  letter-spacing: 0.08em;
  color: var(--ink-3);
}

.lt-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 10px;
}

.lt-chip {
  padding: 3px 8px;
  border-radius: 7px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-size: 12px;
  color: var(--cinnabar-ink);
}

.lt-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin-top: 16px;
  padding: 22px 14px;
  border: 1px dashed var(--line-strong);
  border-radius: 10px;
  font-size: 12.5px;
  color: var(--ink-3);
  text-align: center;
}

.lt-empty svg {
  flex: none;
  color: var(--ink-4);
}

.lt-cta {
  display: flex;
  justify-content: flex-start;
  margin-top: 16px;
}

/* ------------------------------ Responsive ------------------------------ */

@media (max-width: 1024px) {
  .lt-page {
    padding: 24px 22px 58px;
  }

  .lt-layout {
    grid-template-columns: minmax(0, 1fr);
    gap: 16px;
  }

  .lt-toc {
    position: static;
    flex-direction: row;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    padding: 8px;
  }

  .lt-toc__label {
    padding: 0 6px 0 4px;
  }

  .lt-toc__link {
    padding: 4px 9px;
    background: var(--surface);
    border: 1px solid var(--line-soft);
  }
}

@media (max-width: 768px) {
  .lt-page {
    padding: 18px 14px 48px;
  }

  .lt-head {
    margin-bottom: 18px;
  }

  .lt-section {
    padding: 16px 15px;
    border-radius: 13px;
  }

  .lt-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .lt-code {
    font-size: 12px;
    padding: 12px 12px;
  }

  .lt-section__index {
    width: 26px;
    height: 26px;
    font-size: 10px;
  }

  .lt-section__title {
    font-size: 17px;
  }
}
</style>
