// gateway-process-boot.test.ts — a per-test gateway boot failure FAILS the
// test, with the cause PROVEN, not inferred (CI "E2E — preview-isolation",
// 2026-11-10 attempt 1: "/health never returned 200 after 75 consecutive
// failed probes" with no gateway output anywhere in the job). A failed boot
// must:
//   - put the gateway's own stdout/stderr tail and panic-log tail into the
//     job output and the thrown error, with secrets scrubbed everywhere in
//     the emitted error (no raw output under a `cause`);
//   - really stop the failed process (exit observed, port released, home
//     removed only afterwards), including one that never announced its port
//     or ignores SIGTERM;
//   - never be retried (an unclassified first-boot crash must not pass);
//   - keep the boot failure when cleanup fails too.
// Onboarding and login are never retried either.
//
// The "gateway" here is a small fake executable (a Node script) driven by
// environment variables, so each case is deterministic and needs no build:
//   FAKE_MARKER   a line it writes to stderr (proves the tail is the gateway's)
//   FAKE_MODE     which boot behaviour to play (see the script)
//   FAKE_STATE    a folder where every boot appends its pid

import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { inspect } from 'node:util'
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { GatewayProcess, REPORT_TAIL_BYTES, pickFreshPort } from './gateway-process.js'

const FAKE_SOURCE = `#!/usr/bin/env node
const fs = require('node:fs')
const http = require('node:http')
const path = require('node:path')
const home = process.env.OMNIPUS_HOME
const state = process.env.FAKE_STATE
const port = JSON.parse(fs.readFileSync(path.join(home, 'config.json'), 'utf8')).gateway.port
const pidsFile = path.join(state, 'pids')
const boot = (fs.existsSync(pidsFile) ? fs.readFileSync(pidsFile, 'utf8').split('\\n').filter(Boolean).length : 0) + 1
fs.appendFileSync(pidsFile, process.pid + '\\n')
fs.appendFileSync(path.join(state, 'homes'), home + '\\n')
const mode = process.env.FAKE_MODE
const env = process.env
const announce = () => process.stdout.write('fake gateway boot ' + boot + ' announcing localhost:' + port + '\\n')
const ignoreTerm = () => process.on('SIGTERM', () => {})
const panicLog = (text) => {
  fs.mkdirSync(path.join(home, 'logs'), { recursive: true })
  fs.appendFileSync(path.join(home, 'logs', 'gateway_panic.log'), text)
}
const readBody = (req, cb) => { let b = ''; req.on('data', (c) => { b += c }); req.on('end', () => cb(b)) }
const serve = (health) => http.createServer((req, res) => {
  if (req.url === '/health') { res.writeHead(health); res.end('x'); return }
  if (req.url === '/api/v1/state') {
    // State-first onboarding: a fresh gateway, plus the CSRF cookie the
    // setup-window provider save must echo back as its double-submit pair.
    res.writeHead(200, { 'content-type': 'application/json', 'set-cookie': 'csrf=fake-csrf; Path=/' })
    res.end('{"onboarding_complete": false}')
    return
  }
  if (req.url === '/api/v1/onboarding/complete' && mode === 'onboard-refuse-bare') {
    // The provider refuses the key it was sent, echoing it bare.
    readBody(req, (b) => { res.writeHead(500); res.end('provider refused ' + JSON.parse(b).provider.api_key + ' terminal') })
    return
  }
  if (req.url === '/api/v1/onboarding/complete' && mode === 'onboard-huge') {
    readBody(req, () => { res.writeHead(400); res.end('x'.repeat(2 * 1024 * 1024)) })
    return
  }
  if (mode === 'fallback-refuse-bare') {
    // Onboarding succeeds; saving the fallback key fails, echoing it bare.
    if (req.url === '/api/v1/onboarding/complete') { readBody(req, () => { res.writeHead(200, { 'content-type': 'application/json' }); res.end('{}') }); return }
    if (req.method === 'PUT' && req.url.startsWith('/api/v1/providers/')) {
      readBody(req, (b) => { res.writeHead(500); res.end('provider refused ' + JSON.parse(b).api_key + ' terminal') })
      return
    }
  }
  if (req.method === 'PUT' && req.url.startsWith('/api/v1/providers/')) {
    // The setup-window provider save: succeeds here; only fallback-refuse-bare
    // (handled above) refuses it, echoing the key bare.
    readBody(req, () => { res.writeHead(200, { 'content-type': 'application/json' }); res.end('{}') })
    return
  }
  if (req.url === '/api/v1/onboarding/complete') {
    if (mode === 'onboard-echo') {
      // A 400 that echoes the request (it carries the provider key).
      let body = ''
      req.on('data', (c) => { body += c })
      req.on('end', () => { res.writeHead(400); res.end('bad request: ' + body) })
      return
    }
    res.writeHead(200, { 'content-type': 'application/json' }); res.end('{}'); return
  }
  if (req.url === '/api/v1/auth/login') {
    if (mode === 'login-fails') { res.writeHead(500); res.end('login broken on purpose'); return }
    if (mode === 'login-echo-secret') { res.writeHead(500); res.end('denied for ' + env.FAKE_LOGIN_TOKEN); return }
    res.writeHead(200, { 'content-type': 'application/json', 'set-cookie': 'csrf=fake-csrf; Path=/' })
    res.end('{}')
    return
  }
  res.writeHead(404); res.end()
}).listen(port)
const line = env.FAKE_MARKER + ' boot=' + boot + ' port=' + port + ' pid=' + process.pid + ' home=' + home
if (mode === 'silent-ignore-term') {
  ignoreTerm() // never announces the port, survives SIGTERM
  setInterval(() => {}, 1000)
} else if (mode === 'exit-before-announce') {
  // Raw output only (no announcement), then a crash: the startup error
  // itself carries this output.
  process.stdout.write(line + ' leaked=' + env.FAKE_PROVIDER_API_KEY + '\\n')
  process.exit(7)
} else if (mode === 'leak') {
  announce()
  process.stderr.write(line + '\\n')
  // Not key=value shaped: only the env-value rule can catch these.
  process.stdout.write('short value ' + env.FAKE_SHORT_TOKEN + ' end\\n')
  process.stdout.write('config ' + JSON.stringify({ db: { password: env.FAKE_DB_PASSWORD } }) + '\\n')
  // A known secret on a line that straddles the start of the panic-log read
  // window: the window starts in the middle of the secret.
  const secret = env.FAKE_EDGE_SECRET
  const half = Math.floor(secret.length / 2)
  let rest = Number(env.FAKE_WINDOW) - (secret.length - half) - 1
  let tail = ''
  while (rest > 0) { const n = Math.min(1000, rest); tail += 'f'.repeat(n - 1) + '\\n'; rest -= n }
  panicLog('head ' + 'h'.repeat(5000) + ' edge ' + secret + '\\n' + tail)
  process.exit(5)
} else if (mode === 'ml-edge') {
  // A known THREE-line secret whose first line straddles the start of the
  // last FAKE_WINDOW bytes of the panic log.
  announce()
  const secret = env.FAKE_ML_SECRET
  const half = Math.floor(secret.split('\\n')[0].length / 2)
  let rest = Number(env.FAKE_WINDOW) - (secret.length - half) - 1
  let tail = ''
  while (rest > 0) { const n = Math.min(1000, rest); tail += 'f'.repeat(n - 1) + '\\n'; rest -= n }
  panicLog('head ' + 'h'.repeat(5000) + ' edge ' + secret + '\\n' + tail)
  process.exit(5)
} else if (mode === 'late-noise') {
  // Announces at once, then prints another line with the port much later.
  announce()
  setTimeout(() => process.stdout.write('late noise localhost:' + port + '\\n'), 2000)
  setInterval(() => {}, 1000)
} else if (mode === 'late-old' && boot === 1) {
  // Healthy first boot whose helper inherits the pipes and speaks LATER,
  // after boot 2 has started (a child that outlives its parent's exit).
  announce()
  serve(200)
  require('node:child_process').spawn(process.execPath, ['-e',
    "setTimeout(() => process.stdout.write('Health endpoints available localhost:' + process.argv[1] + '\\\\n'), 2500)", String(port)],
    { stdio: ['ignore', 'inherit', 'inherit'], detached: true }).unref()
} else if (mode === 'bare-print') {
  // Values printed bare (no key=value shape), then a crash.
  for (const name of (env.FAKE_PRINT_VARS || '').split(',').filter(Boolean)) {
    process.stdout.write('bare ' + env[name] + ' end\\n')
  }
  if (env.FAKE_PRINT_LINE2) process.stdout.write('line2 ' + env[env.FAKE_PRINT_LINE2].split('\\n')[1] + ' end\\n')
  if (env.FAKE_PRINT_TRIMMED) process.stdout.write('trimmed ' + env[env.FAKE_PRINT_TRIMMED].trim() + ' end\\n')
  process.exit(6)
} else if (mode === 'huge-exit') {
  // Megabytes of output, no announcement, then a crash.
  const chunk = ('noise ' + 'n'.repeat(993) + '\\n').repeat(100)
  for (let i = 0; i < 20; i++) process.stdout.write(chunk)
  process.stdout.write('last words of the huge boot\\n', () => process.exit(8))
} else if (mode === 'restart-chain' && boot >= 2) {
  // Boot 2 (first restart) prints its secret and is healthy; boot 3 (second
  // restart) prints its own and crashes.
  announce()
  process.stderr.write(line + ' restart value ' + env.FAKE_RESTART_TOKEN + '\\n')
  if (boot >= 3) process.exit(4)
  serve(200)
} else if (mode === 'restart-leak' && boot >= 2) {
  announce()
  process.stderr.write(line + ' restart value ' + env.FAKE_RESTART_TOKEN + '\\n')
  process.exit(4)
} else if (mode === 'bind-line-alive') {
  // Prints a line that matches the final bind error, but keeps running and
  // never listens: only stop() ends it, so it did not lose its port.
  announce()
  process.stderr.write('Error: error starting channels: channels: bind shared HTTP server at 127.0.0.1:' + port + ': listen tcp 127.0.0.1:' + port + ': bind: address already in use\\n')
  process.on('SIGTERM', () => process.exit(1))
  setInterval(() => {}, 1000)
} else if (mode === 'bind-in-use' || mode === 'other-bind-error') {
  // The first FAKE_BIND_FAILS boots lose their port to another socket (#1758) and
  // exit; later boots are healthy. 'other-bind-error' fails the same way with a
  // different reason, which must NOT be retried.
  process.stderr.write(line + '\\n')
  if (boot <= Number(env.FAKE_BIND_FAILS)) {
    const reason = mode === 'bind-in-use' ? 'address already in use' : 'permission denied'
    if (mode === 'bind-in-use') {
      // Like the real gateway, which redirects its stderr into its panic log once
      // logging starts, the final error goes there unless FAKE_FINAL_TO says stderr.
      const finalError = 'Error: error starting channels: channels: bind shared HTTP server at 127.0.0.1:' + port + ': listen tcp 127.0.0.1:' + port + ': bind: ' + reason + '\\n'
      if (env.FAKE_STUCK) {
        // A home that cannot be removed: an entry the owner may not delete from.
        fs.mkdirSync(path.join(home, 'stuck'))
        fs.writeFileSync(path.join(home, 'stuck', 'file'), 'x')
        fs.chmodSync(path.join(home, 'stuck'), 0o500)
      }
      if (env.FAKE_FINAL_TO === 'stderr') process.stderr.write(finalError)
      else panicLog(finalError)
    } else if (env.FAKE_DECOY === 'echo') {
      // A different failure whose output merely contains the words.
      process.stderr.write('note: bind: address already in use was seen in an unrelated place\\n')
      process.stderr.write('fatal: ' + reason + '\\n')
    } else if (env.FAKE_DECOY === 'quoted') {
      // The complete bind error quoted earlier, then a different terminal failure.
      const quoted = 'note: copied error: bind shared HTTP server at 127.0.0.1:' + port + ': listen tcp 127.0.0.1:' + port + ': bind: address already in use\\n'
      const terminal = 'Error: configuration invalid\\n'
      if (env.FAKE_FINAL_TO === 'stderr') process.stderr.write(quoted + terminal)
      else panicLog(quoted + terminal)
    } else if (env.FAKE_DECOY === 'recovered') {
      // The gateway's own retry line for a bind that later worked, then another failure.
      process.stderr.write('Shared HTTP server bind retry - port may be in transient use error: listen tcp 127.0.0.1:' + port + ': bind: address already in use\\n')
      process.stderr.write('fatal: ' + reason + '\\n')
    } else {
      process.stderr.write('error starting channels: channels: bind shared HTTP server at 127.0.0.1:' + port + ': listen tcp 127.0.0.1:' + port + ': bind: ' + reason + '\\n')
    }
    process.exit(1)
  }
  announce()
  process.on('SIGTERM', () => process.exit(0))
  serve(200)
} else {
  announce()
  process.stderr.write(line + '\\n')
  if (mode === 'health-line-never-listen') process.stdout.write('\u2713 Health endpoints available at http://127.0.0.1:' + port + '/health\\n')
  if (mode === 'exit') process.exit(3)
  if (mode === 'panic') {
    panicLog('PANIC OCCURRED: ' + env.FAKE_MARKER + ' boot=' + boot + ' key=' + env.FAKE_PROVIDER_API_KEY + '\\n')
    process.stdout.write('provider said Bearer ' + env.FAKE_PROVIDER_API_KEY + '\\n')
    process.exit(2)
  }
  if (mode === 'listen-503-ignore-term') { ignoreTerm(); serve(503) }
  else if (['login-fails', 'login-echo-secret', 'onboard-echo', 'onboard-refuse-bare', 'onboard-huge', 'fallback-refuse-bare', 'restart-leak', 'restart-chain'].includes(mode)) serve(200)
  else if (mode === 'slow-listen') {
    // A slow start (#1785): prints its port line at once, listens and prints the
    // health line only after FAKE_LISTEN_DELAY_MS.
    setTimeout(() => {
      serve(200)
      process.stdout.write('✓ Health endpoints available at http://127.0.0.1:' + port + '/health\\n')
    }, Number(env.FAKE_LISTEN_DELAY_MS))
  }
  else setInterval(() => {}, 1000) // alive, never listening
  if (mode !== 'listen-503-ignore-term') process.on('SIGTERM', () => process.exit(0))
}
`

