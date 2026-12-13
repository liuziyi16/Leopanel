import { ref } from 'vue'

export interface Toast {
  id: number
  type: 'success' | 'error' | 'info'
  text: string
}

export const toasts = ref<Toast[]>([])
let seq = 0

function push(type: Toast['type'], text: string) {
  const id = ++seq
  toasts.value.push({ id, type, text })
  window.setTimeout(() => {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }, 3600)
}

export const toast = {
  success: (text: string) => push('success', text),
  error: (text: string) => push('error', text),
  info: (text: string) => push('info', text),
}

/** 把未知异常转成可读文案 */
export function errorText(e: unknown): string {
  if (e instanceof Error) return e.message
  return String(e)
}
