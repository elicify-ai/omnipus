/**
 * llm-error.test.ts — ADR-051 unit tests for the SPA-side LLM error
 * translation module.
 *
 * Covers: code→display map completeness, getLLMErrorDisplay verbose gating,
 * unknown-code fallback, and the safe optional frame readers.
 */

import { describe, it, expect } from 'vitest'
import {
  llmErrorAttributionValues,
  llmErrorCodes,
  llmErrorProviderMessages,
} from './api/generated/llm-error-messages'
import {
  codeToAttribution,
  codeToDisplay,
  codeToMessage,
  getLLMErrorDisplay,
  readEntryIdFromFrame,
  readLLMErrorFromFrame,
  readLLMErrorFromReplayFrame,
  sanitizeLegacyErrorMessage,
  type LLMError,
  type LLMErrorCode,
} from './llm-error'

// Every code on the wire, listed explicitly so adding one is a conscious
// test-side decision rather than something the suite absorbs silently.
//
// This literal used to name 7 of the then-9 codes and nothing noticed — the
// per-code loops below simply skipped `tool_args` and `schema` forever. The
// equality assertion immediately after is the fix: the list can go stale, but
// it can no longer go stale QUIETLY.
const ALL_CODES: LLMErrorCode[] = [
  'media_unsupported',
  // Issues #1435/#1483: a provider image-SIZE rejection, never relabelled media_unsupported.
  'media_too_large',
  'provider_rejected',
  'request_too_large',
  'provider_auth_failed',
  'rate_limited',
  // provider-messages spec (C-5/C-6, D2): the billing verdict and the
  // retirement verdict join the enum — contract wave landed the codes.
  'quota_billing',
  'network',
  // Founder decision 2026-09-14: a streaming call aborted for total silence.
  'provider_stalled',
  // Issue #1664 B8/B10 (founder Q3 A, 2026-11-07): a clean empty stream is a
  // typed failure, not a success; this is its used-up-turn verdict.
  'provider_empty_reply',
  'content_policy',
  'context_too_long',
  'tool_args',
  // ADR-087 D5: a truncated tool call, distinct from a genuinely malformed one.
  'tool_call_truncated',
  'schema',
  'agent_not_configured',
  'workspace_unavailable',
  'model_unavailable',
  // provider-messages spec (C-24/MR-1..MR-3, D2): retirement verdict.
  'model_retired',
  // ADR-066 / ADR-067 / ADR-068 (A-CONTRACT commit):
  'needs_provider',
  'model_unassigned',
  'turn_canceled',
  'turn_timed_out',
  // Issue #1306: the Judge's own check time limit, distinct from a provider timeout.
  'judge_time_limit',
  // PR #1311 R2-3: saving/delivering a conclusion failed; this ends no turn.
  'judge_conclusion_failed',
  'delegated_task_limit',
  'context_window_unknown',
  // Issue #1340: distinguish bad models, rejected requests, and unavailable routes.
  'bad_model',
  'provider_request_rejected',
  'model_route_unavailable',
  // #1857 (R3 / design-note C2): the 13 codes the backend round added. Listed
  // explicitly so the bijection assertion above and every per-code loop below
  // (copy rules, attribution, display copy) cover them.
  'external_cli_invalid_args',
  'external_cli_model_unavailable',
  'external_cli_needs_signin',
  'external_cli_failed',
  'external_cli_turn_limit',
  'external_cli_upstream_refused',
  'provider_error',
  'agent_request_limit',
  'tool_assembly_duplicate',
  'transcript_save_failed',
  'goal_state_unavailable',
  'external_cli_not_found',
  'external_cli_invalid_config',
  // R4 D3 / W14: a lost external conversation is a distinct refusal.
  'delegation_not_resumable',
  'unknown',
]

