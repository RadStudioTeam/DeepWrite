<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { ComponentPublicInstance } from 'vue'

const props = withDefaults(
  defineProps<{
    modelValue: string
    disabled?: boolean
    invalid?: boolean
    /** Autofocus the first empty box when mounted. */
    autofocus?: boolean
  }>(),
  { disabled: false, invalid: false, autofocus: false },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'complete', value: string): void
}>()

const LENGTH = 6
const inputEls: HTMLInputElement[] = []
const root = ref<HTMLElement | null>(null)

const digits = computed<string[]>(() => {
  const clean = props.modelValue.replace(/\D/g, '').slice(0, LENGTH)
  return Array.from({ length: LENGTH }, (_, index) => clean[index] ?? '')
})

function setInputEl(el: Element | ComponentPublicInstance | null, index: number): void {
  if (el instanceof HTMLInputElement) inputEls[index] = el
}

function focusBox(index: number): void {
  const bounded = Math.max(0, Math.min(LENGTH - 1, index))
  void nextTick(() => inputEls[bounded]?.focus())
}

function applyCode(nextRaw: string, focusIndex?: number): void {
  const next = nextRaw.replace(/\D/g, '').slice(0, LENGTH)
  emit('update:modelValue', next)
  if (next.length === LENGTH) emit('complete', next)
  if (focusIndex !== undefined) focusBox(focusIndex)
}

function onFocus(index: number): void {
  const current = props.modelValue.replace(/\D/g, '')
  // Clicking an empty box beyond the current code jumps to the first empty slot
  // so the code always stays contiguous.
  if (index > current.length) focusBox(current.length)
}

function onInput(index: number, event: Event): void {
  if (props.disabled) return
  const el = event.target as HTMLInputElement
  const before = props.modelValue.replace(/\D/g, '').slice(0, LENGTH)
  const raw = el.value.replace(/\D/g, '')

  if (!raw) {
    // Deletion: rewind the code to just before this box.
    const next = before.slice(0, index)
    el.value = next[index] ?? ''
    applyCode(next, Math.max(0, next.length - 1))
    return
  }

  if (raw.length > 1) {
    // Autofill / IME / paste-like input: distribute from this box.
    const next = (index >= before.length ? before : before.slice(0, index)) + raw
    const clean = next.slice(0, LENGTH)
    el.value = clean[index] ?? ''
    applyCode(clean, Math.min(clean.length, LENGTH - 1))
    return
  }

  const digit = raw.slice(-1)
  let next: string
  if (index >= before.length) {
    next = (before + digit).slice(0, LENGTH)
  } else {
    next = (before.slice(0, index) + digit + before.slice(index + 1)).slice(0, LENGTH)
  }
  el.value = next[index] ?? ''
  applyCode(next, Math.min(next.length, LENGTH - 1))
}

function onKeydown(index: number, event: KeyboardEvent): void {
  if (props.disabled) return
  const before = props.modelValue.replace(/\D/g, '')
  if (event.key === 'Backspace') {
    if (before.length === 0) return
    if (index >= before.length && before.length > 0) {
      event.preventDefault()
      const next = before.slice(0, -1)
      const el = inputEls[index]
      if (el) el.value = ''
      applyCode(next, next.length)
    }
    return
  }
  if (event.key === 'ArrowLeft') {
    event.preventDefault()
    focusBox(index - 1)
  } else if (event.key === 'ArrowRight') {
    event.preventDefault()
    focusBox(index + 1)
  } else if (event.key === 'Home') {
    event.preventDefault()
    focusBox(0)
  } else if (event.key === 'End') {
    event.preventDefault()
    focusBox(Math.max(0, before.length - 1))
  }
}

function onPaste(event: ClipboardEvent): void {
  if (props.disabled) return
  event.preventDefault()
  const text = event.clipboardData?.getData('text') ?? ''
  const pasted = text.replace(/\D/g, '').slice(0, LENGTH)
  if (!pasted) return
  applyCode(pasted, Math.min(pasted.length, LENGTH - 1))
}

function focus(): void {
  const current = props.modelValue.replace(/\D/g, '')
  focusBox(Math.min(current.length, LENGTH - 1))
}

function selectAll(): void {
  focusBox(0)
  void nextTick(() => inputEls[0]?.select())
}

defineExpose({ focus, selectAll })

if (props.autofocus) {
  // Component is client-rendered only; focus after mount when requested.
  void nextTick(() => focus())
}
</script>

<template>
  <div
    ref="root"
    class="otp"
    :class="{ 'is-invalid': invalid, 'is-disabled': disabled }"
    role="group"
    aria-label="6 位数字验证码"
  >
    <input
      v-for="(digit, index) in digits"
      :key="index"
      :ref="(el) => setInputEl(el, index)"
      class="otp__box"
      type="text"
      inputmode="numeric"
      pattern="[0-9]*"
      maxlength="1"
      autocomplete="one-time-code"
      autocapitalize="off"
      spellcheck="false"
      :aria-label="`验证码第 ${index + 1} 位`"
      :aria-invalid="invalid ? 'true' : undefined"
      :value="digit"
      :disabled="disabled"
      @input="onInput(index, $event)"
      @keydown="onKeydown(index, $event)"
      @paste="onPaste"
      @focus="onFocus(index)"
    />
  </div>
</template>

<style scoped>
.otp {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: 9px;
  width: 100%;
}

.otp__box {
  width: 100%;
  height: 56px;
  padding: 0;
  text-align: center;
  font-family: var(--font-serif);
  font-size: 24px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--ink);
  background: var(--surface-raised);
  border: 1px solid var(--line-strong);
  border-radius: 12px;
  transition: border-color 0.16s ease, box-shadow 0.16s ease, background-color 0.16s ease, transform 0.12s ease;
  caret-color: var(--cinnabar);
}

.otp__box:hover:not(:disabled) {
  border-color: rgba(34, 32, 27, 0.32);
}

.otp__box:focus {
  outline: none;
  border-color: var(--cinnabar);
  box-shadow: var(--shadow-focus);
  background: #fffefb;
  transform: translateY(-1px);
}

.otp__box:not(:placeholder-shown) {
  border-color: rgba(34, 32, 27, 0.28);
}

.otp__box:disabled {
  background: var(--paper-2);
  color: var(--ink-3);
}

.otp.is-invalid .otp__box {
  border-color: rgba(178, 63, 43, 0.55);
  background: #fefaf8;
}

.otp.is-invalid .otp__box:focus {
  border-color: var(--danger);
  box-shadow: 0 0 0 3px rgba(178, 63, 43, 0.16);
}

@media (max-width: 380px) {
  .otp {
    gap: 6px;
  }

  .otp__box {
    height: 50px;
    font-size: 21px;
    border-radius: 10px;
  }
}
</style>
