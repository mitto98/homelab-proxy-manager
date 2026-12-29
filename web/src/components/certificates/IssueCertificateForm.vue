<script setup lang="ts">
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import { ApiError, type CertificateAuthority } from '@/api/client'
import { useIssueCertificate } from '@/certificates/queries'
import { issueCertificateSchema, splitDomains } from '@/certificates/authoritySchema'
import { Button } from '@/components/ui/button'
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { notifyNetworkError } from '@/toasts'

const props = defineProps<{ authority: CertificateAuthority }>()
const emit = defineEmits<{ close: [] }>()

const { handleSubmit, isSubmitting, setFieldError } = useForm({
  validationSchema: toTypedSchema(issueCertificateSchema),
  initialValues: { name: '', domains: '', validityDays: 90 },
})
const issue = useIssueCertificate()
const busy = computed(() => isSubmitting.value || issue.isPending.value)
const formError = ref('')

const fields = ['name', 'domains', 'validityDays'] as const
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
  issue.mutate(
    {
      authorityId: props.authority.id,
      input: { name: v.name, domains: splitDomains(v.domains), validityDays: v.validityDays },
    },
    { onSuccess: () => emit('close'), onError: showError },
  )
})
</script>

<template>
  <form class="grid gap-4" novalidate @submit.prevent="onSubmit">
    <DialogHeader>
      <DialogTitle>Issue a certificate</DialogTitle>
      <DialogDescription>
        Signed by {{ authority.name }}. It is saved as a custom certificate: pick it in a host's
        HTTPS settings, or download it to install it on another device. It is not renewed
        automatically; reissue it before it expires.
      </DialogDescription>
    </DialogHeader>

    <FormField v-slot="{ componentField }" name="name">
      <FormItem>
        <FormLabel>Name</FormLabel>
        <FormControl>
          <Input
            type="text"
            placeholder="nas.home.lan"
            autocomplete="off"
            v-bind="componentField"
          />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>
    <FormField v-slot="{ componentField }" name="domains">
      <FormItem>
        <FormLabel>Domains or IP addresses</FormLabel>
        <FormControl>
          <Textarea
            rows="3"
            spellcheck="false"
            placeholder="nas.home.lan&#10;*.apps.home.lan&#10;192.168.1.10"
            v-bind="componentField"
          />
        </FormControl>
        <p class="text-muted-foreground text-sm">
          One per line or separated by commas. Wildcards such as *.home.lan are allowed.
        </p>
        <FormMessage />
      </FormItem>
    </FormField>
    <FormField v-slot="{ componentField }" name="validityDays">
      <FormItem>
        <FormLabel>Valid for (days)</FormLabel>
        <FormControl>
          <Input type="number" min="1" max="825" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>

    <DialogFooter>
      <Button type="button" variant="outline" :disabled="busy" @click="emit('close')"
        >Cancel</Button
      >
      <Button type="submit" :disabled="busy">Issue certificate</Button>
    </DialogFooter>
  </form>
</template>
