// onboard-via-api.test.ts — design.md §1 row 3 and §7 R9.
// A local fake gateway. No real keys and no network beyond 127.0.0.1.
// The request order and bodies are the contract in api-contract.md §6, as
// reworked for issue #2229: the helper reads GET /api/v1/state first (that
// answer issues the CSRF cookie and reports onboarding_complete), saves the
// fallback provider INSIDE the pre-auth onboarding window with the matching
// CSRF cookie + X-Csrf-Token pair (no login, no bearer, no re-auth), then
// completes onboarding, then seeds each agent's fallback with the onboarding
// session. The removed POST /api/v1/auth/reauth step has no test here on
// purpose: the PRODUCT rule it exercised — a provider save outside the setup
// window still requires re-typing the password — stays covered by
// pkg/gateway/reauth_gate_test.go::TestProvidersPUT_RequiresReAuth.

import http from 'node:http'
import type { AddressInfo } from 'node:net'
import { afterEach, describe, expect, it } from 'vitest'
import { onboardViaAPI } from './onboard-via-api.js'

type Hit = {
  method: string
  path: string
  body: unknown
  cookies: Record<string, string>
  headers: Record<string, string>
}

type FakeOptions = {
  /** What GET /api/v1/state reports as onboarding_complete. */
  complete: boolean
  /** Status the fake answers for POST /api/v1/onboarding/complete. */
  completeStatus?: number
  /**
   * set-cookie list the fresh complete answer issues instead of the default
   * both-cookie pair. Lets a test plant exactly the broken cookie set its
   * name describes (issue #2229: the session cookie is the only credential
   * the seeding calls get).
   */
  completeCookies?: string[]
  /** Make the provider PUT answer 403 even with a matching CSRF pair. */
  refuseProviderPUT?: boolean
}

const KEYS = ['MINIMAX_API_KEY_CI', 'MINIMAX_API_KEY', 'OPENROUTER_API_KEY_CI', 'OPENROUTER_API_KEY'] as const

function scrubKeys(): void {
  for (const name of KEYS) delete process.env[name]
}

afterEach(() => {
  scrubKeys()
})

function parseCookieHeader(header: string | undefined): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of (header ?? '').split(';')) {
    const eq = part.indexOf('=')
    if (eq > 0) out[part.slice(0, eq).trim()] = part.slice(eq + 1).trim()
  }
  return out
}

const STATE_CSRF = 'state-csrf-token'

