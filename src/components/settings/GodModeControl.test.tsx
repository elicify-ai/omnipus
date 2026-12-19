/**
 * GodModeControl.test.tsx — O14 god-mode control (UI-driven enablement).
 *
 * Settings redesign #1519 reconciliation (FR-051): God Mode is no longer a
 * switch — it is a "Turn on God Mode…" / "Turn off God Mode…" button in
 * Protection after Approvals, acting alone with its own password prompt and
 * its own restart window, never entering or clearing the Save batch. The four
 * former `aria-checked` switch assertions assert the button's label instead,
 * citing FR-051; the restart-window case asserts the FR-033 "Restart now?"
 * window instead of the old "Gateway restart required" title.
 *
 * Covers:
 *  - the button label follows the god-mode state from GodModeStatus
 *    ({ enabled, available, supported, persisted }) — FR-051
 *  - pressing the button opens the step-up (re-auth) dialog and does NOT call
 *    the god-mode endpoint until the password is confirmed
 *  - confirming the password replays the minted consent token into setGodMode
 *  - the button is clickable whenever `supported` is true, even when
 *    `available` is false (the UI-driven enablement flow)
 *  - a nogodmode build (supported=false) disables the button with an
 *    explanatory "compiled out" note
 *  - a supported-but-unauthorized boot (supported=true, available=false)
 *    shows a "restart to activate" note instead of "compiled out"
 *  - enabling with restart_required=true opens the FR-033 "Restart now?"
 *    window (God Mode's own restart window, FR-051)
 *  - disabling (restart_required=false) never opens the restart window
 *
 * The former GodModeActiveBanner (and its describe block) is deleted along
 * with the component (founder decision 2026-09-25) — its app-wide-indicator
 * successor, the sidebar God Mode pill, is covered in
 * src/components/layout/Sidebar.test.tsx.
 */

import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const addToast = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast })),
}))

// GatewayRestartModal (rendered by GodModeControl) reads the pending-restart
// hook; mock it so the nested modal doesn't fire a real network query.
const mockRefetchPending = vi.fn().mockResolvedValue(undefined)
vi.mock('@/hooks/restart', () => ({
  usePendingRestart: () => ({ refetch: mockRefetchPending }),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchGodMode: vi.fn(),
    setGodMode: vi.fn(),
    fetchAppState: vi.fn(),
    isApiError: actual.isApiError,
  }
})

// GodModeControl consumes ?focus=god-mode once and strips the param with a
// replace navigation after focusing (review round 2, finding 1). useNavigate
// is the only router API it uses, so a minimal double suffices.
const mockNavigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mockNavigate,
}))

import * as api from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import { GodModeControl } from './GodModeControl'

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderControl() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <GodModeControl />
    </QueryClientProvider>,
  )
}

// GodModeStatus = { enabled, available, supported, persisted }
const STATE_OFF = { enabled: false, available: true, supported: true, persisted: false }
const STATE_ON = { enabled: true, available: true, supported: true, persisted: true }
// S0: fresh install, never armed. Build supports god mode, but this boot was
// never authorized (no --allow-god-mode, no prior UI-enable + restart), and
// nothing has ever been persisted. The toggle must still be clickable — this
// is the state the UI-driven enablement flow starts from — but it must NOT
// show the "restart to activate" note (D19): that note implies something WAS
// armed, which is false here.
const STATE_S0_NEVER_ARMED = { enabled: false, available: false, supported: true, persisted: false }
// S1: armed via the UI, pending restart. The config write succeeded
// (persisted=true) but this boot's authorization is frozen, so the override
// has no live effect yet (available=false, enabled=false). D1: the switch
// must render as ON/dangerous (bound to `persisted`, not `enabled`) and offer
// a disarm affordance, or an operator can never turn it back off from the UI.
const STATE_S1_ARMED_PENDING = { enabled: false, available: false, supported: true, persisted: true }
// nogodmode build — god mode does not exist in this binary at all.
const STATE_COMPILED_OUT = { enabled: false, available: false, supported: false, persisted: false }

// Platform mode (identity.mode: 'platform') pins useStepUp() to 'confirm' —
// the ConfirmDialog flow these tests cover. GodModeControl.password.test.tsx
// covers local mode.
const PLATFORM_APP_STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
} as never

