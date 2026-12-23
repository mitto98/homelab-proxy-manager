import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import EditAction from '@/components/EditAction.vue'
import { admin, signedInPinia, viewer } from '@/test/helpers'

let wrapper: ReturnType<typeof mountAs>
const mountAs = (user: typeof admin | typeof viewer) =>
  mount(EditAction, {
    props: { name: 'nas' },
    global: { plugins: [signedInPinia(user)] },
    attachTo: document.body,
  })
afterEach(() => wrapper.unmount())

describe('EditAction', () => {
  it.each([
    [admin, 'Edit'],
    [viewer, 'View'],
  ] as const)('is an icon named for what %o can do, with a tooltip', async (user, label) => {
    wrapper = mountAs(user)
    const button = wrapper.get('button')
    expect(button.text()).toBe('')
    expect(button.attributes('aria-label')).toBe(`${label} nas`)
    button.element.focus()
    await vi.waitFor(() =>
      expect(document.body.querySelector('[role=tooltip]')?.textContent).toBe(label),
    )
    await button.trigger('click')
    expect(wrapper.emitted('open')).toHaveLength(1)
  })
})
