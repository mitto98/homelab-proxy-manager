<script setup lang="ts">
import { useIntervalFn } from '@vueuse/core'
import { nextTick, ref } from 'vue'
import { api } from '@/api/client'

// The tail of one log, then the lines written since, polled every POLL_MS.
// Only the last MAX_LINES are kept on the page. Fills its parent, a flex column.
const props = defineProps<{ source: 'traefik' | 'access' }>()
const POLL_MS = 2000
const MAX_LINES = 1000

const lines = ref<string[]>([])
const next = ref<number | undefined>(undefined)
const error = ref('')
// The parts of the <pre> that auto-scroll needs.
const view = ref<{ scrollTop: number; scrollHeight: number; clientHeight: number } | null>(null)

async function poll() {
  const el = view.value
  // Follow new lines only when the user was already at the bottom.
  const atBottom = !el || el.scrollHeight - el.scrollTop - el.clientHeight < 8
  try {
    const page = await api.readLog(props.source, next.value)
    const merged = next.value === undefined ? page.lines : [...lines.value, ...page.lines]
    lines.value = merged.slice(-MAX_LINES)
    next.value = page.next
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not read the log'
    return
  }
  await nextTick()
  if (atBottom && view.value) view.value.scrollTop = view.value.scrollHeight
}

// Starts with the first read and stops on unmount.
useIntervalFn(poll, POLL_MS, { immediate: true, immediateCallback: true })
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col gap-2">
    <pre
      ref="view"
      role="log"
      aria-live="off"
      :aria-label="source === 'traefik' ? 'Traefik log' : 'Access log'"
      class="bg-muted min-h-40 flex-1 overflow-auto rounded-md border p-3 font-mono text-xs whitespace-pre"
      >{{ lines.join('\n') }}</pre>
    <p v-if="lines.length === 0 && !error" class="text-muted-foreground text-sm">No lines yet.</p>
    <p v-if="error" role="alert" class="text-destructive text-sm">{{ error }}</p>
  </div>
</template>
