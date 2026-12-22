<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, ApiError, type CustomCertificate } from '@/api/client'
import { useCertificatesQuery } from '@/certificates/queries'
import CertificateSheet from '@/components/certificates/CertificateSheet.vue'
import CustomCertificatesTable from '@/components/certificates/CustomCertificatesTable.vue'
import ReissueForm from '@/components/certificates/ReissueForm.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { NETWORK_ERROR_MESSAGE, pushToast } from '@/toasts'

const certificates = useCertificatesQuery()

// null means "adding a new certificate". The certificate is kept while the sheet
// closes so its content does not change during the exit animation.
const open = ref(false)
const editing = ref<CustomCertificate | null>(null)

const reissuing = ref<CustomCertificate | null>(null)
const reissueOpen = ref(false)
function openReissue(c: CustomCertificate) {
  reissuing.value = c
  reissueOpen.value = true
}

// The key is fetched only after the confirmation, and saved through a
// short-lived object URL, so a refusal shows a toast instead of saving an error
// page as a .pem file.
const keyOf = ref<CustomCertificate | null>(null)
const keyConfirmOpen = ref(false)
const keyDescription = computed(
  () =>
    `The file holds the unencrypted private key of ${keyOf.value?.name ?? 'this certificate'}. ` +
    'Anyone who has it can impersonate its domains, so keep it safe and delete it once it is installed.',
)
function askKey(c: CustomCertificate) {
  keyOf.value = c
  keyConfirmOpen.value = true
}
async function downloadKey() {
  const c = keyOf.value
  if (!c) return
  let key: string
  try {
    key = await api.downloadCertificatePrivateKey(c.id)
  } catch (e) {
    pushToast('error', e instanceof ApiError && e.status !== 0 ? e.message : NETWORK_ERROR_MESSAGE)
    return
  }
  const url = globalThis.URL.createObjectURL(
    new globalThis.Blob([key], { type: 'application/x-pem-file' }),
  )
  const a = globalThis.document.createElement('a')
  a.href = url
  a.download = `${c.name}-key.pem`
  a.click()
  globalThis.URL.revokeObjectURL(url)
}

function openSheet(c: CustomCertificate | null) {
  editing.value = c
  open.value = true
}
</script>

<template>
  <ErrorState
    v-if="certificates.error.value && !certificates.data.value"
    title="Could not load the certificates"
    :message="certificates.error.value.message"
    :retrying="certificates.isFetching.value"
    @retry="certificates.refetch()"
  />
  <LoadingSkeleton v-else-if="!certificates.data.value" label="Loading certificates" />
  <CustomCertificatesTable
    v-else
    :certificates="certificates.data.value"
    @add="openSheet(null)"
    @edit="openSheet"
    @reissue="openReissue"
    @download-key="askKey"
  />
  <CertificateSheet :open="open" :certificate="editing" @close="open = false" />
  <Dialog :open="reissueOpen" @update:open="(next) => !next && (reissueOpen = false)">
    <DialogContent>
      <ReissueForm v-if="reissuing" :certificate="reissuing" @close="reissueOpen = false" />
    </DialogContent>
  </Dialog>
  <ConfirmDialog
    v-model:open="keyConfirmOpen"
    title="Download the private key?"
    :description="keyDescription"
    confirm-label="Download key"
    @confirm="downloadKey"
  />
</template>