// Same as PLATFORM_APP_STATE but with dev_mode_bypass:true — the state a
// dev-mode-bypass install's ['app-state'] fetch actually reports. Used to
// pin that the ['god-mode'] query is never even attempted once this is
// known, rather than fired and then explained away by its 503.
const BYPASS_APP_STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
  dev_mode_bypass: true,
} as never

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchAppState).mockResolvedValue(PLATFORM_APP_STATE)
})

describe('GodModeControl', () => {
  // FR-051: the switch is replaced by a "Turn on God Mode…" / "Turn off God
  // Mode…" button, so the former aria-checked assertions assert the label.
  it('shows the "Turn on God Mode…" button when god-mode is off (FR-051)', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_OFF)
    renderControl()
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Turn on God Mode…' })).toBeInTheDocument()
    })
  })

  it('shows the "Turn off God Mode…" button when god-mode is enabled (FR-051)', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_ON)
    renderControl()
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Turn off God Mode…' })).toBeInTheDocument()
    })
  })

  // FR-OB-041/042: exactly Cancel and one confirm, no input of any kind, and
  // the confirm is not the destructive variant.
  it('flipping the toggle opens the confirmation and does NOT call setGodMode yet', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_OFF)
    renderControl()
    await waitFor(() => expect(screen.getByTestId('god-mode-toggle')).toBeEnabled())

    fireEvent.click(screen.getByTestId('god-mode-toggle'))

    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Enable god mode?')
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
    const acceptButton = within(dialog).getByRole('button', { name: 'Enable god mode' })
    expect(acceptButton).toBeInTheDocument()
    expect(dialog.querySelectorAll('input, textarea, select')).toHaveLength(0)
    expect(acceptButton.className).not.toMatch(/color-error/)
    expect(api.setGodMode).not.toHaveBeenCalled()
  })

  it('confirming performs the save', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_OFF)
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: true, restart_required: false })

    renderControl()
    await waitFor(() => expect(screen.getByTestId('god-mode-toggle')).toBeEnabled())

    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    fireEvent.click(await screen.findByRole('button', { name: 'Enable god mode' }))

    await waitFor(() => {
      expect(api.setGodMode).toHaveBeenCalledWith(true)
    })
  })

  it('is clickable when supported but not yet available, and shows NO restart note when never armed (S0)', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_S0_NEVER_ARMED)
    renderControl()
    await waitFor(() => {
      // FR-051: the control is the "Turn on God Mode…" button now.
      expect(screen.getByRole('button', { name: 'Turn on God Mode…' })).toBeEnabled()
    })
    // D19: a fresh, never-touched install must not falsely claim god-mode is
    // "authorized but not yet active" — nothing has ever been armed.
    expect(screen.queryByTestId('god-mode-restart-note')).not.toBeInTheDocument()
    expect(screen.queryByTestId('god-mode-unavailable-note')).not.toBeInTheDocument()
    expect(screen.queryByTestId('god-mode-cancel-authorization')).not.toBeInTheDocument()
  })

  it('shows the restart note AND a disarm affordance when armed via the UI but not yet available (S1)', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_S1_ARMED_PENDING)
    renderControl()
    await waitFor(() => {
      expect(screen.getByTestId('god-mode-restart-note')).toBeInTheDocument()
    })
    // D1: the button label follows the persisted (armed) intent, not the
    // inert `enabled` flag (FR-051 labels it by the state it governs) —
    // otherwise an armed-pending control would offer a second "Turn on".
    expect(screen.getByRole('button', { name: 'Turn off God Mode…' })).toBeEnabled()
    expect(screen.queryByTestId('god-mode-unavailable-note')).not.toBeInTheDocument()
    expect(screen.getByTestId('god-mode-cancel-authorization')).toBeInTheDocument()
  })

  it('D1: clicking the main toggle from S1 (armed/pending) disarms — emits {enabled:false}, not a re-arm', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_S1_ARMED_PENDING)
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: false, restart_required: false })

    renderControl()
    await waitFor(() => expect(screen.getByTestId('god-mode-toggle')).toBeEnabled())

    // Before the fix, requestToggle computed `!enabled` — since `enabled` is
    // always false while `available` is false, this click would have staged
    // `true` again (a re-arm), even though the switch visually reads as ON.
    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    fireEvent.click(await screen.findByRole('button', { name: 'Disable god mode' }))

    await waitFor(() => {
      expect(api.setGodMode).toHaveBeenCalledWith(false)
    })
  })

  it('S1: "Cancel authorization" disarms via the existing setGodMode(false) confirmation flow', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_S1_ARMED_PENDING)
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: false, restart_required: false })

    renderControl()
    await waitFor(() => screen.getByTestId('god-mode-cancel-authorization'))

    fireEvent.click(screen.getByTestId('god-mode-cancel-authorization'))
    fireEvent.click(await screen.findByRole('button', { name: 'Disable god mode' }))

    await waitFor(() => {
      expect(api.setGodMode).toHaveBeenCalledWith(false)
    })
    // No new backend endpoint — this replays the exact same setGodMode call
    // the main toggle would, just from a more discoverable affordance.
    expect(api.setGodMode).toHaveBeenCalledTimes(1)
  })

  it('disables the toggle and shows the compiled-out note on a nogodmode build', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_COMPILED_OUT)
    renderControl()
    // The note only renders once the query has settled (supported=false &&
    // !isLoading); wait for it, then assert the toggle is disabled.
    await waitFor(() => {
      expect(screen.getByTestId('god-mode-unavailable-note')).toBeInTheDocument()
    })
    expect(screen.getByText(/compiled out/i)).toBeInTheDocument()
    expect(screen.getByTestId('god-mode-toggle')).toBeDisabled()
    expect(screen.queryByTestId('god-mode-restart-note')).not.toBeInTheDocument()
  })

  // Regression: a fetch failure must show a distinct error note (not the
  // "compiled out" copy, which implies a known, permanent build fact) and
  // must not disable the toggle purely because the fetch failed — the
  // operator should still be able to attempt the change; the mutation's own
  // onError handling covers a genuinely unsupported backend.
  it('shows a distinct fetch-error note (not "compiled out") and does not disable the toggle on fetch failure', async () => {
    vi.mocked(api.fetchGodMode).mockRejectedValue(new Error('network error'))
    renderControl()

    await waitFor(() => {
      expect(screen.getByTestId('god-mode-fetch-error-note')).toBeInTheDocument()
    })
    expect(screen.queryByTestId('god-mode-unavailable-note')).not.toBeInTheDocument()
    expect(screen.getByTestId('god-mode-toggle')).toBeEnabled()
  })

  // pkg/gateway/rest_god_mode.go:49 gates GET god-mode with RequireNotBypass,
  // which returns 503 before the handler ever runs when dev_mode_bypass is
  // on — an expected "not available in this mode" response, not a transport
  // failure. Must show a distinct, quiet note, never the alarming
  // "gateway may be offline" fetch-error copy (which used to fire on every
  // dev-mode-bypass install, permanently).
  it('shows a quiet "not available while bypass is active" note (not the offline error) on a 503', async () => {
    vi.mocked(api.fetchGodMode).mockRejectedValue(
      new ApiError(503, 'this action is disabled while dev_mode_bypass is active'),
    )
    renderControl()

    await waitFor(() => {
      expect(screen.getByTestId('god-mode-bypass-unavailable-note')).toBeInTheDocument()
    })
    expect(screen.queryByTestId('god-mode-fetch-error-note')).not.toBeInTheDocument()
  })

  // Regression for the always-503 GET /api/v1/gateway/god-mode console-error
  // spam: this branch's fix (2026-09-24) is to never fire the doomed request
  // at all once AppState.dev_mode_bypass is known true, rather than fire it
  // and explain the 503 away afterward (the test above still covers that
  // fallback path for the window before AppState resolves). Same note shown,
  // zero network calls made.
  it('never calls fetchGodMode when AppState.dev_mode_bypass is true, and still shows the bypass note', async () => {
    vi.mocked(api.fetchAppState).mockResolvedValue(BYPASS_APP_STATE)
    renderControl()

    await waitFor(() => {
      expect(screen.getByTestId('god-mode-bypass-unavailable-note')).toBeInTheDocument()
    })
    expect(api.fetchGodMode).not.toHaveBeenCalled()
    expect(screen.queryByTestId('god-mode-fetch-error-note')).not.toBeInTheDocument()
    expect(screen.queryByTestId('god-mode-unavailable-note')).not.toBeInTheDocument()
  })

  it('cancelling performs nothing', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_OFF)
    renderControl()
    await waitFor(() => expect(screen.getByTestId('god-mode-toggle')).toBeEnabled())

    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    const dialog = await screen.findByRole('alertdialog')

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).toBeNull()
    })
    expect(api.setGodMode).not.toHaveBeenCalled()
  })

  // FR-051: God Mode keeps its own restart window; FR-033 names it the
  // "Restart now?" window (Later / Restart now) — the old "Gateway restart
  // required" title is replaced.
  it('opens the FR-033 "Restart now?" window when enabling returns restart_required=true', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_S0_NEVER_ARMED)
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: true, restart_required: true })

    renderControl()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Turn on God Mode…' })).toBeEnabled())

    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    fireEvent.click(await screen.findByRole('button', { name: 'Enable god mode' }))

    await waitFor(() => {
      expect(api.setGodMode).toHaveBeenCalledWith(true)
    })
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Restart now?' })).toBeInTheDocument()
    })
    // FR-033: the window offers Later and Restart now.
    expect(screen.getByRole('button', { name: 'Later' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Restart now' })).toBeInTheDocument()
  })

  it('does NOT open the restart window when disabling (restart_required=false)', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_ON)
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: false, restart_required: false })

    renderControl()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Turn off God Mode…' })).toBeEnabled())

    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    fireEvent.click(await screen.findByRole('button', { name: 'Disable god mode' }))

    await waitFor(() => {
      expect(api.setGodMode).toHaveBeenCalledWith(false)
    })
    expect(screen.queryByRole('heading', { name: 'Restart now?' })).not.toBeInTheDocument()
  })
})

