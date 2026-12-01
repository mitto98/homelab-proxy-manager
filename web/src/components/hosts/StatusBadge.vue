<script setup lang="ts">
import { LoaderCircle } from '@lucide/vue'
import { computed } from 'vue'
import { Badge } from '@/components/ui/badge'
import type { StatusKind } from '@/hosts/status'

const props = defineProps<{ kind: StatusKind; label: string }>()

// Amber for warning, red for failed, green for active, grey for the rest. The
// word is always shown too, so colour is never the only signal.
const classes = computed(
  () =>
    ({
      active: 'border-emerald-600/40 bg-emerald-600/10 text-emerald-700 dark:text-emerald-400',
      applying: 'border-sky-600/40 bg-sky-600/10 text-sky-700 dark:text-sky-400',
      warning: 'border-amber-600/40 bg-amber-500/10 text-amber-700 dark:text-amber-400',
      failed: 'border-red-600/40 bg-red-600/10 text-red-700 dark:text-red-400',
      disabled: '',
      unknown: '',
    })[props.kind],
)
</script>

<template>
  <Badge
    :variant="kind === 'disabled' || kind === 'unknown' ? 'secondary' : 'outline'"
    :class="classes"
    :data-status="kind"
    data-testid="status-badge"
  >
    <LoaderCircle v-if="kind === 'applying'" class="animate-spin" aria-hidden="true" />
    {{ label }}
  </Badge>
</template>
