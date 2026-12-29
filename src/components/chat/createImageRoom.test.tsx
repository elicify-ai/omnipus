/**
 * #2310 T-39/T-49 — a created picture in a group chat.
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md FR-24, FR-25,
 *    FR-43, S-07, S-13, T-39, T-49 and H-11: a group chat shows a created
 *    picture like any other file, with no waiting frame, no "Change this
 *    picture", and no money or cost text. An ordinary chat still shows the
 *    waiting frame and the change action for the same picture fixture.
 *
 * Harness: real RoomScreen through the l1-room-ui harness (real stores,
 * router, WsConnection and message list; only fetch and WebSocket are
 * doubled). The room carries a non-zero cost in its snapshot so a cost line,
 * if one appeared, could not hide behind a zero value. The session control
 * renders the same components under the ordinary session conversation kind.
 */

import { afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import type { WsConnection } from '@/lib/ws'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import {
  Network, NOW, ROOM_ID, entry, loadRoomScreen, openRoom, resetRealStores, snapshot, stopHarness,
} from '../../../tests/l1-room-ui/harness'
import { ConversationKindContext } from './conversationSource'
import { CreateImageToolBlock } from './tools/CreateImageToolUI'
import { CreatedImagePicture } from './CreatedImageMedia'

let net: Network
let connection: WsConnection | undefined

beforeAll(async () => { await loadRoomScreen() })
beforeEach(() => {
  resetRealStores()
  net = new Network()
  connection = undefined
})
afterEach(() => {
  stopHarness(connection)
  connection = undefined
})

const MONEY_TEXT = /\$\s*\d|\bUSD\b|\bcost\b|\bmoney\b|\bcharged\b|\bspent\b|987654|0\.99/i

function mediaPart(id: string, filename: string) {
  return {
    type: 'image' as const,
    url: `/api/v1/media/workspace/sales/${id}`,
    filename,
    content_type: 'image/png',
    library_ref: { workspace_id: 'sales', path: `images/${filename}` },
  }
}

const waitingCall: ToolCall = {
  id: 'call-room-wait',
  tool: 'create_image',
  params: { prompt: 'a red boat', shape: 'square' },
  status: 'running',
}

const picture = {
  callId: 'call-room-picture',
  messageId: 'room-created-picture',
  media: {
    type: 'image' as const,
    url: '/api/v1/media/workspace/sales/room-picture-1',
    filename: 'red-boat.png',
    contentType: 'image/png',
    toolCallId: 'call-room-picture',
    libraryRef: { workspace_id: 'sales', path: 'images/red-boat.png' },
  },
}

describe('#2310 T-39/T-49 — created pictures in a group chat', () => {
  it('group chat shows a created picture as an ordinary attachment, live and reopened, with no waiting frame, change action or money text', async () => {
    const reopened = entry({
      id: 'room-created-picture', seq: 2, client_message_id: undefined,
      author: { kind: 'agent', agent_id: 'mia' }, text: '',
      attachments: [mediaPart('room-picture-1', 'red-boat.png')],
      addressees: [], deliveries: [], timestamp: NOW,
    })
    const harness = await openRoom(net, snapshot({
      seq: 2, entries: [reopened],
      allocated_cost_micro_usd: 987654, allocated_cost_unpriced: false, complete: true,
    }))
    connection = harness.connection

    await waitFor(() => expect(screen.getByAltText('red-boat.png'), 'reopened picture is shown').toBeInTheDocument())
    expect(screen.getByAltText('red-boat.png').getAttribute('src'), 'reopened picture keeps its media link').toBe('/api/v1/media/workspace/sales/room-picture-1')
    expect(document.querySelector('[data-testid="create-image-frame"]'), 'reopened group picture has no waiting frame').toBeNull()
    expect(document.querySelector('[data-testid="create-image-picture"]'), 'reopened group picture is not a created-picture element').toBeNull()
    expect(document.querySelector('[data-testid="create-image-row"]'), 'reopened group picture has no created-picture row').toBeNull()
    expect(document.querySelector('[data-testid="create-image-change"]'), 'reopened group picture has no change button').toBeNull()
    expect(screen.queryByRole('button', { name: 'Change this picture' })).toBeNull()
    expect(screen.queryByText(/Making the picture/)).toBeNull()
    expect(document.body.textContent ?? '', 'no money or cost text in the reopened group chat').not.toMatch(MONEY_TEXT)

    const live = entry({
      id: 'room-created-live', seq: 3, client_message_id: undefined,
      author: { kind: 'agent', agent_id: 'jim' }, text: '',
      attachments: [mediaPart('room-picture-2', 'blue-boat.png')],
      addressees: [], deliveries: [], timestamp: NOW,
    })
    await harness.emit({ type: 'room_entry', room_id: ROOM_ID, seq: 3, entry: live })
    await waitFor(() => expect(screen.getByAltText('blue-boat.png'), 'live picture is shown').toBeInTheDocument())
    expect(screen.getByAltText('blue-boat.png').getAttribute('src'), 'live picture keeps its media link').toBe('/api/v1/media/workspace/sales/room-picture-2')

    expect(document.querySelectorAll('[data-testid="create-image-frame"]'), 'live group picture has no waiting frame').toHaveLength(0)
    expect(document.querySelectorAll('[data-testid="create-image-picture"]'), 'live group picture is not a created-picture element').toHaveLength(0)
    expect(document.querySelectorAll('[data-testid="create-image-row"]'), 'live group picture has no created-picture row').toHaveLength(0)
    expect(document.querySelectorAll('[data-testid="create-image-change"]'), 'live group picture has no change button').toHaveLength(0)
    expect(screen.queryByRole('button', { name: 'Change this picture' })).toBeNull()
    expect(screen.queryByText(/Making the picture/)).toBeNull()
    expect(document.body.textContent ?? '', 'no money or cost text in the live group chat').not.toMatch(MONEY_TEXT)
  })

  it.each(['normal', 'verbose', 'debug'] as const)('picture detail: group has no waiting frame and one-to-one does at %s', (level) => {
    useChatPreferencesStore.getState().setDetailLevel(level)
    const roomView = render(
      <ConversationKindContext.Provider value="room">
        <CreateImageToolBlock call={waitingCall} messageId="msg-room-wait" running />
        <CreatedImagePicture pictures={[picture]} params={{ shape: 'square' }} turnId="turn-room" />
      </ConversationKindContext.Provider>,
    )
    expect(document.querySelector('[data-testid="create-image-frame"]'), 'room kind hides the waiting frame').toBeNull()
    expect(document.body.textContent ?? '', 'room kind hides Making the picture').not.toContain('Making the picture')
    expect(document.querySelector('[data-testid="create-image-change"]'), 'room kind hides the change action').toBeNull()
    expect(document.body.textContent ?? '', 'room kind has no money or cost text').not.toMatch(MONEY_TEXT)
    roomView.unmount()

    const sessionView = render(
      <ConversationKindContext.Provider value="session">
        <CreateImageToolBlock call={waitingCall} messageId="msg-session-wait" running />
        <CreatedImagePicture pictures={[picture]} params={{ shape: 'square' }} turnId="turn-session" />
      </ConversationKindContext.Provider>,
    )
    const frame = document.querySelector<HTMLElement>(`[data-image-call-id="${waitingCall.id}"] [data-testid="create-image-frame"]`)
      ?? document.querySelector<HTMLElement>('[data-testid="create-image-frame"]')
    expect(frame, 'session kind draws the waiting frame').not.toBeNull()
    expect(frame!.getAttribute('data-image-shape'), 'waiting frame keeps the asked shape').toBe('square')
    expect(frame!.textContent ?? '', 'waiting frame names the picture being made').toContain('Making the picture…')
    expect(sessionView.getByRole('button', { name: 'Change this picture' }), 'session kind shows Change this picture').toBeInTheDocument()
    expect(document.querySelector('[data-testid="create-image-change"]')).not.toBeNull()
  })
})
