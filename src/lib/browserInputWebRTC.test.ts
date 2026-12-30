import { tabId, tabOperand } from '../../tests/browser-live-tab-operand'
import { browserInputProtocol, decodeBrowserInput } from './browserInputCodec'
import { describe, it, expect, vi } from 'vitest'
import { BrowserInputWebRTCSession } from './browserInputWebRTC'
import { serverReport } from '../../tests/browser-input-v2-packet-fixture'

type Drop = { lostUnstarted: boolean; stillHeld: ReadonlySet<string> }

const inputOfferWithAddress = 'offer-sdp\r\na=candidate:1 1 UDP 2122260223 192.0.2.10 12345 typ host\r\n'

function setup(onFailure?: () => boolean, onInputsDropped?: (report: Drop) => void) {
  const channels: Record<string, { readyState: string; bufferedAmount: number; send: ReturnType<typeof vi.fn>; close: ReturnType<typeof vi.fn>; onopen?: () => void; onclose?: () => void; onmessage?: (event: MessageEvent) => void }> = {}
  const pc = {
    iceGatheringState: 'complete', connectionState: 'new', localDescription: { sdp: inputOfferWithAddress },
    createDataChannel: vi.fn((label: string) => channels[label] = { readyState: 'open', bufferedAmount: 0, send: vi.fn(), close: vi.fn() }),
    createOffer: vi.fn(async () => ({ type: 'offer', sdp: 'offer-sdp' })),
    setLocalDescription: vi.fn(async () => {}), setRemoteDescription: vi.fn(async () => {}),
    close: vi.fn(), onconnectionstatechange: null as (() => void) | null,
  }
  const offer = vi.fn(() => true)
  const changed = vi.fn()
  const options = { pcFactory: () => pc as unknown as RTCPeerConnection, sendOffer: offer, onState: changed, onFailure, onInputsDropped }
  const machine = new BrowserInputWebRTCSession(options)
  async function connect() {
    machine.start()
    await vi.waitFor(() => expect(offer).toHaveBeenCalledTimes(1))
    machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', offer_id: 1, input_epoch: 1, control_epoch: 0, sdp: 'answer-sdp' })
    await vi.waitFor(() => expect(machine.state).toBe('ready'))
  }
  const input = { ...tabOperand(tabId.a), kind: 'mouse_move' as const, x: 12, y: 24, modifiers: 0 }
  const sent = (label: string) => channels[label].send.mock.calls.map(([data]) => decodeBrowserInput(data as Uint8Array))
  function drop(control_epoch: number, through_seq: number, lost_unstarted = true, input_epoch = 1) {
    channels['input-reliable'].onmessage?.(new MessageEvent('message', {
      data: serverReport({ type: 'browser_input_dropped', input_epoch, control_epoch, through_seq, lost_unstarted }),
    }))
  }
  return { machine, pc, channels, offer, changed, connect, input, sent, drop }
}

/** A pc whose ICE gathering never reaches 'complete' on its own — only a
 * bound timeout or an external `onicegatheringstatechange` trigger can
 * unblock it. Mirrors browserWebRTC.test.ts's `makeFakePc` for the same
 * scenario on the media path. */
function pendingGatherPc() {
  return {
    iceGatheringState: 'gathering' as string,
    connectionState: 'new',
    localDescription: { sdp: inputOfferWithAddress },
    createDataChannel: vi.fn(() => ({ readyState: 'connecting', bufferedAmount: 0, send: vi.fn(), close: vi.fn() })),
    createOffer: vi.fn(async () => ({ type: 'offer', sdp: 'offer-sdp' })),
    setLocalDescription: vi.fn(async () => {}),
    setRemoteDescription: vi.fn(async () => {}),
    close: vi.fn(),
    onconnectionstatechange: null as (() => void) | null,
    onicegatheringstatechange: null as (() => void) | null,
  }
}

