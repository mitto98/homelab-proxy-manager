import type { HostStatus } from '@/api/client'

/** What the UI shows for one host: derived once so the table and the slide-over agree. */
export type StatusKind = 'active' | 'applying' | 'warning' | 'failed' | 'disabled' | 'unknown'

export interface StatusView {
  kind: StatusKind
  label: string
  /** Traefik's or the Panel's own text; empty when there is nothing to say. Plain text. */
  message: string
}

/**
 * `status` is undefined until the first answer (and when the status call
 * fails). A disabled host is known without asking Traefik; any other host is
 * "unknown" then, not "active": the UI must not claim what it was not told.
 */
export function statusView(host: { enabled: boolean }, status: HostStatus | undefined): StatusView {
  if (!status) {
    return host.enabled
      ? { kind: 'unknown', label: 'unknown', message: '' }
      : { kind: 'disabled', label: 'disabled', message: '' }
  }
  // The server reports "applying" as active plus a flag; show it as its own state.
  if (status.state === 'active' && status.applying) {
    return { kind: 'applying', label: 'applying', message: status.message }
  }
  return { kind: status.state, label: status.state, message: status.message }
}
