/**
 * GodModeControl — CHECK round S row RS-F11 (Settings #1519 lane B test
 * author). The F11 fix: while a Save bar is visible, a god-mode change is
 * announced through the page's live region instead of raising a toast (on a
 * phone the toast covered the Save bar and swallowed taps on Discard for its
 * five seconds). Two cases, exactly the handed-over pair:
 *   - dirty form (bar visible): NO toast, the announcement speaks;
 *   - clean form (no bar): the toast as before.
 *
 * Real control and ConfirmDialog flow; only the shell context and the HTTP
 * edge are controlled. Gap closure over release code — a red run against the
 * release is NOT the expected result here.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const addToast = vi.fn()
vi.mock('@/store/ui', () => ({
  // GodModeControl both calls the hook and reads useUiStore.getState() for
  // its toast watcher (GodModeControl.tsx:253), so the mock needs both.
  useUiStore: Object.assign(vi.fn(() => ({ addToast })), {
    getState: () => ({ toasts: [], removeToast: () => {} }),
  }),
}))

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

const mockNavigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => mockNavigate }))

import * as api from '@/lib/api'
import { GodModeControl } from './GodModeControl'
import { SettingsShellContext } from './SettingsShellContext'

const STATE_OFF = { enabled: false, available: true, supported: true, persisted: false }
const PLATFORM_APP_STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
} as never

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderControl(saveBarVisible: boolean, announce: (message: string) => void) {
  render(
    <SettingsShellContext.Provider value={{
      announce, setDraftCount: () => {}, offerRestart: () => {}, refreshPendingRestart: () => {},
      requestPassword: async () => null, saveBarVisible, setSaveBarVisible: () => {},
    }}>
      <QueryClientProvider client={makeClient()}>
        <GodModeControl />
      </QueryClientProvider>
    </SettingsShellContext.Provider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchAppState).mockResolvedValue(PLATFORM_APP_STATE)
  vi.mocked(api.fetchGodMode).mockResolvedValue(STATE_OFF)
})

describe('GodModeControl — RS-F11 announce branch', () => {
  it('a dirty form (Save bar visible): no toast, the live region announces the change', async () => {
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: true, restart_required: false })
    const announce = vi.fn()
    renderControl(true, announce)

    await waitFor(() => expect(screen.getByTestId('god-mode-toggle')).toBeEnabled())
    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    fireEvent.click(await screen.findByRole('button', { name: 'Enable god mode' }))

    await waitFor(() => expect(api.setGodMode).toHaveBeenCalledWith(true))
    await waitFor(() => expect(announce).toHaveBeenCalledWith('God-mode enabled'))
    expect(addToast, 'F11: while the Save bar shows, no toast covers it').not.toHaveBeenCalled()
  })

  it('a clean form (no Save bar): the toast is raised as before', async () => {
    vi.mocked(api.setGodMode).mockResolvedValue({ enabled: true, restart_required: false })
    const announce = vi.fn()
    renderControl(false, announce)

    await waitFor(() => expect(screen.getByTestId('god-mode-toggle')).toBeEnabled())
    fireEvent.click(screen.getByTestId('god-mode-toggle'))
    fireEvent.click(await screen.findByRole('button', { name: 'Enable god mode' }))

    await waitFor(() => expect(api.setGodMode).toHaveBeenCalledWith(true))
    await waitFor(() => {
      expect(addToast).toHaveBeenCalledWith(expect.objectContaining({ message: 'God-mode enabled' }))
    })
    expect(announce, 'F11: without the bar the page need not announce; the toast speaks').not.toHaveBeenCalled()
  })
})