describe('BrowserInputWebRTCSession — ICE gathering bound (parity with the media path)', () => {
  it('sends the offer with a gathered address after the deadline even if gathering never completes', async () => {
    vi.useFakeTimers()
    try {
      const pc = pendingGatherPc()
      const offer = vi.fn(() => true)
      const machine = new BrowserInputWebRTCSession({
        pcFactory: () => pc as unknown as RTCPeerConnection,
        sendOffer: offer,
        onState: vi.fn(),
        iceGatheringTimeoutMs: 50,
      })
      machine.start()
      await vi.advanceTimersByTimeAsync(0) // let createOffer/setLocalDescription settle

      // iceGatheringState is left at 'gathering' — never reaches 'complete' —
      // so only the bound timeout can unblock this.
      expect(offer).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(50)

      expect(offer).toHaveBeenCalledWith({ sdp: inputOfferWithAddress, offer_id: 1, input_epoch: 1, control_epoch: 0 })
      machine.stop()
    } finally {
      vi.useRealTimers()
    }
  })

  it('fails without sending an offer when no address is found by twelve seconds', async () => {
    vi.useFakeTimers()
    const pc = Object.assign(pendingGatherPc(), { localDescription: { sdp: 'offer-sdp' } })
    const retryPc = pendingGatherPc()
    const pcFactory = vi.fn(() => retryPc as unknown as RTCPeerConnection)
      .mockReturnValueOnce(pc as unknown as RTCPeerConnection)
    const offer = vi.fn(() => true)
    const onState = vi.fn()
    const machine = new BrowserInputWebRTCSession({ pcFactory, sendOffer: offer, onState })
    try {
      machine.start()
      await vi.advanceTimersByTimeAsync(11_999)
      expect(offer.mock.calls, 'offers before the gathering deadline').toEqual([])
      expect(onState.mock.calls).toEqual([['connecting', undefined]])

      await vi.advanceTimersByTimeAsync(1)
      expect(offer.mock.calls, 'offers at the deadline with no address').toEqual([])
      expect(onState.mock.calls).toEqual([
        ['connecting', undefined], ['failed', 'Could not negotiate the input connection.'],
      ])
      expect(machine.state).toBe('failed')
      expect(pcFactory).toHaveBeenCalledTimes(1)
      expect(pc.close).toHaveBeenCalledTimes(1)
      // #2334 B11/S9: the only pending timer starts one fresh attempt at 1 s.
      expect(vi.getTimerCount(), 'only the first automatic retry is pending').toBe(1)
      await vi.advanceTimersByTimeAsync(999)
      expect(pcFactory, 'no second attempt before the retry delay').toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(pcFactory, 'one fresh attempt at the one-second retry delay').toHaveBeenCalledTimes(2)
      machine.stop()
      expect(retryPc.close, 'stopping closes the new peer').toHaveBeenCalledTimes(1)
      expect(vi.getTimerCount(), 'stopping leaves no input timers').toBe(0)
    } finally {
      machine.stop()
      vi.useRealTimers()
    }
  })

  it('still resolves via the real ICE-gathering-complete event, not the bound, when gathering finishes first', async () => {
    vi.useFakeTimers()
    try {
      const pc = pendingGatherPc()
      const offer = vi.fn(() => true)
      const machine = new BrowserInputWebRTCSession({
        pcFactory: () => pc as unknown as RTCPeerConnection,
        sendOffer: offer,
        onState: vi.fn(),
        iceGatheringTimeoutMs: 5000,
      })
      machine.start()
      await vi.advanceTimersByTimeAsync(0)

      pc.iceGatheringState = 'complete'
      pc.onicegatheringstatechange?.()
      await vi.advanceTimersByTimeAsync(0)

      expect(offer).toHaveBeenCalledTimes(1)
      expect(offer).toHaveBeenCalledWith({ sdp: inputOfferWithAddress, offer_id: 1, input_epoch: 1, control_epoch: 0 })

      // The 5s bound must never fire on top of the already-sent offer.
      await vi.advanceTimersByTimeAsync(5000)
      expect(offer).toHaveBeenCalledTimes(1)
      machine.stop()
    } finally {
      vi.useRealTimers()
    }
  })

  it('does not send the offer when stop() cancels mid-gather, before the bound elapses', async () => {
    vi.useFakeTimers()
    try {
      const pc = pendingGatherPc()
      const offer = vi.fn(() => true)
      const machine = new BrowserInputWebRTCSession({
        pcFactory: () => pc as unknown as RTCPeerConnection,
        sendOffer: offer,
        onState: vi.fn(),
        iceGatheringTimeoutMs: 50,
      })
      machine.start()
      await vi.advanceTimersByTimeAsync(0)

      machine.stop()
      await vi.advanceTimersByTimeAsync(100)

      expect(offer).not.toHaveBeenCalled()
      expect(machine.state).toBe('idle')
    } finally {
      vi.useRealTimers()
    }
  })
})

