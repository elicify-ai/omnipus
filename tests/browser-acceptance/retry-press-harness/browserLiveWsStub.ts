// Socket transport edge for the Retry-press harness. Real helpers stay real;
// only the network connection is replaced so no gateway is needed.
export { describeVideoHealth, isBrowserDisabledStatus, translateBrowserErrorMessage } from '../../../src/lib/browserLiveWs'
import type { BrowserLiveWsCallbacks } from '../../../src/lib/browserLiveWs'
import { harnessState } from './state'

export class BrowserLiveWsConnection {
  isConnected = true
  private closed = false

  constructor(_sessionId: string, _agentId: string, private readonly callbacks: BrowserLiveWsCallbacks) {
    harnessState.wsConstructed++
    harnessState.wsCallbacks = callbacks
  }

  connect() {
    harnessState.wsConnected++
    harnessState.picturesStopped = false
    setTimeout(() => {
      if (this.closed) return
      this.callbacks.onConnected?.()
      this.callbacks.onStatus?.({ type: 'browser_status', state: 'attached' })
      // The gateway names the open tabs once on every attach; input goes out only for a named tab.
      this.callbacks.onTabs?.({ type: 'browser_tabs', active_index: 0, tabs: [{ id: 't1-harness', title: 'Test page', url: 'https://example.com/', active: true }] })
      this.callbacks.onWebRTCState?.({ type: 'browser_webrtc_state', available: true, active: true })
    }, 0)
  }

  detach() {}
  close() { this.closed = true }
  sendInput(input: unknown) { harnessState.socketInputs.push(input); return true }
  sendControl(action: string) { harnessState.controls.push(action); return true }
  sendViewport() { return true }
  sendWebRTCOffer() { return true }
  sendInputOffer() { return true }
  sendTabAction() { return true }
}
