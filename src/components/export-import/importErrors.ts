// Import-side texts for the error codes the frozen contract adds in #1094
// (fa036745b). FE1 spreads `importErrorText` into `packageErrorText`
// (src/lib/api/packages.ts), so a code has one text in one table; the codes
// here are only codes that table does not hold yet (lead Q2 A, 3 Dec 2026).
//
// Sources: spec-b8-replace-merge-undo.md UI text table, spec-base.md Part 3,
// spec-large-files-jobs.md UI text table. Codes with no text in the specs
// (target_ambiguous, target_not_allowed, import_not_found,
// import_already_undone, insufficient_disk on apply, not_built) carry FE2
// wording written to the omnipus-voice rules, named in the FE2 report.

import { isApiError } from '@/lib/api'

const CHANGED_SINCE_PREVIEW = 'Something changed since your preview. Check it again.'

export const importErrorText: Readonly<Record<string, string>> = {
  reauth_required: 'The password was not accepted. Nothing was changed. Type it again to continue.',
  plan_digest_mismatch: CHANGED_SINCE_PREVIEW,
  plan_digest_required: CHANGED_SINCE_PREVIEW,
  target_ambiguous:
    'An item in this bundle matches more than one item here. Choose which one to update, or add it as new.',
  target_not_allowed:
    "An item you chose to update can't be updated by this import. Choose another one, or add it as new.",
  target_changed:
    'An item was changed while the import ran, so the import stopped. Everything it had done was undone.',
  payload_changed: 'A file in this bundle changed after it was checked. Nothing was applied. Upload the bundle again.',
  insufficient_disk: 'There is not enough free space on this computer. Free up space, then try again.',
  import_not_found: 'This import can no longer be undone. Undo is offered for 7 days after an import.',
  import_already_undone: 'This import was already undone.',
  not_built: 'This version of Omnipus cannot do this yet.',
}

/**
 * The codes the page treats as "refused before any write" (spec-base GBR2-09,
 * Part 3): back to Confirm or Mode, the staged upload still usable, never an
 * automatic resend.
 */
export const REFUSED_BEFORE_WRITE_CODES: readonly string[] = [
  'reauth_required',
  'plan_digest_required',
  'plan_digest_mismatch',
  'target_ambiguous',
  'target_not_allowed',
]

const ROLLBACK_DEFERRED = 'The import did not finish. Omnipus will undo it the next time it starts.'

// "512.0 MB", "3.0 GB": sizes in the disk-space texts.
function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`
}

function byteCount(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : undefined
}

function nonEmpty(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined
}

/**
 * The text for a code of this file, filled from the error's `details` where
 * the spec text names a value. Undefined for a code this file does not own,
 * so the caller falls back to `packageErrorText`.
 */
export function importErrorTextFor(
  code: string,
  details: Record<string, unknown> = {},
  side: 'upload' | 'apply' = 'apply',
): string | undefined {
  if (code === 'import_rollback_incomplete') return details.deferred === true ? ROLLBACK_DEFERRED : undefined
  if (code === 'insufficient_disk') {
    const needed = byteCount(details.needed_bytes)
    const free = byteCount(details.free_bytes)
    if (needed === undefined || free === undefined) return importErrorText.insufficient_disk
    const what = side === 'upload' ? 'unpack' : 'import'
    return `There is not enough free space on this computer to ${what} this bundle. It needs about ${sizeText(needed)}; ${sizeText(free)} is free. Free up space, then try again.`
  }
  if (code === 'payload_changed') {
    const file = nonEmpty(details.file)
    if (file) {
      return `A file in this bundle changed after it was checked (${file}). Nothing was applied. Upload the bundle again.`
    }
  }
  if (code === 'target_changed') {
    const target = nonEmpty(details.target)
    if (target) {
      return `${target} was changed while the import ran, so the import stopped. Everything it had done was undone.`
    }
  }
  return Object.prototype.hasOwnProperty.call(importErrorText, code) ? importErrorText[code] : undefined
}

/**
 * True only for the coded password refusal on apply or undo (403
 * reauth_required). An uncoded 403 (a proxy answer) or a CSRF 403 is not one.
 */
export function isReauthRefusal(err: unknown): boolean {
  return isApiError(err) && err.status === 403 && err.code === 'reauth_required'
}
