/**
 * #2287 — screen level, group room: the real RoomScreen shows the agent NAME on
 * a pending question card that carries this room's reference, never the id.
 * Kills the mutants "RoomSession hands RoomQuestionTail a function that returns
 * the id", "RoomQuestionTail no longer passes agentName to the card" and
 * "RoomSession hands it a function that derives a display name from the id
 * (capitalise the first letter and turn the dash into a space: 'Agent 7f3')".
 * Harness: tests/l1-room-ui/harness (real screen, stores, router, HTTP client).
 * The asking agent's id and name share nothing ('agent-7f3' / 'Rosalind'), so
 * no name built from the id can satisfy the exact strings asserted below (the
 * auditor's capitalise mutant survived the old case-only 'mia'/'Mia' pair).
 * The harness roster constant does not carry that agent; this file adds it
 * through the Network's public `roster` field before the screen mounts, built
 * with makeAgent exactly like the harness builds its own entries — the harness
 * file itself is untouched. Room membership is not required for the name:
 * useRoomView.agentName maps the whole loaded roster (useRoomView.ts::agentName)
 * and useRoomQuestionCards selects the card by status and room_ref alone.
 */
import type { ComponentType } from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import type { AskUserQuestionCard } from '@/lib/api/generated/asyncapi-types'
import { makeAgent } from '@/test/factories'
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
  session_id: 'main-agent-7f3-sales',
  agent_id: 'agent-7f3',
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
  const net = new Network()
  // Served before the screen's agents query runs, so the name comes from the
  // REST roster the real room view reads — not from any component prop.
  net.roster = [...net.roster, makeAgent({ id: 'agent-7f3', name: 'Rosalind', type: 'core', status: 'idle' })]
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
    await waitFor(() => expect(screen.getByTestId('ask-user-question-card')).toHaveAttribute('aria-label', 'Questions from Rosalind'))
    expect(tail).toHaveTextContent('Rosalind needs your input')
    expect(tail.textContent ?? '').not.toContain('agent-7f3')
  })
})
