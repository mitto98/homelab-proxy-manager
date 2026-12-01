<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Host } from '@/api/client'
import HostSheet from '@/components/hosts/HostSheet.vue'
import HostsTable from '@/components/hosts/HostsTable.vue'
import { useHostsQuery } from '@/hosts/queries'
import { statusView } from '@/hosts/status'
import { useHostStatusesQuery } from '@/status/queries'

const { data: hosts, isPending, error } = useHostsQuery()

// Polled; a failed status call keeps the last answer (data stays) and the table
// still works, so this page shows no error for it.
const { data: statusList } = useHostStatusesQuery()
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
  <!-- Plain loading and error text; the polished states are slice [6.4]. -->
  <p v-if="isPending" class="text-muted-foreground text-sm">Loading proxy hosts...</p>
  <p v-else-if="error" role="alert" class="text-destructive text-sm">
    Could not load the proxy hosts: {{ error.message }}
  </p>
  <HostsTable
    v-else
    :hosts="hosts ?? []"
    :statuses="statuses"
    @add="openSheet(null)"
    @edit="openSheet"
  />
  <HostSheet :open="open" :host="editing" :status="editingStatus" @close="open = false" />
</template>
