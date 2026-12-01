<script setup lang="ts">
import { KeyRound, Monitor, Moon, Sun, LogOut } from '@lucide/vue'
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed, ref, watch, type Component } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { api } from '@/api/client'
import ChangePasswordDialog from '@/components/ChangePasswordDialog.vue'
import NoticeBanner from '@/components/NoticeBanner.vue'
import SystemBanner from '@/components/SystemBanner.vue'
import { Button } from '@/components/ui/button'
import { navItems } from '@/nav'
import { useAuthStore } from '@/stores/auth'
import { useNoticesStore } from '@/stores/notices'
import { usePreferencesStore, type ThemeMode } from '@/stores/preferences'

const auth = useAuthStore()
const prefs = usePreferencesStore()
const notices = useNoticesStore()
const route = useRoute()
const router = useRouter()
const qc = useQueryClient()

// A notice is about the change just made on the page; it does not follow the
// user to another page.
watch(
  () => route.path,
  () => notices.dismiss(),
)

// Entries marked adminOnly are for admins; the server refuses the rest anyway.
const visibleNav = computed(() =>
  navItems.filter((item) => !item.adminOnly || auth.user?.role === 'admin'),
)
const changingPassword = ref(false)

// Whoever is signed in can change: a deleted account (no user any more) goes
// to login, and a user who lost the admin role leaves an admin-only page.
// A user who is gone because the session expired (a 401) or the account was
// deleted comes back to this page after signing in; one who signed out does not.
const signingOut = ref(false)
watch(
  () => auth.user,
  async (user) => {
    if (!user) {
      if (signingOut.value) return
      await router.replace({ name: 'login', query: { redirect: route.fullPath } })
    } else if (route.meta.adminOnly && user.role !== 'admin') await router.replace('/')
  },
)

const themes: { mode: ThemeMode; label: string; icon: Component }[] = [
  { mode: 'system', label: 'System theme', icon: Monitor },
  { mode: 'light', label: 'Light theme', icon: Sun },
  { mode: 'dark', label: 'Dark theme', icon: Moon },
]

const signOut = useMutation({
  mutationFn: api.logout,
  async onSuccess() {
    signingOut.value = true
    auth.setUser(null)
    qc.clear()
    await router.replace({ name: 'login' })
  },
})
</script>

<template>
  <div class="flex min-h-screen">
    <aside
      class="bg-sidebar text-sidebar-foreground border-sidebar-border flex w-60 shrink-0 flex-col border-r"
    >
      <div class="px-5 py-4 text-lg font-semibold">Proxy Manager</div>
      <nav aria-label="Main" class="flex-1 space-y-1 px-3">
        <RouterLink
          v-for="item in visibleNav"
          :key="item.to"
          :to="item.to"
          class="hover:bg-sidebar-accent text-muted-foreground flex items-center gap-2 rounded-md px-3 py-2 text-sm"
          active-class="!bg-sidebar-primary !text-sidebar-primary-foreground"
        >
          <component :is="item.icon" class="size-4" />
          {{ item.label }}
        </RouterLink>
      </nav>
      <div class="border-sidebar-border space-y-3 border-t p-4 text-sm">
        <div class="flex items-center justify-between">
          <span class="truncate font-medium" data-testid="user-name">{{
            auth.user?.username
          }}</span>
          <span class="text-muted-foreground text-xs">{{ auth.user?.role }}</span>
        </div>
        <div role="group" aria-label="Theme" class="flex gap-1">
          <Button
            v-for="t in themes"
            :key="t.mode"
            variant="ghost"
            size="icon-sm"
            :aria-label="t.label"
            :aria-pressed="prefs.mode === t.mode"
            :class="prefs.mode === t.mode && 'bg-accent'"
            @click="prefs.setMode(t.mode)"
          >
            <component :is="t.icon" />
          </Button>
        </div>
        <Button variant="outline" size="sm" class="w-full" @click="changingPassword = true">
          <KeyRound /> Change password
        </Button>
        <Button
          variant="outline"
          size="sm"
          class="w-full"
          :disabled="signOut.isPending.value"
          @click="signOut.mutate()"
        >
          <LogOut /> Sign out
        </Button>
      </div>
    </aside>
    <main class="flex-1 p-8">
      <h1 class="mb-6 text-2xl font-semibold">{{ route.meta.title }}</h1>
      <SystemBanner />
      <NoticeBanner />
      <RouterView />
    </main>
    <ChangePasswordDialog :open="changingPassword" @close="changingPassword = false" />
  </div>
</template>
