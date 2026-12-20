<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Entrypoint } from '@/api/client'
import EntrypointForm from '@/components/entrypoints/EntrypointForm.vue'
import FormSection from '@/components/FormSection.vue'
import ConfirmDialog from '@/components/feedback/ConfirmDialog.vue'
import EmptyState from '@/components/feedback/EmptyState.vue'
import ErrorState from '@/components/feedback/ErrorState.vue'
import LoadingSkeleton from '@/components/feedback/LoadingSkeleton.vue'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useCanWrite } from '@/composables/useCanWrite'
import { useEntrypointsQuery } from '@/entrypoints/queries'

const canWrite = useCanWrite()
const entrypoints = useEntrypointsQuery()

// null means "adding a new entrypoint". The entrypoint is kept while the sheet
// closes so its content does not change during the exit animation.
const open = ref(false)
const editing = ref<Entrypoint | null>(null)
const form = ref<InstanceType<typeof EntrypointForm> | null>(null)
const confirmDiscard = ref(false)

function openSheet(ep: Entrypoint | null) {
  editing.value = ep
  open.value = true
}

// Esc, a click on the overlay and the close button all arrive here. Do not
// lose typed input silently.
function onOpenChange(next: boolean) {
  if (next) return
  if (form.value?.dirty) confirmDiscard.value = true
  else open.value = false
}

const address = (ep: Entrypoint) => ep.bindIp || 'All interfaces'
const ports = (ep: Entrypoint) =>
  ep.httpPort === null ? `HTTPS ${ep.httpsPort}` : `HTTP ${ep.httpPort}, HTTPS ${ep.httpsPort}`
const publicPort = (ep: Entrypoint) => ep.publicHttpsPort || ep.httpsPort
const list = computed(() => entrypoints.data.value ?? [])
</script>

<template>
  <FormSection
    title="Entrypoints"
    description="Extra listeners besides the default ports 80/443, e.g. an external entrypoint on 8443 that your router forwards internet port 443 to. Set the public HTTPS port to the port visitors use, so redirects point to it."
  >
    <ErrorState
      v-if="entrypoints.error.value && !entrypoints.data.value"
      title="Could not load the entrypoints"
      :message="entrypoints.error.value.message"
      :retrying="entrypoints.isFetching.value"
      @retry="entrypoints.refetch()"
    />
    <LoadingSkeleton v-else-if="!entrypoints.data.value" label="Loading entrypoints" :rows="2" />
    <template v-else>
      <div class="flex items-center justify-end">
        <Button v-if="canWrite" size="sm" @click="openSheet(null)">Add Entrypoint</Button>
      </div>
      <div class="overflow-hidden rounded-lg border">
        <Table>
          <TableHeader class="bg-muted/50">
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Address</TableHead>
              <TableHead>Ports</TableHead>
              <TableHead>Public HTTPS port</TableHead>
              <TableHead><span class="sr-only">Actions</span></TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="ep in list" :key="ep.id" :data-testid="`entrypoint-row-${ep.id}`">
              <TableCell class="font-medium">{{ ep.name }}</TableCell>
              <TableCell>{{ address(ep) }}</TableCell>
              <TableCell>{{ ports(ep) }}</TableCell>
              <TableCell>{{ publicPort(ep) }}</TableCell>
              <TableCell class="text-right">
                <Button
                  variant="ghost"
                  size="sm"
                  :aria-label="`${canWrite ? 'Edit' : 'View'} ${ep.name}`"
                  @click="openSheet(ep)"
                >
                  {{ canWrite ? 'Edit' : 'View' }}
                </Button>
              </TableCell>
            </TableRow>
            <TableRow v-if="list.length === 0">
              <TableCell :colspan="5">
                <EmptyState
                  title="No extra entrypoints yet"
                  description="Hosts are served on the default ports 80 and 443 until you add one."
                />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
    </template>

    <Sheet :open="open" @update:open="onOpenChange">
      <SheetContent class="gap-0 sm:max-w-xl">
        <EntrypointForm ref="form" :entrypoint="editing" @close="open = false" />
      </SheetContent>
    </Sheet>
    <ConfirmDialog
      v-model:open="confirmDiscard"
      title="Discard your changes?"
      description="You have unsaved changes. Closing the form loses them."
      confirm-label="Discard"
      cancel-label="Keep editing"
      @confirm="open = false"
    />
  </FormSection>
</template>
