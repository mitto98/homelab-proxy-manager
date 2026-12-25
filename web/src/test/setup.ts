import { afterEach, beforeEach, vi } from 'vitest'
import { installMatchMedia } from './media'

// jsdom has no ResizeObserver; reka-ui's floating content (tooltips) observes
// its trigger's size to position itself. Nothing in a test needs real sizes.
if (!('ResizeObserver' in globalThis)) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
}

beforeEach(() => {
  installMatchMedia()
  localStorage.clear()
  document.documentElement.classList.remove('dark')
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
