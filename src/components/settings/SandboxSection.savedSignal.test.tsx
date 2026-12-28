// FR-018, FR-012, FR-020: a value saved back to the running one leaves the
// pending-restart list. "Saved at" stays, and the form counts no unsaved
// change once the Save is stored, also when the list is read again before the
// screen has shown the stored value. The reply to a Save holds fewer values
// than a read does; what it leaves out stays on the screen.
// Real Settings screen; HTTP edge only.
import { useLayoutEffect } from 'react'
import { expect, it, vi } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PendingRestartEntry, SandboxConfigResponse } from '@/lib/api'
import type { FormSavePart } from './useFormSaveBar'
import { heldG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

// The form's number of unsaved changes at every committed render, passed on unchanged.
const counts: number[] = []
vi.mock('./SectionSaveScope', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./SectionSaveScope')>()
  return {
    ...actual,
    useSectionSavePart: (part: FormSavePart) => {
      useLayoutEffect(() => { if (part.id === 'sandbox-config') counts.push(part.count) })
      return actual.useSectionSavePart(part)
    },
  }
})

const open = installR52()
const PENDING = '/config/pending-restart'
const PATH = '/security/sandbox-config'
const LIMIT_ON = 'Shell workspace limit: Confined to the working folder'
const LIMIT_OFF = 'Shell workspace limit: Any path on this machine'

/** What GET /security/sandbox-config answers. */
const readReply = (over: Partial<SandboxConfigResponse> = {}): SandboxConfigResponse => ({
  mode: 'enforce', filesystem_model: 'confined', allow_network_outbound: true, allowed_paths: [],
  ssrf_enabled: true, ssrf_allow_internal: [], applied_mode: 'enforce', auto_approve: false,
  god_mode: false, god_mode_available: true,
  workspace_path_guard: false, workspace_path_guard_env_override: false,
  ssrf: { enabled: true, allow_internal: [] }, ...over,
})
/** What PUT answers: no filesystem model, no God Mode and no workspace limit. */
const saveReply = (stored: SandboxConfigResponse, requiresRestart: boolean): SandboxConfigResponse => ({
  saved: true, mode: stored.mode, allow_network_outbound: stored.allow_network_outbound,
  allowed_paths: stored.allowed_paths, ssrf_enabled: stored.ssrf_enabled,
  ssrf_allow_internal: stored.ssrf_allow_internal, applied_mode: stored.applied_mode,
  auto_approve: stored.auto_approve, requires_restart: requiresRestart, ssrf: stored.ssrf,
})

it.each([
  {
    name: 'Shell workspace limit',
    before: { workspace_path_guard: true }, back: { workspace_path_guard: false },
    entry: { key: 'sandbox.workspace_path_guard', applied_value: false, persisted_value: true },
    radio: LIMIT_OFF,
  },
  {
    name: 'Sandbox mode',
    before: { mode: 'off' }, back: { mode: 'enforce' },
    entry: { key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'off' },
    radio: 'Sandbox mode: Enforce',
  },
  {
    name: 'Filesystem model',
    before: { filesystem_model: 'open' }, back: { filesystem_model: 'confined' },
    entry: { key: 'sandbox.filesystem_model', applied_value: 'confined', persisted_value: 'open' },
    radio: 'Filesystem model: Confined',
  },
] as const)('$name saved back to the running value: "Saved at" stays and nothing counts as unsaved', async ({ before, back, entry, radio }) => {
  const t = transportG1()
  t.defaults[PATH] = readReply(before)
  t.defaults[PENDING] = [{ ...entry, reason: 'restart_required' }] satisfies PendingRestartEntry[]
  t.on('PUT', PATH, () => {
    t.defaults[PATH] = readReply(back)
    t.defaults[PENDING] = []
    return jsonG1(saveReply(readReply(back), false))
  })
  const view = open('sandbox')
  const chosen = await screen.findByRole('radio', { name: radio })
  await waitFor(() => expect(view.client.getQueryData(['pending-restart'])).toHaveLength(1))
  await userEvent.click(chosen)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')

  // What the Save bar says, one entry each time it changes ('' = no bar).
  const said: string[] = []
  const look = () => {
    const text = screen.queryByTestId('settings-save-bar')?.textContent ?? ''
    const now = /unsaved change/.exec(text)?.[0] ?? /Saved at/.exec(text)?.[0] ?? text
    if (said.at(-1) !== now) said.push(now)
  }
  look()
  const bar = new MutationObserver(look)
  bar.observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })

  // The order that must not matter: the list's next answer (empty) arrives
  // right after the stored value went into it, before anything is rendered.
  let renderedUntilStored = -1
  const stop = view.client.getQueryCache().subscribe((event) => {
    if (renderedUntilStored >= 0 || event.type !== 'updated' || event.query.queryKey[0] !== 'pending-restart') return
    const list = event.query.state.data as PendingRestartEntry[] | undefined
    if (list?.[0]?.persisted_value !== Object.values(back)[0]) return
    renderedUntilStored = counts.length
    view.client.setQueryData(['pending-restart'], [])
  })
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await waitFor(() => expect(renderedUntilStored, 'instrument: the forced order took place').toBeGreaterThan(0))
  const readsAfterSave = () => t.calls.filter((call) => call.method === 'GET' && call.path === PATH).length
  await waitFor(() => {
    expect(readsAfterSave()).toBeGreaterThan(1)
    expect(view.client.isFetching()).toBe(0)
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  // Longer than any read still on its way, far shorter than the 8 s of the signal.
  await new Promise((resolve) => setTimeout(resolve, 200))
  stop()
  bar.disconnect()

  expect(counts.slice(0, renderedUntilStored), 'instrument: the change counted until it was stored').toContain(1)
  const after = counts.slice(renderedUntilStored)
  expect(after.length, 'instrument: the form was rendered after the Save').toBeGreaterThan(0)
  // Soft, so that one run shows both: what the form counts and what the bar says.
  expect.soft(after.filter((count) => count !== 0), 'unsaved changes counted after the Save was stored').toEqual([])
  expect.soft(said, 'the Save bar changes once, to "Saved at"').toEqual(['unsaved change', 'Saved at'])
  expect(within(screen.getByTestId('settings-save-bar')).getByText(/Saved at \d{2}:\d{2}/)).toBeInTheDocument()
  expect(screen.getByTestId('settings-save-bar')).not.toHaveTextContent(/unsaved change/)
  expect(screen.getByRole('radio', { name: radio })).toBeChecked()
})