it('uses the same default STUN path as video without a gateway relay', async () => {
  const seen: RTCConfiguration[] = []
  const pc = {
    iceGatheringState: 'complete',
    connectionState: 'new',
    localDescription: { sdp: inputOfferWithAddress },
    createDataChannel: vi.fn(() => ({ readyState: 'connecting', bufferedAmount: 0, send: vi.fn(), close: vi.fn() })),
    createOffer: vi.fn(async () => ({ type: 'offer', sdp: 'offer-sdp' })),
    setLocalDescription: vi.fn(async () => {}),
    close: vi.fn(),
  }
  const machine = new BrowserInputWebRTCSession({
    pcFactory: (config) => {
      seen.push(config)
      return pc as unknown as RTCPeerConnection
    },
    sendOffer: () => true,
    onState: () => {},
  })
  machine.start()
  await vi.waitFor(() => expect(seen).toHaveLength(1))

  expect(seen[0].iceServers).toEqual([{ urls: 'stun:stun.l.google.com:19302' }])
  machine.stop()
})

it('keeps default STUN while replacing gateway relays and ignoring empty URLs', async () => {
  const seen: RTCConfiguration[] = []
  const pc = {
    iceGatheringState: 'complete', connectionState: 'new', localDescription: { sdp: inputOfferWithAddress },
    createDataChannel: vi.fn(() => ({ readyState: 'connecting', bufferedAmount: 0, send: vi.fn(), close: vi.fn() })),
    createOffer: vi.fn(async () => ({ type: 'offer', sdp: 'offer-sdp' })),
    setLocalDescription: vi.fn(async () => {}), close: vi.fn(),
  }
  const machine = new BrowserInputWebRTCSession({
    pcFactory: (config) => {
      seen.push(config)
      return pc as unknown as RTCPeerConnection
    },
    sendOffer: () => true,
    onState: () => {},
  })
  machine.setICEServers([{ urls: ['turn:stale.example:30000'], username: 'old', credential: 'old' }])
  machine.setICEServers([
    { urls: [] },
    { urls: ['turn:203.0.113.9:30000'], username: 'u', credential: 'c' },
  ])

  machine.start()
  await vi.waitFor(() => expect(seen).toHaveLength(1))

  expect(seen[0].iceServers).toEqual([
    { urls: 'stun:stun.l.google.com:19302' },
    { urls: ['turn:203.0.113.9:30000'], username: 'u', credential: 'c' },
  ])
  machine.stop()
})

describe('dedicated input contract', () => {
  it('negotiates only the two specified data channels and applies an exact answer', async () => {
    const s = setup(); await s.connect()
    expect(s.pc.createDataChannel.mock.calls).toEqual([['input-reliable', { ordered: true, protocol: browserInputProtocol }], ['input-hover', { ordered: false, maxRetransmits: 0, protocol: browserInputProtocol }]])
    expect(s.offer.mock.calls).toEqual([[{ sdp: inputOfferWithAddress, offer_id: 1, input_epoch: 1, control_epoch: 0 }]])
    expect(s.pc.setRemoteDescription.mock.calls).toEqual([[{ type: 'answer', sdp: 'answer-sdp' }]])
    s.machine.stop()
  })
  it('sends hover separately, but keeps full drag and held-key movement reliable with exact barriers', async () => {
    const s = setup(); await s.connect()
    for (const input of [s.input, { ...s.input, kind: 'mouse_down' as const, button: 'left' as const }, s.input, { ...s.input, kind: 'mouse_up' as const, button: 'left' as const }, s.input]) expect(s.machine.sendInput(input)).toBe(true)
    expect(s.sent('input-hover').map(f => [f.hover_seq, f.gesture_barrier])).toEqual([[1, 0], [2, 2]])
    expect(s.sent('input-reliable').map(f => [f.kind, f.reliable_seq, f.gesture_barrier])).toEqual([['mouse_down', 1, 1], ['mouse_move', 2, 1], ['mouse_up', 3, 2]])
    s.machine.sendInput({ ...s.input, kind: 'key_down', key: 'ArrowLeft', code: 'ArrowLeft' })
    s.machine.sendInput(s.input)
    expect(s.sent('input-reliable').slice(-2).map(f => [f.kind, f.gesture_barrier])).toEqual([['key_down', 3], ['mouse_move', 3]])
    expect(s.sent('input-hover')).toHaveLength(2)
    s.machine.stop()
  })
  it('pauses synchronously for control, rejects stale/future acknowledgments and resumes only the matching epoch', async () => {
    const s = setup(); await s.connect()
    expect(s.machine.beginControl()).toBe(1)
    expect(s.machine.sendInput(s.input)).toBe(false)
    for (const [input_epoch, control_epoch] of [[0, 1], [1, 0], [1, 2]]) s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch, control_epoch, ok: true })
    expect(s.machine.sendInput(s.input)).toBe(false)
    s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })
    expect(s.machine.sendInput(s.input)).toBe(true)
    expect(s.sent('input-hover')[0].control_epoch).toBe(1)
    s.machine.stop()
  })
  it('rejects retired answers and keeps a failed control visibly paused', async () => {
    const s = setup()
    try {
      s.machine.start()
      await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(1))
      s.machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', input_epoch: 0, offer_id: 1, control_epoch: 0, sdp: 'old' })
      expect(s.pc.setRemoteDescription).not.toHaveBeenCalled()
      s.machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', input_epoch: 1, offer_id: 1, control_epoch: 0, sdp: 'answer' })
      await vi.waitFor(() => expect(s.machine.state).toBe('ready'))
      s.machine.beginControl()
      s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: false, reason: 'control rejected' })
      expect(s.machine.awaitingControl).toBe(true)
      expect(s.machine.state).toBe('failed')
      expect(s.machine.sendInput(s.input)).toBe(false)
      expect(s.pc.close).toHaveBeenCalledTimes(1)
    } finally {
      s.machine.stop()
    }
  })
  it('fails reliable backpressure without replay and retires the peer', async () => {
    const s = setup()
    try {
      await s.connect()
      s.channels['input-reliable'].bufferedAmount = 65536
      expect(s.machine.sendInput({ ...s.input, kind: 'text', text: '你好' })).toBe(false)
      expect(s.machine.state).toBe('failed')
      expect(s.sent('input-reliable')).toEqual([])
      expect(s.pc.close).toHaveBeenCalledTimes(1)
    } finally {
      s.machine.stop()
    }
  })
})

