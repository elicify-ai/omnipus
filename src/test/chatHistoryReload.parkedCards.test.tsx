// A reopened chat must keep the parked question and secret rows showing Done
// and restore the pending card from the session state, ready to use. After the
// person answers or submits and opens the chat again, the rows still show Done
// and no card asks for a response.
//
// REAL HTTP/WS adapters, stores, history loader, list, badges and cards; only
// the process edges (network, WebSocket, browser geometry) are doubled.
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import type { Message } from '@/lib/api/generated/openapi-types'
import type {
  AskUserQuestionCard as AskCard,
  ClientFrame,
  ServerFrame,
  SessionStateSecretRequest,
} from '@/lib/api/generated/asyncapi-types'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSecretRequestStore } from '@/store/secretRequests'
import { useSessionStore } from '@/store/session'
import { VirtualizedMessageList } from '@/components/chat/ChatMessageList'
import { AskUserQuestionThreadTail } from '@/components/chat/AskUserQuestionCard'
import { SecretRequestThreadTail } from '@/components/chat/SecretRequestCard'
import { Stage1Network, resetStage1App, stopStage1App } from '../../tests/l1-room-ui/stage1-harness'
import { json } from '../../tests/l1-room-ui/harness'
import { entry, expectValidPage, page, pos, STAMP } from '../../tests/chat-history-paging/fixtures'
import { historyTransport } from '../../tests/chat-history-paging/transport'

const SID = 'history-parked-cards-session'
const ASK_CALL = 'call-parked-question'
const ASK_CARD = 'card-parked-question-1'
const SECRET_CALL = 'call-parked-secret'
const SECRET_ID = 'req-parked-secret-1'
const SECRET_FIELD_KEY = 'api_key'
const SECRET_FIELD_LABEL = 'Reporting API key'
const SECRET_VALUE = 'fixture-secret-value-1234'
const SECRET_REFERENCE = 'reporting_key.v1'

type Phase = 'waiting' | 'resolved'
type Transport = ReturnType<typeof historyTransport>

let network: Stage1Network
let transport: Transport | undefined

const ASK_PARAMS = {
  questions: [{
    header: 'Scope',
    question: 'Single or multiplayer?',
    options: [{ label: 'Single', description: 'one player' }, { label: 'Multi', description: 'two players' }],
  }],
}

function historySources(): Message[] {
  const askSource = entry(1, {
    id: 'history-parked-question-row',
    type: 'tool_call',
    role: 'assistant',
    content: '',
    agent_id: 'mia',
    turn_id: 'turn-parked-question',
    tool_calls: [{
      id: ASK_CALL,
      tool: 'AskUserQuestion',
      status: 'parked',
      parameters: ASK_PARAMS,
      result: { text: JSON.stringify({ status: 'pending', card_id: ASK_CARD, question_count: 1 }) },
      content_state: 'full',
    }],
  })
  const secretSource = entry(2, {
    id: 'history-parked-secret-row',
    type: 'tool_call',
    role: 'assistant',
    content: '',
    agent_id: 'mia',
    turn_id: 'turn-parked-secret',
    tool_calls: [{
      id: SECRET_CALL,
      tool: 'request_secret',
      status: 'parked',
      parameters: { purpose: SECRET_FIELD_LABEL, endpoint: 'https://api.example.test/v1' },
      result: { text: `Secret request pending (request_id=${SECRET_ID}).` },
      content_state: 'full',
    }],
  })
  return [askSource, secretSource]
}

function historyPage() {
  const selected = page(historySources(), { sessionId: SID, rows: 2, info: { limit: 20, min_rows: 1 } })
  expectValidPage(selected, [pos(1), pos(2)], 2)
  return selected
}

function pendingAskCard(): AskCard {
  return {
    card_id: ASK_CARD,
    session_id: SID,
    agent_id: 'mia',
    status: 'pending',
    created_at: STAMP,
    questions: ASK_PARAMS.questions,
  }
}

function secretRequest(phase: Phase): SessionStateSecretRequest {
  return {
    request_id: SECRET_ID,
    session_id: SID,
    state: phase === 'waiting' ? 'pending' : 'submitted',
    acting_agent_id: 'mia',
    acting_agent_name: 'Mia',
    purpose: SECRET_FIELD_LABEL,
    recipient: { kind: 'provider_key', lines: ['AI provider key'] },
    fields: [{ key: SECRET_FIELD_KEY, label: SECRET_FIELD_LABEL }],
    ...(phase === 'resolved' ? { reference_names: [SECRET_REFERENCE] } : {}),
    updated_at: STAMP,
  }
}

