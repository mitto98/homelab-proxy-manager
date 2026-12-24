<script setup lang="ts">
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useDnsSettingsQuery } from '@/dns/queries'
import { useCreateResolver, useDeleteResolver, useUpdateResolver } from '@/acme/queries'
import {
  challengeHelp,
  resolverFormFields,
  resolverFormSchema,
  resolverToFormValues,
  resolverValuesToInput,
  type ResolverFormField,
} from '@/acme/schema'
import { ApiError, type AcmeResolver } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import CertificateKeptNote from '@/components/certificates/CertificateKeptNote.vue'
import FormSection from '@/components/FormSection.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import { Button } from '@/components/ui/button'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'

const props = defineProps<{ resolver: AcmeResolver | null; defaultEmail: string }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

// Viewers open the form to read it: fields disabled, no Save or Delete.
const canWrite = useCanWrite()

const { handleSubmit, isSubmitting, setFieldError, setFieldValue, meta, values } = useForm({
  validationSchema: toTypedSchema(resolverFormSchema),
  initialValues: resolverToFormValues(props.resolver, props.defaultEmail),
})

// The DNS challenge needs the instance's DNS provider (Settings). An existing
// DNS resolver keeps its option even if the settings cannot be read.
const dnsSettings = useDnsSettingsQuery()
const dnsAvailable = computed(
  () => !!dnsSettings.data.value?.provider || props.resolver?.challenge === 'dns',
)

const create = useCreateResolver()
const update = useUpdateResolver()
const remove = useDeleteResolver()
const saving = computed(
  () => isSubmitting.value || create.isPending.value || update.isPending.value,
)
const busy = computed(() => saving.value || remove.isPending.value)

// Save needs something to save: vee-validate compares against the initial
// values, so reverting every change makes the form clean again.
const dirty = computed(() => meta.value.dirty)
const formError = ref('')
// The domains of the hosts that block a deletion (the server's 409), if any.
const blockedBy = ref<string[]>([])
const confirmDelete = ref(false)

function isFormField(field: string | undefined): field is ResolverFormField {
  return (resolverFormFields as readonly string[]).includes(field ?? '')
}

// The server is the final validator. A 400 names the field it is about, and a
// 409 on save is a name already taken; both show on the form's field. Any other
// failure is a message inside the form, which stays open with its input.
function showError(e: unknown) {
  // No answer at all: a toast says so and the form keeps its input.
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
  const input = resolverValuesToInput(v)
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.resolver) update.mutate({ id: props.resolver.id, input }, done)
  else create.mutate(input, done)
})

// A refused deletion (409) keeps the form open and names the hosts to fix first.
function deleteResolver() {
  if (!props.resolver) return
  formError.value = ''
  blockedBy.value = []
  remove.mutate(props.resolver.id, {
    onSuccess: () => emit('close'),
    onError(e) {
      if (e instanceof ApiError && e.status === 409) {
        formError.value = 'This resolver is still used and cannot be deleted.'
        blockedBy.value = e.domains ?? []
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
        !canWrite ? 'ACME Resolver' : resolver ? 'Edit ACME Resolver' : 'Add ACME Resolver'
      }}</SheetTitle>
      <SheetDescription>
        A saved way of getting free Let's Encrypt certificates automatically.
      </SheetDescription>
    </SheetHeader>

    <ReadOnlyFieldset class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <FormSection
        title="Details"
        description="How this resolver is named, and who Let's Encrypt contacts."
      >
        <FormField v-slot="{ componentField }" name="name">
          <FormItem>
            <FormLabel>Name</FormLabel>
            <FormControl>
              <Input
                type="text"
                placeholder="letsencrypt"
                autocomplete="off"
                v-bind="componentField"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ componentField }" name="email">
          <FormItem>
            <FormLabel>Contact email</FormLabel>
            <FormControl>
              <Input
                type="email"
                placeholder="you@example.com"
                autocomplete="off"
                v-bind="componentField"
              />
            </FormControl>
            <p class="text-muted-foreground text-sm">
              Let's Encrypt writes here if a certificate is about to expire.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection
        title="Challenge"
        description="How Let's Encrypt checks that you control the domain."
      >
        <FormField v-slot="{ value }" name="challenge">
          <FormItem>
            <FormLabel>Challenge method</FormLabel>
            <FormControl>
              <NativeSelect
                :model-value="value"
                @update:model-value="(v) => setFieldValue('challenge', v as 'http' | 'tls' | 'dns')"
              >
                <NativeSelectOption value="http">HTTP-01</NativeSelectOption>
                <NativeSelectOption value="tls">TLS-ALPN-01</NativeSelectOption>
                <NativeSelectOption value="dns" :disabled="!dnsAvailable">
                  DNS-01 (wildcards)
                </NativeSelectOption>
              </NativeSelect>
            </FormControl>
            <p class="text-muted-foreground text-sm" data-testid="challenge-help">
              {{ challengeHelp(values.challenge ?? 'http') }}
            </p>
            <p
              v-if="!dnsAvailable"
              class="text-muted-foreground text-sm"
              data-testid="dns-unavailable"
            >
              DNS-01 needs a DNS provider.
              <RouterLink to="/settings" class="text-foreground underline underline-offset-2">
                Set one up in Settings
              </RouterLink>
              first.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection
        title="Certificate authority"
        description="Use the staging authority while you test, to stay clear of rate limits."
      >
        <FormField v-slot="{ value, handleChange }" name="useStaging">
          <FormItem class="flex items-center gap-3">
            <FormControl>
              <Switch :model-value="value" @update:model-value="handleChange" />
            </FormControl>
            <FormLabel>Use the Let's Encrypt staging environment</FormLabel>
          </FormItem>
        </FormField>
        <p v-if="values.useStaging" class="text-sm text-amber-700 dark:text-amber-400">
          Staging certificates are not trusted by browsers.
        </p>
        <CertificateKeptNote v-if="resolver && values.useStaging !== resolver.useStaging" />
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
        v-if="resolver && canWrite"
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
      title="Delete this resolver?"
      :description="`${resolver?.name} is removed and Traefik restarts. Certificates it already issued stay valid until they expire. This cannot be undone.`"
      confirm-label="Delete resolver"
      cancel-label="Keep resolver"
      @confirm="deleteResolver"
    />
  </form>
</template>
