<script setup lang="ts">
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import FormSection from '@/components/FormSection.vue'
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import { Button } from '@/components/ui/button'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { useCanWrite } from '@/composables/useCanWrite'
import {
  useCreateEntrypoint,
  useDeleteEntrypoint,
  useUpdateEntrypoint,
} from '@/entrypoints/queries'
import {
  entrypointFormFields,
  entrypointFormSchema,
  entrypointToFormValues,
  entrypointValuesToInput,
  type EntrypointFormField,
} from '@/entrypoints/schema'
import { ApiError, type Entrypoint } from '@/api/client'
import { notifyNetworkError } from '@/toasts'

const props = defineProps<{ entrypoint: Entrypoint | null }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

// Viewers open the form to read it: fields disabled, no Save or Delete.
const canWrite = useCanWrite()

const { handleSubmit, isSubmitting, setFieldError, setFieldValue, meta, values } = useForm({
  validationSchema: toTypedSchema(entrypointFormSchema),
  initialValues: entrypointToFormValues(props.entrypoint),
  // The upstream fields are hidden unless `forward`. Without this, hiding them
  // would drop their values and the schema would reject the missing ones.
  keepValuesOnUnmount: true,
})

const create = useCreateEntrypoint()
const update = useUpdateEntrypoint()
const remove = useDeleteEntrypoint()
const saving = computed(
  () => isSubmitting.value || create.isPending.value || update.isPending.value,
)
const busy = computed(() => saving.value || remove.isPending.value)
const dirty = computed(() => meta.value.dirty)
const formError = ref('')
// The domains of the hosts that block a deletion (the server's 409), if any.
const blockedBy = ref<string[]>([])
const confirmDelete = ref(false)

function setScheme(value: unknown) {
  setFieldValue('catchAllScheme', value as 'http' | 'https')
  // Skipping verification only means something for https.
  if (value === 'http') setFieldValue('catchAllSkipTlsVerify', false)
}

function isFormField(field: string | undefined): field is EntrypointFormField {
  return (entrypointFormFields as readonly string[]).includes(field ?? '')
}

// The server is the final validator. A 400 names the field it is about, and a
// 409 on save is a name already taken; both show on the form's field. Any other
// failure is a message inside the form, which stays open with its input.
function showError(e: unknown) {
  if (notifyNetworkError(e)) return
  if (e instanceof ApiError && (e.status === 400 || e.status === 409) && isFormField(e.field)) {
    setFieldError(e.field, e.message)
  } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
    formError.value = e.message
  } else {
    formError.value = 'Something went wrong. Try again.'
  }
}

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  const input = entrypointValuesToInput(v)
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.entrypoint) update.mutate({ id: props.entrypoint.id, input }, done)
  else create.mutate(input, done)
})

// A refused deletion (409) keeps the form open and names the hosts to fix
// first. With no hosts named, the reason is the server's own (an HTTP-challenge
// resolver needs this entrypoint's HTTP port).
function deleteEntrypoint() {
  if (!props.entrypoint) return
  formError.value = ''
  blockedBy.value = []
  remove.mutate(props.entrypoint.id, {
    onSuccess: () => emit('close'),
    onError(e) {
      if (e instanceof ApiError && e.status === 409) {
        blockedBy.value = e.domains ?? []
        formError.value =
          blockedBy.value.length > 0
            ? 'This entrypoint is still used and cannot be deleted.'
            : e.message
      } else {
        showError(e)
      }
    },
  })
}

defineExpose({ dirty })
</script>

