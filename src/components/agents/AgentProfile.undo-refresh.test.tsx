// #1094 V1: lead's 9 Dec 2026 panel RED brief; validator-4cbda0a8c.md §V1/V2.
// Independent oracle: Undo 3→2 grants/installed choices; Replace apply 2→3;
// exactly one new detail GET, no remount/reload, inside the original 30 s.
// Only fetch is mocked. Real components, API validators, router and app query
// defaults. Server mutations MUST advance updated_at (separate backend RED);
// do not weaken AgentProfile's newer-only hydration or dirty-draft protection.
// GREEN and mutation proof are deferred to an independent CHECK.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import type { Agent, AgentUpdateRequest, Skill, Workspace } from '@/lib/api/generated/openapi-types'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import {
  listPackageImports, undoPackageImport,
  type PackageImportList, type PackageImportPreview, type PackageImportResult, type PackageImportUndoResult,
} from '@/lib/api/packages'
import { resetProvidersCatalogCache } from '@/lib/api/providers'
import { queryClient as applicationQueryClient } from '@/lib/queryClient'
import { useUiStore } from '@/store/ui'
import { makeAgent } from '@/test/factories'
import { PROVIDERS_CATALOG } from '@/test/fixtures/providersCatalog'
import { EarlierImportsBox } from '@/components/export-import/EarlierImportsBox'
import { ImportConfirmStep } from '@/components/export-import/ImportConfirmStep'
import { ImportResultWithUndo } from '@/components/export-import/ImportResultUndo'
import { AgentProfile } from './AgentProfile'

const AGENT_ID = '11111111-1111-4111-8111-000000001094'
const WORKSPACE_ID = '11111111-1111-4111-8111-000000001095'
const AGENT_NAME = 'Scout (imported)'
const SOURCE_ID = 'source-scout'
const STAGING_ID = 'v1-panel-import'
const KEPT_SKILLS = ['deep-research', 'elicify-office']
const IMPORTED_SKILL = 'uat-greeter-imported'
const ALL_SKILLS = [...KEPT_SKILLS, IMPORTED_SKILL]
const AGENT_PATH = `/api/v1/agents/${AGENT_ID}`
const SKILLS_PATH = '/api/v1/skills'
const IMPORTS_PATH = '/api/v1/packages/imports'
const IMPORT_PATH = `/api/v1/packages/import/${STAGING_ID}`
const PLAN_DIGEST = 'd'.repeat(64)
// Fixture versions, not fake wall-clock times. The next server snapshot is
// strictly newer than the already-incorporated saved edit, as the brief requires.
const SAVED_AT = '2026-12-09T15:00:00.000Z'
const MUTATED_AT = '2026-12-09T15:00:01.000Z'
const ACKNOWLEDGED_AT = '2026-12-09T15:00:02.000Z'
const NOW = Date.now()
// Keep the fixture inside Undo's seven-day lifetime / upload's 30-minute lifetime.
const UNDO_UNTIL = new Date(NOW + 7 * 24 * 3600_000).toISOString()
const WORKSPACE: Workspace = {
  revision: 'a'.repeat(64), id: WORKSPACE_ID, name: 'General', status: 'active',
  pinned: false, pin_order: 0, is_default: true, task_count: 0,
  created_at: SAVED_AT, updated_at: SAVED_AT,
}

function agent(withImported: boolean, updatedAt = SAVED_AT): Agent {
  return makeAgent({
    id: AGENT_ID, name: AGENT_NAME, skills: withImported ? ALL_SKILLS : KEPT_SKILLS,
    description: 'An edit saved after the import; Undo must keep this agent.',
    updated_at: updatedAt, revision: (updatedAt === SAVED_AT ? '1' : '2').repeat(64),
  })
}

function skill(id: string): Skill {
  return {
    revision: 'b'.repeat(64), id, name: id, version: '1.0.0', source: 'global',
    status: 'active', verified: false, has_local_changes: false,
    category: 'uncategorised', trust_approved: false,
  }
}