const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'gwproc-boot-test-'))
const fake = path.join(scratch, 'fake-omnipus.cjs')
fs.writeFileSync(fake, FAKE_SOURCE, { mode: 0o755 })

afterAll(() => {
  fs.rmSync(scratch, { recursive: true, force: true })
})

let errors: string[] = []
beforeEach(() => {
  errors = []
  vi.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
    errors.push(args.map(String).join(' '))
  })
})
afterEach(() => {
  vi.restoreAllMocks()
})

function newState(name: string): string {
  const dir = path.join(scratch, name)
  fs.mkdirSync(dir)
  return dir
}

function pids(state: string): number[] {
  return fs.readFileSync(path.join(state, 'pids'), 'utf8').split('\n').filter(Boolean).map(Number)
}

function isAlive(pid: number): boolean {
  try {
    process.kill(pid, 0)
    return true
  } catch {
    return false
  }
}

/** Whether something accepts a TCP connection on the loopback port. */
function portAnswers(port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const sock = net.connect({ host: '127.0.0.1', port })
    sock.once('connect', () => {
      sock.destroy()
      resolve(true)
    })
    sock.once('error', () => resolve(false))
  })
}

function bootLines(text: string, marker: string): { port: string; pid: string; home: string }[] {
  return [...text.matchAll(new RegExp(`${marker} boot=\\d+ port=(\\d+) pid=(\\d+) home=(\\S+)`, 'g'))].map((m) => ({
    port: m[1],
    pid: m[2],
    home: m[3],
  }))
}

