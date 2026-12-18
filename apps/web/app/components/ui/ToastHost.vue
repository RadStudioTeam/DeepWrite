<script setup lang="ts">
import type { Component } from 'vue'
import { CheckCircle2, Info, TriangleAlert, X, XCircle } from 'lucide-vue-next'
import type { ToastTone } from '~/composables/useToast'

const toast = useToast()

const icons: Record<ToastTone, Component> = {
  success: CheckCircle2,
  error: XCircle,
  warning: TriangleAlert,
  info: Info,
}

const labels: Record<ToastTone, string> = {
  success: '成功',
  error: '错误',
  warning: '提醒',
  info: '提示',
}
</script>

<template>
  <Teleport to="body">
    <div class="toast-host" aria-live="polite" aria-atomic="false">
      <TransitionGroup name="toast">
        <div
          v-for="item in toast.items"
          :key="item.id"
          class="toast"
          :class="`toast--${item.tone}`"
          role="status"
          :aria-label="`${labels[item.tone]}：${item.title}`"
        >
          <span class="toast__icon" aria-hidden="true">
            <component :is="icons[item.tone]" :size="17" :stroke-width="1.9" />
          </span>
          <div class="toast__body">
            <p class="toast__title">{{ item.title }}</p>
            <p v-if="item.message" class="toast__message">{{ item.message }}</p>
          </div>
          <button
            type="button"
            class="toast__close"
            aria-label="关闭提示"
            @click="toast.dismiss(item.id)"
          >
            <X :size="14" :stroke-width="2" />
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>

<style scoped>
.toast-host {
  position: fixed;
  /* Sit just below the sticky context bar so toasts never cover navigation actions. */
  top: calc(var(--topbar-h) + 12px);
  right: 22px;
  z-index: 200;
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: min(360px, calc(100vw - 28px));
  pointer-events: none;
}

.toast {
  pointer-events: auto;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 12px 12px 13px;
  background: var(--surface-raised);
  border: 1px solid var(--line);
  border-left: 3px solid var(--ink-4);
  border-radius: 12px;
  box-shadow: var(--shadow-pop);
}

.toast--success {
  border-left-color: var(--ok);
}

.toast--error {
  border-left-color: var(--danger);
}

.toast--warning {
  border-left-color: var(--warn);
}

.toast--info {
  border-left-color: var(--gold);
}

.toast__icon {
  flex: none;
  margin-top: 1px;
  color: var(--ink-3);
}

.toast--success .toast__icon {
  color: var(--ok);
}

.toast--error .toast__icon {
  color: var(--danger);
}

.toast--warning .toast__icon {
  color: var(--warn);
}

.toast--info .toast__icon {
  color: var(--gold-deep);
}

.toast__body {
  flex: 1;
  min-width: 0;
}

.toast__title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink);
  line-height: 1.45;
}

.toast__message {
  margin-top: 2px;
  font-size: 12.5px;
  color: var(--ink-3);
  line-height: 1.55;
  word-break: break-word;
}

.toast__close {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border-radius: 7px;
  color: var(--ink-4);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.toast__close:hover {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.toast-enter-active,
.toast-leave-active {
  transition: opacity 0.22s ease, transform 0.22s cubic-bezier(0.22, 1, 0.36, 1);
}

.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translateY(-8px) scale(0.98);
}

.toast-move {
  transition: transform 0.22s ease;
}

@media (max-width: 768px) {
  /* On phones toasts rise from the bottom so they never cover the topbar, drawer nav, or greeting. */
  .toast-host {
    top: auto;
    bottom: 16px;
    right: 12px;
    left: 12px;
    width: auto;
    flex-direction: column-reverse;
  }

  .toast-enter-from,
  .toast-leave-to {
    transform: translateY(10px) scale(0.98);
  }
}
</style>
