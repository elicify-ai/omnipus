// Oracle: #2059 round 9 (silent-failure review F3) -- after a reload, Activity
// still lists a background command, and the Commands pill still shows, the
// same as live. Live, a bash tool result is the bare tool text
// ('{"sessionId":"b732eade","status":"running"}'); a saved history page wraps
// that same text as { text: "<tool text>" }.
//
// The saved rows below are copied verbatim from the validator instance's
// GET /sessions/{id}/messages response (Omnipus chat, 2026-12-04, background
// session b732eade): the request, the launch and both polls (one still
// running, one done). The failed case reuses that captured poll row with the
// status a timed-out command reports: ExecResponse
// {"sessionId","status":"timeout"} (pkg/tools/shell_bg.go::executePoll,
// pkg/tools/session.go::StatusTimeout), saved as { text } by
// pkg/agent/tool_result_transcript.go::projectRecordedResult. No timed-out
// command was captured; that one row's status text is the only constructed
// value.
//
// The reload path is the real one: the page goes through the real history
// loader (loadLatestHistory) into the active session, the real
// useRunningActivity reads it, and the real ActivityBar renders the pill.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as React from 'react'
import { act, render, renderHook, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Message } from '@/lib/api/generated/openapi-types'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useRunningActivity } from '@/hooks/useRunningActivity'
import type { ActivityItem } from '@/hooks/useRunningActivity'
import { ActivityBar } from './ActivityBar'
import { page } from '../../../tests/chat-history-paging/fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, fetchAgents: vi.fn().mockResolvedValue([]) }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn() }
})

const SID = 'main-session-01M8ZJY9AJ9EJCCBS1GXA23W5B+omnipus'
const COMMAND = 'sleep 2; echo done'

const REQUEST = {
  "agent_id": "omnipus",
  "client_message_id": "7fc23f97-ff32-4e8e-aaaa-ae5bce769b39",
  "content": "UAT check, please do exactly this and nothing else: use the bash tool with run_in_background set to true to run the command `sleep 2; echo done`. Then poll that background command with the bash tool (action poll, its sessionId) until it has finished, and tell me its exit code in one sentence.",
  "history_position": "hp1_ggqkAkEFHoPrNIR6kWOKyHqQp4G8wZrZhyQfOCp1V2k",
  "id": "31c5f94e-79ff-45e6-a6c0-a0e7c2ec9818",
  "role": "user",
  "timestamp": "2026-12-04T05:11:56.939035Z",
  "view_membership": "chat"
} as const
const TURN_START = {
  "agent_id": "omnipus",
  "cost": 0.0007761149999999999,
  "history_position": "hp1_0QRC07-sK9S_pX6-PoKfGgQobL942uHzGe-O2MiQTYo",
  "id": "d06cfb32-3fbf-43bb-89b7-73dfe11d009f",
  "model": "deepseek/deepseek-v4.1-flash",
  "role": "assistant",
  "timestamp": "2026-12-04T05:12:01.666869Z",
  "tokens": 35940,
  "turn_id": "omnipus-turn-13",
  "view_membership": "chat"
} as const
const LAUNCH = {
  "agent_id": "omnipus",
  "history_position": "hp1_OV4h4fEKbtBhf71klu2ug0h8KjySmtngHIF7q0bHBC4",
  "id": "call_200565_0",
  "timestamp": "2026-12-04T05:12:02.00077Z",
  "tool_calls": [
    {
      "duration_ms": 365,
      "id": "call_200565_0",
      "parameters": {
        "command": "sleep 2; echo done",
        "run_in_background": true,
        "timeout_seconds": 60
      },
      "result": {
        "text": "{\"sessionId\":\"b732eade\",\"status\":\"running\"}"
      },
      "status": "success",
      "tool": "bash"
    }
  ],
  "turn_id": "omnipus-turn-13",
  "type": "tool_call",
  "view_membership": "chat"
} as const
const SECOND_STEP = {
  "agent_id": "omnipus",
  "cost": 0.000691521,
  "history_position": "hp1_HcuRYl-ragPbh5zEGddfGSZVPTC7i-QqViZoSJtRGgE",
  "id": "aff6f6f4-6662-488d-9815-33b33f4e6c41",
  "model": "deepseek/deepseek-v4.1-flash",
  "role": "assistant",
  "timestamp": "2026-12-04T05:12:04.007149Z",
  "tokens": 36029,
  "turn_id": "omnipus-turn-13",
  "view_membership": "chat"
} as const
const POLL_RUNNING = {
  "agent_id": "omnipus",
  "history_position": "hp1_r5Fd_8KTx0Vt61qRnzLCce9TiW6TL9xhzMTcy53G2Y4",
  "id": "call_194345_0",
  "timestamp": "2026-12-04T05:12:04.232252Z",
  "tool_calls": [
    {
      "duration_ms": 82,
      "id": "call_194345_0",
      "parameters": {
        "action": "poll",
        "session_id": "b732eade"
      },
      "result": {
        "text": "{\"sessionId\":\"b732eade\",\"status\":\"running\"}"
      },
      "status": "success",
      "tool": "bash"
    }
  ],
  "turn_id": "omnipus-turn-13",
  "type": "tool_call",
  "view_membership": "chat"
} as const
const THIRD_STEP = {
  "agent_id": "omnipus",
  "cost": 0.000686703,
  "history_position": "hp1_fPMtEK8HVhBLzdOwyl9zS0a01eBqXLz5BcDpPVh57ZA",
  "id": "8353dc24-8113-4c6a-9e2a-499b12045550",
  "model": "deepseek/deepseek-v4.1-flash",
  "role": "assistant",
  "timestamp": "2026-12-04T05:12:05.47401Z",
  "tokens": 36117,
  "turn_id": "omnipus-turn-13",
  "view_membership": "chat"
} as const
const POLL_DONE = {
  "agent_id": "omnipus",
  "history_position": "hp1_71p5nBBxidq6Ki5Cgsx20bjpO7F4Pu2uLDNrxQILKt4",
  "id": "call_199489_0",
  "timestamp": "2026-12-04T05:12:05.683958Z",
  "tool_calls": [
    {
      "duration_ms": 83,
      "id": "call_199489_0",
      "parameters": {
        "action": "poll",
        "session_id": "b732eade"
      },
      "result": {
        "text": "{\"sessionId\":\"b732eade\",\"status\":\"done\"}"
      },
      "status": "success",
      "tool": "bash"
    }
  ],
  "turn_id": "omnipus-turn-13",
  "type": "tool_call",
  "view_membership": "chat"
} as const