it('ignores an old offer rejection after a fresh peer starts', async () => {
  const s = setup()
  let rejectOld!: (error: Error) => void
  s.pc.createOffer.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectOld = reject }))
  s.machine.start()
  s.machine.stop()
  s.machine.start()
  await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(1))
  rejectOld(new Error('retired transport'))
  await Promise.resolve(); await Promise.resolve()
  expect(s.machine.state).toBe('connecting')
  expect(s.offer.mock.calls[0]).toEqual([{ sdp: inputOfferWithAddress, offer_id: 2, input_epoch: 2, control_epoch: 0 }])
  s.machine.stop()
})

it('times out missing control acknowledgment and exposes need for a fresh attachment', async () => {
  const s = setup(); await s.connect()
  vi.useFakeTimers()
  try {
    s.machine.beginControl()
    vi.advanceTimersByTime(30_000)
    expect(s.machine.state).toBe('failed')
    expect(s.machine.awaitingControl).toBe(true)
    expect(s.machine.sendInput(s.input)).toBe(false)
    s.machine.resetAttachment()
    expect(s.machine.awaitingControl).toBe(false)
    expect(s.machine.controlIdentity).toEqual({ input_epoch: 0, control_epoch: 0 })
  } finally { s.machine.stop(); vi.useRealTimers() }
})

it('requires both channels open and exact current peer before enabling input', async () => {
  const s = setup()
  try {
    s.machine.start()
    await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(1))
    s.channels['input-hover'].readyState = 'connecting'
    s.machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', input_epoch: 1, offer_id: 1, control_epoch: 0, sdp: 'answer' })
    await Promise.resolve(); await Promise.resolve()
    expect(s.machine.sendInput(s.input)).toBe(false)
    s.channels['input-hover'].readyState = 'open'; s.channels['input-hover'].onopen?.()
    await vi.waitFor(() => expect(s.machine.state).toBe('ready'))
    expect(s.machine.sendInput(s.input)).toBe(true)
    s.channels['input-reliable'].onclose?.()
    expect(s.machine.state).toBe('failed')
    expect(s.machine.sendInput(s.input)).toBe(false)
  } finally {
    s.machine.stop()
  }
})

it('keeps hover pressure lossy while preserving reliable wheel and Unicode text exactly', async () => {
  const s = setup(); await s.connect()
  s.channels['input-hover'].bufferedAmount = 65536
  expect(s.machine.sendInput(s.input)).toBe(true)
  expect(s.sent('input-hover')).toEqual([])
  s.machine.sendInput({ ...s.input, kind: 'wheel', delta_x: -5, delta_y: 120 })
  s.machine.sendInput({ ...s.input, kind: 'text', text: '你好🙂' })
  expect(s.sent('input-reliable').map(f => [f.kind, f.delta_x, f.delta_y, f.text])).toEqual([['wheel', -5, 120, undefined], ['text', undefined, undefined, '你好🙂']])
  s.machine.stop()
})

