<script setup lang="ts">
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useResolversQuery } from '@/acme/queries'
import { challengeLabel } from '@/acme/schema'
import { ApiError, type AcmeResolver, type RedirectionHost } from '@/api/client'
import { useCertificatesQuery } from '@/certificates/queries'
import { useEntrypointsQuery } from '@/entrypoints/queries'
import ServedOnField from '@/components/entrypoints/ServedOnField.vue'
import { newHostEntrypointIds } from '@/entrypoints/schema'
import { expiryOf } from '@/certificates/schema'
import CertificateKeptNote from '@/components/certificates/CertificateKeptNote.vue'
import FormSection from '@/components/FormSection.vue'
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import DomainsInput from '@/components/hosts/DomainsInput.vue'
import StatusBox from '@/components/hosts/StatusBox.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import type { StatusView } from '@/hosts/status'
import {
  useCreateRedirectionHost,
  useDeleteRedirectionHost,
  useUpdateRedirectionHost,
} from '@/redirects/queries'
import {
  redirectFormFields,
  redirectFormSchema,
  redirectToFormValues,
  redirectValuesToInput,
  type RedirectFormField,
} from '@/redirects/schema'
import { describeRedirect } from '@/redirects/summary'
import { notifyNetworkError } from '@/toasts'

// `status` is the live status of the host being edited (null when adding).
const props = defineProps<{ host: RedirectionHost | null; status?: StatusView | null }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

const { handleSubmit, isSubmitting, setFieldError, setFieldValue, resetField, meta, values } =
  useForm({
    validationSchema: toTypedSchema(redirectFormSchema),
    initialValues: redirectToFormValues(props.host),
  })

// Viewers open the form to read it: fields disabled, no Save or Delete.
const canWrite = useCanWrite()
const create = useCreateRedirectionHost()
const update = useUpdateRedirectionHost()
const remove = useDeleteRedirectionHost()
const saving = computed(
  () => isSubmitting.value || create.isPending.value || update.isPending.value,
)
const busy = computed(() => saving.value || remove.isPending.value)
const dirty = computed(() => meta.value.dirty)

const resolversQuery = useResolversQuery()
const resolvers = computed(() => resolversQuery.data.value ?? [])
// Every entrypoint, for "Served on".
const entrypointsQuery = useEntrypointsQuery()
const entrypoints = computed(() => entrypointsQuery.data.value ?? [])
// A new host starts on the first entrypoint, ticked, once the list has loaded.
// It is set as the field's initial value, so it is not an unsaved change; a
// host being edited keeps its own.
let preselected = false
watch(
  entrypoints,
  (eps) => {
    if (props.host || preselected || !entrypointsQuery.isSuccess.value) return
    preselected = true
    if ((values.entrypointIds ?? []).length === 0) {
      resetField('entrypointIds', { value: newHostEntrypointIds(eps) })
    }
  },
  { immediate: true },
)
const certificatesQuery = useCertificatesQuery()
const certificates = computed(() => certificatesQuery.data.value ?? [])
const noCertificateSources = computed(
  () =>
    resolversQuery.isSuccess.value &&
    certificatesQuery.isSuccess.value &&
    resolvers.value.length === 0 &&
    certificates.value.length === 0,
)
const hasCertificate = computed(
  () => values.acmeResolverId != null || values.customCertificateId != null,
)
const resolverChanged = computed(
  () =>
    props.host?.acmeResolverId != null &&
    values.acmeResolverId != null &&
    values.acmeResolverId !== props.host.acmeResolverId,
)
// The one select holds both kinds: "acme:<id>" and "custom:<id>", or '' for none.
const certificateChoice = computed(() => {
  if (values.acmeResolverId != null) return `acme:${values.acmeResolverId}`
  if (values.customCertificateId != null) return `custom:${values.customCertificateId}`
  return ''
})
const unlistedResolverId = computed(() => {
  const id = values.acmeResolverId
  return id != null && !resolvers.value.some((r) => r.id === id) ? id : null
})
const unlistedCertificateId = computed(() => {
  const id = values.customCertificateId
  return id != null && !certificates.value.some((c) => c.id === id) ? id : null
})
const summary = computed(() => describeRedirect(values, resolvers.value, certificates.value))

