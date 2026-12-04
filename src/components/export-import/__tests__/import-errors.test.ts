/**
 * import-errors.test.ts — Import-side texts for the error codes the frozen
 * contract fa036745b adds (#1094, FE2; lead Q2 A, 3 Dec 2026).
 *
 * Oracles:
 * - spec-b8-replace-merge-undo.md UI text table: "Password refused",
 *   "target_changed, undo complete", "Rollback not journaled (L-R)".
 * - spec-base.md Part 3: "plan_digest_mismatch on apply" notice; the list of
 *   codes refused before any write (GBR2-09).
 * - spec-large-files-jobs.md UI text table: insufficient_disk (upload),
 *   payload_changed.
 * Codes with no text in the specs (target_ambiguous, target_not_allowed,
 * import_not_found, import_already_undone, insufficient_disk on apply,
 * not_built) carry FE2 wording written to the omnipus-voice rules; they are
 * named in the FE2 report for the CA to confirm.
 */

import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, it, expect } from 'vitest'
import { ApiError } from '@/lib/api'
import { isReauthRequired, packageBaseErrorText, packageErrorText } from '@/lib/api/packages'
import { importErrorText, importErrorTextFor, REFUSED_BEFORE_WRITE_CODES } from '../importErrors'

const here = dirname(fileURLToPath(import.meta.url))
const IMPORT_ERRORS_SOURCE = readFileSync(resolve(here, '../importErrors.ts'), 'utf8')

const GiB = 1024 * 1024 * 1024
const MiB = 1024 * 1024

describe('importErrorText (static texts FE1 adds to packageErrorText)', () => {
  it.each([
    ['plan_digest_mismatch', 'Something changed since your preview. Check it again.'],
    ['plan_digest_required', 'Something changed since your preview. Check it again.'],
    [
      'target_ambiguous',
      'An item in this bundle matches more than one item here. Choose which one to update, or add it as new.',
    ],
    [
      'target_not_allowed',
      "An item you chose to update can't be updated by this import. Choose another one, or add it as new.",
    ],
    [
      'target_changed',
      'An item was changed while the import ran, so the import stopped. Everything it had done was undone.',
    ],
    [
      'payload_changed',
      'A file in this bundle changed after it was checked. Nothing was applied. Upload the bundle again.',
    ],
    ['insufficient_disk', 'There is not enough free space on this computer. Free up space, then try again.'],
    ['import_not_found', 'This import can no longer be undone. Undo is offered for 7 days after an import.'],
    ['import_already_undone', 'This import was already undone.'],
    ['not_built', 'This version of Omnipus cannot do this yet.'],
  ])('%s', (code, text) => {
    expect(importErrorText[code]).toBe(text)
  })

  it('adds only codes FE1 does not have yet, so spreading it changes no existing text', () => {
    const overlap = Object.keys(importErrorText).filter((code) =>
      Object.prototype.hasOwnProperty.call(packageBaseErrorText, code),
    )
    expect(overlap).toEqual([])
  })

  it('every import-side code the frozen contract adds has a text in one of the two tables', () => {
    // From the ErrorResponse.code description at fa036745b (import, apply and undo routes).
    const contractCodes = [
      'target_ambiguous',
      'target_not_allowed',
      'target_changed',
      'plan_digest_required',
      'plan_digest_mismatch',
      'payload_changed',
      'import_not_found',
      'import_already_undone',
      'insufficient_disk',
      'not_built',
    ]
    const missing = contractCodes.filter((code) => !(code in importErrorText) && !(code in packageErrorText))
    expect(missing).toEqual([])
  })
})