async function startError(
  opts: Parameters<typeof GatewayProcess.start>[0],
  GP: typeof GatewayProcess = GatewayProcess,
): Promise<Error> {
  let started: GatewayProcess | undefined
  const err = await GP.start(opts).then(
    (gw) => {
      started = gw
      return undefined
    },
    (e: unknown) => e as Error,
  )
  // An unexpectedly healthy gateway is stopped before the assertion fails,
  // so a failing case never leaves a process or home behind.
  if (started) await started.stop()
  expect(err, 'start() must fail').toBeInstanceOf(Error)
  return err as Error
}

/**
 * GatewayProcess loaded afresh with the central model pair from the file:
 * OMNIPUS_E2E_PRIMARY_PROVIDER / OMNIPUS_E2E_PRIMARY_MODEL (a CI job moved
 * onto the fallback pair) are cleared first. e2e-model.ts reads them once at
 * load, so the module graph is reloaded. The caller restores the variables
 * with vi.unstubAllEnvs().
 */
async function gatewayProcessWithFilePair(): Promise<typeof GatewayProcess> {
  vi.stubEnv('OMNIPUS_E2E_PRIMARY_PROVIDER', '')
  vi.stubEnv('OMNIPUS_E2E_PRIMARY_MODEL', '')
  vi.resetModules()
  const fresh = await import('./gateway-process.js')
  return fresh.GatewayProcess
}

/** Everything a reporter can print of an error: message, stack, every
 * nested cause and own property (util.inspect walks the cause chain). */
function emitted(err: unknown): string {
  return inspect(err, { depth: 20, showHidden: true }) + '\n' + errors.join('\n')
}

/** The one boot started, failed and is gone: exit observed, home removed. */
async function expectOneBootGone(state: string, message: string, marker: string): Promise<void> {
  expect(pids(state), 'exactly one boot: a failed boot is never retried').toHaveLength(1)
  expect(isAlive(pids(state)[0]), 'the failed boot has exited').toBe(false)
  for (const b of bootLines(message, marker)) {
    expect(await portAnswers(Number(b.port)), `port ${b.port} is released`).toBe(false)
    expect(fs.existsSync(b.home), `the OMNIPUS_HOME ${b.home} is removed`).toBe(false)
  }
}

