<script setup lang="ts">
/**
 * Live LaTeX preview pane.
 *
 * Renders the editor source with the pure renderer in `~/utils/latex` and
 * KaTeX (lazy-loaded, `trust: false`). All user text is HTML-escaped by the
 * renderer before it reaches `v-html`; KaTeX outputs trusted markup only.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { KatexLike } from '~/utils/latex'
import { renderLatexPreview } from '~/utils/latex'
import type { CitationStyle, Reference } from '~/types/reference'

const props = withDefaults(
  defineProps<{
    source: string
    references?: Reference[]
    citationStyle?: CitationStyle
  }>(),
  {
    references: () => [],
    citationStyle: 'gb7714',
  },
)

const DEBOUNCE_MS = 180

// If KaTeX fails to load, renderLatexPreview catches the thrown error and
// falls back to the escaped formula source.
const fallbackKatex: KatexLike = {
  renderToString() {
    throw new Error('公式渲染器未加载')
  },
}

const katex = ref<KatexLike | null>(null)
const katexFailed = ref(false)
const debouncedSource = ref(props.source)

let timer: ReturnType<typeof setTimeout> | null = null
watch(
  () => props.source,
  (value) => {
    if (timer) clearTimeout(timer)
    timer = setTimeout(() => {
      timer = null
      debouncedSource.value = value
    }, DEBOUNCE_MS)
  },
)
onBeforeUnmount(() => {
  if (timer) clearTimeout(timer)
})

onMounted(() => {
  import('katex')
    .then((mod) => {
      const candidate = (mod as { default?: unknown }).default ?? mod
      katex.value = candidate as KatexLike
    })
    .catch(() => {
      katexFailed.value = true
      katex.value = fallbackKatex
    })
})

const rendered = computed(() => {
  if (!debouncedSource.value.trim()) return { html: '', warnings: [] as string[] }
  if (!katex.value) return { html: '', warnings: [] as string[] }
  return renderLatexPreview(debouncedSource.value, katex.value, {
    references: props.references,
    citationStyle: props.citationStyle,
  })
})

const isEmpty = computed(() => !debouncedSource.value.trim())
const loading = computed(() => !isEmpty.value && katex.value === null)
const hasMathWarning = computed(() => rendered.value.warnings.length > 0)
</script>

<template>
  <div class="latex-preview">
    <div v-if="isEmpty" class="lp-empty">
      <p class="lp-empty__title">实时预览</p>
      <p class="lp-empty__hint">在编辑区用 LaTeX 写作，章节、列表、公式与引用会在这里实时排版。</p>
    </div>
    <div v-else-if="loading" class="lp-loading" aria-hidden="true">
      <span class="lp-loading__line lp-loading__line--lg" />
      <span class="lp-loading__line" />
      <span class="lp-loading__line" />
      <span class="lp-loading__line lp-loading__line--sm" />
    </div>
    <template v-else>
      <!-- Safe: renderLatexPreview escapes all source text and KaTeX runs with trust:false. -->
      <div class="lp-content" v-html="rendered.html" />
      <p v-if="hasMathWarning" class="lp-warning">部分公式无法渲染，已按 LaTeX 原文显示。</p>
      <p v-if="katexFailed" class="lp-warning">公式渲染器加载失败，公式以源码显示。</p>
    </template>
  </div>
</template>

<style scoped>
.latex-preview {
  min-height: 100%;
}

.lp-empty,
.lp-loading {
  padding: 34px 28px;
}

.lp-empty__title {
  font-family: var(--font-serif);
  font-size: 17px;
  font-weight: 600;
  color: var(--ink-2);
  letter-spacing: 0.04em;
}

.lp-empty__hint {
  margin-top: 8px;
  max-width: 30em;
  font-size: 12.5px;
  line-height: 1.8;
  color: var(--ink-4);
}

.lp-loading {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lp-loading__line {
  display: block;
  height: 10px;
  border-radius: 5px;
  background: linear-gradient(90deg, var(--paper-2) 0%, var(--surface-sunk) 50%, var(--paper-2) 100%);
  opacity: 0.7;
}

.lp-loading__line--lg {
  width: 52%;
  height: 18px;
  opacity: 0.55;
}

.lp-loading__line--sm {
  width: 36%;
}

.lp-content {
  padding: 30px 30px 72px;
  font-family: var(--font-serif);
  font-size: 15.5px;
  line-height: 1.9;
  letter-spacing: 0.012em;
  color: var(--ink);
  word-break: break-word;
  overflow-wrap: anywhere;
}

.lp-content :deep(> :first-child) {
  margin-top: 0;
}

.lp-content :deep(.lp-titleblock) {
  margin-bottom: 1.6em;
  padding-bottom: 1.1em;
  border-bottom: 1px solid var(--line-soft);
  text-align: center;
}

.lp-content :deep(.lp-doc-title) {
  margin: 0;
  font-size: 24px;
  font-weight: 650;
  line-height: 1.4;
  letter-spacing: 0.03em;
}

.lp-content :deep(.lp-doc-author),
.lp-content :deep(.lp-doc-date) {
  margin: 0.5em 0 0;
  font-size: 13px;
  color: var(--ink-3);
}

.lp-content :deep(h1),
.lp-content :deep(h2),
.lp-content :deep(h3),
.lp-content :deep(h4),
.lp-content :deep(h5) {
  font-family: var(--font-serif);
  font-weight: 650;
  color: var(--ink);
  letter-spacing: 0.025em;
  text-wrap: balance;
}

.lp-content :deep(.lp-chapter),
.lp-content :deep(.lp-section) {
  margin: 1.35em 0 0.6em;
  font-size: 22px;
  line-height: 1.4;
}

.lp-content :deep(.lp-subsection) {
  margin: 1.25em 0 0.5em;
  font-size: 18px;
  line-height: 1.45;
}

.lp-content :deep(.lp-subsubsection) {
  margin: 1.15em 0 0.45em;
  font-size: 16px;
  line-height: 1.5;
}

.lp-content :deep(.lp-paragraph),
.lp-content :deep(.lp-subparagraph) {
  margin: 1em 0 0.4em;
  font-size: 15px;
  color: var(--ink-2);
}

.lp-content :deep(p) {
  margin: 0 0 0.95em;
}

.lp-content :deep(a) {
  color: var(--cinnabar-ink);
  text-decoration: underline;
  text-decoration-color: rgba(185, 74, 47, 0.35);
  text-underline-offset: 3px;
}

.lp-content :deep(a:hover) {
  text-decoration-color: var(--cinnabar);
}

.lp-content :deep(strong) {
  font-weight: 700;
  color: var(--ink);
}

.lp-content :deep(em) {
  font-style: italic;
}

.lp-content :deep(.lp-inline-code) {
  padding: 1px 5px;
  border-radius: 5px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 0.86em;
  color: var(--cinnabar-ink);
  letter-spacing: 0;
}

.lp-content :deep(.lp-list) {
  margin: 0 0 0.95em;
  padding-left: 1.55em;
}

.lp-content :deep(ul.lp-list) {
  list-style: disc;
}

.lp-content :deep(ol.lp-list) {
  list-style: decimal;
}

.lp-content :deep(.lp-list li) {
  margin: 0.22em 0;
  padding-left: 0.15em;
}

.lp-content :deep(.lp-list li::marker) {
  color: var(--cinnabar);
  font-family: var(--font-sans);
  font-size: 0.85em;
}

.lp-content :deep(.lp-list li > p) {
  margin: 0 0 0.4em;
}

.lp-content :deep(.lp-quote) {
  margin: 1.1em 0;
  padding: 2px 0 2px 18px;
  border-left: 3px solid var(--cinnabar);
  color: var(--ink-2);
  background: linear-gradient(90deg, rgba(185, 74, 47, 0.05) 0%, rgba(185, 74, 47, 0) 72%);
  border-radius: 0 8px 8px 0;
}

.lp-content :deep(.lp-quote p:last-child) {
  margin-bottom: 0;
}

.lp-content :deep(.lp-abstract) {
  margin: 0 0 1.2em;
  padding: 14px 18px;
  border: 1px solid var(--line-soft);
  border-radius: 10px;
  background: var(--surface-sunk);
  font-size: 14px;
}

.lp-content :deep(.lp-abstract__label) {
  margin: 0 0 0.4em;
  font-family: var(--font-sans);
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.14em;
  color: var(--cinnabar-ink);
}

.lp-content :deep(.lp-abstract p:last-child) {
  margin-bottom: 0;
}

.lp-content :deep(.lp-verbatim) {
  margin: 1.05em 0;
  padding: 12px 15px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 12.5px;
  line-height: 1.75;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-x: auto;
  tab-size: 2;
  letter-spacing: 0;
}

.lp-content :deep(.lp-verbatim code) {
  font-family: inherit;
}

.lp-content :deep(.lp-table-wrap) {
  margin: 1.05em 0;
  overflow-x: auto;
}

.lp-content :deep(.lp-table) {
  width: 100%;
  border-collapse: collapse;
  font-size: 13.5px;
  line-height: 1.7;
}

.lp-content :deep(.lp-table td) {
  padding: 6px 10px;
  border-bottom: 1px solid var(--line-soft);
  vertical-align: top;
}

.lp-content :deep(.lp-table tr:first-child td) {
  border-top: 1px solid var(--line);
  font-weight: 600;
  color: var(--ink);
}

.lp-content :deep(.lp-table tr:last-child td) {
  border-bottom: 1px solid var(--line);
}

.lp-content :deep(.lp-caption) {
  display: block;
  margin-top: 0.4em;
  font-size: 12.5px;
  color: var(--ink-3);
  text-align: center;
}

.lp-content :deep(.lp-cite),
.lp-content :deep(.lp-ref) {
  color: var(--cinnabar-ink);
  font-size: 0.92em;
}

.lp-content :deep(.lp-bibliography) {
  margin-top: 2rem;
  padding-top: 1.1rem;
  border-top: 1px solid var(--line);
}

.lp-content :deep(.lp-bibliography__title) {
  margin: 0 0 0.7rem;
  font-family: var(--font-serif);
  font-size: 1.05rem;
  font-weight: 650;
  letter-spacing: 0.04em;
  color: var(--ink);
}

.lp-content :deep(.lp-bibliography__list) {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 0.55rem;
}

.lp-content :deep(.lp-bib__item) {
  display: flex;
  gap: 0.45em;
  font-size: 0.9em;
  line-height: 1.7;
  color: var(--ink-2);
  padding-left: 1.8em;
  text-indent: -1.8em;
}

.lp-content :deep(.lp-bib__num) {
  flex: none;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.lp-content :deep(.lp-footnote) {
  font-size: 0.82em;
  color: var(--ink-3);
}

.lp-content :deep(.lp-img-placeholder) {
  display: inline-block;
  padding: 2px 8px;
  border: 1px dashed var(--line-strong);
  border-radius: 6px;
  background: var(--surface-sunk);
  font-family: var(--font-sans);
  font-size: 12px;
  color: var(--ink-3);
}

.lp-content :deep(.lp-math-block) {
  margin: 1.05em 0;
  overflow-x: auto;
  overflow-y: hidden;
}

.lp-content :deep(.lp-math-block .katex-display) {
  margin: 0.4em 0;
}

.lp-content :deep(.katex) {
  font-size: 1.06em;
}

.lp-content :deep(.lp-math-inline-block) {
  display: block;
  overflow-x: auto;
  margin: 0.6em 0;
}

.lp-content :deep(.lp-math-error) {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--danger-soft);
  color: var(--danger);
  font-family: var(--font-mono);
  font-size: 0.86em;
  white-space: pre-wrap;
}

.lp-content :deep(.lp-textcolor) {
  color: var(--cinnabar-ink);
}

.lp-content :deep(.lp-env-generic),
.lp-content :deep(.lp-env-center) {
  margin: 0.6em 0;
}

.lp-warning {
  margin: 0 30px 28px;
  padding: 7px 11px;
  border-radius: 8px;
  background: var(--warn-soft);
  color: #714b15;
  font-family: var(--font-sans);
  font-size: 11.5px;
  line-height: 1.6;
}

@media (max-width: 1100px) {
  .lp-content {
    padding: 24px 22px 48px;
  }

  .lp-warning {
    margin: 0 22px 20px;
  }
}

@media (max-width: 768px) {
  .lp-content {
    padding: 20px 16px 36px;
    font-size: 15px;
  }

  .lp-content :deep(.lp-section),
  .lp-content :deep(.lp-chapter) {
    font-size: 19px;
  }

  .lp-content :deep(.lp-subsection) {
    font-size: 16.5px;
  }
}
</style>
