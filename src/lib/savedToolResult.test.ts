// Oracle: #2059 round 10 (test review R8-PTA) -- the saved-result helpers open
// exactly the envelope pkg/agent/tool_result_transcript.go::projectRecordedResult
// writes ({ text }, plus error: true on a delegate failure) and nothing else:
// a live object with any other key is left alone, and only one level is opened.
import { describe, expect, it } from 'vitest'
import { savedResultObject, savedResultText } from './savedToolResult'

const DENIAL = '{"error":"delegation_denied","policy":"trust_set","reason":"not permitted","target_agent_id":"mia","tool":"delegate"}'

describe('savedResultText', () => {
  it('opens { text } and { error, text } to the text', () => {
    expect(savedResultText({ text: 'out' })).toBe('out')
    expect(savedResultText({ error: true, text: 'failed' })).toBe('failed')
  })

  it('leaves a live object with any extra key unchanged', () => {
    const media = { media: [{ ref: 'r1' }], text: 'Current page URL: https://example.com/' }
    const refusal = { error: 'delegation_denied', policy: 'trust_set', text: 'x', reason: 'y' }
    expect(savedResultText(media)).toBe(media)
    expect(savedResultText(refusal)).toBe(refusal)
  })

  it('opens one level only', () => {
    expect(savedResultText({ text: '{"text":"x"}' })).toBe('{"text":"x"}')
  })

  it('leaves strings, arrays and empty values unchanged', () => {
    expect(savedResultText('plain')).toBe('plain')
    const list = [{ text: 'a' }]
    expect(savedResultText(list)).toBe(list)
    expect(savedResultText(undefined)).toBeUndefined()
    expect(savedResultText(null)).toBeNull()
  })
})

describe('savedResultObject', () => {
  it('opens a saved failure to its refusal object', () => {
    expect(savedResultObject({ error: true, text: DENIAL })).toEqual(JSON.parse(DENIAL))
  })

  it('leaves a successful envelope as it is, even when its text looks like a refusal', () => {
    const success = { text: DENIAL }
    expect(savedResultObject(success)).toBe(success)
    const notFailed = { error: false, text: DENIAL }
    expect(savedResultObject(notFailed)).toBe(notFailed)
  })

  it('leaves a live object with extra keys unchanged', () => {
    const live = { error: 'delegation_denied', policy: 'trust_set', reason: 'y', target_agent_id: 'mia', tool: 'delegate' }
    expect(savedResultObject(live)).toBe(live)
  })

  it('opens one level only, and leaves prose or a non-object JSON text alone', () => {
    const nested = { error: true, text: '{"text":"x"}' }
    expect(savedResultObject(nested)).toEqual({ text: 'x' })
    const prose = { error: true, text: 'sub-turn reported an error' }
    expect(savedResultObject(prose)).toBe(prose)
    const list = { error: true, text: '[1,2]' }
    expect(savedResultObject(list)).toBe(list)
  })
})
