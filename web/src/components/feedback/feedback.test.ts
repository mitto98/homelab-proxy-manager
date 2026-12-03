import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import ConfirmDialog from './ConfirmDialog.vue'
import EmptyState from './EmptyState.vue'
import ErrorState from './ErrorState.vue'
import LoadingSkeleton from './LoadingSkeleton.vue'
import ToastViewport from './ToastViewport.vue'
import { ApiError } from '@/api/client'
import { clearToasts, notifyNetworkError, pushToast, toasts } from '@/toasts'

afterEach(() => {
  clearToasts()
  document.body.innerHTML = ''
})

describe('EmptyState', () => {
  it('shows the title, the description and an action slot', () => {
    const w = mount(EmptyState, {
      props: { title: 'No hosts yet', description: 'Add one.' },
      slots: { default: '<button>Add</button>' },
    })
    expect(w.text()).toContain('No hosts yet')
    expect(w.text()).toContain('Add one.')
    expect(w.find('button').exists()).toBe(true)
  })

  it('renders no description or action when none is given', () => {
    const w = mount(EmptyState, { props: { title: 'Nothing' } })
    expect(w.findAll('p')).toHaveLength(1)
    expect(w.find('button').exists()).toBe(false)
  })
})

describe('LoadingSkeleton', () => {
  it('is a busy status region with an accessible label', () => {
    const w = mount(LoadingSkeleton, { props: { label: 'Loading hosts' } })
    const region = w.get('[role=status]')
    expect(region.attributes('aria-busy')).toBe('true')
    expect(region.text()).toContain('Loading hosts')
  })

  it('draws the requested number of rows', () => {
    const w = mount(LoadingSkeleton, { props: { rows: 3 } })
    expect(w.findAll('[aria-hidden=true] > div')).toHaveLength(4) // header plus 3 rows
  })
})

describe('ErrorState', () => {
  it('announces the problem and offers a retry', async () => {
    const w = mount(ErrorState, { props: { title: 'Could not load X', message: 'boom' } })
    expect(w.get('[role=alert]').text()).toContain('Could not load X')
    expect(w.text()).toContain('boom')
    await w.get('button').trigger('click')
    expect(w.emitted('retry')).toHaveLength(1)
  })

  it('disables the button while retrying', async () => {
    const w = mount(ErrorState, { props: { title: 'Could not load X', retrying: true } })
    const button = w.get('button')
    expect(button.attributes('disabled')).toBeDefined()
    expect(button.text()).toBe('Retrying...')
  })
})

describe('ConfirmDialog', () => {
  async function mountDialog() {
    const w = mount(ConfirmDialog, {
      props: {
        open: true,
        title: 'Delete this thing?',
        description: 'It is gone for good.',
        confirmLabel: 'Delete thing',
        cancelLabel: 'Keep thing',
      },
      attachTo: document.body,
    })
    await flushPromises() // the dialog renders in a portal
    return w
  }
  const button = (name: string) =>
    [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === name)

  it('shows the title, the description and both buttons', async () => {
    await mountDialog()
    expect(document.body.querySelector('[role=alertdialog]')?.textContent).toContain(
      'Delete this thing?',
    )
    expect(document.body.textContent).toContain('It is gone for good.')
    expect(button('Delete thing')).toBeTruthy()
    expect(button('Keep thing')).toBeTruthy()
  })

  it('emits confirm only from the confirm button', async () => {
    const w = await mountDialog()
    button('Keep thing')!.click()
    await nextTick()
    expect(w.emitted('confirm')).toBeUndefined()
    expect(w.emitted('update:open')?.at(-1)).toEqual([false])
  })

  it('emits confirm and closes when confirmed', async () => {
    const w = await mountDialog()
    button('Delete thing')!.click()
    await nextTick()
    expect(w.emitted('confirm')).toHaveLength(1)
    expect(w.emitted('update:open')?.at(-1)).toEqual([false])
  })
})

describe('toasts', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows a toast and removes it after its lifetime', async () => {
    const w = mount(ToastViewport)
    pushToast('success', 'Saved')
    await nextTick()
    expect(w.get('[data-testid=toast]').text()).toContain('Saved')
    vi.advanceTimersByTime(4001)
    await nextTick()
    expect(w.find('[data-testid=toast]').exists()).toBe(false)
  })

  it('keeps an error longer than a success', () => {
    pushToast('error', 'Bad')
    vi.advanceTimersByTime(4001)
    expect(toasts.value).toHaveLength(1)
    vi.advanceTimersByTime(4000)
    expect(toasts.value).toHaveLength(0)
  })

  it('does not stack the same message twice', () => {
    pushToast('error', 'Same')
    pushToast('error', 'Same')
    expect(toasts.value).toHaveLength(1)
  })

  it('can be dismissed by hand', async () => {
    const w = mount(ToastViewport)
    pushToast('info', 'Hello')
    await nextTick()
    await w.get('button[aria-label=Dismiss]').trigger('click')
    expect(toasts.value).toHaveLength(0)
  })

  it('has a live region that exists before any toast', () => {
    const w = mount(ToastViewport)
    expect(w.get('[role=region]').attributes('aria-live')).toBe('polite')
  })

  it('toasts only for an error that got no answer', () => {
    expect(notifyNetworkError(new ApiError(500, 'internal error'))).toBe(false)
    expect(notifyNetworkError(new Error('x'))).toBe(false)
    expect(toasts.value).toHaveLength(0)
    expect(notifyNetworkError(new ApiError(0, 'Could not reach the server'))).toBe(true)
    expect(toasts.value).toHaveLength(1)
  })
})
