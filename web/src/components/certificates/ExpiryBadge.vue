<script setup lang="ts">
import { computed } from 'vue'
import { expiryOf } from '@/certificates/schema'
import { Badge } from '@/components/ui/badge'

const props = defineProps<{ notAfter: string }>()
const expiry = computed(() => expiryOf(props.notAfter))

const classes = {
  expired: 'border-destructive/40 bg-destructive/10 text-destructive',
  soon: 'border-amber-600/40 bg-amber-600/10 text-amber-700 dark:text-amber-400',
  ok: 'border-emerald-600/40 bg-emerald-600/10 text-emerald-700 dark:text-emerald-400',
}
</script>

<template>
  <Badge variant="outline" :class="classes[expiry.state]" data-testid="expiry-badge">
    {{ expiry.label }}
  </Badge>
</template>