function imported(mode: 'new' | 'replace'): PackageImportResult {
  return {
    mode, warnings: [], needs_secrets: [], activation: 'active', undo_until: UNDO_UNTIL,
    created: mode === 'new' ? [{ type: 'agent', source_id: SOURCE_ID, new_id: AGENT_ID, name: AGENT_NAME, workspace_id: WORKSPACE_ID }] : [],
    items: [{
      ref: `agent:${SOURCE_ID}`, kind: 'agent', kind_label: 'Agents', source_id: SOURCE_ID,
      name: AGENT_NAME, action: mode === 'new' ? 'add' : 'replace',
      ...(mode === 'new' ? { new_id: AGENT_ID } : { target_id: AGENT_ID, target_name: AGENT_NAME }),
    }, {
      ref: `skill:${IMPORTED_SKILL}`, kind: 'skill', kind_label: 'Skills', source_id: IMPORTED_SKILL,
      name: IMPORTED_SKILL, new_id: IMPORTED_SKILL, action: 'add',
    }],
  }
}

function replacePreview(): PackageImportPreview {
  return {
    staging_id: STAGING_ID, expires_at: new Date(NOW + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 3, scope: 'pick', source_build: 'v0.1.1', created_at: SAVED_AT,
      elements: [
        { type: 'agent', schema: 1, source_id: SOURCE_ID, ref: `agent:${SOURCE_ID}`, name: AGENT_NAME, files: ['agent.json'] },
        { type: 'skill', schema: 1, source_id: IMPORTED_SKILL, ref: `skill:${IMPORTED_SKILL}`, name: IMPORTED_SKILL, files: ['SKILL.md'] },
      ],
      counts: { agent: 1, skill: 1 }, files: {}, includes_sessions: false, needs_secrets: [],
    },
    will_add: [], skipped_elements: [], warnings: [], needs_secrets: [],
    mode: 'replace', plan_digest: PLAN_DIGEST, items: imported('replace').items,
  }
}

const UNDONE: PackageImportUndoResult = {
  staging_id: STAGING_ID,
  removed_items: [{
    ref: `skill:${IMPORTED_SKILL}`, kind: 'skill', kind_label: 'Skills', source_id: IMPORTED_SKILL,
    new_id: IMPORTED_SKILL, name: IMPORTED_SKILL, action: 'removed',
  }],
  kept_items: [{ ref: `agent:${SOURCE_ID}`, kind: 'agent', target_id: AGENT_ID, name: AGENT_NAME, reason: 'changed_since_import' }],
}

// not-wire-format: HTTP-edge observations, never a gateway carrier.
interface ObservedRequest { method: string; path: string; body: unknown }
type Surface = 'Earlier imports' | 'Result' | 'Apply'
let client: QueryClient
let identity: ReturnType<typeof currentIdentityMode>
let priorUi: ReturnType<typeof useUiStore.getState>
let sent: ObservedRequest[]
let unexpected: ObservedRequest[]
let releaseHeldSave: (() => void) | undefined

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
}

function network(initiallyImported: boolean, holdSave = false) {
  let serverAgent = agent(initiallyImported)
  let hasImported = initiallyImported
  let undone = false
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request: ObservedRequest = {
      method: init?.method ?? (input instanceof Request ? input.method : 'GET'),
      path: new URL(input instanceof Request ? input.url : String(input), 'http://localhost').pathname,
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : null,
    }
    sent.push(request)
    if (request.method === 'GET') {
      if (request.path === AGENT_PATH) return json(serverAgent)
      if (request.path === SKILLS_PATH) return json((hasImported ? ALL_SKILLS : KEPT_SKILLS).map(skill))
      if (request.path === IMPORTS_PATH) {
        const list: PackageImportList = { imports: [{
          id: STAGING_ID, imported_at: SAVED_AT, undo_until: UNDO_UNTIL,
          state: undone ? 'partly_undone' : 'committed', counts: { agent: 1, skill: 1 },
        }] }
        return json(list)
      }
      if (request.path === '/api/v1/providers') return json([])
      if (request.path === '/api/v1/providers/catalog') return json(PROVIDERS_CATALOG)
      if (request.path === '/api/v1/activity') return json({ events: [] })
      if (request.path === '/api/v1/config') return json({})
      if (request.path === '/api/v1/performance') return json({ max_tool_iterations: 50 })
      if (request.path === '/api/v1/programs') return json({ entries: [], web_chat_allowed: false, revision: '0'.repeat(64) })
      if (request.path === '/api/v1/workspaces') return json([WORKSPACE])
    }
    if (request.method === 'POST' && request.path === `${IMPORT_PATH}/undo`) {
      undone = true
      hasImported = false
      serverAgent = agent(false, MUTATED_AT)
      return json(UNDONE)
    }
    if (request.method === 'POST' && request.path === `${IMPORT_PATH}/preview`) return json(replacePreview())
    if (request.method === 'POST' && request.path === `${IMPORT_PATH}/apply`) {
      hasImported = true
      serverAgent = agent(true, MUTATED_AT)
      return json(imported('replace'))
    }
    if (holdSave && request.method === 'PUT' && request.path === AGENT_PATH) {
      const draft = request.body as AgentUpdateRequest
      // A real autosave has started, but has not been acknowledged. Holding
      // fetch, not the hook or a clock, makes the dirty-draft guard deterministic.
      return new Promise<Response>((resolve) => {
        releaseHeldSave = () => resolve(json({ ...serverAgent, name: draft.name, updated_at: ACKNOWLEDGED_AT, revision: '3'.repeat(64) }))
      })
    }
    unexpected.push(request)
    throw new Error(`Unexpected fetch: ${request.method} ${request.path}`)
  })
}

