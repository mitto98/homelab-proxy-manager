<script setup lang="ts">
import { ref } from 'vue'
import type { User } from '@/api/client'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import UserSheet from '@/components/users/UserSheet.vue'
import UsersTable from '@/components/users/UsersTable.vue'
import { useAuthStore } from '@/stores/auth'
import { useUsersQuery } from '@/users/queries'

const users = useUsersQuery()
const auth = useAuthStore()

// null means "adding a new user". The user is kept while the sheet closes so
// its content does not change during the exit animation.
const open = ref(false)
const editing = ref<User | null>(null)

function openSheet(user: User | null) {
  editing.value = user
  open.value = true
}
</script>

<template>
  <ErrorState
    v-if="users.error.value && !users.data.value"
    title="Could not load the users"
    :message="users.error.value.message"
    :retrying="users.isFetching.value"
    @retry="users.refetch()"
  />
  <LoadingSkeleton v-else-if="!users.data.value" label="Loading users" />
  <UsersTable
    v-else
    :users="users.data.value"
    :current-user-id="auth.user?.id ?? null"
    @add="openSheet(null)"
    @edit="openSheet"
  />
  <UserSheet :open="open" :user="editing" @close="open = false" />
</template>