it('resets control-scoped counters so an overtaken old packet cannot create a new sequence gap', async () => {
  const s = setup(); await s.connect()
  s.machine.sendInput(s.input)
  s.machine.sendInput({ ...s.input, kind: 'mouse_down', button: 'left' })
  s.machine.sendInput({ ...s.input, kind: 'mouse_move' }) // May be overtaken by the WS control before server acceptance.
  s.machine.beginControl()
  s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })
  s.machine.sendInput(s.input)
  s.machine.sendInput({ ...s.input, kind: 'key_down', key: 'ArrowLeft', code: 'ArrowLeft' })
  expect(s.sent('input-hover').at(-1)).toMatchObject({ input_epoch: 1, control_epoch: 1, hover_seq: 1, gesture_barrier: 0 })
  expect(s.sent('input-reliable').at(-1)).toMatchObject({ input_epoch: 1, control_epoch: 1, reliable_seq: 1, gesture_barrier: 1 })
  s.machine.stop()
})

it('surfaces fatal state for the same peer even when a newer control overtook its notification', async () => {
  const s = setup()
  try {
    await s.connect()
    s.machine.beginControl()
    s.machine.applyState({ type: 'browser_input_state', session_id: 'session', input_epoch: 0, offer_id: 1, control_epoch: 0, state: 'failed', reason: 'old peer' })
    expect(s.machine.state).toBe('switching')
    s.machine.applyState({ type: 'browser_input_state', session_id: 'session', input_epoch: 1, offer_id: 1, control_epoch: 0, state: 'failed', reason: 'peer transport closed' })
    expect(s.machine.state).toBe('failed')
    expect(s.pc.close).toHaveBeenCalledTimes(1)
  } finally {
    s.machine.stop()
  }
})

// Control-ordering contract: pause immediately, use an identity the socket has
// actually seen, and recover without retiring the separate media connection.
it.each(['createOffer', 'setLocalDescription', 'gather'] as const)('acknowledges control during unsignaled %s and negotiates a fresh attempt', async (stage) => {
  const s = setup()
  let release!: () => void
  const pending = new Promise<void>((resolve) => { release = resolve })
  if (stage === 'createOffer') s.pc.createOffer.mockImplementationOnce(async () => { await pending; return { type: 'offer', sdp: 'retired' } })
  if (stage === 'setLocalDescription') s.pc.setLocalDescription.mockImplementationOnce(() => pending)
  if (stage === 'gather') {
    s.pc.iceGatheringState = 'gathering'
    Object.assign(s.pc, { addEventListener: vi.fn(), removeEventListener: vi.fn() })
  }
  s.machine.start()
  await Promise.resolve(); await Promise.resolve()
  expect(s.offer).not.toHaveBeenCalled()
  expect(s.machine.beginControl()).toBe(1)
  expect(s.machine.controlIdentity).toEqual({ input_epoch: 0, control_epoch: 1 })
  expect(s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })).toBe(false)
  s.pc.iceGatheringState = 'complete'
  expect(s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 0, control_epoch: 1, ok: true })).toBe(true)
  release()
  await vi.waitFor(() => expect(s.offer.mock.calls).toEqual([[{ sdp: inputOfferWithAddress, offer_id: 2, input_epoch: 2, control_epoch: 1 }]]))
  s.machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', offer_id: 1, input_epoch: 1, control_epoch: 0, sdp: 'retired' })
  expect(s.pc.setRemoteDescription).not.toHaveBeenCalled()
  s.machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', offer_id: 2, input_epoch: 2, control_epoch: 1, sdp: 'fresh' })
  await vi.waitFor(() => expect(s.machine.state).toBe('ready'))
  s.machine.stop()
})

it.each(['answer-first', 'ack-first'] as const)('preserves a signaled pending input peer when control arrives: %s', async (order) => {
  const s = setup(); s.machine.start()
  await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(1))
  s.machine.beginControl()
  expect(s.machine.controlIdentity).toEqual({ input_epoch: 1, control_epoch: 1 })
  expect(s.pc.close).not.toHaveBeenCalled()
  const answer = () => s.machine.applyAnswer({ type: 'browser_input_answer', session_id: 'session', offer_id: 1, input_epoch: 1, control_epoch: 0, sdp: 'answer' })
  const ack = () => expect(s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })).toBe(true)
  if (order === 'answer-first') { answer(); await Promise.resolve(); await Promise.resolve(); expect(s.machine.sendInput(s.input)).toBe(false); ack() }
  else { ack(); expect(s.machine.sendInput(s.input)).toBe(false); answer() }
  await vi.waitFor(() => expect(s.machine.state).toBe('ready'))
  expect(s.offer).toHaveBeenCalledTimes(1)
  expect(s.machine.sendInput(s.input)).toBe(true)
  expect(s.sent('input-hover')[0]).toMatchObject({ input_epoch: 1, control_epoch: 1, hover_seq: 1 })
  s.machine.stop()
})


