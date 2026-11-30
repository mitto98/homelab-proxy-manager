<script setup lang="ts">
import { ref } from 'vue'
import type { User } from '@/api/client'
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
  <!-- Plain loading and error text; the polished states are slice [6.4]. -->
  <p v-if="users.error.value" role="alert" class="text-destructive text-sm">
    Could not load the users: {{ users.error.value.message }}
  </p>
  <p v-else-if="!users.data.value" class="text-muted-foreground text-sm">Loading users...</p>
  <UsersTable
    v-else
    :users="users.data.value"
    :current-user-id="auth.user?.id ?? null"
    @add="openSheet(null)"
    @edit="openSheet"
  />
  <UserSheet :open="open" :user="editing" @close="open = false" />
</template>