describe('GatewayProcess boot failure: fails the test with the proven cause', () => {
  it('never listens: fails once, with the gateway output in the error and the job output', async () => {
    const marker = `NEVER-LISTENS-${process.pid}`
    const state = newState('never-listens')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'never-listen', FAKE_STATE: state },
    })
    expect(err.message).toContain('/health never returned 200')
    expect(err.message).toContain('gateway output')
    expect(bootLines(err.message, marker), 'the error carries the boot\'s own stderr line').toHaveLength(1)
    expect(bootLines(errors.join('\n'), marker), 'the job output carries it too').toHaveLength(1)
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('never listens: the report says the health line was not observed (#1785)', async () => {
    const marker = `TIMING-SLOW-${process.pid}`
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'never-listen', FAKE_STATE: newState('timing-slow') },
    })
    expect(err.message).toContain('--- boot timing')
    expect(err.message).toMatch(/"Health endpoints available" not observed in the captured output \(start-up state unknown\)/)
    expect(err.message).not.toContain('had not finished')
    expect(err.message).toMatch(/spawned: \d+ ms ago; last output: \d+ ms ago; port line seen after \d+ ms/)
  }, 60_000)

  it('never listens after printing the health line: the report says the listener was announced (#1785)', async () => {
    const marker = `TIMING-LISTENER-${process.pid}`
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'health-line-never-listen', FAKE_STATE: newState('timing-listener') },
    })
    expect(err.message).toMatch(/"Health endpoints available" SEEN \(listener announced; \/health still failed\)/)
  }, 60_000)

  it('port line seen after the FIRST announcement, not the last line that mentions the port (#1785)', async () => {
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 3_500,
      env: { FAKE_MARKER: `TIMING-LATE-${process.pid}`, FAKE_MODE: 'late-noise', FAKE_STATE: newState('timing-late') },
    })
    expect(err.message, 'the late line was printed before the report').toContain('late noise')
    const ms = Number(/port line seen after (\d+) ms/.exec(err.message)?.[1])
    expect(ms).toBeLessThan(1_500)
  }, 60_000)

  it('late output of an earlier child does not change the next boot\'s timing (#1785)', async () => {
    const gw = await GatewayProcess.start({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 4_000,
      env: { FAKE_MARKER: `TIMING-OLD-${process.pid}`, FAKE_MODE: 'late-old', FAKE_STATE: newState('timing-old') },
    })
    try {
      await gw.kill9()
      const err = await gw.restart({ relogin: false, healthTimeoutMs: 4_000 }).then(() => undefined, (e: unknown) => e as Error)
      expect(err, 'boot 2 never listens, so the restart must fail').toBeInstanceOf(Error)
      expect(err!.message).toContain('--- boot timing')
      expect(err!.message, 'the helper of boot 1 spoke before the report').toContain('Health endpoints available localhost:')
      expect(err!.message).toContain('not observed in the captured output')
    } finally {
      await gw.stop()
    }
  }, 60_000)

  it('a slow start of 25 s still boots with the default wait (#1785)', async () => {
    // CI sightings 7 and 8: the gateway was still printing at about 15 s, so the
    // old 15 s default wait failed a gateway that was only slow. No
    // healthTimeoutMs here: the default is what is under test.
    const gw = await GatewayProcess.start({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      env: {
        FAKE_MARKER: `SLOW-LISTEN-${process.pid}`,
        FAKE_MODE: 'slow-listen',
        FAKE_LISTEN_DELAY_MS: '25000',
        FAKE_STATE: newState('slow-listen'),
      },
    })
    try {
      expect((await fetch(`${gw.baseURL}/health`)).status).toBe(200)
    } finally {
      await gw.stop()
    }
  }, 90_000)

  it('exits during boot: the failure names the exit code and carries the output tail', async () => {
    const marker = `EXITS-${process.pid}`
    const state = newState('exits')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'exit', FAKE_STATE: state },
    })
    expect(err.message).toMatch(/code 3/)
    expect(bootLines(err.message, marker)).toHaveLength(1)
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('a failed boot that ignores SIGTERM is killed: exit observed, port released, home removed', async () => {
    const marker = `IGNORES-TERM-${process.pid}`
    const state = newState('ignores-term')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'listen-503-ignore-term', FAKE_STATE: state },
    })
    expect(err.message).toContain('/health never returned 200')
    expect(bootLines(err.message, marker)).toHaveLength(1)
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('a boot that never announces its port (and ignores SIGTERM) is still owned and killed', async () => {
    const state = newState('pre-announce')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      startupTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'unused', FAKE_MODE: 'silent-ignore-term', FAKE_STATE: state },
    })
    expect(err.message).toContain('did not start within')
    expect(pids(state)).toHaveLength(1)
    expect(isAlive(pids(state)[0]), 'the silent boot has exited').toBe(false)
    const home = /OMNIPUS_HOME ([^,\s)]+)/.exec(err.message)?.[1]
    expect(home, 'the error names the home').toBeTruthy()
    expect(fs.existsSync(home as string), 'its home is removed').toBe(false)
  }, 60_000)

  it('a crashing boot: the report carries the panic-log tail, with secrets scrubbed', async () => {
    const marker = `PANICS-${process.pid}`
    const secret = 'fake-provider-key-for-scrub-test-7f3a9c2e' // gitleaks:allow
    const state = newState('panics')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'panic', FAKE_STATE: state, FAKE_PROVIDER_API_KEY: secret },
    })
    expect(err.message).toMatch(/code 2/)
    expect(err.message).toContain('gateway_panic.log')
    expect(err.message).toContain(`PANIC OCCURRED: ${marker} boot=1`)
    expect(err.message).toContain('[REDACTED')
    expect(emitted(err), 'no secret reaches the error or the job output').not.toContain(secret)
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('a failed login is not a boot failure: not retried, one process, and it is gone', async () => {
    const marker = `LOGIN-FAILS-${process.pid}`
    const state = newState('login-fails')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'login-fails', FAKE_STATE: state },
    })
    expect(err.message).toContain('login failed 500')
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('cleanup failing after a boot failure keeps BOTH failures in the error', async () => {
    const marker = `CLEANUP-FAILS-${process.pid}`
    const state = newState('cleanup-fails')
    const realStop = GatewayProcess.prototype.stop
    const stopSpy = vi
      .spyOn(GatewayProcess.prototype, 'stop')
      .mockRejectedValue(new Error('cleanup canary: the process would not die'))
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'never-listen', FAKE_STATE: state },
    })
    const owned = stopSpy.mock.contexts[0] as GatewayProcess
    vi.restoreAllMocks()
    // The mocked stop() left the fake running: clean it up for real.
    expect(owned, 'stop() was called on the failed boot').toBeInstanceOf(GatewayProcess)
    await realStop.call(owned)
    expect(err.message, 'the boot failure is kept').toContain('/health never returned 200')
    expect(bootLines(err.message, marker), 'with its gateway output').toHaveLength(1)
    expect(err.message, 'and the cleanup failure is added').toContain('cleanup canary: the process would not die')
  }, 60_000)
})

