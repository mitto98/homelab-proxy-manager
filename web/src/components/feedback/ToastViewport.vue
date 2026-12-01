<script setup lang="ts">
import { X } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { dismissToast, toasts } from '@/toasts'

const styles = {
  error: 'border-destructive/40 text-destructive',
  success: 'border-emerald-600/40 text-emerald-800 dark:text-emerald-300',
  info: 'border-sky-600/40 text-sky-800 dark:text-sky-300',
} as const
</script>

<template>
  <!-- Mounted once in App.vue so toasts also work on the login page. The region
       stays in the DOM so screen readers announce what appears in it. -->
  <div
    role="region"
    aria-label="Notifications"
    aria-live="polite"
    class="pointer-events-none fixed right-4 bottom-4 z-[100] flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-2"
  >
    <div
      v-for="t in toasts"
      :key="t.id"
      data-testid="toast"
      :data-kind="t.kind"
      :class="[
        'bg-background pointer-events-auto flex items-start justify-between gap-2 rounded-lg border px-4 py-3 text-sm shadow-md',
        styles[t.kind],
      ]"
    >
      <span>{{ t.text }}</span>
      <Button variant="ghost" size="icon-sm" aria-label="Dismiss" @click="dismissToast(t.id)">
        <X />
      </Button>
    </div>
  </div>
</template>
