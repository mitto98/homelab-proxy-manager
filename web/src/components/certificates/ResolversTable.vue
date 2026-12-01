<script setup lang="ts">
import { useCanWrite } from '@/composables/useCanWrite'
import type { AcmeResolver } from '@/api/client'
import { challengeLabel } from '@/acme/schema'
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

defineProps<{ resolvers: AcmeResolver[]; defaultId: number | null }>()
const emit = defineEmits<{ add: []; edit: [resolver: AcmeResolver] }>()
const canWrite = useCanWrite()
</script>

<template>
  <div class="space-y-4">
    <div class="flex items-center justify-end">
      <Button v-if="canWrite" @click="emit('add')">Add ACME Resolver</Button>
    </div>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Email</TableHead>
            <TableHead>Challenge</TableHead>
            <TableHead>Authority</TableHead>
            <TableHead><span class="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="r in resolvers" :key="r.id" :data-testid="`resolver-row-${r.id}`">
            <TableCell>
              <div class="flex items-center gap-2">
                <span class="font-medium">{{ r.name }}</span>
                <Badge v-if="r.id === defaultId" variant="secondary">default</Badge>
              </div>
            </TableCell>
            <TableCell>{{ r.email }}</TableCell>
            <TableCell>{{ challengeLabel(r.challenge) }}</TableCell>
            <TableCell>
              <Badge
                v-if="r.useStaging"
                variant="outline"
                class="border-amber-600/40 text-amber-700 dark:text-amber-400"
              >
                staging
              </Badge>
              <span v-else>Let's Encrypt</span>
            </TableCell>
            <TableCell class="text-right">
              <Button
                variant="ghost"
                size="sm"
                :aria-label="`${canWrite ? 'Edit' : 'View'} ${r.name}`"
                @click="emit('edit', r)"
              >
                {{ canWrite ? 'Edit' : 'View' }}
              </Button>
            </TableCell>
          </TableRow>
          <TableRow v-if="resolvers.length === 0">
            <TableCell :colspan="5">
              <EmptyState
                title="No ACME resolvers yet"
                description="A resolver lets Traefik get free certificates, for example from Let's Encrypt."
              />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
