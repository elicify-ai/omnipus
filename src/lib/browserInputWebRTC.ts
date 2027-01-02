import { browserInputProtocol, decodeBrowserInputReport, encodeBrowserInput } from './browserInputCodec'
import { DEFAULT_ICE_GATHERING_TIMEOUT_MS, iceServersWithDefaults, waitForIceGatheringComplete } from './browserWebRTC'
import type { BrowserInputFrame, BrowserInputOfferFrame, BrowserInputAnswerFrame, BrowserInputStateFrame, BrowserInputControlAckFrame, BrowserInputDroppedFrame, BrowserInputFinishedFrame } from '@/lib/api/generated/asyncapi-types'

type Input = Omit<BrowserInputFrame, 'type'>
export type BrowserInputOffer = Pick<BrowserInputOfferFrame, 'sdp' | 'offer_id' | 'input_epoch' | 'control_epoch'>
export type BrowserInputControl = Pick<BrowserInputFrame, 'input_epoch' | 'control_epoch'>
/** `switching`: a control change was sent and its acknowledgement is awaited
 * (a short, bounded wait). There is no paused state (#2334): nothing the
 * person does can hold input back. */
export type BrowserInputState = 'idle' | 'connecting' | 'ready' | 'switching' | 'failed'

/** The input connection tries again by itself after a failure, with the same
 * waits as the picture connection: 1, 2, 4 … 256 s, 9 tries (#2334). After
 * the last try it stays failed until the person presses Retry. */
export const INPUT_RETRY_BASE_MS = 1_000
export const INPUT_MAX_RETRIES = 9

/** Ordered inputs that get neither "finished" nor "dropped" for this long make
 * the input connection count as broken; it then reconnects by itself (#2334). */
export const INPUT_UNANSWERED_MS = 10_000
/** Failure reason for a report on the ordered channel that cannot be read. The
 * connection then does not try again by itself; only Retry starts it. */
export const INPUT_REPORT_UNREADABLE_REASON = 'Input report was not understood.'

interface Options { // not-wire-format: local dependency injection and lifecycle callbacks; never serialized to the gateway
  pcFactory?: (config: RTCConfiguration) => RTCPeerConnection
  sendOffer: (offer: BrowserInputOffer) => boolean
  /** `reason` is for the log only; the panel never shows it. */
  onState: (state: BrowserInputState, reason?: string) => void
  onFailure?: () => boolean
  /** The server dropped inputs on this connection and released every button
   * and key pressed up to the report. `lostUnstarted`: at least one dropped
   * input had not started (the panel then tells the person). `stillHeld`:
   * presses sent after the report's point, which stay held. */
  onInputsDropped?: (report: { lostUnstarted: boolean; stillHeld: ReadonlySet<string> }) => void
  /** Ordered inputs got no answer for INPUT_UNANSWERED_MS. `oldestSentAt` is
   * when the oldest of them was sent (Date.now() time); the connection then
   * fails and tries again by itself. */
  onUnanswered?: (oldestSentAt: number) => void
  /** Tests may shorten it. Default: INPUT_UNANSWERED_MS. */
  unansweredMs?: number
  /** Upper bound (ms) for the shared address wait before the offer
   * (`waitForIceGatheringComplete` in browserWebRTC.ts, shared with the
   * picture connection). That wait does not wait for every address: it ends
   * shortly after the first usable one, when the search ends, or at this
   * bound, and never offers without a usable address (#2334). Defaults to
   * the same bound as the picture connection
   * (`DEFAULT_ICE_GATHERING_TIMEOUT_MS`). Bounded because the address search
   * can stall indefinitely, well inside the outer 30 s `armTimeout`. */
  iceGatheringTimeoutMs?: number
  /** Retry waits; tests may shorten them. Defaults: INPUT_RETRY_BASE_MS, INPUT_MAX_RETRIES. */
  retryBaseMs?: number
  maxRetries?: number
}

/** Data-only peer owned by one socket attachment. Failed actions are never replayed. */
export class BrowserInputWebRTCSession {
  private pc: RTCPeerConnection | null = null
  private reliable: RTCDataChannel | null = null
  private hover: RTCDataChannel | null = null
  private iceServers: RTCIceServer[] = iceServersWithDefaults([])
  private epoch = 0
  private signaledEpoch = 0
  private retiredEpoch = 0
  private retirementControl: number | null = null
  private retirementRejected = false
  private control = 0
  private acknowledgedControl = 0
  private offeredControl = 0
  private reliableSequence = 0
  private hoverSequence = 0
  private barrier = 0
  // Held buttons and keys, with the control epoch and number of their press.
  private held = new Map<string, { control: number; seq: number }>()
  private answered = false
  private applyingAnswer = false
  private failedControl: number | null = null
  private failedReleaseControl: number | null = null
  private wanted = false
  private retries = 0
  // The last attempt was answered but never became ready: offer every address
  // the browser finds on the next one (shared wait's `waitForAll`).
  private waitForAllNext = false
  private retryTimer: ReturnType<typeof setTimeout> | null = null
  // Ordered inputs sent on this connection and not yet reported as finished
  // or dropped, oldest first.
  private unsettled: { control: number; seq: number; sentAt: number }[] = []
  private unansweredTimer: ReturnType<typeof setTimeout> | null = null
  private timer: ReturnType<typeof setTimeout> | null = null
  private cancelGather: (() => void) | null = null
  private currentState: BrowserInputState = 'idle'

