// askuser-frames.contract.test.ts — askuserquestion-tool-spec v3 test 8
// (SPA zod half): the ask_user_question / ask_user_answer frames validate
// through the generated zod schemas and the WsFrame discriminated union
// (the SPA edge validator ws.ts drives), ask_user_answer is a registered
// client→server type, and session_state's pending_asks snapshot parses.

import { describe, it, expect } from 'vitest'
import {
  AskUserQuestionFrame,
  AskUserAnswerFrame,
  SessionStateFrame,
  WsFrame,
  WsFrameType,
} from '@/lib/api/generated/schemas'
import { WsFrame as EdgeWsFrame } from '@/lib/api/generated/ws-schemas'
import { ClientFrameTypes, type AskUserQuestionCard as AskCard } from '@/lib/api/generated/asyncapi-types'

const validCard: AskCard = {
  card_id: 'ask_1',
  session_id: 's1',
  agent_id: 'mia',
  status: 'pending',
  created_at: '2026-09-06T12:00:00Z',
  questions: [
    {
      header: 'Scope',
      question: 'Which emails should this goal cover?',
      options: [
        { label: 'Only unanswered', description: 'The 14 currently waiting.' },
        { label: 'All customer email' },
      ],
      recommended: 'Only unanswered',
      context: '- every question answered\n- one concrete next step',
    },
    {
      header: 'Sending',
      question: 'Draft or send directly?',
      options: [{ label: 'Draft only' }, { label: 'Send directly' }],
      recommended: 'Draft only',
      multi_select: true,
    },
  ],
}

describe('ask_user_question frame (server → client)', () => {
  it('is a WsFrameType member and validates through the union', () => {
    expect(WsFrameType.options).toContain('ask_user_question')
    const frame = { type: 'ask_user_question', card: validCard }
    expect(AskUserQuestionFrame.safeParse(frame).success).toBe(true)
    const viaUnion = WsFrame.safeParse(frame)
    expect(viaUnion.success).toBe(true)
  })

  it('accepts a terminal card carrying the answers record', () => {
    const frame = {
      type: 'ask_user_question',
      card: {
        ...validCard,
        status: 'answered',
        answers: [
          {
            header: 'Scope',
            question: 'Which emails should this goal cover?',
            selected: ['Only unanswered'],
          },
          {
            header: 'Sending',
            question: 'Draft or send directly?',
            free_text: 'my own plan',
          },
        ],
      },
    }
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })

  it('rejects a card with zero questions / a bogus status', () => {
    expect(
      AskUserQuestionFrame.safeParse({ type: 'ask_user_question', card: { ...validCard, questions: [] } })
        .success,
    ).toBe(false)
    expect(
      AskUserQuestionFrame.safeParse({ type: 'ask_user_question', card: { ...validCard, status: 'weird' } })
        .success,
    ).toBe(false)
  })

  it('rejects unknown keys (strict schemas — the drop-at-the-edge contract)', () => {
    const frame = { type: 'ask_user_question', card: validCard, extra: true }
    expect(AskUserQuestionFrame.safeParse(frame).success).toBe(false)
  })

  it.each([
    { field: 'default_safe_at', value: '2026-10-21T12:30:00Z' },
    { field: 'auto_resolved', value: ['Sending'] },
  ])('rejects the retired card property $field, with a valid manual control', ({ field, value }) => {
    const control = { type: 'ask_user_question', card: validCard }
    const frame = { ...control, card: { ...validCard, [field]: value } }
    for (const schema of [AskUserQuestionFrame, WsFrame, EdgeWsFrame]) {
      expect(schema.parse(control)).toEqual(control)
      expect(schema.safeParse(frame)).toMatchObject({
        success: false,
        error: { issues: [{ code: 'unrecognized_keys', keys: [field], path: ['card'] }] },
      })
    }
  })

  it('rejects the retired question property default_safe, with a valid manual control', () => {
    const control = { type: 'ask_user_question', card: validCard }
    const frame = {
      ...control,
      card: { ...validCard, questions: [{ ...validCard.questions[0], default_safe: true }, validCard.questions[1]] },
    }
    for (const schema of [AskUserQuestionFrame, WsFrame, EdgeWsFrame]) {
      expect(schema.parse(control)).toEqual(control)
      expect(schema.safeParse(frame)).toMatchObject({
        success: false,
        error: { issues: [{ code: 'unrecognized_keys', keys: ['default_safe'], path: ['card', 'questions', 0] }] },
      })
    }
  })

  it('rejects automatic-origin metadata on a terminal answer, with a valid manual control', () => {
    const answer = { header: 'Scope', question: validCard.questions[0].question, selected: ['Only unanswered'] }
    const card: AskCard = { ...validCard, status: 'answered', answers: [answer] }
    const control = { type: 'ask_user_question', card }
    const frame = { ...control, card: { ...card, answers: [{ ...answer, auto_default: true }] } }
    for (const schema of [AskUserQuestionFrame, WsFrame, EdgeWsFrame]) {
      expect(schema.parse(control)).toEqual(control)
      expect(schema.safeParse(frame)).toMatchObject({
        success: false,
        error: { issues: [{ code: 'unrecognized_keys', keys: ['auto_default'], path: ['card', 'answers', 0] }] },
      })
    }
  })
})

