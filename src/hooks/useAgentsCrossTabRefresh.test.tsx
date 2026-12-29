/**
 * useAgentsCrossTabRefresh.test.tsx — agent-picker freshness fix, focus half
 * (2026-09-28 fix round; GitHub issue #1009).
 *
 * Mirrors src/components/library/useLibraryCrossTabRefresh.test.tsx (D-107)
 * almost verbatim. The WS agent_created frame covers the tab that never
 * sees a focus event (two windows side by side); this hook is the OTHER
 * half: the tab the user returns to gets an explicit invalidation on window
 * focus and on visibilitychange→visible, independent of staleTime —
 * TanStack's built-in refetchOnWindowFocus only refetches queries that are
 * already stale, so a picker inside its staleTime window could still omit
 * a newly created agent for that window's duration after focus. Asserts the
 * invalidation fires for BOTH events, does NOT fire while hidden, and
 * cleans its listeners on unmount.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { renderHook } from '@testing-library/react'
import { fireEvent, act } from '@testing-library/react'

import { useAgentsCrossTabRefresh } from './useAgentsCrossTabRefresh'
import { queryClient } from '@/lib/queryClient'

function setVisibility(state: DocumentVisibilityState) {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state)
}

describe('useAgentsCrossTabRefresh (agent-picker freshness fix, focus path)', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    setVisibility('visible')
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('window focus invalidates the agents query', () => {
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue(undefined)

    renderHook(() => useAgentsCrossTabRefresh())

    act(() => {
      fireEvent(window, new Event('focus'))
    })

    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['agents'] })
  })

  it('returning to the tab (visibilitychange → visible) invalidates too', () => {
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue(undefined)

    renderHook(() => useAgentsCrossTabRefresh())

    setVisibility('visible')
    act(() => {
      fireEvent(document, new Event('visibilitychange'))
    })

    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['agents'] })
  })

  it('going hidden fires nothing, and unmount removes the listeners', () => {
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue(undefined)

    const { unmount } = renderHook(() => useAgentsCrossTabRefresh())
    invalidateSpy.mockClear()

    setVisibility('hidden')
    act(() => {
      fireEvent(document, new Event('visibilitychange'))
    })
    expect(invalidateSpy).not.toHaveBeenCalled()

    unmount()

    setVisibility('visible')
    act(() => {
      fireEvent(document, new Event('visibilitychange'))
      fireEvent(window, new Event('focus'))
    })
    expect(invalidateSpy).not.toHaveBeenCalled()
  })

  // One return to a tab fires both events, milliseconds apart.
  describe('one return refreshes once', () => {
    let now: number
    let refreshes: () => number

    beforeEach(() => {
      now = 10_000
      vi.spyOn(performance, 'now').mockImplementation(() => now)
      const spy = vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue(undefined)
      refreshes = () => spy.mock.calls.filter(([filters]) => filters?.queryKey?.[0] === 'agents').length
      renderHook(() => useAgentsCrossTabRefresh())
    })

    const focus = () => act(() => { fireEvent(window, new Event('focus')) })
    const becomeVisible = () => act(() => { fireEvent(document, new Event('visibilitychange')) })

    it.each([
      ['visible, then focus', becomeVisible, focus],
      ['focus, then visible', focus, becomeVisible],
    ])('%s: one refresh', (_name, first, second) => {
      first()
      now += 5
      second()
      expect(refreshes()).toBe(1)
    })

    it('the other event is ignored just under a second later, not a full second later', () => {
      becomeVisible()
      now += 999
      focus()
      expect(refreshes()).toBe(1)

      now += 5_000
      becomeVisible()
      now += 1_000
      focus()
      expect(refreshes()).toBe(3)
    })

    it('two events of the same type are two returns', () => {
      focus()
      now += 5
      focus()
      expect(refreshes()).toBe(2)
    })

    it('only one event is ignored: the next return within the same second refreshes', () => {
      becomeVisible()
      now += 5
      focus()
      now += 100
      focus()
      expect(refreshes()).toBe(2)
    })
  })
})
