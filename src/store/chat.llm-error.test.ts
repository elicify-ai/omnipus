/**
 * chat.llm-error.test.ts — ADR-051 store-reducer tests for the typed
 * LLM-error translation path on the live `case 'error'` and the replay
 * `case 'replay_error'` branches.
 *
 * Coverage:
 *  - live 'error' with typed payload renders the translated code→display copy
 *    and stamps errorCode/errorDetail/errorEntryId on the bubble.
 *  - verbose-off frames still render the translated message but omit detail.
 *  - entry-id dedup: a live error then a replay_error with the same id
 *    produces ONE bubble (no duplication on reload).
 *  - legacy 'error' frames (no payload.llm_error) still render frame.message.
 *  - cancel-ack remains; the retired client kickoff-reject case is removed
 *    under FR-047/K9, with its exact title/reason recorded in the ledger.
 */

import { describe, it, expect, beforeEach } from 'vitest'
import { act, createElement } from 'react'
import { render } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MessageItem } from '@/components/chat/MessageItem'
import { useChatStore, getMessages, makeBucketMessages, type ChatMessage } from './chat'
import { useSessionStore } from './session'
import { emptyHistoryFixture } from '../../tests/chat-history-paging/empty-history'
import { useConnectionStore } from './connection'
import { useChatPreferencesStore } from './chatPreferences'
import { codeToDisplay } from '@/lib/llm-error'
import type { ServerFrame } from '@/lib/ws'

/**
 * Live ErrorFrame with an optional `entry_id` (read defensively by
 * readEntryIdFromFrame for live→replay dedup). The canonical AsyncAPI
 * ErrorFrame schema does not include entry_id today, so this helper
 * constructs the frame and casts it to ServerFrame for handleFrame.
 */
function liveErrorFrame(fields: {
  sessionId?: string
  message: string
  entryId?: string
  llmError?: { code: string; message: string; retryable: boolean; detail?: string }
}): ServerFrame {
  return {
    type: 'error',
    ...(fields.sessionId === undefined ? {} : { session_id: fields.sessionId }),
    message: fields.message,
    ...(fields.entryId === undefined ? {} : { entry_id: fields.entryId }),
    ...(fields.llmError === undefined
      ? {}
      : { payload: { llm_error: fields.llmError } }),
  } as unknown as ServerFrame
}

const SID = 'llm-error-test-session'

function resetStores(): void {
  act(() => {
    useChatStore.setState({
      sessionsById: {},
      messages: [],
      isStreaming: false,
      toolCalls: {},
      toolCallOrder: [],
      textAtToolCallStart: {},
      sessionTokens: 0,
      sessionCost: 0,
      isReplaying: false,
      replayCompletedForSession: null,
      rateLimitEvent: null,
      lastUserMessageAt: null,
    })
    useSessionStore.setState({
      activeSessionId: SID,
      activeAgentId: null,
      activeAgentType: null,
    })
    useConnectionStore.setState({
      connection: null,
      isConnected: false,
      connectionError: null,
    })
    // Verbose preference is per-device persisted; ensure deterministic start.
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
  })
}

beforeEach(resetStores)

/** Seed an empty bucket at SID so handleFrame has somewhere to route to. */
function seedEmptyBucket(opts: { isReplaying?: boolean; isStreaming?: boolean } = {}): void {
  act(() => {
    useChatStore.setState({
      sessionsById: {
        [SID]: {
          ...emptyHistoryFixture(),
          ...makeBucketMessages([]),
          toolCalls: {},
          toolCallOrder: [],
          textAtToolCallStart: {},
          isStreaming: opts.isStreaming ?? false,
          isReplaying: opts.isReplaying ?? false,
          replayCompletedForSession: null,
          sessionTokens: 0,
          sessionCost: 0,
          rateLimitEvent: null,
          cancelStage: null,
          lastUserMessageAt: null,
          lastReceivedEventTime: null,
        },
      },
      messages: [],
      toolCalls: {},
      toolCallOrder: [],
      isStreaming: opts.isStreaming ?? false,
      isReplaying: opts.isReplaying ?? false,
    })
  })
}

