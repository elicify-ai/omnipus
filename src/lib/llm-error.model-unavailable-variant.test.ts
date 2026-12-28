import { describe, expect, it } from 'vitest'
import type { LLMError, LLMErrorReplay } from './api/generated/asyncapi-types'
import { getLLMErrorDisplay } from './llm-error'

// FR-9 supplies the short refusal. Defaults and other variants are literal
// fixtures from contracts/components/schemas/LLMError.yaml, not generated maps.
const namedRefusal = "gpt-4.1 from OpenAI isn't available, so I didn't answer. Pick a new model in the agent's settings and send your message again."
const noReply = "The model you picked isn't available. Check the model in Settings."
const standard = "The model you picked isn't available. Any reply here came from the agent's own model. Check the model in Settings."
// The two unflagged CLI defaults contain {cli}; the existing #1857 D-A rule
// substitutes the contract's generic unknown copy rather than showing a slot.
const unknown = 'This turn didn’t finish, and we can’t tell why. Retry — if it keeps happening, open Verbose chat for details, or try a different model.'
const foreign = 'Die interne Route wurde nicht gefunden.'
const detail = 'Technical detail stays separate from the display message.'

type DisplayCase = {
  name: string
  code: LLMError['code']
  input: string
  expected: string
  hidden?: string
  assembled?: true
}

const cases: DisplayCase[] = [
  { name: 'row 1: preserves the filled refusal sent by the server', code: 'model_unavailable', input: namedRefusal, expected: namedRefusal, assembled: true },
  { name: 'row 1: accepts the exact no_reply sentence when facts are unknown', code: 'model_unavailable', input: noReply, expected: noReply },
  { name: 'row 2: one changed letter falls back', code: 'model_unavailable', input: noReply.replace('model', 'modem'), expected: standard },
  { name: 'row 2: appended text falls back', code: 'model_unavailable', input: `${noReply} Extra text.`, expected: standard },
  { name: 'row 2: different letter case falls back', code: 'model_unavailable', input: noReply.toUpperCase(), expected: standard },
  { name: 'row 3: unrelated server text stays hidden', code: 'model_unavailable', input: foreign, expected: standard, hidden: foreign },
  {
    name: 'row 4: a different code keeps its own standard copy',
    code: 'rate_limited',
    input: noReply,
    expected: 'The model provider is temporarily overloaded. Wait a moment, then retry.',
  },
  {
    name: 'row 5: tool assembly keeps its standard copy',
    code: 'tool_assembly_duplicate',
    input: "I couldn't get my tools ready: two tools have the same name, and one comes from a connected MCP server. Check this agent's tools and MCP servers.",
    expected: "I couldn't get my tools ready because two of them have the same name, so this turn didn't run. We don't know why this happened; if it keeps happening, please report it to the Omnipus.ai team.",
  },
  {
    name: 'row 5: invalid CLI config keeps its safe standard fallback',
    code: 'external_cli_invalid_config',
    input: "I couldn't start the coding program: its settings for this agent are missing or invalid. Check the agent's coding program settings.",
    expected: unknown,
  },
  {
    name: 'row 5: non-resumable delegation keeps its safe standard fallback',
    code: 'delegation_not_resumable',
    input: "I couldn't continue this delegation: its previous conversation can't be resumed. Start a new delegation.",
    expected: unknown,
  },
  { name: 'row 6: an empty message falls back', code: 'model_unavailable', input: '', expected: standard },
]

describe.each([
  { path: 'live with verbose off', replay: false, verbose: false },
  { path: 'live with verbose on', replay: false, verbose: true },
  { path: 'replay with verbose on', replay: true, verbose: true },
])('$path', ({ replay, verbose }) => {
  it.each(cases)('$name', ({ code, input, expected, hidden, assembled }) => {
    const saved: LLMErrorReplay = { code, message: input, retryable: false, ...(assembled ? { message_assembled: true } : {}) }
    const live: LLMError = { ...saved, detail }
    const visible = getLLMErrorDisplay(replay ? saved : live, verbose)

    expect(visible).toStrictEqual(!replay && verbose ? { message: expected, detail } : { message: expected })
    if (hidden) expect(visible.message).not.toContain(hidden)
  })
})
