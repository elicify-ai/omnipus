/**
 * #2287 — screen level, group room: the real RoomScreen shows the agent NAME on
 * a pending question card that carries this room's reference, never the id.
 * Kills the mutant "RoomSession no longer passes the room view's agentName to
 * RoomQuestionTail" and "RoomQuestionTail no longer passes it to the card".
 * Harness: tests/l1-room-ui/harness (real screen, stores, router, HTTP client).
 * The roster has agent id 'mia' with name 'Mia' (ids and names differ in case).
 */
import type { ComponentType } from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import type { AskUserQuestionCard } from '@/lib/api/generated/asyncapi-types'
import { useChatStore } from '@/store/chat'
import type { SessionChatState } from '@/store/chat'
import { useRoomStore } from '@/store/rooms'
import {
  connectSocket, loadRoomScreen, mountAt, Network, resetRealStores, ROOM_ID, snapshot, stopHarness, WS,
  type RoomScreenProps,
} from '../../../tests/l1-room-ui/harness'

let RoomScreen: ComponentType<RoomScreenProps>
let connection: ReturnType<typeof connectSocket>['connection'] | undefined

const card: AskUserQuestionCard = {
  card_id: 'ask_room_screen_2287',
  session_id: 'main-mia-sales',
  agent_id: 'mia',
  status: 'pending',
  created_at: '2026-12-25T01:00:00Z',
  room_ref: { room_id: ROOM_ID, room_name: 'Launch', request_id: 'req-1', role: 'request' },
  questions: [
    { header: 'Scope', question: 'Which emails?', options: [{ label: 'Only unanswered' }, { label: 'All' }] },
  ],
}

beforeAll(async () => { RoomScreen = await loadRoomScreen() })
beforeEach(() => {
  resetRealStores()
  new Network()
})
afterEach(() => {
  stopHarness(connection)
  connection = undefined
  vi.restoreAllMocks()
})

describe('RoomScreen question card — agent name, not id (#2287)', () => {
  it('shows the name from the room roster in the header and the screen-reader label', async () => {
    act(() => useRoomStore.getState().applyRoomFrame(snapshot({ seq: 1, entries: [] })))
    useChatStore.setState((s) => ({
      ...s,
      sessionsById: {
        ...s.sessionsById,
        [card.session_id]: { ...(s.sessionsById?.[card.session_id] ?? {}), pendingAsk: card } as SessionChatState,
      },
    }))
    const socket = connectSocket()
    connection = socket.connection
    await mountAt(<RoomScreen workspaceId={WS} roomId={ROOM_ID} />)
    const tail = await screen.findByTestId('room-question-tail')
    await waitFor(() => expect(screen.getByTestId('ask-user-question-card')).toHaveAttribute('aria-label', 'Questions from Mia'))
    expect(tail).toHaveTextContent('Mia needs your input')
    expect(tail.textContent ?? '').not.toContain('mia needs')
  })
})
