<script setup lang="ts">
import { RouterLink } from 'vue-router'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import LogViewer from '@/components/logs/LogViewer.vue'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useLogSettingsQuery } from '@/logs/queries'

// The settings live on the Settings page; this page only needs to know if the access log is on.
const settings = useLogSettingsQuery()
</script>

<template>
  <ErrorState
    v-if="settings.error.value && !settings.data.value"
    title="Could not load the log settings"
    :message="settings.error.value.message"
    :retrying="settings.isFetching.value"
    @retry="settings.refetch()"
  />
  <LoadingSkeleton v-else-if="!settings.data.value" label="Loading log settings" :rows="2" />
  <Tabs v-else default-value="traefik" class="min-h-0 flex-1">
    <TabsList aria-label="Logs">
      <TabsTrigger value="traefik">Traefik log</TabsTrigger>
      <TabsTrigger value="access">Access log</TabsTrigger>
    </TabsList>
    <TabsContent value="traefik" class="flex min-h-0 flex-col pt-4">
      <LogViewer source="traefik" />
    </TabsContent>
    <TabsContent value="access" class="flex min-h-0 flex-col pt-4">
      <p v-if="!settings.data.value.accessLog" class="text-muted-foreground text-sm">
        The access log is off. Turn it on in
        <RouterLink to="/settings" class="text-foreground underline underline-offset-2"
          >Settings</RouterLink
        >.
      </p>
      <LogViewer v-else source="access" />
    </TabsContent>
  </Tabs>
</template>
