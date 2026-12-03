import { storeToRefs } from 'pinia'
import { useAuthStore } from '@/stores/auth'

/**
 * The one switch for write controls. A component that adds, saves or deletes
 * hides those controls when `canWrite` is false and wraps its fields in
 * `ReadOnlyFieldset`, so a viewer can read everything and change nothing. The
 * server enforces the role anyway (a forced write is a 403); this only keeps
 * the UI honest.
 */
export function useCanWrite() {
  return storeToRefs(useAuthStore()).canWrite
}