describe('llm-error — codeToDisplay map', () => {
  it('ALL_CODES covers exactly the generated contract enum (no silent under-testing)', () => {
    expect([...ALL_CODES].sort()).toEqual([...llmErrorCodes].sort())
  })

  it('has an entry for every backend code (no missing translations)', () => {
    for (const code of ALL_CODES) {
      expect(codeToDisplay[code], `code "${code}" must have display copy`).toBeTypeOf('string')
      expect(codeToDisplay[code].trim().length, `code "${code}" copy must be non-empty`).toBeGreaterThan(0)
    }
  })

  it('has a valid attribution for every backend code', () => {
    for (const code of ALL_CODES) {
      expect(
        llmErrorAttributionValues as readonly string[],
        `code "${code}" must carry an attribution from the contract vocabulary`,
      ).toContain(codeToAttribution[code])
    }
  })

  it('codeToMessage returns the matching copy for a known code', () => {
    expect(codeToMessage('rate_limited')).toBe(codeToDisplay.rate_limited)
    expect(codeToMessage('content_policy')).toBe(codeToDisplay.content_policy)
  })

  it('codeToMessage falls back to the "unknown" copy for an unrecognized code', () => {
    // Forward-compat: a newer backend emits a code this SPA build doesn't know.
    expect(codeToMessage('something_new_in_v2')).toBe(codeToDisplay.unknown)
  })

  it('codeToMessage falls back to "unknown" for undefined/null', () => {
    expect(codeToMessage(undefined)).toBe(codeToDisplay.unknown)
    // Null is passed defensively — some downstream callers treat absent as null.
    expect(codeToMessage(null as unknown as undefined)).toBe(codeToDisplay.unknown)
  })

  // The blanket "From the model:" prefix is DELETED. It blamed the model for
  // every failure — including the ones Omnipus causes (an oversized request we
  // built) and the ones an operator fixes in Settings (a bad API key).
  // Attribution now lives in each sentence, plus a machine-readable tag.
  it('no copy carries the retired "From the model:" blanket prefix', () => {
    for (const code of ALL_CODES) {
      expect(
        codeToDisplay[code].includes('From the model:'),
        `code "${code}" must not reintroduce the retired blanket prefix; got: ${codeToDisplay[code]}`,
      ).toBe(false)
    }
  })

  // ── The class-killer ───────────────────────────────────────────────────────
  //
  // When the fault is OURS (`product`) or the operator's SETTINGS (`config`),
  // the copy must not push the user at remedies that cannot possibly work.
  // Telling someone to switch models because we built a malformed request, or
  // to rephrase their perfectly fine sentence because an API key is wrong,
  // sends them off to burn time on the wrong thing — and hides the real defect
  // behind user error. Each ban below is a sentence that was in the shipped
  // copy before this change.
  const OURS: LLMErrorCode[] = ALL_CODES.filter(
    (code) => codeToAttribution[code] === 'product' || codeToAttribution[code] === 'config',
  )

  it('has at least one product-attributed and one config-attributed code (guard is not vacuous)', () => {
    expect(ALL_CODES.some((c) => codeToAttribution[c] === 'product')).toBe(true)
    expect(ALL_CODES.some((c) => codeToAttribution[c] === 'config')).toBe(true)
  })

  it('never tells the user to switch models when the fault is ours or the operator’s', () => {
    // Unqualified model-shopping only. "switch to a model with a larger limit"
    // is fine: it names the property that would actually help.
    const banned = ['switch models', 'switch model.', 'different model', 'another model', 'pick a model']
    for (const code of OURS) {
      const copy = codeToDisplay[code].toLowerCase()
      for (const phrase of banned) {
        expect(
          copy.includes(phrase),
          `code "${code}" is attributed "${codeToAttribution[code]}" but tells the user to shop for a model ("${phrase}"); got: ${codeToDisplay[code]}`,
        ).toBe(false)
      }
    }
  })

  it('never asks the user to rephrase when the fault is ours or the operator’s', () => {
    for (const code of OURS) {
      const copy = codeToDisplay[code].toLowerCase()
      for (const phrase of ['rephras', 'reword', 'try asking differently']) {
        expect(
          copy.includes(phrase),
          `code "${code}" is attributed "${codeToAttribution[code]}" but blames the user's wording ("${phrase}"); got: ${codeToDisplay[code]}`,
        ).toBe(false)
      }
    }
  })

  it('never tells the user to retry a config fault (retrying cannot fix a setting)', () => {
    // `product` may legitimately suggest a retry — a request we built badly can
    // come out right the second time. A `config` fault cannot: the same wrong
    // API key, the same missing workspace membership, the same failure.
    for (const code of ALL_CODES.filter((c) => codeToAttribution[c] === 'config')) {
      const copy = codeToDisplay[code].toLowerCase()
      for (const phrase of ['retry', 'try again']) {
        expect(
          copy.includes(phrase),
          `code "${code}" is a config fault but tells the user to ${phrase}; got: ${codeToDisplay[code]}`,
        ).toBe(false)
      }
    }
  })

  it('never tells the user to contact support (Omnipus is self-hosted; there is no support desk)', () => {
    const banned = [
      'contact support',
      'contact us',
      'customer support',
      'support team',
      'our support',
      'reach out',
      'get in touch',
      'file a ticket',
      'open a ticket',
      'help desk',
      'helpdesk',
    ]
    for (const code of ALL_CODES) {
      const copy = codeToDisplay[code].toLowerCase()
      for (const phrase of banned) {
        expect(
          copy.includes(phrase),
          `code "${code}" points the user at a support desk that does not exist ("${phrase}"); got: ${codeToDisplay[code]}`,
        ).toBe(false)
      }
    }
  })

  it('attributes the three split codes to their real fault owners', () => {
    // The single `provider_rejected` bucket used to swallow all three.
    expect(codeToAttribution.request_too_large).toBe('product')
    expect(codeToAttribution.provider_auth_failed).toBe('config')
    expect(codeToAttribution.agent_not_configured).toBe('config')
    // …and each says where to go.
    expect(codeToDisplay.provider_auth_failed.toLowerCase()).toContain('settings')
    expect(codeToDisplay.agent_not_configured.toLowerCase()).toContain('workspace')
  })

  it('ambiguous codes (network) name where to look instead of assigning blame', () => {
    expect(codeToAttribution.network).toBe('ambiguous')
    // LLMError.yaml:142 — "I couldn't reach the model provider. Fix: check
    // your network or proxy." (CA ruling 4 Dec 20:31Z, PM 1578508819452006472).
    expect(codeToDisplay.network.toLowerCase()).toContain('network or proxy')
    // §13.2 N2 rule: the fix names what to check, never claims the internet
    // is down (CA ruling 4 Dec 20:31Z).
    expect(codeToDisplay.network.toLowerCase()).not.toContain('internet')
  })
})

