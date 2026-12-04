// chatPreferences.detail-level.test.ts — notifications spec §12.1: the Detail
// level setting. RED (landing 2 UI): the chat preferences store holds only
// the verboseChatEnabled boolean today; `detailLevel` does not exist.
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §12.1: "Settings → Chat → Detail level: a segmented-control
//     Normal · Verbose · Debug replacing the Verbose-chat switch. Per device,
//     like today's switch (§3.2 N1). Default Normal. Every user may pick
//     Debug (R-DL-3). Greenfield: the stored boolean is not migrated (an old
//     verboseChatEnabled: true reads as Normal)."
//   - The setting is a local, per-device display preference — it does not
//     cross the gateway/API boundary and does not change what is stored in
//     the session transcript (the existing store's contract, kept).

import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import { useChatPreferencesStore } from './chatPreferences'

const STORAGE_KEY = 'omnipus-chat-preferences'

beforeEach(() => {
  localStorage.clear()
  act(() => useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true))
})

afterEach(() => {
  localStorage.clear()
})

describe('§12.1 — the Detail level setting lives in the per-device chat preferences store', () => {
  it('defaults to Normal', () => {
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
  })

  it.each(['normal', 'verbose', 'debug'] as const)('%s is a settable level (every user may pick Debug, R-DL-3)', (level) => {
    act(() => useChatPreferencesStore.getState().setDetailLevel(level))
    expect(useChatPreferencesStore.getState().detailLevel).toBe(level)
  })

  it('persists per device: the chosen level lands in localStorage under the chat-preferences key', async () => {
    act(() => useChatPreferencesStore.getState().setDetailLevel('debug'))
    await Promise.resolve()
    const raw = localStorage.getItem(STORAGE_KEY)
    expect(raw).not.toBeNull()
    expect(JSON.parse(raw as string).state.detailLevel).toBe('debug')
  })

  it('greenfield no migration: a legacy store holding verboseChatEnabled: true and no level reads as Normal', async () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: { verboseChatEnabled: true }, version: 0 }))
    await act(() => useChatPreferencesStore.persist.rehydrate())
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
  })

  it('an unset legacy store also reads as Normal (default, not verbose)', async () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: {}, version: 0 }))
    await act(() => useChatPreferencesStore.persist.rehydrate())
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
  })

  it('the level change is synchronous observable state — consumers re-render immediately, without a reload', () => {
    const seen: string[] = []
    const unsubscribe = useChatPreferencesStore.subscribe((state) => seen.push(state.detailLevel))
    act(() => useChatPreferencesStore.getState().setDetailLevel('verbose'))
    unsubscribe()
    expect(seen).toStrictEqual(['verbose'])
  })
})

// CA ca87a27 (4 Dec 00:47Z, conditions 1-3 binding) + 7d8aca2 (G2): the old
// verboseChatEnabled is DERIVED ONLY from the detail level — no stored value,
// no setter, no second source of truth — and there is NO migration: a browser
// with the old key saved starts at the default level and no code reads, moves
// or deletes the old key (greenfield rule; side D chooses the unread
// mechanism — a fresh key or version reset; a custom merge stripping the key
// is forbidden upgrade code). Derived: verbose ⇔ the level is verbose or
// debug (Debug shows everything Verbose shows).
describe('CA ca87a27/7d8aca2 — verboseChatEnabled is derived from the detail level', () => {
  it.each(['normal', 'verbose', 'debug'] as const)('%s derives verboseChatEnabled %s', (level) => {
    act(() => useChatPreferencesStore.getState().setDetailLevel(level))
    expect(useChatPreferencesStore.getState().verboseChatEnabled).toBe(level !== 'normal')
  })

  it('no setter survives: setVerboseChatEnabled and toggleVerboseChatEnabled are gone (ca87a27 condition 2)', () => {
    const state = useChatPreferencesStore.getState() as unknown as Record<string, unknown>
    expect('setVerboseChatEnabled' in state).toBe(false)
    expect('toggleVerboseChatEnabled' in state).toBe(false)
  })

  it('nothing verbose-shaped persists: a saved payload carries the level and NO verboseChatEnabled key (ca87a27 condition 2)', async () => {
    act(() => useChatPreferencesStore.getState().setDetailLevel('verbose'))
    await Promise.resolve()
    const persisted = JSON.parse(localStorage.getItem(STORAGE_KEY) as string).state
    expect(persisted.detailLevel).toBe('verbose')
    expect('verboseChatEnabled' in persisted).toBe(false)
  })

  it('no migration, no leak: a stored verboseChatEnabled: true leaves the state field DERIVED (false at the default level), never the stored true (7d8aca2)', async () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: { verboseChatEnabled: true }, version: 0 }))
    await act(() => useChatPreferencesStore.persist.rehydrate())
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
    expect(useChatPreferencesStore.getState().verboseChatEnabled).toBe(false)
  })
})