<template>
  <form class="flex min-h-0 flex-1 flex-col" novalidate @submit.prevent="onSubmit">
    <SheetHeader class="border-b p-6 pr-12">
      <SheetTitle>{{
        !canWrite ? 'Entrypoint' : entrypoint ? 'Edit Entrypoint' : 'Add Entrypoint'
      }}</SheetTitle>
      <SheetDescription>An extra listener that hosts can be served on.</SheetDescription>
    </SheetHeader>

    <ReadOnlyFieldset class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <FormSection title="Details" description="A name for it, and the address it listens on.">
        <FormField v-slot="{ componentField }" name="name">
          <FormItem>
            <FormLabel>Name</FormLabel>
            <FormControl>
              <Input
                type="text"
                placeholder="external"
                autocomplete="off"
                v-bind="componentField"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ componentField }" name="bindIp">
          <FormItem>
            <FormLabel>Bind address</FormLabel>
            <FormControl>
              <Input
                type="text"
                placeholder="All interfaces"
                autocomplete="off"
                v-bind="componentField"
              />
            </FormControl>
            <p class="text-muted-foreground text-sm">
              An IP address of this machine. Leave it empty to listen on every interface.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection title="Ports" description="Ports this machine listens on for the entrypoint.">
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FormField v-slot="{ componentField }" name="httpsPort">
            <FormItem>
              <FormLabel>HTTPS port</FormLabel>
              <FormControl>
                <Input type="number" min="1" max="65535" v-bind="componentField" />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField v-slot="{ componentField }" name="httpPort">
            <FormItem>
              <FormLabel>HTTP port</FormLabel>
              <FormControl>
                <Input
                  type="number"
                  min="1"
                  max="65535"
                  placeholder="none"
                  v-bind="componentField"
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField v-slot="{ componentField }" name="publicHttpsPort">
            <FormItem>
              <FormLabel>Public HTTPS port</FormLabel>
              <FormControl>
                <Input
                  type="number"
                  min="0"
                  max="65535"
                  placeholder="same"
                  v-bind="componentField"
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
        </div>
        <p class="text-muted-foreground text-sm">
          Leave the HTTP port empty for HTTPS only. Set the public HTTPS port to the port visitors
          use, so redirects point to it: for example 443 when your router forwards internet port 443
          to an HTTPS port of 8443. Empty or 0 means the HTTPS port.
        </p>
      </FormSection>

      <FormSection
        title="Requests for unknown domains"
        description="What this entrypoint answers for a domain that no enabled host serves."
      >
        <FormField v-slot="{ value, handleChange }" name="catchAll">
          <FormItem>
            <FormLabel>Answer with</FormLabel>
            <FormControl>
              <NativeSelect :model-value="value" class="w-full" @update:model-value="handleChange">
                <NativeSelectOption value="none">Traefik's 404</NativeSelectOption>
                <NativeSelectOption value="page">Show a fallback page</NativeSelectOption>
                <NativeSelectOption value="forward">Forward to a service</NativeSelectOption>
                <NativeSelectOption value="passthrough"
                  >Pass TLS through to a service</NativeSelectOption
                >
              </NativeSelect>
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>

        <template v-if="values.catchAll === 'forward' || values.catchAll === 'passthrough'">
          <div
            class="grid grid-cols-1 gap-3"
            :class="
              values.catchAll === 'forward'
                ? 'sm:grid-cols-[7rem_minmax(0,1fr)_6.5rem]'
                : 'sm:grid-cols-[minmax(0,1fr)_6.5rem]'
            "
          >
            <FormField
              v-if="values.catchAll === 'forward'"
              v-slot="{ value }"
              name="catchAllScheme"
            >
              <FormItem>
                <FormLabel>Scheme</FormLabel>
                <FormControl>
                  <NativeSelect :model-value="value" @update:model-value="setScheme">
                    <NativeSelectOption value="http">http</NativeSelectOption>
                    <NativeSelectOption value="https">https</NativeSelectOption>
                  </NativeSelect>
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
            <FormField v-slot="{ componentField }" name="catchAllHost">
              <FormItem>
                <FormLabel>Upstream host</FormLabel>
                <FormControl>
                  <Input
                    type="text"
                    placeholder="192.168.1.20"
                    autocomplete="off"
                    v-bind="componentField"
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
            <FormField v-slot="{ componentField }" name="catchAllPort">
              <FormItem>
                <FormLabel>Port</FormLabel>
                <FormControl>
                  <Input type="number" min="1" max="65535" v-bind="componentField" />
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
          </div>

          <FormField
            v-if="values.catchAll === 'forward' && values.catchAllScheme === 'https'"
            v-slot="{ value, handleChange }"
            name="catchAllSkipTlsVerify"
          >
            <FormItem class="flex items-center gap-3">
              <FormControl>
                <Switch :model-value="value" @update:model-value="handleChange" />
              </FormControl>
              <FormLabel>Skip upstream TLS verification</FormLabel>
            </FormItem>
          </FormField>

          <FormField
            v-if="values.catchAll === 'passthrough'"
            v-slot="{ value, handleChange }"
            name="catchAllProxyProtocol"
          >
            <FormItem>
              <div class="flex items-center gap-3">
                <FormControl>
                  <Switch :model-value="value" @update:model-value="handleChange" />
                </FormControl>
                <FormLabel>Send the visitor's address (PROXY protocol)</FormLabel>
              </div>
              <p class="text-muted-foreground text-sm">
                Turn it on only if the service expects it; otherwise every connection fails.
              </p>
            </FormItem>
          </FormField>
          <p
            v-if="values.catchAll === 'passthrough'"
            data-testid="catch-all-passthrough-note"
            class="text-muted-foreground text-sm"
          >
            The service uses its own certificate, and the Panel cannot read or restrict this
            traffic. Requests on HTTP are redirected to HTTPS.
          </p>

          <p data-testid="catch-all-warning" class="text-sm text-amber-700 dark:text-amber-400">
            The service becomes reachable under any name on this entrypoint, without an Access List.
          </p>
        </template>

        <p
          v-if="values.catchAll === 'page' || values.catchAll === 'forward'"
          data-testid="catch-all-https-note"
          class="text-muted-foreground text-sm"
        >
          On HTTPS, a browser shows a certificate warning first for a name no certificate covers.
        </p>
        <p v-if="values.catchAll !== 'none'" class="text-muted-foreground text-sm">
          A host without a certificate is served on HTTP only, so on HTTPS its domains count as
          unknown.
        </p>
      </FormSection>

      <div v-if="formError" role="alert" class="text-destructive space-y-2 text-sm">
        <p>{{ formError }}</p>
        <template v-if="blockedBy.length > 0">
          <p>Change or delete these hosts first:</p>
          <ul class="list-disc pl-5" data-testid="blocked-by">
            <li v-for="d in blockedBy" :key="d">{{ d }}</li>
          </ul>
        </template>
      </div>
    </ReadOnlyFieldset>

    <div class="flex items-center gap-2 border-t p-4">
      <Button
        v-if="entrypoint && canWrite"
        type="button"
        variant="outline"
        class="text-destructive hover:text-destructive"
        :disabled="busy"
        @click="confirmDelete = true"
      >
        Delete
      </Button>
      <span
        v-if="dirty"
        role="status"
        class="flex items-center gap-1.5 text-sm text-amber-700 dark:text-amber-400"
      >
        <span class="size-2 rounded-full bg-current" aria-hidden="true" />
        Unsaved changes
      </span>
      <div class="ml-auto flex gap-2">
        <Button type="button" variant="outline" :disabled="busy" @click="emit('close')">{{
          canWrite ? 'Cancel' : 'Close'
        }}</Button>
        <Button v-if="canWrite" type="submit" :disabled="!dirty || busy">Save</Button>
      </div>
    </div>

    <ConfirmDialog
      v-model:open="confirmDelete"
      title="Delete this entrypoint?"
      :description="`${entrypoint?.name} is removed and Traefik restarts. This cannot be undone.`"
      confirm-label="Delete entrypoint"
      cancel-label="Keep entrypoint"
      @confirm="deleteEntrypoint"
    />
  </form>
</template>
