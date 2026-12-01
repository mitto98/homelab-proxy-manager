<script setup lang="ts">
import { ref } from 'vue'
import { useAccessListsQuery } from '@/accesslists/queries'
import type { AccessList } from '@/api/client'
import AccessListSheet from '@/components/accesslists/AccessListSheet.vue'
import AccessListsTable from '@/components/accesslists/AccessListsTable.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'

const lists = useAccessListsQuery()

// null means "adding a new list". The list is kept while the sheet closes so
// its content does not change during the exit animation.
const open = ref(false)
const editing = ref<AccessList | null>(null)

function openSheet(list: AccessList | null) {
  editing.value = list
  open.value = true
}
</script>

<template>
  <ErrorState
    v-if="lists.error.value && !lists.data.value"
    title="Could not load the Access Lists"
    :message="lists.error.value.message"
    :retrying="lists.isFetching.value"
    @retry="lists.refetch()"
  />
  <LoadingSkeleton v-else-if="!lists.data.value" label="Loading Access Lists" />
  <AccessListsTable v-else :lists="lists.data.value" @add="openSheet(null)" @edit="openSheet" />
  <AccessListSheet :open="open" :list="editing" @close="open = false" />
</template>