function requests(method: string, path: string) {
  return sent.filter((request) => request.method === method && request.path === path)
}

async function flushNotifications() {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
}

async function queriesSettled() {
  await waitFor(() => {
    for (const key of [['agent', AGENT_ID], ['skills']]) {
      expect(client.getQueryState(key), `instrument: ${JSON.stringify(key)} loaded successfully`).toMatchObject({ status: 'success', fetchStatus: 'idle' })
    }
  })
  await flushNotifications()
}

async function tab(name: 'basics' | 'skills') {
  const trigger = await screen.findByTestId(`tab-${name}`)
  act(() => { trigger.focus() })
  fireEvent.keyDown(trigger, { key: 'Enter' })
  fireEvent.click(trigger)
  return screen.findByRole('tabpanel')
}

function choices(panel: HTMLElement) {
  return within(panel).getAllByRole('checkbox', { hidden: true }).map((box) => ({
    id: box.getAttribute('data-testid'), checked: box.getAttribute('aria-checked'),
  }))
}

function expectedChoices(ids: string[]) {
  return ids.map((id) => ({ id: `skill-checkbox-${id}`, checked: 'true' }))
}

function granted(panel: HTMLElement) {
  return within(panel).getByText(/^\d+ granted$/).textContent
}

function insideCacheWindow(cachedAt: number) {
  expect(Date.now() - cachedAt, 'precondition only: no expiry wait may rescue a missing invalidation').toBeLessThan(30_000)
}

async function mount(surface: Surface, initiallyImported = true, holdSave = false) {
  network(initiallyImported, holdSave)
  const completed = vi.fn()
  let mutation: ReactNode
  if (surface === 'Earlier imports') {
    mutation = <EarlierImportsBox listImports={listPackageImports} undoImport={undoPackageImport} onUndone={completed} />
  } else if (surface === 'Result') {
    mutation = <ImportResultWithUndo result={imported('new')} stagingId={STAGING_ID} workspaceName="General"
      onOpenTeam={vi.fn()} onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={completed} />
  } else {
    mutation = <ImportConfirmStep stagingId={STAGING_ID} preview={replacePreview()} initialMode="replace" onApplied={completed} onBack={vi.fn()} />
  }
  const root = createRootRoute({ component: Outlet })
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => <>
    <div data-testid="package-mutation">{mutation}</div><AgentProfile agentId={AGENT_ID} />
  </> })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/'] }), defaultPendingMinMs: 0 })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  const sheet = await screen.findByTestId('agent-profile-sheet')
  const panel = await tab('skills')
  await queriesSettled()
  const ids = initiallyImported ? ALL_SKILLS : KEPT_SKILLS
  await waitFor(() => expect(choices(panel), 'instrument: real API validators and real checkboxes see the complete initial fixture').toEqual(expectedChoices(ids)))
  expect(granted(panel)).toBe(initiallyImported ? '3 granted' : '2 granted')
  const region = screen.getByTestId('package-mutation')
  // Result also performs its own one-shot type lookup for Open chat, outside
  // the agent-detail query (ImportResultStep). Settle that lookup BEFORE Undo;
  // neither it nor its mount-time roster invalidation may count as freshness.
  if (surface === 'Result') await within(region).findByRole('button', { name: 'Open chat', hidden: true })
  const detailGetsBefore = surface === 'Result' ? 2 : 1
  expect(requests('GET', AGENT_PATH), 'instrument: initial query plus Result type lookup only').toEqual(
    Array.from({ length: detailGetsBefore }, () => ({ method: 'GET', path: AGENT_PATH, body: null })),
  )
  expect(requests('GET', SKILLS_PATH)).toEqual([{ method: 'GET', path: SKILLS_PATH, body: null }])
  expect(requests('PUT', AGENT_PATH), 'instrument: hydration has not made the clean panel dirty').toEqual([])
  const cachedAt = client.getQueryState(['agent', AGENT_ID])!.dataUpdatedAt
  return { sheet, panel, cachedAt, completed, region, detailGetsBefore }
}

