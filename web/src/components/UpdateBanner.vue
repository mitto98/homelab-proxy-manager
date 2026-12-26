<script setup lang="ts">
import { CircleArrowUp, LoaderCircle, X } from '@lucide/vue'
import { computed } from 'vue'
import type { ComponentVersion } from '@/api/client'
import TraefikUpdateDialog from '@/components/updates/TraefikUpdateDialog.vue'
import { Button } from '@/components/ui/button'
import { useDismissedUpdates, type Component } from '@/updates/dismissed'
import { useUpdatesQuery } from '@/updates/queries'
import { useTraefikUpdateControls } from '@/updates/traefikControls'

const UPGRADE_GUIDE =
  'https://github.com/mitto98/homelab-proxy-manager/blob/main/docs/user/upgrading.md'

// A failed request says nothing about updates, so it shows nothing.
const { data } = useUpdatesQuery()
const { dismissed, dismiss } = useDismissedUpdates()
const { progress, offer, supported, dialogOpen, dialogAction, dialog, ask } =
  useTraefikUpdateControls()

const notices = computed(() => {
  const u = data.value
  if (!u) return []
  const all: { id: Component; name: string; version: ComponentVersion; guide: string }[] = [
    { id: 'panel', name: 'Proxy Manager', version: u.panel, guide: UPGRADE_GUIDE },
  ]
  // Traefik inside the Docker image is upgraded with the Panel: there is nothing
  // to do about it here, so only the Settings page mentions it.
  if (!u.traefikBundled)
    all.push({
      id: 'traefik',
      name: 'Traefik',
      version: u.traefik,
      guide: `${UPGRADE_GUIDE}#traefik`,
    })
  return all.filter((n) => n.version.updateAvailable && dismissed.value[n.id] !== n.version.latest)
})
</script>

<template>
  <div role="status" aria-live="polite" data-testid="update-banner">
    <!-- Shown whatever the versions say and even when the notice was dismissed: Traefik may be restarting. -->
    <p
      v-if="progress"
      class="mb-6 flex items-center gap-2 rounded-lg border border-sky-600/40 bg-sky-600/10 px-4 py-3 text-sm text-sky-800 dark:text-sky-300"
    >
      <LoaderCircle class="size-4 shrink-0 animate-spin" aria-hidden="true" />
      {{ progress }}
    </p>
    <ul v-if="notices.length" class="mb-6 space-y-2">
      <li
        v-for="n in notices"
        :key="n.id"
        class="flex items-center justify-between gap-3 rounded-lg border border-sky-600/40 bg-sky-600/10 px-4 py-3 text-sm text-sky-800 dark:text-sky-300"
      >
        <span class="flex items-start gap-2">
          <CircleArrowUp class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>
            {{ n.name }} {{ n.version.latest }} is available (installed: {{ n.version.current }}).
            <a class="underline" :href="n.version.url" target="_blank" rel="noopener noreferrer"
              >{{ n.name }} release notes</a
            >,
            <a
              v-if="n.id === 'panel' || !supported"
              class="underline"
              :href="n.guide"
              target="_blank"
              rel="noopener noreferrer"
              >how to upgrade</a
            >
            <template v-if="n.id === 'traefik' && offer">
              <Button size="sm" class="ml-2 align-middle" @click="ask('update')"
                >Update Traefik</Button
              >
            </template>
          </span>
        </span>
        <Button
          variant="ghost"
          size="icon-sm"
          :aria-label="`Dismiss the ${n.name} update notice`"
          @click="dismiss(n.id, n.version.latest)"
        >
          <X />
        </Button>
      </li>
    </ul>
    <TraefikUpdateDialog
      v-model:open="dialogOpen"
      :action="dialogAction"
      :from="dialog.from"
      :to="dialog.to"
      :notes-url="dialog.notesUrl"
    />
  </div>
</template>
