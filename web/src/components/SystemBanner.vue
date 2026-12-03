<script setup lang="ts">
import { TriangleAlert } from '@lucide/vue'
import { computed } from 'vue'
import { useSystemStatusQuery } from '@/status/queries'

// If the status call itself fails (the Panel is restarting, or the session
// ended and the next request will redirect) there is nothing true to say, so
// the banner stays hidden rather than guessing.
const { data } = useSystemStatusQuery()
const warnings = computed(() => data.value?.warnings ?? [])
</script>

<template>
  <div role="status" aria-live="polite" data-testid="system-banner">
    <ul v-if="warnings.length" class="mb-6 space-y-2">
      <li
        v-for="w in warnings"
        :key="w.code"
        :data-code="w.code"
        class="flex items-start gap-2 rounded-lg border px-4 py-3 text-sm"
        :class="
          w.code === 'traefik_unreachable'
            ? 'border-red-600/50 bg-red-600/10 text-red-800 dark:text-red-300'
            : 'border-amber-600/50 bg-amber-500/10 text-amber-800 dark:text-amber-300'
        "
      >
        <TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span>{{ w.message }}</span>
      </li>
    </ul>
  </div>
</template>