function certificateLabel(c: { name: string; domains: string[]; notAfter: string }) {
  return `${c.name} (${c.domains.join(', ')}, ${expiryOf(c.notAfter).label})`
}
function resolverLabel(r: AcmeResolver) {
  return `${r.name} (${challengeLabel(r.challenge)}${r.useStaging ? ', staging' : ''})`
}

const formError = ref('')
const confirmDelete = ref(false)

function isFormField(field: string | undefined): field is RedirectFormField {
  return (redirectFormFields as readonly string[]).includes(field ?? '')
}

// The server is the final validator. A 400 names the field it is about, a 409
// is a domain already used by another host; both show on the form's field. Any
// other failure is a message inside the form, which stays open with its input.
function showError(e: unknown) {
  // No answer at all: a toast says so and the form keeps its input.
  if (notifyNetworkError(e)) return
  if (e instanceof ApiError && e.status === 400 && isFormField(e.field)) {
    setFieldError(e.field, e.message)
  } else if (e instanceof ApiError && e.status === 409) {
    setFieldError('domains', e.message)
  } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
    formError.value = e.message
  } else {
    formError.value = 'Something went wrong. Try again.'
  }
}

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  const input = redirectValuesToInput(v)
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.host) update.mutate({ id: props.host.id, input }, done)
  else create.mutate(input, done)
})

function deleteHost() {
  if (!props.host) return
  formError.value = ''
  remove.mutate(props.host.id, { onSuccess: () => emit('close'), onError: showError })
}

function setCertificate(value: unknown) {
  const [kind, rest] = String(value ?? '').split(':')
  const id = rest === undefined ? null : Number(rest)
  setFieldValue('acmeResolverId', kind === 'acme' ? id : null)
  setFieldValue('customCertificateId', kind === 'custom' ? id : null)
  // Without a certificate there is no HTTPS to force.
  if (id === null) setFieldValue('forceHttps', false)
}

function setStatusCode(value: unknown) {
  setFieldValue('redirectStatusCode', Number(value) === 302 ? 302 : 301)
}

defineExpose({ dirty })
</script>

