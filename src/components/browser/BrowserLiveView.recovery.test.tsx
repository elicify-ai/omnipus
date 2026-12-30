import { act } from 'react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { BrowserLiveView } from './BrowserLiveView'

// US-4.3 / US-5.1: use the real component, socket client and media session.
// Only the browser's network/media APIs are replaced. Failure reports must
// preserve bounded retry delays; an unattached socket needs a fresh attach.
class TestSocket {
  static OPEN = 1
  static instances: TestSocket[] = []
  readyState = 1
  sent: Record<string, unknown>[] = []
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: ((event: { code: number }) => void) | null = null
  onerror: (() => void) | null = null
  constructor() { TestSocket.instances.push(this) }
  send(data: string) { this.sent.push(JSON.parse(data)) }
  close() { this.readyState = 3 }
  receive(frame: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(frame) }) }
}

class TestPeer {
  iceGatheringState = 'complete'
  iceConnectionState = 'new'
  localDescription: RTCSessionDescriptionInit | null = null
  addTransceiver() {}
  createDataChannel() { return { close() {} } }
  async createOffer() { return { type: 'offer', sdp: 'v=0\r\na=candidate:1 1 udp 2122260223 192.0.2.1 5000 typ host\r\n' } }
  async setLocalDescription(description: RTCSessionDescriptionInit) { this.localDescription = description }
  async setRemoteDescription() {}
  close() {}
}

async function receive(socket: TestSocket, frame: Record<string, unknown>) {
  await act(async () => {
    socket.receive(frame)
    await vi.advanceTimersByTimeAsync(0)
  })
}

function offers(socket: TestSocket) {
  return socket.sent.filter(frame => frame.type === 'browser_webrtc_offer')
}

beforeEach(() => {
  vi.useFakeTimers()
  TestSocket.instances = []
  vi.stubGlobal('WebSocket', TestSocket)
  vi.stubGlobal('RTCPeerConnection', TestPeer)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('browser recovery through the real signaling session', () => {
  it('keeps server offer failures inside the exponential retry budget', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    const socket = TestSocket.instances[0]!
    act(() => socket.onopen?.())
    await receive(socket, { type: 'browser_webrtc_state', available: true })
    expect(offers(socket)).toHaveLength(1)
    // #2334 connection retry schedule (T16): these are relative delays.
    const retryDelays = [1_000, 2_000, 4_000, 8_000, 16_000, 32_000, 64_000, 128_000, 256_000]
    for (const [retry, delay] of retryDelays.entries()) {
      await receive(socket, { type: 'browser_webrtc_state', available: true, reason: 'error' })
      expect(offers(socket)).toHaveLength(retry + 1)
      await act(async () => { await vi.advanceTimersByTimeAsync(delay - 1) })
      expect(offers(socket)).toHaveLength(retry + 1)
      await act(async () => { await vi.advanceTimersByTimeAsync(1) })
      expect(offers(socket)).toHaveLength(retry + 2)
    }
    await receive(socket, { type: 'browser_webrtc_state', available: true, reason: 'error' })
    await act(async () => { await vi.advanceTimersByTimeAsync(512_001) })
    expect(offers(socket)).toHaveLength(10)
  })

  it('retries attachment after an initial attach refusal before offering video', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    const first = TestSocket.instances[0]!
    act(() => first.onopen?.())
    await receive(first, { type: 'browser_status', state: 'error', message: 'browser_attach failed: this machine is low on memory' })
    fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    expect(TestSocket.instances).toHaveLength(2)
    expect(first.readyState).toBe(3)
    const replacement = TestSocket.instances[1]!
    expect(offers(first)).toEqual([])
    expect(replacement.sent).toEqual([])
    act(() => replacement.onopen?.())
    expect(replacement.sent).toEqual([{ type: 'browser_attach', session_id: 's1', agent_id: 'a1', input_mode: 'dedicated' }])
    await receive(replacement, { type: 'browser_status', state: 'attached' })
    await receive(replacement, { type: 'browser_webrtc_state', available: true })
    expect(offers(replacement)).toHaveLength(1)
    expect(screen.queryByText(/low on memory/i)).toBeNull()
  })

  it('Retry starts a new opening and offers both media and input on the fresh attachment', async () => {
    render(<BrowserLiveView sessionId="s1" agentId="a1" />)
    const socket = TestSocket.instances[0]!
    act(() => socket.onopen?.())
    await receive(socket, { type: 'browser_status', state: 'attached' })
    await receive(socket, { type: 'browser_webrtc_state', available: true })
    expect(offers(socket)).toHaveLength(1)
    await receive(socket, { type: 'error', message: 'The video request could not be completed.' })
    await act(async () => { await vi.advanceTimersByTimeAsync(14_999) })
    expect(screen.queryAllByRole('button', { name: 'Retry' })).toEqual([])
    await act(async () => { await vi.advanceTimersByTimeAsync(1) })
    expect(screen.getAllByText("The live view isn't connected.")).toHaveLength(1)
    expect(socket.readyState).toBe(TestSocket.OPEN)
    expect(socket.sent.filter(frame => frame.type === 'browser_input_offer')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(screen.getAllByText('Connecting to the live browser…')).toHaveLength(1)
    expect(screen.queryByText('The video request could not be completed.')).not.toBeInTheDocument()
    // #2334 P3, §2 Retry; architect 22:13Z: one new attachment, then
    // both fresh offers travel on that new connection, not the retired one.
    expect(TestSocket.instances).toHaveLength(2)
    expect(socket.readyState, 'Retry closes the previously open socket').toBe(3)
    const fresh = TestSocket.instances[1]!
    expect(fresh).not.toBe(socket)
    expect(fresh.sent).toEqual([])
    act(() => fresh.onopen?.())
    expect(fresh.sent).toEqual([{ type: 'browser_attach', session_id: 's1', agent_id: 'a1', input_mode: 'dedicated' }])
    await receive(fresh, { type: 'browser_status', state: 'attached' })
    await receive(fresh, { type: 'browser_webrtc_state', available: true })
    expect(offers(fresh)).toHaveLength(1)
    expect(fresh.sent.filter(frame => frame.type === 'browser_input_offer')).toHaveLength(1)
    expect(offers(socket)).toHaveLength(1)
    expect(socket.sent.filter(frame => frame.type === 'browser_input_offer')).toHaveLength(1)
  })
})
