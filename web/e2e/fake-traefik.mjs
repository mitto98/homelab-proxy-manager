// A stand-in for Traefik's API for the e2e run, which has no Traefik (the Panel
// starts without a controller). It answers the few routes the Panel's status code
// reads, on 127.0.0.1:$FAKE_TRAEFIK_PORT (run.mjs picks a free port and seeds the
// Panel's api_port setting with it; specs get the URL from HPM_E2E_TRAEFIK).
//
// Routers are the ones named in <dynamic dir>/panel.yml (`host-<id>-ep-<n>-http:` keys),
// all enabled, so a host the Panel just saved appears like it would in Traefik.
// A spec changes that through the control routes:
//   PUT    /__e2e/failed  {"host-3-ep-1-http": ["error one", "error two"]}  those routers are "disabled"
//   PUT    /__e2e/down    the API stops answering (connection dropped)
//   DELETE /__e2e         back to normal
// It also stands in for GitHub's release lists (/github/repos/...), which the
// Panel's update check reads through HPM_UPDATE_API.
// Real Traefik behaviour is covered by the Go tests against a real binary.
import { readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { join } from 'node:path'

const dir = process.env.FAKE_TRAEFIK_DIR
const port = Number(process.env.FAKE_TRAEFIK_PORT)
let failed = {}
let down = false

function routers() {
  let yml = ''
  try {
    yml = readFileSync(join(dir, 'panel.yml'), 'utf8')
  } catch {
    // no file yet: no routers
  }
  return [...yml.matchAll(/^\s+(host-\d+-ep-\d+-https?):\s*$/gm)].map(([, name]) => {
    const errors = failed[name]
    return {
      name: `${name}@file`,
      provider: 'file',
      status: errors ? 'disabled' : 'enabled',
      error: errors ?? null,
      rule: '',
      service: `${name}@file`,
      using: ['web'],
      tls: null,
    }
  })
}

const body = (res, data, status = 200) => {
  res.writeHead(status, { 'Content-Type': 'application/json' })
  res.end(JSON.stringify(data))
}

createServer((req, res) => {
  const path = new URL(req.url, 'http://x').pathname
  if (path.startsWith('/__e2e')) {
    let raw = ''
    req.on('data', (c) => (raw += c))
    req.on('end', () => {
      if (req.method === 'DELETE') [failed, down] = [{}, false]
      else if (path === '/__e2e/failed') failed = JSON.parse(raw)
      else if (path === '/__e2e/down') down = true
      body(res, { ok: true })
    })
    return
  }
  if (path === '/github/repos/mitto98/homelab-proxy-manager/releases')
    return body(res, [{ tag_name: 'v0.3.0-rc.1', prerelease: true }, { tag_name: 'v0.2.0' }])
  if (path === '/github/repos/traefik/traefik/releases')
    return body(res, [{ tag_name: 'v4.0.0' }, { tag_name: 'v2.11.40' }, { tag_name: 'v3.8.0' }])
  if (down) return req.socket.destroy()
  if (path === '/api/version') return body(res, { Version: '3.7.19' })
  if (path === '/api/http/routers') return body(res, routers())
  if (path === '/api/certificates') return body(res, [])
  body(res, { error: 'not found' }, 404)
}).listen(port, '127.0.0.1')
