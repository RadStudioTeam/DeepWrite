<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import { AlertCircle, Send, Square, X } from 'lucide-vue-next'
import type { ChatSendError } from '~/types/research'

const props = withDefaults(
  defineProps<{
    modelValue: string
    streaming?: boolean
    error?: ChatSendError | null
    disabled?: boolean
  }>(),
  { streaming: false, error: null, disabled: false },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'send'): void
  (e: 'stop'): void
  (e: 'dismiss-error'): void
}>()

const MAX_HEIGHT = 168
const MIN_HEIGHT = 48

const textarea = ref<HTMLTextAreaElement | null>(null)
const composing = ref(false)

function autoGrow(): void {
  const el = textarea.value
  if (!el) return
  el.style.height = 'auto'
  const next = Math.min(Math.max(el.scrollHeight, MIN_HEIGHT), MAX_HEIGHT)
  el.style.height = `${next}px`
}

function focus(): void {
  const el = textarea.value
  if (!el) return
  el.focus({ preventScroll: true })
  const end = el.value.length
  try {
    el.setSelectionRange(end, end)
  } catch {
    /* some input types do not support selection ranges */
  }
}

function onInput(event: Event): void {
  emit('update:modelValue', (event.target as HTMLTextAreaElement).value)
}

function onCompositionStart(): void {
  composing.value = true
}

function onCompositionEnd(): void {
  composing.value = false
  void nextTick(() => autoGrow())
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Enter' || event.shiftKey) return
  // Never send while an IME candidate window is open (Chinese input).
  if (event.isComposing || composing.value || event.keyCode === 229) return
  event.preventDefault()
  if (props.streaming || props.disabled) return
  submit()
}

function submit(): void {
  if (props.streaming || props.disabled) return
  if (!props.modelValue.trim()) {
    focus()
    return
  }
  emit('send')
}

watch(
  () => props.modelValue,
  async () => {
    await nextTick()
    autoGrow()
  },
)

onMounted(() => {
  autoGrow()
})

defineExpose({ focus, autoGrow })
</script>

<template>
  <footer class="composer">
    <div v-if="error" class="composer-error" role="alert">
      <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
      <div class="composer-error__body">
        <p>{{ error.message }}</p>
        <NuxtLink
          v-if="error.actionHref"
          :to="error.actionHref"
          class="composer-error__link"
        >
          {{ error.actionLabel || '查看详情' }}
        </NuxtLink>
      </div>
      <button
        type="button"
        class="composer-error__dismiss"
        aria-label="关闭错误提示"
        title="关闭"
        @click="emit('dismiss-error')"
      >
        <X :size="14" :stroke-width="1.9" />
      </button>
    </div>

    <div class="composer-box" :class="{ 'is-streaming': streaming, 'has-error': Boolean(error) }">
      <label class="sr-only" for="research-input">输入研究问题</label>
      <textarea
        id="research-input"
        ref="textarea"
        class="composer-input"
        name="research-message"
        rows="1"
        :value="modelValue"
        :disabled="disabled"
        placeholder="输入研究问题，或粘贴一段需要梳理的文献观点…"
        aria-describedby="research-input-hint"
        @input="onInput"
        @keydown="onKeydown"
        @compositionstart="onCompositionStart"
        @compositionend="onCompositionEnd"
      />
      <div class="composer-bar">
        <p id="research-input-hint" class="composer-hint">
          <kbd>Enter</kbd> 发送
          <span class="composer-hint__dot" aria-hidden="true">·</span>
          <kbd>Shift</kbd> + <kbd>Enter</kbd> 换行
        </p>
        <div class="composer-actions">
          <button
            v-if="streaming"
            type="button"
            class="btn btn-outline btn-sm composer-stop"
            aria-label="停止生成"
            @click="emit('stop')"
          >
            <Square :size="11" :stroke-width="0" fill="currentColor" aria-hidden="true" />
            停止生成
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm composer-send"
            :disabled="streaming || disabled || !modelValue.trim()"
            aria-label="发送"
            @click="submit"
          >
            <Send :size="14" :stroke-width="1.9" aria-hidden="true" />
            发送
          </button>
        </div>
      </div>
    </div>

    <p class="composer-note">回答由 AI 生成，关键论断与引文请回到原文核对。</p>
  </footer>
