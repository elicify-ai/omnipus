// Real-Chromium harness for the Retry press (#2334): mounts the shipped
// BrowserLiveView over the transport-edge stubs in this folder. The page
// exposes only the controls a test needs to produce the picture loss and the
// immediate Retry state; every pointer/keyboard event the spec sends is a
// genuine browser event.
import { createRoot } from 'react-dom/client'
import { BrowserLiveView } from '@/components/browser/BrowserLiveView'
import '@/styles/globals.css'
import { harnessState, snapshot } from './state'
import { INPUT_REPORT_UNREADABLE_REASON } from './browserInputWebRTCStub'

declare global {
  interface Window {
    __retryPress: {
      snapshot: typeof snapshot
      breakPicture: () => void
      showRetryNow: () => void
    }
  }
}

// The frame callback boundary is deterministic here: the harness presents a
// real canvas-backed stream, and this reports the same RTP boundary the
// server announced as recovered in browserWebRTCStub.
let presentedFrames = 0
const frameTimers = new Map<number, number>()
let lastFrameHandle = 0
HTMLVideoElement.prototype.requestVideoFrameCallback = function (callback: VideoFrameRequestCallback) {
  const handle = ++lastFrameHandle
  const present = () => {
    if (harnessState.picturesStopped) {
      frameTimers.set(handle, window.setTimeout(present, 16))
      return
    }
    frameTimers.delete(handle)
    const now = performance.now()
    callback(now, {
      width: 1280,
      height: 720,
      mediaTime: 0,
      presentationTime: now,
      presentedFrames: ++presentedFrames,
      expectedDisplayTime: now,
      rtpTimestamp: 100,
    } as unknown as VideoFrameCallbackMetadata)
  }
  frameTimers.set(handle, window.setTimeout(present, 16))
  return handle
}
HTMLVideoElement.prototype.cancelVideoFrameCallback = function (handle: number) {
  window.clearTimeout(frameTimers.get(handle))
  frameTimers.delete(handle)
}

window.__retryPress = {
  snapshot,
  breakPicture: () => {
    harnessState.picturesStopped = true
    harnessState.machine.onConnectionEvent?.({ kind: 'unsteady' })
  },
  showRetryNow: () => {
    harnessState.input?.onState?.('failed', INPUT_REPORT_UNREADABLE_REASON)
  },
}

const rootElement = document.getElementById('root')
if (!rootElement) throw new Error('Retry press harness is missing its #root element')
createRoot(rootElement).render(
  <div style={{ height: '100vh', width: '100vw' }}>
    {/* A focusable control ahead of the live view, where a keyboard walk starts. */}
    <button type="button" data-testid="before-live-view" aria-label="Before the live view"
      style={{ position: 'fixed', top: 0, right: 0, width: 1, height: 1, opacity: 0 }} />
    <BrowserLiveView sessionId="s1" agentId="a1" fillContainer />
  </div>,
)
