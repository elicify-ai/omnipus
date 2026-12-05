// Oracle: CA rulings 55 and 64 (founder Q2 A, 4 Dec 2026), in
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// Worker23 row (Team A lead, 5 Dec 09:05Z): Add as new opens no password
// step, sends no reauth credential, and shows the apply result. Replaces the
// retired cases 1 and 3 mapped in
// /workspace/logs/1094/fe2/base-reauth-refusal-retirement.md.
//
// The wizard, its steps, package clients and generated response validators
// stay real. Only fetch and router navigation are doubled. reAuth has a
// call-through spy: an accidental call is observed, not silently mocked away.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import * as auth from '@/lib/api/auth'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import type { Workspace } from '@/lib/api/generated/openapi-types'
import type { PackageImportPreview, PackageImportResult } from '@/lib/api/packages'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

import { ImportWizard } from '../ImportWizard'
import { IMPORT_RECORD_KEY } from '../importRecord'

const ORACLE = 'CA-55 / CA-64; worker23 Add as new; retired cases 1/3'
const STAGING_ID = 'worker23-upload'
const APPLY_PATH = `/api/v1/packages/import/${STAGING_ID}/apply`
const CSRF = 'worker23-no-password'
// Arbitrary fixture values, not product limits. Both hashes have the
// 64 lowercase-hex characters required by their generated wire schemas.
const DIGEST = 'a'.repeat(64)
const WORKSPACE: Workspace = {
  revision: 'b'.repeat(64),
  id: 'ws-worker23',
  name: 'Worker23 workspace',
  status: 'active',
  pinned: false,
  pin_order: 0,
  is_default: true,
  task_count: 0,
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
}

const PREVIEW: PackageImportPreview = {
  staging_id: STAGING_ID,
  // Deliberately future fixture time, not an assertion about upload lifetime.
  expires_at: '2099-12-05T00:00:00Z',
  manifest: {
    format: 'omnpkg',
    format_version: 3,
    scope: 'pick',
    elements: [{ type: 'skill', schema: 1, source_id: 'worker23-notes', name: 'worker23-notes', files: ['SKILL.md'] }],
    counts: { skill: 1 },
    files: { 'SKILL.md': { sha256: DIGEST, size: 0 } },
    source_build: 'v0.1.1',
    created_at: '2026-12-05T00:00:00Z',
    includes_sessions: false,
    needs_secrets: [],
  },
  will_add: [],
  skipped_elements: [],
  warnings: [],
  needs_secrets: [],
  mode: 'new',
  plan_digest: DIGEST,
  items: [{
    ref: 'skill:worker23-notes',
    kind: 'skill',
    kind_label: 'Skills',
    source_id: 'worker23-notes',
    name: 'worker23-notes',
    action: 'add',
    renamed: true,
    proposed_name: 'worker23-notes (imported)',
  }],
}

const RESULT: PackageImportResult = {
  mode: 'new',
  created: [],
  warnings: [],
  needs_secrets: [],
  activation: 'active',
  items: [{
    ref: 'skill:worker23-notes',
    kind: 'skill',
    kind_label: 'Skills',
    source_id: 'worker23-notes',
    name: 'worker23-notes',
    action: 'add',
    renamed: true,
    final_name: 'worker23-notes (imported)',
    new_id: 'worker23-notes-copy',
  }],
}

function jsonResponse(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function expectNoPasswordStep(phase: string) {
  expect(screen.queryAllByRole('dialog', { hidden: true }), `${ORACLE}: no dialog ${phase}`).toEqual([])
  expect(screen.queryAllByRole('alertdialog', { hidden: true }), `${ORACLE}: no alertdialog ${phase}`).toEqual([])
  expect(document.body.querySelectorAll('input[type="password"]'), `${ORACLE}: no password input ${phase}`).toHaveLength(0)
}

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  navigateSpy.mockReset()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  rememberIdentityMode('local')
  document.cookie = `csrf=${CSRF}; path=/`
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  rememberIdentityMode(null)
  document.cookie = 'csrf=; max-age=0; path=/'
})