<template>
  <form class="flex min-h-0 flex-1 flex-col" novalidate @submit.prevent="onSubmit">
    <SheetHeader class="border-b p-6 pr-12">
      <SheetTitle>{{
        !canWrite ? 'Redirection Host' : host ? 'Edit Redirection Host' : 'Add Redirection Host'
      }}</SheetTitle>
      <SheetDescription>
        {{
          host
            ? 'Change where this host sends visitors.'
            : 'Send visitors of one or more domain names to another URL.'
        }}
      </SheetDescription>
    </SheetHeader>

    <ReadOnlyFieldset class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <StatusBox v-if="host && status" :status="status" />
      <FormSection
        title="Details"
        description="The domain names that redirect, and where visitors are sent."
      >
        <FormField v-slot="{ componentField }" name="domains">
          <FormItem>
            <FormLabel>Domain names</FormLabel>
            <FormControl>
              <DomainsInput v-bind="componentField" />
            </FormControl>
            <p class="text-muted-foreground text-sm">
              Type a name and press Enter, comma or space.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>

        <!-- The slashes in the placeholder are written as entities: vue-tsc loses the
             slot scope of an attribute value containing "//". -->
        <FormField v-slot="{ componentField }" name="redirectTarget">
          <FormItem>
            <FormLabel>Redirect to</FormLabel>
            <FormControl>
              <Input
                type="text"
                placeholder="https:&#47;&#47;new.example.com/base"
                autocomplete="off"
                v-bind="componentField"
              />
            </FormControl>
            <p class="text-muted-foreground text-sm">
              A full http or https URL, without a query string or fragment.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>

        <FormField v-slot="{ value }" name="redirectStatusCode">
          <FormItem>
            <FormLabel>Redirect type</FormLabel>
            <FormControl>
              <NativeSelect
                :model-value="String(value)"
                class="w-full"
                @update:model-value="setStatusCode"
              >
                <NativeSelectOption value="301">Permanent (301)</NativeSelectOption>
                <NativeSelectOption value="302">Temporary (302)</NativeSelectOption>
              </NativeSelect>
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>

        <FormField v-slot="{ value, handleChange }" name="redirectPreservePath">
          <FormItem class="flex items-center gap-3">
            <FormControl>
              <Switch :model-value="value" @update:model-value="handleChange" />
            </FormControl>
            <FormLabel>Preserve path</FormLabel>
          </FormItem>
        </FormField>

        <FormField v-slot="{ value, handleChange }" name="enabled">
          <FormItem class="flex items-center gap-3">
            <FormControl>
              <Switch :model-value="value" @update:model-value="handleChange" />
            </FormControl>
            <FormLabel>Enabled</FormLabel>
          </FormItem>
        </FormField>

        <ServedOnField :entrypoints="entrypoints" />
      </FormSection>

      <FormSection
        title="SSL"
        description="Redirect on HTTPS too, with a certificate that is issued automatically or one you uploaded."
      >
        <FormField name="acmeResolverId">
          <FormItem>
            <FormLabel>Certificate</FormLabel>
            <FormControl>
              <NativeSelect
                :model-value="certificateChoice"
                class="w-full"
                @update:model-value="setCertificate"
              >
                <NativeSelectOption value="">None</NativeSelectOption>
                <NativeSelectOptGroup
                  v-if="resolvers.length > 0 || unlistedResolverId !== null"
                  label="ACME resolvers"
                >
                  <NativeSelectOption v-for="r in resolvers" :key="r.id" :value="`acme:${r.id}`">
                    {{ resolverLabel(r) }}
                  </NativeSelectOption>
                  <NativeSelectOption
                    v-if="unlistedResolverId !== null"
                    :value="`acme:${unlistedResolverId}`"
                  >
                    Resolver {{ unlistedResolverId }}
                  </NativeSelectOption>
                </NativeSelectOptGroup>
                <NativeSelectOptGroup
                  v-if="certificates.length > 0 || unlistedCertificateId !== null"
                  label="Custom certificates"
                >
                  <NativeSelectOption
                    v-for="c in certificates"
                    :key="c.id"
                    :value="`custom:${c.id}`"
                  >
                    {{ certificateLabel(c) }}
                  </NativeSelectOption>
                  <NativeSelectOption
                    v-if="unlistedCertificateId !== null"
                    :value="`custom:${unlistedCertificateId}`"
                  >
                    Certificate {{ unlistedCertificateId }}
                  </NativeSelectOption>
                </NativeSelectOptGroup>
              </NativeSelect>
            </FormControl>
            <CertificateKeptNote v-if="resolverChanged" />
            <p
              v-if="noCertificateSources"
              class="text-muted-foreground text-sm"
              data-testid="no-resolvers"
            >
              There is no ACME resolver or custom certificate yet.
              <RouterLink to="/certificates" class="text-foreground underline underline-offset-2">
                Create one on the Certificates page
              </RouterLink>
              to redirect on HTTPS too.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
        <!-- A certificate error (uncovered domain) is about the select, not a second input. -->
        <FormField name="customCertificateId">
          <FormItem>
            <FormMessage />
          </FormItem>
        </FormField>

        <FormField v-slot="{ value, handleChange }" name="forceHttps">
          <FormItem class="flex items-start gap-3">
            <FormControl>
              <Switch
                :model-value="value"
                :disabled="!hasCertificate"
                @update:model-value="handleChange"
              />
            </FormControl>
            <div class="space-y-1">
              <FormLabel>Force HTTPS</FormLabel>
              <FormDescription>
                Redirects every HTTP request to the HTTPS address.
              </FormDescription>
            </div>
          </FormItem>
          <FormMessage />
        </FormField>
        <p v-if="!hasCertificate" class="text-muted-foreground text-sm">
          Force HTTPS needs a certificate.
        </p>
      </FormSection>

      <FormSection
        title="What will happen"
        description="What Traefik will do with this host, as the form stands."
        class="border-dashed"
      >
        <ul class="space-y-2 text-sm" data-testid="summary">
          <li v-for="line in summary" :key="line">{{ line }}</li>
        </ul>
      </FormSection>

      <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
    </ReadOnlyFieldset>

    <div class="flex items-center gap-2 border-t p-4">
      <Button
        v-if="host && canWrite"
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
        class="flex items-center gap-1.5 text-sm text-amber-600 dark:text-amber-400"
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
      title="Delete this redirection host?"
      :description="`Traefik stops redirecting ${host?.domains.join(', ')}. This cannot be undone.`"
      confirm-label="Delete host"
      cancel-label="Keep host"
      @confirm="deleteHost"
    />
  </form>
</template>