function bucketMessages(): ChatMessage[] {
  const b = useChatStore.getState().sessionsById[SID]
  return b ? getMessages(b) : []
}

/** The chat's own message row, drawn from the store's message. */
function renderMessageRow(message: ChatMessage) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(createElement(QueryClientProvider, { client }, createElement(MessageItem, { message })))
}

// ---------------------------------------------------------------------------
// LIVE case 'error' — typed payload translation
// ---------------------------------------------------------------------------

describe("ADR-051 live 'error' — typed payload translation", () => {
  it('shows the controller-authored delegated-task limit notice in the default bubble', () => {
    const notice = [
      'This delegated task reached its time limit and was force-cancelled.',
      'Label: build-docs-renderer',
      'Task ID: delegate-12',
      'Session: 8813c467-1b06-4e4f-a5ba-77e33a6340fb',
      'Limit: timeout_seconds (5m0s)',
    ].join('\n')
    seedEmptyBucket()

    act(() => {
      useChatStore.getState().handleFrame(
        liveErrorFrame({
          sessionId: SID,
          message: notice,
          llmError: {
            code: 'delegated_task_limit',
            message: notice,
            retryable: false,
          },
        }),
      )
    })

    const bubble = bucketMessages()[0]
    expect(bubble.content).toBe(notice)
    expect(bubble.errorCode).toBe('delegated_task_limit')
    expect(bubble.errorDetail).toBeUndefined()
  })

  it('renders the translated code→display copy (NOT the raw wire message) on a fresh error bubble', () => {
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'raw provider internals: TCP RST on 10.0.0.1',
        payload: {
          llm_error: {
            code: 'network',
            message: 'raw provider internals: TCP RST on 10.0.0.1',
            retryable: true,
          },
        },
      })
    })

    const msgs = bucketMessages()
    expect(msgs).toHaveLength(1)
    const errBubble = msgs[0]
    expect(errBubble.role).toBe('assistant')
    expect(errBubble.status).toBe('error')
    // Visible content is the translated copy — NOT the raw wire message.
    expect(errBubble.content).toBe(codeToDisplay.network)
    // Typed fields are stamped for the disclosure.
    expect(errBubble.errorCode).toBe('network')
    // No entry_id on this frame.
    expect(errBubble.errorEntryId).toBeUndefined()
    // No detail on the wire payload → no detail on the bubble.
    expect(errBubble.errorDetail).toBeUndefined()
  })

  it('stamps errorDetail when verbose is on AND payload carries detail', () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'm',
        payload: {
          llm_error: {
            code: 'provider_rejected',
            message: 'm',
            retryable: false,
            detail: 'provider returned 400: bad_request',
          },
        },
      })
    })

    const m = bucketMessages()[0]
    expect(m.errorCode).toBe('provider_rejected')
    expect(m.errorDetail).toBe('provider returned 400: bad_request')
  })

  it('keeps errorDetail at Normal and does not draw it (FR-040, FR-041)', () => {
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'm',
        payload: {
          llm_error: {
            code: 'provider_rejected',
            message: 'm',
            retryable: false,
            detail: 'should not be surfaced',
          },
        },
      })
    })

    const m = bucketMessages()[0]
    expect(m.errorCode).toBe('provider_rejected')
    expect(m.errorDetail).toBe('should not be surfaced')

    // Not drawn at Normal (FR-041). At Verbose the same row draws it, so the
    // absence above is not a blind check.
    const row = renderMessageRow(m)
    expect(row.queryByTestId('error-detail-disclosure')).toBeNull()
    expect(row.container.textContent).not.toContain('should not be surfaced')
    act(() => {
      useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    })
    expect(row.getByTestId('error-detail-disclosure').textContent).toContain('should not be surfaced')
  })

  it('stamps errorEntryId when the frame carries entry_id', () => {
    seedEmptyBucket()
    act(() => {
      // entry_id is read via safe cast — not in the live ErrorFrame contract
      // today, but the readEntryIdFromFrame accessor tolerates its presence
      // defensively (forward-compat for when the backend stamps it on the
      // live path too). The liveErrorFrame helper casts the untyped field.
      useChatStore.getState().handleFrame(
        liveErrorFrame({
          sessionId: SID,
          message: 'm',
          entryId: 'entry-42',
          llmError: { code: 'unknown', message: 'm', retryable: false },
        }),
      )
    })
    expect(bucketMessages()[0].errorEntryId).toBe('entry-42')
  })
})

