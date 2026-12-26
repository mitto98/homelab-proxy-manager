<script setup lang="ts">
import EditAction from '@/components/EditAction.vue'
import {
  createColumnHelper,
  FlexRender,
  columnFilteringFeature,
  globalFilteringFeature,
  createFilteredRowModel,
  tableFeatures,
  useTable,
} from '@tanstack/vue-table'
import { CircleAlert, LockIcon, TriangleAlert } from '@lucide/vue'
import { computed, h, ref } from 'vue'
import type { Entrypoint, Host, HostStatus } from '@/api/client'
import EmptyState from '@/components/feedback/EmptyState.vue'
import { entrypointNames } from '@/entrypoints/schema'
import StatusBadge from '@/components/hosts/StatusBadge.vue'
import { statusView } from '@/hosts/status'
import { useCanWrite } from '@/composables/useCanWrite'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

// `statuses` is keyed by host id; a host without an entry (not answered yet) shows as unknown.
// `entrypoints` names the Entrypoints column; undefined while not loaded.
const props = defineProps<{
  hosts: Host[]
  statuses?: Record<number, HostStatus>
  entrypoints?: Entrypoint[]
}>()
const emit = defineEmits<{ add: []; edit: [host: Host] }>()
const canWrite = useCanWrite()

// Only what the table uses is registered (TanStack Table v9 tree-shakes the rest).
const features = tableFeatures({
  columnFilteringFeature,
  globalFilteringFeature,
  filteredRowModel: createFilteredRowModel(),
})
const columnHelper = createColumnHelper<typeof features, Host>()

const columns = columnHelper.columns([
  // The search box filters on this column's text: every domain, not just the first.
  columnHelper.accessor((host) => host.domains.join(' '), {
    id: 'domains',
    header: 'Domains',
    cell: ({ row }) => {
      const [first, ...more] = row.original.domains
      return h('div', { class: 'flex items-center gap-2' }, [
        h('span', { class: 'font-medium' }, first),
        row.original.acmeResolverId != null || row.original.customCertificateId != null
          ? h(
              Badge,
              {
                variant: 'outline',
                'data-testid': 'tls-indicator',
                title: row.original.forceHttps
                  ? 'HTTPS with a certificate; HTTP is redirected'
                  : 'HTTPS with a certificate',
                class:
                  'border-emerald-600/40 bg-emerald-600/10 text-emerald-700 dark:text-emerald-400',
              },
              () => [h(LockIcon, { class: 'size-3', 'aria-hidden': 'true' }), 'TLS'],
            )
          : null,
        more.length > 0
          ? h(
              Badge,
              { variant: 'secondary', title: row.original.domains.join('\n') },
              () => `+${more.length}`,
            )
          : null,
      ])
    },
  }),
  columnHelper.display({
    id: 'upstream',
    header: 'Upstream',
    cell: ({ row }) => {
      const h0 = row.original
      return h(
        'span',
        { class: 'font-mono text-xs' },
        `${h0.upstreamScheme}://${h0.upstreamHost}:${h0.upstreamPort}`,
      )
    },
  }),
  columnHelper.display({
    id: 'entrypoints',
    header: 'Entrypoints',
    cell: ({ row }) => {
      const ids = row.original.entrypointIds
      // No list yet (loading or failed): a dash, not made-up "Entrypoint 1" names.
      if (!props.entrypoints || ids.length === 0) {
        return h('span', { class: 'text-muted-foreground' }, '—')
      }
      // One name per line, truncated, so the column stays narrow.
      return h(
        'div',
        entrypointNames(ids, props.entrypoints).map((name) =>
          h(
            'span',
            {
              class: 'block max-w-28 truncate xl:max-w-48',
              title: name,
              'data-testid': 'entrypoint-name',
            },
            name,
          ),
        ),
      )
    },
  }),
  columnHelper.display({
    id: 'status',
    header: 'Status',
    cell: ({ row }) => {
      const view = statusView(row.original, props.statuses?.[row.original.id])
      return h('div', { class: 'flex items-center gap-2' }, [
        h(StatusBadge, { kind: view.kind, label: view.label }),
        // The error icon carries Traefik's text as a tooltip (title) and for
        // screen readers (aria-label); the full text is in the slide-over.
        view.kind === 'failed' || (view.kind === 'warning' && view.message)
          ? h(
              'span',
              {
                title: view.message,
                role: 'img',
                'aria-label': view.message,
                'data-testid': 'status-icon',
              },
              h(view.kind === 'failed' ? CircleAlert : TriangleAlert, {
                class: view.kind === 'failed' ? 'size-4 text-red-600' : 'size-4 text-amber-600',
                'aria-hidden': 'true',
              }),
            )
          : null,
      ])
    },
  }),
  columnHelper.display({
    id: 'actions',
    header: () => h('span', { class: 'sr-only' }, 'Actions'),
    cell: ({ row }) =>
      h('div', { class: 'flex justify-end' }, [
        h(EditAction, {
          name: row.original.domains[0] ?? '',
          onOpen: () => emit('edit', row.original),
        }),
      ]),
  }),
])

// By first domain, the one the row shows. The server sends the oldest host first.
const sortedHosts = computed(() =>
  [...props.hosts].sort((a, b) => (a.domains[0] ?? '').localeCompare(b.domains[0] ?? '')),
)

const search = ref('')
const table = useTable({
  features,
  columns,
  get data() {
    return sortedHosts.value
  },
  state: {
    get globalFilter() {
      return search.value.trim()
    },
  },
})

const rows = computed(() => table.getRowModel().rows)
</script>

<template>
  <div class="space-y-4">
    <div class="flex items-center justify-between gap-3">
      <Input
        v-model="search"
        type="search"
        placeholder="Search domains"
        aria-label="Search domains"
        class="max-w-xs"
      />
      <Button v-if="canWrite" @click="emit('add')">Add Proxy Host</Button>
    </div>
    <div class="overflow-hidden rounded-lg border">
      <Table>
        <TableHeader class="bg-muted/50">
          <TableRow v-for="group in table.getHeaderGroups()" :key="group.id">
            <TableHead v-for="header in group.headers" :key="header.id">
              <FlexRender v-if="!header.isPlaceholder" :header="header" />
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in rows" :key="row.id" :data-testid="`host-row-${row.original.id}`">
            <TableCell v-for="cell in row.getAllCells()" :key="cell.id">
              <FlexRender :cell="cell" />
            </TableCell>
          </TableRow>
          <TableRow v-if="rows.length === 0">
            <TableCell v-if="hosts.length === 0" :colspan="columns.length">
              <EmptyState
                title="No proxy hosts yet"
                description="Add a host to route a domain to a service on your network."
              />
            </TableCell>
            <TableCell
              v-else
              :colspan="columns.length"
              class="text-muted-foreground h-24 text-center"
            >
              No hosts match "{{ search.trim() }}"
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
