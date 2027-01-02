import { tabId, tabOperand } from '../../tests/browser-live-tab-operand'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { serverReport } from '../../tests/browser-input-v2-packet-fixture'
import { decodeBrowserInput } from './browserInputCodec'
import { BrowserInputWebRTCSession } from './browserInputWebRTC'

const offerSdp = 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n'
const baseTime = 1_000_000
const unansweredMs = 10_000 // #2334 §2
const tick = (ms = 0) => vi.advanceTimersByTimeAsync(ms)
const point = { ...tabOperand(tabId.a), x: 20, y: 30, capture_width: 1280, capture_height: 720 }

class Channel {
  readyState = 'open'
  bufferedAmount = 0
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: (() => void) | null = null
  send = vi.fn<(bytes: Uint8Array) => void>()
  close = vi.fn(() => { this.readyState = 'closed'; this.onclose?.() })
  receive(data: Uint8Array) { this.onmessage?.(new MessageEvent('message', { data })) }
  frames() { return this.send.mock.calls.map(([bytes]) => decodeBrowserInput(bytes)) }
}

class Peer {
  iceGatheringState = 'complete'
  connectionState = 'connected'
  localDescription = { sdp: offerSdp }
  reliable = new Channel()
  hover = new Channel()
  onconnectionstatechange: (() => void) | null = null
  createDataChannel(label: string) { return label === 'input-reliable' ? this.reliable : this.hover }
  async createOffer() { return { sdp: offerSdp } }
  async setLocalDescription() {}
  async setRemoteDescription() {}
  close = vi.fn(() => { this.connectionState = 'closed'; this.onconnectionstatechange?.() })
}

let machine: BrowserInputWebRTCSession | undefined
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(baseTime) })
afterEach(() => { machine?.stop(); machine = undefined; vi.useRealTimers() })

async function setup() {
  const peers: Peer[] = []
  const events: unknown[][] = []
  const sendOffer = vi.fn<(offer: { input_epoch: number; offer_id: number; control_epoch: number }) => boolean>(() => true)
  const onInputsDropped = vi.fn<(report: { lostUnstarted: boolean; stillHeld: ReadonlySet<string> }) => void>()
  const onUnanswered = vi.fn((sentAt: number) => { events.push(['unanswered', sentAt]) })
  const opts = {
    pcFactory: () => { const peer = new Peer(); peers.push(peer); return peer as unknown as RTCPeerConnection },
    sendOffer, onState: (state: string) => { events.push(['state', state]) }, onInputsDropped, onUnanswered, unansweredMs,
  }
  const session = machine = new BrowserInputWebRTCSession(opts)
  const answer = async (offerIndex: number) => {
    const [offer] = sendOffer.mock.calls[offerIndex]
    session.applyAnswer({ type: 'browser_input_answer', session_id: 's1', ...offer, sdp: 'answer' })
    await tick()
    expect(session.state, 'fixture: input peer is ready after answer').toBe('ready')
  }
  session.start()
  await tick()
  expect(sendOffer).toHaveBeenCalledTimes(1)
  await answer(0)
  return { session, peers, events, sendOffer, onInputsDropped, onUnanswered, answer }
}

function ordered(s: Awaited<ReturnType<typeof setup>>, text: string) {
  expect(s.session.sendInput({ ...tabOperand(tabId.a), kind: 'text', text }), `ordered input ${text} sent`).toBe(true)
}

function control(s: Awaited<ReturnType<typeof setup>>, round: number) {
  expect(s.session.beginControl()).toBe(round)
  expect(s.session.applyControlAck({ type: 'browser_input_control_ack', session_id: 's1', ok: true,
    input_epoch: 1, control_epoch: round })).toBe(true)
}

function response(kind: 'finished' | 'dropped', input_epoch: number, control_epoch: number, seq: number, lost_unstarted = false) {
  return serverReport(kind === 'finished'
    ? { type: 'browser_input_finished', input_epoch, control_epoch, finished_through_seq: seq }
    : { type: 'browser_input_dropped', input_epoch, control_epoch, through_seq: seq, lost_unstarted })
}

// #2334 §2 and B11: the watchdog is anchored to the oldest ordered send, not
// the newer send, and notification precedes connection failure.
it('reports the oldest unanswered send at 10s, then fails and offers a replacement after 1s', async () => {
  const s = await setup()
  ordered(s, 'first')
  await tick(450)
  ordered(s, 'second')
  await tick(9_549)
  expect(s.events).toEqual([['state', 'connecting'], ['state', 'ready']])
  expect(s.peers[0].close).toHaveBeenCalledTimes(0)
  await tick(1)
  expect(s.onUnanswered).toHaveBeenCalledExactlyOnceWith(baseTime)
  expect(s.events.slice(2)).toEqual([['unanswered', baseTime], ['state', 'failed']])
  expect(s.peers[0].close).toHaveBeenCalledTimes(1)
  await tick(999)
  expect(s.sendOffer).toHaveBeenCalledTimes(1)
  await tick(1)
  expect(s.sendOffer.mock.calls.map(([offer]) => [offer.input_epoch, offer.control_epoch])).toEqual([[1, 0], [2, 0]])
  await s.answer(1)
  ordered(s, 'fresh')
  expect(s.peers[1].reliable.frames().map(f => [f.text, f.input_epoch, f.reliable_seq])).toEqual([['fresh', 2, 1]])
})

