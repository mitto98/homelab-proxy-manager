<script setup lang="ts">
import { computed } from 'vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import AccessLogSection from '@/components/settings/AccessLogSection.vue'
import EntrypointsSection from '@/components/entrypoints/EntrypointsSection.vue'
import DnsProviderSection from '@/components/settings/DnsProviderSection.vue'
import TraefikLogSection from '@/components/settings/TraefikLogSection.vue'
import UpdatesSection from '@/components/settings/UpdatesSection.vue'
import { useDnsProvidersQuery, useDnsSettingsQuery } from '@/dns/queries'
import { useLogSettingsQuery } from '@/logs/queries'

const dns = useDnsSettingsQuery()
const providers = useDnsProvidersQuery()
const logs = useLogSettingsQuery()
const error = computed(() => dns.error.value ?? providers.error.value ?? logs.error.value)
const ready = computed(() => dns.data.value && providers.data.value && logs.data.value)
const retrying = computed(
  () => dns.isFetching.value || providers.isFetching.value || logs.isFetching.value,
)

// Only the query that failed is asked again.
function retry() {
  if (dns.error.value) dns.refetch()
  if (providers.error.value) providers.refetch()
  if (logs.error.value) logs.refetch()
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
    <TraefikLogSection :logs="logs.data.value!" />
    <AccessLogSection :logs="logs.data.value!" />
    <UpdatesSection />
  </div>
</template>
