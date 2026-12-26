<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { ApiError, type ComponentVersion } from '@/api/client'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import FormSection from '@/components/FormSection.vue'
import TraefikUpdateDialog from '@/components/updates/TraefikUpdateDialog.vue'
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { useCanWrite } from '@/composables/useCanWrite'
import { notifyNetworkError } from '@/toasts'
import { useSetUpdateCheck, useUpdatesQuery } from '@/updates/queries'
import { useTraefikUpdateControls } from '@/updates/traefikControls'

const id = useId()
const canWrite = useCanWrite()
const updates = useUpdatesQuery()
const { progress, outcome, failure, offer, revertTo, dialogOpen, dialogAction, dialog, ask } =
  useTraefikUpdateControls()

const stored = computed(() => updates.data.value?.enabled ?? false)
const enabled = ref(stored.value)
watch(stored, (v) => (enabled.value = v))
const dirty = computed(() => enabled.value !== stored.value)

const components = computed(() => {
  const u = updates.data.value
  return u
    ? [
        { name: 'Proxy Manager', version: u.panel },
        { name: 'Traefik', version: u.traefik },
      ]
    : []
})

function describe(v: ComponentVersion) {
  if (v.updateAvailable) return `${v.latest} is available`
  return v.latest && v.current ? 'Up to date' : ''
}

const checked = computed(() => {
  const u = updates.data.value
  if (!u?.enabled) return ''
  if (u.error) return `The last check failed: ${u.error}`
  return u.checkedAt
    ? `Last checked ${new Date(u.checkedAt).toLocaleString()}`
    : 'Checking for new versions…'
})

const update = useSetUpdateCheck()
const formError = ref('')
const saved = ref(false)

function onSubmit() {
  formError.value = ''
  saved.value = false
  update.mutate(enabled.value, {
    onSuccess: () => (saved.value = true),
    onError(e) {
      if (notifyNetworkError(e)) return
      formError.value =
        e instanceof ApiError && e.status >= 400 && e.status < 500
          ? e.message
          : 'Something went wrong. Try again.'
    },
  })
}
</script>

<template>
  <FormSection
    title="Updates"
    description="Once a day the Panel asks GitHub for the released versions of itself and of Traefik, and tells admins about newer ones. It sends nothing about this installation. Nothing is installed without an admin."
  >
    <ErrorState
      v-if="updates.error.value && !updates.data.value"
      title="Could not load the versions"
      :message="updates.error.value.message"
      :retrying="updates.isFetching.value"
      @retry="updates.refetch()"
    />
    <LoadingSkeleton v-else-if="!updates.data.value" label="Loading versions" :rows="2" />
    <form v-else class="space-y-4" novalidate @submit.prevent="onSubmit">
      <dl class="space-y-1 text-sm">
        <div v-for="c in components" :key="c.name" class="flex flex-wrap gap-x-2">
          <dt class="w-32 font-medium">{{ c.name }}</dt>
          <dd>
            {{ c.version.current || 'unknown' }}
            <span v-if="describe(c.version)" class="text-muted-foreground">
              · {{ describe(c.version) }}</span
            >
            <template v-if="c.version.updateAvailable">
              ·
              <a class="underline" :href="c.version.url" target="_blank" rel="noopener noreferrer"
                >{{ c.name }} release notes</a
              >
            </template>
          </dd>
        </div>
      </dl>
      <p v-if="updates.data.value.traefikBundled" class="text-muted-foreground text-sm">
        Traefik is part of the Docker image: a newer one arrives with a new Proxy Manager release.
      </p>

      <div v-if="progress || outcome || failure || offer || revertTo" class="space-y-3">
        <p v-if="progress" aria-live="polite" class="flex items-center gap-2 text-sm">
          <span class="size-2 animate-pulse rounded-full bg-sky-600" aria-hidden="true" />
          {{ progress }}
        </p>
        <p v-if="outcome" role="status" class="text-sm">{{ outcome }}</p>
        <p v-if="failure" role="alert" class="text-destructive text-sm break-words">
          {{ failure }}
        </p>
        <div v-if="offer || revertTo" class="flex flex-wrap gap-2">
          <Button v-if="offer" type="button" size="sm" @click="ask('update')"
            >Update Traefik</Button
          >
          <Button v-if="revertTo" type="button" variant="outline" size="sm" @click="ask('revert')"
            >Revert to {{ revertTo }}</Button
          >
        </div>
      </div>
      <TraefikUpdateDialog
        v-model:open="dialogOpen"
        :action="dialogAction"
        :from="dialog.from"
        :to="dialog.to"
        :notes-url="dialog.notesUrl"
      />
      <p v-if="checked" class="text-muted-foreground text-sm break-words">{{ checked }}</p>

      <ReadOnlyFieldset>
        <div class="flex items-center gap-3">
          <Switch :id="`${id}-enabled`" v-model="enabled" />
          <Label :for="`${id}-enabled`">Check for new versions</Label>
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
          Update check saved
        </span>
      </div>
    </form>
  </FormSection>
</template>
