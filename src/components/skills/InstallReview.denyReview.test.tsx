// #2051: founder Q42 B 1580129922607878148; CA d885e671; US4 AS2/S-27.
// Real page/card/hooks/API transport. Only the HTTP edge, navigation and toast
// delivery are doubled. A successful review is a server-contract fixture, NOT
// evidence that the pre-fix server returns 200: the paired Go tests prove that RED.
// No test manufactures the old 403 in its transport just to force a frontend RED.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AppState, SkillInstallRequest, SkillInstallReview, SkillMarketplaceStatus, UploadFilesResponse } from '@/lib/api/generated/openapi-types'
import { SkillsToolsPage } from './SkillsToolsPage'
import { expectPermissionPatches, useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

const addToast = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(), useParams: () => ({}),
}))
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: typeof addToast }) => unknown) =>
    selector ? selector({ addToast }) : { addToast },
}))

const permissions = useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'deny',
}))
const NAME = 'q42b-review-helper'
const SOURCE = 'media://q42b-upload-source'
const MARKDOWN = `---\nname: ${NAME}\ndescription: Use when testing an install review.\nmetadata:\n  category: research\n---\n\nQ42B-REVIEW-BODY\n`
const DENY_SENTENCE = 'Unverified skills are set to Deny. Choose Ask or Allow to install this skill.'
const REVIEW: SkillInstallReview = {
  review_id: 'q42b-review-1', name: NAME, version: '1.2.0', revision: 'd'.repeat(64),
  verified: false, verification: 'no_registry_hash', suggested_category: 'research',
  replaces_existing: false, has_local_changes_to_replace: false, expires_at: '2030-01-01T00:00:00Z',
}
const UPLOAD: UploadFilesResponse = { files: [{
  name: `${NAME}.md`, path: `uploads/q42b/${NAME}.md`, ref: SOURCE,
  size: new TextEncoder().encode(MARKDOWN).length, content_type: 'text/markdown',
}] }
const APP_STATE: AppState = { onboarding_complete: true, identity: { mode: 'platform', edition: 'hosted', signed_in: true } }
const MARKETPLACE: SkillMarketplaceStatus = { enabled: true, registries: [{ name: 'clawhub', enabled: true }] }
// not-wire-format: observations at the HTTP edge, not substitute API carriers.
type Seen = { method: string; path: string; body?: SkillInstallRequest }
let seen: Seen[]
let client: QueryClient
let answer: SkillInstallReview
let permissionGate: Promise<void>
let releaseRead: (() => void) | undefined

beforeEach(() => {
  vi.clearAllMocks()
  seen = []
  answer = { ...REVIEW }
  releaseRead = undefined
  permissionGate = Promise.resolve()
  client = new QueryClient({ defaultOptions: {
    queries: { retry: false, gcTime: Infinity }, mutations: { retry: false },
  } })
  const permissionFetch = permissions().fetch
  vi.stubGlobal('fetch', vi.fn<typeof fetch>(async (input, init) => {
    const path = new URL(input instanceof Request ? input.url : String(input), 'http://localhost').pathname
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (path === '/api/v1/security/permissions') {
      const response = await permissionFetch(input, init)
      if (method === 'GET') await permissionGate
      return response
    }
    const call: Seen = { method, path }
    if (method === 'POST' && path.startsWith('/api/v1/skills/install') && typeof init?.body === 'string') {
      call.body = JSON.parse(init.body) as SkillInstallRequest
    }
    seen.push(call)
    if (method === 'POST' && path === '/api/v1/upload') return Response.json(UPLOAD)
    if (method === 'POST' && path === '/api/v1/skills/install/review') return Response.json(answer)
    if (method === 'GET' && path === `/api/v1/skills/install/review/${REVIEW.review_id}`) {
      return Response.json({ review_id: REVIEW.review_id, state: 'staged', revision: REVIEW.revision, installed_revision: null, replaced_revision: null })
    }
    if (method === 'GET' && path === '/api/v1/skills/search') {
      return Response.json([{ slug: NAME, display_name: 'Q42 B helper', summary: 'Review fixture.', version: '1.2.0', registry_name: 'clawhub', owner_handle: 'acme' }])
    }
    const bootstrap: Record<string, unknown> = {
      '/api/v1/skills': [], '/api/v1/tools': [], '/api/v1/mcp-servers': [], '/api/v1/providers': [],
      '/api/v1/skills/marketplace': MARKETPLACE, '/api/v1/state': APP_STATE,
    }
    if (method === 'GET' && path in bootstrap) return Response.json(bootstrap[path])
    throw new Error(`Unexpected Q42 B HTTP request: ${method} ${path}`)
  }))
})
afterEach(() => { cleanup(); client.clear(); releaseRead?.() })

