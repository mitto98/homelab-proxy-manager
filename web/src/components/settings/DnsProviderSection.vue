<script setup lang="ts">
import { Plus, X } from '@lucide/vue'
import { computed, ref, useId, watch } from 'vue'
import { ApiError, type DnsSettings } from '@/api/client'
import { notifyNetworkError } from '@/toasts'
import FormSection from '@/components/FormSection.vue'
import ReadOnlyFieldset from '@/components/ReadOnlyFieldset.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { useUpdateDnsSettings } from '@/dns/queries'
import {
  buildInput,
  buildRows,
  choiceFor,
  newRow,
  NONE,
  OTHER,
  presets,
  type Row,
} from '@/dns/schema'

const props = defineProps<{ dns: DnsSettings; providers: string[] }>()

const id = useId()
const canWrite = useCanWrite()
const choice = ref(choiceFor(props.dns))
const otherProvider = ref(choiceFor(props.dns) === OTHER ? props.dns.provider : '')
const rows = ref<Row[]>(buildRows(choice.value, props.dns))

// What is stored is the clean state: after a save (or a change elsewhere) the
// form is rebuilt from it, which also empties every value field. Typed values
// never stay in the page after they were sent.
function reset(d: DnsSettings) {
  choice.value = choiceFor(d)
  otherProvider.value = choice.value === OTHER ? d.provider : ''
  rows.value = buildRows(choice.value, d)
}
watch(() => props.dns, reset)

// Changing the provider starts from that provider's variables.
function onChoice(next: string) {
  choice.value = next
  rows.value = buildRows(next, props.dns)
  if (next !== OTHER) otherProvider.value = ''
  saved.value = false
  formError.value = ''
}

const snapshot = (c: string, o: string, rs: Row[]) =>
  JSON.stringify([c, o.trim(), rs.map((r) => [r.name.trim(), r.value, r.stored])])
const clean = computed(() => {
  const d = props.dns
  const c = choiceFor(d)
  return snapshot(c, c === OTHER ? d.provider : '', buildRows(c, d))
})
const dirty = computed(
  () => snapshot(choice.value, otherProvider.value, rows.value) !== clean.value,
)

const update = useUpdateDnsSettings()
const formError = ref('')
const saved = ref(false)

const isOther = computed(() => choice.value === OTHER)
const isNone = computed(() => choice.value === NONE)

function addRow() {
  rows.value.push(newRow())
}
// Removing a stored variable forgets it on save. A preset's own variables stay
// on the form (empty), because the preset lists what the provider needs.
function removeRow(r: Row) {
  if (r.fixed) {
    r.stored = false
    r.value = ''
  } else {
    rows.value = rows.value.filter((x) => x.key !== r.key)
  }
}

function onSubmit() {
  formError.value = ''
  saved.value = false
  const built = buildInput(choice.value, otherProvider.value, rows.value)
  if ('error' in built) {
    formError.value = built.error
    return
  }
  update.mutate(built.input, {
    onSuccess: () => (saved.value = true),
    onError(e) {
      if (notifyNetworkError(e)) return
      formError.value =
        e instanceof ApiError && e.status >= 400 && e.status < 500
          ? e.message
          : 'Something went wrong. Try again.'
    },
  })
}
</script>