describe('llm-error — getLLMErrorDisplay verbose gating', () => {
  it('always returns the code→display message regardless of verbose setting', () => {
    const le = { code: 'network' as const, message: 'raw wire msg', retryable: true, detail: 'detail text' }
    expect(getLLMErrorDisplay(le, false).message).toBe(codeToDisplay.network)
    expect(getLLMErrorDisplay(le, true).message).toBe(codeToDisplay.network)
  })

  it('omits detail when verbose is false, even if detail is non-empty', () => {
    const le = { code: 'provider_rejected', message: 'm', retryable: false, detail: 'sensitive internals' }
    const out = getLLMErrorDisplay(le, false)
    expect(out.detail).toBeUndefined()
  })

  it('omits detail when verbose is true but detail is empty/whitespace', () => {
    const empty = { code: 'rate_limited', message: 'm', retryable: true, detail: '' }
    const ws = { code: 'rate_limited', message: 'm', retryable: true, detail: '   ' }
    expect(getLLMErrorDisplay(empty, true).detail).toBeUndefined()
    // Whitespace-only detail is treated as absent (mirrors the renderer's trim guard).
    expect(getLLMErrorDisplay(ws, true).detail).toBeUndefined()
  })

  it('includes detail only when verbose is true AND detail is non-empty', () => {
    const le = { code: 'context_too_long', message: 'm', retryable: false, detail: 'token count: 999999' }
    const out = getLLMErrorDisplay(le, true)
    expect(out.detail).toBe('token count: 999999')
  })

  it('omits detail when the input has no detail field at all (replay payload shape)', () => {
    // LLMErrorReplay has no detail. Passing that shape must not crash and
    // must yield detail===undefined regardless of verbose.
    const replay = { code: 'unknown', message: 'm', retryable: false }
    expect(getLLMErrorDisplay(replay, true).detail).toBeUndefined()
    expect(getLLMErrorDisplay(replay, true).message).toBe(codeToDisplay.unknown)
  })

  it('handles an unrecognized code in getLLMErrorDisplay (forward-compat)', () => {
    const out = getLLMErrorDisplay({ code: 'future_code', message: 'm', retryable: false }, true)
    expect(out.message).toBe(codeToDisplay.unknown)
  })
})

