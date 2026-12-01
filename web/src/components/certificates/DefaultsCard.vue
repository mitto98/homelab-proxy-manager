<script setup lang="ts">
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { toTypedSchema } from '@vee-validate/zod'
import { useForm } from 'vee-validate'
import { computed, ref, watch } from 'vue'
import { useUpdateSettings } from '@/acme/queries'
import {
  settingsFormFields,
  settingsFormSchema,
  settingsToFormValues,
  settingsValuesToInput,
  type SettingsFormField,
} from '@/acme/schema'
import { ApiError, type AcmeResolver, type Settings } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

const props = defineProps<{ settings: Settings; resolvers: AcmeResolver[] }>()

const { handleSubmit, isSubmitting, setFieldError, setFieldValue, resetForm, meta } = useForm({
  validationSchema: toTypedSchema(settingsFormSchema),
  initialValues: settingsToFormValues(props.settings),
})

// The stored settings can change under the form (deleting the default resolver
// clears it on the server); show what is stored and treat it as the clean state.
watch(
  () => props.settings,
  (s) => resetForm({ values: settingsToFormValues(s) }),
)

const update = useUpdateSettings()
const canWrite = useCanWrite()
const busy = computed(() => isSubmitting.value || update.isPending.value)
const dirty = computed(() => meta.value.dirty)
const formError = ref('')
const saved = ref(false)

function isFormField(field: string | undefined): field is SettingsFormField {
  return (settingsFormFields as readonly string[]).includes(field ?? '')
}

const onSubmit = handleSubmit((v) => {
  formError.value = ''
  saved.value = false
  update.mutate(settingsValuesToInput(v), {
    onSuccess: () => (saved.value = true),
    onError(e) {
      if (notifyNetworkError(e)) return
      if (e instanceof ApiError && e.status === 400 && isFormField(e.field)) {
        setFieldError(e.field, e.message)
      } else if (e instanceof ApiError && e.status >= 400 && e.status < 500) {
        formError.value = e.message
      } else {
        formError.value = 'Something went wrong. Try again.'
      }
    },
  })
})
</script>

<template>
  <Card>
    <CardHeader>
      <CardTitle>Defaults</CardTitle>
      <CardDescription>
        Saved time for later: the email is pre-filled in new resolvers and the resolver is
        pre-selected for new hosts. Changing them never restarts Traefik.
      </CardDescription>
    </CardHeader>
    <CardContent>
      <form class="space-y-4" novalidate @submit.prevent="onSubmit" @input="saved = false">
        <ReadOnlyFieldset class="grid gap-4 sm:grid-cols-2">
          <FormField v-slot="{ componentField }" name="defaultAcmeEmail">
            <FormItem>
              <FormLabel>Default ACME email</FormLabel>
              <FormControl>
                <Input
                  type="email"
                  placeholder="you@example.com"
                  autocomplete="off"
                  v-bind="componentField"
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField v-slot="{ value }" name="defaultResolverId">
            <FormItem>
              <FormLabel>Default resolver</FormLabel>
              <FormControl>
                <NativeSelect
                  :model-value="value"
                  class="w-full"
                  @update:model-value="
                    (v) => {
                      saved = false
                      setFieldValue('defaultResolverId', String(v))
                    }
                  "
                >
                  <NativeSelectOption value="">None</NativeSelectOption>
                  <NativeSelectOption v-for="r in resolvers" :key="r.id" :value="String(r.id)">
                    {{ r.name }}
                  </NativeSelectOption>
                </NativeSelect>
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
        </ReadOnlyFieldset>
        <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
        <div class="flex items-center gap-3">
          <Button v-if="canWrite" type="submit" :disabled="!dirty || busy">Save defaults</Button>
          <span
            v-if="dirty"
            role="status"
            class="flex items-center gap-1.5 text-sm text-amber-600 dark:text-amber-400"
          >
            <span class="size-2 rounded-full bg-current" aria-hidden="true" />
            Unsaved changes
          </span>
          <span v-else-if="saved" role="status" class="text-muted-foreground text-sm">
            Defaults saved
          </span>
        </div>
      </form>
    </CardContent>
  </Card>
</template>