describe('GatewayProcess boot failure: no secret in anything it emits: error graph, value forms, tail window', () => {
  it('a crash before the port announcement: the whole error graph (causes included) is scrubbed', async () => {
    const canary = 'canary-cause-graph-6b1d0e9f4a2c' // gitleaks:allow
    const marker = `CAUSE-${process.pid}`
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'exit-before-announce', FAKE_STATE: newState('cause'), FAKE_PROVIDER_API_KEY: canary },
    })
    expect(err.message).toMatch(/code 7/)
    expect(err.message, 'the raw output is still reported, scrubbed').toContain(`${marker} boot=1`)
    expect(emitted(err)).not.toContain(canary)
  }, 60_000)

  const leakEnv = (state: string, extra: Record<string, string>) => ({
    FAKE_MARKER: `LEAK-${process.pid}`,
    FAKE_MODE: 'leak',
    FAKE_STATE: state,
    FAKE_SHORT_TOKEN: 'q7Z',
    FAKE_DB_PASSWORD: 'pw "json" \\ canary-json-58e2',
    FAKE_EDGE_SECRET: 'edgecanaryAAAAAAAAAAAAAAAAAAAAbbbbbbbbbbbbbbbbbbbbbbbbbbb', // gitleaks:allow
    FAKE_WINDOW: String(REPORT_TAIL_BYTES),
    ...extra,
  })

  it('a short secret-named environment value is scrubbed', async () => {
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 1_000, env: leakEnv(newState('short'), {}) })
    expect(err.message).toContain('short value ')
    expect(emitted(err)).not.toContain('q7Z')
  }, 60_000)

  it('a known secret printed in JSON-escaped form is scrubbed', async () => {
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 1_000, env: leakEnv(newState('json'), {}) })
    expect(err.message).toContain('"password":')
    expect(emitted(err)).not.toContain('canary-json-58e2')
  }, 60_000)

  it('a known secret cut by the start of the reported panic-log tail (REPORT_TAIL_BYTES) is scrubbed', async () => {
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 1_000, env: leakEnv(newState('edge'), {}) })
    expect(err.message).toContain('gateway_panic.log')
    expect(err.message, 'the panic tail itself is there').toContain('ffff')
    expect(emitted(err), 'no part of the secret survives').not.toMatch(/bbbbbbbbbb|AAAAAAAAAA|edgecanary/)
  }, 60_000)

  it('a secret passed only to restart({ env }) is scrubbed from the restart failure', async () => {
    const canary = 'canary-restart-env-3c9a71d0' // gitleaks:allow
    const marker = `RESTART-${process.pid}`
    const gw = await GatewayProcess.start({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'restart-leak', FAKE_STATE: newState('restart') },
    })
    try {
      await gw.kill9()
      const err = await gw.restart({ relogin: false, env: { FAKE_RESTART_TOKEN: canary } }).then(
        () => undefined,
        (e: unknown) => e as Error,
      )
      expect(err, 'the restart must fail').toBeInstanceOf(Error)
      expect((err as Error).message).toMatch(/code 4/)
      expect((err as Error).message).toContain('restart value ')
      expect(emitted(err)).not.toContain(canary)
    } finally {
      await gw.stop()
    }
  }, 60_000)

})

