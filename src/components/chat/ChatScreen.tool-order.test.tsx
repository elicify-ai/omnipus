/**
 * ChatScreen.tool-order.test.tsx — DOM ordering regression net for the
 * "tool calls sink to the bottom when a stream finishes" bug.
 *
 * Root cause (see commit 5d6c1e0e for the store-side fix and
 * src/lib/messageParts.ts for the renderer-side fix): once a stream
 * finished (or a session replayed), VirtualAssistantMessageRow rendered
 * `message.content` as ONE text block, then ALL of `message.tool_calls`
 * after it — collapsing whatever interleaved order the assistant actually
 * streamed in. The store now stamps every baked tool call with `textOffset`
 * (PositionedToolCall, src/store/chat.ts); the renderer now threads that
 * through splitMessageParts (src/lib/messageParts.ts) to rebuild the true
 * order. This suite drives the REAL store via `handleFrame` (the same
 * sequence a live stream produces) and asserts the FINISHED message's DOM
 * still shows text/tool-call/text in the order they happened — this must
 * never regress silently.
 *
 * Style follows ChatScreen.plain-list-parity.test.tsx: full ChatScreen
 * render, ResizeObserver forced undefined (PlainMessageList fallback, which
 * — unlike the virtualized path — renders every message including a
 * still-streaming one, so no extra state juggling is needed), historical-
 * markdown and GenericToolCall mocked down to their STABLE contracts only
 * (data-testid="historical-markdown" / data-testid="tool-call-badge" +
 * data-tool — the two attributes the task brief guarantees are preserved
 * across the sibling agent's concurrent GenericToolCall/ToolCallBadge/
 * toolStatusConfig restyle). No assertion in this file touches any of
 * those three files' internal markup or classes.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, fireEvent } from '@testing-library/react'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage, PositionedToolCall } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
    useMutation: () => ({ mutate: vi.fn(), isPending: false }),
    useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
  }
})

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

// importOriginal: useSlashMenu now calls useChatAgents unconditionally (the
// "@" mention menu — src/hooks/useChatAgents.ts), which needs real
// `fetchWorkspaces`/`workspacesQueryKeys`/`isWorker` even though this file
// doesn't exercise mentions. The workspaces query stays disabled (no
// activeWorkspaceId set here), so `fetchWorkspaces` is never actually
// invoked — this just needs to exist so the module loads.
import { emptyHistoryPage, queryDataWithEmptyHistory, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchAboutInfo: vi.fn().mockResolvedValue({ preview_port: 5001 }),
    createSession: vi.fn(),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
    isApiError: vi.fn().mockReturnValue(false),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
  }
})

// Mocked down to the STABLE contract only: renders the raw content string
// (no markdown parsing) inside data-testid="historical-markdown", so
// assertions can find each interleaved text slice by its literal text.
vi.mock('./historical-markdown', () => ({
  HistoricalMessageMarkdown: ({ content }: { content: string }) =>
    React.createElement('div', { 'data-testid': 'historical-markdown' }, content),
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
// Mocked down to the STABLE contract the task brief guarantees:
// data-testid="tool-call-badge" + data-tool — GenericToolCall's actual
// markup/classes are being restyled concurrently by a sibling agent and are
// deliberately NOT asserted against here.
vi.mock('./tools/GenericToolCall', () => ({
  GenericToolCall: ({ toolName }: { toolName: string }) =>
    React.createElement('div', { 'data-testid': 'tool-call-badge', 'data-tool': toolName }, toolName),
}))
// F2 (test hardening, gate 6): the two SPECIALIZED replay branches
// VirtualAssistantMessageRow routes to instead of GenericToolCall — mocked
// down to the SAME stable contract (data-testid="tool-call-badge" +
// data-tool) so the ordering assertions below don't care which branch
// rendered the badge, only WHERE it landed relative to the text slices.
// `isReplayBrowserToolName` is narrowed to the one tool name this file
// actually drives ('browser.click') rather than reproducing BrowserTool.tsx's
// full BROWSER_TOOL_SPECS table — that table is owned by a sibling agent
// and restyled concurrently; this file only needs ONE real member of it to
// prove the routing/ordering, not full coverage of all six tool names
// (BrowserTool.tsx's own tests own that).
vi.mock('./tools/BrowserTool', () => ({
  isReplayBrowserToolName: (toolName: string) => toolName === 'browser.click',
  BrowserToolReplayBlock: ({ toolName }: { toolName: string }) =>
    React.createElement('div', { 'data-testid': 'tool-call-badge', 'data-tool': toolName }, toolName),
}))
vi.mock('./tools/WebServeUI', () => ({
  WebServeBlock: ({ toolName }: { toolName: string }) =>
    React.createElement('div', { 'data-testid': 'tool-call-badge', 'data-tool': toolName }, toolName),
}))
vi.mock('./markdown-text', () => ({
  MarkdownText: () => React.createElement('div', {}),
}))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

import { ChatScreen } from './ChatScreen'

const SID = 'test-session-tool-order'

// ── DOM-order assertion helpers ──────────────────────────────────────────────

/** Asserts `a` precedes `b` in document order, via Node.compareDocumentPosition. */
function expectBefore(a: Element, b: Element): void {
  const position = a.compareDocumentPosition(b)
  expect(
    (position & Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
    `expected ${a.outerHTML} to precede ${b.outerHTML} in document order`,
  ).toBe(true)
}

/**
 * All interleaved text/tool-call parts for the rendered message, in DOM order.
 *
 * The selector covers BOTH render shapes a tool call can take since the
 * chat-tool-ui-collapse landing: the generic badge (tool-call-badge — mock
 * stubs + the real GenericToolCall fallthrough) and the five dedicated
 * blocks' toggles (bash-output-toggle, file-read-toggle, file-tree-toggle,
 * web-search-toggle, web-fetch-toggle — real BashOutputBlock/FileReadBlock/
 * FileTreeBlock/WebSearchBlock/WebFetchBlock). A tool with a dedicated block
 * renders its own toggle, which the old selector never matched — that is why
 * a live web_search call was invisible to this net and the core case saw 2
 * nodes instead of 3.
 */
/**
 * The Normal Step disclosure toggles in this container, in DOM order.
 *
 * #2313: at the default Normal level a run of adjacent generic calls is
 * grouped into ONE collapsed Step (ChatToolStep.tsx::groupToolSteps; spec
 * AC-1/7/8), whose disclosure is a button labelled "Step" (or "Step · <label>"
 * while running). The grouped badge lives in the collapsed body, so it is
 * absent from the DOM until the Step is expanded — the ordering net below
 * therefore matches the Step toggle in place of the raw badge.
 */
function stepToggles(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>('button[aria-expanded]')).filter(
    (button) => /^step\b/i.test((button.textContent ?? '').trim()),
  )
}

