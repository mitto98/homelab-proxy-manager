<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { ApiError, type LogSettings } from '@/api/client'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import FormSection from '@/components/FormSection.vue'
import LogViewer from '@/components/logs/LogViewer.vue'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useLogSettingsQuery, useUpdateLogSettings } from '@/logs/queries'
import { notifyNetworkError } from '@/toasts'

const settings = useLogSettingsQuery()
const update = useUpdateLogSettings()
const id = useId()
const levels: LogSettings['traefikLogLevel'][] = ['ERROR', 'WARN', 'INFO', 'DEBUG']
const accessOn = computed(() => settings.data.value?.accessLog ?? false)

// The form starts from the stored settings and follows them after each save.
const level = ref<LogSettings['traefikLogLevel']>('ERROR')
const accessLog = ref(false)
watch(
  () => settings.data.value,
  (s) => {
    if (!s) return
    level.value = s.traefikLogLevel
    accessLog.value = s.accessLog
  },
  { immediate: true },
)

const formError = ref('')
function save() {
  formError.value = ''
  update.mutate(
    { traefikLogLevel: level.value, accessLog: accessLog.value },
    {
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
  <ErrorState
    v-if="settings.error.value && !settings.data.value"
    title="Could not load the log settings"
    :message="settings.error.value.message"
    :retrying="settings.isFetching.value"
    @retry="settings.refetch()"
  />
  <LoadingSkeleton v-else-if="!settings.data.value" label="Loading log settings" :rows="2" />
  <div v-else class="max-w-3xl space-y-6">
    <FormSection
      title="Traefik logging"
      description="Changing either setting restarts Traefik. DEBUG is verbose."
    >
      <form class="space-y-4" novalidate @submit.prevent="save">
        <div class="space-y-2">
          <Label :for="`${id}-level`">Log level</Label>
          <NativeSelect
            :id="`${id}-level`"
            :model-value="level"
            class="w-full sm:max-w-xs"
            @update:model-value="(v) => (level = String(v) as LogSettings['traefikLogLevel'])"
          >
            <NativeSelectOption v-for="l in levels" :key="l" :value="l">{{ l }}</NativeSelectOption>
          </NativeSelect>
        </div>
        <div class="flex items-center gap-3">
          <Switch :id="`${id}-access`" v-model="accessLog" />
          <Label :for="`${id}-access`">Write an access log</Label>
        </div>
        <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
        <Button type="submit" :disabled="update.isPending.value">Save</Button>
      </form>
    </FormSection>

    <Tabs default-value="traefik">
      <TabsList aria-label="Logs">
        <TabsTrigger value="traefik">Traefik log</TabsTrigger>
        <TabsTrigger value="access">Access log</TabsTrigger>
      </TabsList>
      <TabsContent value="traefik" class="pt-4">
        <LogViewer source="traefik" />
      </TabsContent>
      <TabsContent value="access" class="pt-4">
        <p v-if="!accessOn" class="text-muted-foreground text-sm">
          The access log is off. Turn it on above to record every request.
        </p>
        <LogViewer v-else source="access" />
      </TabsContent>
    </Tabs>
  </div>
</template>
