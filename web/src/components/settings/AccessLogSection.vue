<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { ApiError, type LogSettings } from '@/api/client'
import FormSection from '@/components/FormSection.vue'
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { useUpdateLogSettings } from '@/logs/queries'
import { notifyNetworkError } from '@/toasts'

const props = defineProps<{ logs: LogSettings }>()

const id = useId()
const canWrite = useCanWrite()
const accessLog = ref(props.logs.accessLog)
// The form is rebuilt from the stored settings after each save (or a change elsewhere).
watch(
  () => props.logs,
  (s) => (accessLog.value = s.accessLog),
)

const dirty = computed(() => accessLog.value !== props.logs.accessLog)

const update = useUpdateLogSettings()
const formError = ref('')
const saved = ref(false)

function onSubmit() {
  formError.value = ''
  saved.value = false
  update.mutate(
    { traefikLogLevel: props.logs.traefikLogLevel, accessLog: accessLog.value },
    {
      onSuccess: () => (saved.value = true),
      onError(e) {
        if (notifyNetworkError(e)) return
        formError.value =
          e instanceof ApiError && e.status >= 400 && e.status < 500
            ? e.message
            : 'Something went wrong. Try again.'
      },
    },
  )
}
</script>

<template>
  <FormSection
    title="Access log"
    description="One line per request Traefik routes, shown on the Logs page. Saving restarts Traefik."
  >
    <form class="space-y-4" novalidate @submit.prevent="onSubmit">
      <ReadOnlyFieldset class="space-y-4">
        <div class="flex items-center gap-3">
          <Switch :id="`${id}-access`" v-model="accessLog" />
          <Label :for="`${id}-access`">Write an access log</Label>
        </div>
      </ReadOnlyFieldset>

      <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
      <div class="flex items-center gap-3">
        <Button v-if="canWrite" type="submit" :disabled="!dirty || update.isPending.value"
          >Save</Button
        >
        <span
          v-if="dirty"
          role="status"
          class="flex items-center gap-1.5 text-sm text-amber-700 dark:text-amber-400"
        >
          <span class="size-2 rounded-full bg-current" aria-hidden="true" />
          Unsaved changes
        </span>
        <span v-else-if="saved" role="status" class="text-muted-foreground text-sm">
          Access log saved
        </span>
      </div>
    </form>
  </FormSection>
</template>