function orderedPartNodes(container: HTMLElement): Element[] {
  const direct = Array.from(
    container.querySelectorAll(
      [
        '[data-testid="historical-markdown"]',
        '[data-testid="tool-call-badge"]',
        '[data-testid="bash-output-toggle"]',
        '[data-testid="file-read-toggle"]',
        '[data-testid="file-tree-toggle"]',
        '[data-testid="web-search-toggle"]',
        '[data-testid="web-fetch-toggle"]',
      ].join(', '),
    ),
  )
  // A collapsed Step stands where its grouped call stood, so it joins the
  // ordered list; merge both sets in document order.
  return [...direct, ...stepToggles(container)].sort((a, b) => {
    const position = a.compareDocumentPosition(b)
    if (position & Node.DOCUMENT_POSITION_FOLLOWING) return -1
    if (position & Node.DOCUMENT_POSITION_PRECEDING) return 1
    return 0
  })
}

// ── Bucket-seeding helper (for the offset-less fallback case, which needs a
// hand-built PositionedToolCall with no `textOffset` — not reachable via a
// normal handleFrame sequence) ────────────────────────────────────────────────

function seedBucket(messages: ChatMessage[]): void {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...((s.sessionsById ?? {})[SID] ?? {}),
        ...bucket,
        isStreaming: false,
        isReplaying: false,
        replayCompletedForSession: SID,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
        sessionTokens: 0,
        sessionCost: 0,
        rateLimitEvent: null,
        lastUserMessageAt: null,
        cancelStage: null,
        lastReceivedEventTime: null,
        trimmedCount: 0,
      },
    },
    messages,
    isStreaming: false,
    isReplaying: false,
    replayCompletedForSession: SID,
  }))
}