describe('llm-error — readLLMErrorFromFrame (live ErrorFrame)', () => {
  it('reads a well-formed typed payload off a frame', () => {
    const frame = {
      type: 'error',
      message: 'legacy',
      payload: { llm_error: { code: 'network', message: 'conn reset', retryable: true, detail: 'tcp RST' } },
    }
    const out = readLLMErrorFromFrame(frame)
    expect(out).toEqual({ code: 'network', message: 'conn reset', retryable: true, detail: 'tcp RST' })
  })

  it('returns undefined when the frame has no payload', () => {
    // Legacy frames (pre-ADR-051) — the entire typed payload is absent.
    expect(readLLMErrorFromFrame({ type: 'error', message: 'legacy' })).toBeUndefined()
  })

  it('returns undefined when payload exists but llm_error is absent', () => {
    expect(readLLMErrorFromFrame({ type: 'error', payload: {} })).toBeUndefined()
  })

  it('returns undefined when llm_error exists but is malformed (missing required fields)', () => {
    expect(readLLMErrorFromFrame({ payload: { llm_error: { code: 'network' } } })).toBeUndefined()
    expect(readLLMErrorFromFrame({ payload: { llm_error: null } })).toBeUndefined()
    expect(readLLMErrorFromFrame({ payload: { llm_error: 'string-not-object' } })).toBeUndefined()
  })

  it('omits detail from the returned shape when the wire payload omits it', () => {
    const out = readLLMErrorFromFrame({
      payload: { llm_error: { code: 'unknown', message: 'm', retryable: false } },
    })
    expect(out).toBeDefined()
    expect(out!.detail).toBeUndefined()
  })

  it('returns undefined for a null / non-object frame', () => {
    expect(readLLMErrorFromFrame(null)).toBeUndefined()
    expect(readLLMErrorFromFrame(undefined)).toBeUndefined()
    expect(readLLMErrorFromFrame('string')).toBeUndefined()
  })
})

describe('llm-error — readLLMErrorFromReplayFrame', () => {
  it('reads a well-formed replay payload (no detail field)', () => {
    const out = readLLMErrorFromReplayFrame({
      type: 'replay_error',
      entry_id: 'e1',
      payload: { llm_error: { code: 'provider_rejected', message: 'm', retryable: false } },
    })
    expect(out).toEqual({ code: 'provider_rejected', message: 'm', retryable: false })
    // LLMErrorReplay has no detail field on its type — the returned shape
    // mirrors that (no detail key at all).
    expect(out).not.toHaveProperty('detail')
  })

  it('returns undefined for legacy replay frames without a typed payload', () => {
    expect(readLLMErrorFromReplayFrame({ type: 'replay_error', message: 'legacy' })).toBeUndefined()
  })
})

describe('llm-error — readEntryIdFromFrame', () => {
  it('reads entry_id when present and a string', () => {
    expect(readEntryIdFromFrame({ entry_id: 'abc-123' })).toBe('abc-123')
  })

  it('returns undefined when entry_id is absent or non-string', () => {
    expect(readEntryIdFromFrame({})).toBeUndefined()
    expect(readEntryIdFromFrame({ entry_id: 42 })).toBeUndefined()
    expect(readEntryIdFromFrame({ entry_id: null })).toBeUndefined()
    expect(readEntryIdFromFrame(null)).toBeUndefined()
    expect(readEntryIdFromFrame(undefined)).toBeUndefined()
  })
})

