/**
 * browserWebRTC.test.ts — BrowserWebRTCSession state-machine tests
 * (ADR-047 "live-browser WebRTC", wave-plan.md W2-B).
 *
 * jsdom has no real WebRTC implementation (see BrowserLiveView.webrtcSink.test.tsx's
 * own note on this), so every test here injects a fake `RTCPeerConnection`
 * via the `pcFactory` constructor option rather than touching the real
 * global. Most cases use real timers with short, explicitly-configured
 * answerTimeoutMs/disconnectedGraceMs/retryDelayMs values. Ordering-sensitive
 * retry/deadline cases control the clock with vi.advanceTimersByTimeAsync(),
 * which also settles `_beginOffer`'s awaited createOffer/setLocalDescription
 * promises before asserting on the next deadline.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { BrowserWebRTCSession, translateWebRTCFallbackReason, pcFactoryWithICEServers, waitForIceGatheringComplete } from './browserWebRTC'

// Operator directive (JPEG-fallback removal) — WebRTC is the only live-video
// path now, so every onFallback reason must translate to an honest,
// user-facing message (BrowserLiveView.tsx's `displayError`), never silence.
describe('translateWebRTCFallbackReason', () => {
  it('maps the three capability-gate reasons to a specific, non-retry-inviting explanation', () => {
    expect(translateWebRTCFallbackReason('disabled')).toMatch(/turned off for this installation/i)
    // Squad K (founder ruling 2026-09-19): the previous copy read as a
    // platform limitation ("isn't supported on this server") and hid
    // the fact that the gateway is running the headless-shell build (or
    // has no managed chrome at all) when the WebRTC tabCapture-required
    // full build is what the installer was asked to fetch. The honest
    // copy names both the symptom AND the concrete next step (run the
    // installer, or pin tools.browser.exec_path to a local full Chrome
    // binary). Asserts both fragments so a future copy change has to
    // update both the symptom AND the recovery in lockstep.
    expect(translateWebRTCFallbackReason('not_capable')).toMatch(/managed Chrome build cannot capture/i)
    expect(translateWebRTCFallbackReason('not_capable')).toMatch(/Run the gateway installer/i)
    expect(translateWebRTCFallbackReason('not_capable')).toMatch(/tools\.browser\.exec_path/i)
    expect(translateWebRTCFallbackReason('lite_build')).toMatch(/lite build/i)
  })

  it('maps "error" to a generic-but-honest message inviting a retry', () => {
    expect(translateWebRTCFallbackReason('error')).toMatch(/reported an error/i)
  })

  it('maps multi_agent_capture_denied to a named, actionable explanation', () => {
    expect(translateWebRTCFallbackReason('multi_agent_capture_denied')).toMatch(/already in use by another agent/i)
  })

  it('maps every other known runtime reason to a generic connection-failed message that names the raw reason', () => {
    for (const reason of [
      'ice-failed',
      'ice-disconnected-timeout',
      'answer-timeout',
      'offer-send-failed',
      'set-remote-description-failed',
      'pc-create-failed',
      'offer-setup-failed',
      'no-local-description',
      'stream-stopped',
      'unavailable',
    ]) {
      const message = translateWebRTCFallbackReason(reason)
      expect(message).toMatch(/connection failed/i)
      expect(message).toContain(reason)
    }
  })

  it('never returns an empty string, and never silently swallows an unrecognized future reason', () => {
    const message = translateWebRTCFallbackReason('some-future-reason-not-yet-enumerated')
    expect(message.length).toBeGreaterThan(0)
    expect(message).toContain('some-future-reason-not-yet-enumerated')
  })

  // UAT case 16. The enum can only ever name a CATEGORY of failure. When the
  // gateway also sends the cause (browser_webrtc_state.reason_detail), the
  // operator must see it — the generic sentence on its own re-hides exactly
  // what deleting the JPEG fallback was supposed to expose.
  describe('reason_detail (UAT case 16)', () => {
    const cause =
      'capture session: create encoder target: browser: timed out after 20s waiting for the browser to attach the tab (target may be unresponsive)'

    it('carries the gateway-reported cause verbatim, not just the generic sentence', () => {
      const message = translateWebRTCFallbackReason('error', cause)
      expect(message).toContain('timed out after 20s waiting for the browser to attach the tab')
      expect(message).toContain(cause)
    })

    it('keeps the plain-language category and its retry guidance in front of the cause', () => {
      const message = translateWebRTCFallbackReason('error', cause)
      expect(message).toMatch(/reported an error/i)
      expect(message).toMatch(/retry/i)
      expect(message.indexOf('reported an error')).toBeLessThan(message.indexOf(cause))
    })

    it('attaches a cause to a CLASSIFIED reason too — the class alone still does not say which wait expired', () => {
      const message = translateWebRTCFallbackReason(
        'ingest_timeout',
        'webrtc: viewer [v1/x]: no ingest video track after waiting 15s',
      )
      expect(message).toMatch(/video capture didn't start in time/i)
      expect(message).toContain('no ingest video track after waiting 15s')
    })

    it('is unchanged when the gateway sends no cause, or an empty/whitespace one', () => {
      const bare = translateWebRTCFallbackReason('error')
      expect(translateWebRTCFallbackReason('error', undefined)).toBe(bare)
      expect(translateWebRTCFallbackReason('error', '')).toBe(bare)
      expect(translateWebRTCFallbackReason('error', '   ')).toBe(bare)
    })

    it('appends a cause to an unrecognized future reason as well', () => {
      const message = translateWebRTCFallbackReason('some-future-reason', 'relay refused the allocation')
      expect(message).toContain('some-future-reason')
      expect(message).toContain('relay refused the allocation')
    })
  })
})

// jsdom has no `MediaStream` global at all — stub a minimal one (just
// enough for the ontrack-assembly branch's `new MediaStream([track])` /
// `.addTrack()` / `.getTracks()` calls) so tests can exercise that branch.
// Real browsers always provide the genuine constructor; this only stands in
// for the test environment.
class FakeMediaStream {
  private readonly tracks: MediaStreamTrack[]
  constructor(tracks: MediaStreamTrack[] = []) {
    this.tracks = [...tracks]
  }
  addTrack(track: MediaStreamTrack): void {
    this.tracks.push(track)
  }
  getTracks(): MediaStreamTrack[] {
    return this.tracks
  }
}

const realClockSessions = new Set<BrowserWebRTCSession>()

beforeEach(() => {
  vi.stubGlobal('MediaStream', FakeMediaStream)
})

afterEach(() => {
  for (const session of realClockSessions) session.stop()
  realClockSessions.clear()
  vi.unstubAllGlobals()
})

// ── Fake RTCPeerConnection / RTCDataChannel ─────────────────────────────────

interface FakeDataChannel {
  readyState: 'connecting' | 'open' | 'closing' | 'closed'
  onopen: (() => void) | null
  onclose: (() => void) | null
  send: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
}

interface FakePc {
  getConfiguration: () => RTCConfiguration
  addTransceiver: ReturnType<typeof vi.fn>
  createDataChannel: ReturnType<typeof vi.fn>
  createOffer: ReturnType<typeof vi.fn>
  setLocalDescription: ReturnType<typeof vi.fn>
  setRemoteDescription: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
  localDescription: { sdp: string; type: string } | null
  iceGatheringState: string
  iceConnectionState: string
  ontrack: ((event: RTCTrackEvent) => void) | null
  oniceconnectionstatechange: (() => void) | null
  onicegatheringstatechange: (() => void) | null
  dataChannel: FakeDataChannel
}

function makeFakeDataChannel(): FakeDataChannel {
  return {
    readyState: 'connecting',
    onopen: null,
    onclose: null,
    send: vi.fn(),
    close: vi.fn(),
  }
}

const fakeHostCandidate = 'a=candidate:1 1 UDP 2122260223 192.0.2.10 12345 typ host'
const fakeMediaOfferSdp = `fake-offer-sdp\r\n${fakeHostCandidate}\r\n`

function makeFakePc(gatheredSdp = fakeMediaOfferSdp): FakePc {
  const dc = makeFakeDataChannel()
  const pc: FakePc = {
    getConfiguration: () => ({}),
    addTransceiver: vi.fn(),
    createDataChannel: vi.fn(() => dc),
    createOffer: vi.fn(async () => ({ type: 'offer', sdp: 'fake-offer-sdp' })),
    setLocalDescription: vi.fn(async (desc: { sdp: string; type: string }) => {
      pc.localDescription = desc.sdp === 'fake-offer-sdp' ? { ...desc, sdp: gatheredSdp } : desc
    }),
    setRemoteDescription: vi.fn(async () => undefined),
    close: vi.fn(),
    localDescription: null,
    iceGatheringState: 'new',
    iceConnectionState: 'new',
    ontrack: null,
    oniceconnectionstatechange: null,
    onicegatheringstatechange: null,
    dataChannel: dc,
  }
  return pc
}

function asRTCPeerConnection(pc: FakePc): RTCPeerConnection {
  return pc as unknown as RTCPeerConnection
}

/** Flushes the microtask queue (a real macrotask boundary), letting every
 * pending `await`-chained fake promise in `_beginOffer` settle. */
function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0))
}

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

/** Drives a pc through offer creation + ICE-gathering-complete, leaving the
 * machine in 'offering' with the offer already sent — the common setup step
 * most tests below build on. */
async function driveToOfferSent(pc: FakePc): Promise<void> {
  await flush()
  pc.iceGatheringState = 'complete'
  pc.onicegatheringstatechange?.()
  await flush()
}

async function driveToConnected(pc: FakePc): Promise<void> {
  await driveToOfferSent(pc)
  pc.iceConnectionState = 'connected'
  pc.oniceconnectionstatechange?.()
  await flush()
}

