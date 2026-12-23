<script setup lang="ts">
import { FileBadge, FilePlus, Trash2 } from '@lucide/vue'
import ActionTooltip from '@/components/ActionTooltip.vue'
import { ref } from 'vue'
import { ApiError, type CertificateAuthority } from '@/api/client'
import { expiryDate } from '@/certificates/schema'
import { useAuthoritiesQuery, useDeleteAuthority } from '@/certificates/queries'
import AuthorityForm from '@/components/certificates/AuthorityForm.vue'
import ExpiryBadge from '@/components/certificates/ExpiryBadge.vue'
import IssueCertificateForm from '@/components/certificates/IssueCertificateForm.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import EmptyState from '@/components/feedback/EmptyState.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useCanWrite } from '@/composables/useCanWrite'
import { notifyNetworkError } from '@/toasts'

const authorities = useAuthoritiesQuery()
const canWrite = useCanWrite()
const remove = useDeleteAuthority()

// One dialog at a time. The authority is kept while it closes so the content
// does not change during the exit animation.
const form = ref<'generate' | 'upload' | 'issue' | null>(null)
const target = ref<CertificateAuthority | null>(null)
const open = ref(false)
function show(kind: 'generate' | 'upload' | 'issue', a: CertificateAuthority | null = null) {
  form.value = kind
  target.value = a
  open.value = true
}

const confirmDelete = ref(false)
const deleteError = ref('')
function askDelete(a: CertificateAuthority) {
  target.value = a
  deleteError.value = ''
  confirmDelete.value = true
}
function doDelete() {
  if (!target.value) return
  remove.mutate(target.value.id, {
    onError(e) {
      if (notifyNetworkError(e)) return
      if (e instanceof ApiError && e.status === 409) {
        deleteError.value = `${e.message}. Delete or reissue those certificates first.`
      } else {
        deleteError.value = e instanceof Error ? e.message : 'Something went wrong. Try again.'
      }
    },
  })
}
</script>

<template>
  <ErrorState
    v-if="authorities.error.value && !authorities.data.value"
    title="Could not load the authorities"
    :message="authorities.error.value.message"
    :retrying="authorities.isFetching.value"
    @retry="authorities.refetch()"
  />
  <LoadingSkeleton v-else-if="!authorities.data.value" label="Loading authorities" />
  <div v-else class="space-y-4">
    <div class="flex flex-col items-start gap-4 sm:flex-row sm:items-center sm:justify-between">
      <p class="text-muted-foreground text-sm">
        A certificate authority signs certificates for your own network. Install its certificate on
        each device that should trust them.
      </p>
      <div v-if="canWrite" class="flex shrink-0 gap-2">
        <Button variant="outline" @click="show('upload')">Upload CA</Button>
        <Button @click="show('generate')">Create CA</Button>
      </div>
    </div>
    <p v-if="deleteError" role="alert" class="text-destructive text-sm">{{ deleteError }}</p>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Subject</TableHead>
            <TableHead>Expires</TableHead>
            <TableHead><span class="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="a in authorities.data.value"
            :key="a.id"
            :data-testid="`authority-row-${a.id}`"
          >
            <TableCell class="font-medium">{{ a.name }}</TableCell>
            <TableCell>{{ a.subject }}</TableCell>
            <TableCell>
              <div class="flex items-center gap-2">
                <span>{{ expiryDate(a.notAfter) }}</span>
                <ExpiryBadge :not-after="a.notAfter" />
              </div>
            </TableCell>
            <TableCell class="text-right">
              <div class="flex justify-end gap-1">
                <ActionTooltip label="Download the certificate">
                  <Button variant="ghost" size="icon-sm" as-child>
                    <a
                      :href="`/api/certificate-authorities/${a.id}/certificate`"
                      :download="`${a.name}.crt`"
                      :aria-label="`Download the certificate of ${a.name}`"
                    >
                      <FileBadge aria-hidden="true" />
                    </a>
                  </Button>
                </ActionTooltip>
                <ActionTooltip v-if="canWrite" label="Issue a certificate">
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    :aria-label="`Issue a certificate from ${a.name}`"
                    @click="show('issue', a)"
                  >
                    <FilePlus aria-hidden="true" />
                  </Button>
                </ActionTooltip>
                <ActionTooltip v-if="canWrite" label="Delete">
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    class="text-destructive hover:text-destructive"
                    :aria-label="`Delete ${a.name}`"
                    @click="askDelete(a)"
                  >
                    <Trash2 aria-hidden="true" />
                  </Button>
                </ActionTooltip>
              </div>
            </TableCell>
          </TableRow>
          <TableRow v-if="authorities.data.value.length === 0">
            <TableCell :colspan="4">
              <EmptyState
                title="No certificate authorities yet"
                description="Create one, or upload an existing CA, to sign certificates for your internal domains."
              />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>

  <Dialog :open="open" @update:open="(next) => !next && (open = false)">
    <!-- The form is inside the content, so it starts empty on every open. -->
    <DialogContent>
      <AuthorityForm
        v-if="form === 'generate' || form === 'upload'"
        :mode="form"
        @close="open = false"
      />
      <IssueCertificateForm
        v-else-if="form === 'issue' && target"
        :authority="target"
        @close="open = false"
      />
    </DialogContent>
  </Dialog>
  <ConfirmDialog
    v-model:open="confirmDelete"
    title="Delete this certificate authority?"
    :description="`${target?.name} and its stored private key are removed. Devices that trust it keep trusting certificates it already signed until they expire. This cannot be undone.`"
    confirm-label="Delete authority"
    cancel-label="Keep authority"
    @confirm="doDelete"
  />
</template>
