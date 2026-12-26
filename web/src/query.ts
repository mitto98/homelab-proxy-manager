import { QueryClient } from '@tanstack/vue-query'
import type { Api } from '@/api/client'

export const statusKey = ['status'] as const
export const usersKey = ['users'] as const
export const hostsKey = ['hosts'] as const
export const redirectionHostsKey = ['redirection-hosts'] as const
export const hostStatusesKey = ['host-statuses'] as const
export const systemStatusKey = ['system-status'] as const
export const updatesKey = ['updates'] as const
export const traefikUpdateKey = ['traefik-update'] as const
export const resolversKey = ['acme-resolvers'] as const
export const entrypointsKey = ['entrypoints'] as const
export const certificatesKey = ['custom-certificates'] as const
export const authoritiesKey = ['certificate-authorities'] as const
export const issuedCertificatesKey = ['issued-certificates'] as const
export const accessListsKey = ['access-lists'] as const
export const settingsKey = ['settings'] as const
export const dnsKey = ['settings', 'dns'] as const
export const dnsProvidersKey = ['dns-providers'] as const
export const logSettingsKey = ['settings', 'logs'] as const

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false } },
  })
}

/** GET /status. Once setup is done it cannot become required again, so trust that answer. */
export function fetchStatus(qc: QueryClient, api: Api) {
  return qc.fetchQuery({
    queryKey: statusKey,
    queryFn: api.getStatus,
    staleTime: (q) => (q.state.data?.setupRequired === false ? Infinity : 0),
  })
}
