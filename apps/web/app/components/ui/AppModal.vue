<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { X } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    open: boolean
    title?: string
    eyebrow?: string
    size?: 'sm' | 'md' | 'lg'
    /** Clicking the backdrop dismisses the dialog. */
    closeOnOverlay?: boolean
    /** Hide the top-right close button (e.g. blocking progress states). */
    hideClose?: boolean
  }>(),
  { title: '', eyebrow: '', size: 'md', closeOnOverlay: true, hideClose: false },
)

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'close'): void
}>()

const panel = ref<HTMLElement | null>(null)
const titleId = `dw-modal-title-${Math.random().toString(36).slice(2, 9)}`
let previouslyFocused: HTMLElement | null = null

function close(): void {
  emit('update:open', false)
  emit('close')
}

function onKeydown(event: KeyboardEvent): void {
  if (!props.open) return
  if (event.key === 'Escape') {
    event.stopPropagation()
    close()
    return
  }
  if (event.key !== 'Tab' || !panel.value) return
  // Minimal focus trap so keyboard users stay inside the dialog.
  const focusables = Array.from(
    panel.value.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), textarea:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  ).filter((el) => el.offsetParent !== null || el === document.activeElement)
  if (focusables.length === 0) {
    event.preventDefault()
    panel.value.focus()
    return
  }
  const first = focusables[0]!
  const last = focusables[focusables.length - 1]!
  const active = document.activeElement
  if (event.shiftKey) {
    if (active === first || active === panel.value) {
      event.preventDefault()
      last.focus()
    }
  } else if (active === last) {
    event.preventDefault()
    first.focus()
  }
}

function lockScroll(locked: boolean): void {
  if (typeof document === 'undefined') return
  document.body.style.overflow = locked ? 'hidden' : ''
}

watch(
  () => props.open,
  async (open) => {
    if (typeof document === 'undefined') return
    if (open) {
      previouslyFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null
      lockScroll(true)
      document.addEventListener('keydown', onKeydown, true)
      await nextTick()
      const target = panel.value?.querySelector<HTMLElement>('[data-autofocus]') ?? panel.value
      target?.focus({ preventScroll: true })
    } else {
      lockScroll(false)
      document.removeEventListener('keydown', onKeydown, true)
      previouslyFocused?.focus?.({ preventScroll: true })
      previouslyFocused = null
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (typeof document !== 'undefined') {
    document.removeEventListener('keydown', onKeydown, true)
    lockScroll(false)
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="open" class="modal-root" role="presentation">
        <div class="modal-backdrop" aria-hidden="true" @click="closeOnOverlay && close()" />
        <div
          ref="panel"
          class="modal-panel"
          :class="`modal-panel--${size}`"
          role="dialog"
          aria-modal="true"
          :aria-labelledby="title ? titleId : undefined"
          tabindex="-1"
        >
          <header v-if="title || eyebrow || !hideClose" class="modal-head">
            <div class="modal-head__text">
              <p v-if="eyebrow" class="eyebrow">{{ eyebrow }}</p>
              <h2 v-if="title" :id="titleId" class="modal-title">{{ title }}</h2>
            </div>
            <button
              v-if="!hideClose"
              type="button"
              class="modal-close"
              aria-label="关闭对话框"
              @click="close"
            >
              <X :size="17" :stroke-width="1.9" />
            </button>
          </header>
          <div class="modal-body">
            <slot />
          </div>
          <footer v-if="$slots.footer" class="modal-foot">
            <slot name="footer" />
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.modal-root {
  position: fixed;
  inset: 0;
  z-index: 150;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
}

.modal-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(23, 33, 28, 0.42);
  backdrop-filter: blur(2px);
}

.modal-panel {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
  width: 100%;
  max-height: calc(100vh - 48px);
  background: var(--surface-raised);
  border: 1px solid rgba(34, 32, 27, 0.14);
  border-radius: 18px;
  box-shadow: 0 32px 80px -28px rgba(23, 33, 28, 0.55), 0 2px 6px rgba(23, 33, 28, 0.1);
  overflow: hidden;
  outline: none;
}

.modal-panel--sm {
  max-width: 420px;
}

.modal-panel--md {
  max-width: 520px;
}

.modal-panel--lg {
  max-width: 680px;
}

.modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 22px 24px 0;
}

.modal-head__text {
  min-width: 0;
}

.modal-head .eyebrow {
  margin-bottom: 7px;
}

.modal-title {
  font-size: 20px;
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.35;
}

.modal-close {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  margin: -4px -6px 0 0;
  border-radius: 9px;
  color: var(--ink-3);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.modal-close:hover {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.modal-body {
  padding: 18px 24px 22px;
  overflow-y: auto;
  font-size: 13.5px;
  color: var(--ink-2);
  line-height: 1.65;
}

.modal-foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding: 14px 24px;
  border-top: 1px solid var(--line);
  background: var(--surface-sunk);
}

.modal-enter-active,
.modal-leave-active {
  transition: opacity 0.2s ease;
}

.modal-enter-active .modal-panel,
.modal-leave-active .modal-panel {
  transition: transform 0.22s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.2s ease;
}

.modal-enter-from,
.modal-leave-to {
  opacity: 0;
}

.modal-enter-from .modal-panel,
.modal-leave-to .modal-panel {
  opacity: 0;
  transform: translateY(10px) scale(0.98);
}

@media (max-width: 640px) {
  .modal-root {
    padding: 14px;
    align-items: flex-end;
  }

  .modal-panel {
    max-height: calc(100vh - 28px);
    border-radius: 18px;
  }

  .modal-head {
    padding: 18px 18px 0;
  }

  .modal-body {
    padding: 14px 18px 18px;
  }

  .modal-foot {
    padding: 12px 18px;
  }
}
</style>
