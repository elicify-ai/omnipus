import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

class MockSocket {
  readyState = 1 // OPEN
  onopen: ((event: Event) => void) | null = null
  onclose: ((event: CloseEvent) => void) | null = null
  send = vi.fn()
  close = vi.fn()
}

const MockWebSocket = Object.assign(
  vi.fn<(url: string) => MockSocket>(function () { return new MockSocket() }),
  { OPEN: 1, CLOSED: 3 },
)

beforeEach(() => {
  vi.resetModules()
  MockWebSocket.mockClear()
  vi.stubGlobal('WebSocket', MockWebSocket)
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

async function createConnection(apiBase: string) {
  // WsConnection reads the configured API base at module evaluation.
  vi.stubEnv('VITE_API_URL', apiBase)
  const { WsConnection } = await import('./ws')
  return new WsConnection({ onConnected: vi.fn(), onDisconnected: vi.fn(), onError: vi.fn() })
}

describe.each([
  {
    base: 'browser origin',
    apiBase: '',
    expectedBase: `${window.location.protocol === 'https:' ? 'wss:' : 'ws:'}//${window.location.host}`,
  },
  {
    base: 'configured HTTPS API base with port and prefix',
    apiBase: 'https://chat.example.test:8443/prefix',
    expectedBase: 'wss://chat.example.test:8443/prefix',
  },
])('chat WebSocket tool frame opt-in using $base', ({ apiBase, expectedBase }) => {
  // The chat endpoint is defined in AsyncAPI; #2313 adds the query opt-in.
  const expectedUrl = `${expectedBase}/api/v1/chat/ws?tool_frame_ext=1`

  it('passes the chat URL with tool_frame_ext=1 on initial connect', async () => {
    const connection = await createConnection(apiBase)
    try {
      connection.connect()
      expect(MockWebSocket.mock.calls).toEqual([[expectedUrl]])
    } finally {
      connection.disconnect()
    }
  })

  it('passes the chat URL with tool_frame_ext=1 to the new socket after a 4008 close', async () => {
    const connection = await createConnection(apiBase)
    try {
      connection.connect()
      expect(MockWebSocket).toHaveBeenCalledTimes(1)
      const socket = MockWebSocket.mock.results[0].value as MockSocket
      socket.onopen?.(new Event('open'))
      socket.onclose?.(new CloseEvent('close', { code: 4008, reason: 'catch-up required' }))
      expect(MockWebSocket).toHaveBeenCalledTimes(2)
      expect(MockWebSocket).toHaveBeenNthCalledWith(2, expectedUrl)
    } finally {
      connection.disconnect()
    }
  })
})
