import { useRef } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { observeElementOffset, useVirtualizer, type VirtualizerOptions } from '@tanstack/react-virtual'
import { expect, it, vi } from 'vitest'

it.each(['default', 'caller-supplied'] as const)('scroll reset notifies only the open list (%s observer)', (observer) => {
  const onReset = vi.fn<(offset: number | null) => void>()
  const onScroll = vi.fn<(offset: number | null) => void>()
  const onCustomStart = vi.fn()
  const onCustomStop = vi.fn()
  const customObserver: VirtualizerOptions<HTMLDivElement, HTMLDivElement>['observeElementOffset'] = (instance, notify) => {
    onCustomStart()
    const stop = observeElementOffset(instance, notify)
    return () => { onCustomStop(); stop?.() }
  }

  function Probe() {
    const viewport = useRef<HTMLDivElement>(null)
    useVirtualizer<HTMLDivElement, HTMLDivElement>({
      count: 10,
      estimateSize: () => 40,
      getScrollElement: () => viewport.current,
      ...(observer === 'caller-supplied' ? { observeElementOffset: customObserver } : {}),
      onChange(instance, scrolling) {
        if (scrolling) onScroll(instance.scrollOffset)
        else onReset(instance.scrollOffset)
      },
    })
    return <div ref={viewport} data-testid="observer-probe" />
  }

  // The documented default reset delay. Advance the clock, not wall time.
  const resetDelay = 150
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  try {
    const { unmount } = render(<Probe />)
    const viewport = screen.getByTestId('observer-probe')
    expect(onCustomStart).toHaveBeenCalledTimes(observer === 'caller-supplied' ? 1 : 0)
    onReset.mockClear()
    viewport.scrollTop = 40
    fireEvent.scroll(viewport)
    act(() => { vi.advanceTimersByTime(resetDelay - 1) })
    expect(onReset.mock.calls, 'no reset before the debounce deadline').toEqual([])
    act(() => { vi.advanceTimersByTime(1) })
    expect(onReset.mock.calls, 'the open list receives its scroll reset').toEqual([[40]])

    onReset.mockClear()
    onScroll.mockClear()
    viewport.scrollTop = 80
    fireEvent.scroll(viewport)
    expect(onScroll.mock.calls, 'the second scroll reached the open list').toEqual([[80]])
    unmount()
    expect(viewport.isConnected).toBe(false)
    expect(onCustomStop).toHaveBeenCalledTimes(observer === 'caller-supplied' ? 1 : 0)
    act(() => { vi.advanceTimersByTime(resetDelay + 1) })
    expect(onReset.mock.calls, 'closed list received a scroll reset').toEqual([])
  } finally {
    vi.useRealTimers()
  }
})
