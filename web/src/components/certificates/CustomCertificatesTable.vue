<script setup lang="ts">
import { Eye, FileBadge, KeyRound, Pencil, RefreshCw } from '@lucide/vue'
import ActionTooltip from '@/components/ActionTooltip.vue'
import { useCanWrite } from '@/composables/useCanWrite'
import type { CustomCertificate } from '@/api/client'
import { expiryDate } from '@/certificates/schema'
import ExpiryBadge from '@/components/certificates/ExpiryBadge.vue'
import EmptyState from '@/components/feedback/EmptyState.vue'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

defineProps<{ certificates: CustomCertificate[] }>()
const emit = defineEmits<{
  add: []
  edit: [certificate: CustomCertificate]
  reissue: [certificate: CustomCertificate]
  downloadKey: [certificate: CustomCertificate]
}>()
const canWrite = useCanWrite()
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-col items-start gap-4 sm:flex-row sm:items-center sm:justify-between">
      <p class="text-muted-foreground text-sm">
        Certificates are never renewed automatically: replace uploaded ones, or reissue ones signed
        by your own authority, before they expire.
      </p>
      <Button v-if="canWrite" @click="emit('add')">Add custom certificate</Button>
    </div>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Domains</TableHead>
            <TableHead>Expires</TableHead>
            <TableHead><span class="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="c in certificates" :key="c.id" :data-testid="`certificate-row-${c.id}`">
            <TableCell class="font-medium">
              {{ c.name }}
              <span v-if="c.authorityId" class="text-muted-foreground ml-1 text-xs font-normal"
                >(own CA)</span
              >
            </TableCell>
            <TableCell>{{ c.domains.join(', ') }}</TableCell>
            <TableCell>
              <div class="flex items-center gap-2">
                <span>{{ expiryDate(c.notAfter) }}</span>
                <ExpiryBadge :not-after="c.notAfter" />
              </div>
            </TableCell>
            <TableCell class="text-right">
              <div class="flex items-center justify-end gap-1">
                <ActionTooltip label="Download the certificate chain">
                  <Button variant="ghost" size="icon-sm" as-child>
                    <a
                      :href="`/api/custom-certificates/${c.id}/certificate`"
                      :download="`${c.name}-fullchain.pem`"
                      :aria-label="`Download the certificate chain of ${c.name}`"
                    >
                      <FileBadge aria-hidden="true" />
                    </a>
                  </Button>
                </ActionTooltip>
                <ActionTooltip v-if="canWrite && c.authorityId" label="Download the private key">
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    :aria-label="`Download the private key of ${c.name}`"
                    @click="emit('downloadKey', c)"
                  >
                    <KeyRound aria-hidden="true" />
                  </Button>
                </ActionTooltip>
                <ActionTooltip v-if="canWrite && c.authorityId" label="Reissue">
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    :aria-label="`Reissue ${c.name}`"
                    @click="emit('reissue', c)"
                  >
                    <RefreshCw aria-hidden="true" />
                  </Button>
                </ActionTooltip>
                <ActionTooltip :label="canWrite ? 'Edit' : 'View'">
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    :aria-label="`${canWrite ? 'Edit' : 'View'} ${c.name}`"
                    @click="emit('edit', c)"
                  >
                    <Pencil v-if="canWrite" aria-hidden="true" />
                    <Eye v-else aria-hidden="true" />
                  </Button>
                </ActionTooltip>
              </div>
            </TableCell>
          </TableRow>
          <TableRow v-if="certificates.length === 0">
            <TableCell :colspan="4">
              <EmptyState
                title="No custom certificates yet"
                description="Upload a certificate and key you got elsewhere to use it on a host."
              />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