/** The captured running poll, reporting the status a timed-out command reports. */
const POLL_TIMED_OUT = {
  ...POLL_DONE,
  tool_calls: [{ ...POLL_DONE.tool_calls[0], result: { text: '{"sessionId":"b732eade","status":"timeout"}' } }],
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
}

async function reload(rows: readonly unknown[]) {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${encodeURIComponent(SID)}/messages`) throw new Error(`unexpected request ${url.pathname}`)
    return new Response(JSON.stringify(page(rows as unknown as Message[], { sessionId: SID })), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  await act(async () => { await useChatStore.getState().loadLatestHistory(SID) })
  const calls = useChatStore.getState().messages.flatMap((message) => message.tool_calls ?? [])
  expect(calls.find((call) => call.id === LAUNCH.id)?.result, 'instrument: the reload put the saved { text } launch result into the active chat').toEqual(LAUNCH.tool_calls[0].result)
}

function activity() {
  const client = makeClient()
  const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return renderHook(() => useRunningActivity(), { wrapper }).result.current
}

function bashRows(items: readonly ActivityItem[]) {
  return items.flatMap((item) => (item.kind === 'bash' ? [{ key: item.key, command: item.command, status: item.status }] : []))
}

beforeEach(() => {
  act(() => {
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: null } as never)
    useChatStore.setState({ messages: [], toolCalls: {} })
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('#2059 round 9 -- Activity keeps a background command after a reload', () => {
  it('a running command: listed as running, and the Commands pill shows', async () => {
    await reload([REQUEST, TURN_START, LAUNCH, SECOND_STEP, POLL_RUNNING])
    expect(bashRows(activity().running), 'Activity lists the running command, as live').toEqual([{ key: 'b732eade', command: COMMAND, status: 'running' }])
    render(<QueryClientProvider client={makeClient()}><ActivityBar /></QueryClientProvider>)
    expect(screen.getByTestId('activity-pill-commands'), 'the Commands pill shows, as live').toHaveTextContent('1 background command')
  })

  it('a finished command: listed as finished, not running', async () => {
    await reload([REQUEST, TURN_START, LAUNCH, SECOND_STEP, POLL_RUNNING, THIRD_STEP, POLL_DONE])
    const now = activity()
    expect(bashRows(now.running)).toEqual([])
    expect(bashRows(now.recentlyFinished), 'Activity lists the finished command, as live').toEqual([{ key: 'b732eade', command: COMMAND, status: 'success' }])
  })

  it('a timed-out command: listed as failed, and the Commands pill says so', async () => {
    await reload([REQUEST, TURN_START, LAUNCH, SECOND_STEP, POLL_RUNNING, THIRD_STEP, POLL_TIMED_OUT])
    expect(bashRows(activity().recentlyFinished), 'Activity lists the failed command, as live').toEqual([{ key: 'b732eade', command: COMMAND, status: 'error' }])
    render(<QueryClientProvider client={makeClient()}><ActivityBar /></QueryClientProvider>)
    const pill = screen.getByTestId('activity-pill-commands')
    expect(within(pill).getByTestId('activity-pill-commands-label'), 'the Commands pill shows the failure, as live').toHaveTextContent('1 failed')
  })

  it('live control: the same calls with bare result text give the same rows', () => {
    const bare = (row: typeof LAUNCH | typeof POLL_RUNNING | typeof POLL_TIMED_OUT) => {
      const call = row.tool_calls[0]
      return { id: call.id, tool: call.tool, status: call.status, params: call.parameters, result: (call.result as { text: string }).text }
    }
    act(() => {
      useChatStore.setState({ messages: [], toolCalls: { a: bare(LAUNCH), b: bare(POLL_RUNNING) } as never })
    })
    expect(bashRows(activity().running)).toEqual([{ key: 'b732eade', command: COMMAND, status: 'running' }])
    act(() => {
      useChatStore.setState({ messages: [], toolCalls: { a: bare(LAUNCH), b: bare(POLL_RUNNING), c: bare(POLL_TIMED_OUT) } as never })
    })
    expect(bashRows(activity().recentlyFinished)).toEqual([{ key: 'b732eade', command: COMMAND, status: 'error' }])
  })
})

// #2059 round 10 (hands-on VA-11): a command started in the background and
// never polled. Its launch result stays {"status":"running"}; the only finish
// signal is the notice the server sends when the process exits
// (pkg/tools/shell_bg.go::backgroundCompletionResult). Live it streams in as
// that chat text (pkg/gateway/webchat_channel.go::Send); saved, it is a system
// entry with the same content (pkg/agent/async_feedback_transcript.go::
// persistAsyncToolFeedback). The rows below are the validator transcript's
// entries for session bacc0f81 (runtime/validator/.../main-session-...+mia/
// transcript.jsonl lines 1, 3, 5+7, 9, 10) in the history page's shape; the
// history positions are fixture values. The non-zero exit case changes only
// the notice's exit code.
const VA11_SID = 'main-session-01M8ZW6MNADTQJYJMPQVVAWVP9+mia'
const VA11_COMMAND = 'sleep 180; echo VA11-DONE'
/** A well-formed fixture history position (hp1_ plus 43 characters). */
const hp = (n: number) => `hp1_${`va11row${n}`.padEnd(43, '0')}`
const VA11_ROWS = [
  { id: '1b879de7-e43d-4f07-b3a6-80ef9af720a7', role: 'user', content: 'Please start this exact shell command in the background right now, and do not wait for it to finish before you reply: sleep 180; echo VA11-DONE. Use your bash or shell tool with background execution. After you have started it, reply with one short sentence that the command is running. Do not poll it and do not run it in the foreground.', view_membership: 'chat', timestamp: '2026-12-04T06:41:43.138231Z', agent_id: 'mia', history_position: hp(1) },
  { id: '1b42db6f-bb3a-4495-9ad6-d7b434101602', role: 'assistant', view_membership: 'chat', timestamp: '2026-12-04T06:41:46.772158Z', agent_id: 'mia', turn_id: 'mia-turn-1', history_position: hp(2) },
  { id: 'call_7d2f7e8c53fa4a22acaaef53', type: 'tool_call', view_membership: 'chat', timestamp: '2026-12-04T06:41:46.998576Z', agent_id: 'mia', turn_id: 'mia-turn-1', history_position: hp(3),
    tool_calls: [{ id: 'call_7d2f7e8c53fa4a22acaaef53', tool: 'bash', status: 'success', duration_ms: 150,
      parameters: { command: VA11_COMMAND, description: 'Start background sleep command', run_in_background: true },
      result: { text: '{"sessionId":"bacc0f81","status":"running"}' } }] },
  { id: 'ba0afdb0-6e3d-4d8f-a3fb-8cb122b35a29', role: 'assistant', content: "The command is running in the background (session bacc0f81); I won't wait for it or poll it.", view_membership: 'chat', timestamp: '2026-12-04T06:41:48.501324Z', agent_id: 'mia', turn_id: 'mia-turn-1', history_position: hp(4) },
] as const
const VA11_NOTICE = 'Background session bacc0f81 finished (exit code 0).\n\nVA11-DONE\n'
function va11Finish(content: string) {
  return { id: 'async-tool-result-call_7d2f7e8c53fa4a22acaaef53-1796366687191355000', type: 'system', role: 'system', content, view_membership: 'chat', timestamp: '2026-12-04T06:44:47.191355Z', agent_id: 'mia', turn_id: 'mia-turn-1', history_position: hp(5) }
}

async function reloadVa11(rows: readonly unknown[]) {
  act(() => { useSessionStore.setState({ activeSessionId: VA11_SID, activeAgentId: null } as never) })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${encodeURIComponent(VA11_SID)}/messages`) throw new Error(`unexpected request ${url.pathname}`)
    return new Response(JSON.stringify(page(rows as unknown as Message[], { sessionId: VA11_SID })), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  await act(async () => { await useChatStore.getState().loadLatestHistory(VA11_SID) })
}

