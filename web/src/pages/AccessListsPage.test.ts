import { afterEach, describe, expect, it } from 'vitest'
import type { AccessList } from '@/api/client'
import { admin, json, mockApi, mountApp, settle } from '@/test/helpers'

const signedIn = {
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, admin),
}

const family: AccessList = {
  id: 3,
  name: 'Family',
  users: [{ username: 'alice' }, { username: 'bob' }],
  rules: ['192.168.0.0/16'],
  hostCount: 2,
}
const open: AccessList = { id: 4, name: 'Open', users: [], rules: [], hostCount: 0 }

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
const clickAria = (label: string) =>
  (document.body.querySelector(`[aria-label="${label}"]`) as HTMLElement).click()
function field(label: string) {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )
  if (!l) throw new Error(`no field ${label}`)
  return document.getElementById(l.htmlFor) as HTMLInputElement
}
function fill(label: string, value: string) {
  const el = field(label)
  el.value = value
  el.dispatchEvent(new Event('input', { bubbles: true }))
}
async function addRule(value: string) {
  fill('Networks', value)
  field('Networks').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  await settle()
}
const text = () => document.body.textContent ?? ''

describe('Access Lists page', () => {
  it('lists names, counts and flags an empty list as no restriction', async () => {
    mockApi({ ...signedIn, 'GET /api/access-lists': () => json(200, [family, open]) })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    expect(wrapper.get('h1').text()).toBe('Access Lists')
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('Family')
    expect(rows[0]!.text()).toContain('2 users')
    expect(rows[0]!.text()).toContain('1 network')
    expect(rows[0]!.text()).toContain('2 hosts')
    expect(rows[0]!.text()).not.toContain('no restriction active')
    expect(rows[1]!.text()).toContain('no restriction active')
    expect(wrapper.get('nav').text()).toContain('Access Lists')
    wrapper.unmount()
  })

  it('creates a list with a rule and a user, sending the password once', async () => {
    let stored: AccessList[] = []
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/access-lists': () => json(200, stored),
      'POST /api/access-lists': () => {
        stored = [family]
        return json(201, family) // the server answers with the stored list
      },
    })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    click('Add Access List')
    await settle()
    const sections = [...document.body.querySelectorAll('section h3')].map((h) => h.textContent)
    expect(sections).toEqual(['Details', 'Allowed networks', 'Users'])
    expect(button('Save').hasAttribute('disabled')).toBe(true)
    // An empty draft says that nothing is restricted.
    expect(text()).toContain('No restriction active')

    fill('Name', '  Family ')
    await addRule('192.168.0.0/16')
    click('Add user')
    await settle()
    fill('Username of user 1', 'alice')
    fill('Password of user 1', 'correct horse battery')
    await settle()
    expect(text()).not.toContain('No restriction active')
    click('Save')
    await settle()
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.body).toEqual({
      name: 'Family',
      users: [{ username: 'alice', password: 'correct horse battery' }],
      rules: ['192.168.0.0/16'],
    })
    expect(post.contentType).toBe('application/json')
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/api/access-lists')).toHaveLength(
      2,
    )
    expect(wrapper.text()).toContain('Family')
    expect(document.body.querySelector('[data-slot=sheet-content]')).toBeNull()
    wrapper.unmount()
  })

  it('does not send a short password or an empty username and shows why', async () => {
    const { calls } = mockApi({ ...signedIn, 'GET /api/access-lists': () => json(200, []) })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    click('Add Access List')
    await settle()
    fill('Name', 'x')
    click('Add user')
    await settle()
    fill('Password of user 1', 'short')
    await settle()
    click('Save')
    await settle()
    expect(text()).toContain('Enter a username')
    expect(text()).toContain('at least 12 characters')
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
    wrapper.unmount()
  })

  it('edits without resending passwords of users that keep theirs', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/access-lists': () => json(200, [family]),
      'PUT /api/access-lists/3': () => json(200, family),
    })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    clickAria('Edit Family')
    await settle()
    expect(text()).toContain('Edit Access List')
    // Existing usernames cannot be renamed; their password is optional.
    expect(field('Username of user 1').disabled).toBe(true)
    expect(field('Password of user 1').placeholder).toBe('Leave empty to keep')
    expect(button('Save').hasAttribute('disabled')).toBe(true)
    fill('Name', 'Relatives')
    await settle()
    click('Save')
    await settle()
    const put = calls.find((c) => c.method === 'PUT')!
    expect(put.body).toEqual({
      name: 'Relatives',
      users: [{ username: 'alice' }, { username: 'bob' }],
      rules: ['192.168.0.0/16'],
    })
    wrapper.unmount()
  })

  it('removes a user from the payload', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/access-lists': () => json(200, [family]),
      'PUT /api/access-lists/3': () => json(200, family),
    })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    clickAria('Edit Family')
    await settle()
    clickAria('Remove user alice')
    await settle()
    click('Save')
    await settle()
    expect((calls.find((c) => c.method === 'PUT')!.body as AccessList).users).toEqual([
      { username: 'bob' },
    ])
    wrapper.unmount()
  })

  it('shows a taken name on the name field and a rule error on the networks', async () => {
    mockApi({
      ...signedIn,
      'GET /api/access-lists': () => json(200, [open]),
      'PUT /api/access-lists/4': () =>
        json(400, { error: '"nope" is not a valid CIDR or IP address', field: 'rules' }),
      'POST /api/access-lists': () =>
        json(409, { error: 'an access list named "Open" already exists', field: 'name' }),
    })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    click('Add Access List')
    await settle()
    fill('Name', 'Open')
    await settle()
    click('Save')
    await settle()
    expect(text()).toContain('an access list named "Open" already exists')
    click('Cancel')
    await settle()
    clickAria('Edit Open')
    await settle()
    await addRule('nope')
    click('Save')
    await settle()
    expect(text()).toContain('is not a valid CIDR or IP address')
    expect(document.body.querySelector('[data-slot=sheet-content]')).not.toBeNull()
    wrapper.unmount()
  })

  it('names the hosts that block a deletion', async () => {
    mockApi({
      ...signedIn,
      'GET /api/access-lists': () => json(200, [family]),
      'DELETE /api/access-lists/3': () =>
        json(409, { error: 'the access list is used by hosts', domains: ['a.example.com'] }),
    })
    const { wrapper } = await mountApp('/access-lists')
    await settle()
    clickAria('Edit Family')
    await settle()
    click('Delete')
    await settle()
    click('Delete list')
    await settle()
    expect(text()).toContain('still used and cannot be deleted')
    expect(document.body.querySelector('[data-testid=blocked-by]')!.textContent).toContain(
      'a.example.com',
    )
    wrapper.unmount()
  })
})
