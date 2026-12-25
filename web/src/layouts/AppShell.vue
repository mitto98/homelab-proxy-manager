<script setup lang="ts">
import { KeyRound, Monitor, Moon, Sun, LogOut } from '@lucide/vue'
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed, ref, watch, type Component } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { api } from '@/api/client'
import ActionTooltip from '@/components/ActionTooltip.vue'
import ChangePasswordDialog from '@/components/ChangePasswordDialog.vue'
import NoticeBanner from '@/components/NoticeBanner.vue'
import SystemBanner from '@/components/SystemBanner.vue'
import UpdateBanner from '@/components/UpdateBanner.vue'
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
    <!-- Below lg (tablet) the sidebar is an icon rail: the text stays in the
         accessible name (sr-only) and in a tooltip (title), so no page needs
         horizontal scrolling. From lg up it shows the labels. -->
    <aside
      class="bg-sidebar text-sidebar-foreground border-sidebar-border sticky top-0 flex h-dvh w-16 shrink-0 flex-col overflow-y-auto border-r lg:w-60"
    >
      <div class="px-3 py-4 text-lg font-semibold lg:px-5">
        <span class="lg:hidden" aria-hidden="true" title="Proxy Manager">PM</span>
        <span class="sr-only lg:not-sr-only">Proxy Manager</span>
      </div>
      <nav aria-label="Main" class="min-h-24 flex-1 space-y-1 overflow-y-auto px-2 py-1 lg:px-3">
        <RouterLink
          v-for="item in visibleNav"
          :key="item.to"
          :to="item.to"
          :title="item.label"
          class="hover:bg-sidebar-accent text-muted-foreground flex items-center justify-center gap-2 rounded-md py-2 text-sm lg:justify-start lg:px-3"
          active-class="!bg-sidebar-primary !text-sidebar-primary-foreground"
        >
          <component :is="item.icon" class="size-4" />
          <span class="sr-only lg:not-sr-only">{{ item.label }}</span>
        </RouterLink>
      </nav>
      <div class="border-sidebar-border space-y-3 border-t p-2 text-sm lg:p-3">
        <div
          role="group"
          aria-label="Theme"
          class="bg-muted flex flex-col gap-0.5 rounded-lg p-0.5 lg:flex-row"
        >
          <ActionTooltip v-for="t in themes" :key="t.mode" :label="t.label">
            <Button
              variant="ghost"
              size="icon-sm"
              :aria-label="t.label"
              :aria-pressed="prefs.mode === t.mode"
              class="w-full lg:flex-1"
              :class="
                prefs.mode === t.mode
                  ? 'bg-background hover:bg-background dark:bg-input dark:hover:bg-input shadow-sm'
                  : 'text-muted-foreground'
              "
              @click="prefs.setMode(t.mode)"
            >
              <component :is="t.icon" />
            </Button>
          </ActionTooltip>
        </div>
        <!-- The account: who is signed in, and what they can do about it. -->
        <div class="flex flex-col items-center gap-1 lg:flex-row lg:pl-2">
          <div class="w-full min-w-0 text-center lg:flex-1 lg:text-left">
            <div class="truncate font-medium" :title="auth.user?.username" data-testid="user-name">
              {{ auth.user?.username }}
            </div>
            <div class="text-muted-foreground text-xs">{{ auth.user?.role }}</div>
          </div>
          <ActionTooltip label="Change password">
            <Button variant="ghost" size="icon-sm" @click="changingPassword = true">
              <KeyRound /> <span class="sr-only">Change password</span>
            </Button>
          </ActionTooltip>
          <ActionTooltip label="Sign out">
            <Button
              variant="ghost"
              size="icon-sm"
              :disabled="signOut.isPending.value"
              @click="signOut.mutate()"
            >
              <LogOut /> <span class="sr-only">Sign out</span>
            </Button>
          </ActionTooltip>
        </div>
      </div>
    </aside>
    <main class="min-w-0 flex-1 p-4 lg:p-8" :class="route.meta.fillHeight && 'flex h-dvh flex-col'">
      <h1 class="mb-6 text-2xl font-semibold">{{ route.meta.title }}</h1>
      <SystemBanner />
      <!-- Only admins can upgrade; viewers find the versions on the Settings page. -->
      <UpdateBanner v-if="auth.canWrite" />
      <NoticeBanner />
      <RouterView />
    </main>
    <ChangePasswordDialog :open="changingPassword" @close="changingPassword = false" />
  </div>
</template>
