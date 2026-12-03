import { defineStore } from 'pinia'
import { ref } from 'vue'

/** Shown when a change made the server restart Traefik to apply TLS settings. */
export const TRAEFIK_RESTARTED_MESSAGE = 'Traefik restarted to apply TLS settings'

/**
 * The one page-level notice, shown by the app shell until the user dismisses it
 * or a later change replaces it. It stays until read on purpose (a Traefik
 * restart matters); short-lived feedback uses the toasts in `src/toasts.ts`.
 */
export const useNoticesStore = defineStore('notices', () => {
  const message = ref<string | null>(null)

  function show(text: string) {
    message.value = text
  }
  function dismiss() {
    message.value = null
  }
  /**
   * Call with the X-Traefik-Restarted answer of a successful mutation. A change
   * that did not restart Traefik clears an older notice, so what is on screen
   * is always about the latest change.
   */
  function traefikRestarted(restarted: boolean) {
    if (restarted) show(TRAEFIK_RESTARTED_MESSAGE)
    else dismiss()
  }

  return { message, show, dismiss, traefikRestarted }
})
