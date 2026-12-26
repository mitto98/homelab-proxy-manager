<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ApiError } from '@/api/client'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { notifyNetworkError } from '@/toasts'
import { useRevertTraefikUpdate, useStartTraefikUpdate } from '@/updates/queries'
import type { TraefikAction } from '@/updates/traefikControls'

// Asks before Traefik is updated or reverted. The confirm button is a plain Button, not
// AlertDialogAction, because that closes the dialog on click: a refused start (409) has
// to stay on screen with its message.
const props = defineProps<{
  open: boolean
  action: TraefikAction
  from: string
  to: string
  notesUrl: string
}>()
const emit = defineEmits<{ 'update:open': [open: boolean] }>()

const start = useStartTraefikUpdate()
const back = useRevertTraefikUpdate()
const pending = computed(() =>
  props.action === 'update' ? start.isPending.value : back.isPending.value,
)

const error = ref('')
watch(
  () => props.open,
  (open) => {
    if (open) error.value = ''
  },
)

function confirm() {
  error.value = ''
  const callbacks = {
    onSuccess: () => emit('update:open', false),
    onError(e: unknown) {
      if (notifyNetworkError(e)) return
      error.value = e instanceof ApiError ? e.message : 'Something went wrong. Try again.'
    },
  }
  if (props.action === 'update') start.mutate(props.to, callbacks)
  else back.mutate(undefined, callbacks)
}
</script>

<template>
  <AlertDialog :open="open" @update:open="(v: boolean) => emit('update:open', v)">
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>
          {{ action === 'update' ? `Update Traefik to ${to}?` : `Return to Traefik ${to}?` }}
        </AlertDialogTitle>
        <AlertDialogDescription>
          <span v-if="action === 'update'">
            Traefik changes from {{ from }} to {{ to }}. The proxied sites are interrupted for a few
            seconds while it restarts. If the new Traefik does not start, the Panel returns to
            {{ from }} by itself.
            <a
              v-if="notesUrl"
              class="underline"
              :href="notesUrl"
              target="_blank"
              rel="noopener noreferrer"
              >Traefik release notes</a
            >
          </span>
          <span v-else>
            Traefik changes from {{ from }} back to {{ to }}. The proxied sites are interrupted for
            a few seconds while it restarts.
          </span>
        </AlertDialogDescription>
      </AlertDialogHeader>
      <p v-if="error" role="alert" class="text-destructive text-sm">{{ error }}</p>
      <AlertDialogFooter>
        <AlertDialogCancel>Cancel</AlertDialogCancel>
        <Button :disabled="pending" @click="confirm">{{
          action === 'update' ? 'Update' : 'Revert'
        }}</Button>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>
</template>
