<script setup lang="ts">
import { computed } from 'vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import EntrypointsSection from '@/components/entrypoints/EntrypointsSection.vue'
import DnsProviderSection from '@/components/settings/DnsProviderSection.vue'
import { useDnsProvidersQuery, useDnsSettingsQuery } from '@/dns/queries'

const dns = useDnsSettingsQuery()
const providers = useDnsProvidersQuery()
const error = computed(() => dns.error.value ?? providers.error.value)
const ready = computed(() => dns.data.value && providers.data.value)
const retrying = computed(() => dns.isFetching.value || providers.isFetching.value)

// Only the query that failed is asked again.
function retry() {
  if (dns.error.value) dns.refetch()
  if (providers.error.value) providers.refetch()
}
</script>

<template>
  <ErrorState
    v-if="error && !ready"
    title="Could not load the settings"
    :message="error.message"
    :retrying="retrying"
    @retry="retry"
  />
  <LoadingSkeleton v-else-if="!ready" label="Loading settings" :rows="2" />
  <!-- One FormSection per group of settings; later slices add their own below. -->
  <div v-else class="max-w-3xl space-y-6">
    <DnsProviderSection :dns="dns.data.value!" :providers="providers.data.value!" />
    <EntrypointsSection />
  </div>
</template>
