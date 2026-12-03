import { afterEach, describe, expect, it } from 'vitest'
import type { User } from '@/api/client'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

const signedIn = {
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, admin),
}

// mountApp attaches to the body; do not let one test's app answer the next one's queries.
afterEach(() => {
  document.body.innerHTML = ''
})

// The sheet and the dialogs render in portals, so drive them through the document.
function button(text: string) {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  return el
}
const click = (text: string) => button(text).click()
function field(label: string) {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )
  if (!l) throw new Error(`no field ${label}`)
  return document.getElementById(l.htmlFor) as HTMLInputElement | HTMLSelectElement
}
function fill(label: string, value: string) {
  const el = field(label)
  el.value = value
  el.dispatchEvent(
    new Event(el instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }),
  )
}
const text = () => document.body.textContent ?? ''

describe('Users page', () => {
  it('lists username, role and created date', async () => {
    mockApi({ ...signedIn, 'GET /api/users': () => json(200, [admin, viewer]) })
    const { wrapper } = await mountApp('/users')
    await settle()
    expect(wrapper.get('h1').text()).toBe('Users')
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('admin')
    expect(rows[0]!.text()).toContain('you')
    expect(rows[1]!.text()).toContain('viewer')
    expect(rows[1]!.text()).not.toContain('you')
    expect(rows[1]!.text()).toContain(new Date(viewer.createdAt).toLocaleDateString())
    wrapper.unmount()
  })

  it('adds a user with the form values, closes, and the list is refetched', async () => {
    let stored: User[] = [admin]
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, stored),
      'POST /api/users': (req) => {
        const b = req.body as { username: string; role: 'admin' | 'viewer' }
        stored = [
          ...stored,
          { id: 5, username: b.username, role: b.role, createdAt: '2026-02-01T00:00:00Z' },
        ]
        return json(201, stored[1])
      },
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    click('Add User')
    await settle()
    expect(text()).toContain('Add User')
    // Nothing to save yet.
    expect(button('Save').hasAttribute('disabled')).toBe(true)
    expect(text()).not.toContain('Unsaved changes')
    fill('Username', '  newbie  ')
    fill('Password', 'twelve chars!')
    await settle()
    expect(text()).toContain('Unsaved changes')
    click('Save')
    await settle()
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.body).toEqual({ username: 'newbie', role: 'viewer', password: 'twelve chars!' })
    expect(post.contentType).toBe('application/json')
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/api/users')).toHaveLength(2)
    expect(wrapper.text()).toContain('newbie')
    expect(document.body.querySelector('[data-slot=sheet-content]')).toBeNull()
    wrapper.unmount()
  })

  it('shows Account and Password as separate sections', async () => {
    mockApi({ ...signedIn, 'GET /api/users': () => json(200, [admin]) })
    const { wrapper } = await mountApp('/users')
    await settle()
    click('Add User')
    await settle()
    const sections = [...document.body.querySelectorAll('section h3')].map((h) => h.textContent)
    expect(sections).toEqual(['Account', 'Password'])
    wrapper.unmount()
  })

  it('does not send a short password and shows why', async () => {
    const { calls } = mockApi({ ...signedIn, 'GET /api/users': () => json(200, [admin]) })
    const { wrapper } = await mountApp('/users')
    await settle()
    click('Add User')
    await settle()
    fill('Username', 'newbie')
    fill('Password', 'p'.repeat(11))
    await settle()
    click('Save')
    await settle()
    expect(text()).toContain('At least 12 characters')
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
    wrapper.unmount()
  })

  it('shows a taken username on the username field and keeps the form open', async () => {
    mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, [admin]),
      'POST /api/users': () =>
        json(409, { error: 'a user named "newbie" already exists', field: 'username' }),
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    click('Add User')
    await settle()
    fill('Username', 'newbie')
    fill('Password', 'twelve chars!')
    await settle()
    click('Save')
    await settle()
    expect(text()).toContain('a user named "newbie" already exists')
    expect(document.body.querySelector('[data-slot=sheet-content]')).not.toBeNull()
    wrapper.unmount()
  })

  it('edits a user: username fixed, empty password not sent, role change sent', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, [admin, viewer]),
      'PUT /api/users/2': () => json(200, { ...viewer, role: 'admin' }),
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit viewer"]')!.click()
    await settle()
    expect(text()).toContain('Edit User')
    expect(field('Username').value).toBe('viewer')
    expect(field('Username').disabled).toBe(true)
    expect(field('New password').value).toBe('')
    expect(button('Save').hasAttribute('disabled')).toBe(true)
    fill('Role', 'admin')
    await settle()
    expect(text()).toContain('Unsaved changes')
    click('Save')
    await settle()
    expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({ role: 'admin' })
    wrapper.unmount()
  })

  it('sends a new password only when one was typed', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, [admin, viewer]),
      'PUT /api/users/2': () => json(200, viewer),
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit viewer"]')!.click()
    await settle()
    fill('New password', 'a fresh password')
    await settle()
    click('Save')
    await settle()
    expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({
      role: 'viewer',
      password: 'a fresh password',
    })
    wrapper.unmount()
  })

  it('shows the last-admin refusal clearly on the role field', async () => {
    mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, [admin]),
      'PUT /api/users/1': () =>
        json(409, {
          error: 'the last admin cannot be demoted: make another user an admin first',
          field: 'role',
        }),
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit admin"]')!.click()
    await settle()
    fill('Role', 'viewer')
    await settle()
    click('Save')
    await settle()
    expect(text()).toContain('the last admin cannot be demoted')
    expect(document.body.querySelector('[data-slot=sheet-content]')).not.toBeNull()
    wrapper.unmount()
  })

  it('shows the last-admin refusal when deleting', async () => {
    mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, [admin]),
      'DELETE /api/users/1': () =>
        json(409, { error: 'the last admin cannot be deleted: make another user an admin first' }),
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit admin"]')!.click()
    await settle()
    click('Delete')
    await settle()
    expect(text()).toContain('This is your own account')
    click('Delete user')
    await settle()
    const alert = document.body.querySelector('[role=alert]')
    expect(alert?.textContent).toContain('the last admin cannot be deleted')
    expect(document.body.querySelector('[data-slot=sheet-content]')).not.toBeNull()
    wrapper.unmount()
  })

  it('deletes a user only after confirming, and the row disappears', async () => {
    let stored = [admin, viewer]
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/users': () => json(200, stored),
      'DELETE /api/users/2': () => {
        stored = [admin]
        return json(204)
      },
    })
    const { wrapper } = await mountApp('/users')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit viewer"]')!.click()
    await settle()
    click('Delete')
    await settle()
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(0)
    click('Keep user')
    await settle()
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(0)
    click('Delete')
    await settle()
    click('Delete user')
    await settle()
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(1)
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    wrapper.unmount()
  })

  it('asks before discarding unsaved input', async () => {
    mockApi({ ...signedIn, 'GET /api/users': () => json(200, [admin]) })
    const { wrapper } = await mountApp('/users')
    await settle()
    click('Add User')
    await settle()
    fill('Username', 'typed')
    await settle()
    document.body
      .querySelector<HTMLButtonElement>('[data-slot=sheet-content] button.absolute')!
      .click()
    await settle()
    expect(text()).toContain('Discard your changes?')
    click('Keep editing')
    await settle()
    expect(field('Username').value).toBe('typed')
    wrapper.unmount()
  })
})

describe('admin-only navigation', () => {
  const asViewer = {
    'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
    'GET /api/auth/me': () => json(200, viewer),
  }

  it('shows the Users entry to admins', async () => {
    mockApi({ ...signedIn, 'GET /api/hosts': () => json(200, []) })
    const { wrapper } = await mountApp('/hosts')
    expect(wrapper.findAll('nav a').map((a) => a.text())).toContain('Users')
    wrapper.unmount()
  })

  it('hides the Users entry from viewers and sends them away from /users', async () => {
    const { calls } = mockApi({ ...asViewer, 'GET /api/hosts': () => json(200, []) })
    const { wrapper, router } = await mountApp('/users')
    expect(router.currentRoute.value.path).toBe('/hosts')
    expect(wrapper.findAll('nav a').map((a) => a.text())).not.toContain('Users')
    expect(calls.some((c) => c.path === '/api/users')).toBe(false)
    wrapper.unmount()
  })
})