// D5 (UAT Site 3) — chat.ts's case 'error' legacy fallback must not surface
// raw Go-internal/protocol strings verbatim.
describe('llm-error — sanitizeLegacyErrorMessage (D5)', () => {
  it('collapses a Go `<component>: <verb>` style protocol string to a generic message', () => {
    expect(sanitizeLegacyErrorMessage('browser_control: attach before requesting control')).toBe(
      'Something went wrong — please try again.',
    )
    expect(sanitizeLegacyErrorMessage('browser_attach: agent_id and session_id are required')).toBe(
      'Something went wrong — please try again.',
    )
    expect(sanitizeLegacyErrorMessage('workspace_setup: kickoff failed')).toBe(
      'Something went wrong — please try again.',
    )
  })

  it('collapses a raw {"type":...} JSON-ish wire frame string', () => {
    expect(sanitizeLegacyErrorMessage('{"type":"error","message":"boom"}')).toBe(
      'Something went wrong — please try again.',
    )
  })

  it('passes deliberately-authored, human-readable backend strings through unchanged', () => {
    // Real Message: literals from pkg/gateway/websocket.go — none have a
    // bare identifier immediately followed by a colon.
    expect(sanitizeLegacyErrorMessage('workspace setup has already run')).toBe('workspace setup has already run')
    expect(sanitizeLegacyErrorMessage('session not found')).toBe('session not found')
    expect(sanitizeLegacyErrorMessage('cancel failed: session already closed')).toBe(
      'cancel failed: session already closed',
    )
    expect(sanitizeLegacyErrorMessage('malformed workspace_setup_kickoff metadata')).toBe(
      'malformed workspace_setup_kickoff metadata',
    )
    expect(sanitizeLegacyErrorMessage('this agent is a worker and cannot be a chat target — workers are invoked via delegation')).toBe(
      'this agent is a worker and cannot be a chat target — workers are invoked via delegation',
    )
  })

  it('passes an empty string through unchanged (never crashes on empty input)', () => {
    expect(sanitizeLegacyErrorMessage('')).toBe('')
  })
})

// ═══════════════════════════════════════════════════════════════════════════
// provider-messages spec RED tests — TDD rows 12 and 30.
// Traces: RG-2, RG-3; C-14, MAJ-104, MIN-007; MAJ-001 iii; C-17.
//
// Oracles from the SPEC ONLY:
//   - C-14: the SPA renders le.message ONLY when the entry carries the
//     message_assembled subtype flag (named provider_message before landing 2
//     renamed it — spec §7.4 / DS-FRAME 19) — never keyed on error code alone.
//     Own-limiter rate_limited rows never carry the flag, so their replay
//     string stays byte-identical catalogue copy (RG-2/MIN-007 oracle).
//   - Row 12 (RG-3), extended by issue #1340: the templated codes
//     (provider_auth_failed, rate_limited, quota_billing, model_retired,
//     bad_model, provider_request_rejected, model_route_unavailable) render
//     le.message WHEN FLAGGED; every non-flagged code keeps catalogue copy.
//   - MAJ-104/C-17: the flag rides the replay carrier (LLMErrorReplay), so
//     the frame readers must propagate it — live (readLLMErrorFromFrame) and
//     replay (readLLMErrorFromReplayFrame).
//
// ASSERTION-RED: getLLMErrorDisplay ignores message_assembled today (the
// trust gate does not exist), and the frame readers drop the flag field.
// The unflagged halves are characterization pins — the spec keeps today's
// rendering for every entry without the flag.
// ═══════════════════════════════════════════════════════════════════════════
// The §13.2 provider/model set (CA ruling 21:17Z, coordination cd7e13a):
// codes whose WORDING §1 row builds its copy from {provider}/{model} facts
// alone — the codes that carry a provider_message variant. Listed explicitly
// with the WORDING line cite per code; NEVER derived from the generated
// catalogue (a list read from the catalogue passes by construction).
// Source read at 095a8520b: docs/internal/specs/
// notifications-and-chat-system-messages-wording-2026-10-22.md.
const SPEC_PROVIDER_MODEL_CODES: Array<{ code: LLMErrorCode; wording: string }> = [
  { code: 'media_unsupported', wording: '§1 line 13' },
  { code: 'provider_rejected', wording: '§1 line 14' },
  { code: 'request_too_large', wording: '§1 line 15' },
  { code: 'provider_auth_failed', wording: '§1 line 16' },
  { code: 'rate_limited', wording: '§1 line 17' },
  { code: 'quota_billing', wording: '§1 line 18' },
  { code: 'content_policy', wording: '§1 line 21' },
  { code: 'context_too_long', wording: '§1 line 22' },
  { code: 'tool_args', wording: '§1 line 23' },
  { code: 'tool_call_truncated', wording: '§1 line 24' },
  { code: 'schema', wording: '§1 line 25' },
  { code: 'model_retired', wording: '§1 line 29' },
  { code: 'needs_provider', wording: '§1 line 30' },
  { code: 'turn_timed_out', wording: '§1 line 33' },
  { code: 'context_window_unknown', wording: '§1 line 37' },
  { code: 'bad_model', wording: '§1 line 38' },
  { code: 'provider_request_rejected', wording: '§1 line 39' },
  { code: 'model_route_unavailable', wording: '§1 line 40' },
]