// ── Shared render helper ─────────────────────────────────────────────────────
// Every test renders the same way: full ChatScreen through the PlainMessageList
// fallback, then collect the ordered part nodes. One shared helper keeps the
// describe blocks under their grandfathered function budgets
// (scripts/budgets/functions.txt) — pure extraction, no assertion changed.

async function renderAndCollectNodes(): Promise<{ container: HTMLElement; nodes: Element[] }> {
  let container!: HTMLElement
  await act(async () => {
    const result = render(<ChatScreen />)
    container = result.container
  })
  return { container, nodes: orderedPartNodes(container) }
}

// ── Shared frame helpers ─────────────────────────────────────────────────────
// Each dispatches ONE handleFrame payload through act(), byte-identical to the
// inline calls they replaced (`extra` carries the replay/agent fields only some
// frames set).

function sendToken(content: string): void {
  act(() => {
    useChatStore.getState().handleFrame({ type: 'token', content, session_id: SID })
  })
}

function sendDone(): void {
  act(() => {
    useChatStore.getState().handleFrame({ type: 'done', session_id: SID })
  })
}

function startToolCall(callId: string, tool: string, params: Record<string, unknown>, extra: Record<string, unknown> = {}): void {
  act(() => {
    useChatStore.getState().handleFrame({
      type: 'tool_call_start',
      call_id: callId,
      tool,
      params,
      session_id: SID,
      ...extra,
    })
  })
}

function resolveToolCall(callId: string, tool: string, result: unknown, extra: Record<string, unknown> = {}): void {
  act(() => {
    useChatStore.getState().handleFrame({
      type: 'tool_call_result',
      call_id: callId,
      tool,
      result,
      status: 'success',
      session_id: SID,
      ...extra,
    })
  })
}

