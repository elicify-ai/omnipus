// Input transport edge for the Retry-press harness: records every input and
// reports ready at once so input never blocks the picture/lost-view rules.
export { INPUT_REPORT_UNREADABLE_REASON } from '../../../src/lib/browserInputWebRTC'
import { harnessState, type InputSessionOptions } from './state'

export class BrowserInputWebRTCSession {
  state = 'idle'
  controlIdentity = { input_epoch: 1, control_epoch: 0 }
  needsAttachmentRetry = false
  private options: InputSessionOptions

  constructor(options: InputSessionOptions) {
    this.options = options
    harnessState.input = options
  }

  start() {
    this.state = 'ready'
    this.options.onState?.('ready')
  }
  stop() { this.state = 'idle' }
  resetAttachment() { this.state = 'ready' }
  setICEServers() {}
  cancelAutomaticRecovery() {}
  applyAnswer() { return true }
  applyState() {}
  applyControlAck() { return true }
  beginControl() { return ++this.controlIdentity.control_epoch }
  sendInput(input: unknown) {
    if (this.state !== 'ready') return false
    harnessState.inputs.push(input)
    return true
  }
}