// ---------------------------------------------------------------------------
// LIVE case 'error' — legacy frame fallback
// ---------------------------------------------------------------------------

describe("ADR-051 live 'error' — legacy frame (no typed payload) fallback", () => {
  it('renders frame.message verbatim when payload.llm_error is absent', () => {
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'legacy error string',
      })
    })

    const m = bucketMessages()[0]
    expect(m.content).toBe('legacy error string')
    expect(m.errorCode).toBeUndefined()
    expect(m.errorDetail).toBeUndefined()
    expect(m.errorEntryId).toBeUndefined()
  })

  // D5 sanitization remains pinned exactly. U5 supersedes only the old
  // banner sink: a tagged failure is local, even before a reply exists.
  it('D5/U5: sanitizes internal jargon in a fresh bubble without a global connection banner', () => {
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'browser_control: attach before requesting control',
      })
    })

    const m = bucketMessages()[0]
    expect(m.content).toBe('Something went wrong — please try again.')
    expect(m.content).not.toContain('browser_control')
    expect(useConnectionStore.getState().connectionError).toBeNull()
    expect(bucketMessages().filter((message) => message.status === 'error').map((message) => message.content)).toStrictEqual(['Something went wrong — please try again.'])
  })

  // Negative control: a legacy message that is NOT jargon-shaped (no
  // "<component>: " prefix) must still pass through unchanged in the chat.
  // This proves the D5 filter is targeted, not a blanket generic error.
  it('D5/U5: passes a non-jargon legacy error unchanged in its chat, never globally', () => {
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'session not found',
      })
    })

    const m = bucketMessages()[0]
    expect(m.content).toBe('session not found')
    expect(useConnectionStore.getState().connectionError).toBeNull()
    expect(bucketMessages().filter((message) => message.status === 'error').map((message) => message.content)).toStrictEqual(['session not found'])
  })
})

// ---------------------------------------------------------------------------
// REPLAY case 'replay_error' — mirrors the live path
// ---------------------------------------------------------------------------