type Mounted = Awaited<ReturnType<typeof mount>>

async function undo(view: Mounted, surface: 'Earlier imports' | 'Result') {
  // The actual sheet hides sibling surfaces from accessibility queries. Drive
  // the sibling's real button, not an imitation onSuccess or invalidation call.
  const button = await within(view.region).findByRole('button', { name: 'Undo this import', hidden: true })
  fireEvent.click(button)
  const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
  fireEvent.click(within(dialog).getByRole('button', { name: 'Undo 2 items' }))
  await waitFor(() => expect(view.completed).toHaveBeenCalledTimes(1))
  expect(requests('POST', `${IMPORT_PATH}/undo`)).toEqual([{ method: 'POST', path: `${IMPORT_PATH}/undo`, body: null }])
  if (surface === 'Earlier imports') expect(view.completed).toHaveBeenCalledWith(UNDONE)
  else expect(within(view.region).getByRole('heading', { name: 'Import undone', hidden: true })).toBeVisible()
  await queriesSettled()
}

async function expectFresh(view: Mounted, withImported: boolean) {
  insideCacheWindow(view.cachedAt)
  await waitFor(() => {
    insideCacheWindow(view.cachedAt)
    // One exact shape makes the RED diagnostic name BOTH independent caches:
    // detail-only fixes leave S installed; skills-only fixes leave 3 granted.
    expect({
      newAgentGets: requests('GET', AGENT_PATH).length - view.detailGetsBefore,
      newSkillsGets: requests('GET', SKILLS_PATH).length - 1,
      granted: granted(view.panel), choices: choices(view.panel),
    }, 'V1: a completed mutation must refresh the mounted panel and installed skills, without reload or expiry').toEqual({
      newAgentGets: 1, newSkillsGets: 1,
      granted: withImported ? '3 granted' : '2 granted',
      choices: expectedChoices(withImported ? ALL_SKILLS : KEPT_SKILLS),
    })
  })
  expect(screen.getByTestId('agent-profile-sheet'), 'no sheet remount').toBe(view.sheet)
  expect(await screen.findByRole('tabpanel'), 'no Skills-panel remount').toBe(view.panel)
  expect(client.getQueryData<Agent>(['agent', AGENT_ID])?.updated_at, 'the accepted server answer is newer, never equal/older').toBe(MUTATED_AT)
  expect(requests('PUT', AGENT_PATH), 'refreshing a clean form must not echo an edit back to the server').toEqual([])
}

beforeEach(() => {
  sent = []
  unexpected = []
  releaseHeldSave = undefined
  identity = currentIdentityMode()
  priorUi = useUiStore.getState()
  useUiStore.setState({ editAgentId: null, editAgentWorkspaceId: null, toasts: [] })
  rememberIdentityMode('local')
  document.cookie = 'csrf=v1-panel-refresh; path=/'
  sessionStorage.clear()
  resetProvidersCatalogCache()
  client = new QueryClient({ defaultOptions: applicationQueryClient.getDefaultOptions() })
  expect(client.getDefaultOptions().queries?.staleTime, 'instrument: unmodified application freshness default').toBe(30_000)
})

afterEach(async () => {
  await act(async () => { releaseHeldSave?.() })
  cleanup()
  await flushNotifications()
  client.clear()
  resetProvidersCatalogCache()
  vi.restoreAllMocks()
  useUiStore.setState(priorUi)
  rememberIdentityMode(identity)
  document.cookie = 'csrf=; max-age=0; path=/'
  sessionStorage.clear()
  expect(unexpected, 'undeclared requests cannot masquerade as V1 RED proof').toEqual([])
})

