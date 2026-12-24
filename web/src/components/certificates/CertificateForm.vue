<script setup lang="ts">
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import { ApiError, type CustomCertificate } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import {
  useCreateCertificate,
  useDeleteCertificate,
  useUpdateCertificate,
} from '@/certificates/queries'
import {
  certificateFormFields,
  certificateFormSchema,
  certificateToFormValues,
  certificateValuesToCreate,
  certificateValuesToUpdate,
  expiryDate,
  type CertificateFormField,
} from '@/certificates/schema'
import ExpiryBadge from '@/components/certificates/ExpiryBadge.vue'
import FormSection from '@/components/FormSection.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import { Button } from '@/components/ui/button'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Textarea } from '@/components/ui/textarea'

const props = defineProps<{ certificate: CustomCertificate | null }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

// Viewers open the form to read it: fields disabled, no Save or Delete.
const canWrite = useCanWrite()

const { handleSubmit, isSubmitting, setFieldError, meta, values } = useForm({
  validationSchema: toTypedSchema(certificateFormSchema),
  initialValues: certificateToFormValues(props.certificate),
})

const create = useCreateCertificate()
const update = useUpdateCertificate()
const remove = useDeleteCertificate()
const saving = computed(
  () => isSubmitting.value || create.isPending.value || update.isPending.value,
)
const busy = computed(() => saving.value || remove.isPending.value)
const dirty = computed(() => meta.value.dirty)
const formError = ref('')
// Domains that block a deletion, or that a replacement would leave uncovered.
const blockedBy = ref<string[]>([])
const blockedHint = ref('')
const confirmDelete = ref(false)

function isFormField(field: string | undefined): field is CertificateFormField {
  return (certificateFormFields as readonly string[]).includes(field ?? '')
}

// The server is the final validator. A 400 names the field it is about; a 409
// is a taken name (on `name`) or hosts the new certificate would not cover
// (named in the form, since their domains are not an input of this form).
function showError(e: unknown) {
  // No answer at all: a toast says so and the form keeps its input.
  if (notifyNetworkError(e)) return
  if (e instanceof ApiError && (e.status === 400 || e.status === 409) && isFormField(e.field)) {
    setFieldError(e.field, e.message)
    if (e.status === 409 && e.domains?.length) {
      blockedBy.value = e.domains
      blockedHint.value = 'Hosts that use this certificate with these domains:'
    }
  } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
    formError.value = e.message
  } else {
    formError.value = 'Something went wrong. Try again.'
  }
}

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  blockedBy.value = []
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.certificate) {
    update.mutate({ id: props.certificate.id, input: certificateValuesToUpdate(v) }, done)
  } else if (v.privateKey.trim() === '') {
    setFieldError('privateKey', 'Paste the private key')
  } else {
    create.mutate(certificateValuesToCreate(v), done)
  }
})

// A refused deletion (409) keeps the form open and names the hosts to fix first.
function deleteCertificate() {
  if (!props.certificate) return
  formError.value = ''
  blockedBy.value = []
  remove.mutate(props.certificate.id, {
    onSuccess: () => emit('close'),
    onError(e) {
      if (e instanceof ApiError && e.status === 409) {
        formError.value = 'This certificate is still used and cannot be deleted.'
        blockedHint.value = 'Change or delete these hosts first:'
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
        !canWrite
          ? 'Custom certificate'
          : certificate
            ? 'Edit custom certificate'
            : 'Add custom certificate'
      }}</SheetTitle>
      <SheetDescription>
        A certificate and private key you got elsewhere. It is not renewed automatically.
      </SheetDescription>
    </SheetHeader>

    <ReadOnlyFieldset class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <FormSection title="Details" description="How this certificate is named in the host form.">
        <FormField v-slot="{ componentField }" name="name">
          <FormItem>
            <FormLabel>Name</FormLabel>
            <FormControl>
              <Input
                type="text"
                placeholder="wildcard example.com"
                autocomplete="off"
                v-bind="componentField"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <div v-if="certificate" class="space-y-1 text-sm" data-testid="certificate-facts">
          <p>
            <span class="text-muted-foreground">Domains: </span>{{ certificate.domains.join(', ') }}
          </p>
          <p class="flex flex-wrap items-center gap-2">
            <span class="text-muted-foreground">Expires: </span>
            {{ expiryDate(certificate.notAfter) }}
            <ExpiryBadge :not-after="certificate.notAfter" />
          </p>
        </div>
      </FormSection>

      <FormSection
        title="Certificate"
        description="The server certificate first, then its intermediates, in PEM. The domains and the expiry are read from it."
      >
        <FormField v-slot="{ componentField }" name="certificatePem">
          <FormItem>
            <FormLabel>Certificate (PEM)</FormLabel>
            <FormControl>
              <Textarea
                rows="8"
                spellcheck="false"
                placeholder="-----BEGIN CERTIFICATE-----"
                v-bind="componentField"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection
        title="Private key"
        description="Unencrypted, in PEM. It is stored encrypted and never shown again."
      >
        <FormField v-slot="{ componentField }" name="privateKey">
          <FormItem>
            <FormLabel>Private key (PEM)</FormLabel>
            <FormControl>
              <Textarea
                rows="6"
                spellcheck="false"
                autocomplete="off"
                :placeholder="
                  certificate ? 'Leave empty to keep the stored key' : '-----BEGIN PRIVATE KEY-----'
                "
                v-bind="componentField"
              />
            </FormControl>
            <p v-if="certificate && !values.privateKey" class="text-muted-foreground text-sm">
              The stored key stays in use unless you paste a new one.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <div
        v-if="formError || blockedBy.length > 0"
        role="alert"
        class="text-destructive space-y-2 text-sm"
      >
        <p v-if="formError">{{ formError }}</p>
        <template v-if="blockedBy.length > 0">
          <p>{{ blockedHint }}</p>
          <ul class="list-disc pl-5" data-testid="blocked-by">
            <li v-for="d in blockedBy" :key="d">{{ d }}</li>
          </ul>
        </template>
      </div>
    </ReadOnlyFieldset>

    <div class="flex items-center gap-2 border-t p-4">
      <Button
        v-if="certificate && canWrite"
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
      title="Delete this certificate?"
      :description="`${certificate?.name} and its stored private key are removed. This cannot be undone.`"
      confirm-label="Delete certificate"
      cancel-label="Keep certificate"
      @confirm="deleteCertificate"
    />
  </form>
</template>
