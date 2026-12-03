<script setup lang="ts">
import type { User } from '@/api/client'
import EmptyState from '@/components/feedback/EmptyState.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

defineProps<{ users: User[]; currentUserId: number | null }>()
const emit = defineEmits<{ add: []; edit: [user: User] }>()

const created = (iso: string) => new Date(iso).toLocaleDateString()
</script>

<template>
  <div class="space-y-4">
    <div class="flex items-center justify-end">
      <Button @click="emit('add')">Add User</Button>
    </div>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow>
            <TableHead>Username</TableHead>
            <TableHead>Role</TableHead>
            <TableHead>Created</TableHead>
            <TableHead><span class="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="u in users" :key="u.id" :data-testid="`user-row-${u.id}`">
            <TableCell>
              <div class="flex items-center gap-2">
                <span class="font-medium">{{ u.username }}</span>
                <Badge v-if="u.id === currentUserId" variant="secondary">you</Badge>
              </div>
            </TableCell>
            <TableCell>
              <Badge :variant="u.role === 'admin' ? 'default' : 'outline'">{{ u.role }}</Badge>
            </TableCell>
            <TableCell>{{ created(u.createdAt) }}</TableCell>
            <TableCell class="text-right">
              <Button
                variant="ghost"
                size="sm"
                :aria-label="`Edit ${u.username}`"
                @click="emit('edit', u)"
              >
                Edit
              </Button>
            </TableCell>
          </TableRow>
          <TableRow v-if="users.length === 0">
            <TableCell :colspan="4">
              <EmptyState title="No users" />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
