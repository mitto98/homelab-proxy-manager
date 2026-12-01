<script setup lang="ts">
import { useCanWrite } from '@/composables/useCanWrite'
import { isUnrestricted } from '@/accesslists/schema'
import type { AccessList } from '@/api/client'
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

defineProps<{ lists: AccessList[] }>()
const emit = defineEmits<{ add: []; edit: [list: AccessList] }>()
const canWrite = useCanWrite()

function plural(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex items-center justify-end">
      <Button v-if="canWrite" @click="emit('add')">Add Access List</Button>
    </div>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Users</TableHead>
            <TableHead>Allowed networks</TableHead>
            <TableHead>Used by</TableHead>
            <TableHead><span class="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="l in lists" :key="l.id" :data-testid="`access-list-row-${l.id}`">
            <TableCell>
              <div class="flex items-center gap-2">
                <span class="font-medium">{{ l.name }}</span>
                <Badge
                  v-if="isUnrestricted(l)"
                  variant="outline"
                  class="border-amber-600/40 text-amber-700 dark:text-amber-400"
                >
                  no restriction active
                </Badge>
              </div>
            </TableCell>
            <TableCell>{{ plural(l.users.length, 'user', 'users') }}</TableCell>
            <TableCell>{{ plural(l.rules.length, 'network', 'networks') }}</TableCell>
            <TableCell>{{ plural(l.hostCount, 'host', 'hosts') }}</TableCell>
            <TableCell class="text-right">
              <Button
                variant="ghost"
                size="sm"
                :aria-label="`${canWrite ? 'Edit' : 'View'} ${l.name}`"
                @click="emit('edit', l)"
              >
                {{ canWrite ? 'Edit' : 'View' }}
              </Button>
            </TableCell>
          </TableRow>
          <TableRow v-if="lists.length === 0">
            <TableCell :colspan="5">
              <EmptyState
                title="No Access Lists yet"
                description="An Access List limits who can reach a host, by IP address or password."
              />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
