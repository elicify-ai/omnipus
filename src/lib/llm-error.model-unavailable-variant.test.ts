import { beforeEach, describe, expect, it } from 'vitest'
import type { LLMError, LLMErrorReplay } from './api/generated/asyncapi-types'
import { llmErrorMessageVariants, llmErrorUserMessages } from './api/generated/llm-error-messages'
import { getLLMErrorDisplay } from './llm-error'

const noReply = llmErrorMessageVariants.model_unavailable!.no_reply
const standard = llmErrorUserMessages.model_unavailable
// The two unflagged CLI defaults contain {cli}; the existing #1857 D-A rule
// substitutes the contract's generic unknown copy rather than showing a slot.
const unknown = llmErrorUserMessages.unknown

beforeEach(() => {
  expect(noReply, 'the no_reply catalogue variant exists').toMatch(/\S/)
  expect(noReply).not.toBe(standard)
  expect(noReply).not.toMatch(/\b(?:reply|answer)\b/i)
})
const foreign = 'Die interne Route wurde nicht gefunden.'
const detail = 'Technical detail stays separate from the display message.'

type DisplayCase = {
  name: string
  code: LLMError['code']
  input: string
  expected: string
  hidden?: string
}

const cases: DisplayCase[] = [
  { name: 'row 1: accepts the exact no_reply sentence', code: 'model_unavailable', input: noReply, expected: noReply },
  { name: 'row 2: one changed letter falls back', code: 'model_unavailable', input: noReply.replace('model', 'modem'), expected: standard },
  { name: 'row 2: appended text falls back', code: 'model_unavailable', input: `${noReply} Extra text.`, expected: standard },
  { name: 'row 2: different letter case falls back', code: 'model_unavailable', input: noReply.toUpperCase(), expected: standard },
  { name: 'row 3: unrelated server text stays hidden', code: 'model_unavailable', input: foreign, expected: standard, hidden: foreign },
  {
    name: 'row 4: a different code keeps its own standard copy',
    code: 'rate_limited',
    input: noReply,
    expected: llmErrorUserMessages.rate_limited,
  },
  {
    name: 'row 5: tool assembly keeps its standard copy',
    code: 'tool_assembly_duplicate',
    input: llmErrorMessageVariants.tool_assembly_duplicate!.mcp,
    expected: llmErrorUserMessages.tool_assembly_duplicate,
  },
  {
    name: 'row 5: invalid CLI config keeps its safe standard fallback',
    code: 'external_cli_invalid_config',
    input: llmErrorMessageVariants.external_cli_invalid_config!.no_program,
    expected: unknown,
  },
  {
    name: 'row 5: non-resumable delegation keeps its safe standard fallback',
    code: 'delegation_not_resumable',
    input: llmErrorMessageVariants.delegation_not_resumable!.no_cli,
    expected: unknown,
  },
  { name: 'row 6: an empty message falls back', code: 'model_unavailable', input: '', expected: standard },
]

describe.each([
  { path: 'live with verbose off', replay: false, verbose: false },
  { path: 'live with verbose on', replay: false, verbose: true },
  { path: 'replay with verbose on', replay: true, verbose: true },
])('$path', ({ replay, verbose }) => {
  it.each(cases)('$name', ({ code, input, expected, hidden }) => {
    const saved: LLMErrorReplay = { code, message: input, retryable: false }
    const live: LLMError = { ...saved, detail }
    const visible = getLLMErrorDisplay(replay ? saved : live, verbose)

    expect(visible).toStrictEqual(!replay && verbose ? { message: expected, detail } : { message: expected })
    if (hidden) expect(visible.message).not.toContain(hidden)
  })
})
