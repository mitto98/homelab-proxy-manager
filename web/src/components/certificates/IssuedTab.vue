<script setup lang="ts">
import { computed } from 'vue'
import { useIssuedCertificatesQuery } from '@/certificates/queries'
import { EXPIRY_WARNING_DAYS, expiryDate } from '@/certificates/schema'
import ExpiryBadge from '@/components/certificates/ExpiryBadge.vue'
import EmptyState from '@/components/feedback/EmptyState.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

const issued = useIssuedCertificatesQuery()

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
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="(c, i) in issued.data.value.certificates"
            :key="`${c.resolver}-${c.main}-${i}`"
            data-testid="issued-row"
          >
            <TableCell>{{ [c.main, ...c.sans.filter((s) => s !== c.main)].join(', ') }}</TableCell>
            <TableCell>{{ c.resolverName ?? c.resolver }}</TableCell>
            <TableCell>
              <div class="flex items-center gap-2">
                <span v-if="c.notAfter">{{ expiryDate(c.notAfter) }}</span>
                <ExpiryBadge :not-after="c.notAfter" />
              </div>
            </TableCell>
          </TableRow>
          <TableRow v-if="issued.data.value.certificates.length === 0">
            <TableCell :colspan="3">
              <EmptyState title="No issued certificates" />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
