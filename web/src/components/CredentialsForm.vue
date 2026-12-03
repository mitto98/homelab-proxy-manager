<script setup lang="ts">
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { ref } from 'vue'
import { z } from 'zod'
import { api, ApiError, type User } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import { Button } from '@/components/ui/button'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { statusKey } from '@/query'
import { newPassword } from '@/users/schema'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{ mode: 'setup' | 'login' }>()
const emit = defineEmits<{ done: [user: User] }>()

// Mirrors the Credentials (login) and NewCredentials (setup) schemas in
// api/openapi.yaml; the server stays the final validator. Login checks no
// length: a password set under an older, weaker rule must still sign in.
const username = z.string().trim().min(1, 'Enter a username').max(64, 'At most 64 characters')
const schema = toTypedSchema(
  props.mode === 'setup'
    ? z
        .object({ username, password: newPassword, confirm: z.string() })
        .refine((v) => v.password === v.confirm, {
          path: ['confirm'],
          message: 'Passwords do not match',
        })
    : z.object({ username, password: z.string().min(1, 'Enter your password') }),
)

const { handleSubmit, isSubmitting, setFieldError } = useForm({ validationSchema: schema })
const auth = useAuthStore()
const qc = useQueryClient()
const formError = ref('')

const mutation = useMutation({
  mutationFn: (values: { username: string; password: string }) =>
    props.mode === 'setup' ? api.setup(values) : api.login(values),
  onSuccess(user) {
    auth.setUser(user)
    if (props.mode === 'setup') qc.setQueryData(statusKey, { setupRequired: false, version: '' })
    emit('done', user)
  },
  onError(e) {
    if (notifyNetworkError(e)) return
    if (
      e instanceof ApiError &&
      e.status === 400 &&
      (e.field === 'username' || e.field === 'password')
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
// it a second submit during that window validates the fields as they are by then.
const onSubmit = handleSubmit((values) => {
  formError.value = ''
  mutation.mutate({ username: values.username, password: values.password })
})
</script>

<template>
  <form class="grid gap-4" novalidate @submit.prevent="onSubmit">
    <FormField v-slot="{ componentField }" name="username">
      <FormItem>
        <FormLabel>Username</FormLabel>
        <FormControl>
          <Input type="text" autocomplete="username" autofocus v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>
    <FormField v-slot="{ componentField }" name="password">
      <FormItem>
        <FormLabel>Password</FormLabel>
        <FormControl>
          <Input
            type="password"
            :autocomplete="mode === 'setup' ? 'new-password' : 'current-password'"
            v-bind="componentField"
          />
        </FormControl>
        <p v-if="mode === 'setup'" class="text-muted-foreground text-sm">At least 12 characters.</p>
        <FormMessage />
      </FormItem>
    </FormField>
    <FormField v-if="mode === 'setup'" v-slot="{ componentField }" name="confirm">
      <FormItem>
        <FormLabel>Confirm password</FormLabel>
        <FormControl>
          <Input type="password" autocomplete="new-password" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>
    <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
    <Button type="submit" :disabled="isSubmitting || mutation.isPending.value">
      {{ mode === 'setup' ? 'Create admin' : 'Sign in' }}
    </Button>
  </form>
</template>
