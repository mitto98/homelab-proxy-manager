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
// And for Traefik's downloads (/traefik-download/..., HPM_TRAEFIK_DOWNLOAD): a
// release 3.8.0 whose "traefik" is a shell script that only prints its version.
// /api/version answers the version the Panel wrote to <data dir>/traefik-bin/active,
// so an update or a revert "restarts" this Traefik at once (15-traefik-update.spec.ts).
// Real Traefik behaviour is covered by the Go tests against a real binary.
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { dirname, join } from 'node:path'
import { gzipSync } from 'node:zlib'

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

/** A tar.gz holding one executable file. */
function tarGz(name, content) {
  const data = Buffer.from(content)
  const header = Buffer.alloc(512)
  const put = (text, at) => header.write(text, at, 'ascii')
  const octal = (n, at, width) => put(`${n.toString(8).padStart(width - 1, '0')}\0`, at)
  put(name, 0)
  octal(0o755, 100, 8)
  octal(0, 108, 8)
  octal(0, 116, 8)
  octal(data.length, 124, 12)
  octal(0, 136, 12)
  put(' '.repeat(8), 148) // the checksum counts itself as spaces
  put('0', 156) // a regular file
  put('ustar\x0000', 257)
  octal(
    header.reduce((sum, byte) => sum + byte, 0),
    148,
    7,
  )
  const padding = Buffer.alloc((512 - (data.length % 512)) % 512)
  return gzipSync(Buffer.concat([header, data, padding, Buffer.alloc(1024)]))
}

const release = '3.8.0'
const archive = `traefik_v${release}_linux_${process.arch === 'arm64' ? 'arm64' : 'amd64'}.tar.gz`
const tarball = tarGz('traefik', `#!/bin/sh\necho "Version:      ${release}"\n`)
const downloads = {
  [`/traefik-download/v${release}/${archive}`]: tarball,
  [`/traefik-download/v${release}/traefik_v${release}_checksums.txt`]: `${createHash('sha256').update(tarball).digest('hex')}  ${archive}\n`,
}

/** The version the Panel chose to run, or the "installed" one. */
function running() {
  try {
    const active = readFileSync(join(dirname(dir), 'traefik-bin', 'active'), 'utf8').trim()
    return active || '3.7.19'
  } catch {
    return '3.7.19'
  }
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
  if (Object.hasOwn(downloads, path)) {
    res.writeHead(200, { 'Content-Type': 'application/octet-stream' })
    return res.end(downloads[path])
  }
  if (down) return req.socket.destroy()
  if (path === '/api/version') return body(res, { Version: running() })
  if (path === '/api/http/routers') return body(res, routers())
  if (path === '/api/certificates') return body(res, [])
  body(res, { error: 'not found' }, 404)
}).listen(port, '127.0.0.1')
