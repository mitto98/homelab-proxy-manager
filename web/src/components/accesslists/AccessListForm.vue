<script setup lang="ts">
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { toTypedSchema } from '@vee-validate/zod'
import { useFieldArray, useForm } from 'vee-validate'
import { computed, ref } from 'vue'
import {
  useCreateAccessList,
  useDeleteAccessList,
  useUpdateAccessList,
} from '@/accesslists/queries'
import {
  accessListFormFields,
  accessListFormSchema,
  accessListToFormValues,
  accessListValuesToInput,
  isUnrestricted,
  NO_RESTRICTION,
  type AccessListFormField,
  type UserRow,
} from '@/accesslists/schema'
import { ApiError, type AccessList } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import FormSection from '@/components/FormSection.vue'
import DomainsInput from '@/components/hosts/DomainsInput.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import { Button } from '@/components/ui/button'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'

const props = defineProps<{ list: AccessList | null }>()
// `close` means "leave the form": after a save, a delete or Cancel. Closing
// with unsaved input (Esc, overlay) is the sheet's business; it asks first.
const emit = defineEmits<{ close: [] }>()

// Viewers open the form to read it: fields disabled, no Save or Delete.
const canWrite = useCanWrite()

const { handleSubmit, isSubmitting, setFieldError, meta, values } = useForm({
  validationSchema: toTypedSchema(accessListFormSchema),
  initialValues: accessListToFormValues(props.list),
})
const { fields: userFields, push: pushUser, remove: removeUser } = useFieldArray<UserRow>('users')

const create = useCreateAccessList()
const update = useUpdateAccessList()
const remove = useDeleteAccessList()
const saving = computed(
  () => isSubmitting.value || create.isPending.value || update.isPending.value,
)
const busy = computed(() => saving.value || remove.isPending.value)

const dirty = computed(() => meta.value.dirty)
const formError = ref('')
// Errors the server names on the user rows as a whole (a duplicate username, a
// refused character); rows are an array, so they cannot hang off one field.
const usersError = ref('')
// The domains of the hosts that block a deletion (the server's 409), if any.
const blockedBy = ref<string[]>([])
const confirmDelete = ref(false)

const unrestricted = computed(() =>
  isUnrestricted({ users: values.users ?? [], rules: values.rules ?? [] }),
)

function isFormField(field: string | undefined): field is AccessListFormField {
  return (accessListFormFields as readonly string[]).includes(field ?? '')
}

// The server is the final validator. A 400 names the field it is about, and a
// 409 on save is a name already taken. Any other failure is a message inside
// the form, which stays open with its input.
function showError(e: unknown) {
  // No answer at all: a toast says so and the form keeps its input.
  if (notifyNetworkError(e)) return
  if (e instanceof ApiError && (e.status === 400 || e.status === 409) && isFormField(e.field)) {
    if (e.field === 'users') usersError.value = e.message
    else setFieldError(e.field, e.message)
  } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
    formError.value = e.message
  } else {
    formError.value = 'Something went wrong. Try again.'
  }
}

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  usersError.value = ''
  const input = accessListValuesToInput(v)
  const done = { onSuccess: () => emit('close'), onError: showError }
  if (props.list) update.mutate({ id: props.list.id, input }, done)
  else create.mutate(input, done)
})