describe("ADR-051 'replay_error' — typed payload translation + coalesce", () => {
  it('replays the controller-authored delegated-task limit notice with its identifiers', () => {
    const notice = [
      'This delegated task reached max_tool_iterations without a final response.',
      'Label: build-docs-renderer',
      'Task ID: delegate-13',
      'Session: 6813c467-1b06-4e4f-a5ba-77e33a6340fc',
      'Limit: max_tool_iterations (1)',
    ].join('\n')
    seedEmptyBucket({ isReplaying: true })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_error',
        session_id: SID,
        entry_id: 'entry-delegated-limit',
        timestamp: '2026-01-01T00:00:00Z',
        kind: 'error',
        message: notice,
        payload: {
          llm_error: {
            code: 'delegated_task_limit',
            message: notice,
            retryable: false,
          },
        },
      } as unknown as ServerFrame)
    })

    const bubble = bucketMessages()[0]
    expect(bubble.content).toBe(notice)
    expect(bubble.errorCode).toBe('delegated_task_limit')
    expect(bubble.errorEntryId).toBe('entry-delegated-limit')
  })

  it('pushes a fresh error bubble with the translated copy when no trailing assistant bubble exists', () => {
    seedEmptyBucket({ isReplaying: true })
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_error',
        session_id: SID,
        entry_id: 'entry-r1',
        timestamp: '2026-01-01T00:00:00Z',
        kind: 'error',
        message: 'legacy wire msg',
        payload: { llm_error: { code: 'rate_limited', message: 'm', retryable: true } },
      })
    })

    const msgs = bucketMessages()
    expect(msgs).toHaveLength(1)
    expect(msgs[0].status).toBe('error')
    expect(msgs[0].content).toBe(codeToDisplay.rate_limited)
    expect(msgs[0].errorCode).toBe('rate_limited')
    expect(msgs[0].errorEntryId).toBe('entry-r1')
    // Replay path strips detail — never present.
    expect(msgs[0].errorDetail).toBeUndefined()
  })

  it('coalesces into a trailing streaming assistant bubble instead of pushing a fresh one', () => {
    // Seed an EMPTY streaming assistant bubble (a placeholder that never got
    // tokens before the error fired — same-turn unit).
    const placeholder: ChatMessage = {
      id: 'ph1',
      role: 'assistant',
      content: '',
      timestamp: '2026-01-01T00:00:00Z',
      status: 'streaming',
      isStreaming: true,
    }
    act(() => {
      const bucket = {
        ...emptyHistoryFixture(),
        ...makeBucketMessages([placeholder]),
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
        isStreaming: true,
        isReplaying: true,
        replayCompletedForSession: null,
        sessionTokens: 0,
        sessionCost: 0,
        rateLimitEvent: null,
        cancelStage: null,
        lastUserMessageAt: null,
        lastReceivedEventTime: null,
      }
      useChatStore.setState({
        sessionsById: { [SID]: bucket },
        messages: getMessages(bucket),
        isStreaming: true,
        isReplaying: true,
      })
    })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_error',
        session_id: SID,
        entry_id: 'entry-r2',
        timestamp: '2026-01-01T00:00:01Z',
        kind: 'error',
        message: 'm',
        payload: { llm_error: { code: 'context_too_long', message: 'm', retryable: false } },
      })
    })

    // Coalesced — same placeholder bubble, NOT a new one.
    const msgs = bucketMessages()
    expect(msgs).toHaveLength(1)
    expect(msgs[0].id).toBe('ph1')
    expect(msgs[0].status).toBe('error')
    expect(msgs[0].isStreaming).toBe(false)
    // The placeholder had empty content → translated copy is used.
    expect(msgs[0].content).toBe(codeToDisplay.context_too_long)
    expect(msgs[0].errorCode).toBe('context_too_long')
    expect(msgs[0].errorEntryId).toBe('entry-r2')
  })

  it('falls back to frame.message for legacy replay_error frames without typed payload', () => {
    seedEmptyBucket({ isReplaying: true })
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_error',
        session_id: SID,
        entry_id: 'entry-r3',
        timestamp: '2026-01-01T00:00:00Z',
        kind: 'error',
        message: 'legacy replay text',
      })
    })

    const m = bucketMessages()[0]
    expect(m.content).toBe('legacy replay text')
    expect(m.errorCode).toBeUndefined()
  })
})

// ---------------------------------------------------------------------------
// live → replay dedup by entry_id
// ---------------------------------------------------------------------------

describe('ADR-051 — live→replay entry_id dedup', () => {
  it('a live error then a replay_error with the SAME entry_id yields ONE bubble', () => {
    seedEmptyBucket()
    // 1. Live error arrives, stamps entry id 'dup-1'.
    act(() => {
      useChatStore.getState().handleFrame(
        liveErrorFrame({
          sessionId: SID,
          message: 'live m',
          entryId: 'dup-1',
          llmError: { code: 'network', message: 'live m', retryable: true },
        }),
      )
    })
    expect(bucketMessages()).toHaveLength(1)

    // 2. User reloads; the same error replays with the same entry_id.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_error',
        session_id: SID,
        entry_id: 'dup-1',
        timestamp: '2026-01-01T00:00:00Z',
        kind: 'error',
        message: 'replay m',
        payload: { llm_error: { code: 'network', message: 'replay m', retryable: true } },
      })
    })

    // Still exactly one bubble — the replay was deduped.
    const msgs = bucketMessages()
    expect(msgs).toHaveLength(1)
    // Original live content is preserved (dedup = no-op, no overwrite).
    expect(msgs[0].content).toBe(codeToDisplay.network)
    expect(msgs[0].errorEntryId).toBe('dup-1')
  })

  it('two live errors with DIFFERENT entry_ids both render (dedup is per-entry-id, not a global cap)', () => {
    seedEmptyBucket()
    for (const id of ['e-A', 'e-B']) {
      act(() => {
        useChatStore.getState().handleFrame(
          liveErrorFrame({
            sessionId: SID,
            message: 'm',
            entryId: id,
            llmError: { code: 'unknown', message: 'm', retryable: false },
          }),
        )
      })
    }
    expect(bucketMessages()).toHaveLength(2)
  })
})

