<script setup lang="ts">
import { useCanWrite } from '@/composables/useCanWrite'

// A disabled fieldset disables every native input, select, textarea and button
// inside it (the switches and the tag inputs render those), so a form needs no
// per-field flag to be read-only for a viewer. Cancel and Close stay outside it.
const canWrite = useCanWrite()
</script>

<template>
  <fieldset :disabled="!canWrite" class="min-w-0">
    <slot />
  </fieldset>
</template>