it('takes a timely cumulative M1 as completion for all covered sends and stays ready', async () => {
  const s = await setup()
  ordered(s, 'first'); ordered(s, 'second')
  expect(s.peers[0].reliable.frames().map(f => f.reliable_seq)).toEqual([1, 2])
  await tick(9_999)
  s.peers[0].reliable.receive(response('finished', 1, 0, 2))
  await tick(11_001)
  expect(s.onUnanswered.mock.calls).toEqual([])
  expect(s.events).toEqual([['state', 'connecting'], ['state', 'ready']])
  expect(s.sendOffer).toHaveBeenCalledTimes(1)
  expect(s.peers[0].close).toHaveBeenCalledTimes(0)
})

it.each(['finished', 'dropped'] as const)('clears only that round through its sequence on M1/M2 %s', async kind => {
  const s = await setup()
  ordered(s, 'covered old round') // round 0, seq 1, sent at baseTime
  await tick(300)
  ordered(s, 'uncovered old round') // round 0, seq 2
  await tick(400)
  control(s, 1)
  ordered(s, 'other round at the same sequence') // round 1, seq 1
  const peer = s.peers[0]
  expect(peer.reliable.frames().map(f => [f.control_epoch, f.reliable_seq])).toEqual([[0, 1], [0, 2], [1, 1]])
  peer.reliable.receive(response(kind, 1, 0, 1))
  await tick(9_300)
  expect(s.onUnanswered.mock.calls, 'round 0 sequence 1 was settled').toEqual([])
  await tick(299)
  expect(s.onUnanswered.mock.calls, 'round 0 sequence 2 has not reached 10s').toEqual([])
  peer.reliable.receive(response(kind, 1, 0, 2))
  await tick(1)
  expect(s.onUnanswered.mock.calls, 'round 0 sequence 2 was settled').toEqual([])
  await tick(399)
  expect(s.onUnanswered.mock.calls).toEqual([])
  await tick(1)
  expect(s.onUnanswered).toHaveBeenCalledExactlyOnceWith(baseTime + 700)
})

it('ignores a report from an older peer and a report naming that connection on the current peer', async () => {
  const s = await setup()
  const old = s.peers[0]
  const inFlightCallback = old.reliable.onmessage
  s.session.stop()
  s.session.start()
  await tick()
  expect(s.sendOffer.mock.calls.map(([offer]) => offer.input_epoch)).toEqual([1, 2])
  await s.answer(1)
  ordered(s, 'current pending input')
  const current = s.peers[1]
  if (!inFlightCallback) throw new Error('BLOCKED: input report listener not installed — required by #2334 M2')
  inFlightCallback(new MessageEvent('message', { data: response('dropped', 2, 0, 1, true) }))
  current.reliable.receive(response('dropped', 1, 0, 1, true))
  expect(s.onInputsDropped.mock.calls, 'neither stale report can tell the person input was lost').toEqual([])
  expect(s.session.state).toBe('ready')
  await tick(unansweredMs)
  expect(s.onUnanswered).toHaveBeenCalledExactlyOnceWith(baseTime)
})

it.each([true, false])('delivers loss=%s and clears covered button/key state before fresh input', async lost => {
  const s = await setup()
  const peer = s.peers[0]
  expect(s.session.sendInput({ ...point, kind: 'mouse_down', button: 'left' })).toBe(true)
  expect(s.session.sendInput({ ...tabOperand(tabId.a), kind: 'key_down', key: 'a', code: 'KeyA' })).toBe(true)
  // #2334 S15/K7: M2 certifies server release. This test observes the panel
  // session discarding both held entries, not the server's physical release.
  peer.reliable.receive(response('dropped', 1, 0, 2, lost))
  expect(s.onInputsDropped).toHaveBeenCalledExactlyOnceWith({ lostUnstarted: lost, stillHeld: new Set<string>() })
  expect(s.session.sendInput({ ...point, kind: 'mouse_move' })).toBe(true)
  ordered(s, 'fresh')
  expect(peer.reliable.frames().map(f => [f.kind, f.reliable_seq])).toEqual([['mouse_down', 1], ['key_down', 2], ['text', 3]])
  expect(peer.hover.frames().map(f => [f.kind, f.hover_seq, f.reliable_seq])).toEqual([['mouse_move', 1, undefined]])
  expect(s.sendOffer).toHaveBeenCalledTimes(1)
})
