import { reactive } from 'vue'

export type ToastTone = 'success' | 'error' | 'info' | 'warning'

export interface ToastItem {
  id: number
  tone: ToastTone
  title: string
  message?: string
  duration: number
}

interface ToastState {
  items: ToastItem[]
}

const state = reactive<ToastState>({ items: [] })
let seq = 0
const timers = new Map<number, ReturnType<typeof setTimeout>>()

function dismiss(id: number): void {
  const index = state.items.findIndex((item) => item.id === id)
  if (index >= 0) state.items.splice(index, 1)
  const timer = timers.get(id)
  if (timer) {
    clearTimeout(timer)
    timers.delete(id)
  }
}

function push(tone: ToastTone, title: string, message?: string, duration = tone === 'error' ? 6000 : 3600): number {
  const id = ++seq
  const item: ToastItem = { id, tone, title, message, duration }
  state.items.push(item)
  // Keep at most 4 toasts visible; older ones make room.
  while (state.items.length > 4) {
    const oldest = state.items[0]
    if (!oldest) break
    dismiss(oldest.id)
  }
  if (duration > 0) {
    timers.set(
      id,
      setTimeout(() => dismiss(id), duration),
    )
  }
  return id
}

/**
 * Global toast singleton. Mounted once by `<ToastHost />` in app.vue.
 * Safe to call from anywhere (composables, error handlers);
 */
export function useToast() {
  return {
    items: state.items,
    dismiss,
    success(title: string, message?: string, duration?: number) {
      return push('success', title, message, duration)
    },
    error(title: string, message?: string, duration?: number) {
      return push('error', title, message, duration)
    },
    info(title: string, message?: string, duration?: number) {
      return push('info', title, message, duration)
    },
    warning(title: string, message?: string, duration?: number) {
      return push('warning', title, message, duration)
    },
    clear() {
      for (const item of [...state.items]) dismiss(item.id)
    },
  }
}