function startGateway(opts: FakeOptions): Promise<{ url: string; hits: Hit[]; close: () => Promise<void> }> {
  const hits: Hit[] = []
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = []
    req.on('data', (c) => chunks.push(c as Buffer))
    req.on('end', () => {
      const raw = Buffer.concat(chunks).toString('utf8')
      let body: unknown = null
      if (raw !== '') body = JSON.parse(raw) as unknown
      hits.push({
        method: req.method ?? '',
        path: req.url ?? '',
        body,
        cookies: parseCookieHeader(req.headers.cookie),
        headers: {
          'x-csrf-token': typeof req.headers['x-csrf-token'] === 'string' ? req.headers['x-csrf-token'] : undefined,
          authorization: typeof req.headers.authorization === 'string' ? req.headers.authorization : undefined,
          'x-reauth-token': typeof req.headers['x-reauth-token'] === 'string' ? req.headers['x-reauth-token'] : undefined,
        } as Record<string, string>,
      })
      res.setHeader('content-type', 'application/json')
      if (req.method === 'GET' && req.url === '/api/v1/state') {
        // The real /state answer issues the CSRF cookie the setup-window PUT
        // must echo (double submit), and reports whether onboarding completed.
        res.setHeader('set-cookie', `csrf=${STATE_CSRF}; Path=/; HttpOnly`)
        res.end(JSON.stringify({ onboarding_complete: opts.complete }))
        return
      }
      if (req.method === 'PUT' && req.url?.startsWith('/api/v1/providers/')) {
        // The real server accepts a provider save in the setup window ONLY
        // with the matching double-submit pair (cookie + X-Csrf-Token) and no
        // other credential; the fake enforces the same shape so a helper that
        // sends a bearer, a session cookie or a mismatched pair fails here.
        const pairOk =
          req.headers['x-csrf-token'] === STATE_CSRF &&
          parseCookieHeader(req.headers.cookie)['csrf'] === STATE_CSRF &&
          req.headers.authorization === undefined &&
          parseCookieHeader(req.headers.cookie)['omnipus-session'] === undefined
        if (!pairOk || opts.refuseProviderPUT) {
          res.statusCode = 403
          res.end(JSON.stringify({ error: 'this change requires re-typing your password' }))
          return
        }
        res.end(JSON.stringify({}))
        return
      }
      if (req.method === 'POST' && req.url === '/api/v1/onboarding/complete') {
        if (opts.complete && (opts.completeStatus ?? 409) === 409) {
          res.statusCode = 409
          res.end(JSON.stringify({ error: 'onboarding_already_complete' }))
          return
        }
        // Fresh complete: the answer sets BOTH cookies (sessionHeadersFrom
        // refuses one cookie without the other, mirroring the real gateway).
        res.setHeader(
          'set-cookie',
          opts.completeCookies ?? [
            'omnipus-session=complete-session; Path=/; HttpOnly',
            'csrf=complete-csrf; Path=/; HttpOnly',
          ],
        )
        res.end(JSON.stringify({ username: 'admin' }))
        return
      }
      if (req.method === 'GET' && req.url === '/api/v1/agents') {
        res.end(JSON.stringify([{ id: 'mia', revision: 'rev-mia' }, { id: 'jim', revision: 'rev-jim' }]))
        return
      }
      res.end(JSON.stringify({}))
    })
  })
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address() as AddressInfo
      resolve({
        url: `http://127.0.0.1:${addr.port}`,
        hits,
        close: () => new Promise((done) => server.close(() => done())),
      })
    })
  })
}