describe('BrowserWebRTCSession — happy path', () => {
  it('offers video+audio recvonly transceivers and an "input" data channel, waits for ICE gathering to complete before sending the offer, applies the answer, and transitions to connected on ICE connect', async () => {
    const pc = makeFakePc()
    const sendOffer = vi.fn()
    const onStream = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onStream(onStream)

    realClockSessions.add(machine)
    machine.start(sendOffer)
    await flush()

    expect(pc.addTransceiver).toHaveBeenCalledWith('video', { direction: 'recvonly' })
    expect(pc.addTransceiver).toHaveBeenCalledWith('audio', { direction: 'recvonly' })
    expect(pc.createDataChannel).toHaveBeenCalledWith('input')
    expect(pc.setLocalDescription).toHaveBeenCalledWith({ type: 'offer', sdp: 'fake-offer-sdp' })
    // ICE gathering hasn't completed yet — the non-trickle offer must NOT
    // have been sent, and the state is 'offering'.
    expect(sendOffer).not.toHaveBeenCalled()
    expect(machine.state).toBe('offering')

    pc.iceGatheringState = 'complete'
    pc.onicegatheringstatechange?.()
    await flush()

    expect(sendOffer).toHaveBeenCalledWith({ sdp: fakeMediaOfferSdp, offer_id: 1 })
    expect(machine.state).toBe('offering') // still waiting for the answer

    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'fake-answer-sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    await flush()
    expect(pc.setRemoteDescription).toHaveBeenCalledWith({ type: 'answer', sdp: 'fake-answer-sdp' })

    const fakeStream = { addTrack: vi.fn() } as unknown as MediaStream
    pc.ontrack?.({ streams: [fakeStream], track: {} } as unknown as RTCTrackEvent)
    expect(onStream).toHaveBeenCalledWith(fakeStream, { captureId: 'capture-1', generation: 1, offerId: 1 })

    pc.iceConnectionState = 'connected'
    pc.oniceconnectionstatechange?.()
    expect(machine.state).toBe('connected')
  })

  it('assembles a MediaStream from separate tracks when the browser does not group them under one streams[0] (no shared MSID)', async () => {
    const pc = makeFakePc()
    const onStream = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onStream(onStream)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    await flush()

    const videoTrack = {} as MediaStreamTrack
    pc.ontrack?.({ streams: [], track: videoTrack } as unknown as RTCTrackEvent)

    expect(onStream).toHaveBeenCalledTimes(1)
    const assembled = onStream.mock.calls[0][0] as MediaStream
    expect(assembled.getTracks()).toContain(videoTrack)

    const audioTrack = {} as MediaStreamTrack
    pc.ontrack?.({ streams: [], track: audioTrack } as unknown as RTCTrackEvent)
    // Same assembled stream instance, now carrying both tracks.
    expect(onStream.mock.calls[1][0]).toBe(assembled)
    expect(assembled.getTracks()).toEqual(expect.arrayContaining([videoTrack, audioTrack]))
  })

  it('notifies onInputChannelOpen/Close as the data channel readyState events fire', async () => {
    const pc = makeFakePc()
    const onOpen = vi.fn()
    const onClose = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onInputChannelOpen(onOpen)
    machine.onInputChannelClose(onClose)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()

    pc.dataChannel.onopen?.()
    expect(onOpen).toHaveBeenCalledTimes(1)
    expect(onClose).not.toHaveBeenCalled()

    pc.dataChannel.onclose?.()
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('start() is idempotent while already offering or connected — a second call never creates a second RTCPeerConnection', async () => {
    const pcFactory = vi.fn(() => asRTCPeerConnection(makeFakePc()))
    const machine = new BrowserWebRTCSession({ pcFactory })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()
    machine.start(vi.fn())
    await flush()
    expect(pcFactory).toHaveBeenCalledTimes(1)
  })
})

describe('BrowserWebRTCSession — _beginOffer defensive "at most one PC" guard (HIGH, fix-wave B)', () => {
  it('cleans up any leftover peer connection before creating a fresh one, rather than leaking it', async () => {
    const pcs = [makeFakePc(), makeFakePc()]
    let call = 0
    const pcFactory = () => asRTCPeerConnection(pcs[call++])
    const machine = new BrowserWebRTCSession({ pcFactory })

    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()
    expect(call).toBe(1)
    expect(pcs[0].close).not.toHaveBeenCalled()

    // No known caller in this codebase can currently reach `_beginOffer`
    // with `this.pc` already set (every real trigger — start()'s own state
    // guard, `_fallback`'s `_cleanupPeer` before scheduling a retry — clears
    // it first). This directly exercises the structural guard itself so the
    // invariant ("at most one live RTCPeerConnection at a time") is enforced
    // even against a future caller this fix wave didn't anticipate, per the
    // reviewer finding ("makes 'at most one PC' structural").
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    await (machine as any)._beginOffer()

    expect(pcs[0].close).toHaveBeenCalledTimes(1) // leftover pc cleaned up, not leaked
    expect(call).toBe(2) // a fresh pc was created for the new offer
  })
})

describe('BrowserWebRTCSession — start()/retry-timer race (HIGH, fix-wave B)', () => {
  it('start() clears a pending automatic-retry timer, so a stale retry cannot fire _beginOffer on a healthy reconnected session and create a second RTCPeerConnection', async () => {
    vi.useFakeTimers()
    try {
      const pcs: FakePc[] = []
      const pcFactory = () => {
        const pc = makeFakePc()
        pcs.push(pc)
        return asRTCPeerConnection(pc)
      }
      const onFallback = vi.fn()
      // This is a cold-start (never-connected) negotiation, so
      // firstAnswerTimeoutMs — not answerTimeoutMs — governs it (fix-wave,
      // MED); set both to the same 20ms.
      const machine = new BrowserWebRTCSession({ pcFactory, answerTimeoutMs: 20, firstAnswerTimeoutMs: 20, retryDelayMs: 1000 })
      machine.onFallback(onFallback)

      // First attempt — never answered, falls back on the 20ms answer
      // timeout, arming a one-shot automatic retry for ~1000ms later.
      machine.start(vi.fn())
      await vi.advanceTimersByTimeAsync(0)
      pcs[0].iceGatheringState = 'complete'
      pcs[0].onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(20)

      expect(onFallback).toHaveBeenCalledTimes(1)
      expect(pcs).toHaveLength(1)
      expect(pcs[0].close).toHaveBeenCalledTimes(1)

      // Simulate the real sequence from the reviewer finding: well before the
      // stale retry timer fires, a fresh `available:true` signal arrives and
      // the caller (BrowserLiveView) reconnects by calling start() again.
      await vi.advanceTimersByTimeAsync(100)
      machine.start(vi.fn())
      expect(pcs).toHaveLength(2) // the healthy reconnect's own pc

      // Advance well past where the ORIGINAL stale retry timer (armed ~1000ms
      // after the first fallback, i.e. at the ~1000ms mark, and we're only
      // ~120ms past that fallback so far) would have fired had start() not
      // cleared it.
      await vi.advanceTimersByTimeAsync(1000)

      // Bug (pre-fix): the stale timer fired _beginOffer here, creating a
      // THIRD pc alongside the healthy one from the manual start() above and
      // leaking pc #2 (its close() never called).
      expect(pcs).toHaveLength(2)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('BrowserWebRTCSession — input data-channel routing', () => {
  it('sendInput sends the given JSON string over the data channel and returns true when it is open', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()
    pc.dataChannel.readyState = 'open'

    const sent = machine.sendInput('{"type":"browser_input","kind":"mouse_move"}')

    expect(sent).toBe(true)
    expect(pc.dataChannel.send).toHaveBeenCalledWith('{"type":"browser_input","kind":"mouse_move"}')
  })

  it('sendInput returns false and does not call send when the data channel is not open', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()
    // readyState defaults to 'connecting' — never opened.

    const sent = machine.sendInput('{"type":"browser_input"}')

    expect(sent).toBe(false)
    expect(pc.dataChannel.send).not.toHaveBeenCalled()
  })

  it('sendInput returns false before start() has ever been called (no channel exists yet)', () => {
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(makeFakePc()) })
    expect(machine.sendInput('{}')).toBe(false)
  })

  it('sendInput returns false (never throws) when the channel is open but send() itself throws', async () => {
    const pc = makeFakePc()
    pc.dataChannel.send = vi.fn(() => {
      throw new Error('channel closed mid-send')
    })
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()
    pc.dataChannel.readyState = 'open'

    expect(machine.sendInput('{}')).toBe(false)
  })
})

describe('BrowserWebRTCSession — fallback triggers', () => {
  it('falls back after answerTimeoutMs with no answer received, and closes the peer connection', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      // This is a first-ever (cold-start) negotiation, so firstAnswerTimeoutMs
      // — not answerTimeoutMs — is what actually governs it (fix-wave, MED);
      // set both to the same short value so this test still exercises "falls
      // back after the configured timeout" without caring which field wins.
      answerTimeoutMs: 20,
      firstAnswerTimeoutMs: 20,
      retryDelayMs: 100_000,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    await wait(60)

    expect(onFallback).toHaveBeenCalledWith('answer-timeout')
    expect(machine.state).toBe('fallback')
    expect(pc.close).toHaveBeenCalled()
  })

  it('does NOT fall back on the answer timeout once the answer has actually been applied', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      answerTimeoutMs: 20,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    await flush()

    await wait(60)

    expect(onFallback).not.toHaveBeenCalled()
  })

  it('falls back immediately when ICE connection state becomes "failed"', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), retryDelayMs: 100_000 })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    await flush()

    pc.iceConnectionState = 'failed'
    pc.oniceconnectionstatechange?.()

    expect(onFallback).toHaveBeenCalledWith('ice-failed')
    expect(machine.state).toBe('fallback')
    expect(pc.close).toHaveBeenCalled()
  })

  it('tolerates a brief ICE "disconnected" state and does not fall back if it recovers within the grace period', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      disconnectedGraceMs: 40,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    pc.iceConnectionState = 'disconnected'
    pc.oniceconnectionstatechange?.()
    await wait(15) // well within the 40ms grace
    pc.iceConnectionState = 'connected'
    pc.oniceconnectionstatechange?.()

    await wait(60) // past where the original grace timer would have fired

    expect(onFallback).not.toHaveBeenCalled()
    expect(machine.state).toBe('connected')
  })

  it('falls back when ICE stays "disconnected" past the grace period', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      disconnectedGraceMs: 20,
      retryDelayMs: 100_000,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    pc.iceConnectionState = 'disconnected'
    pc.oniceconnectionstatechange?.()

    await wait(50)

    expect(onFallback).toHaveBeenCalledWith('ice-disconnected-timeout')
    expect(machine.state).toBe('fallback')
  })
})

describe('BrowserWebRTCSession — hasConnectedOnce + extended first-attempt answer timeout (MED, fix-wave — cold-start false positive)', () => {
  it('hasConnectedOnce is false until ICE first reaches "connected", then stays true even through a later fallback', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    expect(machine.hasConnectedOnce).toBe(false)

    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    expect(machine.hasConnectedOnce).toBe(false)

    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    await flush()
    pc.iceConnectionState = 'connected'
    pc.oniceconnectionstatechange?.()
    expect(machine.state).toBe('connected')
    expect(machine.hasConnectedOnce).toBe(true)

    // It's a lifetime flag, not a per-attempt one — BrowserLiveView.tsx
    // relies on this to distinguish a genuine degradation of a
    // previously-working stream from a cold start.
    pc.iceConnectionState = 'failed'
    pc.oniceconnectionstatechange?.()
    expect(machine.state).toBe('fallback')
    expect(machine.hasConnectedOnce).toBe(true)
  })

  it('uses the extended firstAnswerTimeoutMs default (30s) — not the regular 5s answerTimeoutMs default — for the very first negotiation attempt', async () => {
    vi.useFakeTimers()
    try {
      const pc = makeFakePc()
      const onFallback = vi.fn()
      const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
      machine.onFallback(onFallback)
      machine.start(vi.fn())
      await vi.advanceTimersByTimeAsync(0)
      pc.iceGatheringState = 'complete'
      pc.onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(0)

      await vi.advanceTimersByTimeAsync(5000) // the regular default -- a cold start must survive this
      expect(onFallback).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(25000) // now past the 30s cold-start allowance
      expect(onFallback).toHaveBeenCalledWith('answer-timeout')
    } finally {
      vi.useRealTimers()
    }
  })

  it('honors an explicit firstAnswerTimeoutMs override on the first attempt, ignoring answerTimeoutMs entirely', async () => {
    vi.useFakeTimers()
    try {
      const pc = makeFakePc()
      const onFallback = vi.fn()
      const machine = new BrowserWebRTCSession({
        pcFactory: () => asRTCPeerConnection(pc),
        firstAnswerTimeoutMs: 12345,
        answerTimeoutMs: 20, // must NOT govern the first attempt
      })
      machine.onFallback(onFallback)
      machine.start(vi.fn())
      await vi.advanceTimersByTimeAsync(0)
      pc.iceGatheringState = 'complete'
      pc.onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(0)

      await vi.advanceTimersByTimeAsync(12344)
      expect(onFallback).not.toHaveBeenCalled()
      await vi.advanceTimersByTimeAsync(1)
      expect(onFallback).toHaveBeenCalledWith('answer-timeout')
    } finally {
      vi.useRealTimers()
    }
  })

  it('reverts to the regular (short) answerTimeoutMs for a negotiation retry AFTER the session has already connected once', async () => {
    vi.useFakeTimers()
    try {
      const pcs: FakePc[] = []
      const pcFactory = () => {
        const p = makeFakePc()
        pcs.push(p)
        return asRTCPeerConnection(p)
      }
      const onFallback = vi.fn()
      const machine = new BrowserWebRTCSession({ pcFactory, answerTimeoutMs: 500, retryDelayMs: 10 })
      machine.onFallback(onFallback)

      machine.start(vi.fn())
      await vi.advanceTimersByTimeAsync(0)
      pcs[0].iceGatheringState = 'complete'
      pcs[0].onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(0)
      machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
      await vi.advanceTimersByTimeAsync(0)
      pcs[0].iceConnectionState = 'connected'
      pcs[0].oniceconnectionstatechange?.()
      expect(machine.hasConnectedOnce).toBe(true)

      // Force a fallback, which arms the one-shot automatic retry.
      pcs[0].iceConnectionState = 'failed'
      pcs[0].oniceconnectionstatechange?.()
      expect(onFallback).toHaveBeenCalledWith('ice-failed')

      await vi.advanceTimersByTimeAsync(10) // the retry fires, creating pcs[1]
      expect(pcs).toHaveLength(2)
      pcs[1].iceGatheringState = 'complete'
      pcs[1].onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(0)

      // The retry's own answer timeout must be the SHORT 500ms default, not
      // the 30s cold-start allowance -- hasConnectedOnce is already true.
      await vi.advanceTimersByTimeAsync(499)
      expect(onFallback).toHaveBeenCalledTimes(1) // still just the ice-failed one
      await vi.advanceTimersByTimeAsync(1)
      expect(onFallback).toHaveBeenCalledTimes(2)
      expect(onFallback).toHaveBeenLastCalledWith('answer-timeout')
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('BrowserWebRTCSession — single automatic retry', () => {
  it('retries exactly once after a fallback, then stops retrying until start() is called again', async () => {
    vi.useFakeTimers()
    const pcs: FakePc[] = []
    const pcFactory = () => {
      const pc = makeFakePc()
      // This case tests retry timing, not ICE gathering: each offer can
      // finish once its async setup has settled on the controlled clock.
      pc.iceGatheringState = 'complete'
      pcs.push(pc)
      return asRTCPeerConnection(pc)
    }
    const onFallback = vi.fn()
    const sendOffer = vi.fn()
    // The shipped default is five retries. This SINGLE-retry scenario must
    // request one explicitly; the old real-time check merely ran just before
    // the default budget's second retry, and failed when scheduling ran late.
    // Both attempts are cold, so firstAnswerTimeoutMs governs their 15 ms
    // answer deadline; the first retry delay remains 80 ms.
    const machine = new BrowserWebRTCSession({ pcFactory, answerTimeoutMs: 15, firstAnswerTimeoutMs: 15, retryDelayMs: 80, maxRetries: 1 })
    machine.onFallback(onFallback)

    try {
      machine.start(sendOffer)
      await vi.advanceTimersByTimeAsync(0)
      expect(sendOffer).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(14)
      expect(onFallback).not.toHaveBeenCalled()
      await vi.advanceTimersByTimeAsync(1)
      expect(onFallback).toHaveBeenCalledTimes(1)
      expect(pcs).toHaveLength(1)
      expect(pcs[0].close).toHaveBeenCalledTimes(1)

      await vi.advanceTimersByTimeAsync(79)
      expect(pcs).toHaveLength(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(pcs).toHaveLength(2)
      expect(sendOffer).toHaveBeenCalledTimes(2)

      await vi.advanceTimersByTimeAsync(14)
      expect(onFallback).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(onFallback).toHaveBeenCalledTimes(2)
      expect(pcs[1].close).toHaveBeenCalledTimes(1)
      expect(onFallback.mock.calls).toEqual([['answer-timeout'], ['answer-timeout']])

      // Keep the original no-third-peer assertion, then go far past the
      // 160 ms second-retry window (80 * 2). Checking only 120 ms after the
      // second fallback could pass even if the one-retry guard was broken.
      await vi.advanceTimersByTimeAsync(120)
      expect(pcs).toHaveLength(2)
      await vi.advanceTimersByTimeAsync(5_000)
      expect(pcs).toHaveLength(2)
      expect(onFallback).toHaveBeenCalledTimes(2)
      expect(sendOffer).toHaveBeenCalledTimes(2)
      expect(vi.getTimerCount()).toBe(0)

      // Only a fresh start re-arms the exhausted single-retry budget.
      machine.start(sendOffer)
      expect(pcs).toHaveLength(3)
      await vi.advanceTimersByTimeAsync(0)
      await vi.advanceTimersByTimeAsync(15)
      expect(onFallback).toHaveBeenCalledTimes(3)
      await vi.advanceTimersByTimeAsync(80)
      expect(pcs).toHaveLength(4)
      expect(sendOffer).toHaveBeenCalledTimes(4)
      await vi.advanceTimersByTimeAsync(15)
      await vi.advanceTimersByTimeAsync(5_000)
      expect(onFallback).toHaveBeenCalledTimes(4)
      expect(pcs).toHaveLength(4)
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      machine.stop()
      vi.useRealTimers()
    }
  })

  it('a fresh start() after an explicit stop() re-arms the one-shot retry budget', async () => {
    const pcs: FakePc[] = []
    const pcFactory = () => {
      const pc = makeFakePc()
      pcs.push(pc)
      return asRTCPeerConnection(pc)
    }
    const onFallback = vi.fn()
    // Both start() calls here are cold-start (never-connected) negotiations,
    // so firstAnswerTimeoutMs governs — set to match answerTimeoutMs (15ms)
    // (fix-wave, MED).
    const machine = new BrowserWebRTCSession({ pcFactory, answerTimeoutMs: 15, firstAnswerTimeoutMs: 15, retryDelayMs: 1_000_000 })
    machine.onFallback(onFallback)

    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pcs[0])
    await wait(40) // exhausts the (very long) retry budget by fallback #1
    expect(onFallback).toHaveBeenCalledTimes(1)
    expect(pcs).toHaveLength(1)

    machine.stop()
    machine.start(vi.fn()) // a fresh re-attach — resets retriedOnce
    expect(pcs).toHaveLength(2)
    await driveToOfferSent(pcs[1])
    await wait(40)
    // The re-armed budget lets this fall back too, on its own account.
    expect(onFallback).toHaveBeenCalledTimes(2)
  })
})

describe('BrowserWebRTCSession — applyState', () => {
  it('triggers a fallback with the frame\'s reason when available:false arrives while offering', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()

    machine.applyState({ available: false, reason: 'not_capable' })

    expect(onFallback).toHaveBeenCalledWith('not_capable')
    expect(machine.state).toBe('fallback')
  })

  it('falls back with a generic reason when available:false arrives with no reason field', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await flush()

    machine.applyState({ available: false })

    expect(onFallback).toHaveBeenCalledWith('unavailable')
  })

  it('is a no-op when available:true — starting a session on an available signal is the caller\'s job, not applyState\'s', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    machine.applyState({ available: true })

    expect(machine.state).toBe('connected')
    expect(pc.close).not.toHaveBeenCalled()
  })

  it('is a no-op when the machine was never started (idle)', () => {
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(makeFakePc()) })
    machine.onFallback(onFallback)

    machine.applyState({ available: false, reason: 'disabled' })

    expect(onFallback).not.toHaveBeenCalled()
    expect(machine.state).toBe('idle')
  })
})

