import { describe, it, expect, beforeEach, vi, afterEach } from 'vitest'
import { act } from 'react'
import { useChatPreferencesStore } from './chatPreferences'
import * as telemetry from '@/lib/telemetry'

// Notifications spec §12.1, FR-L2-6: the only stored
// preference is the detail level (Normal · Verbose · Debug, default Normal).
// The old verboseChatEnabled field is never read into the state, there is no
// migration, and it disappears at the next save.

// Reset Zustand store state between tests.
beforeEach(() => {
  act(() => {
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
  })
})

// test_chat_preferences_store_default_state
describe('chatPreferences store — default state', () => {
  it('initializes with detailLevel: normal', () => {
    expect(useChatPreferencesStore.getInitialState().detailLevel).toBe('normal')
  })
})

// test_chat_preferences_store_setDetailLevel
describe('chatPreferences store — setDetailLevel', () => {
  it("setDetailLevel('verbose') sets detailLevel to verbose", () => {
    act(() => { useChatPreferencesStore.getState().setDetailLevel('verbose') })
    expect(useChatPreferencesStore.getState().detailLevel).toBe('verbose')
  })

  it("setDetailLevel('normal') sets detailLevel back to normal", () => {
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
      useChatPreferencesStore.getState().setDetailLevel('normal')
    })
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
  })
})

// The boolean toggle has no successor: a level is chosen directly.
describe('chatPreferences store — no boolean preference remains', () => {
  it("setDetailLevel('debug') chooses the third level directly", () => {
    act(() => { useChatPreferencesStore.getState().setDetailLevel('debug') })
    expect(useChatPreferencesStore.getState().detailLevel).toBe('debug')
  })

  it('keeps no setter, toggle or field for the old boolean', () => {
    const state = useChatPreferencesStore.getState()
    expect(Reflect.get(state, 'setVerboseChatEnabled')).toBeUndefined()
    expect(Reflect.get(state, 'toggleVerboseChatEnabled')).toBeUndefined()
    expect(Reflect.get(state, 'verboseChatEnabled')).toBeUndefined()
  })
})

// test_chat_preferences_store_persistence
describe('chatPreferences store — persistence', () => {
  it('uses "omnipus-chat-preferences" as localStorage key', () => {
    // The persist middleware is configured with name: 'omnipus-chat-preferences'.
    const persistName = useChatPreferencesStore.persist?.getOptions?.()?.name
    if (persistName !== undefined) {
      expect(persistName).toBe('omnipus-chat-preferences')
    }
  })

  it('write path: setDetailLevel persists to the "omnipus-chat-preferences" localStorage key', () => {
    // A state change triggers the persist middleware's real write path
    // (the same try/catch localStorage adapter configured on the store).
    act(() => { useChatPreferencesStore.getState().setDetailLevel('verbose') })

    const raw = localStorage.getItem('omnipus-chat-preferences')
    expect(raw).not.toBeNull()
    const parsed = raw ? (JSON.parse(raw) as { state?: { detailLevel?: string } }) : null
    expect(parsed?.state?.detailLevel).toBe('verbose')
  })

  it('read path: rehydrate() pulls a persisted value back through the localStorage adapter', async () => {
    // Simulate a prior session having persisted the Verbose level — write
    // directly to localStorage, bypassing the store's own setState.
    localStorage.setItem(
      'omnipus-chat-preferences',
      JSON.stringify({ state: { detailLevel: 'verbose' }, version: 0 }),
    )

    // In-memory state starts at the default (normal, per beforeEach) — the
    // localStorage write above did not touch it.
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')

    // rehydrate() exercises the adapter's getItem — the same try/catch
    // localStorage read path used on page load.
    await act(async () => { await useChatPreferencesStore.persist.rehydrate() })

    expect(useChatPreferencesStore.getState().detailLevel).toBe('verbose')
  })

  it('partializes to only persist the detail level', () => {
    act(() => { useChatPreferencesStore.getState().setDetailLevel('debug') })
    const raw = localStorage.getItem('omnipus-chat-preferences')
    expect(raw).not.toBeNull()
    expect(JSON.parse(raw ?? '{}').state).toStrictEqual({ detailLevel: 'debug' })
  })

  // Notifications spec §12.1: an old stored true value reads as Normal.
  it('an old stored verboseChatEnabled: true reads as Normal and is dropped at the next save', async () => {
    localStorage.setItem(
      'omnipus-chat-preferences',
      JSON.stringify({ state: { verboseChatEnabled: true }, version: 0 }),
    )

    await act(async () => { await useChatPreferencesStore.persist.rehydrate() })

    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
    expect(Reflect.get(useChatPreferencesStore.getState(), 'verboseChatEnabled')).toBeUndefined()

    act(() => { useChatPreferencesStore.getState().setDetailLevel('verbose') })
    const raw = localStorage.getItem('omnipus-chat-preferences')
    expect(JSON.parse(raw ?? '{}').state).toStrictEqual({ detailLevel: 'verbose' })
  })
})

// test_chat_preferences_store_storage_failure
describe('chatPreferences store — localStorage adapter failure handling', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('getItem failure: rehydrate() does not throw and falls back to default state', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('getItem boom')
    })
    const logErrorSpy = vi.spyOn(telemetry, 'logError')

    await act(async () => {
      await expect(useChatPreferencesStore.persist.rehydrate()).resolves.not.toThrow()
    })

    // Falls back to the default state — the read failure must not corrupt
    // or crash the store.
    expect(useChatPreferencesStore.getState().detailLevel).toBe('normal')
    expect(logErrorSpy).toHaveBeenCalledWith(
      expect.objectContaining({ event: 'chatPreferencesStorageReadFailed', name: 'omnipus-chat-preferences' })
    )
  })

  it('setItem failure: persisting a change does not throw and the in-memory state still updates', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('setItem boom')
    })
    const logErrorSpy = vi.spyOn(telemetry, 'logError')

    expect(() => {
      act(() => { useChatPreferencesStore.getState().setDetailLevel('verbose') })
    }).not.toThrow()

    // The write path degrades gracefully — in-memory state still reflects
    // the update even though persistence to localStorage failed.
    expect(useChatPreferencesStore.getState().detailLevel).toBe('verbose')
    expect(logErrorSpy).toHaveBeenCalledWith(
      expect.objectContaining({ event: 'chatPreferencesStorageWriteFailed', name: 'omnipus-chat-preferences' })
    )
  })
})
