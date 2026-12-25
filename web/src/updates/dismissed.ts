import { ref } from 'vue'

export type Component = 'panel' | 'traefik'

export const DISMISSED_KEY = 'hpm.updates.dismissed'

/**
 * The versions whose update notice was dismissed in this browser, so a notice
 * stays away until a newer version comes out. localStorage can throw (blocked
 * storage), in which case a dismissal lasts until the page is reloaded.
 */
function read(): Partial<Record<Component, string>> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(DISMISSED_KEY) ?? '{}')
    return v && typeof v === 'object' ? v : {}
  } catch {
    return {}
  }
}

export function useDismissedUpdates() {
  const dismissed = ref(read())
  function dismiss(component: Component, version: string) {
    dismissed.value = { ...dismissed.value, [component]: version }
    try {
      localStorage.setItem(DISMISSED_KEY, JSON.stringify(dismissed.value))
    } catch {
      // Not persisted; it still applies for this page view.
    }
  }
  return { dismissed, dismiss }
}