describe('BrowserWebRTCSession — applyState honors active:false after connection (MED, fix-wave B)', () => {
  it('falls back (default reason "stream-stopped") when available:true but active:false arrives after the machine has connected', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    machine.applyState({ available: true, active: false })

    expect(onFallback).toHaveBeenCalledWith('stream-stopped')
    expect(machine.state).toBe('fallback')
    expect(pc.close).toHaveBeenCalled()
  })

  it('prefers the frame\'s own reason over the default when active:false arrives with one', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    machine.applyState({ available: true, active: false, reason: 'error' })

    expect(onFallback).toHaveBeenCalledWith('error')
  })

  it('is a no-op for active:false while still offering — not yet connected', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), retryDelayMs: 100_000 })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    machine.applyState({ available: true, active: false })

    expect(onFallback).not.toHaveBeenCalled()
    expect(machine.state).toBe('offering')
  })

  it('stays connected for available:true with active:true, or with active omitted entirely', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    machine.applyState({ available: true, active: true })
    machine.applyState({ available: true })

    expect(onFallback).not.toHaveBeenCalled()
    expect(machine.state).toBe('connected')
  })
})

describe('BrowserWebRTCSession — applyState reacts promptly to a reported reason while offering (fix-wave C, "first-offer failure never surfaced" defect)', () => {
  it('falls back IMMEDIATELY — no waiting for the cold-start answer timeout — when a first-offer failure arrives as available:true + reason while still offering', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    // Deliberately huge cold-start answer timeout AND retry delay: before
    // this fix, `applyState({available:true, reason:'error'})` while
    // `offering` was a complete no-op (neither the available:false branch
    // nor the active===false-while-connected branch matched — the gateway
    // never sends an explicit `active:false` on the wire, only `true` or
    // omitted, per `sendWebRTCState`'s `if active { f.Active = boolPtr(true) }`
    // encoding). Without the fix this assertion would fail immediately
    // (onFallback never called, state stuck at 'offering') rather than
    // merely being slow — proving the reaction is synchronous to the
    // server's report, not gated behind any timer.
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      firstAnswerTimeoutMs: 100_000,
      retryDelayMs: 100_000,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    expect(machine.state).toBe('offering')

    // Exactly the gateway's real HandleViewerOffer-failure frame shape
    // (available:true, active omitted, reason:"error" —
    // pkg/gateway/browser_webrtc.go:347's
    // `sendWebRTCState(wc, sessID, viewerID, true, false, false, "error")`).
    machine.applyState({ available: true, reason: 'error' })

    expect(onFallback).toHaveBeenCalledWith('error')
    expect(machine.state).toBe('fallback')
    expect(pc.close).toHaveBeenCalled()
  })

  it('is forward-compatible with an unrecognized/future reason value (e.g. a prospective "ingest_timeout") while offering — reacts the same way, passing the reason straight through rather than treating it as a capability gate', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      firstAnswerTimeoutMs: 100_000,
      retryDelayMs: 100_000,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    machine.applyState({ available: true, reason: 'ingest_timeout' })

    expect(onFallback).toHaveBeenCalledWith('ingest_timeout')
    expect(machine.state).toBe('fallback')
  })

  // UAT case 16 — the gateway's free-text cause must reach the panel, not
  // stop at the machine. Before this, applyState read only `reason` and the
  // cause the gateway had already computed was discarded one layer below the
  // component that renders the error.
  it('forwards the gateway-reported cause (reason_detail) to onFallback alongside the reason', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      firstAnswerTimeoutMs: 100_000,
      retryDelayMs: 100_000,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    const cause =
      'capture session: create encoder target: browser: timed out after 20s waiting for the browser to attach the tab (target may be unresponsive)'
    machine.applyState({ available: false, reason: 'error', reason_detail: cause })

    expect(onFallback).toHaveBeenCalledWith('error', cause)
  })

  it('still calls onFallback with the reason ALONE when the gateway sent no cause — the local fallbacks have none to give', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      firstAnswerTimeoutMs: 100_000,
      retryDelayMs: 100_000,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    machine.applyState({ available: false, reason: 'disabled' })

    expect(onFallback).toHaveBeenCalledWith('disabled')
  })

  it('also reacts promptly to a reported reason once already connected (unchanged/still-covered case)', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), retryDelayMs: 100_000 })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    machine.applyState({ available: true, reason: 'error' })

    expect(onFallback).toHaveBeenCalledWith('error')
    expect(machine.state).toBe('fallback')
  })

  it('still arms exactly one automatic retry (at the configured retryDelayMs) after an offering-stage reason fallback — the single-retry budget is unaffected by reacting sooner', async () => {
    const pcs: FakePc[] = []
    const pcFactory = () => {
      const pc = makeFakePc()
      pcs.push(pc)
      return asRTCPeerConnection(pc)
    }
    const machine = new BrowserWebRTCSession({ pcFactory, firstAnswerTimeoutMs: 100_000, retryDelayMs: 40 })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pcs[0])

    machine.applyState({ available: true, reason: 'error' })
    expect(pcs).toHaveLength(1) // no new PC yet — the retry timer just armed

    await wait(20)
    expect(pcs).toHaveLength(1) // not yet — well before the 40ms retry delay

    await wait(40) // past the 40ms retry delay (t=60ms total)
    expect(pcs).toHaveLength(2) // exactly one retry fired
  })

  it('the routine post-attach re-announcement (available:true, no reason, active omitted) stays a no-op while offering', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    machine.applyState({ available: true })

    expect(onFallback).not.toHaveBeenCalled()
    expect(machine.state).toBe('offering')
  })
})

describe('BrowserWebRTCSession — sendOffer failure (MED, fix-wave B)', () => {
  it('falls back immediately with "offer-send-failed" when sendOffer returns false, without waiting for the answer timeout', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      // Deliberately huge — if the immediate-fallback path did NOT fire, the
      // fallback would never fire either, within this test's real-timer
      // window, so a false pass here can only mean the immediate path works.
      answerTimeoutMs: 100_000,
    })
    machine.onFallback(onFallback)
    const sendOffer = vi.fn(() => false)
    realClockSessions.add(machine)
    machine.start(sendOffer)
    await driveToOfferSent(pc)

    expect(sendOffer).toHaveBeenCalledWith({ sdp: fakeMediaOfferSdp, offer_id: 1 })
    expect(onFallback).toHaveBeenCalledWith('offer-send-failed')
    expect(machine.state).toBe('fallback')
    expect(pc.close).toHaveBeenCalled()
  })

  it('does NOT treat a void/undefined sendOffer return as a failure — only an explicit false, so callers that do not report send success are unaffected', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn()) // vi.fn() returns undefined, not a boolean
    await driveToOfferSent(pc)

    expect(onFallback).not.toHaveBeenCalled()
    expect(machine.state).toBe('offering') // still waiting on the answer, not fallen back
  })
})

