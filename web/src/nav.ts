import {
  CornerUpRight,
  KeyRound,
  Network,
  ScrollText,
  Settings,
  ShieldCheck,
  Users,
} from '@lucide/vue'
import type { Component } from 'vue'

export interface NavItem {
  label: string
  to: string
  icon: Component
  /** Shown only to admins (the server enforces it; this only avoids a dead link). */
  adminOnly?: boolean
}

// Only pages that exist. Later slices add their entry here.
export const navItems: NavItem[] = [
  { label: 'Proxy Hosts', to: '/hosts', icon: Network },
  { label: 'Redirection Hosts', to: '/redirection-hosts', icon: CornerUpRight },
  { label: 'Certificates', to: '/certificates', icon: ShieldCheck },
  { label: 'Access Lists', to: '/access-lists', icon: KeyRound },
  { label: 'Logs', to: '/logs', icon: ScrollText, adminOnly: true },
  { label: 'Users', to: '/users', icon: Users, adminOnly: true },
  // Viewers may read the settings (GET /settings/dns is a viewer read); the form is read-only.
  { label: 'Settings', to: '/settings', icon: Settings },
]
