<script setup lang="ts">
import { Eye, Pencil } from '@lucide/vue'
import { computed } from 'vue'
import ActionTooltip from '@/components/ActionTooltip.vue'
import { Button } from '@/components/ui/button'
import { useCanWrite } from '@/composables/useCanWrite'

/** The icon action that opens a table row: Edit, or View for those who cannot change it. */
defineProps<{ name: string }>()
const emit = defineEmits<{ open: [] }>()

const canWrite = useCanWrite()
const label = computed(() => (canWrite.value ? 'Edit' : 'View'))
</script>

<template>
  <ActionTooltip :label="label">
    <Button variant="ghost" size="icon-sm" :aria-label="`${label} ${name}`" @click="emit('open')">
      <Pencil v-if="canWrite" aria-hidden="true" />
      <Eye v-else aria-hidden="true" />
    </Button>
  </ActionTooltip>
</template>