describe('BrowserWebRTCSession — ICE gathering timeout (LOW, fix-wave B)', () => {
  it('proceeds to send the offer with a PARTIAL (non-empty) candidate set if iceGatheringState never reaches complete within iceGatheringTimeoutMs', async () => {
    vi.useFakeTimers()
    try {
      const pc = makeFakePc()
      // A non-empty (but incomplete) candidate set — the "proceed anyway"
      // case, distinct from an EMPTY set (which is refused outright — see
      // the sibling "refuses to ship" test below, SMALL-1 fix).
      pc.createOffer = vi.fn(async () => ({
        type: 'offer',
        sdp: 'fake-offer-sdp\na=candidate:1 1 UDP 2122260223 10.0.0.1 12345 typ host\n',
      }))
      const sendOffer = vi.fn(() => true)
      const machine = new BrowserWebRTCSession({
        pcFactory: () => asRTCPeerConnection(pc),
        iceGatheringTimeoutMs: 50,
      })
      machine.start(sendOffer)
      await vi.advanceTimersByTimeAsync(0) // let createOffer/setLocalDescription settle

      // iceGatheringState is left at its default 'new' — never reaches
      // 'complete' — so only the timeout can unblock this.
      expect(sendOffer).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(50)

      expect(sendOffer).toHaveBeenCalled()
      expect(machine.state).toBe('offering') // now waiting on the answer timeout instead
    } finally {
      vi.useRealTimers()
    }
  })

  // SMALL-1 fix (external review, 2026-08-13): a prior revision (277cf7b7)
  // titled itself "refuse to ship an empty offer" but only ever logged a
  // console.warn and shipped the offer anyway — the commit message
  // overclaimed what the code did. This proves the genuine refusal.
  it('refuses to ship an offer with ZERO gathered candidates — falls back honestly instead of shipping it', async () => {
    vi.useFakeTimers()
    try {
      const pc = makeFakePc('fake-offer-sdp')
      const sendOffer = vi.fn(() => true)
      const onFallback = vi.fn()
      const machine = new BrowserWebRTCSession({
        pcFactory: () => asRTCPeerConnection(pc),
        iceGatheringTimeoutMs: 50,
      })
      machine.onFallback(onFallback)
      machine.start(sendOffer)
      await vi.advanceTimersByTimeAsync(0)

      await vi.advanceTimersByTimeAsync(50)

      // The offer must never go out — an empty, non-trickle offer can only
      // ever fail 30s later with no indication why, so this reports a real,
      // visible reason immediately instead.
      expect(sendOffer).not.toHaveBeenCalled()
      expect(onFallback).toHaveBeenCalledWith('ice-gathering-empty')
      expect(machine.state).toBe('fallback')
      expect(pc.close).toHaveBeenCalled() // the dead PC is torn down, not left dangling
    } finally {
      vi.useRealTimers()
    }
  })

  it('does not fire onFallback if stop() lands before the ICE-gathering timeout', async () => {
    vi.useFakeTimers()
    try {
      const pc = makeFakePc()
      const sendOffer = vi.fn(() => true)
      const onFallback = vi.fn()
      const machine = new BrowserWebRTCSession({
        pcFactory: () => asRTCPeerConnection(pc),
        iceGatheringTimeoutMs: 50,
      })
      machine.onFallback(onFallback)
      machine.start(sendOffer)
      await vi.advanceTimersByTimeAsync(0)
      machine.stop()
      await vi.advanceTimersByTimeAsync(80)
      expect(onFallback).not.toHaveBeenCalled()
      expect(sendOffer).not.toHaveBeenCalled()
      expect(machine.state).toBe('idle')
    } finally {
      vi.useRealTimers()
    }
  })

  it('still resolves via the real ICE-gathering-complete event (not the timeout) when gathering finishes first', async () => {
    vi.useFakeTimers()
    try {
      const pc = makeFakePc()
      const sendOffer = vi.fn(() => true)
      const machine = new BrowserWebRTCSession({
        pcFactory: () => asRTCPeerConnection(pc),
        iceGatheringTimeoutMs: 3000,
      })
      machine.start(sendOffer)
      await vi.advanceTimersByTimeAsync(0)

      pc.iceGatheringState = 'complete'
      pc.onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(0)

      expect(sendOffer).toHaveBeenCalledWith({ sdp: fakeMediaOfferSdp, offer_id: 1 })
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('BrowserWebRTCSession — applyAnswer defensive no-ops', () => {
  it('does not throw and stays idle when called before start()', () => {
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(makeFakePc()) })
    expect(() => machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })).not.toThrow()
    expect(machine.state).toBe('idle')
  })
})

describe('BrowserWebRTCSession — stop()', () => {
  it('closes the peer connection and data channel, and cancels a pending automatic retry', async () => {
    const pc = makeFakePc()
    const onFallback = vi.fn()
    const machine = new BrowserWebRTCSession({
      pcFactory: () => asRTCPeerConnection(pc),
      // Cold-start (never-connected) negotiation — firstAnswerTimeoutMs
      // governs, so set it to match answerTimeoutMs (fix-wave, MED).
      answerTimeoutMs: 10,
      firstAnswerTimeoutMs: 10,
      retryDelayMs: 20,
    })
    machine.onFallback(onFallback)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)

    await wait(30) // triggers the answer-timeout fallback + schedules a retry
    expect(onFallback).toHaveBeenCalledTimes(1)
    expect(pc.close).toHaveBeenCalledTimes(1)

    machine.stop()

    // The retry that WOULD have fired ~20ms after the fallback must not —
    // stop() cancels it.
    await wait(60)
    expect(onFallback).toHaveBeenCalledTimes(1)
    expect(machine.state).toBe('idle')
  })

  it('closes an active (connected) peer connection and data channel', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToConnected(pc)

    machine.stop()

    expect(pc.close).toHaveBeenCalledTimes(1)
    expect(pc.dataChannel.close).toHaveBeenCalledTimes(1)
    expect(machine.state).toBe('idle')
  })

  it('is safe to call when never started (idle → idle no-op)', () => {
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(makeFakePc()) })
    expect(() => machine.stop()).not.toThrow()
    expect(machine.state).toBe('idle')
  })
})

// Regression: the 2026-07-30 Batam/VPN UAT. The retry budget used to be a
// one-shot boolean (`retriedOnce`), so after a SINGLE failed re-offer the
// panel was stranded in the JPEG ("picture mode") sink for the rest of the
// session — which is exactly what the operator hit: the stream degraded and
// never came back. The budget is now a counter with exponential backoff that
// resets on every successful connect.
describe('BrowserWebRTCSession — retry budget (2026-07-30 UAT: permanent picture-mode stranding)', () => {
  // Drives the pc at `idx` to "offer sent", then lets its answer time out —
  // i.e. fails exactly one negotiation attempt.
  async function failAttempt(pcs: FakePc[], idx: number): Promise<void> {
    await vi.advanceTimersByTimeAsync(0)
    pcs[idx].iceGatheringState = 'complete'
    pcs[idx].onicegatheringstatechange?.()
    await vi.advanceTimersByTimeAsync(20)
  }

  it('retries repeatedly with exponential backoff rather than giving up after one re-offer', async () => {
    vi.useFakeTimers()
    try {
      const pcs: FakePc[] = []
      const pcFactory = () => {
        const pc = makeFakePc()
        pcs.push(pc)
        return asRTCPeerConnection(pc)
      }
      const machine = new BrowserWebRTCSession({
        pcFactory,
        answerTimeoutMs: 20,
        firstAnswerTimeoutMs: 20,
        retryDelayMs: 1000,
        maxRetries: 3,
      })
      machine.start(vi.fn())
      await failAttempt(pcs, 0)
      expect(pcs).toHaveLength(1)

      // Retry 1 at retryDelayMs * 2^0.
      await vi.advanceTimersByTimeAsync(1000)
      expect(pcs).toHaveLength(2)
      await failAttempt(pcs, 1)

      // Retry 2 at retryDelayMs * 2^1. PRE-FIX THIS NEVER HAPPENED — the
      // one-shot flag had already been consumed, so the session stayed in
      // 'fallback' forever.
      await vi.advanceTimersByTimeAsync(2000)
      expect(pcs).toHaveLength(3)
      await failAttempt(pcs, 2)

      // Retry 3 at retryDelayMs * 2^2 — the last one maxRetries allows.
      await vi.advanceTimersByTimeAsync(4000)
      expect(pcs).toHaveLength(4)
      await failAttempt(pcs, 3)

      // Budget exhausted: no further attempt, however long we wait.
      await vi.advanceTimersByTimeAsync(120_000)
      expect(pcs).toHaveLength(4)
    } finally {
      vi.useRealTimers()
    }
  })

  it('resets the retry budget after a successful connect, so a later blip gets a full set of attempts', async () => {
    vi.useFakeTimers()
    try {
      const pcs: FakePc[] = []
      const pcFactory = () => {
        const pc = makeFakePc()
        pcs.push(pc)
        return asRTCPeerConnection(pc)
      }
      const machine = new BrowserWebRTCSession({
        pcFactory,
        answerTimeoutMs: 20,
        firstAnswerTimeoutMs: 20,
        retryDelayMs: 1000,
        maxRetries: 1,
      })
      machine.start(vi.fn())

      // Attempt 1 FAILS, consuming the single retry the budget allows.
      await failAttempt(pcs, 0)
      await vi.advanceTimersByTimeAsync(1000)
      expect(pcs).toHaveLength(2)

      // Attempt 2 CONNECTS — this must clear the consumed count.
      await vi.advanceTimersByTimeAsync(0)
      pcs[1].iceGatheringState = 'complete'
      pcs[1].onicegatheringstatechange?.()
      machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'sdp', capture_id: 'capture-1', capture_generation: 1, offer_id: 2 })
      await vi.advanceTimersByTimeAsync(0)
      pcs[1].iceConnectionState = 'connected'
      pcs[1].oniceconnectionstatechange?.()
      expect(machine.state).toBe('connected')

      // Now the working connection dies. Because the success above reset the
      // budget, this must buy a FRESH retry. Pre-fix — and with a
      // non-resetting counter — the budget was already spent by attempt 1 and
      // this blip would strand the panel in the JPEG sink permanently.
      pcs[1].iceConnectionState = 'failed'
      pcs[1].oniceconnectionstatechange?.()
      expect(machine.state).toBe('fallback')

      await vi.advanceTimersByTimeAsync(1000)
      expect(pcs).toHaveLength(3)
    } finally {
      vi.useRealTimers()
    }
  })
})

// ADR-062 tier 3. A hard-coded public STUN server can only help a client that
// is able to hole-punch; the client this tier exists for cannot. The gateway
// mints short-lived TURN credentials per viewer and sends them on the same
// frame that says "you may offer".
describe('gateway-supplied ICE servers', () => {
  it('keeps STUN and appends the gateway relay with its credentials', () => {
    const seen: RTCConfiguration[] = []
    const OriginalPC = globalThis.RTCPeerConnection
    // @ts-expect-error - jsdom has no RTCPeerConnection; record the config instead.
    globalThis.RTCPeerConnection = function (cfg: RTCConfiguration) {
      seen.push(cfg)
      return {} as RTCPeerConnection
    }
    try {
      pcFactoryWithICEServers([
        { urls: ['turn:203.0.113.9:30000?transport=udp'], username: '1750:viewer-1', credential: 'secret' },
      ])()
    } finally {
      globalThis.RTCPeerConnection = OriginalPC
    }

    expect(seen).toHaveLength(1)
    const servers = seen[0].iceServers ?? []
    expect(servers.length).toBe(2)
    expect(JSON.stringify(servers[0])).toContain('stun:')
    expect(servers[1]).toMatchObject({
      urls: ['turn:203.0.113.9:30000?transport=udp'],
      username: '1750:viewer-1',
      credential: 'secret',
    })
  })

  it('drops entries with no urls rather than handing Chrome an empty server', () => {
    const seen: RTCConfiguration[] = []
    const OriginalPC = globalThis.RTCPeerConnection
    // @ts-expect-error - see above.
    globalThis.RTCPeerConnection = function (cfg: RTCConfiguration) {
      seen.push(cfg)
      return {} as RTCPeerConnection
    }
    try {
      pcFactoryWithICEServers([{ urls: [] }])()
    } finally {
      globalThis.RTCPeerConnection = OriginalPC
    }
    expect((seen[0].iceServers ?? []).length).toBe(1)
  })

  it('never replaces a test-injected pcFactory — a gateway frame must not turn a fake PC into a real one', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
    machine.setICEServers([{ urls: ['turn:203.0.113.9:30000'], username: 'u', credential: 'c' }])
    const sendOffer = vi.fn(() => true)
    realClockSessions.add(machine)
    machine.start(sendOffer)
    await vi.waitFor(() => expect(pc.createOffer).toHaveBeenCalled())
    machine.stop()
  })
})

