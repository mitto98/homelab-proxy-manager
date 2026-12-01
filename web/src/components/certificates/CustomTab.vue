<script setup lang="ts">
import { ref } from 'vue'
import type { CustomCertificate } from '@/api/client'
import { useCertificatesQuery } from '@/certificates/queries'
import CertificateSheet from '@/components/certificates/CertificateSheet.vue'
import CustomCertificatesTable from '@/components/certificates/CustomCertificatesTable.vue'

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
  <p v-if="certificates.error.value" role="alert" class="text-destructive text-sm">
    Could not load the certificates: {{ certificates.error.value.message }}
  </p>
  <p v-else-if="!certificates.data.value" class="text-muted-foreground text-sm">
    Loading certificates...
  </p>
  <CustomCertificatesTable
    v-else
    :certificates="certificates.data.value"
    @add="openSheet(null)"
    @edit="openSheet"
  />
  <CertificateSheet :open="open" :certificate="editing" @close="open = false" />
</template>
