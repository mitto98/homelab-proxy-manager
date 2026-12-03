<script setup lang="ts">
import { RouterLink } from 'vue-router'
import { buttonVariants } from '@/components/ui/button'
</script>

<template>
  <div class="mx-auto flex max-w-md flex-col items-center gap-3 py-24 text-center">
    <p class="text-muted-foreground text-5xl font-semibold">404</p>
    <h1 class="text-2xl font-semibold">Page not found</h1>
    <p class="text-muted-foreground text-sm">There is nothing at this address.</p>
    <RouterLink to="/" :class="buttonVariants()">Back to Proxy Hosts</RouterLink>
  </div>
</template>