describe('BrowserWebRTCSession — capture and attempt identity', () => {
  it('ignores callbacks captured from a peer that was stopped and replaced', async () => {
    const oldPc = makeFakePc()
    const newPc = makeFakePc()
    const peers = [oldPc, newPc]
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(peers.shift()!), maxRetries: 0 })
    const onStream = vi.fn()
    machine.onStream(onStream)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(oldPc)
    const staleTrack = oldPc.ontrack!
    const staleIce = oldPc.oniceconnectionstatechange!
    machine.stop()
    machine.start(vi.fn())
    await driveToOfferSent(newPc)
    oldPc.iceConnectionState = 'connected'
    staleIce()
    staleTrack({ streams: [{}], track: {} } as unknown as RTCTrackEvent)
    expect(machine.state).toBe('offering')
    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'current-answer', capture_id: 'capture-1', capture_generation: 1, offer_id: 2 })
    await flush()
    expect(onStream.mock.calls).toEqual([])
    machine.stop()
  })

  it('rejects an unbound answer without applying it to a peer', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), maxRetries: 0 })
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    expect(machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'unbound' })).toBe(false)
    expect(pc.setRemoteDescription.mock.calls).toEqual([])
    machine.stop()
  })

  it('binds a fresh viewer offer and its accepted answer to the requested capture pair', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), maxRetries: 0 })
    const send = vi.fn()
    const expected = { captureId: 'capture-current', generation: 2 }
    realClockSessions.add(machine)
    machine.start(send, expected)
    expected.captureId = 'mutated-by-caller'
    expected.generation = 3
    await driveToOfferSent(pc)
    expect(send.mock.calls).toEqual([[{ sdp: fakeMediaOfferSdp, offer_id: 1, capture_id: 'capture-current', capture_generation: 2 }]])
    const answer = { type: 'browser_webrtc_answer' as const, sdp: 'answer', offer_id: 1, capture_id: 'capture-current', capture_generation: 2 }
    expect(machine.applyAnswer({ ...answer, capture_id: 'capture-old' })).toBe(false)
    expect(machine.applyAnswer({ ...answer, capture_generation: 1 })).toBe(false)
    expect(pc.setRemoteDescription.mock.calls).toEqual([])
    expect(machine.applyAnswer(answer)).toBe(true)
    await flush()
    expect(pc.setRemoteDescription.mock.calls).toEqual([[{ type: 'answer', sdp: 'answer' }]])
    machine.stop()
  })

  it('rejects a late answer for an older attempt even when capture and generation match', async () => {
    const oldPc = makeFakePc()
    const newPc = makeFakePc()
    const peers = [oldPc, newPc]
    const send = vi.fn()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(peers.shift()!), maxRetries: 0 })
    realClockSessions.add(machine)
    machine.start(send)
    await driveToOfferSent(oldPc)
    machine.stop()
    machine.start(send)
    await driveToOfferSent(newPc)
    const answer = { type: 'browser_webrtc_answer' as const, sdp: 'old-answer', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 }
    expect(machine.applyAnswer(answer)).toBe(false)
    expect(newPc.setRemoteDescription.mock.calls).toEqual([])
    expect(machine.applyAnswer({ ...answer, sdp: 'current-answer', offer_id: 2 })).toBe(true)
    await flush()
    expect(newPc.setRemoteDescription.mock.calls).toEqual([[{ type: 'answer', sdp: 'current-answer' }]])
    machine.stop()
  })

  it('publishes tracks only after the current answer succeeds and includes its server identity', async () => {
    const pc = makeFakePc()
    let resolveAnswer!: () => void
    pc.setRemoteDescription.mockImplementation(() => new Promise<void>(resolve => { resolveAnswer = resolve }))
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), maxRetries: 0 })
    const onStream = vi.fn()
    machine.onStream(onStream)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    const stream = {} as MediaStream
    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'answer', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    pc.ontrack!({ streams: [stream], track: {} } as unknown as RTCTrackEvent)
    expect(onStream.mock.calls).toEqual([])
    resolveAnswer()
    await flush()
    expect(onStream.mock.calls).toEqual([[stream, { captureId: 'capture-1', generation: 1, offerId: 1 }]])
    machine.stop()
  })
  it('invalidates peer identity before closing a failed peer can emit a track callback', async () => {
    const pc = makeFakePc()
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc), maxRetries: 0 })
    const onStream = vi.fn()
    machine.onStream(onStream)
    realClockSessions.add(machine)
    machine.start(vi.fn())
    await driveToOfferSent(pc)
    machine.applyAnswer({ type: 'browser_webrtc_answer', sdp: 'answer', capture_id: 'capture-1', capture_generation: 1, offer_id: 1 })
    await flush()
    pc.close.mockImplementation(() => pc.ontrack!({ streams: [{}], track: {} } as unknown as RTCTrackEvent))
    machine.applyState({ available: false })
    expect(onStream.mock.calls).toEqual([])
    expect(machine.state).toBe('fallback')
    machine.stop()
  })

})


describe('BrowserWebRTCSession — receiver liveness', () => {
  it.each(['closed', 'failed', 'ended'] as const)('retires a proven %s receiver without relying on a browser event and offers media again', async (failure) => {
    vi.useFakeTimers()
    const pc = makeFakePc(), replacement = makeFakePc()
    pc.iceGatheringState = replacement.iceGatheringState = 'complete'
    const factory = vi.fn().mockReturnValueOnce(asRTCPeerConnection(pc)).mockReturnValue(asRTCPeerConnection(replacement))
    const machine = new BrowserWebRTCSession({ pcFactory: factory, retryDelayMs: 1000 })
    const onFallback = vi.fn(), sendOffer = vi.fn()
    machine.onFallback(onFallback)
    try {
      machine.start(sendOffer)
      await vi.advanceTimersByTimeAsync(0)
      pc.iceConnectionState = 'connected'; pc.oniceconnectionstatechange?.()
      const track = { kind: 'video', readyState: 'live' }
      pc.ontrack?.({ track, streams: [new FakeMediaStream([track as MediaStreamTrack])] } as unknown as RTCTrackEvent)
      if (failure === 'ended') track.readyState = 'ended'
      else Object.assign(pc, { connectionState: failure, iceConnectionState: failure })
      await vi.advanceTimersByTimeAsync(250)
      expect(onFallback.mock.calls).toEqual([[failure === 'ended' ? 'video-track-ended' : failure === 'closed' ? 'media-closed' : 'connection-failed']])
      expect(machine.state).toBe('fallback')
      expect(pc.close).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1000)
      expect(factory).toHaveBeenCalledTimes(2)
      expect(sendOffer).toHaveBeenCalledTimes(2)
      machine.stop()
      expect(vi.getTimerCount()).toBe(0)
    } finally { machine.stop(); vi.useRealTimers() }
  })

  it('does not treat an unchanged live picture as failure, and ignores retired receiver callbacks', async () => {
    vi.useFakeTimers()
    const pc = makeFakePc(), replacement = makeFakePc()
    pc.iceGatheringState = replacement.iceGatheringState = 'complete'
    const peers = [pc, replacement]
    const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(peers.shift()!), maxRetries: 0 })
    const onFallback = vi.fn(); machine.onFallback(onFallback)
    try {
      machine.start(vi.fn()); await vi.advanceTimersByTimeAsync(0)
      pc.iceConnectionState = 'connected'; pc.oniceconnectionstatechange?.()
      const track = { kind: 'video', readyState: 'live' }
      pc.ontrack?.({ track, streams: [new FakeMediaStream([track as MediaStreamTrack])] } as unknown as RTCTrackEvent)
      await vi.advanceTimersByTimeAsync(10000)
      expect(machine.state).toBe('connected'); expect(onFallback).not.toHaveBeenCalled()
      const retiredCallback = (pc as unknown as RTCPeerConnection).onconnectionstatechange
      machine.stop(); expect(vi.getTimerCount()).toBe(0)
      machine.start(vi.fn()); await vi.advanceTimersByTimeAsync(0)
      replacement.iceConnectionState = 'connected'; replacement.oniceconnectionstatechange?.()
      Object.assign(pc, { connectionState: 'closed' }); track.readyState = 'ended'
      retiredCallback?.call(asRTCPeerConnection(pc), new Event('connectionstatechange'))
      await vi.advanceTimersByTimeAsync(250)
      expect(machine.state).toBe('connected'); expect(onFallback).not.toHaveBeenCalled()
      machine.stop(); expect(vi.getTimerCount()).toBe(0)
    } finally { machine.stop(); vi.useRealTimers() }
  })
})

it('owns opt-in receiver diagnostics for exactly the media peer lifetime', async () => {
  vi.useFakeTimers()
  window.history.replaceState({}, '', '/?browserVideoDiagnostics=1')
  const getStats = vi.fn(async () => new Map() as RTCStatsReport)
  const pc = Object.assign(makeFakePc(), { getStats })
  const machine = new BrowserWebRTCSession({ pcFactory: () => asRTCPeerConnection(pc) })
  try {
    machine.start(vi.fn(() => true))
    await vi.advanceTimersByTimeAsync(1000)
    expect(getStats).toHaveBeenCalledTimes(1)
    expect(window.__omnipusVideoDiagnostics?.samples).toHaveLength(1)
    machine.stop()
    await vi.advanceTimersByTimeAsync(2000)
    expect(getStats).toHaveBeenCalledTimes(1)
  } finally {
    machine.stop(); vi.useRealTimers(); window.history.replaceState({}, '', '/')
    delete window.__omnipusVideoDiagnostics
  }
})

const gatheringDeadlineMs = 12_000
const addressGraceMs = 500
const firstRetryMs = 1_000
const retryDelaysMs = [1_000, 2_000, 4_000, 8_000, 16_000, 32_000, 64_000, 128_000, 256_000]
const maxAttempts = 9
const disconnectedGraceMs = 15_000
const relayConfig: RTCConfiguration = { iceServers: [{ urls: ['turn:relay.example.test:3478'] }] }
const stunCandidate = 'a=candidate:2 1 UDP 1686052607 198.51.100.10 12345 typ srflx raddr 192.0.2.10 rport 12345'
const relayCandidate = 'a=candidate:3 1 UDP 16777215 203.0.113.10 12345 typ relay raddr 198.51.100.10 rport 12345'

function candidateSdp(...addresses: string[]) {
  return ['fake-offer-sdp', ...addresses].join('\r\n') + (addresses.length ? '\r\n' : '')
}

function makeGatheringPeer(config: RTCConfiguration) {
  const pc = Object.assign(new EventTarget(), makeFakePc(candidateSdp()), {
    iceGatheringState: 'gathering',
    onicecandidate: null as ((event: RTCPeerConnectionIceEvent) => void) | null,
    getConfiguration: () => config,
  })
  const channel = Object.assign(new EventTarget(), pc.dataChannel)
  pc.createDataChannel.mockReturnValue(channel)
  pc.setLocalDescription.mockImplementation(async (description: NonNullable<FakePc['localDescription']>) => {
    pc.localDescription = description
  })
  return Object.assign(pc, { dataChannel: channel })
}

type GatheringPeer = ReturnType<typeof makeGatheringPeer>
type ConnectionEvent =
  | { kind: 'unsteady' }
  | { kind: 'dropped'; reason: string; cause: 'network_lost' | 'no_answer' | 'server_closed' | 'other'; retrying: boolean; detail?: string }
  | { kind: 'trying-again'; attempt: number; maxAttempts: number; inMs: number }
  | { kind: 'back'; attempts: number; downMs: number }

const unsteady: ConnectionEvent = { kind: 'unsteady' }
const drop = (reason: string, cause: Extract<ConnectionEvent, { kind: 'dropped' }>['cause'], retrying = true): ConnectionEvent =>
  ({ kind: 'dropped', reason, cause, retrying })
const retry = (attempt: number, inMs: number): ConnectionEvent => ({ kind: 'trying-again', attempt, maxAttempts, inMs })
const back = (attempts: number, downMs: number): ConnectionEvent => ({ kind: 'back', attempts, downMs })
const advance = (ms: number) => vi.advanceTimersByTimeAsync(ms)

function updateGathering(peer: GatheringPeer, ...addresses: string[]) {
  peer.localDescription = { type: 'offer', sdp: candidateSdp(...addresses) }
  const line = addresses.at(-1)
  const event = Object.assign(new Event('icecandidate'), {
    candidate: line ? { candidate: line.slice(2) } : null,
  }) as RTCPeerConnectionIceEvent
  peer.onicecandidate?.(event)
  peer.dispatchEvent(event)
}

async function finishGathering(peer: GatheringPeer) {
  peer.iceGatheringState = 'complete'
  peer.onicegatheringstatechange?.()
  peer.dispatchEvent(new Event('icegatheringstatechange'))
  const event = Object.assign(new Event('icecandidate'), { candidate: null }) as RTCPeerConnectionIceEvent
  peer.onicecandidate?.(event)
  peer.dispatchEvent(event)
  await advance(0)
}

function reportIce(peer: GatheringPeer, state: RTCIceConnectionState) {
  peer.iceConnectionState = state
  peer.oniceconnectionstatechange?.()
  peer.dispatchEvent(new Event('iceconnectionstatechange'))
}

function closeInputChannel(peer: GatheringPeer) {
  peer.dataChannel.readyState = 'closed'
  peer.dataChannel.onclose?.()
  peer.dataChannel.dispatchEvent(new Event('close'))
}

