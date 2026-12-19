<script setup lang="ts">
import {
  Bold,
  Code,
  Eye,
  EyeOff,
  Italic,
  List,
  ListOrdered,
  Quote,
  Redo2,
  SquareCode,
  Undo2,
  WandSparkles,
} from 'lucide-vue-next'
import type { EditorToolbarCommand, EditorToolbarState } from '~/types/editor'

const props = withDefaults(
  defineProps<{
    state: EditorToolbarState
    canUndo?: boolean
    canRedo?: boolean
    disabled?: boolean
  }>(),
  { canUndo: true, canRedo: true, disabled: false },
)

const emit = defineEmits<{ (e: 'command', command: EditorToolbarCommand): void }>()

function run(command: EditorToolbarCommand): void {
  if (props.disabled) return
  emit('command', command)
}
</script>

<template>
  <div class="ed-toolbar" role="toolbar" aria-label="LaTeX 编辑工具栏" @mousedown.prevent>
    <div class="ed-toolbar__group" role="group" aria-label="历史">
      <button
        type="button"
        class="ed-tool"
        :disabled="disabled || !canUndo"
        aria-label="撤销"
        title="撤销 (Ctrl+Z)"
        @mousedown.prevent
        @click="run('undo')"
      >
        <Undo2 :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="ed-tool"
        :disabled="disabled || !canRedo"
        aria-label="重做"
        title="重做 (Ctrl+Shift+Z)"
        @mousedown.prevent
        @click="run('redo')"
      >
        <Redo2 :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>

    <span class="ed-toolbar__sep" aria-hidden="true" />

    <div class="ed-toolbar__group" role="group" aria-label="格式化">
      <button
        type="button"
        class="ed-tool"
        :disabled="disabled"
        aria-label="格式化文档"
        title="格式化 LaTeX 源码：整理缩进与空行 (Shift+Alt+F)"
        @mousedown.prevent
        @click="run('format')"
      >
        <WandSparkles :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>

    <span class="ed-toolbar__sep" aria-hidden="true" />

    <div class="ed-toolbar__group" role="group" aria-label="章节与块">
      <button
        type="button"
        class="ed-tool ed-tool--tex"
        :class="{ 'is-active': state.block === 'h1' }"
        :aria-pressed="state.block === 'h1'"
        :disabled="disabled"
        aria-label="一级标题 (\section)"
        title="一级标题 \section{...}"
        @mousedown.prevent
        @click="run('h1')"
      >
        <span class="ed-tool__text">\section</span>
      </button>
      <button
        type="button"
        class="ed-tool ed-tool--tex"
        :class="{ 'is-active': state.block === 'h2' }"
        :aria-pressed="state.block === 'h2'"
        :disabled="disabled"
        aria-label="二级标题 (\subsection)"
        title="二级标题 \subsection{...}"
        @mousedown.prevent
        @click="run('h2')"
      >
        <span class="ed-tool__text">\subsection</span>
      </button>
      <button
        type="button"
        class="ed-tool ed-tool--tex"
        :class="{ 'is-active': state.block === 'h3' }"
        :aria-pressed="state.block === 'h3'"
        :disabled="disabled"
        aria-label="三级标题 (\subsubsection)"
        title="三级标题 \subsubsection{...}"
        @mousedown.prevent
        @click="run('h3')"
      >
        <span class="ed-tool__text">\subsubsection</span>
      </button>
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.block === 'quote' }"
        :aria-pressed="state.block === 'quote'"
        :disabled="disabled"
        aria-label="引用块"
        title="引用块 \begin{quote}"
        @mousedown.prevent
        @click="run('quote')"
      >
        <Quote :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.block === 'code' }"
        :aria-pressed="state.block === 'code'"
        :disabled="disabled"
        aria-label="代码块"
        title="代码块 \begin{verbatim}"
        @mousedown.prevent
        @click="run('code-block')"
      >
        <SquareCode :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>

    <span class="ed-toolbar__sep" aria-hidden="true" />

    <div class="ed-toolbar__group" role="group" aria-label="文字样式">
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.bold }"
        :aria-pressed="state.bold"
        :disabled="disabled"
        aria-label="加粗"
        title="加粗 \textbf{...} (Ctrl+B)"
        @mousedown.prevent
        @click="run('bold')"
      >
        <Bold :size="16" :stroke-width="1.9" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.italic }"
        :aria-pressed="state.italic"
        :disabled="disabled"
        aria-label="斜体"
        title="斜体 \textit{...} (Ctrl+I)"
        @mousedown.prevent
        @click="run('italic')"
      >
        <Italic :size="16" :stroke-width="1.9" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.code }"
        :aria-pressed="state.code"
        :disabled="disabled"
        aria-label="行内代码"
        title="行内代码 \texttt{...} (Ctrl+E)"
        @mousedown.prevent
        @click="run('code')"
      >
        <Code :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>

    <span class="ed-toolbar__sep" aria-hidden="true" />

    <div class="ed-toolbar__group" role="group" aria-label="列表">
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.list === 'bullet' }"
        :aria-pressed="state.list === 'bullet'"
        :disabled="disabled"
        aria-label="无序列表"
        title="无序列表 \begin{itemize}"
        @mousedown.prevent
        @click="run('bullet')"
      >
        <List :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="ed-tool"
        :class="{ 'is-active': state.list === 'ordered' }"
        :aria-pressed="state.list === 'ordered'"
        :disabled="disabled"
        aria-label="有序列表"
        title="有序列表 \begin{enumerate}"
        @mousedown.prevent
        @click="run('ordered')"
      >
        <ListOrdered :size="16" :stroke-width="1.8" aria-hidden="true" />
      </button>
    </div>

    <span class="ed-toolbar__sep" aria-hidden="true" />

    <div class="ed-toolbar__group" role="group" aria-label="数学公式">
      <button
        type="button"
        class="ed-tool ed-tool--tex"
        :class="{ 'is-active': state.math }"
        :aria-pressed="state.math"
        :disabled="disabled"
        aria-label="行内公式"
        title="行内公式 $...$ (Ctrl+/)"
        @mousedown.prevent
        @click="run('math-inline')"
      >
        <span class="ed-tool__text">$x$</span>
      </button>
      <button
        type="button"
        class="ed-tool ed-tool--tex"
        :disabled="disabled"
        aria-label="独立公式"
        title="独立公式 \[...\] (Ctrl+Shift+M)"
        @mousedown.prevent
        @click="run('math-block')"
      >
        <span class="ed-tool__text">\[...\]</span>
      </button>
    </div>

    <button
      type="button"
      class="ed-tool ed-tool--preview"
      :class="{ 'is-active': state.preview }"
      :aria-pressed="state.preview"
      :disabled="disabled"
      :aria-label="state.preview ? '隐藏实时预览' : '显示实时预览'"
      :title="state.preview ? '隐藏实时预览' : '显示实时预览'"
      @mousedown.prevent
      @click="run('toggle-preview')"
    >
      <EyeOff v-if="state.preview" :size="15" :stroke-width="1.8" aria-hidden="true" />
      <Eye v-else :size="15" :stroke-width="1.8" aria-hidden="true" />
      <span class="ed-tool__text">预览</span>
    </button>
  </div>