// Out of the set (CA ruling 21:17Z exclusion rule; spec §13.2 at 095a8520b):
const SPEC_EXCLUDED: Array<{ code: LLMErrorCode; why: string }> = [
  { code: 'network', why: '§13.2 line 1056: the N2 retrying/final variants replace provider_message' },
  { code: 'provider_stalled', why: '§13.2 line 1071: the N2 final variants replace provider_message' },
  { code: 'unknown', why: 'WORDING §1 line 41: {provider} appears only beside {provider_says} — provider_message_quoted only' },
  { code: 'model_unavailable', why: 'WORDING §1 line 28: uses {model_requested}/{model_used}, not {provider}/{model}' },
]

describe('provider-messages — subtype trust gate (rows 12, 30)', () => {
  const TEMPLATED = SPEC_PROVIDER_MODEL_CODES.map((row) => row.code)

  it('row 12/RG-3: a flagged entry renders le.message for every templated code', () => {
    expect(TEMPLATED.length).toBe(18) // §13.2 set (CA 21:17Z): the count follows the explicit list above, never the catalogue
    for (const code of TEMPLATED) {
      const assembled = `PROBE-ASSEMBLED-SENTENCE-${code}`
      const le: LLMError = {
        code,
        message: assembled,
        retryable: false,
        message_assembled: true,
      }
      const display = getLLMErrorDisplay(le, false)
      expect(display.message).toBe(assembled) // RED: catalogue copy renders today
    }
  })

  it('row 30/RG-2/MIN-007: every code without the flag keeps byte-identical catalogue copy, even with a message set', () => {
    for (const code of ALL_CODES) {
      const le: LLMError = {
        code,
        message: `PROBE-INTERNAL-TEXT-${code}`, // e.g. the own-limiter's internal string
        retryable: false,
      }
      const display = getLLMErrorDisplay(le, false)
      if (code === 'delegated_task_limit') {
        // The kept pre-existing trusted exception (spec: "the existing
        // delegated_task_limit exception keeps working unchanged") — its
        // controller-authored message renders even unflagged.
        expect(display.message).toBe(le.message)
        continue
      }
      // #1857 D-A (chief ruling B): an unflagged error is untrusted and goes
      // through the codeToMessage guard. The expectation is derived from the
      // generated template itself, never by calling the code under test: a
      // slotted catalogue sentence must never reach the screen raw, so the
      // generic `unknown` sentence is shown; a slot-free code keeps its own copy.
      const template = codeToDisplay[code]
      const want = /\{[a-z_]+\}/.test(template) ? codeToDisplay.unknown : template
      expect(display.message).toBe(want) // pin: slot-free codes stay byte-identical; slotted never raw
      expect(display.message).not.toMatch(/\{[a-z_]+\}/)
    }
  })

  it('row 30: own-limiter rate_limited replay string stays byte-identical (RG-2 oracle)', () => {
    // The own-limiter persists rate_limited rows with internal text and no
    // flag — the trust gate is the FLAG, so the internal text must never
    // render, live or on replay.
    const le: LLMError = {
      code: 'rate_limited',
      message: 'provider returned 429 after 3 attempts',
      retryable: false,
    }
    const display = getLLMErrorDisplay(le, false)
    expect(display.message).toBe(codeToDisplay['rate_limited'])
    expect(display.message).not.toBe(le.message)
  })

  it('MAJ-104/C-17: the live frame reader propagates the message_assembled flag', () => {
    const frame = {
      type: 'error',
      payload: {
        llm_error: {
          code: 'quota_billing',
          message: 'PROBE-ASSEMBLED-SENTENCE',
          retryable: false,
          message_assembled: true,
        },
      },
    }
    const le = readLLMErrorFromFrame(frame)
    expect(le).toBeDefined()
    expect(le?.message_assembled).toBe(true) // RED: reader drops the flag today
  })

  it('MAJ-104/C-17: the replay frame reader propagates the message_assembled flag', () => {
    const replay = {
      type: 'replay_error',
      payload: {
        llm_error: {
          code: 'quota_billing',
          message: 'PROBE-ASSEMBLED-SENTENCE',
          retryable: false,
          message_assembled: true,
        },
      },
    }
    const le = readLLMErrorFromReplayFrame(replay)
    expect(le).toBeDefined()
    expect(le?.message_assembled).toBe(true) // RED: reader drops the flag today
  })
})