// ---------------------------------------------------------------------------
// Regression guard — ordinary cancel ack remains; client kickoff is retired
// ---------------------------------------------------------------------------

describe("ADR-051 — cancel-ack sub-path unchanged", () => {
  // The legacy client kickoff-reject case is retired under FR-047/K9:
  // that synthetic sender/slot/cleanup branch no longer exists. All ordinary
  // typed, legacy, replay, dedup and cancel-ack cases/assertions remain.

  it('a cancel-ack error (message matches /turn.cancel/i) still resolves to interrupted status, not error', () => {
    seedEmptyBucket()
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'error',
        session_id: SID,
        message: 'turn.cancel: user requested stop',
      })
    })

    const m = bucketMessages()[0]
    // Cancel-ack → interrupted (NOT error), empty content.
    expect(m.status).toBe('interrupted')
    expect(m.content).toBe('')
    expect(m.errorCode).toBeUndefined()
  })
})

// ---------------------------------------------------------------------------
// Issue #1968 T27 (FR-3, S8): `model_list_unavailable` ends a PDF turn when
// no model list is loaded. Its bubble must show notice C1 live AND after a
// reload (replay). Oracle: the #1968 C1 notice in the contract's current
// wording (#1604, contracts/asyncapi.yaml model_list_unavailable), checked by
// its fixed fragments, never read off the generated catalogue.
// ---------------------------------------------------------------------------

describe('issue #1968 T27 — model_list_unavailable bubble shows C1 live and on replay', () => {
  const C1_FRAGMENTS = [
    'PDF not sent: the model list is not loaded',
    'reads PDFs',
    'Restart the server',
    'check the "catalog" error in the log',
  ]
  const RAW = 'catalog: no document loaded for model fx/doc-reader-9'

  function expectC1Bubble(bubble: ChatMessage | undefined): void {
    expect(bubble).toBeDefined()
    expect(bubble!.status).toBe('error')
    expect(bubble!.errorCode).toBe('model_list_unavailable')
    for (const fragment of C1_FRAGMENTS) {
      expect(bubble!.content, `C1 fragment "${fragment}" must be visible`).toContain(fragment)
    }
    // Never the raw wire text, never the unknown-code fallback.
    expect(bubble!.content).not.toContain(RAW)
    expect(bubble!.content).not.toBe(codeToDisplay.unknown)
  }

  it('live error frame renders C1', () => {
    seedEmptyBucket({ isStreaming: true })
    act(() => {
      useChatStore.getState().handleFrame(
        liveErrorFrame({
          sessionId: SID,
          message: RAW,
          entryId: 'entry-c1',
          llmError: { code: 'model_list_unavailable', message: RAW, retryable: false },
        }),
      )
    })
    const msgs = bucketMessages()
    expect(msgs).toHaveLength(1)
    expectC1Bubble(msgs[0])
  })

  it('replay_error frame renders C1 after reload', () => {
    seedEmptyBucket({ isReplaying: true })
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'replay_error',
        session_id: SID,
        entry_id: 'entry-c1',
        timestamp: '2026-11-22T00:00:00Z',
        kind: 'error',
        message: RAW,
        payload: { llm_error: { code: 'model_list_unavailable', message: RAW, retryable: false } },
      } as unknown as ServerFrame)
    })
    const msgs = bucketMessages()
    expect(msgs).toHaveLength(1)
    expectC1Bubble(msgs[0])
    expect(msgs[0].errorEntryId).toBe('entry-c1')
  })
})
