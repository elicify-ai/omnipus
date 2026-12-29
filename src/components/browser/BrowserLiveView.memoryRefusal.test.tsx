import { act } from 'react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { BrowserLiveView } from './BrowserLiveView'

class Issue1155Socket {
  static OPEN = 1
  static instances: Issue1155Socket[] = []
  readyState = Issue1155Socket.OPEN
  sent: string[] = []
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null

  constructor() { Issue1155Socket.instances.push(this) }
  send(data: string) { this.sent.push(data) }
  close() { this.readyState = 3 }
}

afterEach(() => {
  cleanup()
  Issue1155Socket.instances = []
  vi.unstubAllGlobals()
})

// #1155
it('shows the plain memory refusal with Retry and no internal text', () => {
  vi.stubGlobal('WebSocket', Issue1155Socket)
  const sentence = "The browser can't continue because this machine is low on memory; close a browser tab you don't need, then retry."
  const data = process.env.OMNIPUS_TEST_1155_ATTACH_STATUS ?? JSON.stringify({
    type: 'browser_status', state: 'error', session_id: 's1', message: sentence,
  })
  render(<BrowserLiveView sessionId="s1" agentId="a1" />)
  const first = Issue1155Socket.instances[0]!
  act(() => first.onopen?.())
  act(() => first.onmessage?.({ data }))

  expect(screen.getByText(sentence, { exact: true })).toBeVisible()
  expect(screen.queryByText(/browser_attach|browser_close_tab|disk space|permissions/i)).toBeNull()
  const retry = screen.getByRole('button', { name: 'Retry' })
  expect(retry).toBeVisible()
  expect(retry).toBeEnabled()
  fireEvent.click(retry)
  expect(Issue1155Socket.instances).toHaveLength(2)
  expect(first.readyState).toBe(3)
  const next = Issue1155Socket.instances[1]!
  act(() => next.onopen?.())
  expect(next.sent.map((frame) => JSON.parse(frame))).toEqual([
    { type: 'browser_attach', session_id: 's1', agent_id: 'a1', input_mode: 'dedicated' },
  ])
})