// The time between the Save's answer and the next reads. `release` lets the
// reads through; until then the screen has only what the Save told it.
const waitsFor = (key: string, applied: unknown, saved: unknown): PendingRestartEntry =>
  ({ key: `sandbox.${key}`, applied_value: applied, persisted_value: saved, reason: 'restart_required' })
const LIMIT_WAITS = waitsFor('workspace_path_guard', false, true)
const MODEL_WAITS = waitsFor('filesystem_model', 'confined', 'open')

async function openHeld(over: { before: Partial<SandboxConfigResponse>; waiting: PendingRestartEntry[] }) {
  const t = transportG1()
  t.defaults[PATH] = readReply(over.before)
  t.defaults[PENDING] = over.waiting
  const view = open('sandbox')
  await screen.findByRole('radio', { name: 'Filesystem model: Confined' })
  await waitFor(() => expect(view.client.getQueryData(['pending-restart'])).toEqual(over.waiting))
  const put = heldG1()
  const reads = heldG1()
  const heldReads = { count: 0 }
  t.on('PUT', PATH, () => put.promise)
  return {
    ...view,
    heldReads,
    sent: () => t.writes(PATH).map((call) => call.body),
    /** From now on both reads wait. */
    holdReads: () => [PATH, PENDING].forEach((path) => t.on('GET', path, async () => {
      if (path === PATH) heldReads.count += 1
      await reads.promise
      return jsonG1(t.defaults[path])
    })),
    save: async () => {
      await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
      await passwordR52()
      await waitFor(() => expect(t.writes(PATH)).toHaveLength(1))
    },
    answerSave: (after: Partial<SandboxConfigResponse>, waiting: PendingRestartEntry[], requiresRestart: boolean) => {
      t.defaults[PATH] = readReply(after)
      t.defaults[PENDING] = waiting
      put.resolve(jsonG1(saveReply(readReply(after), requiresRestart)))
    },
    release: async () => {
      reads.resolve(jsonG1(null))
      await waitFor(() => expect(view.client.isFetching()).toBe(0))
      expect(view.client.getQueryData(['pending-restart'])).toEqual(t.defaults[PENDING])
    },
  }
}
const saveBar = () => screen.getByTestId('settings-save-bar')
const isChosen = (name: string) => expect(screen.getByRole('radio', { name })).toBeChecked()
const canBeSet = () => expect(screen.queryByText(/Cannot be changed from here/)).not.toBeInTheDocument()
const noRestartOffered = () => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).not.toBeInTheDocument()
/** A stored value that needs a restart asks for it at once; the page behind is hidden until the answer. */
const restartLater = async (label: string) => {
  expect(await screen.findByTestId('restart-labels')).toHaveTextContent(label)
  await userEvent.click(screen.getByRole('button', { name: 'Later' }))
  await waitFor(noRestartOffered)
}
const savedAt = () => within(saveBar()).findByText(/Saved at \d{2}:\d{2}/)

it('the shell workspace limit saved back stays on the screen, saved, before and after the next read', async () => {
  const s = await openHeld({ before: { workspace_path_guard: true }, waiting: [LIMIT_WAITS] })
  await userEvent.click(screen.getByRole('radio', { name: LIMIT_OFF }))
  s.holdReads()
  await s.save()
  s.answerSave({ workspace_path_guard: false }, [], false)
  await savedAt()
  const check = () => {
    canBeSet()
    isChosen(LIMIT_OFF)
    isChosen('Filesystem model: Confined')
    expect(saveBar()).toHaveTextContent(/Saved at/)
    expect(saveBar()).not.toHaveTextContent(/unsaved change/)
    noRestartOffered()
  }
  expect(s.heldReads.count, 'instrument: the read after the Save is under way').toBeGreaterThan(0)
  check()
  await s.release()
  check()
  expect(screen.queryByTestId('settings-restart-banner')).not.toBeInTheDocument()
})