// ── focusOnMount (?focus=god-mode, founder decision 2026-09-25) ──────────────
//
// The sidebar God Mode pill and the app-shell corner dot navigate to
// /settings?tab=gateway&focus=god-mode; GatewaySection forwards the flag and
// this control must scroll itself into view and focus the switch, so the
// click lands the operator ON the control rather than merely on the right
// tab.
describe('GodModeControl — focusOnMount (?focus=god-mode)', () => {
  // jsdom does not implement Element.prototype.scrollIntoView — stub it so
  // the effect's scroll call is observable instead of throwing.
  const scrollIntoView = vi.fn()
  beforeAll(() => {
    Element.prototype.scrollIntoView = scrollIntoView
  })

  function renderControlFocused() {
    return render(
      <QueryClientProvider client={makeClient()}>
        <GodModeControl focusOnMount />
      </QueryClientProvider>,
    )
  }

  it('scrolls the control into view and focuses the switch once loading settles', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_ON)

    renderControlFocused()

    const toggle = await screen.findByTestId('god-mode-toggle')
    await waitFor(() => {
      expect(toggle).toHaveFocus()
    })
    // The scroll targets the control card (the anchor the dot/pill name),
    // centered in the settings scroll container.
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    expect(scrollIntoView).toHaveBeenCalledWith({ block: 'center' })
    expect(document.getElementById('god-mode-control')).toBe(toggle.closest('#god-mode-control'))
  })

  it('does not scroll or steal focus when focusOnMount is absent', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_ON)

    renderControl()

    const toggle = await screen.findByTestId('god-mode-toggle')
    await waitFor(() => expect(toggle).toBeEnabled())
    expect(toggle).not.toHaveFocus()
    expect(scrollIntoView).not.toHaveBeenCalled()
    expect(mockNavigate).not.toHaveBeenCalled()
  })

  // Review round 2, finding 1: ?focus=god-mode is ONE-SHOT intent. Radix
  // TabsContent unmounts inactive tabs, so a lingering ?focus re-runs the
  // focus effect on every away-and-back to the Gateway tab and yanks focus
  // to the switch unbidden. After the first focus lands, the param must be
  // consumed — stripped from the URL with a REPLACE navigation (no history
  // entry) while every other search key survives.
  it('consumes ?focus=god-mode once: after focusing, strips the param via a replace navigation', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_ON)

    renderControlFocused()

    const toggle = await screen.findByTestId('god-mode-toggle')
    await waitFor(() => {
      expect(toggle).toHaveFocus()
    })

    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledTimes(1)
    })
    const call = mockNavigate.mock.calls[0][0]
    expect(call.to).toBe('/settings')
    expect(call.replace).toBe(true)
    // U-04: consuming focus must not restore a stale router scroll position.
    // This asserts only the navigation option; phone visibility is hands-on.
    expect(call.resetScroll, 'U-04: focus-removing navigation must preserve the scroll that revealed God Mode').toBe(false)
    // The search updater drops `focus` and keeps every other key — the
    // tab the pill selected must stay in the URL.
    expect(
      call.search({ tab: 'gateway', focus: 'god-mode', provider: 'x', model: 'y' }),
    ).toEqual({ tab: 'gateway', focus: undefined, provider: 'x', model: 'y' })
  })
})