describe('Add as new without password confirmation (CA-55 / CA-64)', () => {
  it('[CA-55 / CA-64; retired cases 1/3] applies once without reAuth, a password step or a reauth token, and shows the result', async () => {
    const reAuthSpy = vi.spyOn(auth, 'reAuth')
    const unexpectedRequests: string[] = []
    let finishApply!: (response: Response) => void
    const pendingApply = new Promise<Response>((resolve) => { finishApply = resolve })
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = new URL(String(input), window.location.origin)
      const method = init?.method ?? 'GET'
      if (url.pathname === '/api/v1/packages/imports' && method === 'GET') return jsonResponse({ imports: [] })
      if (url.pathname === '/api/v1/workspaces' && method === 'GET') return jsonResponse([WORKSPACE])
      if (url.pathname === '/api/v1/packages/import' && method === 'POST') return jsonResponse(PREVIEW)
      if (url.pathname === APPLY_PATH && method === 'POST') return pendingApply
      // This also records /auth/reauth; there is no success stub for it.
      unexpectedRequests.push(`${method} ${url.pathname}${url.search}`)
      throw new Error(`${ORACLE}: unexpected request ${method} ${url.pathname}${url.search}`)
    })
    const applyCalls = () => fetchSpy.mock.calls.filter(([input]) => new URL(String(input), window.location.origin).pathname === APPLY_PATH)
    const reauthCalls = () => fetchSpy.mock.calls.filter(([input]) => String(input).includes('/auth/reauth'))

    try {
      render(
        <QueryClientProvider client={client}>
          <ImportWizard search={{ wizard: 'import', step: 'file' }} />
        </QueryClientProvider>,
      )
      expect(await screen.findByRole('heading', { name: 'Choose file' }), `${ORACLE}: real wizard file step`).toBeInTheDocument()
      const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement
      expect(fileInput, `${ORACLE}: the real upload input exists`).toBeInTheDocument()
      // Upload bytes are outside this UI test's boundary; fetch returns the
      // checked wire preview, as in the existing fresh-import wizard tests.
      fireEvent.change(fileInput, { target: { files: [new File(['fixture'], 'worker23.omnpkg', { type: 'application/octet-stream' })] } })
      fireEvent.click(await screen.findByRole('button', { name: 'Continue' }))
      const addAsNew = await screen.findByRole('radio', { name: /Add as new/ })
      fireEvent.click(addAsNew)
      expect(addAsNew, `${ORACLE}: Add as new is selected`).toHaveAttribute('aria-checked', 'true')
      const importButton = await screen.findByRole('button', { name: 'Import' })
      await waitFor(() => expect(importButton, `${ORACLE}: Import can be pressed without a password`).toBeEnabled())
      expectNoPasswordStep('before Import')
      expect(reAuthSpy, `${ORACLE}: reAuth was not used to prepare Import`).not.toHaveBeenCalled()
      expect(reauthCalls(), `${ORACLE}: no reauth request before Import`).toEqual([])
      expect(applyCalls(), `${ORACLE}: choosing the mode alone sends no apply`).toHaveLength(0)

      await act(async () => { fireEvent.click(importButton) })
      expectNoPasswordStep('after pressing Import')
      expect(reAuthSpy, `${ORACLE}: Import does not call reAuth`).not.toHaveBeenCalled()
      await waitFor(() => expect(applyCalls(), `${ORACLE}: apply is sent directly, once`).toHaveLength(1))
      expectNoPasswordStep('while apply is pending')
      expect(reauthCalls(), `${ORACLE}: no network reauth while apply is pending`).toEqual([])
      expect(screen.queryByRole('heading', { name: 'Result' }), `${ORACLE}: the result waits for the apply answer`).toBeNull()

      const applyCall = applyCalls()[0]
      const sentUrl = new URL(String(applyCall?.[0]), window.location.origin)
      const sentInit = applyCall?.[1]
      expect(`${sentUrl.pathname}${sentUrl.search}`, `${ORACLE}: exact apply endpoint, no token in the URL`).toBe(APPLY_PATH)
      expect(sentInit?.method, `${ORACLE}: apply is a POST`).toBe('POST')
      expect(JSON.parse(String(sentInit?.body)), `${ORACLE}: the entire apply body has no reauth credential`).toStrictEqual({
        mode: 'new',
        workspace_id: WORKSPACE.id,
        plan_digest: DIGEST,
      })
      const headers = new Headers(sentInit?.headers)
      expect(headers.get('X-Reauth-Token'), `${ORACLE}: no X-Reauth-Token header, in any casing`).toBeNull()
      // Positive control: this reads the real transport headers, and removal
      // of password confirmation must not remove ordinary session/CSRF checks.
      expect(headers.get('X-CSRF-Token'), `${ORACLE}: header observation sees the seeded CSRF token`).toBe(CSRF)
      expect(sentInit?.credentials, `${ORACLE}: the ordinary signed-in session still travels`).toBe('include')

      await act(async () => { finishApply(jsonResponse(RESULT)) })
      const resultHeading = await screen.findByRole('heading', { name: 'Result' })
      expect(resultHeading.parentElement, `${ORACLE}: the real Result displays the item returned by apply`).toHaveTextContent('worker23-notes (imported)')
      expect(screen.queryByRole('heading', { name: 'Confirm' }), `${ORACLE}: the flow has left Confirm for Result`).toBeNull()
      expectNoPasswordStep('on Result')
      expect(reAuthSpy, `${ORACLE}: reAuth was never called in the whole flow`).not.toHaveBeenCalled()
      expect(reauthCalls(), `${ORACLE}: /auth/reauth was never called in the whole flow`).toEqual([])
      expect(applyCalls(), `${ORACLE}: only one apply in the whole flow`).toHaveLength(1)
      expect(unexpectedRequests, `${ORACLE}: no forbidden or unobserved request`).toEqual([])
    } finally {
      // Settle the network double even if an assertion fails; no assertion or
      // error is caught, weakened or converted to a pass by this cleanup.
      finishApply(jsonResponse(RESULT))
    }
  })
})
