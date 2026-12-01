// Order 48 / CHECK F19. S-44 and C-22 row 2: the retired switch is absent,
// and a Max parallel agents change saves through the section's Save bar
// (FR-010 — the old 600 ms debounce + "Change the performance settings?"
// confirm dialog are retired), sends only the retained field, stays unsaved
// while the reply is held, then clears its draft and shows the acknowledged
// value. Only the HTTP edge and the shell's password prompt are controlled;
// real section, shell Save bar, mutation, HTTP validation and UI store stay
// in the chain.
// GREEN and mutation/proof-of-failability remain deferred to independent CHECK.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, cleanup } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AppState, PerformanceSettings, PerformanceSettingsUpdate } from '@/lib/api/generated/openapi-types'
import { useUiStore } from '@/store/ui'
import { PerformanceSection } from './PerformanceSection'

// The FR-026 prompt is shell-owned (SettingsShellContext ships with the
// redesign); loaded lazily and failing loudly as BLOCKED RED, never as a
// collection error (PerformanceSection.test.tsx precedent).
type ShellCtx = typeof import('./SettingsShellContext')
async function loadShellContext() {
  try {
    return await vi.importActual<ShellCtx>('./SettingsShellContext')
  } catch {
    throw new Error(
      'BLOCKED RED (FR-010/FR-026/FR-027, S-44): the Settings shell context (SettingsShellContext) does not ' +
        'exist yet — required to save the retained field through the one Save bar',
    )
  }
}

// Post-removal read shape from S-44/C-22: no tools_on_demand. Distinct retained
// values let a follow-up GET show the acknowledged cap without changing peers.
const SETTINGS: PerformanceSettings = {
  max_parallel_agents: 4, effective_max_parallel_agents: 4, max_parallel_agents_configured: true,
  goal_max_rounds: 20, goal_reminder_quiet_seconds: 60,
  goal_stalled_checkin_enabled: true, goal_stalled_checkin_minutes: 30,
  max_tool_iterations: 200, max_tool_iterations_saved_state: 'ok',
}
const PLATFORM_APP_STATE: AppState = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
}

let client: QueryClient
let stored: PerformanceSettings
let writes: PerformanceSettingsUpdate[]
let releaseSave: (value: Response) => void
let pendingSave: Promise<Response>
let fetchEdge: ReturnType<typeof vi.fn<typeof fetch>>
const reply = (body: AppState | PerformanceSettings) => new Response(JSON.stringify(body), {
  status: 200, headers: { 'Content-Type': 'application/json' },
})

const tick = async (ms = 0) => { await act(async () => { await vi.advanceTimersByTimeAsync(ms) }) }
beforeEach(() => {
  vi.useFakeTimers()
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } } })
  stored = { ...SETTINGS }
  writes = []
  pendingSave = new Promise<Response>((resolve) => { releaseSave = resolve })
  document.cookie = 'csrf=f19-limits; path=/'
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  fetchEdge = vi.fn<typeof fetch>(async (input, init) => {
    const path = new URL(input instanceof Request ? input.url : String(input), 'http://localhost').pathname
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (path === '/api/v1/state' && method === 'GET') return reply(PLATFORM_APP_STATE)
    if (path === '/api/v1/performance' && method === 'GET') return reply(stored)
    if (path === '/api/v1/performance' && method === 'PUT') {
      writes.push(JSON.parse(String(init?.body)) as PerformanceSettingsUpdate)
      return pendingSave
    }
    throw new Error(`fixture: unexpected ${method} ${path}`)
  })
  vi.stubGlobal('fetch', fetchEdge)
})
afterEach(async () => {
  // Do not strand the actual mutation if any assertion fails while it is held.
  releaseSave(reply(stored))
  await act(async () => { await pendingSave })
  cleanup()
  client.clear()
  // The existing success indicator schedules a 2s reset without an unmount
  // cancellation. Drain that real callback on the controlled external clock,
  // rather than leaving a real timer alive past this file's teardown.
  await tick(2000)
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  vi.unstubAllGlobals()
  vi.useRealTimers()
})
async function renderSection() {
  const view = render(<QueryClientProvider client={client}><PerformanceSection /></QueryClientProvider>)
  await tick()
  // numberRow renders a text input (inputMode="numeric"), so jest-dom reads
  // the string value; the property pinned is the same: the field shows the
  // configured 4.
  expect(screen.getByLabelText('Max parallel agents')).toHaveValue('4')
  return view
}