describe('onboardViaAPI seeds the fallback (design.md §7 R9)', () => {
  it('reads state, saves the fallback in the setup window with the CSRF pair, completes, then seeds each agent', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: false })
    try {
      await onboardViaAPI({ baseURL: gw.url })
      expect(gw.hits.map((h) => `${h.method} ${h.path}`)).toEqual([
        'GET /api/v1/state',
        'PUT /api/v1/providers/openrouter',
        'POST /api/v1/onboarding/complete',
        'GET /api/v1/agents',
        'PUT /api/v1/agents/mia',
        'PUT /api/v1/agents/jim',
      ])
      expect(gw.hits[2].body).toMatchObject({
        provider: {
          auth_method: 'api_key',
          id: 'minimax-coding-plan',
          api_key: 'test-key-aaaa',
          model: 'MiniMax-M3.1-Flash-Preview',
        },
      })
      // The setup-window provider save carries ONLY the CSRF pair the state
      // answer issued: matching cookie and X-Csrf-Token, no bearer, no
      // session cookie — and no login or re-auth call anywhere.
      const put = gw.hits[1]
      expect(put.cookies['csrf']).toBe(STATE_CSRF)
      expect(put.headers['x-csrf-token']).toBe(STATE_CSRF)
      expect(put.headers['authorization']).toBeUndefined()
      expect(put.cookies['omnipus-session']).toBeUndefined()
      expect(put.body).toEqual({
        auth_method: 'api_key',
        api_key: 'test-key-bbbb',
        model: 'deepseek/deepseek-v4.1-flash',
      })
      expect(gw.hits.some((h) => h.path.startsWith('/api/v1/auth/'))).toBe(false)
      const fallback_models = [{ provider: 'openrouter', model: 'deepseek/deepseek-v4.1-flash' }]
      // Each agent update carries the revision that agent's list entry reported.
      expect(gw.hits[4].body).toEqual({ revision: 'rev-mia', fallback_models })
      expect(gw.hits[5].body).toEqual({ revision: 'rev-jim', fallback_models })
      // Each agent update must arrive under the same authenticated browser
      // context the flow received: the session cookie and the CSRF cookie the
      // complete answer issued, with the matching X-Csrf-Token. Without this,
      // a helper that drops credentials on the agent calls would still pass
      // wherever the gateway runs with auth bypass on.
      const miaPut = gw.hits[4]
      expect(miaPut.cookies['omnipus-session']).toBe('complete-session')
      expect(miaPut.cookies['csrf']).toBe('complete-csrf')
      expect(miaPut.headers['x-csrf-token']).toBe('complete-csrf')
      const jimPut = gw.hits[5]
      expect(jimPut.cookies['omnipus-session']).toBe('complete-session')
      expect(jimPut.cookies['csrf']).toBe('complete-csrf')
      expect(jimPut.headers['x-csrf-token']).toBe('complete-csrf')
    } finally {
      await gw.close()
    }
  })

  it('on an already set-up gateway: state, then complete (409 accepted) — no provider PUT, no agent changes', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: true })
    try {
      await onboardViaAPI({ baseURL: gw.url })
      expect(gw.hits.map((h) => `${h.method} ${h.path}`)).toEqual([
        'GET /api/v1/state',
        'POST /api/v1/onboarding/complete',
      ])
    } finally {
      await gw.close()
    }
  })

  it('fails when /onboarding/complete answers 200 although state said onboarding_complete', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: true, completeStatus: 200 })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(/state|complete/i)
    } finally {
      await gw.close()
    }
  })

  // Issue #2229: the onboarding answer is the only credential the seeding
  // calls get (the answer carries no bearer token). An answer that does not
  // carry both cookies is broken and must be refused loudly — with neither
  // cookie, or with only one of them — instead of seeding the agents with
  // no credential or a half credential.
  it('fails when the complete answer carries neither cookie', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: false, completeCookies: [] })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(
        /neither the omnipus-session nor the CSRF cookie/,
      )
    } finally {
      await gw.close()
    }
  })

  it('fails when the complete answer carries only the session cookie', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({
      complete: false,
      completeCookies: ['omnipus-session=only-session; Path=/; HttpOnly'],
    })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(
        /only one of the omnipus-session and CSRF cookies \(got: omnipus-session\)/,
      )
    } finally {
      await gw.close()
    }
  })

  it('fails when the complete answer carries only the CSRF cookie', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({
      complete: false,
      completeCookies: ['csrf=only-csrf; Path=/; HttpOnly'],
    })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(
        /only one of the omnipus-session and CSRF cookies \(got: csrf\)/,
      )
    } finally {
      await gw.close()
    }
  })

  it('fails when the setup-window provider PUT is refused', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY_CI = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: false, refuseProviderPUT: true })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(/providers\/openrouter/)
      expect(gw.hits[0].path).toBe('/api/v1/state')
    } finally {
      await gw.close()
    }
  })

  it('uses MINIMAX_API_KEY when MINIMAX_API_KEY_CI is unset', async () => {
    scrubKeys()
    process.env.MINIMAX_API_KEY = 'test-key-aaaa'
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: false })
    try {
      await onboardViaAPI({ baseURL: gw.url })
      expect(gw.hits[2].body).toMatchObject({
        provider: { id: 'minimax-coding-plan', api_key: 'test-key-aaaa', model: 'MiniMax-M3.1-Flash-Preview' },
      })
    } finally {
      await gw.close()
    }
  })

  it('fails fast naming both MiniMax env vars and sends nothing when the primary key is missing', async () => {
    scrubKeys()
    process.env.OPENROUTER_API_KEY_CI = 'test-key-bbbb'
    const gw = await startGateway({ complete: false })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(/MINIMAX_API_KEY_CI[\s\S]*MINIMAX_API_KEY|MINIMAX_API_KEY[\s\S]*MINIMAX_API_KEY_CI/)
      expect(gw.hits).toEqual([])
    } finally {
      await gw.close()
    }
  })

  it('does not use an OpenRouter key for a MiniMax primary when both MiniMax vars are unset', async () => {
    scrubKeys()
    const gw = await startGateway({ complete: false })
    try {
      await expect(onboardViaAPI({ baseURL: gw.url })).rejects.toThrow(/MINIMAX_API_KEY_CI/)
      expect(gw.hits).toEqual([])
    } finally {
      await gw.close()
    }
  })
})