async function openReview(source: 'upload' | 'catalog' = 'upload') {
  render(<QueryClientProvider client={client}><SkillsToolsPage /></QueryClientProvider>)
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: /^New skill$/i }))
  if (source === 'upload') {
    await user.click(screen.getByRole('menuitem', { name: 'Upload a skill' }))
    const inputs = document.querySelectorAll<HTMLInputElement>('input[type="file"]')
    expect(inputs, 'actual file chooser, not injected review props').toHaveLength(1)
    await user.upload(inputs[0], new File([MARKDOWN], `${NAME}.md`, { type: 'text/markdown' }))
  } else {
    await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
    await user.type(await screen.findByTestId('skill-search-input'), NAME)
    await user.click(await screen.findByTestId(`skill-install-${NAME}`))
  }
  const card = await screen.findByRole('region', { name: `Review ${NAME}` })
  expect(card, 'Q42 B: the page opens the review card').toBeVisible()
  expect(within(card).getByRole('heading', { name: NAME })).toBeVisible()
  expect(within(card).getByText('1.2.0')).toBeVisible()
  expect(within(card).getByRole('combobox', { name: 'Category' })).toHaveTextContent('Research')
  expect(seen.filter((call) => call.method === 'POST' && call.path === '/api/v1/skills/install/review')).toEqual([{
    method: 'POST', path: '/api/v1/skills/install/review',
    body: source === 'upload' ? { upload_id: SOURCE } : { slug: NAME, version: '1.2.0', owner_handle: 'acme' },
  }])
  return { card, user }
}

function expectNoPublication() {
  expect(seen.filter((call) => call.method === 'POST' && call.path === '/api/v1/skills/install'), 'reviewing is not installing').toEqual([])
  expectPermissionPatches(permissions())
}
function expectNoGuessedTrust(card: HTMLElement) {
  expect(within(card).queryByText(/^Unverified skills:/), 'CA 21:04Z/21:06Z: no invented trust line').not.toBeInTheDocument()
  expect(within(card).queryByText(DENY_SENTENCE), 'Deny is not guessed before a successful settings load').not.toBeInTheDocument()
  expectNoPublication()
}

it.each(['upload', 'catalog'] as const)('S-27 / Q42 B: %s opens a disabled Deny review without the old refusal banner', async (source) => {
  const { card, user } = await openReview(source)
  await waitFor(() => {
    expect(within(card).getByText(DENY_SENTENCE, { exact: true })).toBeVisible()
    expect(within(card).getByRole('button', { name: 'Install skill' })).toBeDisabled()
  })
  expect(within(card).getByText('Unverified', { exact: true })).toBeVisible()
  const install = within(card).getByRole('button', { name: 'Install skill' })
  expect(install).toHaveAccessibleDescription(DENY_SENTENCE)
  expect(within(card).getByRole('button', { name: 'Cancel' })).toBeEnabled()
  await user.click(install)
  expectNoPublication()
  expect(screen.queryByText(/Could not open .* for review:/)).not.toBeInTheDocument()
  expect(screen.queryByRole('alert'), 'no refusal banner for a successful Deny review').not.toBeInTheDocument()
  expect(addToast).not.toHaveBeenCalled()
})

it('CA 21:04Z: pending stored Deny is not guessed; the same card resolves to the exact disabled state', async () => {
  permissionGate = new Promise<void>((resolve) => { releaseRead = resolve })
  const { card } = await openReview()
  expect(permissions().seen.filter((call) => call.method === 'GET')).toHaveLength(1)
  expectNoGuessedTrust(card)
  await act(async () => { releaseRead?.() })
  await waitFor(() => {
    expect(within(card).getByText(DENY_SENTENCE, { exact: true })).toBeVisible()
    expect(within(card).getByRole('button', { name: 'Install skill' })).toBeDisabled()
  })
  expect(screen.getByRole('region', { name: `Review ${NAME}` })).toBe(card)
  expectNoPublication()
})

it('CA 21:06Z: failed settings load leaves no guessed trust or Deny sentence and retains the page error', async () => {
  permissions().failNextRead(500, 'Q42B permissions transport fixture failure')
  const { card } = await openReview()
  expect(await screen.findByText('Permissions could not be loaded.', { exact: true })).toBeVisible()
  expectNoGuessedTrust(card)
  const alerts = screen.getAllByRole('alert')
  expect(alerts, 'CA: only the existing page error, no new review refusal').toHaveLength(1)
  expect(alerts[0]).toHaveTextContent(/^Permissions could not be loaded\.\s*Retry$/)
  expect(within(alerts[0]).getByRole('button', { name: 'Retry' })).toBeEnabled()
  expect(addToast).not.toHaveBeenCalled()
})

it.each(['ask', 'allow'] as const)('unchanged %s: review permits Install and never shows the Deny sentence', async (trust) => {
  permissions().stored.skill_trust = trust
  const { card } = await openReview()
  await waitFor(() => {
    expect(within(card).getByText(new RegExp(`^Unverified skills: ${trust === 'ask' ? 'Ask' : 'Allow'}\\.`))).toBeVisible()
    expect(within(card).getByRole('button', { name: 'Install skill' })).toBeEnabled()
  })
  expect(within(card).queryByText(DENY_SENTENCE)).not.toBeInTheDocument()
  expectNoPublication()
})

it('unchanged verified skill: loaded Deny applies only to unverified skills', async () => {
  answer = { ...REVIEW, verified: true, verification: 'matched' }
  const { card } = await openReview()
  await waitFor(() => {
    expect(within(card).getByText(/^Unverified skills: Deny\./)).toBeVisible()
    expect(within(card).getByRole('button', { name: 'Install skill' })).toBeEnabled()
  })
  expect(within(card).getByText('Verified', { exact: true })).toBeVisible()
  expect(within(card).queryByText(DENY_SENTENCE)).not.toBeInTheDocument()
  expectNoPublication()
})
