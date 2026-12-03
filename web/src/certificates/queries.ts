import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type CustomCertificateCreate, type CustomCertificateUpdate } from '@/api/client'
import { certificatesKey, hostsKey, issuedCertificatesKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

/** What Traefik has issued (acme.json), read on demand: it changes without the Panel doing anything. */
export function useIssuedCertificatesQuery() {
  return useQuery({ queryKey: issuedCertificatesKey, queryFn: api.listIssuedCertificates })
}

/** All custom certificates, oldest first (the server's order). */
export function useCertificatesQuery() {
  return useQuery({ queryKey: certificatesKey, queryFn: api.listCertificates })
}

// A certificate change refetches the list; hosts are refetched too because a
// replacement changes what they are served with. The notice is cleared (these
// never restart Traefik) like any mutation that does not.
function useAfterCertificateMutation() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return (applied: { traefikRestarted: boolean }) => {
    notices.traefikRestarted(applied.traefikRestarted)
    return Promise.all([
      qc.invalidateQueries({ queryKey: certificatesKey }),
      qc.invalidateQueries({ queryKey: hostsKey }),
    ])
  }
}

export function useCreateCertificate() {
  const after = useAfterCertificateMutation()
  return useMutation({
    mutationFn: (input: CustomCertificateCreate) => api.createCertificate(input),
    onSuccess: after,
  })
}

export function useUpdateCertificate() {
  const after = useAfterCertificateMutation()
  return useMutation({
    mutationFn: (v: { id: number; input: CustomCertificateUpdate }) =>
      api.updateCertificate(v.id, v.input),
    onSuccess: after,
  })
}

export function useDeleteCertificate() {
  const after = useAfterCertificateMutation()
  return useMutation({
    mutationFn: (id: number) => api.deleteCertificate(id),
    onSuccess: after,
  })
}