/** The Save-bar render: the shell supplies the one password prompt (FR-026). */
async function renderSectionWithShell() {
  const prompts: string[][] = []
  const requestPassword = vi.fn(async (labels: string[]) => {
    prompts.push(labels)
    return 'reauth-tok'
  })
  const { SettingsShellContext } = await loadShellContext()
  const view = render(
    <QueryClientProvider client={client}>
      <SettingsShellContext.Provider
        value={{
          announce: () => {},
          setDraftCount: () => {},
          offerRestart: () => {},
          refreshPendingRestart: () => {},
          requestPassword,
          saveBarVisible: false,
          setSaveBarVisible: () => {},
        }}
      >
        <PerformanceSection />
      </SettingsShellContext.Provider>
    </QueryClientProvider>,
  )
  await tick()
  expect(screen.getByLabelText('Max parallel agents')).toHaveValue('4')
  return { view, prompts, requestPassword }
}

describe('PerformanceSection — no tools-on-demand control after the removal (order 48)', () => {
  it('S-44: Limits loads the real retained control and shows no Load tools on demand switch', async () => {
    await renderSection()
    expect(screen.queryByText(/load tools on demand/i)).not.toBeInTheDocument()
  })

  it('S-44: confirms the exact retained-field save, waits for its ACK, then clears the draft and shows the acknowledged value', async () => {
    const { prompts } = await renderSectionWithShell()
    // FR-010: the change is a draft on the Save bar — no debounce, no
    // confirm dialog, nothing sent. (The file runs fake timers, so waiting
    // goes through tick(), never RTL's real-interval findBy* queries.)
    fireEvent.change(screen.getByLabelText('Max parallel agents'), { target: { value: '8' } })
    await tick()
    expect(screen.getByText(/1 unsaved change/)).toBeInTheDocument()
    expect(writes).toEqual([])

    fireEvent.click(screen.getByRole('button', { name: /save changes/i }))
    // FR-026: exactly one prompt, listing the password-marked row by its
    // visible label (the Limits move table marks PUT /performance).
    await tick()
    expect(prompts).toEqual([['Max parallel agents']])
    await tick()
    expect(writes).toHaveLength(1)
    // FR-015/C-22 row 2: only the retained field is sent — no tools_on_demand,
    // no other member (the consent token travels as the client call's second
    // argument, not in the body).
    expect.soft(writes).toEqual([{ max_parallel_agents: 8 }])
    // While the reply is held, nothing acknowledges the save.
    expect(screen.queryByText('Saved')).not.toBeInTheDocument()
    expect(screen.getByText(/1 unsaved change/)).toBeInTheDocument()
    stored = { ...SETTINGS, max_parallel_agents: 8, effective_max_parallel_agents: 8 }
    releaseSave(reply(stored))
    await tick()
    // ACK observables that belong to the SECTION: the draft clears and the
    // resolved-value panel refetches to the acknowledged value. The bar's
    // 'Saved' flash is the shell's FR-018 signal (saveBar.counting.test);
    // this harness mounts the section with only the prompt seam, no bar UI.
    expect(screen.queryByText(/unsaved change/)).not.toBeInTheDocument()
    expect(screen.getByText(/Currently in use: 8 parallel agents/)).toBeInTheDocument()
    expect(screen.getByLabelText('Max parallel agents')).toHaveValue('8')
    expect(writes).toHaveLength(1)
    expect(useUiStore.getState().toasts.filter((toast) => toast.variant === 'error')).toEqual([])
  })
})
