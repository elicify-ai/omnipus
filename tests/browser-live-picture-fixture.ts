import { act } from '@testing-library/react'
import { vi } from 'vitest'
import { emitBrowserFrame } from '../src/components/browser/browserFrameTestUtils'
import type { BrowserLiveWsCallbacks } from '../src/lib/browserLiveWs'
import { firstBrowserTabs, tabId, tabOperand } from './browser-live-tab-operand'

const announced = new WeakSet<BrowserLiveWsCallbacks>()

/** A usable capture needs a tab identity, a matching boundary and presentation. */
export function confirmBrowserFrame(callbacks: BrowserLiveWsCallbacks | null, video: HTMLVideoElement): void {
  if (!callbacks) throw new Error('browser callbacks must be connected before presenting a frame')
  act(() => {
    if (!announced.has(callbacks)) {
      callbacks.onTabs(firstBrowserTabs())
      announced.add(callbacks)
    }
    callbacks.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered',
      capture_id: 'capture-test', capture_generation: 1, rtp_timestamp: 100, css_width: 1280, css_height: 720,
      ...tabOperand(tabId.a) })
    if (vi.isFakeTimers() && performance.now() === 0) vi.advanceTimersByTime(1)
    emitBrowserFrame(video, { rtpTimestamp: 100, expectedDisplayTime: performance.now() })
  })
}
