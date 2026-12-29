<script setup lang="ts">
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import { ApiError, type CustomCertificate } from '@/api/client'
import { useReissueCertificate } from '@/certificates/queries'
import { reissueSchema } from '@/certificates/authoritySchema'
import { Button } from '@/components/ui/button'
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { notifyNetworkError } from '@/toasts'

const props = defineProps<{ certificate: CustomCertificate }>()
const emit = defineEmits<{ close: [] }>()

const { handleSubmit, isSubmitting, setFieldError } = useForm({
  validationSchema: toTypedSchema(reissueSchema),
  initialValues: { validityDays: 90 },
})
const reissue = useReissueCertificate()
const busy = computed(() => isSubmitting.value || reissue.isPending.value)
const formError = ref('')

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  reissue.mutate(
    { id: props.certificate.id, validityDays: v.validityDays },
    {
      onSuccess: () => emit('close'),
      onError(e) {
        if (notifyNetworkError(e)) return
        if (e instanceof ApiError && e.status === 400 && e.field === 'validityDays') {
          setFieldError('validityDays', e.message)
        } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
          formError.value = e.message
        } else {
          formError.value = 'Something went wrong. Try again.'
        }
      },
    },
  )
})
</script>

<template>
  <form class="grid gap-4" novalidate @submit.prevent="onSubmit">
    <DialogHeader>
      <DialogTitle>Reissue {{ certificate.name }}</DialogTitle>
      <DialogDescription>
        The authority signs a new certificate with a new key for the same domains and IP addresses.
        Hosts keep using it without changes; on other devices, install it again.
      </DialogDescription>
    </DialogHeader>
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
      <Button type="submit" :disabled="busy">Reissue</Button>
    </DialogFooter>
  </form>
</template>