</template>

<style scoped>
.ed-toolbar {
  position: sticky;
  top: var(--topbar-h);
  z-index: 6;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--line);
  border-radius: 16px 16px 0 0;
  background: linear-gradient(180deg, rgba(253, 251, 247, 0.97) 0%, rgba(249, 246, 240, 0.97) 100%);
  backdrop-filter: blur(10px) saturate(1.05);
  -webkit-backdrop-filter: blur(10px) saturate(1.05);
}

.ed-toolbar__group {
  display: inline-flex;
  align-items: center;
  gap: 1px;
}

.ed-toolbar__sep {
  flex: none;
  width: 1px;
  height: 20px;
  margin: 0 5px;
  background: var(--line);
}

.ed-tool {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-width: 32px;
  height: 32px;
  padding: 0 7px;
  border-radius: 8px;
  color: var(--ink-2);
  font-family: var(--font-sans);
  font-size: 11.5px;
  font-weight: 650;
  letter-spacing: 0.02em;
  line-height: 1;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.ed-tool:hover:not(:disabled) {
  background: rgba(34, 32, 27, 0.055);
  color: var(--ink);
}

.ed-tool:active:not(:disabled) {
  background: rgba(34, 32, 27, 0.09);
}

.ed-tool.is-active {
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
}

.ed-tool:disabled {
  opacity: 0.36;
  cursor: not-allowed;
}

.ed-tool:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

.ed-tool__text {
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.01em;
}

.ed-tool--tex .ed-tool__text {
  font-family: var(--font-mono);
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: -0.01em;
}

.ed-tool--preview {
  margin-left: auto;
  padding: 0 9px;
}

.ed-tool--preview .ed-tool__text {
  font-family: var(--font-sans);
  font-size: 11.5px;
  letter-spacing: 0.02em;
}

@media (max-width: 768px) {
  .ed-toolbar {
    top: 58px;
    padding: 6px 8px;
    border-radius: 14px 14px 0 0;
  }

  .ed-toolbar__sep {
    margin: 0 3px;
  }

  .ed-tool {
    min-width: 30px;
    height: 30px;
    padding: 0 6px;
  }
}
</style>