// ═══════════════════════════════════════════════════════════════════════════
// provider-messages spec RED tests — TDD row 6, TS half (C-3/C-4, OBS-002,
// MAJ-103). Go half: pkg/api/generated/provider_messages_catalogue_test.go.
//
// Oracles from the SPEC ONLY (§6 + §7.1 item 5), extended by the #1340
// LLMError contract:
//   - Bijection (C-3/C-4): the codes carrying a provider_message variant are
//     exactly provider_auth_failed, rate_limited, quota_billing, model_retired,
//     bad_model, provider_request_rejected, model_route_unavailable — both
//     directions.
//   - Closed-slot token check (OBS-002): every template's slots come from the
//     contract's closed set {provider}, {model}, {attempt}, {max}, {countdown},
//     {answered_model}, {unavailable_model}.
//
// CHARACTERIZATION PIN, green-today-by-design: the contracts landed this
// data; these assertions guard it against drift. Expected literals derive
// from the contract, never from the generated catalogue being checked.
// ═══════════════════════════════════════════════════════════════════════════
describe('provider-messages — row 6 TS half: provider_message catalogue bijection + closed slots (C-3/C-4, OBS-002)', () => {
  // §13.2's closed slot vocabulary ("Naming things" plus {host} and {fix});
  // CA ruling 4 Dec 20:29Z: the slot set comes from the spec, not a
  // hand-kept list.
  const CLOSED_SLOTS = [
    'provider', 'model', 'provider_says', 'reason', 'status', 'n', 'seconds',
    'minutes', 'tool', 'agent', 'path', 'model_requested', 'model_used',
    'limit_name', 'value', 'task', 'attempt', 'max', 'countdown',
    'answered_model', 'unavailable_model', 'host', 'fix',
  ]

  it('C-3/C-4 bijection: exactly the §13.2 provider/model codes carry a provider_message variant, both directions', () => {
    const keys = Object.keys(llmErrorProviderMessages).sort()
    expect(keys).toEqual(SPEC_PROVIDER_MODEL_CODES.map((row) => row.code).sort())
    // The count follows the explicit list above (18), never the catalogue.
    expect(keys.length).toBe(18)
    // The four excluded codes carry NO provider_message, so the one-to-one
    // check holds in both directions (CA 21:17Z exclusion rule).
    for (const { code, why } of SPEC_EXCLUDED) {
      expect(llmErrorProviderMessages[code], `${code} must have no provider_message variant (${why})`).toBeUndefined()
    }
  })

  it('OBS-002 closed-slot check: every template uses only the closed slot vocabulary', () => {
    for (const [code, tmpl] of Object.entries(llmErrorProviderMessages)) {
      const slots = [...String(tmpl).matchAll(/\{([a-z_]+)\}/g)].map((m) => m[1])
      expect(slots.length, `template for ${code} has at least one slot`).toBeGreaterThan(0)
      for (const slot of slots) {
        expect(CLOSED_SLOTS, `slot {${slot}} in ${code} must be in the closed set`).toContain(slot)
      }
    }
  })
})
