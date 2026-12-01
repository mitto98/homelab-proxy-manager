import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import StatusBox from './StatusBox.vue'
import type { StatusView } from '@/hosts/status'

const box = (status: StatusView) => mount(StatusBox, { props: { status } })

describe('StatusBox', () => {
  it("shows Traefik's real error strings for a failed host, one per line, unchanged", () => {
    const message = 'middleware "nope@file" does not exist\nentryPoint "x" does not exist'
    const w = box({ kind: 'failed', label: 'failed', message })
    expect(w.attributes('role')).toBe('alert')
    expect(w.attributes('data-tone')).toBe('failed')
    const text = w.get('[data-testid=status-message]')
    expect(text.element.textContent?.trim()).toBe(message)
    expect(text.classes()).toContain('whitespace-pre-line')
    expect(w.text()).not.toContain('connection refused')
  })

  it('shows the warning text for a warning host', () => {
    const w = box({
      kind: 'warning',
      label: 'warning',
      message: 'upstream not reachable: dial tcp 10.0.0.9:80: connect: connection refused',
    })
    expect(w.attributes('data-tone')).toBe('warning')
    expect(w.attributes('role')).toBe('status')
    expect(w.text()).toContain('upstream not reachable')
  })

  it('treats a message as text, never as HTML', () => {
    const w = box({ kind: 'failed', label: 'failed', message: '<img src=x onerror=alert(1)>' })
    expect(w.find('img').exists()).toBe(false)
    expect(w.get('[data-testid=status-message]').text()).toBe('<img src=x onerror=alert(1)>')
  })

  it('shows an applying note without a message body', () => {
    const w = box({ kind: 'applying', label: 'applying', message: 'Applying changes' })
    expect(w.attributes('data-tone')).toBe('applying')
    expect(w.text()).toBe('Applying changes')
  })

  it.each(['active', 'disabled', 'unknown'] as const)('shows nothing for %s', (kind) => {
    expect(box({ kind, label: kind, message: '' }).find('[data-testid=status-box]').exists()).toBe(
      false,
    )
  })
})
