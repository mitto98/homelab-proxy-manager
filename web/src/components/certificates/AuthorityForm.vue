<script setup lang="ts">
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import { ApiError } from '@/api/client'
import { useGenerateAuthority, useUploadAuthority } from '@/certificates/queries'
import { generateAuthoritySchema, uploadAuthoritySchema } from '@/certificates/authoritySchema'
import { Button } from '@/components/ui/button'
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { notifyNetworkError } from '@/toasts'

// "generate" makes a new root CA; "upload" takes an existing certificate and key.
const props = defineProps<{ mode: 'generate' | 'upload' }>()
const emit = defineEmits<{ close: [] }>()

const generating = props.mode === 'generate'
const { handleSubmit, isSubmitting, setFieldError } = useForm({
  validationSchema: toTypedSchema(generating ? generateAuthoritySchema : uploadAuthoritySchema),
  initialValues: generating
    ? { name: '', commonName: '', validityYears: 10 }
    : { name: '', certificatePem: '', privateKey: '' },
})
const generate = useGenerateAuthority()
const upload = useUploadAuthority()
const busy = computed(
  () => isSubmitting.value || generate.isPending.value || upload.isPending.value,
)
const formError = ref('')

const fields = ['name', 'commonName', 'validityYears', 'certificatePem', 'privateKey'] as const
type Field = (typeof fields)[number]
function isField(f: string | undefined): f is Field {
  return (fields as readonly string[]).includes(f ?? '')
}

function showError(e: unknown) {
  if (notifyNetworkError(e)) return
  if (e instanceof ApiError && (e.status === 400 || e.status === 409) && isField(e.field)) {
    setFieldError(e.field, e.message)
  } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
    formError.value = e.message
  } else {
    formError.value = 'Something went wrong. Try again.'
  }
}

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (generating) generate.mutate(v as never, done)
  else upload.mutate(v as never, done)
})
</script>

<template>
  <form class="grid gap-4" novalidate @submit.prevent="onSubmit">
    <DialogHeader>
      <DialogTitle>{{
        generating ? 'Create a certificate authority' : 'Upload a certificate authority'
      }}</DialogTitle>
      <DialogDescription>
        {{
          generating
            ? 'The Panel generates a root certificate and key. The key never leaves the Panel; download the certificate and install it on the devices that should trust what you issue.'
            : 'An existing CA certificate and its unencrypted private key, in PEM. The key is stored encrypted and never shown again.'
        }}
      </DialogDescription>
    </DialogHeader>

    <FormField v-slot="{ componentField }" name="name">
      <FormItem>
        <FormLabel>Name</FormLabel>
        <FormControl>
          <Input type="text" placeholder="Home lab CA" autocomplete="off" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <template v-if="generating">
      <FormField v-slot="{ componentField }" name="commonName">
        <FormItem>
          <FormLabel>Common name</FormLabel>
          <FormControl>
            <Input
              type="text"
              placeholder="Home Lab Root CA"
              autocomplete="off"
              v-bind="componentField"
            />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>
      <FormField v-slot="{ componentField }" name="validityYears">
        <FormItem>
          <FormLabel>Valid for (years)</FormLabel>
          <FormControl>
            <Input type="number" min="1" max="30" v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>
    </template>
    <template v-else>
      <FormField v-slot="{ componentField }" name="certificatePem">
        <FormItem>
          <FormLabel>CA certificate (PEM)</FormLabel>
          <FormControl>
            <Textarea
              rows="6"
              spellcheck="false"
              placeholder="-----BEGIN CERTIFICATE-----"
              v-bind="componentField"
            />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>
      <FormField v-slot="{ componentField }" name="privateKey">
        <FormItem>
          <FormLabel>CA private key (PEM)</FormLabel>
          <FormControl>
            <Textarea
              rows="5"
              spellcheck="false"
              autocomplete="off"
              placeholder="-----BEGIN PRIVATE KEY-----"
              v-bind="componentField"
            />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>
    </template>

    <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>

    <DialogFooter>
      <Button type="button" variant="outline" :disabled="busy" @click="emit('close')"
        >Cancel</Button
      >
      <Button type="submit" :disabled="busy">{{ generating ? 'Create CA' : 'Upload CA' }}</Button>
    </DialogFooter>
  </form>
</template>
