// C-2/C-3/C-22 transport fixture. Only the fetch edge is controlled; no
// production permissions helper, save queue, cache or editor is substituted.
import { afterEach, beforeEach, expect, vi } from 'vitest'
import type { ErrorResponse, PermissionSettings, PermissionSettingsPatch } from '../../src/lib/api/generated/openapi-types'
import {
  PermissionSettings as SettingsSchema,
  PermissionSettingsPatch as PatchSchema,
} from '../../src/lib/api/generated/schemas'

// not-wire-format: an observation of the HTTP edge, not an API carrier.
type Seen = { method: string; path: string; body?: unknown }

export class SkillPermissionNetwork {
  stored: PermissionSettings
  seen: Seen[] = []
  rejection?: { status: number; body: ErrorResponse; stored?: PermissionSettings }
  // Read-side doubles for a screen that only reads the global value (an agent's
  // Tools tab): GETs held unanswered, or one GET that fails. A PATCH never sees
  // either, and each test starts from a fresh network.
  readsHeld = false
  readFailure?: { status: number; body: ErrorResponse }
  // Write-side double (C-16, "one request at a time"): after holdPatches() every PATCH stays
  // unanswered until releasePatch() answers the oldest one, as the server would. In flight means
  // sent and not yet answered; the highest value is kept so "one at a time" is a number.
  patchesHeld = false
  patchesInFlight = 0
  maxPatchesInFlight = 0
  private heldPatches: Array<() => void> = []

  constructor(settings: PermissionSettings) {
    SettingsSchema.parse(settings)
    this.stored = structuredClone(settings)
  }

  patches(): unknown[] {
    return this.seen.filter(({ method }) => method === 'PATCH').map(({ body }) => body)
  }

  // The response describes an external server failure. A supplied stored
  // snapshot represents 503's already-persisted state, not a UI outcome.
  refuseNext(status: number, error: string, stored?: PermissionSettings) {
    this.rejection = { status, body: { error }, stored }
  }

  // Every GET stays unanswered from now on, as a server that is still working.
  holdReads() {
    this.readsHeld = true
  }

  // The next GET answers with a server error; the GETs after it answer normally.
  failNextRead(status: number, error: string) {
    this.readFailure = { status, body: { error } }
  }

  // Every PATCH from now on is held unanswered (a server that is still working).
  holdPatches() {
    this.patchesHeld = true
  }

  // Answers the oldest held PATCH. Throws when none is held, so a test that releases a request
  // that was never sent fails loudly instead of passing on a silent no-op.
  releasePatch() {
    const release = this.heldPatches.shift()
    if (!release) throw new Error('releasePatch: no PATCH is held')
    release()
  }

  fetch: typeof fetch = async (input, init) => {
    const rawURL = input instanceof Request ? input.url : String(input)
    const path = new URL(rawURL, 'http://localhost').pathname
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (path === '/api/v1/state' && method === 'GET') return Response.json({ onboarding_complete: true, dev_mode_bypass: false, identity: { mode: 'local', edition: 'core', signed_in: false } })
    if (path !== '/api/v1/security/permissions' || !['GET', 'PATCH'].includes(method)) {
      throw new Error(`Unexpected permissions fixture request: ${method} ${path}`)
    }
    const body: unknown = init?.body === undefined ? undefined : JSON.parse(String(init.body))
    this.seen.push({ method, path, ...(body === undefined ? {} : { body }) })
    if (method === 'GET') {
      if (this.readsHeld) return new Promise<Response>(() => {})
      const failure = this.readFailure
      this.readFailure = undefined
      if (failure) return Response.json(failure.body, { status: failure.status })
    }
    if (method === 'PATCH') {
      // Keep RAW body in observations: schema stripping must not hide extras.
      const patch: PermissionSettingsPatch = PatchSchema.parse(body)
      this.patchesInFlight++
      this.maxPatchesInFlight = Math.max(this.maxPatchesInFlight, this.patchesInFlight)
      try {
        if (this.patchesHeld) await new Promise<void>((resolve) => this.heldPatches.push(resolve))
        return this.answerPatch(patch)
      } finally {
        this.patchesInFlight--
      }
    }
    SettingsSchema.parse(this.stored)
    return Response.json(this.stored)
  }

  // The server's answer to one PATCH: a queued refusal, else the write and the whole stored state.
  private answerPatch(patch: PermissionSettingsPatch): Response {
    const failure = this.rejection
    this.rejection = undefined
    if (failure) {
      if (failure.stored) {
        SettingsSchema.parse(failure.stored)
        this.stored = structuredClone(failure.stored)
      }
      return Response.json(failure.body, { status: failure.status })
    }
    this.stored = {
      // Members this fixture does not model stay as the server holds them: every PATCH answer carries the
      // whole stored state. (The read-only `upgrade_unfinished` list is gone: founder rule 2026-11-28, C-2.)
      ...this.stored,
      policies: { ...this.stored.policies, ...patch.policies },
      skill_policies: { ...this.stored.skill_policies, ...patch.skill_policies },
      visibility: { ...this.stored.visibility, ...patch.visibility },
      skill_visibility: { ...this.stored.skill_visibility, ...patch.skill_visibility },
      skill_trust: patch.skill_trust ?? this.stored.skill_trust,
    }
    SettingsSchema.parse(this.stored)
    return Response.json(this.stored)
  }
}

// Each test supplies its literal full read model; reloads GET the same server
// state. Nothing here infers expected policies from the component's output.
export function useSkillPermissionNetwork(initial: () => PermissionSettings) {
  let network: SkillPermissionNetwork
  beforeEach(() => {
    network = new SkillPermissionNetwork(initial())
    vi.stubGlobal('fetch', network.fetch)
    document.cookie = 'csrf=permissions-fixture; Path=/'
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    document.cookie = 'csrf=; Max-Age=0; Path=/'
  })
  return () => network
}

export function expectPermissionPatches(network: SkillPermissionNetwork, ...bodies: PermissionSettingsPatch[]) {
  expect(network.seen.filter(({ method }) => method === 'PATCH')).toEqual(
    bodies.map((body) => ({ method: 'PATCH', path: '/api/v1/security/permissions', body })),
  )
}