it('a new shell workspace limit shows the stored choice while the next read is under way', async () => {
  const s = await openHeld({ before: {}, waiting: [] })
  await userEvent.click(screen.getByRole('radio', { name: LIMIT_ON }))
  s.holdReads()
  await s.save()
  s.answerSave({ workspace_path_guard: true }, [LIMIT_WAITS], true)
  await savedAt()
  await restartLater('Shell workspace limit')
  await userEvent.click(screen.getByRole('button', { name: 'Show changes' }))
  const check = () => {
    canBeSet()
    isChosen(LIMIT_ON)
    expect(saveBar()).not.toHaveTextContent(/unsaved change/)
    expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('Shell workspace limit — Now: Off. After the restart: On.')
  }
  check()
  await s.release()
  check()
})

it('a limit set by the environment stays locked after a Save of another value', async () => {
  const s = await openHeld({ before: { workspace_path_guard_env_override: true }, waiting: [] })
  // A locked limit does not take the click: the choice stays, and nothing is unsaved.
  const staysLocked = async () => {
    canBeSet()
    await userEvent.click(screen.getByRole('radio', { name: LIMIT_ON }))
    isChosen(LIMIT_OFF)
    expect(screen.queryByText(/unsaved change/)).not.toBeInTheDocument()
  }
  await staysLocked()
  await userEvent.click(screen.getByRole('radio', { name: 'Filesystem model: Open' }))
  s.holdReads()
  await s.save()
  s.answerSave({ filesystem_model: 'open', workspace_path_guard_env_override: true }, [MODEL_WAITS], true)
  await savedAt()
  await restartLater('Filesystem model')
  await staysLocked()
  isChosen('Filesystem model: Open')
  await s.release()
  await staysLocked()
})

it('a limit changed while the Save of another value is under way stays an unsaved change', async () => {
  const s = await openHeld({ before: {}, waiting: [] })
  await userEvent.click(screen.getByRole('radio', { name: 'Filesystem model: Open' }))
  s.holdReads()
  await s.save()
  await userEvent.click(screen.getByRole('radio', { name: LIMIT_ON }))
  isChosen(LIMIT_ON)
  s.answerSave({ filesystem_model: 'open' }, [MODEL_WAITS], true)
  await restartLater('Filesystem model')
  expect(s.heldReads.count, 'instrument: the read after the Save is under way').toBeGreaterThan(0)
  const check = () => {
    isChosen(LIMIT_ON)
    isChosen('Filesystem model: Open')
    expect(saveBar()).toHaveTextContent('1 unsaved change')
  }
  check()
  await s.release()
  check()
  expect(s.sent()).toEqual([{ filesystem_model: 'open' }])
})

it('saving the limit back clears only its own entry; another value keeps waiting', async () => {
  const before = { workspace_path_guard: true, filesystem_model: 'open' } as const
  const s = await openHeld({ before, waiting: [MODEL_WAITS, LIMIT_WAITS] })
  await userEvent.click(screen.getByRole('radio', { name: LIMIT_OFF }))
  s.holdReads()
  await s.save()
  s.answerSave({ ...before, workspace_path_guard: false }, [MODEL_WAITS], false)
  await savedAt()
  const check = () => {
    isChosen(LIMIT_OFF)
    isChosen('Filesystem model: Open')
    expect(s.client.getQueryData(['pending-restart'])).toContainEqual(MODEL_WAITS)
    expect(saveBar()).not.toHaveTextContent(/unsaved change/)
    noRestartOffered()
  }
  check()
  await s.release()
  check()
  const banner = screen.getByTestId('settings-restart-banner')
  expect(banner).toHaveTextContent('1 saved change waits for a gateway restart')
  await userEvent.click(within(banner).getByRole('button', { name: 'Show changes' }))
  expect(banner).toHaveTextContent('Filesystem model')
  expect(banner).not.toHaveTextContent('Shell workspace limit')
})

it('a value whose entry left the list before the Save was answered still shows as saved', async () => {
  const s = await openHeld({ before: { workspace_path_guard: true }, waiting: [LIMIT_WAITS] })
  await userEvent.click(screen.getByRole('radio', { name: LIMIT_OFF }))
  s.holdReads()
  await s.save()
  act(() => { s.client.setQueryData(['pending-restart'], []) })
  await waitFor(() => expect(screen.queryByTestId('settings-restart-banner')).not.toBeInTheDocument())
  await waitFor(() => expect(s.heldReads.count, 'instrument: the screen saw the entry leave').toBeGreaterThan(0))
  expect(saveBar()).toHaveTextContent('1 unsaved change')
  s.answerSave({ workspace_path_guard: false }, [], false)
  await savedAt()
  const check = () => {
    canBeSet()
    isChosen(LIMIT_OFF)
    expect(saveBar()).not.toHaveTextContent(/unsaved change/)
    noRestartOffered()
  }
  check()
  await s.release()
  check()
})
