// Picture transport edge for the Retry-press harness. Real constants and
// reason translation stay real; only the peer session is replaced with a
// canvas-backed MediaStream so the video element exists in Chromium.
export { DEFAULT_FIRST_ANSWER_TIMEOUT_MS, translateWebRTCFallbackReason } from '../../../src/lib/browserWebRTC'
import type { BrowserConnectionEvent, BrowserPeerIdentity } from '../../../src/lib/browserWebRTC'
import { harnessState } from './state'

const CAPTURE = 'capture-test'

function makeStream(): MediaStream {
  const canvas = document.createElement('canvas')
  canvas.width = 1280
  canvas.height = 720
  const context = canvas.getContext('2d')
  let frame = 0
  const stream = canvas.captureStream(0)
  const track = stream.getVideoTracks()[0] as CanvasCaptureMediaStreamTrack | undefined
  setInterval(() => {
    if (!context) return
    context.fillStyle = frame++ % 2 === 0 ? '#111113' : '#1a1a1e'
    context.fillRect(0, 0, canvas.width, canvas.height)
    context.fillStyle = '#d4af37'
    context.fillRect(20, 20, 40, 40)
    track?.requestFrame()
  }, 100)
  return stream
}

export class BrowserWebRTCSession {
  state = 'idle'
  retryAttempts = 0
  hasConnectedOnce = false
  private stopped = false
  private streamCb: ((stream: MediaStream, identity: BrowserPeerIdentity) => void) | null = null
  private connectionEventCb: ((event: BrowserConnectionEvent) => void) | null = null

  onStream(cb: (stream: MediaStream, identity: BrowserPeerIdentity) => void) {
    this.streamCb = cb
    harnessState.machine.onStream = cb
  }
  onConnectionEvent(cb: (event: BrowserConnectionEvent) => void) {
    this.connectionEventCb = cb
    harnessState.machine.onConnectionEvent = cb
  }
  onFallback() {}
  setICEServers() {}
  applyState() {}
  applyAnswer() { return true }
  stop() { this.stopped = true; this.state = 'idle' }

  start() {
    if (this.stopped) return
    this.state = 'offering'
    setTimeout(() => {
      if (this.stopped) return
      const stream = makeStream()
      this.state = 'connected'
      this.streamCb?.(stream, { captureId: CAPTURE, generation: 1, offerId: 1 })
      harnessState.wsCallbacks?.onVideoHealth?.({
        type: 'browser_video_health',
        session_id: 's1',
        state: 'recovered',
        capture_id: CAPTURE,
        capture_generation: 1,
        rtp_timestamp: 100,
        css_width: 1280,
        css_height: 720,
      })
      let tries = 0
      const setVideoSize = () => {
        const video = document.querySelector('[data-testid="browser-live-video"]') as HTMLVideoElement | null
        if (video) {
          Object.defineProperty(video, 'videoWidth', { value: 1280, configurable: true })
          Object.defineProperty(video, 'videoHeight', { value: 720, configurable: true })
          video.play().catch((error: unknown) => {
            // A new attempt replaces the stream and the browser then aborts the
            // earlier play() call. That is this harness's own call, not a fault
            // of the page under test; every other failure stays an error.
            if (error instanceof DOMException && error.name === 'AbortError') return
            console.error('Retry press harness could not play the live video', error)
          })
        } else if (tries++ < 60) {
          requestAnimationFrame(setVideoSize)
        }
      }
      requestAnimationFrame(setVideoSize)
    }, 0)
  }

  // Kept for the harness controls.
  emitConnectionEvent(event: BrowserConnectionEvent) {
    this.connectionEventCb?.(event)
  }
}

// Optional helper exposed to main.tsx.
export function machineConnectionEvent(event: BrowserConnectionEvent) {
  harnessState.machine.onConnectionEvent?.(event)
}
