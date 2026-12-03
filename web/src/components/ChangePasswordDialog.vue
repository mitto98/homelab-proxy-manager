<script setup lang="ts">
import ChangePasswordForm from '@/components/ChangePasswordForm.vue'
import { Dialog, DialogContent } from '@/components/ui/dialog'

defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: [] }>()
</script>

<template>
  <Dialog :open="open" @update:open="(next) => !next && emit('close')">
    <!-- The form is inside the content, so it starts empty on every open. -->
    <DialogContent>
      <ChangePasswordForm @close="emit('close')" />
    </DialogContent>
  </Dialog>
</template>
