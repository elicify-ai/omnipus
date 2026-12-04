// notifications-system-lines.contract.test.ts — notifications spec T-48 /
// DS-FRAME, landing-2 system-line and provider-shape half (WP-0), SPA side:
// one positive and one negative fixture per landing-2 schema/field, validated
// by the generated Zod schemas and by the WsFrame discriminated union the SPA
// edge validator (ws.ts) drives. The Go half lives in
// pkg/api/generated/notifications_system_lines_contract_test.go. The centre
// half (landing 1) lives in notifications-centre.contract.test.ts, whose
// header reserves DS-FRAME rows 11 and 17-19 for this file.
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §7.4: ProviderRetryFrame gains REQUIRED text 1…4,096 (the finished cause
//     sentence WITHOUT the retry clause, R2-MAJ-006), optional reason
//     (FailureReason), http_status, provider_says (≤ 2,000 bytes, masked);
//     ProviderFallbackFrame/ProviderFallbackNote gain REQUIRED text / message
//     (byte-identical persisted note) + optional provider_says/failure_class;
//     LLMError gains message_assembled (replaces provider_message, greenfield
//     NO alias), provider_says ≤ 2,000, failure_class enum network|api, and
//     facts.http_status + facts.host ≤ 253; replay carries the same four
//     persisted fields while detail/http_status/request_id stay LIVE-ONLY
//     (§11.4 item 5); WsFrameType gains system_line and loses notification.
//   - §7.5 + the 2026-12-02 Chief Architect landing-2 check: the wire
//     SystemLine carries EXACTLY line_id, line_type, text, min_level,
//     created_at — in_progress, replaces_line_id, action, provider_says and
//     details are added only when a first producer needs them, so today they
//     are NEGATIVE fixtures (the frontend component props keep every field;
//     that is not wire). SystemLineFrame = type + session_id + seq (live) or
//     history_origin (every entry-derived historical copy, "required on every
//     entry-derived historical copy") + line.
//   - §7.5 items 1/4: Message.system_subtype gains system_line and Message
//     gains optional system_line (REST history projection).
//   - §20 DS-FRAME rows 11 (historical copy without history_origin →
//     invalid), 17 (retry without text → invalid), 18 (fallback without text
//     → invalid), 19 (LLMError with the removed provider_message → invalid).
//
// These fixtures pin an ALREADY-LANDED contract (the generated artifacts at
// this tree carry every shape). Failability is proven by CHECK, not here:
// regenerate with the pinned field dropped in a scratch clone and the named
// fixture must fail (e.g. drop required text from ProviderRetryFrame.yaml →
// DS-FRAME 17 validates and this file goes red).

import { describe, it, expect } from 'vitest'
import {
  SystemLine,
  SystemLineFrame,
  ReplayErrorFrame,
  WsFrame,
  WsFrameType,
} from '@/lib/api/generated/ws-schemas'
import { Message, Notification, NotificationCreatedFrame } from '@/lib/api/generated/schemas'

// ── Shared fixture atoms (values from §13.2's N2 lines and §7.5) ───────────

const HISTORY_ORIGIN = {
  // HistoryEntryOrigin.position: exactly hp1_ + 43 chars of [A-Za-z0-9_-]
  // (47 total); the final character is from the canonical base64url set
  // [AEIMQUYcgkosw048] (historyPosition, src/lib/api/history-validation.ts),
  // so this fixture also passes the stricter semantic check, not just Zod.
  position: 'hp1_abcdefghijklmnopqrstuvwxyz0123456789ABCD048',
}

const systemLine = {
  line_id: 'sl-recovered-1',
  line_type: 'resolved',
  text: 'Connection to OpenRouter restored after 2 retries (14 s).',
  min_level: 'verbose',
  created_at: '2026-12-03T09:15:00Z',
} as const

const retryFrame = {
  type: 'provider_retry',
  session_id: 'sess-retry',
  turn_id: 'turn-retry-1',
  provider: 'OpenRouter',
  model: 'deepseek/deepseek-v4.1-flash',
  retry_at: '2026-12-03T09:14:08Z',
  retry_after_seconds: 8,
  sent_at: '2026-12-03T09:14:00Z',
  attempt: 2,
  max_attempts: 5,
  error_code: 'network',
  text: "I can't reach OpenRouter: connection refused.",
} as const

// ── SystemLine content (§7.5, CA trim: 5 wire fields) ──────────────────────

describe('T-48 Zod: SystemLine wire content', () => {
  it('positive: the 5 CA-trimmed fields validate', () => {
    const parsed = SystemLine.safeParse(systemLine)
    expect(parsed.success).toBe(true)
  })

  it('line_type accepts exactly the 5 §7.5 values and rejects an unknown one', () => {
    for (const line_type of ['info', 'warning', 'error', 'resolved', 'needs_you'] as const) {
      expect(SystemLine.safeParse({ ...systemLine, line_type }).success, line_type).toBe(true)
    }
    expect(SystemLine.safeParse({ ...systemLine, line_type: 'fatal' }).success).toBe(false)
  })

  it('min_level accepts normal and verbose and rejects debug — Debug is a UI level, not a line level (§7.5/§12)', () => {
    expect(SystemLine.safeParse({ ...systemLine, min_level: 'normal' }).success).toBe(true)
    expect(SystemLine.safeParse({ ...systemLine, min_level: 'verbose' }).success).toBe(true)
    expect(SystemLine.safeParse({ ...systemLine, min_level: 'debug' }).success).toBe(false)
  })

  it('text is required finished wording: empty rejected, over the shared 1…4,096 sentence cap rejected (cap schema-derived: §7.4 states 1…4,096 for the §7.4 frame texts; the SystemLine text cap comes from the generated schema)', () => {
    expect(SystemLine.safeParse({ ...systemLine, text: '' }).success).toBe(false)
    expect(SystemLine.safeParse({ ...systemLine, text: 'x'.repeat(4097) }).success).toBe(false)
  })

  it('line_id is required non-empty (stable id, §7.5)', () => {
    expect(SystemLine.safeParse({ ...systemLine, line_id: '' }).success).toBe(false)
  })

  // CA landing-2 check (2026-12-02 + 17:55Z addendum): the wire has 5 fields.
  it.each([
    ['in_progress', { in_progress: true }],
    ['replaces_line_id', { replaces_line_id: 'sl-earlier' }],
    ['action', { action: { kind: 'retry_reply', label: 'Retry reply', session_id: 's', turn_id: 't' } }],
    ['provider_says', { provider_says: 'Insufficient balance' }],
    ['details', { details: 'http_status=402' }],
  ])('trimmed wire field %s is a negative fixture (added when a first producer needs it)', (_name, extra) => {
    expect(SystemLine.safeParse({ ...systemLine, ...extra }).success).toBe(false)
  })
})

// ── SystemLineFrame transport (§7.5) ───────────────────────────────────────

describe('T-48 Zod: SystemLineFrame transport', () => {
  it('positive: a live copy carries seq', () => {
    const frame = { type: 'system_line', session_id: 'sess-live', seq: 41, line: systemLine }
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })

  it('positive: an entry-derived historical copy carries history_origin', () => {
    const frame = { type: 'system_line', session_id: 'sess-live', history_origin: HISTORY_ORIGIN, line: systemLine }
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })

  it('DS-FRAME 11: a historical copy without history_origin (and no seq) is invalid', () => {
    const frame = { type: 'system_line', session_id: 'sess-live', line: systemLine }
    expect(WsFrame.safeParse(frame).success).toBe(false)
    // Directly against the frame schema: neither live discriminator present.
    expect(SystemLineFrame.safeParse(frame).success).toBe(false)
    expect(SystemLineFrame.safeParse({ ...frame, history_origin: HISTORY_ORIGIN }).success).toBe(true)
  })

  it('negative: empty session_id and a missing line are invalid', () => {
    expect(WsFrame.safeParse({ type: 'system_line', session_id: '', seq: 1, line: systemLine }).success).toBe(false)
    expect(
      WsFrame.safeParse({ type: 'system_line', session_id: 'sess-live', seq: 1 }).success,
    ).toBe(false)
  })

  it('negative: an over-length session_id is invalid (schema-derived: the 255-character cap comes from the generated schema; the spec does not state it)', () => {
    expect(
      WsFrame.safeParse({ type: 'system_line', session_id: 's'.repeat(256), seq: 1, line: systemLine }).success,
    ).toBe(false)
  })
})

// ── ProviderRetryFrame (§7.4, R2-MAJ-006) ──────────────────────────────────

describe('T-48 Zod: ProviderRetryFrame', () => {
  it('positive: required facts plus the new text/reason/http_status/provider_says', () => {
    const frame = {
      ...retryFrame,
      reason: 'connection_refused',
      http_status: undefined,
      provider_says: 'Insufficient balance',
    }
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })

  it('DS-FRAME 17: a retry frame without text is invalid — the server-owned cause sentence is required', () => {
    const { text, ...withoutText } = retryFrame
    expect(WsFrame.safeParse(withoutText).success).toBe(false)
  })

  it('text is the finished sentence: empty and over 4,096 characters are invalid', () => {
    expect(WsFrame.safeParse({ ...retryFrame, text: '' }).success).toBe(false)
    expect(WsFrame.safeParse({ ...retryFrame, text: 'x'.repeat(4097) }).success).toBe(false)
  })

  it('reason is the closed FailureReason enum (§7.3) — an unknown cause word is invalid', () => {
    expect(WsFrame.safeParse({ ...retryFrame, reason: 'weather' }).success).toBe(false)
    expect(WsFrame.safeParse({ ...retryFrame, reason: 'dns_failure' }).success).toBe(true)
  })

  it('provider_says over 2,000 bytes is invalid (§7.4 cap)', () => {
    expect(WsFrame.safeParse({ ...retryFrame, provider_says: 'x'.repeat(2001) }).success).toBe(false)
    expect(WsFrame.safeParse({ ...retryFrame, provider_says: 'x'.repeat(2000) }).success).toBe(true)
  })

  it('attempt is the upcoming attempt number — a retry frame exists only after a failed attempt (§13.2 N2: attempt 2 of 5; the minimum-2 bound itself is schema-derived)', () => {
    expect(WsFrame.safeParse({ ...retryFrame, attempt: 1 }).success).toBe(false)
    expect(WsFrame.safeParse({ ...retryFrame, attempt: 2 }).success).toBe(true)
  })

  it('http_status is an optional number on the retry frame (§7.4: "optional reason, http_status, provider_says")', () => {
    expect(WsFrame.safeParse({ ...retryFrame, http_status: 503 }).success).toBe(true)
    expect(WsFrame.safeParse({ ...retryFrame, http_status: '503' }).success).toBe(false)
  })
})

// ── ProviderFallbackFrame live / ProviderFallbackNote replay (§7.4) ────────

describe('T-48 Zod: ProviderFallbackFrame and ProviderFallbackNote', () => {
  const fallbackFrame = {
    type: 'provider_fallback',
    session_id: 'sess-fallback',
    turn_id: 'turn-fallback-1',
    answered_model: 'deepseek/deepseek-v4.1-flash',
    unavailable_model: 'openrouter/example-nonexistent',
    unavailable_code: 'model_retired',
    text: 'openrouter/example-nonexistent is not served, so I switched to deepseek/deepseek-v4.1-flash.',
  } as const

  it('positive: the live frame carries the finished note text', () => {
    expect(WsFrame.safeParse(fallbackFrame).success).toBe(true)
  })

  it('DS-FRAME 18: a fallback frame without text is invalid', () => {
    const { text, ...withoutText } = fallbackFrame
    expect(WsFrame.safeParse(withoutText).success).toBe(false)
  })

  it('negative: an unknown unavailable_code is invalid', () => {
    expect(WsFrame.safeParse({ ...fallbackFrame, unavailable_code: 'model_gone' }).success).toBe(false)
  })

  it('provider_says and failure_class are optional on the live fallback frame (§7.4: "optional provider_says/failure_class")', () => {
    expect(WsFrame.safeParse({
      ...fallbackFrame,
      provider_says: 'No route found for openrouter/example-nonexistent',
      failure_class: 'api',
    }).success).toBe(true)
    expect(WsFrame.safeParse({ ...fallbackFrame, failure_class: 'provider' }).success).toBe(false)
  })

  it('positive: the replay note carries the persisted message verbatim with the new replay fields', () => {
    const note = {
      type: 'replay_provider_fallback',
      session_id: 'sess-fallback',
      entry_id: 'entry-fallback-1',
      timestamp: '2026-12-03T09:20:00Z',
      answered_model: 'deepseek/deepseek-v4.1-flash',
      unavailable_model: 'openrouter/example-nonexistent',
      unavailable_code: 'model_retired',
      message: 'openrouter/example-nonexistent is not served, so I switched to deepseek/deepseek-v4.1-flash.',
      provider_says: 'No route found for openrouter/example-nonexistent',
      failure_class: 'api',
      history_origin: HISTORY_ORIGIN,
    }
    expect(WsFrame.safeParse(note).success).toBe(true)
  })

  it('negative: a replay note with an empty message is invalid — the note text is required', () => {
    const note = {
      type: 'replay_provider_fallback',
      session_id: 'sess-fallback',
      entry_id: 'entry-fallback-1',
      timestamp: '2026-12-03T09:20:00Z',
      message: '',
    }
    expect(WsFrame.safeParse(note).success).toBe(false)
  })
})

// ── LLMError and its replay twin (§7.4, §11.4 item 5) ──────────────────────

describe('T-48 Zod: LLMError live and persisted fields', () => {
  const llmError = {
    code: 'provider_error',
    message: 'OpenRouter (api.openrouter.ai) answered with an error: "Insufficient balance". Fix: retry in a moment; if it repeats, switch model.',
    retryable: true,
    message_assembled: true,
    provider_says: 'Insufficient balance',
    failure_class: 'api',
    facts: { provider: 'OpenRouter', model: 'deepseek/deepseek-v4.1-flash', host: 'api.openrouter.ai' },
  } as const

  it('positive: message_assembled, provider_says, failure_class and facts.host validate', () => {
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: llmError } }).success).toBe(true)
  })

  it('DS-FRAME 19: the removed provider_message flag is invalid — greenfield rename, no alias (§7.4)', () => {
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: { ...llmError, provider_message: true } } }).success).toBe(false)
  })

  it('failure_class is the closed network|api enum — a provider word is invalid', () => {
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: { ...llmError, failure_class: 'provider' } } }).success).toBe(false)
  })

  it('facts.host over 253 characters is invalid (§7.4 cap)', () => {
    const longHost = { ...llmError, facts: { ...llmError.facts, host: 'h'.repeat(254) } }
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: longHost } }).success).toBe(false)
  })

  it('provider_says over 2,000 bytes is invalid (§7.4 cap)', () => {
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: { ...llmError, provider_says: 'x'.repeat(2001) } } }).success).toBe(false)
  })

  it('facts.http_status is an optional number (§7.4: "facts.http_status + facts.host ≤ 253")', () => {
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: { ...llmError, facts: { ...llmError.facts, http_status: 402 } } } }).success).toBe(true)
    expect(WsFrame.safeParse({ type: 'error', session_id: 'sess-e', message: 'x', payload: { llm_error: { ...llmError, facts: { ...llmError.facts, http_status: '402' } } } }).success).toBe(false)
  })

  it('the replay error twin carries the four persisted fields', () => {
    const replayPayload = {
      llm_error: {
        code: 'provider_error',
        message: llmError.message,
        retryable: true,
        message_assembled: true,
        provider_says: llmError.provider_says,
        failure_class: 'api',
        facts: { host: 'api.openrouter.ai' },
      },
    }
    expect(ReplayErrorFrame.safeParse({
      type: 'replay_error',
      session_id: 'sess-e',
      entry_id: 'entry-e-1',
      timestamp: '2026-12-03T09:30:00Z',
      kind: 'error',
      message: llmError.message,
      payload: replayPayload,
      history_origin: HISTORY_ORIGIN,
    }).success).toBe(true)
  })

  it('S-55 negative: the live-only detail field never persists — the replay twin rejects it (§11.4 item 5)', () => {
    const replayPayload = {
      llm_error: {
        code: 'provider_error',
        message: llmError.message,
        retryable: true,
        message_assembled: true,
        detail: 'http_status=402 request_id=req-1',
      },
    }
    expect(ReplayErrorFrame.safeParse({
      type: 'replay_error',
      session_id: 'sess-e',
      entry_id: 'entry-e-2',
      timestamp: '2026-12-03T09:30:00Z',
      kind: 'error',
      message: llmError.message,
      payload: replayPayload,
      history_origin: HISTORY_ORIGIN,
    }).success).toBe(false)
  })
})