describe('failed input retirement over the ordered control socket', () => {
  it('retires once even without local held keys, stays failed after ack, and waits for explicit Retry', async () => {
    const retired = vi.fn(() => { s.machine.beginControl(); return true })
    const s = setup(retired); await s.connect()
    s.machine.fail('local input closed')
    expect(retired).toHaveBeenCalledTimes(1)
    expect(s.machine.state).toBe('failed')
    expect(s.machine.awaitingRetirement).toBe(true)
    expect(s.machine.needsAttachmentRetry).toBe(false)
    s.machine.fail('duplicate closure')
    expect(retired).toHaveBeenCalledTimes(1)
    s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })
    expect(s.machine.state).toBe('failed')
    expect(s.machine.awaitingRetirement).toBe(false)
    expect(s.offer).toHaveBeenCalledTimes(1)
    s.machine.start()
    await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(2))
    expect(s.offer.mock.calls.at(-1)).toEqual([{ sdp: inputOfferWithAddress, offer_id: 2, input_epoch: 2, control_epoch: 1 }])
    s.machine.stop()
  })
  it('queues explicit Retry behind only the matching retirement acknowledgment', async () => {
    const s = setup(() => { s.machine.beginControl(); return true }); await s.connect()
    s.machine.fail('local input closed'); s.machine.start()
    expect(s.machine.state).toBe('failed'); expect(s.offer).toHaveBeenCalledTimes(1)
    expect(s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 0, control_epoch: 1, ok: true })).toBe(false)
    expect(s.offer).toHaveBeenCalledTimes(1)
    expect(s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })).toBe(true)
    await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(2))
    s.machine.stop()
  })
  it.each(['send-failed', 'ack-failed', 'timeout'] as const)('requires a fresh attachment after retirement %s without repeated release', async (failure) => {
    const retired = vi.fn(() => { if (failure !== 'send-failed') s.machine.beginControl(); return failure !== 'send-failed' })
    const s = setup(retired); await s.connect(); vi.useFakeTimers()
    try {
      s.machine.fail('local input closed')
      if (failure === 'ack-failed') s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: false })
      if (failure === 'timeout') vi.advanceTimersByTime(30000)
      expect(s.machine.awaitingRetirement).toBe(false)
      expect(s.machine.needsAttachmentRetry).toBe(true)
      expect(s.machine.state).toBe('failed')
      s.machine.start(); await Promise.resolve()
      expect(s.offer).toHaveBeenCalledTimes(1); expect(retired).toHaveBeenCalledTimes(1)
      s.machine.resetAttachment()
      expect(s.machine.needsAttachmentRetry).toBe(false)
      expect(s.machine.controlIdentity).toEqual({ input_epoch: 0, control_epoch: 0 })
    } finally { s.machine.stop(); vi.useRealTimers() }
  })
  it('does not retire an offer that never reached the server', async () => {
    const retired = vi.fn(() => true), s = setup(retired)
    s.pc.createOffer.mockImplementationOnce(() => new Promise(() => {}))
    s.machine.start(); s.machine.fail('local setup failed')
    expect(retired).not.toHaveBeenCalled()
    expect(s.machine.needsAttachmentRetry).toBe(false)
    s.machine.stop()
  })
})


it('ignores transport failure while ordered retirement awaits its own acknowledgment', async () => {
  const s = setup(() => { s.machine.beginControl(); return true }); await s.connect()
  s.machine.fail('input closed'); s.machine.start()
  const refusal = { type: 'browser_input_state' as const, session_id: 'session', input_epoch: 1, offer_id: 1, control_epoch: 1, state: 'failed' as const, reason: 'Input retirement refused' }
  for (const old of [{ input_epoch: 0 }, { offer_id: 0 }, { control_epoch: 0 }, { input_epoch: 2, offer_id: 2 }]) {
    s.machine.applyState({ ...refusal, ...old })
    expect(s.machine.awaitingRetirement).toBe(true)
    expect(s.machine.needsAttachmentRetry).toBe(false)
  }
  s.machine.applyState(refusal)
  expect(s.machine.awaitingRetirement).toBe(true)
  expect(s.machine.needsAttachmentRetry).toBe(false)
  expect(s.machine.state).toBe('failed')
  expect(s.offer).toHaveBeenCalledTimes(1)
  expect(s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })).toBe(true)
  await vi.waitFor(() => expect(s.offer).toHaveBeenCalledTimes(2))
  s.machine.stop()
})

