// Oracle: #2059 round 8 (VA-01c follow-up) -- after a reload a background
// command's lines sit at the tool call that launched it, the same place as
// live. Live, a tool result is the bare tool text, so placement reads the bash
// session id straight from it and draws "Running in background" and
// "finished" at the launch call. A saved history page wraps that same text as
// { text: "<tool text>" }.
//
// SAVED_TURN is copied verbatim from the validator instance's
// GET /sessions/{id}/messages response (Omnipus chat, 2026-12-04, background
// session b732eade): the user's request and every row of omnipus-turn-13. The
// reload path is the real one: that page goes through the real history loader
// (loadLatestHistory, which folds the turn's tool calls onto its reply), the
// real useDelegationEvents hook derives the lines, and the real placement
// (splitAnchoredDelegationEvents over ChatScreen's placementOf) puts them.
// The live control is the same folded reply with each result as the bare
// text the live frame carried.
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as React from 'react'
import { act, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Message } from '@/lib/api/generated/openapi-types'
import { splitAnchoredDelegationEvents } from '@/lib/delegationEventPlacement'
import type { DelegationEvent } from '@/lib/delegationEvents.types'
import { useDelegationEvents } from '@/hooks/useDelegationEvents'
import { useChatStore } from '@/store/chat'
import type { ChatMessage } from '@/store/chat/types'
import { placementOf } from './ChatScreen'
import { page } from '../../../tests/chat-history-paging/fixtures'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn(), useRouter: () => ({}), Link: () => null }))

const SID = 'main-session-01M8ZJY9AJ9EJCCBS1GXA23W5B+omnipus'
const LAUNCH_CALL = 'call_200565_0'

const SAVED_TURN = [
  {
    "agent_id": "omnipus",
    "client_message_id": "7fc23f97-ff32-4e8e-aaaa-ae5bce769b39",
    "content": "UAT check, please do exactly this and nothing else: use the bash tool with run_in_background set to true to run the command `sleep 2; echo done`. Then poll that background command with the bash tool (action poll, its sessionId) until it has finished, and tell me its exit code in one sentence.",
    "history_position": "hp1_ggqkAkEFHoPrNIR6kWOKyHqQp4G8wZrZhyQfOCp1V2k",
    "id": "31c5f94e-79ff-45e6-a6c0-a0e7c2ec9818",
    "role": "user",
    "timestamp": "2026-12-04T05:11:56.939035Z",
    "view_membership": "chat"
  },
  {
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
  },
  {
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
  },
  {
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
  },
  {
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
  },
  {
    "agent_id": "omnipus",
    "content": "Background session b732eade finished (exit code 0).\n\ndone\n",
    "history_position": "hp1_lhvjczhLJsm7EDAgTKhkWT8Ji6EkziaZaTwt5HD9QL4",
    "id": "async-tool-result-call_200565_0-1796361124381782000",
    "role": "system",
    "timestamp": "2026-12-04T05:12:04.381782Z",
    "turn_id": "omnipus-turn-13",
    "type": "system",
    "view_membership": "chat"
  },
  {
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
  },
  {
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
  },
  {
    "agent_id": "omnipus",
    "cost": 0.000695991,
    "history_position": "hp1_NKcKebUsnB8jDefJBzpEUqXYg_XvxzydGcwKambbeww",
    "id": "c97de6d7-5288-4041-a3f2-85d9bb9ee259",
    "model": "deepseek/deepseek-v4.1-flash",
    "role": "assistant",
    "timestamp": "2026-12-04T05:12:07.007254Z",
    "tokens": 36215,
    "turn_id": "omnipus-turn-13",
    "view_membership": "chat"
  },
  {
    "agent_id": "omnipus",
    "history_position": "hp1_uh2Ji6ozzy_GdP82jMAepV8u2p9PdGHYFJyEUJzHuhg",
    "id": "call_200611_0",
    "timestamp": "2026-12-04T05:12:07.248955Z",
    "tool_calls": [
      {
        "duration_ms": 79,
        "id": "call_200611_0",
        "parameters": {
          "action": "read",
          "session_id": "b732eade"
        },
        "result": {
          "text": "{\"sessionId\":\"b732eade\",\"status\":\"done\",\"output\":\"done\\n\"}"
        },
        "status": "success",
        "tool": "bash"
      }
    ],
    "turn_id": "omnipus-turn-13",
    "type": "tool_call",
    "view_membership": "chat"
  },
  {
    "agent_id": "omnipus",
    "content": "The background command finished with status \"done\" and printed `done`, but the poll/read output did not expose an exit code, so I cannot state one without inventing it.",
    "cost": 0.0008132759999999999,
    "history_position": "hp1_NTG_NPp2COvhxO97nT5PlOvxAGf7hPoub5j4WvNw5us",
    "id": "ce984f4f-6807-41f9-ae64-d0b66f46d811",
    "model": "deepseek/deepseek-v4.1-flash",
    "role": "assistant",
    "timestamp": "2026-12-04T05:12:10.340753Z",
    "tokens": 36569,
    "turn_id": "omnipus-turn-13",
    "turn_reasoning_tokens": 429,
    "view_membership": "chat"
  }
] as const


function savedBashText(result: unknown): string {
  return (result as { text: string }).text
}

async function reloadSavedTurn(): Promise<ChatMessage> {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${encodeURIComponent(SID)}/messages`) throw new Error(`unexpected request ${url.pathname}`)
    return new Response(JSON.stringify(page(SAVED_TURN as unknown as Message[], { sessionId: SID })), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  await act(async () => { await useChatStore.getState().loadLatestHistory(SID) })
  const bucket = useChatStore.getState().sessionsById[SID]
  expect(bucket?.history.historyLoaded, 'instrument: the real loader accepted the saved page').toBe(true)
  const owner = bucket!.messageOrder.map((id) => bucket!.messagesById[id]).find((m) => m?.tool_calls?.some((call) => call.id === LAUNCH_CALL))
  expect(owner, 'instrument: the reload folded the launch call onto a reply').toBeDefined()
  return owner!
}

function deriveLines(): DelegationEvent[] {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [{ id: 'omnipus', name: 'Omnipus' }])
  const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return renderHook(() => useDelegationEvents(SID), { wrapper }).result.current
}

function placed(events: DelegationEvent[], message: ChatMessage) {
  const split = splitAnchoredDelegationEvents(events, message.id, placementOf(message))
  return {
    atLaunchCall: (split.byCall.get(LAUNCH_CALL) ?? []).map((event) => event.kind),
    trailing: split.trailing.map((event) => event.kind),
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('#2059 VA-01c round 8 -- background lines keep their place after a reload', () => {
  it('reload: both lines sit at the launch tool call, as live', async () => {
    const reply = await reloadSavedTurn()
    expect(reply.tool_calls?.find((call) => call.id === LAUNCH_CALL)?.result, 'instrument: the saved { text } envelope reached the folded reply').toEqual({ text: '{"sessionId":"b732eade","status":"running"}' })
    const events = deriveLines()
    expect(events.map((event) => event.kind), 'instrument: the reload derives both background lines').toEqual(['bash_launched', 'bash_finished'])

    const live = { ...reply, tool_calls: reply.tool_calls?.map((call) => ({ ...call, result: savedBashText(call.result) })) } as ChatMessage
    expect(placed(events, live), 'live control: bare results place both lines at the launch call').toEqual({ atLaunchCall: ['bash_launched', 'bash_finished'], trailing: [] })
    expect(placed(events, reply), 'saved { text } results place them at the same call').toEqual({ atLaunchCall: ['bash_launched', 'bash_finished'], trailing: [] })
  })
})
