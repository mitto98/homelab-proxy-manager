<script setup lang="ts">
withDefaults(defineProps<{ label?: string; rows?: number }>(), { label: 'Loading', rows: 4 })
</script>

<template>
  <!-- Grey bars where the table will be, so the page does not jump when data arrives. -->
  <div role="status" aria-busy="true" data-testid="loading-skeleton" class="space-y-3">
    <span class="sr-only">{{ label }}</span>
    <div class="bg-muted h-9 w-64 animate-pulse rounded-md motion-reduce:animate-none" />
    <div class="space-y-px overflow-hidden rounded-lg border" aria-hidden="true">
      <div class="bg-muted/50 h-10" />
      <div
        v-for="i in rows"
        :key="i"
        class="bg-muted/30 h-12 animate-pulse motion-reduce:animate-none"
      />
    </div>
  </div>
</template>
