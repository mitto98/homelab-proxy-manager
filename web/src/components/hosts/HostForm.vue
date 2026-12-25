<script setup lang="ts">
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { challengeLabel } from '@/acme/schema'
import { expiryOf } from '@/certificates/schema'
import { useResolversQuery } from '@/acme/queries'
import { useCertificatesQuery } from '@/certificates/queries'
import { useAccessListsQuery } from '@/accesslists/queries'
import { useEntrypointsQuery } from '@/entrypoints/queries'
import ServedOnField from '@/components/entrypoints/ServedOnField.vue'
import { newHostEntrypointIds } from '@/entrypoints/schema'
import { isUnrestricted, NO_RESTRICTION } from '@/accesslists/schema'
import { ApiError, type Host } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import type { StatusView } from '@/hosts/status'
import StatusBox from '@/components/hosts/StatusBox.vue'
import CertificateKeptNote from '@/components/certificates/CertificateKeptNote.vue'
import FormSection from '@/components/FormSection.vue'
import DomainsInput from '@/components/hosts/DomainsInput.vue'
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
import { useCreateHost, useDeleteHost, useUpdateHost } from '@/hosts/queries'
import {
  formValuesToInput,
  hostFormFields,
  hostFormSchema,
  hostToFormValues,
  type HostFormField,
} from '@/hosts/schema'
import { describeHost } from '@/hosts/summary'
import { hasWildcard, missingApexes } from '@/hosts/wildcard'

// `status` is the live status of the host being edited (null when adding).
const props = defineProps<{ host: Host | null; status?: StatusView | null }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

// Viewers open the form to read it: fields disabled, no Save or Delete.
const canWrite = useCanWrite()

const { handleSubmit, isSubmitting, setFieldError, setFieldValue, resetField, meta, values } =
  useForm({
    validationSchema: toTypedSchema(hostFormSchema),
    initialValues: hostToFormValues(props.host),
    // The skip-verify switch is only rendered for https. Without this, unmounting
    // it would drop its value and the schema would reject the missing boolean.
    keepValuesOnUnmount: true,
  })

const create = useCreateHost()
const update = useUpdateHost()
const remove = useDeleteHost()
// isSubmitting covers the async validation before the mutation starts, so a
// second Save in that window cannot validate fields edited since the first.
const saving = computed(
  () => isSubmitting.value || create.isPending.value || update.isPending.value,
)
const busy = computed(() => saving.value || remove.isPending.value)

// Save needs something to save: vee-validate compares against the initial
// values, so reverting every change makes the form clean again.
const dirty = computed(() => meta.value.dirty)
// The resolvers fill the certificate select and name the authority in the
// summary. They share a query key with the Certificates page, so a change
// there shows up here.
const resolversQuery = useResolversQuery()
const allResolvers = computed(() => resolversQuery.data.value ?? [])
// A wildcard domain can only be certified through the DNS challenge, so while the
// host has one the select offers DNS resolvers (and no custom certificates). The
// resolver already chosen stays listed, so the select never blanks silently; the
// message below it says what is wrong and the server refuses the save.
const wildcard = computed(() => hasWildcard(values.domains ?? []))
const resolvers = computed(() =>
  wildcard.value
    ? allResolvers.value.filter((r) => r.challenge === 'dns' || r.id === values.acmeResolverId)
    : allResolvers.value,
)
const wildcardNeedsDns = computed(
  () =>
    wildcard.value &&
    (values.customCertificateId != null ||
      (values.acmeResolverId != null &&
        allResolvers.value.find((r) => r.id === values.acmeResolverId)?.challenge !== 'dns')),
)
const apexSuggestions = computed(() => missingApexes(values.domains ?? []))
function addDomain(d: string) {
  setFieldValue('domains', [...(values.domains ?? []), d])
}
const certificatesQuery = useCertificatesQuery()
const certificates = computed(() => certificatesQuery.data.value ?? [])
const noCertificateSources = computed(
  () =>
    resolversQuery.isSuccess.value &&
    certificatesQuery.isSuccess.value &&
    allResolvers.value.length === 0 &&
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
const unlistedCertificateId = computed(() => {
  const id = values.customCertificateId
  return id != null && !certificates.value.some((c) => c.id === id) ? id : null
})
// The Access Lists fill the Access select; they share a query key with the
// Access Lists page.
const accessListsQuery = useAccessListsQuery()
const accessLists = computed(() => accessListsQuery.data.value ?? [])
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
const noAccessLists = computed(
  () => accessListsQuery.isSuccess.value && accessLists.value.length === 0,
)
const selectedList = computed(() => accessLists.value.find((l) => l.id === values.accessListId))
const unlistedListId = computed(() => {
  const id = values.accessListId
  return id != null && !accessLists.value.some((l) => l.id === id) ? id : null
})
const summary = computed(() =>
  describeHost(values, allResolvers.value, certificates.value, accessLists.value),
)
// A host may refer to a resolver the list does not (yet) contain, for example
// while it loads; keep the select showing it instead of silently showing "None".
const unlistedResolverId = computed(() => {
  const id = values.acmeResolverId
  return id != null && !allResolvers.value.some((r) => r.id === id) ? id : null
})
function certificateLabel(c: { name: string; domains: string[]; notAfter: string }) {
  return `${c.name} (${c.domains.join(', ')}, ${expiryOf(c.notAfter).label})`
}
function resolverLabel(r: {
  name: string
  challenge: 'http' | 'tls' | 'dns'
  useStaging: boolean
}) {
  return `${r.name} (${challengeLabel(r.challenge)}${r.useStaging ? ', staging' : ''})`
}
const formError = ref('')
const confirmDelete = ref(false)

function isFormField(field: string | undefined): field is HostFormField {
  return (hostFormFields as readonly string[]).includes(field ?? '')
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
  const input = formValuesToInput(v)
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.host) update.mutate({ id: props.host.id, input }, done)
  else create.mutate(input, done)
})