beforeEach(() => {
  useConnectionStore.setState({
    isConnected: true,
    liteMode: false,
    reconnectPhase: null,
    reconnectAttempt: 0,
    connectionError: null,
    connection: null,
  })
  // Force the PlainMessageList fallback (as plain-list-parity does) so a
  // still-mid-merge or already-finished message renders through
  // VirtualAssistantMessageRow without needing to fake element geometry for
  // the virtualizer.
  vi.unstubAllGlobals()
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  ;(globalThis as any).ResizeObserver = undefined

  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  act(() => {
    useChatStore.getState().resetSession()
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('ChatScreen — tool-call/text DOM ordering (interleaving regression net)', () => {
  it('interleaves a single tool call between two streamed text segments (the core regression case)', async () => {
    // Exact sequence a live stream produces: token -> tool_call_start ->
    // tool_call_result -> token -> done. Before the fix, the finished
    // bubble would show "Let me check. The answer is 42." as ONE block
    // with the badge stranded after it.
    sendToken('Let me check. ')
    startToolCall('tc1', 'web_search', { query: 'the answer' })
    resolveToolCall('tc1', 'web_search', { hits: [] })
    sendToken('The answer is 42.')
    sendDone()

    const { nodes } = await renderAndCollectNodes()
    expect(nodes).toHaveLength(3)
    expect(nodes[0]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[0].textContent).toContain('Let me check.')
    // web_search has a dedicated block since chat-tool-ui-collapse: it renders
    // WebSearchBlock's toggle (web-search-toggle), not the generic badge. The
    // toggle carries the tool name as visible text — that plus the dedicated
    // testid is the identity check; there is no data-tool attribute on this
    // shape.
    expect(nodes[1]).toHaveAttribute('data-testid', 'web-search-toggle')
    expect(nodes[1].textContent).toContain('web_search')
    expect(nodes[2]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[2].textContent).toContain('The answer is 42.')

    // Explicit compareDocumentPosition check per the load-bearing assertion
    // this suite exists to pin.
    expectBefore(nodes[0], nodes[1])
    expectBefore(nodes[1], nodes[2])
  })

  it('hides a delegate tool call at Normal (no badge; the delegation event line is its surface) between two streamed text segments', async () => {
    // #2313 Normal: a `delegate` call is NOT a Step member — it is hidden
    // entirely (toolVisibility.ts::shouldRenderToolCall; spec §12.2 row L7:
    // the grey delegation event line is the delegation surface). So only the
    // two text segments remain, still in stream order. The generic-badge path
    // this case originally exercised is covered by the Step-expansion
    // assertions in the two-calls case below.
    sendToken('Delegating now. ')
    startToolCall('tc_delegate', 'delegate', { task: 'summarize the log' })
    resolveToolCall('tc_delegate', 'delegate', { text: 'done' })
    sendToken('Delegation finished.')
    sendDone()

    const { nodes } = await renderAndCollectNodes()
    expect(nodes).toHaveLength(2)
    expect(nodes[0]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[0].textContent).toContain('Delegating now.')
    expect(nodes[1]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[1].textContent).toContain('Delegation finished.')
    expectBefore(nodes[0], nodes[1])
    expect(nodes.some((node) => node.getAttribute('data-tool') === 'delegate')).toBe(false)
  })

  it('interleaves two tool calls with three distinct text segments, in true stream order', async () => {
    sendToken('A')
    startToolCall('tc1', 'tool_a', {})
    resolveToolCall('tc1', 'tool_a', 1)
    sendToken('B')
    startToolCall('tc2', 'tool_b', {})
    resolveToolCall('tc2', 'tool_b', 2)
    sendToken('C')
    sendDone()

    const { container, nodes } = await renderAndCollectNodes()
    // #2313 Normal: each adjacent generic call groups into its own collapsed
    // Step (ChatToolStep.tsx::groupToolSteps; spec AC-1/7/8), so the parts
    // render text → Step → text → Step → text. The grouped badge is in the
    // collapsed body and is absent from the DOM until the Step is expanded.
    expect(nodes).toHaveLength(5)
    expect(nodes[0].textContent).toBe('A')
    expect(nodes[1]).toHaveAttribute('aria-expanded', 'false')
    expect(nodes[2].textContent).toContain('B')
    expect(nodes[3]).toHaveAttribute('aria-expanded', 'false')
    expect(nodes[4].textContent).toContain('C')

    for (let i = 0; i < nodes.length - 1; i++) expectBefore(nodes[i], nodes[i + 1])

    // Expanding each Step reveals the call it grouped, in the same order.
    fireEvent.click(nodes[1])
    fireEvent.click(nodes[3])
    const badgeA = container.querySelector('[data-tool="tool_a"]')
    const badgeB = container.querySelector('[data-tool="tool_b"]')
    expect(badgeA).not.toBeNull()
    expect(badgeB).not.toBeNull()
    expectBefore(badgeA!, badgeB!)
  })

  it('a tool call with no recorded textOffset (reconnect edge) falls back to rendering after all text — pins the legacy fallback', async () => {
    // Not reachable via a normal handleFrame sequence (every live bake path
    // now stamps an offset) — mirrors the store's own reconnect-guard
    // fixture (chat.tool-call-offset.test.ts) by hand-building a
    // PositionedToolCall with no `textOffset` key at all.
    const assistantMsg: ChatMessage = {
      id: 'msg_reconnect',
      role: 'assistant',
      content: 'reconnected text',
      timestamp: new Date().toISOString(),
      status: 'done',
      tool_calls: [
        { id: 'tc_orphan', tool: 'shell', params: {}, status: 'success' } as PositionedToolCall,
      ],
    }
    seedBucket([assistantMsg])

    const { container, nodes } = await renderAndCollectNodes()
    // #2313 Normal: `shell` is a generic call, so it groups into one
    // collapsed Step after the text — the offset-less fallback placement
    // (after all text) is unchanged; only the badge now sits behind the
    // Step's disclosure.
    expect(nodes).toHaveLength(2)
    expect(nodes[0]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[0].textContent).toContain('reconnected text')
    expect(nodes[1]).toHaveAttribute('aria-expanded', 'false')
    expectBefore(nodes[0], nodes[1])
    fireEvent.click(nodes[1])
    expect(container.querySelector('[data-tool="shell"]')).not.toBeNull()
  })

  it('a WS-replay same-turn merge (segment A -> tool call -> segment B) renders A, tool, B in that DOM order', async () => {
    // Mirrors chat.tool-call-offset.test.ts's WS-replay same-turn merge
    // fixture: two replay_message entries sharing turn_id/agent_id coalesce
    // into one bubble, with the tool call started in between.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_message',
        role: 'assistant',
        content: 'A',
        id: 'entry-1',
        agent_id: 'agent-ray',
        turn_id: 'turn-interleaved-1',
        session_id: SID,
      })
    })
    startToolCall('tc_shell', 'shell', { cmd: 'echo hi' }, { agent_id: 'agent-ray' })
    resolveToolCall('tc_shell', 'shell', { stdout: 'hi\n' }, { duration_ms: 42 })
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_message',
        role: 'assistant',
        content: 'B',
        id: 'entry-2',
        agent_id: 'agent-ray',
        turn_id: 'turn-interleaved-1',
        session_id: SID,
      })
    })

    const assistantMsgs = useChatStore.getState().messages.filter((m) => m.role === 'assistant')
    expect(assistantMsgs).toHaveLength(1)
    expect(assistantMsgs[0].content).toBe('A\n\nB')

    const { container, nodes } = await renderAndCollectNodes()
    // #2313 Normal: the shell call groups into a collapsed Step between the
    // two text segments; expand it to see the grouped call.
    expect(nodes).toHaveLength(3)
    expect(nodes[0].textContent).toBe('A')
    expect(nodes[1]).toHaveAttribute('aria-expanded', 'false')
    expect(nodes[2].textContent).toContain('B')
    expectBefore(nodes[0], nodes[1])
    expectBefore(nodes[1], nodes[2])
    fireEvent.click(nodes[1])
    expect(container.querySelector('[data-tool="shell"]')).not.toBeNull()
  })

  // F2 (test hardening, gate 6): the two SPECIALIZED replay branches
  // (BrowserToolReplayBlock, WebServeBlock) that VirtualAssistantMessageRow
  // routes to INSTEAD of GenericToolCall for certain tool names — the
  // interleaving fix (splitMessageParts) is applied to the SAME `parts`
  // array regardless of which branch renders a given tool call, but that
  // was never actually exercised by a live stream sequence before: the
  // other tests in this file all use plain/unregistered tool names, which
  // only ever hit the GenericToolCall branch.
  it('interleaves a browser.click tool call (BrowserToolReplayBlock branch) between two streamed text segments', async () => {
    sendToken('Let me click. ')
    startToolCall('tc_browser', 'browser.click', { selector: '#submit' })
    resolveToolCall('tc_browser', 'browser.click', { ok: true })
    sendToken('Clicked it.')
    sendDone()

    const { nodes } = await renderAndCollectNodes()
    expect(nodes).toHaveLength(3)
    expect(nodes[0]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[0].textContent).toContain('Let me click.')
    expect(nodes[1]).toHaveAttribute('data-testid', 'tool-call-badge')
    expect(nodes[1]).toHaveAttribute('data-tool', 'browser.click')
    expect(nodes[2]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[2].textContent).toContain('Clicked it.')
    expectBefore(nodes[0], nodes[1])
    expectBefore(nodes[1], nodes[2])
  })

  it('interleaves a web_serve tool call (WebServeBlock branch) between two streamed text segments', async () => {
    sendToken('Starting the preview. ')
    startToolCall('tc_serve', 'web_serve', { path: '/app', port: 5173 })
    resolveToolCall('tc_serve', 'web_serve', { url: '/preview/agent/token/' })
    sendToken('It is live now.')
    sendDone()

    const { nodes } = await renderAndCollectNodes()
    expect(nodes).toHaveLength(3)
    expect(nodes[0]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[0].textContent).toContain('Starting the preview.')
    expect(nodes[1]).toHaveAttribute('data-testid', 'tool-call-badge')
    expect(nodes[1]).toHaveAttribute('data-tool', 'web_serve')
    expect(nodes[2]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[2].textContent).toContain('It is live now.')
    expectBefore(nodes[0], nodes[1])
    expectBefore(nodes[1], nodes[2])
  })
})

