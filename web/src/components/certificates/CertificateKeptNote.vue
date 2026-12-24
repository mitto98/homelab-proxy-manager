<script setup lang="ts">
// Traefik requests a certificate only for a domain that none it holds covers, so
// changing where certificates come from does not replace one (ADR 0003).
</script>

<template>
  <p class="text-sm text-amber-700 dark:text-amber-400" data-testid="certificate-kept">
    A certificate already issued stays in use until you delete it in the Issued tab of the
    Certificates page.
  </p>
</template>
