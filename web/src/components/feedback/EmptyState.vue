<script setup lang="ts">
defineProps<{ title: string; description?: string }>()
</script>

<template>
  <div
    data-testid="empty-state"
    class="text-muted-foreground flex flex-col items-center gap-1 px-4 py-12 text-center"
  >
    <p class="text-foreground font-medium">{{ title }}</p>
    <p v-if="description" class="max-w-md text-sm">{{ description }}</p>
    <div v-if="$slots.default" class="mt-3"><slot /></div>
  </div>
</template>