// ── Message.system_line REST history projection (§7.5 item 4) ──────────────

describe('T-48 Zod: Message.system_subtype gains system_line', () => {
  // §7.5 item 1: the persisted transcript entry is `type: system` with
  // `system_subtype: system_line` and the SystemLine content.
  const baseMessage = {
    id: 'msg-sl-1',
    type: 'system',
    agent_id: 'mia',
    timestamp: '2026-12-03T09:15:00Z',
    history_position: HISTORY_ORIGIN.position,
  }

  it('positive: a persisted system entry carries system_subtype system_line with the SystemLine content', () => {
    const parsed = Message.safeParse({ ...baseMessage, system_subtype: 'system_line', system_line: systemLine })
    expect(parsed.success).toBe(true)
  })

  it('negative: an unknown system_subtype is invalid', () => {
    expect(Message.safeParse({ ...baseMessage, system_subtype: 'carrier_pigeon' }).success).toBe(false)
  })

  it('the persisted provider_says and failure_class ride the REST message projection (§7.4 persisted-field list)', () => {
    expect(Message.safeParse({ ...baseMessage, provider_says: 'Insufficient balance', failure_class: 'api' }).success).toBe(true)
    expect(Message.safeParse({ ...baseMessage, failure_class: 'provider' }).success).toBe(false)
  })
})

