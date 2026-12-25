// Notifications spec §11.1, announcements: each state of a live line is announced
// once, the countdown is visible but never read out, and nothing is said again
// while the state holds (§11.2, the existing-carrier rows: the tool-call limit
// and the browser-to-server connection line). An error line is an alert, every
// other line a status. The announcements are counted the way a screen reader
// meets them: each time a live region starts saying something new.
import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useConnectionStore } from '@/store/connection'
import { ChatNoticeLines } from './ConnectionStatus'
import { RateLimitIndicator } from './RateLimitIndicator'

function announcements() {
  const saying = new Map<Element, string>()
  const heard: { role: string | null; text: string }[] = []
  return {
    heard,
    listen() {
      for (const region of Array.from(document.body.querySelectorAll('[role="status"], [role="alert"], [aria-live]'))) {
        const text = region.textContent?.trim() ?? ''
        if (text !== '' && saying.get(region) !== text) heard.push({ role: region.getAttribute('role'), text })
        saying.set(region, text)
      }
    },
  }
}

/** Lets `seconds` pass one second at a time, listening after each tick. */
function pass(seconds: number, heard: ReturnType<typeof announcements>) {
  for (let second = 0; second < seconds; second++) {
    act(() => { vi.advanceTimersByTime(1000) })
    heard.listen()
  }
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
})

describe('the tool-call limit line', () => {
  it('is announced when it appears and once more when it clears, never on a countdown tick', () => {
    const screenReader = announcements()
    render(
      <RateLimitIndicator scope="agent" resource="tool_call" tool="web_search" policyRule="per-minute" retryAfterSeconds={4} onDismiss={() => {}} />,
    )
    screenReader.listen()
    pass(3, screenReader)

    expect(screenReader.heard).toHaveLength(1)
    expect(screenReader.heard[0].role).toBe('status')
    expect(screenReader.heard[0].text).toContain('rate limited')
    expect(screenReader.heard[0].text).not.toMatch(/retry in/i)

    pass(3, screenReader)

    expect(screenReader.heard).toHaveLength(2)
    expect(screenReader.heard[1].role).toBe('status')
    expect(screenReader.heard[1].text).toContain('Retry available')
  })

  it('says nothing for the model-request limit, which draws no line of its own', () => {
    const screenReader = announcements()
    render(<RateLimitIndicator scope="agent" resource="llm_call" policyRule="per-hour" retryAfterSeconds={4} onDismiss={() => {}} />)
    screenReader.listen()
    pass(6, screenReader)

    expect(screenReader.heard).toHaveLength(0)
  })
})

describe('the chat connection line', () => {
  /** The page lost the server 200 seconds ago and is still trying. */
  function lostServer() {
    useConnectionStore.setState({
      isConnected: false,
      reconnectPhase: 'slow',
      disconnectedAt: Date.now() - 200_000,
      reconnectedAt: null,
      lastDisconnectDurationMs: null,
      lastDisconnectWasTerminal: false,
      disconnectedAssistantMessageId: null,
      reconnect: vi.fn(),
    })
  }

  it('announces each state once: unreachable, then offline, then Up to date', () => {
    const online = vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
    const screenReader = announcements()
    lostServer()
    render(<ChatNoticeLines />)
    screenReader.listen()
    pass(5, screenReader)

    expect(screenReader.heard).toHaveLength(1)
    expect(screenReader.heard[0].role).toBe('status')
    expect(screenReader.heard[0].text).toContain("Can't reach the server right now.")

    online.mockReturnValue(false)
    pass(3, screenReader)

    expect(screenReader.heard).toHaveLength(2)
    expect(screenReader.heard[1].role).toBe('status')
    expect(screenReader.heard[1].text).toContain("Your device isn't connected to the internet.")

    online.mockReturnValue(true)
    act(() => {
      useConnectionStore.setState({ isConnected: true, reconnectPhase: null, reconnectedAt: Date.now(), lastDisconnectDurationMs: 200_000 })
    })
    screenReader.listen()
    pass(5, screenReader)

    expect(screenReader.heard).toHaveLength(3)
    expect(screenReader.heard[2].role).toBe('status')
    expect(screenReader.heard[2].text).toContain('Up to date')
  })

  it('announces the stopped-trying state once, as an alert', () => {
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
    const screenReader = announcements()
    lostServer()
    render(<ChatNoticeLines />)
    screenReader.listen()

    act(() => { useConnectionStore.setState({ reconnectPhase: 'gave_up' }) })
    screenReader.listen()
    pass(5, screenReader)

    expect(screenReader.heard).toHaveLength(2)
    expect(screenReader.heard[1].role).toBe('alert')
    expect(screenReader.heard[1].text).toContain('this page has stopped trying')
  })
})