function makeLiveBrowserConnectionHarness(sessions: BrowserWebRTCSession[]) {
  function harness({ config = {}, ...options }: { config?: RTCConfiguration; retryDelayMs?: number } = {}) {
    const peers: GatheringPeer[] = []
    const createPeer = vi.fn(() => {
      const peer = makeGatheringPeer(config)
      peers.push(peer)
      return asRTCPeerConnection(peer)
    })
    const session = new BrowserWebRTCSession({ ...options, pcFactory: createPeer })
    sessions.push(session)
    const send = vi.fn(() => true)
    const events: ConnectionEvent[] = []
    const peerCountsAtEvent: number[] = []
    const closedPeersAtEvent: number[] = []
    const timersAtEvent: number[] = []
    // The test can load before the callback exists, but an absent callback cannot prove silence.
    const observer = session as BrowserWebRTCSession & { onConnectionEvent?: (cb: (event: ConnectionEvent) => void) => void }
    let onEvent: ((event: ConnectionEvent) => void) | undefined
    observer.onConnectionEvent?.(event => {
      events.push(event)
      peerCountsAtEvent.push(peers.length)
      closedPeersAtEvent.push(peers.filter(peer => peer.close.mock.calls.length > 0).length)
      timersAtEvent.push(vi.getTimerCount())
      onEvent?.(event)
    })
    function expectEvents(expected: ConnectionEvent[]) {
      expect(typeof observer.onConnectionEvent, 'no connection events are reported').toBe('function')
      expect(events, 'complete connection event sequence').toStrictEqual(expected)
    }
    function expectOffers(...sdps: string[]) {
      expect(send.mock.calls, 'offers sent').toEqual(sdps.map((sdp, i) => [{ sdp, offer_id: i + 1 }]))
    }
    async function start() {
      session.start(send)
      await advance(0)
      expect(createPeer).toHaveBeenCalledTimes(1)
      return peers[0]
    }
    async function readyOffer(peer: GatheringPeer) {
      updateGathering(peer, fakeHostCandidate)
      await finishGathering(peer)
    }
    async function answer(peer: GatheringPeer, offerId: number) {
      expect(session.applyAnswer({
        type: 'browser_webrtc_answer', sdp: 'answer', offer_id: offerId,
        capture_id: 'picture', capture_generation: 1,
      }), 'the answer belongs to this attempt').toBe(true)
      await advance(0)
      expect(peer.setRemoteDescription.mock.calls).toEqual([[{ type: 'answer', sdp: 'answer' }]])
    }
    return {
      session, send, peers, peerCountsAtEvent, closedPeersAtEvent, timersAtEvent,
      start, expectEvents, expectOffers, readyOffer, answer,
      reportsConnectionEvents: typeof observer.onConnectionEvent === 'function',
      onEvent: (callback: (event: ConnectionEvent) => void) => { onEvent = callback },
    }
  }
  return harness
}

type LiveBrowserConnectionHarness = ReturnType<typeof makeLiveBrowserConnectionHarness>

describe('live browser connection', () => {
  const sessions: BrowserWebRTCSession[] = []

  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  })

  afterEach(() => {
    try {
      sessions.forEach(session => session.stop())
      expect(vi.getTimerCount(), 'timers still running after stop').toBe(0)
    } finally {
      sessions.length = 0
      vi.restoreAllMocks()
      vi.useRealTimers()
    }
  })

  const harness = makeLiveBrowserConnectionHarness(sessions)
  registerAddressGraceTests(harness)
  registerRelayAndRetryGatheringTests(harness)
  registerRetryAndControlReportTests(harness)
  registerPeerInterruptionTests(harness)
  registerMediaSectionTests(harness)
  registerAnswerDeadlineTests(harness)
})

