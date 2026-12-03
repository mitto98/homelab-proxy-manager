<script setup lang="ts">
import { Button } from '@/components/ui/button'

// `title` says what could not be loaded; `message` is the server's or the
// client's explanation. Retry is the caller's refetch.
defineProps<{ title: string; message?: string; retrying?: boolean }>()
const emit = defineEmits<{ retry: [] }>()
</script>

<template>
  <div
    role="alert"
    data-testid="error-state"
    class="border-destructive/40 bg-destructive/5 flex flex-col items-start gap-3 rounded-lg border p-6"
  >
    <div>
      <p class="text-destructive font-medium">{{ title }}</p>
      <p v-if="message" class="text-muted-foreground mt-1 text-sm">{{ message }}</p>
    </div>
    <Button variant="outline" size="sm" :disabled="retrying" @click="emit('retry')">
      {{ retrying ? 'Retrying...' : 'Try again' }}
    </Button>
  </div>
</template>
