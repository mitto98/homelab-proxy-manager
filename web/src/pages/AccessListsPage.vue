<script setup lang="ts">
import { ref } from 'vue'
import { useAccessListsQuery } from '@/accesslists/queries'
import type { AccessList } from '@/api/client'
import AccessListSheet from '@/components/accesslists/AccessListSheet.vue'
import AccessListsTable from '@/components/accesslists/AccessListsTable.vue'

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
  <!-- Plain loading and error text; the polished states are slice [6.4]. -->
  <p v-if="lists.error.value" role="alert" class="text-destructive text-sm">
    Could not load the Access Lists: {{ lists.error.value.message }}
  </p>
  <p v-else-if="!lists.data.value" class="text-muted-foreground text-sm">Loading Access Lists...</p>
  <AccessListsTable v-else :lists="lists.data.value" @add="openSheet(null)" @edit="openSheet" />
  <AccessListSheet :open="open" :list="editing" @close="open = false" />
</template>