</template>

<style scoped>
.composer {
  flex: none;
  padding: 12px 20px 12px;
  border-top: 1px solid var(--line);
  background: linear-gradient(180deg, rgba(251, 249, 244, 0.7) 0%, var(--surface) 40%);
}

.composer-error {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-bottom: 9px;
  padding: 9px 10px 9px 12px;
  border-radius: 11px;
  background: var(--danger-soft);
  border: 1px solid rgba(178, 63, 43, 0.2);
  color: #7e2c1e;
  font-size: 12.5px;
  line-height: 1.6;
}

.composer-error > svg {
  flex: none;
  margin-top: 3px;
}

.composer-error__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
}

.composer-error__link {
  font-size: 12px;
  font-weight: 600;
  color: #7e2c1e;
  text-decoration: underline;
  text-underline-offset: 2px;
}

.composer-error__dismiss {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  margin: -1px -2px 0 0;
  border-radius: 7px;
  color: #7e2c1e;
  opacity: 0.65;
}

.composer-error__dismiss:hover {
  opacity: 1;
  background: rgba(178, 63, 43, 0.1);
}

.composer-box {
  border: 1px solid var(--line-strong);
  border-radius: 15px;
  background: var(--surface-raised);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.03), 0 14px 30px -26px rgba(34, 32, 27, 0.45);
  transition: border-color 0.16s ease, box-shadow 0.16s ease;
}

.composer-box:focus-within {
  border-color: var(--cinnabar);
  box-shadow: 0 0 0 3px rgba(185, 74, 47, 0.12), 0 14px 30px -26px rgba(34, 32, 27, 0.45);
}

.composer-box.is-streaming {
  border-color: rgba(185, 74, 47, 0.35);
}

.composer-input {
  display: block;
  width: 100%;
  min-height: 48px;
  max-height: 168px;
  padding: 12px 14px 4px;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--ink);
  font-family: var(--font-sans);
  font-size: 14px;
  line-height: 1.7;
  resize: none;
  overflow-y: auto;
  scrollbar-width: thin;
}

.composer-input::placeholder {
  color: var(--ink-4);
}

.composer-input:disabled {
  opacity: 0.65;
  cursor: not-allowed;
}

.composer-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 4px 9px 8px 14px;
}

.composer-hint {
  font-size: 10.5px;
  color: var(--ink-4);
  line-height: 1.5;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.composer-hint kbd {
  display: inline-block;
  padding: 1px 4px;
  border-radius: 4px;
  border: 1px solid var(--line);
  background: var(--surface-sunk);
  font-family: var(--font-mono);
  font-size: 9.5px;
  color: var(--ink-3);
  line-height: 1.35;
}

.composer-hint__dot {
  margin: 0 4px;
  color: var(--ink-5);
}

.composer-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}

.composer-send {
  height: 32px;
  padding: 0 13px;
  border-radius: 9px;
}

.composer-send:disabled {
  opacity: 0.45;
}

.composer-stop {
  height: 32px;
  padding: 0 11px;
  border-radius: 9px;
  font-size: 12px;
  color: var(--cinnabar-ink);
  border-color: rgba(185, 74, 47, 0.35);
  background: var(--surface-raised);
}

.composer-stop:hover {
  background: var(--cinnabar-soft);
  border-color: var(--cinnabar);
}

.composer-note {
  margin-top: 7px;
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--ink-4);
  text-align: center;
}

@media (max-width: 640px) {
  .composer {
    padding: 10px 12px 9px;
  }

  .composer-hint {
    display: none;
  }

  .composer-bar {
    justify-content: flex-end;
    padding: 4px 8px 8px;
  }

  .composer-actions {
    width: 100%;
    justify-content: flex-end;
  }

  .composer-note {
    margin-top: 5px;
  }
}
</style>
