<script setup lang="ts">
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import { ApiError, type User } from '@/api/client'
import FormSection from '@/components/FormSection.vue'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { useAuthStore } from '@/stores/auth'
import { useCreateUser, useDeleteUser, useUpdateUser } from '@/users/queries'
import {
  createUserSchema,
  editUserSchema,
  userFormFields,
  userToFormValues,
  valuesToCreate,
  valuesToUpdate,
  type UserFormField,
} from '@/users/schema'

const props = defineProps<{ user: User | null }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

const auth = useAuthStore()
const editing = computed(() => props.user !== null)
const isSelf = computed(() => props.user !== null && props.user.id === auth.user?.id)

const { handleSubmit, isSubmitting, setFieldError, setFieldValue, meta } = useForm({
  validationSchema: toTypedSchema(props.user ? editUserSchema : createUserSchema),
  initialValues: userToFormValues(props.user),
})

const create = useCreateUser()
const update = useUpdateUser()
const remove = useDeleteUser()
const busy = computed(
  () =>
    isSubmitting.value ||
    create.isPending.value ||
    update.isPending.value ||
    remove.isPending.value,
)

// Save needs something to save: vee-validate compares against the initial
// values, so reverting every change makes the form clean again.
const dirty = computed(() => meta.value.dirty)
const formError = ref('')
const confirmDelete = ref(false)

function isFormField(field: string | undefined): field is UserFormField {
  return (userFormFields as readonly string[]).includes(field ?? '')
}

// A 400 names the field it is about, and so does a 409 on save (a taken
// username, or demoting the last admin on the role field). Anything else the
// server answers with is a message in the form; the form stays open with its input.
function showError(e: unknown) {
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
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.user) update.mutate({ id: props.user.id, input: valuesToUpdate(v) }, done)
  else create.mutate(valuesToCreate(v), done)
})

function deleteUser() {
  if (!props.user) return
  formError.value = ''
  remove.mutate(props.user.id, { onSuccess: () => emit('close'), onError: showError })
}

defineExpose({ dirty })
</script>

<template>
  <form class="flex min-h-0 flex-1 flex-col" novalidate @submit.prevent="onSubmit">
    <SheetHeader class="border-b p-6 pr-12">
      <SheetTitle>{{ user ? 'Edit User' : 'Add User' }}</SheetTitle>
      <SheetDescription>
        People who can sign in to the Panel. Admins change things; viewers only look.
      </SheetDescription>
    </SheetHeader>

    <div class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <FormSection title="Account" description="Who signs in and what they may do.">
        <FormField v-slot="{ componentField }" name="username">
          <FormItem>
            <FormLabel>Username</FormLabel>
            <FormControl>
              <Input type="text" autocomplete="off" :disabled="editing" v-bind="componentField" />
            </FormControl>
            <p v-if="editing" class="text-muted-foreground text-sm">
              A username cannot be changed.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ value }" name="role">
          <FormItem>
            <FormLabel>Role</FormLabel>
            <FormControl>
              <NativeSelect
                :model-value="value"
                @update:model-value="(v) => setFieldValue('role', v as 'admin' | 'viewer')"
              >
                <NativeSelectOption value="viewer">Viewer (read only)</NativeSelectOption>
                <NativeSelectOption value="admin">Admin (can change everything)</NativeSelectOption>
              </NativeSelect>
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection
        title="Password"
        :description="
          editing
            ? 'Leave empty to keep the current password. Setting one signs the user out everywhere.'
            : 'At least 12 characters. Tell the user; there is no email reset.'
        "
      >
        <FormField v-slot="{ componentField }" name="password">
          <FormItem>
            <FormLabel>{{ editing ? 'New password' : 'Password' }}</FormLabel>
            <FormControl>
              <Input type="password" autocomplete="new-password" v-bind="componentField" />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
    </div>

    <div class="flex items-center gap-2 border-t p-4">
      <Button
        v-if="user"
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
        <Button type="button" variant="outline" :disabled="busy" @click="emit('close')"
          >Cancel</Button
        >
        <Button type="submit" :disabled="!dirty || busy">Save</Button>
      </div>
    </div>

    <AlertDialog v-model:open="confirmDelete">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete this user?</AlertDialogTitle>
          <AlertDialogDescription>
            {{ user?.username }} is removed and signed out everywhere.
            <template v-if="isSelf"> This is your own account: you will be signed out. </template>
            This cannot be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Keep user</AlertDialogCancel>
          <AlertDialogAction @click="deleteUser">Delete user</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </form>
</template>
