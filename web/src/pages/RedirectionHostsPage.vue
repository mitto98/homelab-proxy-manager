<script setup lang="ts">
import { computed, ref } from 'vue'
import type { RedirectionHost } from '@/api/client'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import RedirectionHostSheet from '@/components/redirects/RedirectionHostSheet.vue'
import RedirectionHostsTable from '@/components/redirects/RedirectionHostsTable.vue'
import { statusView } from '@/hosts/status'
import { useRedirectionHostsQuery } from '@/redirects/queries'
import { useHostStatusesQuery } from '@/status/queries'

const { data: hosts, isPending, error, isFetching, refetch } = useRedirectionHostsQuery()

// The status endpoint covers both kinds of host. A failed status call keeps the
// last answer and the table still works, so this page shows no error for it.
const { data: statusList } = useHostStatusesQuery()
const statuses = computed(() =>
  Object.fromEntries((statusList.value ?? []).map((s) => [s.hostId, s])),
)

// null means "adding a new host". The host is kept while the sheet closes so its
// content does not change during the exit animation.
const open = ref(false)
const editing = ref<RedirectionHost | null>(null)
const editingStatus = computed(() =>
  editing.value ? statusView(editing.value, statuses.value[editing.value.id]) : null,
)

function openSheet(host: RedirectionHost | null) {
  editing.value = host
  open.value = true
}
</script>

<template>
  <LoadingSkeleton v-if="isPending" label="Loading redirection hosts" />
  <ErrorState
    v-else-if="error && !hosts"
    title="Could not load the redirection hosts"
    :message="error.message"
    :retrying="isFetching"
    @retry="refetch()"
  />
  <RedirectionHostsTable
    v-else
    :hosts="hosts ?? []"
    :statuses="statuses"
    @add="openSheet(null)"
    @edit="openSheet"
  />
  <RedirectionHostSheet
    :open="open"
    :host="editing"
    :status="editingStatus"
    @close="open = false"
  />
</template>
