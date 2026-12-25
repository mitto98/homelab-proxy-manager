import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import {
  api,
  type CertificateAuthorityGenerate,
  type CertificateAuthorityUpload,
  type CustomCertificateCreate,
  type CustomCertificateUpdate,
  type IssueCertificateRequest,
} from '@/api/client'
import { authoritiesKey, certificatesKey, hostsKey, issuedCertificatesKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

/** What Traefik has issued (acme.json), read on demand: it changes without the Panel doing anything. */
export function useIssuedCertificatesQuery() {
  return useQuery({ queryKey: issuedCertificatesKey, queryFn: api.listIssuedCertificates })
}

/** The list is refetched after a failure too: a 404 means it is out of date. */
export function useDeleteIssuedCertificate() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return useMutation({
    mutationFn: (id: string) => api.deleteIssuedCertificate(id),
    onSuccess: (applied) => notices.traefikRestarted(applied.traefikRestarted),
    onSettled: () => qc.invalidateQueries({ queryKey: issuedCertificatesKey }),
  })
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

/** All certificate authorities, oldest first. */
export function useAuthoritiesQuery() {
  return useQuery({ queryKey: authoritiesKey, queryFn: api.listAuthorities })
}

function useAfterAuthorityMutation() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return (applied: { traefikRestarted: boolean }) => {
    notices.traefikRestarted(applied.traefikRestarted)
    return qc.invalidateQueries({ queryKey: authoritiesKey })
  }
}

export function useGenerateAuthority() {
  const after = useAfterAuthorityMutation()
  return useMutation({
    mutationFn: (input: CertificateAuthorityGenerate) => api.generateAuthority(input),
    onSuccess: after,
  })
}

export function useUploadAuthority() {
  const after = useAfterAuthorityMutation()
  return useMutation({
    mutationFn: (input: CertificateAuthorityUpload) => api.uploadAuthority(input),
    onSuccess: after,
  })
}

export function useDeleteAuthority() {
  const after = useAfterAuthorityMutation()
  return useMutation({ mutationFn: (id: number) => api.deleteAuthority(id), onSuccess: after })
}

export function useIssueCertificate() {
  const after = useAfterCertificateMutation()
  return useMutation({
    mutationFn: (v: { authorityId: number; input: IssueCertificateRequest }) =>
      api.issueCertificate(v.authorityId, v.input),
    onSuccess: after,
  })
}

export function useReissueCertificate() {
  const after = useAfterCertificateMutation()
  return useMutation({
    mutationFn: (v: { id: number; validityDays: number }) =>
      api.reissueCertificate(v.id, v.validityDays),
    onSuccess: after,
  })
}