function sessionState(phase: Phase): Extract<ServerFrame, { type: 'session_state' }> {
  return {
    type: 'session_state',
    session_id: SID,
    user_id: 'parked-card-reader',
    emitted_at: STAMP,
    pending_approvals: [],
    history_state: { status: 'available' },
    pending_asks: phase === 'waiting' ? [pendingAskCard()] : [],
    secret_requests: [secretRequest(phase)],
  }
}

function List() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore((store) => store.messages)
  return (
    <AssistantRuntimeProvider runtime={runtime}>
      <ThreadPrimitive.Root>
        <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
        <AskUserQuestionThreadTail agents={[{ id: 'mia', name: 'Mia' }]} />
        <SecretRequestThreadTail />
      </ThreadPrimitive.Root>
    </AssistantRuntimeProvider>
  )
}

function draw() {
  render(<QueryClientProvider client={queryClient}><List /></QueryClientProvider>)
}

function attachSessionIds(current: Transport): string[] {
  return current.socket.sent
    .filter((frame): frame is Extract<ClientFrame, { type: 'attach_session' }> => frame.type === 'attach_session')
    .map((frame) => frame.session_id)
}

// Opening the chat again starts with empty client stores, loads the saved
// history page over HTTP and receives the current session state on reconnect.
async function openChat(phase: Phase): Promise<Transport> {
  if (transport) transport.connection.disconnect()
  cleanup()
  resetStage1App()
  act(() => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    useSessionStore.getState().setActiveSession(SID, 'mia')
  })
  vi.stubGlobal('ResizeObserver', undefined)
  transport = historyTransport()
  transport.attach(SID)
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(SID, { limit: 20, min_rows: 1 })
  })
  // The transport keeps an attach answer to itself until catch_up_complete, as a
  // real gateway ends it; a session_state alone never reaches the store.
  transport.deliver(
    sessionState(phase),
    { type: 'catch_up_complete', session_id: SID, seq: 1, boot_id: 'parked-boot', mode: 'incremental' },
  )
  draw()
  transport.flush()
  transport.flush()
  return transport
}

function toolRow(callId: string): HTMLElement {
  const rows = document.querySelectorAll<HTMLElement>(`[data-history-tool-row="${callId}"]`)
  expect(rows, 'instrument: exactly one real history tool row').toHaveLength(1)
  expect(rows[0], 'the reopened row is visible, not still under the opening cover').toBeVisible()
  return rows[0]
}

function expectDoneBadge(callId: string): string {
  const row = toolRow(callId)
  const badges = within(row).getAllByTestId('tool-call-badge')
  expect(badges, 'instrument: the tool row renders its real status badge').toHaveLength(1)
  const text = badges[0].textContent ?? ''
  expect(text, 'the parked tool row reads Done').toContain('Done')
  expect(text, 'never a waiting spinner').not.toContain('Running...')
  expect(text, 'never Failed').not.toContain('Failed')
  expect(text, 'no zero duration is invented').not.toContain('0ms')
  return text
}

async function expectWaitingCardsUsable(current: Transport): Promise<void> {
  const ask = screen.getByTestId('ask-user-question-card')
  expect(ask).toBeVisible()
  expect(within(ask).getByTestId('ask-user-submit')).toBeDisabled()
  const options = within(ask).getAllByTestId('ask-user-option')
  expect(options.map((option) => option.textContent)).toEqual(
    expect.arrayContaining([expect.stringContaining('Single'), expect.stringContaining('Multi')]),
  )

  const secretCards = screen.getAllByTestId('secret-request-card')
  expect(secretCards, 'the reopened chat carries one pending secret card').toHaveLength(1)
  expect(secretCards[0]).toHaveAttribute('data-state', 'pending')
  const input = within(secretCards[0]).getByTestId(`secret-request-field-${SECRET_FIELD_KEY}`)
  expect(input).toBeVisible()
  expect(input).toHaveAttribute('type', 'password')
  expect(within(secretCards[0]).getByTestId('secret-request-submit')).toBeEnabled()

  const user = userEvent.setup()
  const single = options.find((option) => option.textContent?.includes('Single'))
  if (!single) throw new Error('instrument: the Single option must exist')
  await user.click(single)
  expect(within(ask).getByTestId('ask-user-submit')).toBeEnabled()
  await user.click(within(ask).getByTestId('ask-user-submit'))

  const answers = current.socket.sent.filter((frame) => frame.type === 'ask_user_answer')
  expect(answers, 'using the reopened card sends one real ask_user_answer frame').toEqual([{
    type: 'ask_user_answer',
    card_id: ASK_CARD,
    session_id: SID,
    answers: [{ header: 'Scope', selected: ['Single'] }],
  }])

  await user.type(input, SECRET_VALUE)
  await user.click(within(secretCards[0]).getByTestId('secret-request-submit'))
  await waitFor(() => {
    expect(screen.getByTestId('secret-request-result').textContent).toBe(`Saved · stored as ${SECRET_REFERENCE}`)
  })

  const posts = network.requests.filter((request) => request.method === 'POST')
  expect(posts, 'using the reopened secret card sends one submit request').toHaveLength(1)
  expect(posts[0].path).toBe(`/api/v1/secret-requests/${SECRET_ID}/submit`)
  expect(posts[0].body).toEqual({ values: { [SECRET_FIELD_KEY]: SECRET_VALUE } })
  expect(JSON.stringify(current.socket.sent), 'the secret value never travels over the chat socket').not.toContain(SECRET_VALUE)
  expect(JSON.stringify(useSecretRequestStore.getState()), 'the secret value never lands in shared state').not.toContain(SECRET_VALUE)
}