// #2334 §3a: OBI/version 2/text kind, presence mask,
// UTF-8 length + "a", input/control/sequence/barrier doubles, then tab_id.
it('sends versioned binary bytes on the actual reliable transport', async () => {
  const s = setup(); await s.connect()
  expect(s.machine.sendInput({ tab_id: 't1', kind: 'text', text: 'a' })).toBe(true)
  const packet = s.channels['input-reliable'].send.mock.calls[0][0]
  expect(packet).toBeInstanceOf(Uint8Array)
  expect(Array.from(packet as Uint8Array)).toEqual([
    79,66,73,2,7,0,132,27,0,1,0,97,
    0,0,0,0,0,0,240,63, 0,0,0,0,0,0,0,0,
    0,0,0,0,0,0,240,63, 0,0,0,0,0,0,0,0,
    2,0,116,49,
  ])
  s.machine.stop()
})


describe('recoverable queue pressure', () => {
  // #2334 M2/M4: expiry is settled on the same connection, not a local pause.
  it('preserves the healthy peer after M2 and sends only fresh input without a resume', async () => {
    const release = vi.fn(() => { s.machine.beginControl(); return true })
    const notice = vi.fn()
    const s = setup(release, notice); await s.connect()
    expect(s.machine.sendInput({ ...s.input, kind: 'key_down', key: 'ArrowLeft', code: 'ArrowLeft' })).toBe(true)
    s.drop(0, 1)
    expect(s.machine.state).toBe('ready')
    expect(s.changed).toHaveBeenLastCalledWith('ready', undefined)
    expect(s.pc.close).not.toHaveBeenCalled()
    expect(release).toHaveBeenCalledTimes(0)
    expect(notice).toHaveBeenCalledExactlyOnceWith({ lostUnstarted: true, stillHeld: new Set<string>() })
    expect(s.machine.sendInput({ ...s.input, kind: 'mouse_down', button: 'left' })).toBe(true)
    expect(s.sent('input-reliable').map(f => [f.kind, f.control_epoch, f.reliable_seq])).toEqual([['key_down', 0, 1], ['mouse_down', 0, 2]])
    s.drop(0, 1, true, 2)
    expect(s.machine.state).toBe('ready')
    expect(release).toHaveBeenCalledTimes(0)
    expect(notice).toHaveBeenCalledTimes(1)
    expect(s.offer).toHaveBeenCalledTimes(1)
    expect(s.sent('input-hover')).toEqual([])
    s.machine.stop()
  })
  it.each([0, 1])('retains the backend cause at control %i after local closure without treating it as a control refusal', async (control) => {
    const s = setup(() => { s.machine.beginControl(); return true }); await s.connect()
    s.channels['input-reliable'].onclose?.()
    expect(s.machine.state).toBe('failed')
    const server = { type: 'browser_input_state' as const, session_id: 'session', input_epoch: 1, offer_id: 1, control_epoch: control, state: 'failed' as const, reason: 'Input channels did not become ready.' }
    s.machine.applyState({ ...server, input_epoch: 0, offer_id: 0 })
    expect(s.changed).toHaveBeenLastCalledWith('failed', 'Input connection closed.')
    s.machine.applyState(server)
    expect(s.changed).toHaveBeenLastCalledWith('failed', server.reason)
    expect(s.machine.awaitingRetirement).toBe(true)
    s.machine.applyControlAck({ type: 'browser_input_control_ack', session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true })
    expect(s.machine.needsAttachmentRetry).toBe(false)
    expect(s.machine.state).toBe('failed')
    expect(s.pc.close).toHaveBeenCalledTimes(1)
    s.machine.stop()
  })
})


it('does not reopen a closed channel on an in-flight M2', async () => {
  const notice = vi.fn()
  const s = setup(() => { s.machine.beginControl(); return true }, notice); await s.connect()
  const channel = s.channels['input-reliable']
  const inFlight = channel.onmessage
  if (!inFlight) throw new Error('BLOCKED: input report listener not installed — required by #2334 M2')
  channel.readyState = 'closed'
  channel.onclose?.()
  inFlight(new MessageEvent('message', { data: serverReport({ type: 'browser_input_dropped', input_epoch: 1, control_epoch: 0, through_seq: 1, lost_unstarted: true }) }))
  expect(s.machine.state).toBe('failed')
  expect(s.pc.close).toHaveBeenCalledTimes(1)
  expect(s.machine.sendInput(s.input)).toBe(false)
  expect(notice.mock.calls).toEqual([])
  s.machine.stop()
})

const pressureAck = { type: 'browser_input_control_ack' as const, session_id: 'session', input_epoch: 1, control_epoch: 1, ok: true }

