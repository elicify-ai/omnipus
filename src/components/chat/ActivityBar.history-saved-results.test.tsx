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
import { act, fireEvent, render, renderHook, screen, within } from '@testing-library/react'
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

/**
 * The same captured poll, reporting the status a command stopped by a Stop
 * cascade reports: pkg/tools/session.go::StatusCanceled ("canceled"), read by
 * pkg/tools/shell_bg.go::executePoll. Constructed like POLL_TIMED_OUT.
 */
const POLL_CANCELED = {
  ...POLL_DONE,
  tool_calls: [{ ...POLL_DONE.tool_calls[0], result: { text: '{"sessionId":"b732eade","status":"canceled"}' } }],
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
}

async function reload(rows: readonly unknown[], expectedLaunchResult: unknown = LAUNCH.tool_calls[0].result) {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${encodeURIComponent(SID)}/messages`) throw new Error(`unexpected request ${url.pathname}`)
    return new Response(JSON.stringify(page(rows as unknown as Message[], { sessionId: SID })), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  await act(async () => { await useChatStore.getState().loadLatestHistory(SID) })
  const calls = useChatStore.getState().messages.flatMap((message) => message.tool_calls ?? [])
  expect(calls.find((call) => call.id === LAUNCH.id)?.result, 'instrument: the reload put the saved { text } launch result into the active chat').toEqual(expectedLaunchResult)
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

  it('a canceled command: listed as stopped, not failed (round 10)', async () => {
    await reload([REQUEST, TURN_START, LAUNCH, SECOND_STEP, POLL_RUNNING, THIRD_STEP, POLL_CANCELED])
    expect(bashRows(activity().recentlyFinished), 'a Stop is on purpose, like a kill').toEqual([{ key: 'b732eade', command: COMMAND, status: 'cancelled' }])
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

// P6 F-c: this fixture is constructed from the saved launch above, with
// D4 T4's real-start field. Its expected age comes only from DECISION-fc.md:
// browser time T minus server start (T−300 seconds) is five minutes.
describe('ActivityBar — F-c elapsed time after saved-history reload', () => {
  beforeEach(() => {
    // Freeze the clock, but leave dialog/focus scheduling real. No timer
    // advance should be needed for the elapsed time to be right on arrival.
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-05T12:00:00.000Z'))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows five minutes immediately after reloading a saved running launch, not a zero restart', async () => {
    const elapsedSeconds = 5 * 60 // D4 T4: 300 seconds, not the containing message's timestamp.
    const command = 'sleep 600'
    const savedLaunch = {
      ...LAUNCH,
      tool_calls: [{
        ...LAUNCH.tool_calls[0],
        parameters: { ...LAUNCH.tool_calls[0].parameters, command },
        result: { text: JSON.stringify({ sessionId: 'b732eade', startedAt: Date.now() / 1000 - elapsedSeconds, status: 'running' }) },
      }],
    }
    await reload([REQUEST, TURN_START, savedLaunch], savedLaunch.tool_calls[0].result)
    const client = makeClient()
    const view = render(<QueryClientProvider client={client}><ActivityBar /></QueryClientProvider>)
    try {
      const pill = screen.getByTestId('activity-pill-commands')
      expect(pill).toHaveTextContent('1 background command')
      fireEvent.click(pill)
      const row = screen.getByTestId('activity-row')
      expect(row).toHaveAttribute('data-status', 'running')
      expect(within(row).getByText(command)).toBeInTheDocument()

      // Read the actual rendered duration, not hook data or a mocked
      // ActivityPanel. Convert the visible unit arithmetically so the
      // expected value does not come from the duration formatter's code.
      const label = within(row).getByText(/^\d+(?:\.\d+)?(?:ms|s)$/).textContent!
      const displayedSeconds = label.endsWith('ms') ? Number(label.slice(0, -2)) / 1000 : Number(label.slice(0, -1))
      expect(displayedSeconds, `D4 T4: saved startedAt must show five minutes on arrival; rendered ${label}`).toBe(elapsedSeconds)
    } finally {
      view.unmount()
      client.clear()
    }
  })
})

