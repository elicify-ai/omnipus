// l2s1-llm-error-assembled.test.ts — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-spec.md §11.4 item 4 + §7.4 (G4: the
// LLMError trust flag is renamed provider_message → message_assembled, no
// alias), C-14 trust gate kept, D-A slot guard kept; landing-2 spec G4).
//
// RED today: the display code reads provider_message, so a payload carrying
// message_assembled is not trusted and falls back to the catalogue copy, and
// the judge_conclusion_failed exclusion still drops assembled copy. The
// message_assembled field is not on the generated type yet, so new-field
// inputs enter through a double cast; the cast collapses at GREEN when the
// generated contract type carries the field (test-side reconciliation, same
// author). The same applies to the renamed-out provider_message assertions:
// they typecheck today and are reconciled when the generated type drops the
// field.
import { describe, expect, it } from 'vitest'
import { codeToDisplay, getLLMErrorDisplay, readLLMErrorFromFrame, readLLMErrorFromReplayFrame } from './llm-error'

type DisplayEntry = Parameters<typeof getLLMErrorDisplay>[0]

const assembledProviderError = (extra: Record<string, unknown>): DisplayEntry =>
  ({ code: 'provider_error', message: 'OpenRouter answered with an error.', retryable: false, ...extra }) as unknown as DisplayEntry

describe('landing 2 assembled-message trust (G4, §11.4 item 4)', () => {
  it('message_assembled shows the server-assembled message as the main line', () => {
    const display = getLLMErrorDisplay(assembledProviderError({ message_assembled: true }), false)
    expect(display.message).toBe('OpenRouter answered with an error.')
    expect(display.message).not.toBe(codeToDisplay.provider_error)
  })

  it('judge_conclusion_failed shows its assembled reason (exclusion removed)', () => {
    const display = getLLMErrorDisplay(
      {
        code: 'judge_conclusion_failed',
        message: 'The judges did not agree, so no verdict was recorded.',
        retryable: false,
        message_assembled: true,
      } as unknown as DisplayEntry,
      false,
    )
    expect(display.message).toBe('The judges did not agree, so no verdict was recorded.')
  })

  it('no flag → catalogue copy (C-14 trust gate control, green today and at GREEN)', () => {
    const display = getLLMErrorDisplay(assembledProviderError({}), false)
    expect(display.message).toBe(codeToDisplay.provider_error)
  })

  it('an assembled message carrying an unfilled slot still takes the untrusted path (control)', () => {
    const display = getLLMErrorDisplay(
      assembledProviderError({ message: 'failed for {provider} because {missing_slot}', message_assembled: true }),
      false,
    )
    expect(display.message).toBe(codeToDisplay.provider_error)
  })

  it('wire rename: the assembled flag survives the live frame reader, provider_message gains no alias', () => {
    const read = readLLMErrorFromFrame({
      payload: { llm_error: { code: 'provider_error', message: 'OpenRouter answered with an error.', retryable: false, message_assembled: true } },
    })
    expect(read).toBeDefined()
    expect((read as unknown as Record<string, unknown>).message_assembled).toBe(true)
    const legacy = readLLMErrorFromFrame({
      payload: { llm_error: { code: 'provider_error', message: 'x', retryable: false, provider_message: true } },
    })
    expect(legacy?.provider_message).toBeUndefined()
  })

  it('the replay path mirrors the rename (history renders the same main line)', () => {
    const read = readLLMErrorFromReplayFrame({
      payload: { llm_error: { code: 'provider_error', message: 'OpenRouter answered with an error.', retryable: false, message_assembled: true } },
    })
    expect((read as unknown as Record<string, unknown>).message_assembled).toBe(true)
    const legacy = readLLMErrorFromReplayFrame({
      payload: { llm_error: { code: 'provider_error', message: 'x', retryable: false, provider_message: true } },
    })
    expect(legacy?.provider_message).toBeUndefined()
  })
})
