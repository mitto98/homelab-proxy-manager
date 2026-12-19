<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Host } from '@/api/client'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import HostSheet from '@/components/hosts/HostSheet.vue'
import HostsTable from '@/components/hosts/HostsTable.vue'
import { useEntrypointsQuery } from '@/entrypoints/queries'
import { useHostsQuery } from '@/hosts/queries'
import { statusView } from '@/hosts/status'
import { useHostStatusesQuery } from '@/status/queries'

const { data: hosts, isPending, error, isFetching, refetch } = useHostsQuery()

// Polled; a failed status call keeps the last answer (data stays) and the table
// still works, so this page shows no error for it.
const { data: statusList } = useHostStatusesQuery()
const { data: entrypointList } = useEntrypointsQuery()
const statuses = computed(() =>
  Object.fromEntries((statusList.value ?? []).map((s) => [s.hostId, s])),
)
// The sheet follows the live status of the host being edited.
const editingStatus = computed(() =>
  editing.value ? statusView(editing.value, statuses.value[editing.value.id]) : null,
)

// null means "adding a new host". The host is kept while the sheet closes so its
// content does not change during the exit animation.
const open = ref(false)
const editing = ref<Host | null>(null)

function openSheet(host: Host | null) {
  editing.value = host
  open.value = true
}
</script>

<template>
  <LoadingSkeleton v-if="isPending" label="Loading proxy hosts" />
  <ErrorState
    v-else-if="error && !hosts"
    title="Could not load the proxy hosts"
    :message="error.message"
    :retrying="isFetching"
    @retry="refetch()"
  />
  <HostsTable
    v-else
    :hosts="hosts ?? []"
    :statuses="statuses"
    :entrypoints="entrypointList ?? []"
    @add="openSheet(null)"
    @edit="openSheet"
  />
  <HostSheet :open="open" :host="editing" :status="editingStatus" @close="open = false" />
</template>