function registerAddressGraceTests(harness: LiveBrowserConnectionHarness) {
  it('sends one offer at one second when the first address arrives at half a second and gathering never ends', async () => {
    const h = harness()
    const peer = await h.start()
    await advance(500)
    updateGathering(peer, fakeHostCandidate)
    await advance(499)
    h.expectOffers()
    await advance(1)
    h.expectOffers(fakeMediaOfferSdp)
    await advance(gatheringDeadlineMs)
    h.expectOffers(fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(1)
  })

  it('does not send another offer when further addresses arrive after twelve seconds', async () => {
    const h = harness()
    const peer = await h.start()
    await advance(500)
    updateGathering(peer, fakeHostCandidate)
    await advance(499)
    h.expectOffers()
    await advance(1)
    h.expectOffers(fakeMediaOfferSdp)
    await advance(gatheringDeadlineMs - 1_000 + 1)
    updateGathering(peer, fakeHostCandidate, stunCandidate)
    await finishGathering(peer)
    h.expectOffers(fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(1)
  })

  it('sends one offer as soon as gathering ends inside the address grace period', async () => {
    const h = harness()
    const peer = await h.start()
    updateGathering(peer, fakeHostCandidate)
    await advance(addressGraceMs - 1)
    h.expectOffers()
    await finishGathering(peer)
    h.expectOffers(fakeMediaOfferSdp)
    await advance(gatheringDeadlineMs)
    h.expectOffers(fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(1)
  })

  it('includes an address found at eleven point eight seconds in the offer at twelve seconds', async () => {
    const h = harness()
    const peer = await h.start()
    await advance(11_800)
    updateGathering(peer, fakeHostCandidate)
    await advance(199)
    h.expectOffers()
    await advance(1)
    h.expectOffers(fakeMediaOfferSdp)
    await advance(1)
    h.expectOffers(fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(1)
  })

  it('refuses an empty offer at the deadline and does not report failure before it', async () => {
    const h = harness()
    // The existing observer exposes this guard on versions without connection events.
    const fallback = vi.fn()
    if (!h.reportsConnectionEvents) {
      const legacy = h.session as { onFallback?: (cb: (reason: string) => void) => void }
      expect(typeof legacy.onFallback, 'no connection events or fallback reports').toBe('function')
      legacy.onFallback?.(fallback)
    }
    const peer = await h.start()
    await advance(gatheringDeadlineMs - 1)
    h.expectOffers()
    if (h.reportsConnectionEvents) h.expectEvents([])
    else expect(fallback.mock.calls).toEqual([])
    await advance(1)
    h.expectOffers()
    if (h.reportsConnectionEvents) h.expectEvents([drop('ice-gathering-empty', 'network_lost'), retry(1, firstRetryMs)])
    else expect(fallback.mock.calls).toEqual([['ice-gathering-empty']])
    expect(peer.close).toHaveBeenCalledTimes(1)
    expect(h.peers).toHaveLength(1)
    h.session.stop()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('refuses an empty offer immediately when gathering ends at one second', async () => {
    const h = harness()
    const peer = await h.start()
    await advance(999)
    h.expectOffers()
    await advance(1)
    await finishGathering(peer)
    h.expectOffers()
    h.expectEvents([drop('ice-gathering-empty', 'network_lost'), retry(1, firstRetryMs)])
    expect(peer.close).toHaveBeenCalledTimes(1)
    expect(h.peers).toHaveLength(1)
  })

  it('counts candidate lines and unusable addresses separately in the gathering refusal', async () => {
    const peer = makeGatheringPeer({})
    const unusable = ['127.0.0.2', '0.0.0.0'].map(address => fakeHostCandidate.replace('192.0.2.10', address))
    // The truncated candidate is a third line, but not a loopback or unspecified address.
    updateGathering(peer, ...unusable, 'a=candidate:3')
    const { promise } = waitForIceGatheringComplete(asRTCPeerConnection(peer), gatheringDeadlineMs)
    await Promise.all([
      expect(promise).rejects.toThrow(/\b3 found, 2 of them\b/),
      finishGathering(peer),
    ])
  })

  it.each([
    { kind: 'loopback', addresses: ['127.0.0.2', '::1'] },
    { kind: 'the IPv4 unspecified address', addresses: ['0.0.0.0'] },
    { kind: 'the IPv6 unspecified address', addresses: ['::'] },
  ])('refuses an offer with only $kind', async ({ addresses }) => {
    const h = harness()
    const peer = await h.start()
    updateGathering(peer, ...addresses.map(address => fakeHostCandidate.replace('192.0.2.10', address)))
    await advance(gatheringDeadlineMs - 1)
    h.expectOffers()
    await advance(1)
    h.expectOffers()
    h.expectEvents([drop('ice-gathering-empty', 'network_lost'), retry(1, firstRetryMs)])
    expect(peer.close).toHaveBeenCalledTimes(1)
    expect(h.peers).toHaveLength(1)
  })

  it.each([
    ['a hidden local name', fakeHostCandidate.replace('192.0.2.10', 'camera.local')],
    ['a STUN address', stunCandidate],
    ['a relay address', relayCandidate],
  ])('sends after half a second with only %s', async (_label, address) => {
    const h = harness()
    const peer = await h.start()
    updateGathering(peer, address)
    await advance(addressGraceMs - 1)
    h.expectOffers()
    await advance(1)
    h.expectOffers(candidateSdp(address))
    await finishGathering(peer)
    h.expectOffers(candidateSdp(address))
    expect(h.peers).toHaveLength(1)
  })

  it('waits for gathering to end when the only address uses active TCP', async () => {
    const h = harness()
    const peer = await h.start()
    const address = 'a=candidate:4 1 TCP 1518280447 192.0.2.10 9 typ host tcptype active'
    updateGathering(peer, address)
    await advance(addressGraceMs)
    h.expectOffers()
    await advance(500)
    h.expectOffers()
    await finishGathering(peer)
    h.expectOffers(candidateSdp(address))
    await advance(gatheringDeadlineMs)
    h.expectOffers(candidateSdp(address))
    expect(h.peers).toHaveLength(1)
  })
}

function registerRelayAndRetryGatheringTests(harness: LiveBrowserConnectionHarness) {
  it('sends at three seconds when the configured relay address arrives after the grace period', async () => {
    const h = harness({ config: relayConfig })
    const peer = await h.start()
    updateGathering(peer, fakeHostCandidate)
    await advance(addressGraceMs)
    h.expectOffers()
    await advance(2_999 - addressGraceMs)
    h.expectOffers()
    await advance(1)
    updateGathering(peer, fakeHostCandidate, relayCandidate)
    await advance(0)
    h.expectOffers(candidateSdp(fakeHostCandidate, relayCandidate))
    await finishGathering(peer)
    h.expectOffers(candidateSdp(fakeHostCandidate, relayCandidate))
    expect(h.peers).toHaveLength(1)
  })

  it('waits for the relay address when only a turns: relay is configured', async () => {
    const h = harness({ config: { iceServers: [{ urls: ['turns:relay.example.test:5349'] }] } })
    const peer = await h.start()
    updateGathering(peer, fakeHostCandidate)
    await advance(addressGraceMs)
    h.expectOffers()
    await advance(3_000 - addressGraceMs)
    h.expectOffers()
    updateGathering(peer, fakeHostCandidate, relayCandidate)
    await advance(0)
    h.expectOffers(candidateSdp(fakeHostCandidate, relayCandidate))
    await finishGathering(peer)
    h.expectOffers(candidateSdp(fakeHostCandidate, relayCandidate))
    expect(h.peers).toHaveLength(1)
  })

  it('sends the available address at twelve seconds when the configured relay never arrives', async () => {
    const h = harness({ config: relayConfig })
    const peer = await h.start()
    updateGathering(peer, fakeHostCandidate)
    await advance(addressGraceMs)
    h.expectOffers()
    await advance(gatheringDeadlineMs - addressGraceMs - 1)
    h.expectOffers()
    await advance(1)
    h.expectOffers(fakeMediaOfferSdp)
    await finishGathering(peer)
    h.expectOffers(fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(1)
  })

  it('waits for all addresses after an answered attempt fails and uses the short wait again after success', async () => {
    const h = harness({ retryDelayMs: firstRetryMs })
    const first = await h.start()
    await h.readyOffer(first)
    h.expectOffers(fakeMediaOfferSdp)
    await h.answer(first, 1)
    reportIce(first, 'failed')
    expect(first.close).toHaveBeenCalledTimes(1)
    await advance(firstRetryMs)
    expect(h.peers).toHaveLength(2)
    const second = h.peers[1]
    updateGathering(second, fakeHostCandidate)
    await advance(addressGraceMs)
    h.expectOffers(fakeMediaOfferSdp)
    await advance(gatheringDeadlineMs - addressGraceMs - 1)
    updateGathering(second, fakeHostCandidate, stunCandidate)
    h.expectOffers(fakeMediaOfferSdp)
    await advance(1)
    const fullOffer = candidateSdp(fakeHostCandidate, stunCandidate)
    h.expectOffers(fakeMediaOfferSdp, fullOffer)
    await h.answer(second, 2)
    reportIce(second, 'connected')
    reportIce(second, 'failed')
    await advance(firstRetryMs)
    expect(h.peers).toHaveLength(3)
    updateGathering(h.peers[2], fakeHostCandidate)
    await advance(addressGraceMs - 1)
    h.expectOffers(fakeMediaOfferSdp, fullOffer)
    await advance(1)
    h.expectOffers(fakeMediaOfferSdp, fullOffer, fakeMediaOfferSdp)
  })

  it('reports the drop, planned retry, retry start, and recovery in order', async () => {
    const h = harness()
    const first = await h.start()
    await h.readyOffer(first)
    await h.answer(first, 1)
    reportIce(first, 'connected')
    reportIce(first, 'failed')
    expect(first.close).toHaveBeenCalledTimes(1)
    const planned = [drop('ice-failed', 'network_lost'), retry(1, firstRetryMs)]
    h.expectEvents(planned)
    expect(h.closedPeersAtEvent).toEqual([1, 1])
    expect(h.timersAtEvent).toEqual([1, 1])
    await advance(firstRetryMs - 1)
    h.expectEvents(planned)
    expect(h.peers).toHaveLength(1)
    await advance(1)
    const started = [...planned, retry(1, 0)]
    h.expectEvents(started)
    expect(h.peerCountsAtEvent).toEqual([1, 1, 1])
    expect(h.peers).toHaveLength(2)
    const second = h.peers[1]
    await h.readyOffer(second)
    await h.answer(second, 2)
    await advance(250)
    h.expectEvents(started)
    reportIce(second, 'completed')
    h.expectEvents([...started, back(1, firstRetryMs + 250)])
    h.expectOffers(fakeMediaOfferSdp, fakeMediaOfferSdp)
  })
}

function registerRetryAndControlReportTests(harness: LiveBrowserConnectionHarness) {
  it('reports nothing on a successful first connection', async () => {
    const h = harness()
    const peer = await h.start()
    await h.readyOffer(peer)
    await h.answer(peer, 1)
    reportIce(peer, 'connected')
    await advance(1_000)
    expect(h.session.state).toBe('connected')
    h.expectOffers(fakeMediaOfferSdp)
    h.expectEvents([])
    expect(h.peers).toHaveLength(1)
  })

  it('tries exactly nine times at increasing delays and stays quiet after giving up', async () => {
    const h = harness()
    const first = await h.start()
    await h.readyOffer(first)
    reportIce(first, 'failed')
    const expected = [drop('ice-failed', 'network_lost')]
    for (const [index, delay] of retryDelaysMs.entries()) {
      const attempt = index + 1
      expected.push(retry(attempt, delay))
      await advance(delay - 1)
      expect(h.peers, `peers one millisecond before retry ${attempt}`).toHaveLength(attempt)
      await advance(1)
      expect(h.peers, `peers when retry ${attempt} starts`).toHaveLength(attempt + 1)
      expected.push(retry(attempt, 0))
      const peer = h.peers[attempt]
      await h.readyOffer(peer)
      reportIce(peer, 'disconnected')
      reportIce(peer, 'failed')
      expect(peer.close).toHaveBeenCalledTimes(1)
      expected.push(drop('ice-failed', 'network_lost', attempt < maxAttempts))
    }
    h.expectEvents(expected)
    await advance(512_000)
    h.expectEvents(expected)
    expect(h.peers).toHaveLength(10)
    h.expectOffers(...Array<string>(10).fill(fakeMediaOfferSdp))
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops cleanly during a retry wait and when stopped from inside the drop callback', async () => {
    for (const stopInCallback of [false, true]) {
      const h = harness()
      const peer = await h.start()
      await h.readyOffer(peer)
      if (stopInCallback) h.onEvent(event => { if (event.kind === 'dropped') h.session.stop() })
      reportIce(peer, 'failed')
      if (!stopInCallback) {
        await advance(firstRetryMs - 1)
        h.session.stop()
      }
      const dropped = drop('ice-failed', 'network_lost')
      const expected = stopInCallback ? [dropped] : [dropped, retry(1, firstRetryMs)]
      h.expectEvents(expected)
      expect(vi.getTimerCount()).toBe(0)
      await advance(gatheringDeadlineMs)
      h.expectEvents(expected)
      h.expectOffers(fakeMediaOfferSdp)
      expect(h.peers).toHaveLength(1)
      expect(peer.close).toHaveBeenCalledTimes(1)
      expect(vi.getTimerCount()).toBe(0)
    }
  })

  it('starts the still-unused first retry immediately when the hidden tab becomes visible', async () => {
    const h = harness({ retryDelayMs: firstRetryMs })
    const peer = await h.start()
    await h.readyOffer(peer)
    await h.answer(peer, 1)
    reportIce(peer, 'connected')
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    expect(peer.close).toHaveBeenCalledTimes(0)
    reportIce(peer, 'failed')
    const planned = [drop('ice-failed', 'network_lost'), retry(1, firstRetryMs)]
    await advance(firstRetryMs - 1)
    expect(h.peers).toHaveLength(1)
    await advance(1)
    expect(h.peers, 'peers when the retry falls due in a hidden tab').toHaveLength(1)
    await advance(firstRetryMs)
    h.expectEvents(planned)
    expect(h.peers).toHaveLength(1)
    h.expectOffers(fakeMediaOfferSdp)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    expect(h.peers).toHaveLength(2)
    const second = h.peers[1]
    await advance(0)
    await h.readyOffer(second)
    h.expectEvents([...planned, retry(1, 0)])
    h.expectOffers(fakeMediaOfferSdp, fakeMediaOfferSdp)
  })

  it('reports a server close on the input channel only after the video connection stands', async () => {
    const h = harness()
    const offering = await h.start()
    await h.readyOffer(offering)
    closeInputChannel(offering)
    expect(offering.close).toHaveBeenCalledTimes(0)
    expect(h.session.state).toBe('offering')
    h.session.stop()
    h.session.start(h.send)
    await advance(0)
    const connected = h.peers[1]
    await h.readyOffer(connected)
    await h.answer(connected, 2)
    connected.dataChannel.readyState = 'open'
    connected.dataChannel.onopen?.()
    reportIce(connected, 'connected')
    closeInputChannel(connected)
    expect(connected.close).toHaveBeenCalledTimes(1)
    h.expectEvents([drop('closed-by-server', 'server_closed'), retry(1, firstRetryMs)])
    h.expectOffers(fakeMediaOfferSdp, fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(2)
  })

  it('omits both picture source fields from an automatic retry', async () => {
    const h = harness({ retryDelayMs: firstRetryMs })
    h.session.start(h.send, { captureId: 'original-picture', generation: 3 })
    await advance(0)
    await h.readyOffer(h.peers[0])
    const firstOffer = { sdp: fakeMediaOfferSdp, offer_id: 1, capture_id: 'original-picture', capture_generation: 3 }
    expect(h.send.mock.calls).toStrictEqual([[firstOffer]])
    reportIce(h.peers[0], 'failed')
    await advance(firstRetryMs - 1)
    expect(h.peers).toHaveLength(1)
    await advance(1)
    expect(h.peers).toHaveLength(2)
    await h.readyOffer(h.peers[1])
    expect(h.send.mock.calls).toStrictEqual([[firstOffer], [{ sdp: fakeMediaOfferSdp, offer_id: 2 }]])
  })

  it('ignores a discarded old offer and drops the current offer immediately', async () => {
    const h = harness()
    const old = await h.start()
    await h.readyOffer(old)
    h.session.stop()
    h.session.start(h.send)
    await advance(0)
    const current = h.peers[1]
    await h.readyOffer(current)
    const stale = { available: true, reason: 'offer_superseded', offer_id: 1 }
    h.session.applyState(stale)
    expect(current.close, 'current peer closes caused by a stale offer status').toHaveBeenCalledTimes(0)
    h.expectEvents([])
    const matching = { ...stale, offer_id: 2 }
    h.session.applyState(matching)
    h.expectEvents([drop('offer_superseded', 'server_closed'), retry(1, firstRetryMs)])
    expect(current.close).toHaveBeenCalledTimes(1)
    h.expectOffers(fakeMediaOfferSdp, fakeMediaOfferSdp)
    expect(h.peers).toHaveLength(2)
  })

  it('reports the specified cause for each reason and uses other for an unknown reason', async () => {
    const cases = [
      ['closed-by-server', 'server_closed'], ['stream-stopped', 'server_closed'], ['offer_superseded', 'server_closed'],
      ['answer-timeout', 'no_answer'],
      ['ice-failed', 'network_lost'], ['ice-disconnected-timeout', 'network_lost'], ['connection-failed', 'network_lost'],
      ['ice-gathering-empty', 'network_lost'], ['offer-send-failed', 'network_lost'],
      ['answered-not-connected', 'network_lost'], ['future-reason', 'other'],
    ] as const
    for (const [reason, cause] of cases) {
      const h = harness()
      const peer = await h.start()
      await h.readyOffer(peer)
      h.session.applyState({ available: true, reason, reason_detail: 'A reported detail.' })
      h.expectEvents([{ kind: 'dropped', reason, cause, detail: 'A reported detail.', retrying: true }, retry(1, firstRetryMs)])
      expect(peer.close).toHaveBeenCalledTimes(1)
      h.expectOffers(fakeMediaOfferSdp)
      expect(h.peers).toHaveLength(1)
      h.session.stop()
      expect(vi.getTimerCount()).toBe(0)
    }
  })
}

function registerPeerInterruptionTests(harness: LiveBrowserConnectionHarness) {
  it.each(['169.254.1.2', 'fe80::a'])('uses a lone link-local address %s only at the end of gathering', async address => {
    const candidate = fakeHostCandidate.replace('192.0.2.10', address)
    for (const ends of ['signal', 'deadline'] as const) {
      const h = harness()
      const peer = await h.start()
      updateGathering(peer, candidate)
      await advance(addressGraceMs)
      h.expectOffers()
      if (ends === 'signal') {
        await advance(500)
        h.expectOffers()
        await finishGathering(peer)
      } else {
        await advance(gatheringDeadlineMs - addressGraceMs - 1)
        h.expectOffers()
        await advance(1)
      }
      h.expectOffers(candidateSdp(candidate))
      await advance(gatheringDeadlineMs)
      h.expectOffers(candidateSdp(candidate))
      expect(h.peers).toHaveLength(1)
      h.session.stop()
      expect(vi.getTimerCount()).toBe(0)
    }
  })

  async function connectedPeer() {
    const h = harness()
    const peer = await h.start()
    await h.readyOffer(peer)
    await h.answer(peer, 1)
    reportIce(peer, 'connected')
    return { h, peer }
  }

  it('reports an interruption and healing on the same connection after 14.9 seconds', async () => {
    const { h, peer } = await connectedPeer()
    reportIce(peer, 'disconnected')
    h.expectEvents([unsteady])
    await advance(14_900)
    h.expectEvents([unsteady])
    reportIce(peer, 'connected')
    await advance(100)
    h.expectEvents([unsteady, back(0, 14_900)])
    expect(peer.close).toHaveBeenCalledTimes(0)
    expect(h.peers).toHaveLength(1)
    h.expectOffers(fakeMediaOfferSdp)
  })

  it('reports a separate interruption and recovery for each of two gaps in the connection', async () => {
    const { h, peer } = await connectedPeer()
    reportIce(peer, 'disconnected')
    await advance(250)
    reportIce(peer, 'connected')
    h.expectEvents([unsteady, back(0, 250)])
    await advance(100)
    reportIce(peer, 'disconnected')
    await advance(400)
    reportIce(peer, 'completed')
    h.expectEvents([unsteady, back(0, 250), unsteady, back(0, 400)])
    expect(h.peers).toHaveLength(1)
    h.expectOffers(fakeMediaOfferSdp)
  })

  it('reports only one interruption when ICE reports disconnected twice', async () => {
    const { h, peer } = await connectedPeer()
    reportIce(peer, 'disconnected')
    h.expectEvents([unsteady])
    await advance(100)
    reportIce(peer, 'disconnected')
    h.expectEvents([unsteady])
    await advance(100)
    reportIce(peer, 'connected')
    h.expectEvents([unsteady, back(0, 200)])
    expect(h.peers).toHaveLength(1)
    h.expectOffers(fakeMediaOfferSdp)
  })

  it('reports the interruption immediately and drops the peer at fifteen seconds', async () => {
    const { h, peer } = await connectedPeer()
    reportIce(peer, 'disconnected')
    h.expectEvents([unsteady])
    await advance(disconnectedGraceMs - 1)
    h.expectEvents([unsteady])
    expect(peer.close).toHaveBeenCalledTimes(0)
    await advance(1)
    expect(peer.close).toHaveBeenCalledTimes(1)
    const planned = [unsteady, drop('ice-disconnected-timeout', 'network_lost'), retry(1, firstRetryMs)]
    h.expectEvents(planned)
    expect(h.peers).toHaveLength(1)
    await advance(firstRetryMs)
    expect(h.peers).toHaveLength(2)
    const second = h.peers[1]
    await h.readyOffer(second)
    await h.answer(second, 2)
    reportIce(second, 'connected')
    h.expectEvents([...planned, retry(1, 0), back(1, disconnectedGraceMs + firstRetryMs)])
    h.expectOffers(fakeMediaOfferSdp, fakeMediaOfferSdp)
  })
}

function registerMediaSectionTests(harness: LiveBrowserConnectionHarness) {
  describe('addresses in the offered media sections', () => {
    const audioHost = 'a=candidate:4 1 UDP 2122260223 192.0.2.20 12346 typ host'
    const audioRelay = 'a=candidate:5 1 UDP 16777215 203.0.113.20 12346 typ relay raddr 198.51.100.20 rport 12346'

    it('waits for the relay address in the selected video section even when audio finds its relay first', async () => {
      const h = harness({ config: relayConfig })
      const peer = await h.start()
      publishMediaOffer(peer, mediaOffer({ video: [fakeHostCandidate] }), fakeHostCandidate)
      await advance(300)
      publishMediaOffer(peer, mediaOffer({ video: [fakeHostCandidate], audio: [audioRelay] }), audioRelay, 'a')
      await advance(200)
      h.expectOffers()
      await advance(1_499)
      h.expectOffers()
      await advance(1)
      const finalOffer = mediaOffer({ video: [fakeHostCandidate, relayCandidate], audio: [audioRelay] })
      publishMediaOffer(peer, finalOffer, relayCandidate)
      await advance(0)
      h.expectOffers(finalOffer)
      await finishGathering(peer)
      h.expectOffers(finalOffer)
    })

    it('starts the grace period only when a host address arrives in the selected section', async () => {
      const h = harness()
      const peer = await h.start()
      publishMediaOffer(peer, mediaOffer({ audio: [audioHost] }), audioHost, 'a')
      await advance(addressGraceMs)
      h.expectOffers()
      await advance(500)
      h.expectOffers()
      const finalOffer = mediaOffer({ video: [fakeHostCandidate], audio: [audioHost] })
      publishMediaOffer(peer, finalOffer, fakeHostCandidate)
      await advance(addressGraceMs - 1)
      h.expectOffers()
      await advance(1)
      h.expectOffers(finalOffer)
      await finishGathering(peer)
      h.expectOffers(finalOffer)
    })

    it('drops without an offer when gathering ends with addresses only outside the selected section', async () => {
      const h = harness()
      const peer = await h.start()
      publishMediaOffer(peer, mediaOffer({ audio: [audioHost, audioRelay] }), audioRelay, 'a')
      await advance(addressGraceMs)
      h.expectOffers()
      await finishGathering(peer)
      h.expectOffers()
      expect(peer.close, 'peer retired after gathering ends').toHaveBeenCalledTimes(1)
      h.expectEvents([drop('ice-gathering-empty', 'network_lost'), retry(1, firstRetryMs)])
      expect(h.peers).toHaveLength(1)
    })

    it('takes the first media name in the bundle rather than the first media section', async () => {
      const h = harness()
      const peer = await h.start()
      const bundle = 'a v d'
      publishMediaOffer(peer, mediaOffer({ bundle, video: [fakeHostCandidate] }), fakeHostCandidate)
      await advance(addressGraceMs)
      h.expectOffers()
      const finalOffer = mediaOffer({ bundle, video: [fakeHostCandidate], audio: [audioHost] })
      publishMediaOffer(peer, finalOffer, audioHost, 'a')
      await advance(addressGraceMs - 1)
      h.expectOffers()
      await advance(1)
      h.expectOffers(finalOffer)
      await finishGathering(peer)
      h.expectOffers(finalOffer)
    })

    it('uses the first media section when the offer has no bundle line', async () => {
      const h = harness()
      const peer = await h.start()
      publishMediaOffer(peer, mediaOffer({ bundle: null, audio: [audioHost] }), audioHost, 'a')
      await advance(addressGraceMs)
      h.expectOffers()
      const finalOffer = mediaOffer({ bundle: null, video: [fakeHostCandidate], audio: [audioHost] })
      publishMediaOffer(peer, finalOffer, fakeHostCandidate)
      await advance(addressGraceMs - 1)
      h.expectOffers()
      await advance(1)
      h.expectOffers(finalOffer)
      await finishGathering(peer)
      h.expectOffers(finalOffer)
    })

    it('sends a bundled offer with a usable address as soon as the search finishes', async () => {
      const h = harness()
      const peer = await h.start()
      const offer = mediaOffer({ video: [fakeHostCandidate], audio: [audioHost] })
      publishMediaOffer(peer, offer, fakeHostCandidate)
      await advance(addressGraceMs - 1)
      h.expectOffers()
      await finishGathering(peer)
      h.expectOffers(offer)
      await advance(gatheringDeadlineMs)
      h.expectOffers(offer)
      expect(h.peers).toHaveLength(1)
    })
  })
}

function registerAnswerDeadlineTests(harness: LiveBrowserConnectionHarness) {
  describe('connection deadline after accepting an answer', () => {
    const limitMs = 15_000
    const videoOffer = mediaOffer({ video: [fakeHostCandidate] })

    async function sendVideoOffer(peer: GatheringPeer) {
      publishMediaOffer(peer, videoOffer, fakeHostCandidate)
      await finishGathering(peer)
    }

    function observeReports(h: ReturnType<typeof harness>) {
      const events: ConnectionEvent[] = []
      const fallback = vi.fn()
      if (h.reportsConnectionEvents) {
        h.onEvent(event => events.push(event))
      } else {
        // Observe actual drop reports on versions before connection events existed.
        const legacy = h.session as { onFallback?: (cb: (reason: string) => void) => void }
        expect(typeof legacy.onFallback, 'no connection events or fallback reports').toBe('function')
        legacy.onFallback?.(fallback)
      }
      return {
        events,
        silent: () => {
          if (h.reportsConnectionEvents) h.expectEvents([])
          else expect(fallback.mock.calls, 'drop reports').toEqual([])
        },
        iceFailure: (started: boolean) => {
          if (h.reportsConnectionEvents) {
            const planned = [drop('ice-failed', 'network_lost'), retry(1, firstRetryMs)]
            h.expectEvents(started ? [...planned, retry(1, 0)] : planned)
          } else {
            expect(fallback.mock.calls, 'drop reports').toEqual([['ice-failed']])
          }
        },
      }
    }

    async function beginChecking(h: ReturnType<typeof harness>) {
      const peer = await h.start()
      await sendVideoOffer(peer)
      reportIce(peer, 'checking')
      await h.answer(peer, 1)
      h.expectOffers(videoOffer)
      return peer
    }

    it('drops at fifteen seconds after the answer and sends a fresh offer one second later', async () => {
      const h = harness()
      const reports = observeReports(h)
      const peer = await h.start()
      await sendVideoOffer(peer)
      reportIce(peer, 'checking')
      await advance(400)
      await h.answer(peer, 1)
      await advance(14_900)
      reports.silent()
      expect(peer.close).toHaveBeenCalledTimes(0)
      h.expectOffers(videoOffer)
      await advance(99)
      reports.silent()
      await advance(1)
      expect(peer.close, 'peer retired at the post-answer deadline').toHaveBeenCalledTimes(1)
      expect(h.reportsConnectionEvents, 'no connection events are reported').toBe(true)
      const planned = [drop('answered-not-connected', 'network_lost'), retry(1, firstRetryMs)]
      expect(reports.events).toEqual(planned)
      await advance(firstRetryMs - 1)
      expect(h.peers).toHaveLength(1)
      h.expectOffers(videoOffer)
      expect(reports.events).toEqual(planned)
      await advance(1)
      expect(h.peers).toHaveLength(2)
      await sendVideoOffer(h.peers[1])
      h.expectOffers(videoOffer, videoOffer)
      expect(reports.events).toEqual([...planned, retry(1, 0)])
    })

    it('waits for gathering to finish on the retry after an answered connection stalls', async () => {
      const h = harness({ retryDelayMs: firstRetryMs })
      await beginChecking(h)
      await advance(limitMs + firstRetryMs)
      expect(h.peers, 'replacement peer after the post-answer deadline and retry delay').toHaveLength(2)
      const second = h.peers[1]
      publishMediaOffer(second, videoOffer, fakeHostCandidate)
      await advance(addressGraceMs)
      h.expectOffers(videoOffer)
      const finalOffer = mediaOffer({ video: [fakeHostCandidate, stunCandidate] })
      publishMediaOffer(second, finalOffer, stunCandidate)
      await advance(addressGraceMs)
      h.expectOffers(videoOffer)
      await finishGathering(second)
      h.expectOffers(videoOffer, finalOffer)
      expect(h.peers[0].close).toHaveBeenCalledTimes(1)
    })

    it('uses the short address wait again after a fresh start interrupts a full-gathering retry', async () => {
      const h = harness()
      await beginChecking(h)
      await advance(limitMs + firstRetryMs)
      expect(h.peers).toHaveLength(2)
      const retryPeer = h.peers[1]
      publishMediaOffer(retryPeer, videoOffer, fakeHostCandidate)
      await advance(addressGraceMs)
      h.expectOffers(videoOffer)

      h.session.stop()
      expect(retryPeer.close).toHaveBeenCalledTimes(1)
      const restartedSend = vi.fn(() => true)
      h.session.start(restartedSend)
      await advance(0)
      expect(h.peers).toHaveLength(3)
      publishMediaOffer(h.peers[2], videoOffer, fakeHostCandidate)
      await advance(addressGraceMs - 1)
      expect(restartedSend, 'fresh start before the short wait elapses').toHaveBeenCalledTimes(0)
      await advance(1)
      expect(restartedSend.mock.calls, 'fresh start sends at the short wait without gathering completion')
        .toEqual([[{ sdp: videoOffer, offer_id: 3 }]])
      h.expectOffers(videoOffer)
    })

    it('keeps the first peer when ICE connects before the post-answer deadline', async () => {
      const h = harness()
      const reports = observeReports(h)
      const peer = await beginChecking(h)
      await advance(limitMs - 100)
      reportIce(peer, 'connected')
      await advance(100 + firstRetryMs)
      reports.silent()
      expect(h.session.state).toBe('connected')
      expect(peer.close).toHaveBeenCalledTimes(0)
      expect(h.peers).toHaveLength(1)
      h.expectOffers(videoOffer)
    })

    it('does not arm a post-answer timer if the peer is already connected when the answer is applied', async () => {
      const h = harness()
      const reports = observeReports(h)
      const peer = await h.start()
      await sendVideoOffer(peer)
      // The browser can update the ICE state before dispatching its state-change event.
      peer.iceConnectionState = 'connected'
      const timersWhileWaitingForAnswer = vi.getTimerCount()
      await h.answer(peer, 1)
      expect(vi.getTimerCount(), 'only the old answer timer is removed').toBe(timersWhileWaitingForAnswer - 1)
      await advance(limitMs + firstRetryMs)
      reports.silent()
      expect(peer.close).toHaveBeenCalledTimes(0)
      expect(h.peers).toHaveLength(1)
      h.expectOffers(videoOffer)
    })

    it('cancels the old deadline on stop and keeps it away from a newly started peer', async () => {
      for (const restart of [false, true]) {
        const h = harness()
        const reports = observeReports(h)
        const peer = await beginChecking(h)
        await advance(firstRetryMs)
        h.session.stop()
        expect(peer.close).toHaveBeenCalledTimes(1)
        expect(vi.getTimerCount(), 'stop clears every timer').toBe(0)
        if (restart) {
          h.session.start(h.send)
          await advance(0)
          expect(h.peers).toHaveLength(2)
          const replacement = h.peers[1]
          await sendVideoOffer(replacement)
          reportIce(replacement, 'checking')
          await h.answer(replacement, 2)
          // Cross the old deadline but remain one millisecond short of the replacement's own deadline.
          await advance(limitMs - 1)
          expect(replacement.close).toHaveBeenCalledTimes(0)
          h.expectOffers(videoOffer, videoOffer)
        } else {
          await advance(limitMs + firstRetryMs)
          h.expectOffers(videoOffer)
        }
        reports.silent()
        expect(h.peers).toHaveLength(restart ? 2 : 1)
        h.session.stop()
        expect(vi.getTimerCount()).toBe(0)
      }
    })

    it('reports ICE failure once without a second drop at the old deadline', async () => {
      const h = harness({ retryDelayMs: firstRetryMs })
      const reports = observeReports(h)
      const peer = await beginChecking(h)
      await advance(300)
      reportIce(peer, 'failed')
      reports.iceFailure(false)
      expect(peer.close).toHaveBeenCalledTimes(1)
      expect(h.peers).toHaveLength(1)
      await advance(firstRetryMs)
      expect(h.peers).toHaveLength(2)
      await sendVideoOffer(h.peers[1])
      reports.iceFailure(true)
      await advance(limitMs - 300 - firstRetryMs + 1)
      reports.iceFailure(true)
      expect(h.peers).toHaveLength(2)
      expect(h.peers[1].close).toHaveBeenCalledTimes(0)
      h.expectOffers(videoOffer, videoOffer)
    })
  })
}

function mediaOffer({ bundle = 'v a d', video = [], audio = [] }: {
  bundle?: string | null
  video?: string[]
  audio?: string[]
}) {
  return [
    'v=0', 'o=- 1 1 IN IP4 127.0.0.1', 's=-', 't=0 0',
    ...(bundle === null ? [] : [`a=group:BUNDLE ${bundle}`]),
    'm=video 9 UDP/TLS/RTP/SAVPF 96', 'c=IN IP4 0.0.0.0', 'a=mid:v', 'a=rtpmap:96 VP8/90000', ...video,
    'm=audio 9 UDP/TLS/RTP/SAVPF 111', 'c=IN IP4 0.0.0.0', 'a=mid:a', 'a=rtpmap:111 opus/48000/2', ...audio,
    'm=application 9 UDP/DTLS/SCTP webrtc-datachannel', 'c=IN IP4 0.0.0.0', 'a=mid:d', 'a=sctp-port:5000',
    '',
  ].join('\r\n')
}

function publishMediaOffer(peer: GatheringPeer, sdp: string, foundAddress: string, sdpMid = 'v') {
  peer.localDescription = { type: 'offer', sdp }
  const event = Object.assign(new Event('icecandidate'), {
    candidate: { candidate: foundAddress.slice(2), sdpMid },
  }) as RTCPeerConnectionIceEvent
  peer.onicecandidate?.(event)
  peer.dispatchEvent(event)
}
