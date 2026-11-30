<script setup lang="ts">
import { X } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { useNoticesStore } from '@/stores/notices'

const notices = useNoticesStore()
</script>

<template>
  <!-- A live region stays in the DOM so screen readers announce the text when it appears. -->
  <div role="status" aria-live="polite" data-testid="notice">
    <div
      v-if="notices.message"
      class="mb-6 flex items-center justify-between gap-3 rounded-lg border border-sky-600/40 bg-sky-600/10 px-4 py-3 text-sm text-sky-800 dark:text-sky-300"
    >
      <span>{{ notices.message }}</span>
      <Button variant="ghost" size="icon-sm" aria-label="Dismiss notice" @click="notices.dismiss()">
        <X />
      </Button>
    </div>
  </div>
</template>
