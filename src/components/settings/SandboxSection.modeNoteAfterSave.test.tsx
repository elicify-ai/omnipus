// FR-020, FR-033: the note under Sandbox mode after a Save. The list of
// changes that wait for a restart is read again after the Save. Until that
// answer is here, the page cannot know that a start option outranks the saved
// mode, so it must not say so. Real Settings screen; HTTP edge only.
import { expect, it } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PendingRestartEntry, SandboxConfigResponse } from '@/lib/api'
import { heldG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const PENDING = '/config/pending-restart'
const PATH = '/security/sandbox-config'
const RESTART = /Restart required/
const OUTRANKED = /was started with a mode that outranks the saved one/

const config = (over: Partial<SandboxConfigResponse> = {}): SandboxConfigResponse => ({
  mode: 'enforce', applied_mode: 'enforce', filesystem_model: 'confined', auto_approve: false,
  allowed_paths: [], ssrf: { enabled: true, allow_internal: [] }, requires_restart: false, ...over,
})
// A dialog makes the row behind it inert, so the note is also found hidden.
const note = () => within(document.querySelector<HTMLElement>('[data-settings-row="sandbox-mode"]')!).queryByRole('status', { hidden: true })

/** Chooses an option and saves it; every read of the list after the Save is held until released. */
async function saveWithHeldList(before: SandboxConfigResponse, after: SandboxConfigResponse, ...radios: string[]) {
  const t = transportG1()
  t.defaults[PATH] = before
  const held = heldG1()
  let list: PendingRestartEntry[] | null = []
  t.on('PUT', PATH, () => {
    t.defaults[PATH] = after
    t.on('GET', PENDING, async () => { await held.promise; return list ? jsonG1(list) : jsonG1({ error: 'the list cannot be read' }, 500) })
    return jsonG1({ ...after, saved: true })
  })
  const view = open('sandbox')
  await screen.findByRole('radio', { name: radios[0] })
  await waitFor(() => expect(view.client.getQueryState(['pending-restart'])?.status, 'instrument: the list was read once before the Save').toBe('success'))
  for (const name of radios) await userEvent.click(screen.getByRole('radio', { name }))
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await waitFor(() => expect(t.writes(PATH)).toHaveLength(1))
  await waitFor(() => expect(view.client.getQueryState(['pending-restart'])?.fetchStatus, 'instrument: the list is being read again').toBe('fetching'))
  return {
    answerList: async (entries: PendingRestartEntry[]) => {
      list = entries
      await act(async () => { held.resolve(jsonG1([])) })
      await waitFor(() => expect(view.client.getQueryState(['pending-restart'])?.fetchStatus).toBe('idle'))
      expect(view.client.getQueryData(['pending-restart'])).toEqual(entries)
    },
    failList: async () => {
      list = null
      await act(async () => { held.resolve(jsonG1([])) })
      await waitFor(() => expect(view.client.getQueryState(['pending-restart'])?.status, 'instrument: the list could not be read').toBe('error'))
    },
  }
}

it('right after Later, before the list is read again, the note asks for a restart and names no start option', async () => {
  const s = await saveWithHeldList(config(), config({ mode: 'permissive', requires_restart: true }), 'Sandbox mode: Permissive')
  const offer = await screen.findByRole('dialog', { name: 'Restart now?' })
  await userEvent.click(within(offer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  expect(note()).toHaveTextContent('Saved mode is permissive but the gateway is currently running with enforce.')
  expect.soft(note()).not.toHaveTextContent(OUTRANKED)
  expect.soft(note()).toHaveTextContent(RESTART)

  await s.answerList([{ key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'permissive', reason: 'restart_required' }])
  expect(note()).toHaveTextContent(RESTART)
  expect(note()).not.toHaveTextContent(OUTRANKED)
})

it('once the list read after the Save does not name the mode, the note says that a start option outranks it', async () => {
  const s = await saveWithHeldList(config(), config({ mode: 'permissive' }), 'Sandbox mode: Permissive')
  await s.answerList([])
  await waitFor(() => expect(note()).toHaveTextContent(OUTRANKED))
  expect(note()).not.toHaveTextContent(RESTART)
})

it('saving another setting does not change a note that already says a start option outranks the mode', async () => {
  const s = await saveWithHeldList(
    config({ mode: 'permissive' }),
    config({ mode: 'permissive', filesystem_model: 'open' }),
    'Filesystem model: Open',
  )
  expect(note()).toHaveTextContent(OUTRANKED)
  await s.answerList([{ key: 'sandbox.filesystem_model', applied_value: 'confined', persisted_value: 'open', reason: 'restart_required' }])
  expect(note()).toHaveTextContent(OUTRANKED)
})

it('when the answer says that no restart is needed, the note asks for none: before the list is read and when it cannot be read', async () => {
  const s = await saveWithHeldList(config(), config({ mode: 'permissive', requires_restart: false }), 'Sandbox mode: Permissive')
  const onlyBothModes = () => {
    expect(note()).toHaveTextContent('Saved mode is permissive but the gateway is currently running with enforce.')
    expect.soft(note()).not.toHaveTextContent(RESTART)
    expect.soft(note()).not.toHaveTextContent('Restart the gateway')
    // Only a list read after this Save can say why.
    expect.soft(note()).not.toHaveTextContent(OUTRANKED)
  }
  await waitFor(() => expect(note()).not.toBeNull())
  onlyBothModes()
  await s.failList()
  onlyBothModes()
})

it('a list read after the Save that names the mode still asks for a restart, whatever the answer said', async () => {
  const s = await saveWithHeldList(config(), config({ mode: 'permissive', requires_restart: false }), 'Sandbox mode: Permissive')
  await s.answerList([{ key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'permissive', reason: 'restart_required' }])
  await waitFor(() => expect(note()).toHaveTextContent(RESTART))
})

// The answer speaks for the whole Save: "restart needed" may be about file
// access alone.
const saveModeAndFiles = () => saveWithHeldList(
  config(), config({ mode: 'permissive', filesystem_model: 'open', requires_restart: true }),
  'Sandbox mode: Permissive', 'Filesystem model: Open',
)
const FILES = { key: 'sandbox.filesystem_model', applied_value: 'confined', persisted_value: 'open', reason: 'restart_required' } as const
const MODE = { key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'permissive', reason: 'restart_required' } as const

it('mode and file access saved together: the note asks for no restart before the list is read, nor when it cannot be read', async () => {
  const s = await saveModeAndFiles()
  const noAdvice = () => {
    expect(note()).toHaveTextContent('Saved mode is permissive but the gateway is currently running with enforce.')
    expect.soft(note()).not.toHaveTextContent(RESTART)
    expect.soft(note()).not.toHaveTextContent('Restart the gateway')
    expect.soft(note()).not.toHaveTextContent(OUTRANKED)
  }
  await waitFor(() => expect(note()).not.toBeNull())
  noAdvice()
  await s.failList()
  noAdvice()
})

it('mode and file access saved together: a list that names only file access adds no restart advice for the mode', async () => {
  const s = await saveModeAndFiles()
  await s.answerList([FILES])
  await waitFor(() => expect(note()).toHaveTextContent(OUTRANKED))
  expect(note()).not.toHaveTextContent(RESTART)
})

it('mode and file access saved together: the note asks for a restart once the list names the mode', async () => {
  const s = await saveModeAndFiles()
  await s.answerList([MODE, FILES])
  await waitFor(() => expect(note()).toHaveTextContent(RESTART))
  expect(note()).toHaveTextContent('Restart the gateway for the change to take effect.')
})
