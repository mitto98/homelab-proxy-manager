// Takes the screenshots used in README.md and docs/user/ (docs/images/*.png).
//
//   node scripts/screenshots/capture.mjs          (from the repository root)
//
// It builds the frontend and the Go binary, starts the Panel on a free port with an
// empty data directory, a stand-in for Traefik's API (web/e2e/fake-traefik.mjs, so the
// status badges say "active") and a few local TCP listeners that play the upstream
// services (so the upstream probe finds them reachable), fills it with example data
// (example.org domains, a generated self-signed certificate), and drives the real UI
// with Chromium. Nothing here touches the network and nothing is left behind except
// the PNG files.
//
// The data is made up: domains are under example.org, the passwords are not real, and
// the fake Traefik writes no logs, so sample log lines stand in for Traefik's.
import { spawn, spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:net'
import { DatabaseSync } from 'node:sqlite'
import { tmpdir } from 'node:os'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../..', import.meta.url))
const web = join(root, 'web')
const outDir = join(root, 'docs', 'images')
const tmp = mkdtempSync(join(tmpdir(), 'hpm-shots-'))
// playwright lives in web/node_modules (npm ci there first).
const { chromium } = createRequire(join(web, 'package.json'))('playwright')

const admin = { username: 'admin', password: 'correct horse battery' }
const WIDTH = 1280
const HEIGHT = 640

function run(cmd, args, cwd) {
  const r = spawnSync(cmd, args, { cwd, stdio: 'inherit' })
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(' ')} failed`)
}

function freePort() {
  return new Promise((resolve, reject) => {
    const s = createServer()
    s.once('error', reject)
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address()
      s.close(() => resolve(port))
    })
  })
}

async function waitFor(url, what) {
  for (let i = 0; i < 100; i++) {
    try {
      if ((await fetch(url)).ok) return
    } catch {
      // not listening yet
    }
    await new Promise((r) => setTimeout(r, 100))
  }
  throw new Error(`${what} did not start`)
}

// The "services" the example hosts point at: they only accept connections, which is all
// the Panel's upstream probe asks for.
const upstreams = [8096, 8123, 9000, 3001, 5000, 8080]
const listeners = upstreams.map((port) => {
  const s = createServer((c) => c.destroy())
  s.listen(port, '127.0.0.1')
  return s
})

let panel
let fakeTraefik
let browser
try {
  run('npm', ['run', 'build'], web)
  const bin = join(tmp, 'homelab-proxy-manager')
  run('go', ['build', '-o', bin, './cmd/homelab-proxy-manager'], root)

  // A self-signed certificate for the "Custom" certificates tab.
  const certDir = join(tmp, 'cert')
  mkdirSync(certDir)
  run(
    'openssl',
    [
      'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '300',
      '-keyout', join(certDir, 'key.pem'), '-out', join(certDir, 'cert.pem'),
      '-subj', '/CN=home.example.org', '-addext', 'subjectAltName=DNS:*.home.example.org,DNS:home.example.org',
    ],
    root,
  )
  const certPem = readFileSync(join(certDir, 'cert.pem'), 'utf8')
  const keyPem = readFileSync(join(certDir, 'key.pem'), 'utf8')

  const traefikPort = await freePort()
  fakeTraefik = spawn('node', [join(web, 'e2e', 'fake-traefik.mjs')], {
    env: {
      ...process.env,
      FAKE_TRAEFIK_DIR: join(tmp, 'data', 'dynamic'),
      FAKE_TRAEFIK_PORT: String(traefikPort),
    },
    stdio: ['ignore', 'inherit', 'inherit'],
  })
  await waitFor(`http://127.0.0.1:${traefikPort}/api/version`, 'the fake Traefik API')

  const port = await freePort()
  const url = `http://127.0.0.1:${port}`
  const env = { ...process.env, HPM_DATA_DIR: join(tmp, 'data'), HPM_LISTEN: `127.0.0.1:${port}` }
  delete env.HPM_TRAEFIK_CONTROLLER
  panel = spawn(bin, [], { env, stdio: ['ignore', 'inherit', 'inherit'] })
  await waitFor(`${url}/api/status`, 'the Panel')
  const db = new DatabaseSync(join(tmp, 'data', 'panel.db'))
  db.exec('PRAGMA busy_timeout = 5000')
  db.prepare('UPDATE settings SET api_port = ? WHERE id = 1').run(traefikPort)
  db.close()

  mkdirSync(outDir, { recursive: true })
  // The sandbox's pre-installed Chromium when there is one (as web/playwright.config.ts
  // does), otherwise the browser Playwright downloaded.
  const sandboxChromium = '/opt/pw-browsers/chromium'
  browser = await chromium.launch(
    existsSync(sandboxChromium) ? { executablePath: sandboxChromium, args: ['--no-sandbox'] } : {},
  )
  const ctx = await browser.newContext({
    viewport: { width: WIDTH, height: HEIGHT },
    deviceScaleFactor: 2,
    colorScheme: 'light',
    locale: 'en-US',
  })
  const page = await ctx.newPage()
  const shot = async (name, opts = {}) => {
    await page.screenshot({ path: join(outDir, `${name}.png`), ...opts })
    console.log('wrote', `docs/images/${name}.png`)
  }

  // 1. First run: the setup page, then the admin.
  await page.goto(`${url}/`)
  await page.getByText('Create the first administrator').waitFor()
  await page.getByLabel('Username', { exact: true }).fill(admin.username)
  await page.getByLabel('Password', { exact: true }).fill(admin.password)
  await page.getByLabel('Confirm password').fill(admin.password)
  await shot('setup')
  await page.getByRole('button', { name: 'Create admin' }).click()
  await page.waitForURL(/\/hosts$/)

  // 2. Example data, through the API as the admin (the session cookie is in ctx).
  const api = ctx.request
  const post = async (path, data) => {
    const r = await api.post(`${url}/api${path}`, { data })
    if (r.status() !== 201) throw new Error(`${path}: ${r.status()} ${await r.text()}`)
    return (await r.json()).id
  }
  await post('/users', { username: 'guest', password: 'a viewer password', role: 'viewer' })
  await post('/users', { username: 'sam', password: 'another good password', role: 'admin' })
  await post('/acme-resolvers', {
    name: 'letsencrypt',
    email: 'admin@example.org',
    challenge: 'http',
    useStaging: false,
  })
  await post('/acme-resolvers', {
    name: 'letsencrypt-staging',
    email: 'admin@example.org',
    challenge: 'tls',
    useStaging: true,
  })
  const custom = await post('/custom-certificates', {
    name: 'home.example.org (wildcard)',
    certificatePem: certPem,
    privateKey: keyPem,
  })
  const family = await post('/access-lists', {
    name: 'family',
    users: [
      { username: 'alice', password: 'correct horse battery' },
      { username: 'bob', password: 'staple battery horse' },
    ],
    rules: ['192.168.1.0/24'],
  })
  await post('/access-lists', { name: 'lan-only', users: [], rules: ['192.168.0.0/16', '10.0.0.0/8'] })
  const host = (domains, upstreamPort, extra = {}) =>
    post('/hosts', {
      domains,
      upstreamScheme: 'http',
      upstreamHost: '127.0.0.1',
      upstreamPort,
      upstreamSkipTlsVerify: false,
      enabled: true,
      forceHttps: false,
      hstsEnabled: false,
      hstsIncludeSubdomains: false,
      ...extra,
    })
  await host(['jellyfin.home.example.org'], 8096, {
    customCertificateId: custom,
    forceHttps: true,
    hstsEnabled: true,
  })
  await host(['home.example.org', 'ha.home.example.org'], 8123, {
    customCertificateId: custom,
    forceHttps: true,
  })
  await host(['portainer.home.example.org'], 9000, { customCertificateId: custom, accessListId: family })
  await host(['grafana.home.example.org'], 3001, { customCertificateId: custom, forceHttps: true, hstsEnabled: true })
  await host(['registry.home.example.org'], 5000)
  await host(['wiki.home.example.org'], 8080, { enabled: false })
  await post('/redirection-hosts', {
    domains: ['old.example.org', 'www.old.example.org'],
    redirectTarget: 'https://new.example.org',
    redirectStatusCode: 301,
    redirectPreservePath: true,
    forceHttps: false,
  })
  await post('/redirection-hosts', {
    domains: ['go.home.example.org'],
    redirectTarget: 'https://docs.example.org/start',
    redirectStatusCode: 302,
    redirectPreservePath: false,
    forceHttps: false,
  })

  // Give the upstream probe and the status badges time to settle.
  await page.goto(`${url}/hosts`)
  await page.getByRole('row').filter({ hasText: 'jellyfin' }).getByTestId('status-badge').waitFor()
  await page.waitForFunction(
    () => [...document.querySelectorAll('[data-testid="status-badge"]')].every((b) => !/applying/i.test(b.textContent ?? '')),
    null,
    { timeout: 30000 },
  )
  await page.waitForTimeout(1500)

  // 3. Proxy Hosts and one host's form.
  await shot('hosts')
  await page.getByRole('row').filter({ hasText: 'jellyfin' }).getByRole('button', { name: /Edit/ }).click()
  const sheet = page.getByRole('dialog')
  await sheet.waitFor()
  await page.waitForTimeout(600)
  await page.setViewportSize({ width: WIDTH, height: 1180 })
  await shot('host-edit')
  await page.keyboard.press('Escape')
  await page.setViewportSize({ width: WIDTH, height: HEIGHT })

  // 4. The other pages.
  await page.goto(`${url}/redirection-hosts`)
  await page.getByRole('row').filter({ hasText: 'old.example.org' }).waitFor()
  await page.waitForTimeout(1200)
  await shot('redirection-hosts')

  await page.goto(`${url}/certificates`)
  await page.getByRole('row').filter({ hasText: 'letsencrypt' }).first().waitFor()
  await shot('certificates')
  await page.getByRole('tab', { name: 'Custom' }).click()
  await page.getByRole('row').filter({ hasText: 'wildcard' }).waitFor()
  await shot('certificates-custom')

  await page.goto(`${url}/access-lists`)
  await page.getByRole('row').filter({ hasText: 'family' }).waitFor()
  await shot('access-lists')
  await page.getByRole('row').filter({ hasText: 'family' }).getByRole('button', { name: /Edit/ }).click()
  await page.getByRole('dialog').waitFor()
  await page.waitForTimeout(600)
  await shot('access-list-edit')
  await page.keyboard.press('Escape')

  await page.goto(`${url}/users`)
  await page.getByRole('row').filter({ hasText: 'guest' }).waitFor()
  await shot('users')

  await page.goto(`${url}/settings`)
  await page.getByRole('heading', { name: 'Settings' }).first().waitFor()
  await page.waitForTimeout(600)
  await shot('settings')

  // 5. Traefik's logs: the two log sections of Settings, then the Logs page.
  const r = await api.put(`${url}/api/settings/logs`, { data: { traefikLogLevel: 'INFO', accessLog: true } })
  if (!r.ok()) throw new Error(`/settings/logs: ${r.status()} ${await r.text()}`)
  const logs = join(tmp, 'data', 'logs')
  writeFileSync(
    join(logs, 'traefik.log'),
    [
      'INF Traefik version 3.7.19 built on 2026-11-13T09:24:59Z version=3.7.19',
      'INF Starting provider aggregator *aggregator.ProviderAggregator',
      'INF Starting provider *file.Provider',
      'INF Starting provider *traefik.Provider',
      'INF Starting provider *acme.ChallengeTLSALPN',
      'INF Starting provider *acme.Provider',
      'INF Testing certificate renew... acmeCA=https://acme-v02.api.letsencrypt.org/directory providerName=resolver-1.acme',
      'WRN Router uses a non-existent certificate, the default one is used routerName=host-6-https@file',
    ]
      .map((l, i) => `2026-12-17T08:00:0${i}Z ${l}\n`)
      .join(''),
  )
  const requests = [
    ['192.168.1.23', 'GET /web/index.html HTTP/2.0', 200, 1532, 'host-1-https@file', 'http://127.0.0.1:8096', 4],
    ['192.168.1.23', 'GET /api/states HTTP/2.0', 200, 18211, 'host-2-https@file', 'http://127.0.0.1:8123', 12],
    ['192.168.1.40', 'GET / HTTP/2.0', 401, 17, 'host-3-https@file', '-', 0],
    ['192.168.1.40', 'GET / HTTP/2.0', 200, 4810, 'host-3-https@file', 'http://127.0.0.1:9000', 7],
    ['10.0.0.12', 'GET /d/home HTTP/2.0', 200, 30542, 'host-4-https@file', 'http://127.0.0.1:3001', 21],
    ['10.0.0.12', 'GET / HTTP/1.1', 301, 17, 'host-7-http@file', 'noop@internal', 0],
    ['192.168.1.23', 'GET /v2/ HTTP/1.1', 200, 2, 'host-5-http@file', 'http://127.0.0.1:5000', 1],
  ]
  writeFileSync(
    join(logs, 'access.log'),
    requests
      .map(
        ([ip, req, status, size, router, server, ms], i) =>
          `${ip} - - [17/Dec/2026:08:01:${String(10 + i * 3)} +0000] "${req}" ${status} ${size} "-" "Mozilla/5.0" ${i + 1} "${router}" "${server}" ${ms}ms\n`,
      )
      .join(''),
  )
  await page.goto(`${url}/settings`)
  const traefikLog = page.getByRole('region', { name: 'Traefik log' })
  await traefikLog.waitFor()
  await traefikLog.evaluate((el) => el.scrollIntoView({ block: 'start' }))
  await page.waitForTimeout(600)
  await shot('settings-logs')

  await page.goto(`${url}/logs`)
  await page.getByRole('tab', { name: 'Access log' }).click()
  await page.getByRole('log', { name: 'Access log' }).getByText('host-1-https@file').waitFor()
  await shot('logs')
} catch (e) {
  console.error(e)
  process.exitCode = 1
} finally {
  await browser?.close()
  panel?.kill()
  fakeTraefik?.kill()
  for (const l of listeners) l.close()
  rmSync(tmp, { recursive: true, force: true })
}