// A refused deletion (409) keeps the form open and names the hosts to fix first.
function deleteList() {
  if (!props.list) return
  formError.value = ''
  blockedBy.value = []
  remove.mutate(props.list.id, {
    onSuccess: () => emit('close'),
    onError(e) {
      if (e instanceof ApiError && e.status === 409) {
        formError.value = 'This Access List is still used and cannot be deleted.'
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
        !canWrite ? 'Access List' : list ? 'Edit Access List' : 'Add Access List'
      }}</SheetTitle>
      <SheetDescription>
        Restrict who may reach the hosts that use this list. When both parts are filled in, a
        request must pass both.
      </SheetDescription>
    </SheetHeader>

    <ReadOnlyFieldset class="bg-muted/40 flex-1 space-y-5 overflow-y-auto p-6">
      <FormSection
        title="Details"
        description="How this list is named when you pick it for a host."
      >
        <FormField v-slot="{ componentField }" name="name">
          <FormItem>
            <FormLabel>Name</FormLabel>
            <FormControl>
              <Input type="text" placeholder="Family" autocomplete="off" v-bind="componentField" />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection
        title="Allowed networks"
        description="Only requests from these addresses get through. Leave empty to allow every address."
      >
        <FormField v-slot="{ componentField }" name="rules">
          <FormItem>
            <FormLabel>Networks</FormLabel>
            <FormControl>
              <DomainsInput v-bind="componentField" placeholder="192.168.0.0/16, then Enter" />
            </FormControl>
            <p class="text-muted-foreground text-sm">
              CIDR ranges or single addresses, IPv4 or IPv6. There is no way to block an address:
              the list only allows.
            </p>
            <FormMessage />
          </FormItem>
        </FormField>
      </FormSection>

      <FormSection
        title="Users"
        description="Visitors must sign in with one of these accounts. Leave empty to ask for no password."
      >
        <ul class="space-y-3" data-testid="user-rows">
          <li
            v-for="(field, idx) in userFields"
            :key="field.key"
            class="grid grid-cols-[1fr_1fr_auto] items-start gap-2"
            :data-testid="`user-row-${idx}`"
          >
            <FormField v-slot="{ componentField }" :name="`users[${idx}].username`">
              <FormItem>
                <FormLabel class="sr-only">Username of user {{ idx + 1 }}</FormLabel>
                <FormControl>
                  <Input
                    type="text"
                    placeholder="Username"
                    autocomplete="off"
                    :disabled="field.value.existing"
                    v-bind="componentField"
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
            <FormField v-slot="{ componentField }" :name="`users[${idx}].password`">
              <FormItem>
                <FormLabel class="sr-only">Password of user {{ idx + 1 }}</FormLabel>
                <FormControl>
                  <Input
                    type="password"
                    :placeholder="field.value.existing ? 'Leave empty to keep' : 'Password'"
                    autocomplete="new-password"
                    v-bind="componentField"
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
            <Button
              v-if="canWrite"
              type="button"
              variant="ghost"
              size="sm"
              :aria-label="`Remove user ${field.value.username || idx + 1}`"
              @click="removeUser(idx)"
            >
              Remove
            </Button>
          </li>
        </ul>
        <p class="text-muted-foreground text-sm">
          Passwords are stored hashed and are never shown again. At least 12 characters. Basic
          authentication sends them with every request, so serve the host over HTTPS.
        </p>
        <p v-if="usersError" role="alert" class="text-destructive text-sm">{{ usersError }}</p>
        <Button
          v-if="canWrite"
          type="button"
          variant="outline"
          size="sm"
          @click="pushUser({ username: '', password: '', existing: false })"
        >
          Add user
        </Button>
      </FormSection>

      <p
        v-if="unrestricted"
        role="status"
        class="text-sm text-amber-600 dark:text-amber-400"
        data-testid="no-restriction"
      >
        {{ NO_RESTRICTION }}
      </p>

      <div v-if="formError" role="alert" class="text-destructive space-y-2 text-sm">
        <p>{{ formError }}</p>
        <template v-if="blockedBy.length > 0">
          <p>Change these hosts first:</p>
          <ul class="list-disc pl-5" data-testid="blocked-by">
            <li v-for="d in blockedBy" :key="d">{{ d }}</li>
          </ul>
        </template>
      </div>
    </ReadOnlyFieldset>

    <div class="flex items-center gap-2 border-t p-4">
      <Button
        v-if="list && canWrite"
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
      title="Delete this Access List?"
      :description="`${list?.name} and its users are removed. This cannot be undone.`"
      confirm-label="Delete list"
      cancel-label="Keep list"
      @confirm="deleteList"
    />
  </form>
</template>
