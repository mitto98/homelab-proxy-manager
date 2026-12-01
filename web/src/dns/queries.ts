import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type DnsSettingsInput } from '@/api/client'
import { dnsKey, dnsProvidersKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

export function useDnsSettingsQuery() {
  return useQuery({ queryKey: dnsKey, queryFn: api.getDnsSettings })
}

/** The provider names for the "Other" picker; the list never changes while the Panel runs. */
export function useDnsProvidersQuery() {
  return useQuery({ queryKey: dnsProvidersKey, queryFn: api.listDnsProviders, staleTime: Infinity })
}

export function useUpdateDnsSettings() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return useMutation({
    mutationFn: (input: DnsSettingsInput) => api.updateDnsSettings(input),
    onSuccess(applied) {
      // Changed credentials restart Traefik; the shell shows the notice.
      notices.traefikRestarted(applied.traefikRestarted)
      return qc.invalidateQueries({ queryKey: dnsKey })
    },
  })
}
