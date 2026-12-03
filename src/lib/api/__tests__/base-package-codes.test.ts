// base-package-codes.test.ts — BASE-T15 (TS side, spec-base.md BASE-15).
// Oracle: Part 2.4's frozen code table — every frozen code of the base
// landing must have a page text (Part 3: "a page text for every frozen
// code"), keyed by the code string the server sends. The landed B1 codes'
// exact texts stay as landed; this file pins that the NEW codes are covered.
import { describe, expect, it } from 'vitest'
import { packageErrorText } from '@/lib/api/packages'

// The frozen codes of Part 2.4 that this landing introduces (or pins
// forward): the page text must exist and be a non-empty string.
const baseFrozenCodes = [
  'export_selection_invalid',
  'skill_not_found',
  'connector_not_found',
  'skill_not_exportable',
  'too_many_connectors',
  'export_too_large',
  'invalid_element',
  'element_not_creatable',
  'manifest_mismatch',
  'element_type_not_supported',
  'name_suffix_exhausted',
  'target_ambiguous',
  'plan_digest_mismatch',
  'not_built',
  // r3 I17/I19 additions to the frozen table.
  'plan_stale',
  'payload_changed',
  'plan_digest_required',
  'target_not_allowed',
  'target_changed',
]

describe('BASE-15: every frozen code has a page text', () => {
  it.each(baseFrozenCodes)('%s has a non-empty page text', (code) => {
    const text = packageErrorText[code]
    expect(text, `the page text of ${code} must exist (Part 2.4)`).toBeDefined()
    expect(text, `the page text of ${code} must not be empty`).not.toBe('')
  })

  it('keeps the landed texts byte-for-byte for the codes the base does not change', () => {
    // Control: the landed map is untouched where the base has no say (B1's
    // exact text, quoted from the landed module's own spec table).
    expect(packageErrorText.package_too_new).toBe(
      'This bundle was made by a newer Omnipus. Update this install to import it.',
    )
  })
})
