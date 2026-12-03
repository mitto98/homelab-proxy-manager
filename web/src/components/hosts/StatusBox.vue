<script setup lang="ts">
import { CircleAlert, TriangleAlert } from '@lucide/vue'
import { computed } from 'vue'
import type { StatusView } from '@/hosts/status'

const props = defineProps<{ status: StatusView }>()

// Only states with something to tell get a box. Active, disabled and unknown
// are visible in the table; "applying" is a brief note.
const tone = computed(() => {
  const { kind, message } = props.status
  if (kind === 'failed') return 'failed'
  if (kind === 'warning' && message) return 'warning'
  if (kind === 'applying') return 'applying'
  return null
})
// role=alert for failures so a screen reader announces them when the sheet opens.
const headings = {
  failed: 'Traefik reports an error',
  warning: 'Warning',
  applying: 'Applying changes',
}
</script>

<template>
  <div
    v-if="tone"
    :role="tone === 'failed' ? 'alert' : 'status'"
    :data-tone="tone"
    data-testid="status-box"
    class="rounded-lg border px-4 py-3 text-sm"
    :class="{
      'border-red-600/50 bg-red-600/10 text-red-800 dark:text-red-300': tone === 'failed',
      'border-amber-600/50 bg-amber-500/10 text-amber-800 dark:text-amber-300': tone === 'warning',
      'border-sky-600/40 bg-sky-600/10 text-sky-800 dark:text-sky-300': tone === 'applying',
    }"
  >
    <p class="flex items-center gap-2 font-medium">
      <CircleAlert v-if="tone === 'failed'" class="size-4" aria-hidden="true" />
      <TriangleAlert v-else-if="tone === 'warning'" class="size-4" aria-hidden="true" />
      {{ headings[tone] }}
    </p>
    <!-- Traefik's own strings, one per line, unchanged. Text interpolation, never HTML. -->
    <p
      v-if="status.message && tone !== 'applying'"
      data-testid="status-message"
      class="mt-1 font-mono text-xs break-words whitespace-pre-line"
    >
      {{ status.message }}
    </p>
  </div>
</template>