it('admits only fresh input after M2 without sending a separate release or opening a new offer', async () => {
  const notice = vi.fn()
  const release = vi.fn(() => true)
  const s = setup(release, notice)
  await s.connect(); s.pc.connectionState = 'connected'
  expect(s.machine.sendInput({ ...s.input, kind: 'wheel', delta_x: 0, delta_y: 10 })).toBe(true)
  expect(notice.mock.calls).toEqual([])
  s.drop(0, 1)
  expect(s.machine.state).toBe('ready')
  expect(s.machine.applyControlAck({ ...pressureAck, control_epoch: 0 })).toBe(false)
  expect(s.machine.applyControlAck(pressureAck)).toBe(false)
  expect(notice).toHaveBeenCalledExactlyOnceWith({ lostUnstarted: true, stillHeld: new Set<string>() })
  expect(release.mock.calls).toEqual([])
  expect(s.pc.close).not.toHaveBeenCalled()
  expect(s.offer).toHaveBeenCalledTimes(1)
  expect(s.sent('input-reliable').map(f => [f.kind, f.control_epoch, f.reliable_seq])).toEqual([['wheel', 0, 1]])
  expect(s.machine.sendInput({ ...s.input, kind: 'key_down', key: 'a', code: 'KeyA', text: 'a' })).toBe(true)
  expect(s.sent('input-reliable').map(f => [f.kind, f.control_epoch, f.reliable_seq])).toEqual([['wheel', 0, 1], ['key_down', 0, 2]])
  s.machine.stop()
})

it.each(['key held', 'button held', 'identity changed', 'eligibility lost', 'intervening input', 'additional control'])('does not add a queue pause after M2: %s', async scenario => {
  const notice = vi.fn()
  const release = vi.fn(() => true)
  const s = setup(release, notice)
  await s.connect(); s.pc.connectionState = 'connected'
  const input = scenario === 'key held' ? { ...tabOperand(tabId.a), kind: 'key_down', key: 'a', code: 'KeyA' } as const
    : scenario === 'button held' ? { ...s.input, kind: 'mouse_down', button: 'left' } as const
    : { ...tabOperand(tabId.a), kind: 'text', text: 'settled, never replay' } as const
  expect(s.machine.sendInput(input)).toBe(true)
  if (scenario === 'identity changed' || scenario === 'additional control') expect(s.machine.beginControl()).toBe(1)
  const lost = scenario !== 'eligibility lost'
  s.drop(0, 1, lost)
  if (scenario === 'identity changed' || scenario === 'additional control') {
    expect(s.machine.state).toBe('switching')
    expect(s.machine.sendInput({ ...tabOperand(tabId.a), kind: 'text', text: 'not sent' })).toBe(false)
    expect(s.machine.applyControlAck({ ...pressureAck, ...(scenario === 'identity changed' && { capture_generation: 2 }) })).toBe(true)
  }
  expect(s.machine.state).toBe('ready')
  expect(notice).toHaveBeenCalledExactlyOnceWith({ lostUnstarted: lost, stillHeld: new Set<string>() })
  expect(release).not.toHaveBeenCalled()
  expect(s.machine.sendInput({ ...tabOperand(tabId.a), kind: 'text', text: 'fresh' })).toBe(true)
  const round = scenario === 'identity changed' || scenario === 'additional control' ? 1 : 0
  expect(s.sent('input-reliable').map(f => [f.kind, f.control_epoch, f.reliable_seq])).toEqual([
    [input.kind, 0, 1], ['text', round, round ? 1 : 2],
  ])
  s.machine.stop()
})

it('handles two independent M2 reports on the same peer without a pause or replay', async () => {
  const notice = vi.fn()
  const s = setup(undefined, notice)
  await s.connect(); s.pc.connectionState = 'connected'
  for (const seq of [1, 2]) {
    expect(s.machine.sendInput({ ...tabOperand(tabId.a), kind: 'text', text: `attempt ${seq}` })).toBe(true)
    s.drop(0, seq, seq === 1)
    expect(s.machine.state).toBe('ready')
  }
  expect(notice.mock.calls).toEqual([
    [{ lostUnstarted: true, stillHeld: new Set<string>() }],
    [{ lostUnstarted: false, stillHeld: new Set<string>() }],
  ])
  expect(s.sent('input-reliable').map(f => [f.text, f.control_epoch, f.reliable_seq])).toEqual([['attempt 1', 0, 1], ['attempt 2', 0, 2]])
  expect(s.offer).toHaveBeenCalledTimes(1)
  expect(s.pc.close).not.toHaveBeenCalled()
  s.machine.stop()
})
