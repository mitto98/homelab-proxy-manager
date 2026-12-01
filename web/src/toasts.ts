import { ref } from 'vue'
import { ApiError } from '@/api/client'

export type ToastKind = 'error' | 'success' | 'info'

export interface Toast {
  id: number
  kind: ToastKind
  text: string
}

// Not a Pinia store: Pinia holds only the signed-in user and preferences, and a
// plain module can be called from anywhere (the query client's error hook, a
// form) without an active app.
export const toasts = ref<Toast[]>([])

let nextId = 1
const timers = new Map<number, ReturnType<typeof setTimeout>>()

/** How long a toast stays; errors stay longer so they can be read. */
const lifetimeMs: Record<ToastKind, number> = { success: 4000, info: 5000, error: 8000 }

export function dismissToast(id: number) {
  clearTimeout(timers.get(id))
  timers.delete(id)
  toasts.value = toasts.value.filter((t) => t.id !== id)
}

/** Shows a toast. The same text shown twice (a retry that fails again) is not stacked. */
export function pushToast(kind: ToastKind, text: string) {
  const same = toasts.value.find((t) => t.kind === kind && t.text === text)
  if (same) dismissToast(same.id)
  const id = nextId++
  toasts.value = [...toasts.value, { id, kind, text }].slice(-4)
  timers.set(
    id,
    setTimeout(() => dismissToast(id), lifetimeMs[kind]),
  )
}

export function clearToasts() {
  for (const id of [...timers.keys()]) dismissToast(id)
  toasts.value = []
}

export const NETWORK_ERROR_MESSAGE =
  'Could not reach the server. Check your connection and try again.'

/**
 * For a failed save or delete: when the request never got an answer (status 0),
 * tell the user with a toast and return true. The form stays open with its
 * input, so there is nothing to show inside it. Any other error returns false
 * and is the form's to show.
 */
export function notifyNetworkError(e: unknown): boolean {
  if (e instanceof ApiError && e.status === 0) {
    pushToast('error', NETWORK_ERROR_MESSAGE)
    return true
  }
  return false
}
