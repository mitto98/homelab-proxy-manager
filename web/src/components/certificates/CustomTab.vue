<script setup lang="ts">
import { ref } from 'vue'
import type { CustomCertificate } from '@/api/client'
import { useCertificatesQuery } from '@/certificates/queries'
import CertificateSheet from '@/components/certificates/CertificateSheet.vue'
import CustomCertificatesTable from '@/components/certificates/CustomCertificatesTable.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'

const certificates = useCertificatesQuery()

// null means "adding a new certificate". The certificate is kept while the sheet
// closes so its content does not change during the exit animation.
const open = ref(false)
const editing = ref<CustomCertificate | null>(null)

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
  />
  <CertificateSheet :open="open" :certificate="editing" @close="open = false" />
</template>