  constructor(private readonly options: Options) {}

  get awaitingControl(): boolean { return this.control !== this.acknowledgedControl }
  get awaitingRetirement(): boolean { return this.retirementControl === this.control && this.awaitingControl }
  get needsAttachmentRetry(): boolean { return this.retirementRejected || (this.awaitingControl && !this.awaitingRetirement) }
  /** True while a failed connection waits for its next automatic try. */
  get retryPending(): boolean { return this.retryTimer !== null }

  resetAttachment(): void {
    this.stop()
    this.epoch = this.signaledEpoch = this.retiredEpoch = this.control = this.acknowledgedControl = 0
    this.retirementControl = null
    this.retirementRejected = false
  }

  get state(): BrowserInputState { return this.currentState }

  setICEServers(servers: RTCIceServer[]): void { this.iceServers = iceServersWithDefaults(servers) }

  start(): void {
    this.cancelRetry()
    this.wanted = true
    if (this.pc || this.retirementRejected || this.control !== this.acknowledgedControl) return
    this.cleanup()
    if (!Number.isSafeInteger(this.epoch + 1)) { this.fail('Input connection identity exhausted.'); return }
    this.epoch++
    this.offeredControl = this.control
    this.reliableSequence = this.hoverSequence = this.barrier = 0
    this.held.clear()
    this.answered = this.applyingAnswer = false
    this.change('connecting')
    this.armTimeout('Input connection timed out.')
    void this.offer()
  }

  private async offer(): Promise<void> {
    let attemptedPeer: RTCPeerConnection | null = null
    const epoch = this.epoch
    try {
      const pc = (this.options.pcFactory ?? ((config) => new RTCPeerConnection(config)))({ iceServers: this.iceServers })
      attemptedPeer = pc
      this.pc = pc
      this.reliable = pc.createDataChannel('input-reliable', { ordered: true, protocol: browserInputProtocol })
      this.hover = pc.createDataChannel('input-hover', { ordered: false, maxRetransmits: 0, protocol: browserInputProtocol })
      this.reliable.binaryType = 'arraybuffer'
      this.reliable.onmessage = (event: MessageEvent) => { if (this.pc === pc) this.applyReport(event.data) }
      for (const channel of [this.reliable, this.hover]) {
        channel.onopen = () => { if (this.pc === pc) this.updateReady() }
        channel.onclose = () => { if (this.pc === pc) this.fail('Input connection closed.') }
        channel.onerror = () => { if (this.pc === pc) this.fail('Input connection failed.') }
      }
      pc.onconnectionstatechange = () => {
        if (this.pc === pc && ['failed', 'closed', 'disconnected'].includes(pc.connectionState)) this.fail('Input connection lost.')
      }
      const offer = await pc.createOffer()
      if (this.pc !== pc || this.epoch !== epoch) return
      await pc.setLocalDescription(offer)
      if (this.pc !== pc || this.epoch !== epoch) return
      const gathering = waitForIceGatheringComplete(pc, this.options.iceGatheringTimeoutMs ?? DEFAULT_ICE_GATHERING_TIMEOUT_MS, { waitForAll: this.waitForAllNext })
      this.cancelGather = gathering.cancel
      await gathering.promise
      this.cancelGather = null
      if (this.pc !== pc || this.epoch !== epoch) return
      if (!pc.localDescription?.sdp || !this.options.sendOffer({ sdp: pc.localDescription.sdp, offer_id: epoch, input_epoch: epoch, control_epoch: this.offeredControl })) {
        this.fail('Input offer was not sent.')
        return
      }
      this.signaledEpoch = epoch
    } catch {
      if (this.epoch !== epoch || (attemptedPeer !== null && this.pc !== attemptedPeer)) return
      this.fail('Could not negotiate the input connection.')
    }
  }

  applyAnswer(frame: BrowserInputAnswerFrame): void {
    const pc = this.pc
    if (!pc || this.answered || this.applyingAnswer || frame.input_epoch !== this.epoch || frame.offer_id !== this.epoch || frame.control_epoch !== this.offeredControl) return
    this.applyingAnswer = true
    void Promise.resolve().then(() => {
      if (this.pc !== pc) return
      return pc.setRemoteDescription({ type: 'answer', sdp: frame.sdp })
    }).then(() => {
      if (this.pc !== pc) return
      this.answered = true
      this.updateReady()
    }).catch(() => { if (this.pc === pc) this.fail('Input answer was rejected.') })
  }

