import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import type { User } from '@/api/client'

/** The signed-in user. Server data other than this lives in TanStack Query. */
export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  // False until the first GET /auth/me has answered, so the router guard knows
  // whether "no user" means "signed out" or "not asked yet".
  const loaded = ref(false)

  const isAdmin = computed(() => user.value?.role === 'admin')
  // Fail closed: nobody signed in, or a role this build does not know, writes
  // nothing. Only the UI follows this; the server enforces the role itself.
  const canWrite = isAdmin

  function setUser(u: User | null) {
    user.value = u
    loaded.value = true
  }

  return { user, loaded, isAdmin, canWrite, setUser }
})