function expectResolvedCardsNotActionable(): void {
  expect(screen.queryByTestId('ask-user-question-card'), 'after the answer the question card is gone').toBeNull()
  expect(screen.queryByTestId('ask-user-thread-tail'), 'no pending question tail remains').toBeNull()

  expect(screen.queryByTestId(`secret-request-field-${SECRET_FIELD_KEY}`), 'the secret form field is gone').toBeNull()
  expect(screen.queryByTestId('secret-request-submit'), 'no secret submit control remains').toBeNull()
  expect(screen.queryByTestId('secret-request-cancel'), 'no secret cancel control remains').toBeNull()
  // A submitted request is still shown after the chat is loaded again, as its
  // receipt: omnipus-system-agent-spec.md FR-074 ("submitted ... restored from
  // the snapshot after reload"). The card code is unchanged since 6548c505.
  const secretCards = screen.getAllByTestId('secret-request-card')
  expect(secretCards, 'exactly one secret card remains: the resolved receipt').toHaveLength(1)
  expect(secretCards[0]).toHaveAttribute('data-state', 'submitted')
  expect(secretCards[0].querySelectorAll('input, textarea, button[type="submit"]'), 'the receipt holds no input field or submit button').toHaveLength(0)
  expect(within(secretCards[0]).getByTestId('secret-request-result').textContent).toBe(`Saved · stored as ${SECRET_REFERENCE}`)
}

beforeEach(() => {
  transport = undefined
  network = new Stage1Network()
  const selected = historyPage()
  network.respond('GET', `/api/v1/sessions/${SID}/messages`, () => json(selected))
  network.respond('POST', `/api/v1/secret-requests/${SECRET_ID}/submit`, () => json({
    request_id: SECRET_ID,
    state: 'submitted',
    reference_names: [SECRET_REFERENCE],
    updated_at: STAMP,
  }))
})

afterEach(async () => {
  transport?.connection.disconnect()
  transport = undefined
  await stopStage1App()
  expect(network.unexpected, 'every HTTP request is declared at the process edge').toStrictEqual([])
})

describe('reopened chat with parked question and secret rows', () => {
  it('restores both Done badges and actionable cards on every reopen while waiting, then keeps Done and stops asking after the cards are used', async () => {
    const first = await openChat('waiting')
    const askBadge = expectDoneBadge(ASK_CALL)
    const secretBadge = expectDoneBadge(SECRET_CALL)
    expect(screen.getByTestId('ask-user-question-card'), 'instrument: the waiting question card is present on first open').toBeVisible()
    expect(screen.getAllByTestId('secret-request-card'), 'instrument: the waiting secret card is present on first open').toHaveLength(1)
    expect(attachSessionIds(first)).toEqual([SID])

    const reopened = await openChat('waiting')
    expect(expectDoneBadge(ASK_CALL), 'the question row badge is unchanged by reopening').toBe(askBadge)
    expect(expectDoneBadge(SECRET_CALL), 'the secret row badge is unchanged by reopening').toBe(secretBadge)
    expect(attachSessionIds(reopened)).toEqual([SID])

    await expectWaitingCardsUsable(reopened)

    await openChat('resolved')
    expect(expectDoneBadge(ASK_CALL), 'the question row still reads Done after answering and reopening').toBe(askBadge)
    expect(expectDoneBadge(SECRET_CALL), 'the secret row still reads Done after submitting and reopening').toBe(secretBadge)
    expectResolvedCardsNotActionable()
  })
})