<template>
  <FormSection
    title="DNS challenge provider"
    description="Traefik can prove you own a domain through your DNS provider, which wildcard certificates need. There is one provider for the whole instance. The credentials are encrypted here and handed to Traefik, which restarts when they change."
  >
    <p
      v-if="dns.credentialsUnreadable"
      role="alert"
      class="rounded-md border border-amber-600/40 bg-amber-600/10 px-3 py-2 text-sm text-amber-800 dark:text-amber-300"
    >
      The saved credentials cannot be read (the secret key changed). Enter them again.
    </p>
    <form class="space-y-4" novalidate @submit.prevent="onSubmit">
      <ReadOnlyFieldset class="space-y-4">
        <div class="space-y-2">
          <Label :for="`${id}-provider`">Provider</Label>
          <NativeSelect
            :id="`${id}-provider`"
            :model-value="choice"
            class="w-full sm:max-w-xs"
            @update:model-value="(v) => onChoice(String(v))"
          >
            <NativeSelectOption :value="NONE">None</NativeSelectOption>
            <NativeSelectOption v-for="p in presets" :key="p.id" :value="p.id">
              {{ p.label }}
            </NativeSelectOption>
            <NativeSelectOption :value="OTHER">Other</NativeSelectOption>
          </NativeSelect>
        </div>

        <div v-if="isOther" class="space-y-2">
          <Label :for="`${id}-other`">Provider name</Label>
          <Input
            :id="`${id}-other`"
            v-model="otherProvider"
            type="text"
            class="sm:max-w-xs"
            :list="`${id}-providers`"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            placeholder="for example namecheap"
          />
          <datalist :id="`${id}-providers`">
            <option v-for="p in providers" :key="p" :value="p" />
          </datalist>
          <p class="text-muted-foreground text-sm">
            Any provider Traefik supports, by its lego name. The variable names are in the
            provider's page in the lego documentation.
          </p>
        </div>

        <p v-if="isNone" class="text-muted-foreground text-sm">
          No DNS provider is configured. Hosts can still get certificates with the HTTP or TLS
          challenge.
        </p>

        <fieldset v-if="!isNone" class="space-y-3">
          <legend class="mb-1 text-sm font-medium">Variables</legend>
          <p class="text-muted-foreground text-sm">
            Values are write-only: once saved they are never shown again. Leave a saved variable
            empty to keep its value.
          </p>
          <div
            v-for="r in rows"
            :key="r.key"
            class="grid items-start gap-2 sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_auto]"
            data-testid="dns-variable"
          >
            <div class="space-y-1">
              <Label v-if="r.fixed" :for="`${id}-v${r.key}`" class="font-mono text-xs">
                {{ r.name }}
                <span v-if="!r.required" class="text-muted-foreground font-sans">(optional)</span>
              </Label>
              <Input
                v-else
                v-model="r.name"
                type="text"
                class="font-mono text-xs"
                aria-label="Variable name"
                placeholder="NAME"
                autocomplete="off"
                autocapitalize="characters"
                spellcheck="false"
              />
            </div>
            <div class="space-y-1">
              <Input
                :id="`${id}-v${r.key}`"
                v-model="r.value"
                type="password"
                :aria-label="r.fixed ? undefined : `Value of ${r.name || 'the variable'}`"
                autocomplete="new-password"
                :placeholder="r.stored ? 'Set. Leave empty to keep it' : 'Value'"
              />
            </div>
            <div class="flex h-9 items-center gap-2">
              <Badge v-if="r.stored" variant="secondary">set</Badge>
              <Button
                v-if="r.stored || !r.fixed"
                type="button"
                variant="ghost"
                size="icon-sm"
                :aria-label="`Remove ${r.name || 'variable'}`"
                @click="removeRow(r)"
              >
                <X />
              </Button>
            </div>
          </div>
          <Button v-if="isOther" type="button" variant="outline" size="sm" @click="addRow">
            <Plus /> Add variable
          </Button>
        </fieldset>
      </ReadOnlyFieldset>

      <p v-if="formError" role="alert" class="text-destructive text-sm">{{ formError }}</p>
      <div class="flex items-center gap-3">
        <Button v-if="canWrite" type="submit" :disabled="!dirty || update.isPending.value"
          >Save</Button
        >
        <span
          v-if="dirty"
          role="status"
          class="flex items-center gap-1.5 text-sm text-amber-600 dark:text-amber-400"
        >
          <span class="size-2 rounded-full bg-current" aria-hidden="true" />
          Unsaved changes
        </span>
        <span v-else-if="saved" role="status" class="text-muted-foreground text-sm">
          DNS provider saved
        </span>
      </div>
    </form>
  </FormSection>
</template>
