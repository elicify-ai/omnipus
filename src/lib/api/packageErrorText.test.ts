// packageErrorText — spec order 18 (issue #1967 B1). Oracle: the spec's
// "UI text for codes" table, transcribed verbatim; an unknown code passes the
// server's own `error` text through; `element_not_creatable` differs by
// wizard side; `agent_file_unreadable` appends the too-large sentence and the
// file name from details.
import { describe, expect, it } from 'vitest'
import { ApiError } from '../api-error'
import { packageErrorTextFor, packageServerErrorText, unexplainedAnswerText } from './packages'

// The exact spec texts (the client map's expected content, asserted row by
// row — RED: the stub map is empty and the function throws).
const TEXTS: Array<[string, string]> = [
  ['not_a_package', 'This file is not an Omnipus bundle.'],
  ['package_too_new', 'This bundle was made by a newer Omnipus. Update this install to import it.'],
  ['element_schema_too_new', 'Part of this bundle was made by a newer Omnipus. Update this install to import it.'],
  ['package_too_large', 'This bundle is too large for this version (most is 64 MB, 256 MB unpacked).'],
  ['checksum_mismatch', 'This bundle is damaged: a file does not match its record. Export it again.'],
  ['manifest_mismatch', 'This bundle is damaged: a file does not match its record. Export it again.'],
  ['unsafe_path', 'This bundle contains something unsafe and was refused.'],
  ['unsafe_entry_type', 'This bundle contains something unsafe and was refused.'],
  ['no_supported_element', 'This bundle contains nothing this version can import.'],
  ['element_type_not_supported', 'This bundle contains nothing this version can import.'],
  // B2 (B2A-10) raises the import cap to 50: the r7 text replaces the B1
  // one-agent sentence.
  ['too_many_agents', 'This bundle holds more than 500 agents. This version imports up to 500 agents per bundle.'],
  ['invalid_element', 'The agent in this bundle is not valid.'],
  ['external_worker_not_supported_yet', 'Third-party workers cannot be exported or imported yet.'],
  ['too_many_staged_imports', 'Too many imports are waiting. Each one expires 30 minutes after upload; finish or cancel one, then try again.'],
  ['staging_not_found', 'This upload expired or was already used. Choose the file again.'],
  ['staging_cleanup_failed', 'The upload was cancelled. Omnipus will try to remove its temporary files at a later upload.'],
  ['import_in_progress', 'Another import is running. Try again in a moment.'],
  ['workspace_not_found', 'That workspace no longer exists. Choose another.'],
  ['default_workspace_missing', 'Choose a workspace to import into.'],
  ['name_suffix_exhausted', 'Every "(imported N)" name is taken. Rename one of the existing agents, then try again.'],
  ['import_rolled_back', 'The import failed and was undone. Nothing was added.'],
  ['import_rollback_incomplete', 'The import failed and could not be fully undone. Restart Omnipus to finish the clean-up.'],
  ['core_agent_not_exportable', 'Built-in agents are on every install and cannot be exported.'],
  ['agent_prompt_missing', 'This agent has no prompt, so it cannot be exported.'],
  ['agent_not_found', 'This agent no longer exists.'],
  // B2 (B2A-03) widens the export selection to 1 to 50: the r7 text replaces
  // the B1 "Choose exactly one agent."
  ['export_selection_invalid', 'Choose between 1 and 500 agents.'],
  // B2A-07: the contract gives export_too_large no details.size_bytes (the
  // bundle is refused at the cap and no size travels), so the text never
  // names a measured size — the user doc's sentence
  // (docs/export-import.md, troubleshooting table).
  ['export_too_large', 'This bundle would be more than the 64 MB an import accepts. Choose fewer agents, or remove large files from their instructions.'],
  ['plan_not_found', 'The review expired. Check your choice and review again.'],
  ['audit_failed', 'The export was stopped because the audit log could not be written. Nothing was downloaded.'],
]