describe('importErrorTextFor (texts that use details)', () => {
  it('insufficient_disk on upload names the needed and free space', () => {
    expect(importErrorTextFor('insufficient_disk', { needed_bytes: 3 * GiB, free_bytes: 512 * MiB }, 'upload')).toBe(
      'There is not enough free space on this computer to unpack this bundle. It needs about 3.0 GB; 512.0 MB is free. Free up space, then try again.',
    )
  })

  it('insufficient_disk on apply names the needed and free space', () => {
    expect(importErrorTextFor('insufficient_disk', { needed_bytes: 2 * GiB, free_bytes: 100 * MiB }, 'apply')).toBe(
      'There is not enough free space on this computer to import this bundle. It needs about 2.0 GB; 100.0 MB is free. Free up space, then try again.',
    )
  })

  it('insufficient_disk without numbers falls back to the static text', () => {
    expect(importErrorTextFor('insufficient_disk', {}, 'apply')).toBe(importErrorText.insufficient_disk)
    expect(importErrorTextFor('insufficient_disk', { needed_bytes: 'x', free_bytes: 5 }, 'upload')).toBe(
      importErrorText.insufficient_disk,
    )
  })

  it('payload_changed names the file', () => {
    expect(importErrorTextFor('payload_changed', { file: 'payload/skills/notes/run.sh' })).toBe(
      'A file in this bundle changed after it was checked (payload/skills/notes/run.sh). Nothing was applied. Upload the bundle again.',
    )
  })

  it('target_changed names the item', () => {
    expect(importErrorTextFor('target_changed', { target: 'Writer' })).toBe(
      'Writer was changed while the import ran, so the import stopped. Everything it had done was undone.',
    )
  })

  it('import_rollback_incomplete with deferred gives the L-R text', () => {
    expect(importErrorTextFor('import_rollback_incomplete', { deferred: true })).toBe(
      'The import did not finish. Omnipus will undo it the next time it starts.',
    )
  })

  it('import_rollback_incomplete without deferred is left to FE1 (no text here)', () => {
    expect(importErrorTextFor('import_rollback_incomplete', { deferred: false })).toBeUndefined()
    expect(importErrorTextFor('import_rollback_incomplete')).toBeUndefined()
  })

  it('a static code without details gives its static text', () => {
    expect(importErrorTextFor('plan_digest_mismatch')).toBe(importErrorText.plan_digest_mismatch)
  })

  it('a code this file does not own gives undefined', () => {
    expect(importErrorTextFor('not_a_package')).toBeUndefined()
    expect(importErrorTextFor('')).toBeUndefined()
  })
})

describe('refused before any write (spec-base GBR2-09, Part 3)', () => {
  // CA ruling 81: reauth_required is gone (no password since ruling 55).
  it('is exactly the four codes', () => {
    expect([...REFUSED_BEFORE_WRITE_CODES].sort()).toEqual(
      ['plan_digest_mismatch', 'plan_digest_required', 'target_ambiguous', 'target_not_allowed'].sort(),
    )
  })

  it('there is no text for reauth_required (CA ruling 81)', () => {
    expect(Object.prototype.hasOwnProperty.call(importErrorText, 'reauth_required')).toBe(false)
  })
})

describe('one-way dependency (lead A, 3 Dec 2026)', () => {
  // packages.ts spreads importErrorText into packageErrorText, so importErrors.ts
  // must never load packages.ts: a two-way import can crash the page at start.
  it('importErrors.ts does not import or re-export packages.ts', () => {
    expect(IMPORT_ERRORS_SOURCE).not.toMatch(/from\s+['"][^'"]*\/packages['"]/)
    expect(IMPORT_ERRORS_SOURCE).not.toMatch(/import\(\s*['"][^'"]*\/packages['"]/)
  })

  it('importErrors.ts no longer exports its own reauth check (one check: packages.ts isReauthRequired)', async () => {
    const mod: Record<string, unknown> = await import('../importErrors')
    expect(mod.isReauthRefusal).toBeUndefined()
  })
})

describe('isReauthRequired (the one reauth check, used by the password step)', () => {
  it('is true only for a 403 with the code reauth_required', () => {
    expect(isReauthRequired(new ApiError(403, 'refused', { code: 'reauth_required' }))).toBe(true)
    expect(isReauthRequired(new ApiError(403, 'Forbidden'))).toBe(false)
    expect(isReauthRequired(new ApiError(403, 'csrf', { code: 'csrf_missing' }))).toBe(false)
    expect(isReauthRequired(new ApiError(401, 'refused', { code: 'reauth_required' }))).toBe(false)
    expect(isReauthRequired(new Error('reauth_required'))).toBe(false)
    expect(isReauthRequired(undefined)).toBe(false)
  })
})