describe('#1094 V1: an open agent panel follows import changes', () => {
  it.each(['Earlier imports', 'Result'] as const)('%s Undo refreshes the kept agent to 2 granted and removes S, within 30 s without remounting', async (surface) => {
    const view = await mount(surface)
    await undo(view, surface)
    await expectFresh(view, false)
    expect(within(view.panel).queryByTestId(`skill-checkbox-${IMPORTED_SKILL}`), 'S must be absent, not merely unticked').not.toBeInTheDocument()
  })

  it('Replace apply adds S to an already-open existing agent: 3 granted and precisely 3 checked choices without remounting', async () => {
    // Applicable: validator §V2 saw Replace union the imported skill into an
    // existing agent; Add as new alone would not exercise existing detail state.
    const view = await mount('Apply', false)
    const button = await within(view.region).findByRole('button', { name: 'Replace 1 and add 1', hidden: true })
    await waitFor(() => expect(button).toBeEnabled())
    fireEvent.click(button)
    await waitFor(() => expect(view.completed).toHaveBeenCalledTimes(1))
    expect(view.completed).toHaveBeenCalledWith(imported('replace'), 'General')
    expect(requests('POST', `${IMPORT_PATH}/apply`)).toEqual([{
      method: 'POST', path: `${IMPORT_PATH}/apply`, body: { mode: 'replace', workspace_id: WORKSPACE_ID, plan_digest: PLAN_DIGEST },
    }])
    await queriesSettled()
    await expectFresh(view, true)
  })

  it('no-mutation control: tab navigation keeps the fresh 3-grant snapshot without another detail or skills GET', async () => {
    const view = await mount('Earlier imports')
    await tab('basics')
    const panel = await tab('skills')
    await queriesSettled()
    insideCacheWindow(view.cachedAt)
    expect(granted(panel)).toBe('3 granted')
    expect(choices(panel)).toEqual(expectedChoices(ALL_SKILLS))
    expect(requests('GET', AGENT_PATH)).toEqual([{ method: 'GET', path: AGENT_PATH, body: null }])
    expect(requests('GET', SKILLS_PATH)).toEqual([{ method: 'GET', path: SKILLS_PATH, body: null }])
    expect(sent.filter((request) => request.method !== 'GET'), 'no mutation must be invented by tab navigation').toEqual([])
    expect(screen.getByTestId('agent-profile-sheet')).toBe(view.sheet)
  })

  it('dirty-draft control: a newer post-Undo detail answer cannot overwrite an unacknowledged local edit', async () => {
    const view = await mount('Earlier imports', true, true)
    const basics = await tab('basics')
    const draftName = 'My unsaved Scout name'
    fireEvent.change(within(basics).getByTestId('agent-name-input'), { target: { value: draftName } })
    // Wait for the real debounce's PUT, held at fetch. This is not a sleep
    // racing the debounce, nor an override of the hook's dirty flag.
    await waitFor(() => expect(requests('PUT', AGENT_PATH)).toHaveLength(1))
    expect(requests('PUT', AGENT_PATH)[0].body).toMatchObject({ name: draftName, revision: '1'.repeat(64) })
    await tab('skills') // Focus is on a tab, so the text-focus guard cannot rescue a missing dirty guard.
    try {
      await undo(view, 'Earlier imports')
      // Explicit refetch ONLY in this control: even the unfixed tree must
      // actually deliver the newer server answer to exercise draft protection.
      const beforeProbe = requests('GET', AGENT_PATH).length
      await act(async () => { await client.refetchQueries({ queryKey: ['agent', AGENT_ID], exact: true }) })
      await queriesSettled()
      expect(requests('GET', AGENT_PATH)).toHaveLength(beforeProbe + 1)
      expect(client.getQueryData<Agent>(['agent', AGENT_ID])).toMatchObject({ name: AGENT_NAME, skills: KEPT_SKILLS, updated_at: MUTATED_AT })
      expect(granted(await screen.findByRole('tabpanel')), 'intentional: dirty draft is not silently replaced').toBe('3 granted')
      const stillEditing = await tab('basics')
      expect(within(stillEditing).getByTestId('agent-name-input'), 'the independent server name must not clobber the unsaved draft').toHaveValue(draftName)
      expect(document.activeElement?.tagName, 'instrument: focus is not preserving a text-input draft instead of isDirtyRef').toBe('BUTTON')
      expect(screen.getByTestId('agent-profile-sheet')).toBe(view.sheet)
      insideCacheWindow(view.cachedAt)
    } finally {
      await act(async () => { releaseHeldSave?.() })
      await flushNotifications()
    }
  })
})
