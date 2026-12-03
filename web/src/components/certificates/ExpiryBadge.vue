<script setup lang="ts">
import { computed } from 'vue'
import { expiryOf } from '@/certificates/schema'
import { Badge } from '@/components/ui/badge'

// null is an expiry that could not be read (an issued certificate's leaf).
const props = defineProps<{ notAfter: string | null }>()
const expiry = computed(() => (props.notAfter ? expiryOf(props.notAfter) : null))

const classes = {
  expired: 'border-destructive/40 bg-destructive/10 text-destructive',
  soon: 'border-amber-600/40 bg-amber-600/10 text-amber-700 dark:text-amber-400',
  ok: 'border-emerald-600/40 bg-emerald-600/10 text-emerald-700 dark:text-emerald-400',
}
</script>

<template>
  <Badge
    variant="outline"
    :class="expiry ? classes[expiry.state] : 'text-muted-foreground'"
    data-testid="expiry-badge"
  >
    {{ expiry ? expiry.label : 'unknown' }}
  </Badge>
</template>
