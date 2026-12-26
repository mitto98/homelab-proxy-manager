// Runs the Playwright smoke test against the real binary: builds the frontend,
// builds the Go binary (which embeds web/dist), starts it with an empty data
// directory on a free port, runs the tests, and cleans up.
import { spawn, spawnSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:net'
import { DatabaseSync } from 'node:sqlite'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const web = fileURLToPath(new URL('..', import.meta.url))
const root = join(web, '..')
const tmp = mkdtempSync(join(tmpdir(), 'hpm-e2e-'))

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

let panel
let fakeTraefik
let code = 1
try {
  // The build without vue-tsc: type-checking is its own step (npm run type-check).
  run('node', ['scripts/clean-dist.mjs'], web)
  run('npx', ['vite', 'build'], web)
  const bin = join(tmp, 'homelab-proxy-manager')
  // A real version, so the update check has something to compare (14-updates.spec.ts).
  const ldflags = '-X github.com/mitto98/homelab-proxy-manager/internal/version.Version=0.1.0'
  run('go', ['build', '-ldflags', ldflags, '-o', bin, './cmd/homelab-proxy-manager'], root)

  // Stand-in Traefik API (see fake-traefik.mjs) on a free port of its own, so two
  // runs on one machine do not collide on the Panel's default api_port (8899).
  // The Panel is told about it by seeding its api_port setting below.
  const traefikPort = await freePort()
  const traefikUrl = `http://127.0.0.1:${traefikPort}`
  fakeTraefik = spawn('node', [join(web, 'e2e', 'fake-traefik.mjs')], {
    env: {
      ...process.env,
      FAKE_TRAEFIK_DIR: join(tmp, 'data', 'dynamic'),
      FAKE_TRAEFIK_PORT: String(traefikPort),
    },
    stdio: ['ignore', 'inherit', 'inherit'],
  })
  await waitFor(`${traefikUrl}/api/version`, 'the fake Traefik API')

  // The "installed" Traefik, which the Panel only asks for its version. With it,
  // the Panel offers to update Traefik (15-traefik-update.spec.ts).
  const installed = join(tmp, 'traefik')
  writeFileSync(installed, '#!/bin/sh\necho "Version:      3.7.19"\n', { mode: 0o755 })

  const port = await freePort()
  const url = `http://127.0.0.1:${port}`
  const env = {
    ...process.env,
    HPM_DATA_DIR: join(tmp, 'data'),
    HPM_LISTEN: `127.0.0.1:${port}`,
    HPM_UPDATE_API: `${traefikUrl}/github`, // never the real GitHub
    HPM_TRAEFIK_UPDATE: '1',
    TRAEFIK_BIN: installed,
    HPM_TRAEFIK_DOWNLOAD: `${traefikUrl}/traefik-download`, // nor the real releases
  }
  delete env.HPM_TRAEFIK_CONTROLLER
  panel = spawn(bin, [], { env, stdio: ['ignore', 'inherit', 'inherit'] })
  await waitFor(`${url}/api/status`, 'the Panel')

  // No API exposes api_port, so seed it in the database before any spec runs. The
  // Panel reads the setting on every status call, and busy_timeout covers its WAL writes.
  const db = new DatabaseSync(join(tmp, 'data', 'panel.db'))
  db.exec('PRAGMA busy_timeout = 5000')
  db.prepare('UPDATE settings SET api_port = ? WHERE id = 1').run(traefikPort)
  db.close()

  const args = ['playwright', 'test', ...process.argv.slice(2)]
  if (!process.env.CI) args.push('--trace', 'off')
  code =
    spawnSync('npx', args, {
      cwd: web,
      stdio: 'inherit',
      env: { ...process.env, HPM_E2E_URL: url, HPM_E2E_TRAEFIK: traefikUrl },
    }).status ?? 1
} catch (e) {
  console.error(e.message)
} finally {
  panel?.kill()
  fakeTraefik?.kill()
  rmSync(tmp, { recursive: true, force: true })
}
process.exit(code)
