// Shared state for the real-Chromium Retry-press harness (#2334). The three
// transport modules are replaced only at the process edge (socket, WebRTC
// peer, input peer); BrowserLiveView and its DOM handlers run as shipped.
import type { BrowserLiveWsCallbacks } from '../../../src/lib/browserLiveWs'
import type { BrowserConnectionEvent, BrowserPeerIdentity } from '../../../src/lib/browserWebRTC'

export interface MachineCallbacks {
  onStream?: (stream: MediaStream, identity: BrowserPeerIdentity) => void
  onConnectionEvent?: (event: BrowserConnectionEvent) => void
}

export interface InputSessionOptions {
  onState?: (state: 'ready' | 'paused' | 'failed', reason?: string) => void
  [key: string]: unknown
}

export interface RetryPressSnapshot {
  wsConstructed: number
  wsConnected: number
  inputs: unknown[]
  socketInputs: unknown[]
  controls: string[]
  activeTag: string | null
  activeLabel: string | null
  activeTestId: string | null
}

export const harnessState = {
  wsConstructed: 0,
  wsConnected: 0,
  // While true no picture frame is presented: the picture is really gone, so
  // a later frame cannot end the interruption under test.
  picturesStopped: false,
  inputs: [] as unknown[],
  socketInputs: [] as unknown[],
  controls: [] as string[],
  wsCallbacks: null as BrowserLiveWsCallbacks | null,
  machine: {} as MachineCallbacks,
  input: null as InputSessionOptions | null,
}

export function snapshot(): RetryPressSnapshot {
  const active = document.activeElement
  return {
    wsConstructed: harnessState.wsConstructed,
    wsConnected: harnessState.wsConnected,
    inputs: [...harnessState.inputs],
    socketInputs: [...harnessState.socketInputs],
    controls: [...harnessState.controls],
    activeTag: active?.tagName ?? null,
    activeLabel: active?.getAttribute('aria-label') ?? null,
    activeTestId: active?.getAttribute('data-testid') ?? null,
  }
}
