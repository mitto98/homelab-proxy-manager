import { nextTick } from 'vue'
import { afterEach, describe, expect, it } from 'vitest'
import { admin, json, mockApi, mountApp, settle } from '@/test/helpers'

const signedIn = {
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, admin),
  'GET /api/hosts': () => json(200, []),
}

afterEach(() => {
  document.body.innerHTML = ''
})

function button(text: string) {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  return el
}
function fill(label: string, value: string) {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )!
  const el = document.getElementById(l.htmlFor) as HTMLInputElement
  el.value = value
  el.dispatchEvent(new Event('input', { bubbles: true }))
}
const text = () => document.body.textContent ?? ''

async function openDialog(routes: Record<string, () => Response> = {}) {
  const api = mockApi({ ...signedIn, ...routes })
  const app = await mountApp('/hosts')
  await settle()
  button('Change password').click()
  await settle()
  return { ...api, ...app }
}

describe('change own password', () => {
  it('is reachable from the sidebar and asks for current, new and confirmation', async () => {
    const { wrapper } = await openDialog()
    expect(text()).toContain('Change your password')
    for (const l of ['Current password', 'New password', 'Confirm new password']) {
      expect(document.body.textContent).toContain(l)
    }
    wrapper.unmount()
  })

  it('sends current and new password, closes and shows a notice', async () => {
    const { calls, wrapper } = await openDialog({
      'POST /api/auth/password': () => json(204),
    })
    fill('Current password', 'the old one')
    fill('New password', 'a brand new password')
    fill('Confirm new password', 'a brand new password')
    await settle()
    submit()
    await settle()
    const post = calls.find((c) => c.path === '/api/auth/password')!
    expect(post.body).toEqual({
      currentPassword: 'the old one',
      newPassword: 'a brand new password',
    })
    expect(post.contentType).toBe('application/json')
    expect(document.body.querySelector('[role=dialog]')).toBeNull()
    expect(wrapper.get('[data-testid=notice]').text()).toContain('Password changed')
    wrapper.unmount()
  })

  it('checks the confirmation and the minimum before sending anything', async () => {
    const { calls, wrapper } = await openDialog()
    fill('Current password', 'the old one')
    fill('New password', 'short')
    fill('Confirm new password', 'different')
    await settle()
    submit()
    await settle()
    expect(text()).toContain('At least 12 characters')
    expect(text()).toContain('Passwords do not match')
    expect(calls.some((c) => c.path === '/api/auth/password')).toBe(false)
    wrapper.unmount()
  })

  it('shows a wrong current password on its own field and stays open', async () => {
    const { wrapper } = await openDialog({
      'POST /api/auth/password': () =>
        json(400, { error: 'the current password is not correct', field: 'currentPassword' }),
    })
    fill('Current password', 'wrong')
    fill('New password', 'a brand new password')
    fill('Confirm new password', 'a brand new password')
    await settle()
    submit()
    await settle()
    expect(text()).toContain('the current password is not correct')
    expect(document.body.querySelector('[role=dialog]')).not.toBeNull()
    wrapper.unmount()
  })

  it('disables the button while a submit is validating', async () => {
    const { wrapper } = await openDialog({ 'POST /api/auth/password': () => json(204) })
    fill('Current password', 'the old one')
    fill('New password', 'a brand new password')
    fill('Confirm new password', 'a brand new password')
    await settle()
    const form = document.body.querySelector('[role=dialog] form')!
    const submitBtn = form.querySelector<HTMLButtonElement>('button[type=submit]')!
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(submitBtn.disabled).toBe(true)
    await settle()
    wrapper.unmount()
  })

  it('starts empty each time it is opened', async () => {
    const { wrapper } = await openDialog()
    fill('Current password', 'typed')
    await settle()
    button('Cancel').click()
    await settle()
    button('Change password').click()
    await settle()
    const l = [...document.body.querySelectorAll('label')].find(
      (x) => x.textContent?.trim() === 'Current password',
    )!
    expect((document.getElementById(l.htmlFor) as HTMLInputElement).value).toBe('')
    wrapper.unmount()
  })
})

// The sidebar button and the dialog's submit share a label; submit the form itself.
function submit() {
  document.body
    .querySelector('[role=dialog] form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
}
