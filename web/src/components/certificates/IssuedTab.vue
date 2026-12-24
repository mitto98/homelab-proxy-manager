<script setup lang="ts">
import { Trash2 } from '@lucide/vue'
import { computed, ref } from 'vue'
import { ApiError, type IssuedCertificate } from '@/api/client'
import { useDeleteIssuedCertificate, useIssuedCertificatesQuery } from '@/certificates/queries'
import { EXPIRY_WARNING_DAYS, expiryDate } from '@/certificates/schema'
import ActionTooltip from '@/components/ActionTooltip.vue'
import ExpiryBadge from '@/components/certificates/ExpiryBadge.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import EmptyState from '@/components/feedback/EmptyState.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useCanWrite } from '@/composables/useCanWrite'
import { notifyNetworkError, pushToast } from '@/toasts'

const canWrite = useCanWrite()
const issued = useIssuedCertificatesQuery()
const remove = useDeleteIssuedCertificate()

const domainsOf = (c: IssuedCertificate) =>
  [c.main, ...c.sans.filter((s) => s !== c.main)].join(', ')

const deleting = ref<IssuedCertificate | null>(null)
const confirmOpen = ref(false)
function askDelete(c: IssuedCertificate) {
  deleting.value = c
  confirmOpen.value = true
}
const confirmDescription = computed(
  () =>
    `The certificate for ${deleting.value ? domainsOf(deleting.value) : 'these domains'} is removed and ` +
    'Traefik restarts, so every site is unreachable for a moment. If a host uses a resolver for these ' +
    'domains, Traefik then requests a new certificate; until it arrives, browsers show a warning. ' +
    "Let's Encrypt issues at most 5 certificates a week for the same domains.",
)
function deleteCertificate() {
  if (!deleting.value) return
  remove.mutate(deleting.value.id, {
    onError(e) {
      if (notifyNetworkError(e)) return
      pushToast(
        'error',
        e instanceof ApiError && e.status === 404
          ? e.message
          : 'Could not delete the certificate. Try again.',
      )
    },
  })
}

// Why the list is empty when the file could not be read: "nothing issued yet"
// and "cannot tell" must not look the same.
const notice = computed(() => {
  switch (issued.data.value?.status) {
    case 'missing':
      return 'Traefik has not created acme.json yet, so no issued certificates can be shown. It appears when a resolver is first used.'
    case 'unreadable':
      return 'acme.json could not be read, so the expiry of issued certificates is unknown. Traefik is not affected.'
    default:
      return null
  }
})
</script>

<template>
  <ErrorState
    v-if="issued.error.value && !issued.data.value"
    title="Could not load the issued certificates"
    :message="issued.error.value.message"
    :retrying="issued.isFetching.value"
    @retry="issued.refetch()"
  />
  <LoadingSkeleton v-else-if="!issued.data.value" label="Loading issued certificates" />
  <div v-else class="space-y-4">
    <p class="text-muted-foreground text-sm">
      Certificates Traefik obtained from your resolvers, and renews on its own. Expiry is read from
      Traefik's acme.json; a badge turns amber {{ EXPIRY_WARNING_DAYS }} days before expiry.
    </p>
    <p v-if="notice" role="status" data-testid="issued-notice" class="text-sm">{{ notice }}</p>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow>
            <TableHead>Domains</TableHead>
            <TableHead>Resolver</TableHead>
            <TableHead>Expires</TableHead>
            <TableHead v-if="canWrite"><span class="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="c in issued.data.value.certificates"
            :key="c.id"
            data-testid="issued-row"
          >
            <TableCell>{{ domainsOf(c) }}</TableCell>
            <TableCell>{{ c.resolverName ?? c.resolver }}</TableCell>
            <TableCell>
              <div class="flex items-center gap-2">
                <span v-if="c.notAfter">{{ expiryDate(c.notAfter) }}</span>
                <ExpiryBadge :not-after="c.notAfter" />
              </div>
            </TableCell>
            <TableCell v-if="canWrite" class="text-right">
              <ActionTooltip label="Delete">
                <Button
                  variant="ghost"
                  size="icon-sm"
                  :aria-label="`Delete the certificate for ${domainsOf(c)}`"
                  :disabled="remove.isPending.value"
                  @click="askDelete(c)"
                >
                  <Trash2 aria-hidden="true" />
                </Button>
              </ActionTooltip>
            </TableCell>
          </TableRow>
          <TableRow v-if="issued.data.value.certificates.length === 0">
            <TableCell :colspan="canWrite ? 4 : 3">
              <EmptyState title="No issued certificates" />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <ConfirmDialog
      v-model:open="confirmOpen"
      title="Delete this certificate?"
      :description="confirmDescription"
      confirm-label="Delete certificate"
      cancel-label="Keep certificate"
      @confirm="deleteCertificate"
    />
  </div>
</template>