describe('GatewayProcess boot failure: no secret in anything it emits: multi-line, compound-name and restart secrets', () => {
  const ML_SECRET = 'mlcanary-one-AAAAAAAAAAAAAAAAAAAA\nmlcanary-two-BBBBBBBBBBBBBBBBBBBB\nmlcanary-three-CCCCCCCCCCCCCCCCCC' // gitleaks:allow

  it('a three-line secret whose first line is cut by the reported tail window is scrubbed, every line', async () => {
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: {
        FAKE_MARKER: 'ml',
        FAKE_MODE: 'ml-edge',
        FAKE_STATE: newState('ml-edge'),
        FAKE_ML_SECRET: ML_SECRET,
        FAKE_WINDOW: String(REPORT_TAIL_BYTES),
      },
    })
    expect(err.message).toContain('gateway_panic.log')
    expect(err.message, 'the panic tail itself is there').toContain('ffff')
    expect(emitted(err), 'no line of the secret survives').not.toMatch(/AAAAAAAAAA|BBBBBBBBBB|CCCCCCCCCC|mlcanary/)
  }, 60_000)

  it('one line of a multi-line secret printed on its own is scrubbed', async () => {
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'l2', FAKE_MODE: 'bare-print', FAKE_STATE: newState('line2'), FAKE_ML_SECRET: ML_SECRET, FAKE_PRINT_LINE2: 'FAKE_ML_SECRET' },
    })
    expect(err.message).toContain('line2 ')
    expect(emitted(err)).not.toContain('mlcanary-two')
  }, 60_000)

  it('a compound credential variable name (PGPASSWORD) printed bare is scrubbed', async () => {
    const canary = 'canary-pgpassword-41d7' // gitleaks:allow
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'pg', FAKE_MODE: 'bare-print', FAKE_STATE: newState('pgpassword'), PGPASSWORD: canary, FAKE_PRINT_VARS: 'PGPASSWORD' },
    })
    expect(err.message).toContain('bare ')
    expect(emitted(err)).not.toContain(canary)
  }, 60_000)

  it('a secret from an EARLIER restart is scrubbed when a later restart fails', async () => {
    const first = 'canary-restart-first-8e02c1' // gitleaks:allow
    const second = 'canary-restart-second-5f7ab3' // gitleaks:allow
    const marker = `CHAIN-${process.pid}`
    const gw = await GatewayProcess.start({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'restart-chain', FAKE_STATE: newState('restart-chain') },
    })
    try {
      await gw.kill9()
      await gw.restart({ relogin: false, env: { FAKE_RESTART_TOKEN: first } })
      await gw.kill9()
      const err = await gw.restart({ relogin: false, env: { FAKE_RESTART_TOKEN: second } }).then(
        () => undefined,
        (e: unknown) => e as Error,
      )
      expect(err, 'the second restart must fail').toBeInstanceOf(Error)
      expect((err as Error).message).toMatch(/code 4/)
      expect((err as Error).message, 'the retained output of both restarts is reported').toMatch(/restart value [\s\S]*restart value /)
      expect(emitted(err)).not.toContain(first)
      expect(emitted(err)).not.toContain(second)
    } finally {
      await gw.stop()
    }
  }, 60_000)
  it('a credential ending in CRLF, logged with the line break trimmed, is scrubbed', async () => {
    const canary = 'crlf-canary-value-9d04b2' // gitleaks:allow
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'crlf', FAKE_MODE: 'bare-print', FAKE_STATE: newState('crlf'), FAKE_CRLF_TOKEN: `${canary}\r\n`, FAKE_PRINT_TRIMMED: 'FAKE_CRLF_TOKEN' },
    })
    expect(err.message).toContain('trimmed ')
    expect(emitted(err)).not.toContain(canary)
  }, 60_000)

  it('the one long line of a multi-line value with short other lines, printed alone, is scrubbed', async () => {
    const middle = 'r4-long-ml-d110e9ff-canary' // gitleaks:allow
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'ml1', FAKE_MODE: 'bare-print', FAKE_STATE: newState('ml-one'), FAKE_ML_SECRET: `x\n${middle}\nz`, FAKE_PRINT_LINE2: 'FAKE_ML_SECRET' },
    })
    expect(err.message).toContain('line2 ')
    expect(emitted(err)).not.toContain(middle)
  }, 60_000)

})

describe('GatewayProcess boot failure: no secret in anything it emits: onboarding, provider keys and size', () => {
  it('a login failure whose response carries a secret: the error is scrubbed (cleanup succeeded)', async () => {
    const canary = 'canary-login-body-27fe90c4' // gitleaks:allow
    const state = newState('login-echo')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'le', FAKE_MODE: 'login-echo-secret', FAKE_STATE: state, FAKE_LOGIN_TOKEN: canary },
    })
    expect(err.message).toContain('login failed 500')
    expect(err.message).toContain('denied for ')
    expect(emitted(err)).not.toContain(canary)
    expect(isAlive(pids(state)[0]), 'cleanup succeeded').toBe(false)
  }, 60_000)

  it('a live onboarding failure echoing the CI provider keys: the error is scrubbed (cleanup succeeded)', async () => {
    const primary = 'canary-minimax-ci-key-6a02d9e1' // gitleaks:allow
    const fallback = 'canary-openrouter-ci-key-b37c58f0' // gitleaks:allow
    vi.stubEnv('MINIMAX_API_KEY_CI', primary)
    vi.stubEnv('OPENROUTER_API_KEY_CI', fallback)
    try {
      const GP = await gatewayProcessWithFilePair()
      const state = newState('onboard-echo')
      // No apiBase: the real onboardViaAPI path with the CI key variables.
      const err = await startError({
        binary: fake,
        healthTimeoutMs: 1_000,
        env: { FAKE_MARKER: 'oe', FAKE_MODE: 'onboard-echo', FAKE_STATE: state },
      }, GP)
      expect(err.message).toContain('onboarding/complete returned 400')
      expect(err.message, 'the echoed request is reported, scrubbed').toContain('api_key')
      expect(emitted(err)).not.toContain(primary)
      expect(emitted(err)).not.toContain(fallback)
      expect(isAlive(pids(state)[0]), 'cleanup succeeded').toBe(false)
    } finally {
      vi.unstubAllEnvs()
    }
  }, 60_000)

  it('megabytes of boot output: the error stays bounded and still names the cause', async () => {
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'huge', FAKE_MODE: 'huge-exit', FAKE_STATE: newState('huge') },
    })
    expect(err.message).toMatch(/code 8/)
    expect(err.message, 'the output tail is still reported').toContain('last words of the huge boot')
    expect(err.message.length, 'the whole error stays under 512 Ki characters').toBeLessThan(512 * 1024)
  }, 60_000)
  // lookupModelKey trims the env value before it is sent, so a padded key
  // reaches the wire (and an echoing error) without its padding.
  for (const [pad, padName] of [[' ', 'spaces'], ['\t', 'tabs']] as const) {
    for (const [mode, where] of [['onboard-refuse-bare', 'primary key (onboarding)'], ['fallback-refuse-bare', 'fallback key (provider PUT)']] as const) {
      it(`a ${where} padded with ${padName} in the env, echoed bare after trimming, is scrubbed`, async () => {
        const primary = `canary-primary-${padName}-0c5e7a19` // gitleaks:allow
        const fallback = `canary-fallback-${padName}-93d4b6e2` // gitleaks:allow
        vi.stubEnv('MINIMAX_API_KEY_CI', `${pad}${pad}${primary}${pad}${pad}`)
        vi.stubEnv('OPENROUTER_API_KEY_CI', `${pad}${pad}${fallback}${pad}${pad}`)
        try {
          // The file pair: with the fallback pair as primary, onboarding
          // skips the fallback seeding this case exercises.
          const GP = await gatewayProcessWithFilePair()
          const state = newState(`${mode}-${padName}`)
          const err = await startError({
            binary: fake,
            healthTimeoutMs: 1_000,
            env: { FAKE_MARKER: 'pad', FAKE_MODE: mode, FAKE_STATE: state },
          }, GP)
          expect(err.message, 'the provider refusal is reported').toContain('provider refused ')
          expect(emitted(err)).not.toContain(primary)
          expect(emitted(err)).not.toContain(fallback)
          expect(isAlive(pids(state)[0]), 'cleanup succeeded').toBe(false)
        } finally {
          vi.unstubAllEnvs()
        }
      }, 60_000)
    }
  }

  it('a huge onboarding error response: the error stays bounded', async () => {
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: 'oh', FAKE_MODE: 'onboard-huge', FAKE_STATE: newState('onboard-huge') },
    })
    expect(err.message).toContain('onboarding failed 400')
    expect(err.message.length, 'the whole error stays under 512 Ki characters').toBeLessThan(512 * 1024)
  }, 60_000)
})

