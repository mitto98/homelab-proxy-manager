<script setup lang="ts">
import { useMutation } from '@tanstack/vue-query'
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { ref } from 'vue'
import { api, ApiError } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import { Button } from '@/components/ui/button'
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { useNoticesStore } from '@/stores/notices'
import { changePasswordSchema } from '@/users/schema'

const emit = defineEmits<{ close: [] }>()

const notices = useNoticesStore()
const { handleSubmit, isSubmitting, setFieldError } = useForm({
  validationSchema: toTypedSchema(changePasswordSchema),
  initialValues: { currentPassword: '', newPassword: '', confirm: '' },
})
const formError = ref('')

const mutation = useMutation({
  mutationFn: api.changeOwnPassword,
  onSuccess() {
    notices.show('Password changed. Your other sessions were signed out.')
    emit('close')
  },
  onError(e) {
    if (notifyNetworkError(e)) return
    // A wrong current password is a 400 on that field (a 401 would mean "signed out").
    if (
      e instanceof ApiError &&
      e.status === 400 &&
      (e.field === 'currentPassword' || e.field === 'newPassword')
    ) {
      setFieldError(e.field, e.message)
    } else if (e instanceof ApiError && e.status !== 0 && e.status < 500) {
      formError.value = e.message
    } else {
      formError.value = 'Something went wrong. Try again.'
    }
  },
})

// isSubmitting covers the async validation before the mutation starts; without
// it a second submit in that window validates the fields as they are by then.
const onSubmit = handleSubmit((v) => {
  formError.value = ''
  mutation.mutate({ currentPassword: v.currentPassword, newPassword: v.newPassword })
})
</script>

<template>
  <form class="grid gap-4" novalidate @submit.prevent="onSubmit">
    <DialogHeader>
      <DialogTitle>Change your password</DialogTitle>
      <DialogDescription>
        Other devices where you are signed in are signed out. This one stays.
      </DialogDescription>
    </DialogHeader>
    <FormField v-slot="{ componentField }" name="currentPassword">
      <FormItem>
        <FormLabel>Current password</FormLabel>
        <FormControl>
          <Input type="password" autocomplete="current-password" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>
    <FormField v-slot="{ componentField }" name="newPassword">
      <FormItem>
        <FormLabel>New password</FormLabel>
        <FormControl>
          <Input type="password" autocomplete="new-password" v-bind="componentField" />
        </FormControl>
        <p class="text-muted-foreground text-sm">At least 12 characters.</p>
        <FormMessage />
      </FormItem>
    </FormField>
    <FormField v-slot="{ componentField }" name="confirm">
      <FormItem>
        <FormLabel>Confirm new password</FormLabel>
        <FormControl>
          <Input type="password" autocomplete="new-password" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>
    <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
    <DialogFooter>
      <Button type="button" variant="outline" @click="emit('close')">Cancel</Button>
      <Button type="submit" :disabled="isSubmitting || mutation.isPending.value">
        Change password
      </Button>
    </DialogFooter>
  </form>
</template>
