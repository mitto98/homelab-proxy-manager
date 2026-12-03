<script setup lang="ts">
import { computed, ref } from 'vue'
import { useResolversQuery, useSettingsQuery } from '@/acme/queries'
import type { AcmeResolver } from '@/api/client'
import DefaultsCard from '@/components/certificates/DefaultsCard.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import ResolverSheet from '@/components/certificates/ResolverSheet.vue'
import ResolversTable from '@/components/certificates/ResolversTable.vue'

const resolvers = useResolversQuery()
const settings = useSettingsQuery()

// null means "adding a new resolver". The resolver is kept while the sheet
// closes so its content does not change during the exit animation.
const open = ref(false)
const editing = ref<AcmeResolver | null>(null)

function openSheet(resolver: AcmeResolver | null) {
  editing.value = resolver
  open.value = true
}

const error = computed(() => resolvers.error.value ?? settings.error.value)
const ready = computed(() => resolvers.data.value && settings.data.value)
const retrying = computed(() => resolvers.isFetching.value || settings.isFetching.value)

// Only the query that failed is asked again.
function retry() {
  if (resolvers.error.value) resolvers.refetch()
  if (settings.error.value) settings.refetch()
}
</script>

<template>
  <ErrorState
    v-if="error && !ready"
    title="Could not load the resolvers"
    :message="error.message"
    :retrying="retrying"
    @retry="retry"
  />
  <LoadingSkeleton v-else-if="!ready" label="Loading resolvers" />
  <div v-else class="space-y-6">
    <DefaultsCard :settings="settings.data.value!" :resolvers="resolvers.data.value!" />
    <ResolversTable
      :resolvers="resolvers.data.value!"
      :default-id="settings.data.value!.defaultResolverId"
      @add="openSheet(null)"
      @edit="openSheet"
    />
  </div>
  <ResolverSheet
    :open="open"
    :resolver="editing"
    :default-email="settings.data.value?.defaultAcmeEmail ?? ''"
    @close="open = false"
  />
</template>