describe('GatewayProcess boot failure: no secret in anything it emits: malformed values and report failures', () => {
  // An unpaired UTF-16 surrogate is a valid JavaScript string but cannot be
  // URL-encoded: building its secret forms must not throw past cleanup.
  const SURROGATE = 'canary-surrogate-\uD800-7a41' // gitleaks:allow

  it('a malformed-Unicode secret on a boot failure: still reported, the child exited and its home is gone', async () => {
    const marker = `SURR-BOOT-${process.pid}`
    const state = newState('surrogate-boot')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'never-listen', FAKE_STATE: state, FAKE_SURROGATE_TOKEN: SURROGATE },
    })
    expect(err.message).toContain('/health never returned 200')
    expect(bootLines(err.message, marker), 'the report is complete').toHaveLength(1)
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('a malformed-Unicode secret on an onboarding/login failure: still reported, the child exited and its home is gone', async () => {
    const marker = `SURR-LOGIN-${process.pid}`
    const state = newState('surrogate-login')
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'login-fails', FAKE_STATE: state, FAKE_SURROGATE_TOKEN: SURROGATE },
    })
    expect(err.message).toContain('login failed 500')
    await expectOneBootGone(state, err.message, marker)
  }, 60_000)

  it('a report that cannot be built at all: cleanup still runs and the failure says so', async () => {
    const marker = `REPORT-THROWS-${process.pid}`
    const state = newState('report-throws')
    vi.spyOn(GatewayProcess.prototype as unknown as { bootFailureReport: () => string }, 'bootFailureReport').mockImplementation(() => {
      throw new Error('report canary: formatting broke')
    })
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'never-listen', FAKE_STATE: state },
    })
    expect(err.message).toContain('boot failed')
    expect(err.message).toContain('report canary: formatting broke')
    expect(pids(state)).toHaveLength(1)
    expect(isAlive(pids(state)[0]), 'the child exited').toBe(false)
    const home = /OMNIPUS_HOME ([^,\s)]+)/.exec(err.message)?.[1]
    expect(home, 'the failure names the home').toBeTruthy()
    expect(fs.existsSync(home as string), 'its home is removed').toBe(false)
  }, 60_000)

  it('an onboarding failure whose message cannot be scrubbed: cleanup still runs and the failure says so', async () => {
    const marker = `SCRUB-THROWS-${process.pid}`
    const state = newState('scrub-throws')
    vi.spyOn(GatewayProcess.prototype as unknown as { scrub: () => string }, 'scrub').mockImplementation(() => {
      throw new Error('scrub canary: scrubbing broke')
    })
    const err = await startError({
      binary: fake,
      apiBase: 'http://127.0.0.1:9',
      healthTimeoutMs: 1_000,
      env: { FAKE_MARKER: marker, FAKE_MODE: 'login-fails', FAKE_STATE: state },
    })
    expect(err.message).toContain('onboarding/login failed')
    expect(err.message).toContain('scrub canary: scrubbing broke')
    expect(err.message, 'the unscrubbable original is withheld').not.toContain('login broken on purpose')
    expect(pids(state)).toHaveLength(1)
    expect(isAlive(pids(state)[0]), 'the child exited').toBe(false)
  }, 60_000)
})