// F4 (test hardening, gate 6): REST cold-load ordering — a session opened
// with the WebSocket unavailable (or the WS replay never firing) falls back
// to ChatScreen.tsx's REST-history effect (~2165-2181 as of this writing):
// `setMessages(validMessages)`, called with the REST-fetched history
// role-filtered but otherwise passed through VERBATIM — no same-turn merge
// (that coalescing lives in the WS `replay_message` reducer, tested above,
// and never runs for a REST cold load).
//
// This file's `useQuery` mock (above) returns a static, key-blind
// `{ data: [] }` for every query in the file, including `['messages',
// sessionId]` — so mocking `fetchSessionMessages` could never actually
// reach the real ChatScreen effect in THIS harness (the effect never sees
// query data other than `[]`). Driving `useChatStore.getState().setMessages`
// directly is the more honest route here: it is the EXACT store action the
// effect calls, with the EXACT input shape (an already role-filtered
// ChatMessage[]), so this pins the real "flat entries, no merge" ordering
// semantics of the cold-load path without needing to fight this file's
// existing query mock.
describe('ChatScreen — REST cold-load ordering (F4)', () => {
  it('a 3-entry REST-loaded turn (text A / tool-call-only entry / text B) renders in DOM order A → badge → B', async () => {
    const now = new Date().toISOString()
    act(() => {
      useChatStore.getState().setMessages([
        { id: 'rest-a', role: 'assistant', content: 'Restored answer part A.', timestamp: now, status: 'done' },
        {
          id: 'rest-tool',
          role: 'assistant',
          content: '',
          timestamp: now,
          status: 'done',
          tool_calls: [{ id: 'tc_rest', tool: 'shell', params: { cmd: 'echo hi' }, status: 'success' } as PositionedToolCall],
        },
        { id: 'rest-b', role: 'assistant', content: 'Restored answer part B.', timestamp: now, status: 'done' },
      ])
    })

    const { container, nodes } = await renderAndCollectNodes()
    // #2313 Normal: the shell call groups into a collapsed Step between the
    // two text segments; expand it to see the grouped call.
    expect(nodes).toHaveLength(3)
    expect(nodes[0]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[0].textContent).toContain('Restored answer part A.')
    expect(nodes[1]).toHaveAttribute('aria-expanded', 'false')
    expect(nodes[2]).toHaveAttribute('data-testid', 'historical-markdown')
    expect(nodes[2].textContent).toContain('Restored answer part B.')
    expectBefore(nodes[0], nodes[1])
    expectBefore(nodes[1], nodes[2])
    fireEvent.click(nodes[1])
    expect(container.querySelector('[data-tool="shell"]')).not.toBeNull()
  })
})