function deleteHost() {
  if (!props.host) return
  formError.value = ''
  remove.mutate(props.host.id, { onSuccess: () => emit('close'), onError: showError })
}

function setScheme(value: unknown) {
  setFieldValue('upstreamScheme', value as 'http' | 'https')
  // Skipping verification only means something for https.
  if (value === 'http') setFieldValue('upstreamSkipTlsVerify', false)
}

function setCertificate(value: unknown) {
  const [kind, rest] = String(value ?? '').split(':')
  const id = rest === undefined ? null : Number(rest)
  setFieldValue('acmeResolverId', kind === 'acme' ? id : null)
  setFieldValue('customCertificateId', kind === 'custom' ? id : null)
  // Without a certificate there is no HTTPS to force or pin.
  if (id === null) {
    setFieldValue('forceHttps', false)
    setFieldValue('hstsEnabled', false)
    setFieldValue('hstsIncludeSubdomains', false)
  }
}

function setAccessList(value: unknown) {
  setFieldValue('accessListId', value === '' || value == null ? null : Number(value))
}

function setHsts(on: boolean) {
  setFieldValue('hstsEnabled', on)
  if (!on) setFieldValue('hstsIncludeSubdomains', false)
}

defineExpose({ dirty })
</script>

<template>
  <form class="flex min-h-0 flex-1 flex-col" novalidate @submit.prevent="onSubmit">
    <SheetHeader class="border-b p-6 pr-12">
      <SheetTitle>{{
        !canWrite ? 'Proxy Host' : host ? 'Edit Proxy Host' : 'Add Proxy Host'
      }}</SheetTitle>
      <SheetDescription>
        {{
          host
            ? 'Change where this host sends requests.'
            : 'Forward one or more domain names to a service on your network.'
        }}
      </SheetDescription>
    </SheetHeader>

    <ReadOnlyFieldset class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <!-- The most important thing about a failing host goes first. -->
      <StatusBox v-if="host && status" :status="status" />
      <FormSection
        title="Details"
        description="The public names, and the service that answers for them."
      >
        <FormField v-slot="{ componentField }" name="domains">
          <FormItem>
            <FormLabel>Domain names</FormLabel>
            <FormControl>
              <DomainsInput v-bind="componentField" />
            </FormControl>
            <p class="text-muted-foreground text-sm">
              Type a name and press Enter, comma or space. A wildcard such as *.example.com matches
              one label in front of the domain.
            </p>
            <!-- The wildcard does not match the bare domain; suggest it, never force it. -->
            <p
              v-for="apex in apexSuggestions"
              :key="apex"
              class="text-sm"
              data-testid="apex-suggestion"
            >
              *.{{ apex }} does not cover {{ apex }} itself.
              <Button type="button" variant="link" class="h-auto p-0" @click="addDomain(apex)">
                Also add {{ apex }}
              </Button>
            </p>
            <FormMessage />
          </FormItem>
        </FormField>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-[7rem_minmax(0,1fr)_6.5rem]">
          <FormField v-slot="{ value }" name="upstreamScheme">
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
          <FormField v-slot="{ componentField }" name="upstreamHost">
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
          <FormField v-slot="{ componentField }" name="upstreamPort">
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
          v-if="values.upstreamScheme === 'https'"
          v-slot="{ value, handleChange }"
          name="upstreamSkipTlsVerify"
        >
          <FormItem class="flex items-center gap-3">
            <FormControl>
              <Switch :model-value="value" @update:model-value="handleChange" />
            </FormControl>
            <FormLabel>Skip upstream TLS verification</FormLabel>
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
        description="Serve this host over HTTPS with a certificate that is issued and renewed automatically, or one you uploaded."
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
                  v-if="!wildcard && (certificates.length > 0 || unlistedCertificateId !== null)"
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
            <p
              v-if="wildcard"
              class="text-sm"
              :class="wildcardNeedsDns ? 'text-destructive' : 'text-muted-foreground'"
              data-testid="wildcard-note"
            >
              A wildcard domain needs an ACME resolver that uses the DNS-01 challenge.
              <template v-if="resolvers.length === 0">
                There is none yet:
                <RouterLink to="/certificates" class="text-foreground underline underline-offset-2">
                  create one on the Certificates page
                </RouterLink>
                (it needs a DNS provider in Settings).
              </template>
            </p>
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
              to serve this host over HTTPS.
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

        <FormField v-slot="{ value }" name="hstsEnabled">
          <FormItem class="flex items-start gap-3">
            <FormControl>
              <Switch
                :model-value="value"
                :disabled="!hasCertificate"
                @update:model-value="setHsts"
              />
            </FormControl>
            <div class="space-y-1">
              <FormLabel>HSTS</FormLabel>
              <FormDescription>
                Tells browsers to use only HTTPS for this host for one year. Browsers remember it
                even if you turn it off, so check that HTTPS works first.
              </FormDescription>
            </div>
          </FormItem>
          <FormMessage />
        </FormField>

        <FormField v-slot="{ value, handleChange }" name="hstsIncludeSubdomains">
          <FormItem class="flex items-start gap-3">
            <FormControl>
              <Switch
                :model-value="value"
                :disabled="!hasCertificate || !values.hstsEnabled"
                @update:model-value="handleChange"
              />
            </FormControl>
            <div class="space-y-1">
              <FormLabel>Include subdomains</FormLabel>
              <FormDescription>
                Applies HSTS to every subdomain of this host's domains too, including ones not
                managed here. Turn it on only if they all work over HTTPS.
              </FormDescription>
            </div>
          </FormItem>
          <FormMessage />
        </FormField>
        <p v-if="!hasCertificate" class="text-muted-foreground text-sm">
          Force HTTPS and HSTS need a certificate.
        </p>
      </FormSection>

      <FormSection
        title="Access"
        description="Restrict who may reach this host with an Access List: allowed addresses, and sign-in."
      >
        <FormField v-slot="{ value }" name="accessListId">
          <FormItem>
            <FormLabel>Access List</FormLabel>
            <FormControl>
              <NativeSelect
                :model-value="value == null ? '' : String(value)"
                class="w-full"
                @update:model-value="setAccessList"
              >
                <NativeSelectOption value="">None (open to everyone)</NativeSelectOption>
                <NativeSelectOption v-for="l in accessLists" :key="l.id" :value="String(l.id)">
                  {{ l.name }}
                </NativeSelectOption>
                <NativeSelectOption v-if="unlistedListId !== null" :value="String(unlistedListId)">
                  Access List {{ unlistedListId }}
                </NativeSelectOption>
              </NativeSelect>
            </FormControl>
            <p
              v-if="selectedList && isUnrestricted(selectedList)"
              class="text-sm text-amber-700 dark:text-amber-400"
              data-testid="empty-list-warning"
            >
              {{ NO_RESTRICTION }}
            </p>
            <p v-if="noAccessLists" class="text-muted-foreground text-sm" data-testid="no-lists">
              There is no Access List yet.
              <RouterLink to="/access-lists" class="text-foreground underline underline-offset-2">
                Create one on the Access Lists page
              </RouterLink>
              to restrict this host.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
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
      title="Delete this proxy host?"
      :description="`Traefik stops routing ${host?.domains.join(', ')}. This cannot be undone.`"
      confirm-label="Delete host"
      cancel-label="Keep host"
      @confirm="deleteHost"
    />
  </form>
</template>
