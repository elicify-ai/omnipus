import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { emptyHistoryPage, queryDataWithEmptyHistory, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { ChatScreen } from './ChatScreen'

// Plain-list harness from ChatScreen.tool-order.test.tsx. Keep the reply,
// markdown, specialized and generic tool renderers and frame reducer real.
vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())
vi.mock('@tanstack/react-query', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-query')>(),
  useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
  useMutation: () => ({ mutate: vi.fn(), isPending: false }),
  useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
}))
vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))
vi.mock('@/lib/api/sessions', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api/sessions')>(),
  fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
}))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

const SID = 'session-steps-2313'
const REPLY = 'reply-steps-2313'
const TURN = 'turn-steps-2313'
const USAGE = /^get(?:[_ ]token)?[_ ]usage$/i // anchored: the collapsed Step line carries this description too
const RECALL = /^recall[_ ]memory$/i // anchored: the collapsed Step line now carries this description too
const METADATA = /^read[_ ]agent[_ ]metadata$/i // anchored: same reason
const REMEMBER = /^remember$/i // anchored: same reason
const FAILURE = /\b(?:fail(?:ed|ure)?|error)\b/i
const NUMBERED_FAILURE = /\b(?:1|one)\b.{0,24}\b(?:failed|failures?|errors?)\b|\b(?:failures?|errors?|failed)\b\s*[:(]?\s*(?:1|one)\b/i

type Frame = Parameters<ReturnType<typeof useChatStore.getState>['handleFrame']>[0]

function send(...frames: Frame[]) {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function token(content: string): Frame {
  return { type: 'token', session_id: SID, message_id: REPLY, turn_id: TURN, content }
}

function start(tool: string, params: Record<string, unknown> = {}): Frame {
  return { type: 'tool_call_start', session_id: SID, call_id: `call-${tool}`, tool, params }
}

function result(tool: string, output: unknown, error?: string): Frame {
  return {
    type: 'tool_call_result', session_id: SID, call_id: `call-${tool}`, tool,
    result: output, status: error ? 'error' : 'success', error,
  }
}

async function renderReply() {
  await act(async () => { render(<ChatScreen />) })
  // Wait for the history reveal, not merely for the mounted (covered) row.
  const reply = await screen.findByRole('article')
  expect(reply).toHaveAttribute('data-message-id', REPLY)
  return within(reply)
}

beforeEach(async () => {
  vi.stubGlobal('ResizeObserver', undefined)
  useConnectionStore.setState({ isConnected: true, liteMode: false, connection: null })
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  useChatPreferencesStore.getState().setDetailLevel('normal')
  const chat = useChatStore.getState()
  chat.resetSession()
  await chat.loadLatestHistory(SID)
  expect(useChatStore.getState().history.historyLoaded).toBe(true)
})

afterEach(() => vi.unstubAllGlobals())

describe('Part 1 #991 — Normal chat Steps', () => {
  it('groups adjacent generic calls in one reply but stops at assistant text and a file preview', async () => {
    const boundary = 'I will check the source next.'
    send(
      token('I will check my context.'),
      start('get_usage'), result('get_usage', { tokens: 12 }),
      start('recall_memory'), result('recall_memory', { text: 'Prior notes found' }),
      token(boundary),
      start('read_agent_metadata'), result('read_agent_metadata', { text: 'Profile found' }),
      start('read_file', { path: 'source.txt' }), result('read_file', { text: 'Source content' }),
      start('remember'), result('remember', { text: 'Saved note' }),
      { type: 'done', session_id: SID, turn_id: TURN },
    )
    const reply = await renderReply()
    const narration = reply.getByText(boundary)
    const file = reply.getByRole('button', { name: /source\.txt/i, expanded: false })
    const steps = reply.getAllByRole('button', { expanded: false }).filter((button) => button !== file)
    expect(steps, 'one disclosure per generic run, not one per call').toHaveLength(3)
    const [beforeText, beforeFile, afterFile] = steps
    const ordered = [beforeText, narration, beforeFile, file, afterFile]
    for (const [index, node] of ordered.slice(1).entries()) {
      expect(ordered[index].compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    }

    const user = userEvent.setup()
    await user.click(beforeText)
    const usage = reply.getByText(USAGE)
    const recall = reply.getByText(RECALL)
    expect(usage).toBeVisible()
    expect(recall).toBeVisible()
    expect(usage.compareDocumentPosition(recall) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(recall.compareDocumentPosition(narration) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(beforeFile).toHaveAttribute('aria-expanded', 'false')
    expect(afterFile).toHaveAttribute('aria-expanded', 'false')
    await user.click(beforeText)
    await user.click(beforeFile)
    expect(reply.getByText(METADATA)).toBeVisible()
    expect(afterFile).toHaveAttribute('aria-expanded', 'false')
    await user.click(afterFile)
    expect(reply.getByText(REMEMBER)).toBeVisible()
    expect(file).toBeVisible()
    expect(file).toHaveAttribute('aria-expanded', 'false')
  })

  it('announces the first visible failure without expanding or exposing failure details until Enter', async () => {
    const reason = 'Usage service refused the lookup.'
    const privateWhileCollapsed = [USAGE, /Usage service refused the lookup/i, NUMBERED_FAILURE]
    send(token('I will check two sources.'), start('get_usage'), start('recall_memory'))
    const reply = await renderReply()
    const step = reply.getByRole('button', { expanded: false })
    expect(step).not.toHaveAccessibleName(FAILURE)
    expect(step).not.toHaveAccessibleDescription(FAILURE)

    // Leave recall_memory running: the first visible failure must speak up
    // immediately, not wait for the second result or a done frame.
    send(result('get_usage', null, reason))
    const failedStep = reply.getByRole('button', { expanded: false })
    expect(
      reply.queryByRole('button', { name: FAILURE, expanded: false }) ??
      reply.queryByRole('button', { description: FAILURE, expanded: false }),
      'the collapsed Step communicates failure without relying on color',
    ).toBe(failedStep)
    for (const pattern of privateWhileCollapsed) {
      expect(reply.queryByText(pattern)).not.toBeInTheDocument()
      expect(failedStep).not.toHaveAccessibleName(pattern)
      expect(failedStep).not.toHaveAccessibleDescription(pattern)
      expect(reply.queryByTitle(pattern)).not.toBeInTheDocument()
    }

    expect(failedStep.tabIndex).toBeGreaterThanOrEqual(0)
    failedStep.focus()
    const user = userEvent.setup()
    await user.keyboard('{Enter}')
    expect(failedStep).toHaveAttribute('aria-expanded', 'true')
    expect(reply.getByText(USAGE)).toBeVisible()
    expect(reply.getByText(reason)).toBeVisible()

    await user.keyboard('{Enter}')
    expect(failedStep).toHaveAttribute('aria-expanded', 'false')
    expect(reply.queryByText(reason)).not.toBeInTheDocument()
  })
})