  applyState(frame: BrowserInputStateFrame): void {
    if (frame.input_epoch !== this.epoch || frame.offer_id !== this.epoch) return
    if (frame.state !== 'failed' && frame.state !== 'closed') return
    // A native channel can close before its server cause arrives. Update only
    // presentation for that retired control; the release ACK remains authoritative.
    if (!this.pc) {
      if (this.currentState === 'failed' && (frame.control_epoch === this.failedControl || (frame.control_epoch === this.failedReleaseControl)) && frame.reason) this.change('failed', frame.reason)
      return
    }
    if (frame.control_epoch > this.control) return
    this.fail(frame.reason || 'Input connection unavailable.')
  }

  // "Inputs finished" and "inputs dropped" arrive on the ordered channel. Only
  // the input connection is checked: a report for this connection counts with
  // any control epoch (after a control command the server may name the older
  // or a newer one); a report for another connection is ignored.
  private applyReport(data: unknown): void {
    let report: BrowserInputFinishedFrame | BrowserInputDroppedFrame
    try {
      if (!(data instanceof ArrayBuffer) && !ArrayBuffer.isView(data)) throw new Error('not binary')
      report = decodeBrowserInputReport(data)
    } catch {
      // Ends the connection once, with no automatic new try (only Retry).
      this.wanted = false
      this.fail(INPUT_REPORT_UNREADABLE_REASON)
      return
    }
    if (report.input_epoch !== this.signaledEpoch) {
      console.warn('[browser-input] report for another input connection ignored:', report.type, report.input_epoch)
      return
    }
    const through = report.type === 'browser_input_finished' ? report.finished_through_seq : report.through_seq
    this.unsettled = this.unsettled.filter((entry) => entry.control !== report.control_epoch || entry.seq > through)
    this.armUnanswered()
    if (report.type === 'browser_input_dropped') {
      // The server released every held button and key before any later input
      // ran. A press from a later round, or later in the same round, ran
      // after that release and stays held.
      for (const [key, press] of this.held) {
        if (press.control < report.control_epoch || (press.control === report.control_epoch && press.seq <= through)) this.held.delete(key)
      }
      this.options.onInputsDropped?.({ lostUnstarted: report.lost_unstarted, stillHeld: new Set(this.held.keys()) })
    }
  }

  private armUnanswered(): void {
    if (this.unansweredTimer !== null) clearTimeout(this.unansweredTimer)
    this.unansweredTimer = null
    const oldest = this.unsettled[0]
    if (!oldest) return
    const limit = this.options.unansweredMs ?? INPUT_UNANSWERED_MS
    this.unansweredTimer = setTimeout(() => {
      this.unansweredTimer = null
      const first = this.unsettled[0]
      if (!first) return
      this.options.onUnanswered?.(first.sentAt)
      this.fail('Inputs got no answer.')
    }, Math.max(0, oldest.sentAt + limit - Date.now()))
  }

  beginControl(): number | null {
    if (!Number.isSafeInteger(this.control + 1)) { this.fail('Input control identity exhausted.'); return null }
    this.control++
    this.reliableSequence = this.hoverSequence = this.barrier = 0
    // A local attempt has no server identity until its offer is on the socket.
    // Keep signaled peers alive: the original answer still completes their SDP.
    if (this.pc && this.signaledEpoch !== this.epoch) this.cleanup()
    this.held.clear() // Server retires and releases the preceding control epoch.
    if (this.currentState !== 'failed') this.change('switching')
    this.armTimeout('Browser control acknowledgment timed out.')
    return this.control
  }

  get controlIdentity(): BrowserInputControl { return { input_epoch: this.signaledEpoch, control_epoch: this.control } }

  applyControlAck(frame: BrowserInputControlAckFrame): boolean {
    if (frame.input_epoch !== this.signaledEpoch || frame.control_epoch !== this.control || this.control === this.acknowledgedControl) return false
    if (!frame.ok) {
      if (this.retirementControl !== null) this.retirementRejected = true
      this.retirementControl = null
      this.fail(frame.reason || 'Browser control failed.')
      return true
    }
    this.retirementControl = null
    this.retirementRejected = false
    this.acknowledgedControl = this.control
    this.clearTimer()
    if (!this.pc && this.wanted) this.start()
    else if (this.pc) {
      this.armTimeout('Input connection timed out.')
      this.updateReady()
    }
    return true
  }

