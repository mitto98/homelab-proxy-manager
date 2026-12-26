import type { TraefikUpdate } from '@/api/client'

/** The phases in which the Panel is still doing something to Traefik. */
export function isRunning(phase: TraefikUpdate['phase'] | undefined): boolean {
  return (
    phase === 'downloading' ||
    phase === 'verifying' ||
    phase === 'restarting' ||
    phase === 'rolling_back'
  )
}

/** The line shown while an update or revert runs; empty when none does. */
export function progressText(s: TraefikUpdate): string {
  switch (s.phase) {
    case 'downloading':
      return `Downloading Traefik ${s.to}…`
    case 'verifying':
      return 'Checking the download…'
    case 'restarting':
      return 'Restarting Traefik…'
    // The rollback goes back to the version that ran before, which is `from`.
    case 'rolling_back':
      return `Traefik did not start, returning to ${s.from}…`
    default:
      return ''
  }
}

/** The line after an update or revert that went through; empty otherwise. */
export function outcomeText(s: TraefikUpdate): string {
  if (s.phase !== 'done') return ''
  return s.action === 'revert'
    ? `Traefik was returned to ${s.to}`
    : `Traefik was updated to ${s.to}`
}