// #1758 — the port is probed free and bound later, so another socket can take it
// in between ("bind: address already in use"). That one failure is retried with a
// fresh port, at most twice, and every retry is printed. Nothing else is retried.
describe('GatewayProcess boot: a lost port is retried with a fresh port (#1758)', () => {
  const baseEnv = (state: string, mode: string, fails: number): Record<string, string> => ({
    FAKE_MARKER: `PORT-${mode}-${fails}-${process.pid}`,
    FAKE_MODE: mode,
    FAKE_BIND_FAILS: String(fails),
    FAKE_FINAL_TO: 'panic',
    FAKE_STATE: state,
  })

  const homes = (state: string): string[] => fs.readFileSync(path.join(state, 'homes'), 'utf8').split('\n').filter(Boolean)

  it('one lost bind: the second boot gets another port and the retry is reported', async () => {
    const state = newState('bind-once')
    const gw = await GatewayProcess.start({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env: baseEnv(state, 'bind-in-use', 1) })
    try {
      expect(pids(state), 'one failed boot plus one good boot').toHaveLength(2)
      expect(isAlive(pids(state)[0]), 'the failed boot is gone').toBe(false)
      expect(gw.bootRetries).toHaveLength(1)
      const m = /port (\d+) -> (\d+)/.exec(gw.bootRetries[0])
      expect(m, gw.bootRetries[0]).not.toBeNull()
      expect(m![1]).not.toBe(m![2])
      const [first] = homes(state)
      expect(fs.existsSync(first), 'the discarded attempt home is removed').toBe(false)
      expect(first, 'the first boot used the retried-from port').toContain(`-${m![1]}-`)
      expect(Number(m![2]), 'the report names the port that is now in use').toBe(gw.port)
      expect(errors.join('\n'), 'a retry is never silent').toContain(gw.bootRetries[0])
      expect((await fetch(`${gw.baseURL}/health`)).status).toBe(200)
    } finally {
      await gw.stop()
    }
  }, 60_000)

  it('a clean boot reports no retries', async () => {
    const state = newState('bind-none')
    const gw = await GatewayProcess.start({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env: baseEnv(state, 'bind-in-use', 0) })
    try {
      expect(gw.bootRetries).toEqual([])
      expect(pids(state)).toHaveLength(1)
    } finally {
      await gw.stop()
    }
  }, 60_000)

  it('two lost binds still boot on the third try', async () => {
    const state = newState('bind-twice')
    const gw = await GatewayProcess.start({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env: baseEnv(state, 'bind-in-use', 2) })
    try {
      expect(pids(state)).toHaveLength(3)
      expect(gw.bootRetries).toHaveLength(2)
    } finally {
      await gw.stop()
    }
  }, 60_000)

  it('three lost binds fail after two retries, and the failure lists both retries', async () => {
    const state = newState('bind-always')
    const env = baseEnv(state, 'bind-in-use', 99)
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env })
    expect(pids(state), 'first boot plus two retries, no more').toHaveLength(3)
    for (const pid of pids(state)) expect(isAlive(pid), `boot ${pid} is gone`).toBe(false)
    expect(err.message).toContain('address already in use')
    expect(err.message.match(/port \d+ -> \d+/g) ?? []).toHaveLength(2)
    expect(homes(state), 'one home per boot, all recorded by the boots themselves').toHaveLength(3)
    expect(new Set(homes(state)).size).toBe(3)
    for (const home of homes(state)) expect(fs.existsSync(home), `the OMNIPUS_HOME ${home} is removed`).toBe(false)
  }, 60_000)

  it('any other bind failure is not retried', async () => {
    const state = newState('bind-other')
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env: baseEnv(state, 'other-bind-error', 1) })
    expect(pids(state), 'a different failure is never retried').toHaveLength(1)
    expect(err.message).not.toMatch(/port \d+ -> \d+/)
  }, 60_000)

  it('a failure that only echoes the words is not retried', async () => {
    const state = newState('bind-decoy-echo')
    const env = { ...baseEnv(state, 'other-bind-error', 1), FAKE_DECOY: 'echo' }
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env })
    expect(pids(state)).toHaveLength(1)
    expect(err.message).not.toMatch(/port \d+ -> \d+/)
  }, 60_000)

  for (const dest of ['panic', 'stderr']) {
    it(`a quoted bind error followed by another terminal failure is not retried (${dest})`, async () => {
      const state = newState(`bind-quoted-${dest}`)
      const env = { ...baseEnv(state, 'other-bind-error', 1), FAKE_DECOY: 'quoted', FAKE_FINAL_TO: dest }
      const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env })
      expect(pids(state)).toHaveLength(1)
      expect(err.message).not.toMatch(/port \d+ -> \d+/)
    }, 60_000)
  }

  it('a recovered bind followed by another failure is not retried', async () => {
    const state = newState('bind-decoy-recovered')
    const env = { ...baseEnv(state, 'other-bind-error', 1), FAKE_DECOY: 'recovered' }
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env })
    expect(pids(state)).toHaveLength(1)
    expect(err.message).not.toMatch(/port \d+ -> \d+/)
  }, 60_000)

  it('the final error on the pipe (not the panic log) is retried too', async () => {
    const state = newState('bind-pipe')
    const env = { ...baseEnv(state, 'bind-in-use', 1), FAKE_FINAL_TO: 'stderr' }
    const gw = await GatewayProcess.start({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env })
    try {
      expect(gw.bootRetries).toHaveLength(1)
    } finally {
      await gw.stop()
    }
  }, 60_000)

  it('a gateway that prints the bind error but is still running is not retried: stop() ended it', async () => {
    const state = newState('bind-alive')
    const err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 600, env: { FAKE_MARKER: `ALIVE-${process.pid}`, FAKE_MODE: 'bind-line-alive', FAKE_STATE: state } })
    expect(pids(state), 'a boot that did not exit by itself is never retried').toHaveLength(1)
    expect(err.message).not.toMatch(/port \d+ -> \d+/)
  }, 60_000)

  // POSIX directory permissions are the failure injected here: not root (root ignores them), not Windows (chmod does not restrict deletion).
  it.skipIf(process.platform === 'win32' || process.getuid?.() === 0)('a home that cannot be removed blocks the retry and is reported', async () => {
    const state = newState('bind-stuck')
    const env = { ...baseEnv(state, 'bind-in-use', 1), FAKE_STUCK: '1' }
    let err: Error | undefined
    try {
      err = await startError({ binary: fake, apiBase: 'http://127.0.0.1:9', healthTimeoutMs: 5_000, env })
      expect(pids(state), 'no retry while a discarded home is left behind').toHaveLength(1)
      expect(err.message).toContain('could not be removed')
      expect(err.message).not.toMatch(/port \d+ -> \d+/)
    } finally {
      // Tolerant: with the guard removed the second boot succeeds and startError()
      // has already removed its home, and the original failure must stay visible.
      for (const home of homes(state)) {
        try { fs.chmodSync(path.join(home, 'stuck'), 0o700) } catch { /* already gone */ }
        fs.rmSync(home, { recursive: true, force: true })
      }
    }
  }, 60_000)
})

describe('pickFreshPort (#1758)', () => {
  it('skips ports that were already tried, even when the probe repeats them', async () => {
    const seq = [5, 5, 6, 7]
    expect(await pickFreshPort(new Set([5, 6]), async () => seq.shift() as number)).toBe(7)
  })

  it('takes the first port when nothing was tried', async () => {
    expect(await pickFreshPort(new Set(), async () => 9)).toBe(9)
  })

  it('gives up with a clear error when the probe keeps repeating a tried port', async () => {
    await expect(pickFreshPort(new Set([5]), async () => 5)).rejects.toThrow(/no fresh port found.*5/)
  })
})