describe('packageErrorTextFor — the UI text for codes', () => {
  for (const [code, text] of TEXTS) {
    it(`${code} maps to the exact spec text`, () => {
      expect(packageErrorTextFor(code, 'server text', { side: 'import' })).toBe(text)
    })
  }

  it('an unknown code passes the server error text through', () => {
    expect(packageErrorTextFor('some_future_code', 'The server said this.', { side: 'import' })).toBe(
      'The server said this.',
    )
  })

  it('element_not_creatable (import steps) names the new-agent rule and the field', () => {
    expect(packageErrorTextFor('element_not_creatable', 'server text', { side: 'import' })).toBe(
      'The agent in this bundle breaks a rule for new agents',
    )
    expect(packageErrorTextFor('element_not_creatable', 'server text', { side: 'import', field: 'description' })).toBe(
      'The agent in this bundle breaks a rule for new agents: description',
    )
  })

  it('element_not_creatable (export steps) names the export rule', () => {
    expect(packageErrorTextFor('element_not_creatable', 'server text', { side: 'export' })).toBe(
      'This agent breaks a rule for agents and cannot be exported',
    )
    expect(packageErrorTextFor('element_not_creatable', 'server text', { side: 'export', field: 'model.primary' })).toBe(
      'This agent breaks a rule for agents and cannot be exported: model.primary',
    )
  })

  it('agent_file_unreadable names the file and appends the too-large sentence', () => {
    expect(packageErrorTextFor('agent_file_unreadable', 'server text', { side: 'export', file: 'SOUL.md' })).toBe(
      'A file of this agent could not be read safely (SOUL.md).',
    )
    expect(packageErrorTextFor('agent_file_unreadable', 'server text', { side: 'export', check: 'too_large', file: 'SOUL.md' })).toBe(
      'A file of this agent could not be read safely (SOUL.md). It is over 1 MB.',
    )
  })
})

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 634–639, 701–703.
// Founder Q1 A: /workspace/omnipus-coordination/decisions/2026-12-06-founder-1094-wording-q1-q2.md line 6.
// R2 oracle repair: retain exact equality; the approved two lines replace the old sentence.
describe('packageServerErrorText — unknown-code answers (CA128)', () => {
  // BDD: Given an unknown code and empty text, When the helper reads the answer,
  // Then both approved lines carry the actual status, never a fixed 503 or an empty message.
  it.each([
    [403, 'The answer did not say what went wrong.\nStatus 403.'],
    [503, 'The answer did not say what went wrong.\nStatus 503.'],
    [418, 'The answer did not say what went wrong.\nStatus 418.'],
  ] as const)('an unknown code with empty error text at status %i gives the exact two lines', (status, expected) => {
    const error = new ApiError(status, undefined, { code: 'some_future_code', body: JSON.stringify({ code: 'some_future_code', error: '' }) })

    expect(packageServerErrorText(error, 'import'), 'CA150 Q-B1: the decoder returns both lines from the one helper').toBe(expected)
    expect(unexplainedAnswerText(status), 'CA150 Q-B1: the shared helper owns both exact lines').toBe(expected)
    expect(packageServerErrorText(error, 'export'), 'CA141(c): Review uses the same two-line fallback').toBe(expected)
  })

  it('an unknown code with server text preserves that exact text instead of the status fallback', () => {
    const serverText = 'The server declined this request. Reference: server-canary-128.'
    const error = new ApiError(403, undefined, {
      code: 'some_future_code',
      body: JSON.stringify({ code: 'some_future_code', error: serverText }),
    })

    expect(packageServerErrorText(error, 'import'), 'CA128 / FR-029: keep the server own text when present').toBe(serverText)
  })
})

// Oracle: CA132(2), B1 "Apply outcome classes" / "unknown upload answer":
// no code means no evidence Omnipus answered, so leave the caller's Unknown text.
describe('packageServerErrorText — no-code answers stay Unknown (CA132)', () => {
  // Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 582–587, 637, 703.
  it.each([403, 502, 503, 504])('no code and an empty body at status %i leave the Unknown text to the caller', (status) => {
    const error = new ApiError(status, undefined, { body: '' })

    expect(packageServerErrorText(error, 'import'), 'CA132(2): do not invent an Omnipus answer from an uncoded status').toBe(undefined)
  })
})
