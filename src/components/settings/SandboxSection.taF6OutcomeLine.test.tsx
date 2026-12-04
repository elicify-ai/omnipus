/**
 * SandboxSection — the Save outcome line after a corrected refusal
 * (Settings #1519 lane B; CHECK round S row RS-F6-RESET, FR-015a + FR-020).
 *
 * Sequence from the handed-over row: a new path is refused and recovered
 * into its Add input, the person clears that input (the refusal no longer
 * applies), stages another path, and Saves a change that needs a restart.
 * The Save bar's outcome line for that Save — the warning
 * "Saved, but not in use yet. Restart the gateway to apply it." — must show:
 * correcting an earlier refusal never hides a LATER Save's outcome.
 *
 * Real editor, Save bar, shell password prompt and mutation; only the HTTP
 * API edge is controlled by promise barriers, never the outcome handlers
 * (same boundary as SandboxSection.request-ownership.office.test.tsx).
 * Oracle: FR-015a (recovered input is not an unsaved change), FR-020
 * (a 2xx carrying requires_restart: true is "saved, but not in use").
 */
import { act, type ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { SandboxSection } from './SandboxSection'
import { SettingsShellContext } from './SettingsShellContext'
import { useSavePasswordPrompt } from './useSavePasswordPrompt'
import { ApiError, fetchAppState, fetchSandboxConfig, fetchSandboxStatus, reAuth, updateSandboxConfig } from '@/lib/api'
import type { AppState, SandboxConfigResponse, SandboxStatus } from '@/lib/api'
import { deferred } from '../../../tests/chat-history-paging/fixtures'

vi.mock('@/lib/api', async importOriginal => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchAppState: vi.fn(), fetchSandboxConfig: vi.fn(), fetchSandboxStatus: vi.fn(),
  reAuth: vi.fn(), updateSandboxConfig: vi.fn(),
}))

const SAVED = '/srv/ta-f6/saved'
const REFUSED = '/srv/ta-f6/refused'
const VALID = '/srv/ta-f6/accepted'
const REASON = `Path ${REFUSED} was refused for this Save.`
const CONFIG: SandboxConfigResponse = {
  mode: 'permissive', allowed_paths: [SAVED], ssrf: { allow_internal: [] }, requires_restart: false,
}
const STATUS: SandboxStatus = {
  backend: 'landlock', available: true, kernel_level: true, policy_applied: true,
  seccomp_enabled: true, bind_ports_count: 0,
}

function SaveShell({ children }: { children: ReactNode }) {
  const { requestPassword, dialog } = useSavePasswordPrompt()
  return <SettingsShellContext.Provider value={{
    announce: () => {}, setDraftCount: () => {}, offerRestart: () => {}, refreshPendingRestart: () => {},
    requestPassword, saveBarVisible: false, setSaveBarVisible: () => {},
  }}>{children}{dialog}</SettingsShellContext.Provider>
}

async function mountEditor() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const view = render(<QueryClientProvider client={client}><SaveShell><SandboxSection /></SaveShell></QueryClientProvider>)
  await screen.findByText(SAVED)
  await waitFor(() => expect(vi.mocked(fetchAppState).mock.results).toHaveLength(1))
  return { close: () => { view.unmount(); client.clear() } }
}

async function stage(path: string) {
  const input = await screen.findByRole('textbox', { name: 'New allowed path' })
  fireEvent.change(input, { target: { value: path } })
  fireEvent.click(screen.getByRole('button', { name: 'Add path' }))
  expect(screen.getByRole('button', { name: `Delete path ${path}` })).toBeVisible()
  return input
}

async function openSave(labels = ['Allowed folders']) {
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  const dialog = await screen.findByRole('dialog', { name: 'Confirm your password' })
  expect(within(dialog).getByTestId('reauth-items').textContent).toBe(labels.join(''))
  return dialog
}

async function confirm(dialog: HTMLElement) {
  fireEvent.change(within(dialog).getByLabelText('Password'), { target: { value: 'ta-f6-consent' } })
  fireEvent.click(within(dialog).getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Confirm your password' })).toBeNull())
}

function addArea() {
  const input = screen.getByRole('textbox', { name: 'New allowed path' })
  const area = input.parentElement?.parentElement
  expect(area, 'the recovered Add input with its own error').toBeInstanceOf(HTMLElement)
  return area as HTMLElement
}

beforeEach(() => {
  vi.resetAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  vi.mocked(fetchAppState).mockResolvedValue({
    onboarding_complete: true, identity: { mode: 'local', edition: 'core', signed_in: true },
  } as AppState)
  vi.mocked(fetchSandboxStatus).mockResolvedValue(STATUS)
  vi.mocked(fetchSandboxConfig).mockResolvedValue(CONFIG)
  vi.mocked(reAuth)
    .mockResolvedValueOnce({ verified: true, token: 'ta-f6-consent-A', expires_in: 300 })
    .mockResolvedValueOnce({ verified: true, token: 'ta-f6-consent-B', expires_in: 300 })
})

describe('SandboxSection — a corrected refusal never hides the next Save outcome (RS-F6-RESET)', () => {
  it('refuse, clear the recovered input, add another path, Save a restart-needed change: the warning line shows', async () => {
    const first = deferred<SandboxConfigResponse>()
    const savedRestartNeeded: SandboxConfigResponse = {
      ...CONFIG, allowed_paths: [SAVED, VALID], requires_restart: true,
    }
    vi.mocked(updateSandboxConfig).mockImplementationOnce(() => first.promise).mockResolvedValueOnce(savedRestartNeeded)
    const editor = await mountEditor()
    try {
      // 1. The first Save refuses the new draft; FR-015a recovers it into
      //    the Add input with the server's reason under it.
      await stage(REFUSED)
      await confirm(await openSave())
      await waitFor(() => expect(updateSandboxConfig).toHaveBeenCalledTimes(1))
      expect(vi.mocked(updateSandboxConfig).mock.calls[0]).toEqual([{ allowed_paths: [SAVED, REFUSED] }, 'ta-f6-consent-A'])
      await act(async () => { first.reject(new ApiError(400, `allowed_paths[1]: ${REASON}`)) })
      await waitFor(() => {
        expect(within(addArea()).getByText(REASON, { exact: false })).toBeVisible()
      })
      const recovered = screen.getByRole('textbox', { name: 'New allowed path' }) as HTMLInputElement
      expect(recovered).toHaveValue(REFUSED)

      // 2. The person corrects the refusal: the recovered input is cleared.
      fireEvent.change(recovered, { target: { value: '' } })
      expect(recovered).toHaveValue('')

      // 3. A different path is staged and Saved; the reply says it is stored
      //    but needs a restart (FR-020 outcome 1: 2xx with
      //    requires_restart: true).
      await stage(VALID)
      await confirm(await openSave())
      await waitFor(() => expect(updateSandboxConfig).toHaveBeenCalledTimes(2))
      expect(vi.mocked(updateSandboxConfig).mock.calls[1]).toEqual([{ allowed_paths: [SAVED, VALID] }, 'ta-f6-consent-B'])

      // 4. THIS Save's outcome line shows: the restart-needed warning.
      expect(await screen.findByText('Saved, but not in use yet. Restart the gateway to apply it.')).toBeVisible()
    } finally { editor.close() }
  })
})
