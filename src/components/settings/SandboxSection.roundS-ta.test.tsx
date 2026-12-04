/**
 * SandboxSection — test-author closures for CHECK round S rows on this file
 * (Settings #1519 lane B): RS-S06-WHY, RS-F6-CLEAR, RS-F5-NET.
 *
 * These close test GAPS: the production code is already in the release, so a
 * red run against the release is NOT the expected result; each test is
 * reported with the run it got.
 *
 * Oracles: spec S-06 (the card with the sandbox off "says the sandbox is off
 * and why" — its own words, not only server notes), FR-015a (a refusal that
 * names no single entry shows under the whole sandbox configuration), and
 * the S round fix list for F5 (every editor error line is role="alert").
 * Real editor, Save bar, shell password prompt and mutation; only the HTTP
 * edge is controlled (same boundary as SandboxSection.request-ownership.office.test.tsx).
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

const SAVED = '/srv/rounds-ta/saved'
const SAVED_ADDRESS = 'saved.rounds.internal'
const NEW_ADDRESS = 'new.rounds.internal'
const OTHER_ADDRESS = 'other.rounds.internal'
const CONFIG: SandboxConfigResponse = {
  mode: 'permissive', allowed_paths: [SAVED], ssrf: { allow_internal: [SAVED_ADDRESS] }, requires_restart: false,
}
const STATUS: SandboxStatus = {
  backend: 'landlock', available: true, kernel_level: true, policy_applied: true,
  seccomp_enabled: true, bind_ports_count: 0,
}
const STATUS_OFF_NO_NOTES: SandboxStatus = {
  backend: 'landlock', available: true, kernel_level: true, policy_applied: false,
  seccomp_enabled: true, bind_ports_count: 0, kernel_sandbox_active: false,
  mode: 'off', disabled_by: 'cli_flag', notes: [],
}

function SaveShell({ children }: { children: ReactNode }) {
  const { requestPassword, dialog } = useSavePasswordPrompt()
  return <SettingsShellContext.Provider value={{
    announce: () => {}, setDraftCount: () => {}, offerRestart: () => {}, refreshPendingRestart: () => {},
    requestPassword, saveBarVisible: false, setSaveBarVisible: () => {},
  }}>{children}{dialog}</SettingsShellContext.Provider>
}

async function mountEditor(status: SandboxStatus = STATUS) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // beforeEach seeds STATUS; a caller passing a different status must win,
  // so re-mock right before render (mountEditor previously ignored its
  // argument — RS-S06-WHY rendered the kernel line from the default).
  vi.mocked(fetchSandboxStatus).mockResolvedValue(status)
  const view = render(<QueryClientProvider client={client}><SaveShell><SandboxSection /></SaveShell></QueryClientProvider>)
  await screen.findByText(SAVED)
  await waitFor(() => expect(vi.mocked(fetchAppState).mock.results).toHaveLength(1))
  return { close: () => { view.unmount(); client.clear() } }
}

async function openSave(labels = ['Allowed folders']) {
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  const dialog = await screen.findByRole('dialog', { name: 'Confirm your password' })
  expect(within(dialog).getByTestId('reauth-items').textContent).toBe(labels.join(''))
  return dialog
}

async function confirm(dialog: HTMLElement) {
  fireEvent.change(within(dialog).getByLabelText('Password'), { target: { value: 'rounds-ta-consent' } })
  fireEvent.click(within(dialog).getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Confirm your password' })).toBeNull())
}

function configuration() {
  return screen.getByText('Sandbox configuration', { exact: true }).parentElement!
}

function expectAlertIn(scope: HTMLElement, text: string) {
  const shown = within(scope).getByText(text, { exact: false })
  expect(shown).toBeVisible()
  const owner = shown.closest('[role="alert"]')
  expect(owner, `the error line carrying "${text}" is announced (role="alert")`).not.toBeNull()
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
  vi.mocked(reAuth).mockResolvedValue({ verified: true, token: 'rounds-ta-consent', expires_in: 300 })
})

describe('SandboxSection — round S test-author closures', () => {
  it('RS-S06-WHY: with a notes-less status reply the card says the sandbox is off and why in its own words', async () => {
    const editor = await mountEditor(STATUS_OFF_NO_NOTES)
    try {
      expect(screen.getByText(/The sandbox is off, so the operating system does not restrict child processes\. Omnipus was started with --sandbox=off\./),
        'S-06: the card says the sandbox is off and why even when the server sends no notes').toBeVisible()
    } finally { editor.close() }
  })

  it('RS-F6-CLEAR: a configuration-scope refusal clears when its row is deleted and when the Add input is edited', async () => {
    const request = deferred<SandboxConfigResponse>()
    vi.mocked(updateSandboxConfig).mockImplementationOnce(() => request.promise)
    const editor = await mountEditor()
    try {
      await stageAndSaveRefusedUnnamed(request)
      const message = screen.getAllByText(/refused this Save/, { exact: false })[0]
      expect(message, 'instrument: the unnamed refusal shows under the whole configuration').toBeVisible()

      // Deleting any row must clear the configuration-scope message.
      fireEvent.click(screen.getByRole('button', { name: `Delete SSRF entry ${SAVED_ADDRESS}` }))
      await waitFor(() => {
        expect(screen.queryByText(/refused this Save/)).toBeNull()
      })

      // A second unnamed refusal, then editing the Add input clears it too.
      const second = deferred<SandboxConfigResponse>()
      vi.mocked(updateSandboxConfig).mockImplementationOnce(() => second.promise)
      const input = screen.getByRole('textbox', { name: 'New allowed path' })
      fireEvent.change(input, { target: { value: '/srv/rounds-ta/again' } })
      fireEvent.click(screen.getByRole('button', { name: 'Add path' }))
      await confirm(await openSave(['Allowed folders', 'Internal network addresses']))
      await waitFor(() => expect(updateSandboxConfig).toHaveBeenCalledTimes(2))
      await act(async () => { second.reject(new ApiError(400, 'The gateway refused this Save without naming an entry.')) })
      await waitFor(() => {
        expect(within(configuration()).getAllByText(/refused this Save/)[0]).toBeVisible()
      })
      fireEvent.change(screen.getByRole('textbox', { name: 'New allowed path' }), { target: { value: 'edited after the refusal' } })
      expect(screen.queryByText(/refused this Save/), 'editing the Add input clears the stale refusal').toBeNull()
    } finally { editor.close() }
  })

  it('RS-F5-NET: a refused network entry is announced under the Add input and under its row', async () => {
    // (a) A refused NEW network draft recovers into the Add input; the
    //     message under that input carries role="alert".
    const first = deferred<SandboxConfigResponse>()
    vi.mocked(updateSandboxConfig).mockImplementationOnce(() => first.promise)
    const editor = await mountEditor()
    try {
      const ssrfInput = screen.getByRole('textbox', { name: 'New SSRF allow entry' })
      fireEvent.change(ssrfInput, { target: { value: NEW_ADDRESS } })
      fireEvent.click(screen.getByRole('button', { name: 'Add SSRF entry' }))
      expect(screen.getByRole('button', { name: `Delete SSRF entry ${NEW_ADDRESS}` })).toBeVisible()
      await confirm(await openSave(['Internal network addresses']))
      await waitFor(() => expect(updateSandboxConfig).toHaveBeenCalledTimes(1))
      await act(async () => { first.reject(new ApiError(400, 'ssrf.allow_internal[1]: The new network entry was refused for this Save.')) })
      await waitFor(() => {
        expect((screen.getByRole('textbox', { name: 'New SSRF allow entry' }) as HTMLInputElement).value).toBe(NEW_ADDRESS)
      })
      const addArea = ssrfInput.parentElement?.parentElement as HTMLElement
      expectAlertIn(addArea, 'The new network entry was refused for this Save.')

      // (b) A refused ALREADY-SAVED network entry keeps its row with the
      //     reason; the message under that row carries role="alert". For the
      //     server to refuse a saved entry at all, the Save must carry the
      //     ssrf list — after (a)'s recovery the list equals its saved value
      //     and is no longer a pending change, so a bare second Save would
      //     not send it (one write per target with only the changed fields,
      //     FR-015). Part (b) therefore stages one more NEW entry (never
      //     refused): the list is then a changed draft that still holds the
      //     saved entry at index 0 — exactly the shape a saved-entry refusal
      //     describes. The staged folder change rides along.
      const second = deferred<SandboxConfigResponse>()
      vi.mocked(updateSandboxConfig).mockImplementationOnce(() => second.promise)
      const ssrfInput2 = screen.getByRole('textbox', { name: 'New SSRF allow entry' })
      fireEvent.change(ssrfInput2, { target: { value: OTHER_ADDRESS } })
      fireEvent.click(screen.getByRole('button', { name: 'Add SSRF entry' }))
      expect(screen.getByRole('button', { name: `Delete SSRF entry ${OTHER_ADDRESS}` })).toBeVisible()
      const pathInput = screen.getByRole('textbox', { name: 'New allowed path' })
      fireEvent.change(pathInput, { target: { value: '/srv/rounds-ta/second' } })
      fireEvent.click(screen.getByRole('button', { name: 'Add path' }))
      expect(screen.getByRole('button', { name: 'Delete path /srv/rounds-ta/second' })).toBeVisible()
      await confirm(await openSave(['Allowed folders', 'Internal network addresses']))
      await waitFor(() => expect(updateSandboxConfig).toHaveBeenCalledTimes(2))
      const secondBody = vi.mocked(updateSandboxConfig).mock.calls[1]?.[0] as SandboxConfigResponse
      expect(secondBody.ssrf?.allow_internal,
        'instrument: the second Save carries the ssrf list with the saved entry at index 0')
        .toEqual([SAVED_ADDRESS, OTHER_ADDRESS])
      await act(async () => { second.reject(new ApiError(400, 'ssrf.allow_internal[0]: The saved network entry was refused for this Save.')) })
      // The row error renders as <p role="alert" id="ssrf-entry-error-0">
      // beside the entry row inside the per-entry wrapper (SsrfEditor).
      await waitFor(() => {
        expect(document.getElementById('ssrf-entry-error-0')?.textContent)
          .toContain('The saved network entry was refused for this Save.')
      })
      const savedRow = document.getElementById('ssrf-entry-error-0')!.parentElement!
      expectAlertIn(savedRow, 'The saved network entry was refused for this Save.')
    } finally { editor.close() }
  })
})

describe('SandboxSection — RS-LOW S-03 read-error callout', () => {
  it('RS-LOW (S-03): a failed sandbox configuration read quotes the server cause, not the generic status line', async () => {
    vi.mocked(fetchSandboxConfig).mockRejectedValueOnce(
      new ApiError(500, 'sandbox configuration unreadable.', { body: JSON.stringify({ error: 'sandbox configuration unreadable.' }) }))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    const view = render(<QueryClientProvider client={client}><SaveShell><SandboxSection /></SaveShell></QueryClientProvider>)
    try {
      const callout = await screen.findByTestId('sandbox-config-error')
      expect(within(callout).getByText('The sandbox settings could not be loaded')).toBeVisible()
      // The ruled S-03 oracle: the cause quotes the gateway's JSON message,
      // with its own trailing full stop stripped — never the raw body and
      // never the generic fallback alone.
      expect(within(callout).getByText(/The gateway answered: "sandbox configuration unreadable"\./, { exact: false }),
        'S-03: the callout carries the quoted server cause').toBeVisible()
      expect(within(callout).queryByText('The gateway did not answer.'),
        'S-03: a server answer that exists is not replaced by the no-answer fallback').toBeNull()
    } finally { view.unmount(); client.clear() }
  })
})

async function stageAndSaveRefusedUnnamed(request: ReturnType<typeof deferred<SandboxConfigResponse>>) {
  const input = screen.getByRole('textbox', { name: 'New allowed path' })
  fireEvent.change(input, { target: { value: '/srv/rounds-ta/unnamed' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add path' }))
  await confirm(await openSave())
  await waitFor(() => expect(updateSandboxConfig).toHaveBeenCalledTimes(1))
  // FR-015a: a refusal that names no single entry (no list/index prefix, no
  // quoted path) shows under the whole sandbox configuration.
  await act(async () => { request.reject(new ApiError(400, 'The gateway refused this Save without naming an entry.')) })
  await waitFor(() => {
    expect(within(configuration()).getAllByText(/refused this Save/)[0]).toBeVisible()
  })
}