// ── WsFrameType (§7.4 last row) ────────────────────────────────────────────

describe('T-48 Zod: WsFrameType gains system_line, loses notification', () => {
  it('system_line is a frame type and parses through the discriminated union', () => {
    expect(WsFrameType.safeParse('system_line').success).toBe(true)
  })

  it('negative: the removed notification type no longer parses (greenfield, no alias)', () => {
    expect(WsFrameType.safeParse('notification').success).toBe(false)
  })

  it('instrument control: the union still accepts a notification frame that IS in the catalogue', () => {
    // Proves the union check above could have accepted a notification frame —
    // its rejection of `notification` is the removal, not a broken union.
    const notification = Notification.safeParse({
      id: 'n-ctl-1',
      type: 'task_failed',
      category: 'tasks_plans',
      severity: 'error',
      title: 'Task failed',
      read: false,
      created_at_ms: 1_760_000_000_000,
      revision: 1,
      target: { screen: 'task', workspace_id: 'ws-1', task_id: 'task-1' },
    })
    expect(notification.success).toBe(true)
    expect(NotificationCreatedFrame.safeParse({ type: 'notification_created', notification: notification.data, popup: false }).success).toBe(true)
    expect(WsFrame.safeParse({ type: 'notification_created', notification: notification.data, popup: false }).success).toBe(true)
  })
})
