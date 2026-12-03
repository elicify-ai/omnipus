// #1928 sub-defects 1–3 — contract frame types the chat client drops into the
// unknown-frame default branch, and an unknown-frame toast that can never fire.
//
// Oracle (never the reducer under test):
// - cancel_idle is a shipped contract frame type
//   (src/lib/api/generated/asyncapi-types.ts, WsFrameType) whose contract
//   schema contracts/components/schemas/CancelIdleFrame.yaml pins the web
//   client's answer: "Nothing to stop." — #1841, shipped with #1428 step 2.
//   The sentence is asserted in chat.idle-cancel-frame.test.tsx; this file
//   pins that the frame is not treated as unknown.
// - tool_result_projection is equally a contract frame type
//   (ToolResultProjectionFrame.yaml, ADR-066 D5). #1928 allows "handle or
//   deliberately ignore" — the one behaviour both remedies share, and the one
//   the issue names as the defect, is unknown-frame treatment (console.warn +
//   chatUnknownFrameType telemetry). The full D5 rendering update is a
//   separate feature and is deliberately not pinned here.
// - The unknown-frame toast: #1928 sub-defect 3 — "the counter resets on each
//   frame, so the threshold for the toast is never reached". The threshold
//   (5) is read from runtime-state.ts as test input, not as the expectation;
//   the expectation is that UNKNOWN_FRAME_TOAST_THRESHOLD consecutive unknown
//   frames surface a toast instead of only console noise.
// Expected values derive from those sources only. Real: the whole frame slice
// through useChatStore.handleFrame (frame-cases.provider-frames precedent).
// Replaced edge: the telemetry sink only (logDiagnostic is a no-op in test
// mode, so a spy is the only way to observe it — process-edge mock).
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from './store'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { logDiagnostic } from '@/lib/telemetry'
import { UNKNOWN_FRAME_TOAST_THRESHOLD } from './runtime-state'
import type { ServerFrame } from '@/lib/ws'

vi.mock('@/lib/telemetry', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/telemetry')>()
  return { ...actual, logDiagnostic: vi.fn() }
})

const SID = 'session-1928-unhandled'

// Genuinely unknown to both the contract enum and the reducer: the toast is
// the designed surface for frames the UI does not understand at all.
const REALLY_UNKNOWN_TYPE = 'definitely_not_a_frame_type'

function unknownFrame(): ServerFrame {
  return { type: REALLY_UNKNOWN_TYPE, session_id: SID } as unknown as ServerFrame
}

function unknownFrameWarnings(): string[] {
  const calls = vi.mocked(console.warn).mock.calls
  return calls.filter((c) => typeof c[0] === 'string' && c[0].startsWith('[chat] Unknown frame type')).map(String)
}

beforeEach(() => {
  vi.mocked(logDiagnostic).mockClear()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  useSessionStore.setState({ activeSessionId: SID })
  useChatStore.setState({ sessionsById: {}, messages: [], messagesById: {} } as never)
  useUiStore.setState({ toasts: [] } as never)
})

describe('#1928: contract frame types must not reach the unknown-frame branch', () => {
  it('cancel_idle is consumed, not logged as an unknown frame type', () => {
    useChatStore.getState().handleFrame({ type: 'cancel_idle', session_id: SID })

    expect(
      vi.mocked(logDiagnostic).mock.calls.some((c) => c[0] === 'chatUnknownFrameType'),
      'cancel_idle fired chatUnknownFrameType telemetry — the contract ships this frame (#1841)',
    ).toBe(false)
    expect(unknownFrameWarnings(), 'cancel_idle hit the unknown-frame default branch').toEqual([])
  })

  it('tool_result_projection is consumed, not logged as an unknown frame type', () => {
    useChatStore.getState().handleFrame({
      type: 'tool_result_projection',
      session_id: SID,
      tool_call_id: 'call-1928',
      archive_line: 0,
      content_state: 'capped',
    })

    expect(
      vi.mocked(logDiagnostic).mock.calls.some((c) => c[0] === 'chatUnknownFrameType'),
      'tool_result_projection fired chatUnknownFrameType telemetry — ADR-066 D5 ships this frame',
    ).toBe(false)
    expect(unknownFrameWarnings(), 'tool_result_projection hit the unknown-frame default branch').toEqual([])
  })
})

describe('#1928: the unknown-frame toast must be reachable', () => {
  it(`a toast appears after ${UNKNOWN_FRAME_TOAST_THRESHOLD} consecutive unknown frames (threshold never reached today)`, () => {
    const toastsBefore = useUiStore.getState().toasts.length
    for (let i = 0; i < UNKNOWN_FRAME_TOAST_THRESHOLD; i++) {
      useChatStore.getState().handleFrame(unknownFrame())
    }

    const toasts = useUiStore.getState().toasts
    expect(
      toasts.length,
      `no toast after ${UNKNOWN_FRAME_TOAST_THRESHOLD} unknown frames — #1928: the counter resets on every frame, so the threshold is never reached`,
    ).toBeGreaterThan(toastsBefore)
  })

  it('a single unknown frame stays below the threshold and must not toast yet', () => {
    useChatStore.getState().handleFrame(unknownFrame())

    expect(useUiStore.getState().toasts.length, 'a lone unknown frame must not toast').toBe(0)
  })
})