describe('ask_user_answer frame (client → server)', () => {
  it('is a registered client→server type', () => {
    expect(WsFrameType.options).toContain('ask_user_answer')
    expect(ClientFrameTypes).toContain('ask_user_answer')
  })

  it('validates a submission and a cancel', () => {
    expect(
      AskUserAnswerFrame.safeParse({
        type: 'ask_user_answer',
        card_id: 'ask_1',
        session_id: 's1',
        answers: [
          { header: 'Scope', selected: ['Only unanswered'] },
          { header: 'Sending', free_text: 'something else' },
          { header: 'Extra', selected: ['Draft only'] },
        ],
      }).success,
    ).toBe(true)
    expect(
      AskUserAnswerFrame.safeParse({
        type: 'ask_user_answer',
        card_id: 'ask_1',
        session_id: 's1',
        cancel: true,
      }).success,
    ).toBe(true)
  })

  it.each([false, true])('rejects the retired submission property auto_default=%s, with a valid manual control', (autoDefault) => {
    const answer = { header: 'Scope', selected: ['Only unanswered'] }
    const control = { type: 'ask_user_answer', card_id: 'ask_1', session_id: 's1', answers: [answer] }
    const frame = { ...control, answers: [{ ...answer, auto_default: autoDefault }] }
    for (const schema of [AskUserAnswerFrame, WsFrame, EdgeWsFrame]) {
      expect(schema.parse(control)).toEqual(control)
      expect(schema.safeParse(frame)).toMatchObject({
        success: false,
        error: { issues: [{ code: 'unrecognized_keys', keys: ['auto_default'], path: ['answers', 0] }] },
      })
    }
  })

  it('rejects a frame without card_id/session_id', () => {
    expect(AskUserAnswerFrame.safeParse({ type: 'ask_user_answer', card_id: 'ask_1' }).success).toBe(false)
    expect(AskUserAnswerFrame.safeParse({ type: 'ask_user_answer', session_id: 's1' }).success).toBe(false)
  })
})

describe('session_state pending_asks snapshot', () => {
  it('validates with and without pending_asks (older-gateway compat)', () => {
    const base = {
      type: 'session_state',
      user_id: 'daniel',
      pending_approvals: [],
      emitted_at: '2026-09-06T12:00:00Z',
    }
    expect(SessionStateFrame.safeParse(base).success).toBe(true)
    expect(SessionStateFrame.safeParse({ ...base, pending_asks: [validCard] }).success).toBe(true)
    expect(SessionStateFrame.safeParse({ ...base, pending_asks: [{ bogus: true }] }).success).toBe(false)
  })

  it.each([
    { field: 'default_safe_at', card: { ...validCard, default_safe_at: '2026-10-21T12:30:00Z' }, path: ['pending_asks', 0] },
    { field: 'auto_resolved', card: { ...validCard, auto_resolved: ['Sending'] }, path: ['pending_asks', 0] },
    { field: 'default_safe', card: { ...validCard, questions: [{ ...validCard.questions[0], default_safe: true }] }, path: ['pending_asks', 0, 'questions', 0] },
    {
      field: 'auto_default',
      card: {
        ...validCard,
        status: 'answered',
        answers: [{ header: 'Scope', question: validCard.questions[0].question, selected: ['Only unanswered'], auto_default: true }],
      },
      path: ['pending_asks', 0, 'answers', 0],
    },
  ])('rejects retired $field metadata in reconnect snapshots, with a valid manual control', ({ field, card, path }) => {
    const control = {
      type: 'session_state',
      user_id: 'daniel',
      pending_approvals: [],
      emitted_at: '2026-10-21T12:00:00Z',
      pending_asks: [validCard],
    }
    const frame = { ...control, pending_asks: [card] }
    for (const schema of [SessionStateFrame, WsFrame, EdgeWsFrame]) {
      expect(schema.parse(control)).toEqual(control)
      expect(schema.safeParse(frame)).toMatchObject({
        success: false,
        error: { issues: [{ code: 'unrecognized_keys', keys: [field], path }] },
      })
    }
  })
})