  sendInput(input: Input, ordered = false): boolean {
    if (this.currentState !== 'ready' || !this.pc) return false
    const transition = ['mouse_down', 'mouse_up', 'key_down', 'key_up'].includes(input.kind)
    const hover = !ordered && input.kind === 'mouse_move' && this.held.size === 0 && (input.modifiers ?? 0) === 0
    const channel = hover ? this.hover : this.reliable
    if (!channel || channel.readyState !== 'open') { this.fail('Input channel is not open.'); return false }
    if (channel.bufferedAmount >= 64 * 1024) {
      if (hover) return true // Lossy positions may be discarded; never enqueue a stale backlog.
      this.fail('Input connection is congested.'); return false
    }
    const sequence = (hover ? this.hoverSequence : this.reliableSequence) + 1
    const barrier = this.barrier + (transition ? 1 : 0)
    if (!Number.isSafeInteger(sequence) || !Number.isSafeInteger(barrier)) { this.fail('Input sequence exhausted.'); return false }
    const frame: BrowserInputFrame = {
      ...input, type: 'browser_input', ...this.controlIdentity,
      gesture_barrier: barrier,
      ...(hover ? { hover_seq: sequence } : { reliable_seq: sequence }),
    }
    try { channel.send(encodeBrowserInput(frame)) } catch { this.fail('Input was not sent.'); return false }
    this.barrier = barrier
    if (hover) this.hoverSequence = sequence
    else {
      this.reliableSequence = sequence
      this.unsettled.push({ control: this.control, seq: sequence, sentAt: Date.now() })
      if (this.unsettled.length === 1) this.armUnanswered()
    }
    const key = input.kind.startsWith('mouse_') ? `button:${input.button}` : `key:${input.code || input.key}`
    if (input.kind === 'mouse_down' || input.kind === 'key_down') this.held.set(key, { control: this.control, seq: sequence })
    if (input.kind === 'mouse_up' || input.kind === 'key_up') this.held.delete(key)
    return true
  }

  fail(reason: string): void {
    if (this.currentState === 'failed' && !this.pc && this.awaitingRetirement) return
    if (this.answered && this.currentState !== 'ready') this.waitForAllNext = true
    this.failedControl = this.control
    this.failedReleaseControl = null
    const retry = this.wanted
    this.wanted = false
    this.cleanup()
    this.change('failed', reason)
    if (this.signaledEpoch > this.retiredEpoch && this.options.onFailure) {
      // Retire server ownership even when local held-key bookkeeping is empty.
      // Mark before calling out: a failed send must not recurse or send twice.
      this.retiredEpoch = this.signaledEpoch
      const previousControl = this.control
      const sent = this.options.onFailure()
      if (sent && this.control > previousControl && this.awaitingControl) this.failedReleaseControl = this.retirementControl = this.control
      else this.retirementRejected = true
    }
    if (retry) this.scheduleRetry()
  }

  stop(): void {
    this.cancelRetry()
    this.retries = 0
    this.failedControl = this.failedReleaseControl = null
    this.wanted = false
    this.cleanup()
    this.change('idle')
  }

  // A failed connection starts again by itself. A try that is still waiting
  // for the release acknowledgement starts as soon as it arrives (applyControlAck);
  // one whose release was refused needs a fresh attachment (needsAttachmentRetry),
  // which only the person's Retry gives.
  private scheduleRetry(): void {
    const max = this.options.maxRetries ?? INPUT_MAX_RETRIES
    if (this.retries >= max) return
    const delay = (this.options.retryBaseMs ?? INPUT_RETRY_BASE_MS) * 2 ** this.retries
    this.retries++
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null
      this.start()
    }, delay)
  }

  private cancelRetry(): void {
    if (this.retryTimer !== null) clearTimeout(this.retryTimer)
    this.retryTimer = null
  }

  private updateReady(): void {
    if (!this.pc || !this.answered || this.reliable?.readyState !== 'open' || this.hover?.readyState !== 'open') return
    if (this.control !== this.acknowledgedControl) return
    this.clearTimer()
    this.retries = 0
    this.waitForAllNext = false
    this.change('ready')
  }

  private change(state: BrowserInputState, reason?: string): void { this.currentState = state; this.options.onState(state, reason) }

  private clearTimer(): void { if (this.timer !== null) clearTimeout(this.timer); this.timer = null }

  private armTimeout(reason: string): void {
    this.clearTimer()
    this.timer = setTimeout(() => {
      if (this.retirementControl !== null) this.retirementRejected = true
      this.retirementControl = null
      this.fail(reason)
    }, 30_000)
  }

  private cleanup(): void {
    const pc = this.pc
    this.pc = null
    this.cancelGather?.()
    this.cancelGather = null
    this.clearTimer()
    this.reliable?.close(); this.hover?.close(); pc?.close()
    this.reliable = this.hover = null
    this.held.clear()
    this.unsettled = []
    this.armUnanswered()
  }
}
