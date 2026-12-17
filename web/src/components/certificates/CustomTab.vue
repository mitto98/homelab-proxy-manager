<script setup lang="ts">
import { ref } from 'vue'
import type { CustomCertificate } from '@/api/client'
import { useCertificatesQuery } from '@/certificates/queries'
import CertificateSheet from '@/components/certificates/CertificateSheet.vue'
import CustomCertificatesTable from '@/components/certificates/CustomCertificatesTable.vue'
import ReissueForm from '@/components/certificates/ReissueForm.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import { Dialog, DialogContent } from '@/components/ui/dialog'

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
  />
  <CertificateSheet :open="open" :certificate="editing" @close="open = false" />
  <Dialog :open="reissueOpen" @update:open="(next) => !next && (reissueOpen = false)">
    <DialogContent>
      <ReissueForm v-if="reissuing" :certificate="reissuing" @close="reissueOpen = false" />
    </DialogContent>
  </Dialog>
</template>
