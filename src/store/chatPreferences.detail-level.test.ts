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