describe('#2059 round 10 (VA-11) -- a background command that finished without a poll', () => {
  it('instrument: before the finish notice it is running, after a reload', async () => {
    await reloadVa11(VA11_ROWS)
    expect(bashRows(activity().running)).toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'running' }])
  })

  it('after a reload, the finish notice moves it to finished and the Commands pill goes', async () => {
    await reloadVa11([...VA11_ROWS, va11Finish(VA11_NOTICE)])
    expect(useChatStore.getState().messages.some((m) => m.role === 'system' && m.content === VA11_NOTICE), 'instrument: the notice is in the reloaded chat').toBe(true)
    const now = activity()
    expect(bashRows(now.running), 'no longer running').toEqual([])
    expect(bashRows(now.recentlyFinished), 'listed as finished').toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'success' }])
    render(<QueryClientProvider client={makeClient()}><ActivityBar /></QueryClientProvider>)
    expect(screen.queryByTestId('activity-pill-commands'), 'no Commands pill for a finished, successful command').toBeNull()
  })

  it('after a reload, a non-zero exit is listed as failed and the pill says so', async () => {
    await reloadVa11([...VA11_ROWS, va11Finish(VA11_NOTICE.replace('exit code 0', 'exit code 2'))])
    expect(bashRows(activity().recentlyFinished)).toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'error' }])
    render(<QueryClientProvider client={makeClient()}><ActivityBar /></QueryClientProvider>)
    expect(screen.getByTestId('activity-pill-commands-label')).toHaveTextContent('1 failed')
  })

  it('live: the streamed notice moves it to finished too', () => {
    const launch = VA11_ROWS[2].tool_calls[0]
    act(() => {
      useSessionStore.setState({ activeSessionId: VA11_SID, activeAgentId: null } as never)
      useChatStore.setState({
        messages: [
          { id: 'live-reply', role: 'assistant', content: VA11_ROWS[3].content, timestamp: VA11_ROWS[3].timestamp, status: 'done',
            tool_calls: [{ id: launch.id, tool: launch.tool, status: launch.status, params: launch.parameters, result: launch.result.text }] },
          { id: 'live-notice', role: 'assistant', content: VA11_NOTICE, timestamp: '2026-12-04T06:44:47.2Z', status: 'done' },
        ],
        toolCalls: {},
      } as never)
    })
    const now = activity()
    expect(bashRows(now.running)).toEqual([])
    expect(bashRows(now.recentlyFinished)).toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'success' }])
  })

  it('after a reload, a timed-out or canceled notice is listed as failed or stopped', async () => {
    await reloadVa11([...VA11_ROWS, va11Finish('Background session bacc0f81 timed out.\n\n(no output)')])
    expect(bashRows(activity().recentlyFinished)).toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'error' }])
    await reloadVa11([...VA11_ROWS, va11Finish('Background session bacc0f81 was canceled.\n\n(no output)')])
    expect(bashRows(activity().recentlyFinished)).toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'cancelled' }])
  })

  it('a reply that only mentions another session does not finish this one', async () => {
    await reloadVa11([...VA11_ROWS, va11Finish('Background session ffff0000 finished (exit code 0).\n\n')])
    expect(bashRows(activity().running)).toEqual([{ key: 'bacc0f81', command: VA11_COMMAND, status: 'running' }])
  })
})
