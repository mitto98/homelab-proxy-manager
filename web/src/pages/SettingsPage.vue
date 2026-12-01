<script setup lang="ts">
import { computed } from 'vue'
import DnsProviderSection from '@/components/settings/DnsProviderSection.vue'
import { useDnsProvidersQuery, useDnsSettingsQuery } from '@/dns/queries'

const dns = useDnsSettingsQuery()
const providers = useDnsProvidersQuery()
const error = computed(() => dns.error.value ?? providers.error.value)
const ready = computed(() => dns.data.value && providers.data.value)
</script>

<template>
  <!-- Plain loading and error text; the polished states are slice [6.4]. -->
  <p v-if="error" role="alert" class="text-destructive text-sm">
    Could not load the settings: {{ error.message }}
  </p>
  <p v-else-if="!ready" class="text-muted-foreground text-sm">Loading settings...</p>
  <!-- One FormSection per group of settings; later slices add their own below. -->
  <div v-else class="max-w-3xl space-y-6">
    <DnsProviderSection :dns="dns.data.value!" :providers="providers.data.value!" />
  </div>
</template>
