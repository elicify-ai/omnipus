/**
 * qa-undo-warnings.test.tsx — independent test author (qa-lead), row U10.
 * NEW FILE.
 *
 * Oracle (row U10, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - CA ruling 70 point 2 (rulings file line 214): PackageImportUndoResult
 *   gains an optional warnings array with the apply item shape, used for
 *   audit_off and audit_failed — "audit off must be visible" at the moment of
 *   the change; showing them on the Undo outcome is that ruling's purpose.
 * - CA ruling 80 G5 (line 263): "already required … showing them on the Undo
 *   outcome is that ruling's purpose". The warnings are shown with the server
 *   text; wording (a voice-check item) is not bound here — the server's own
 *   message string is asserted verbatim, which is wording-proof.
 * - CA ruling 99 (line 359): on a successful audited undo the warnings array
 *   is absent or empty and contains neither code — so with no warnings, no
 *   audit warning text appears.
 *
 * RED on 9a915d3e8: ImportUndoOutcome never renders result.warnings. Expected
 * to fail today; turns green when FE1 renders the warnings.
 */

import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { PackageImportUndoResult } from '@/lib/api/packages'
import { ImportUndoOutcome } from '../ImportResultStep'

const AUDIT_OFF_MESSAGE = 'Audit logging is switched off, so nothing was written to the audit log.'
const AUDIT_FAILED_MESSAGE = 'Audit logging was on, but the audit entry could not be written.'

function makeResult(warnings?: PackageImportUndoResult['warnings']): PackageImportUndoResult {
  return {
    staging_id: 'st-1',
    warnings,
    removed_items: [],
    kept_items: [{ ref: 'agent:w1', kind: 'agent', name: 'Writer', reason: 'changed_since_import' }],
  }
}

function mount(result: PackageImportUndoResult) {
  render(<ImportUndoOutcome result={result} onStartOver={vi.fn()} />)
}

describe('U10: the undo outcome shows the answer warnings with the server text', () => {
  it('shows an audit_off warning with the server message', () => {
    mount(makeResult([{ code: 'audit_off', message: AUDIT_OFF_MESSAGE }]))
    expect(screen.getByText(AUDIT_OFF_MESSAGE)).toBeInTheDocument()
  })

  it('shows an audit_failed warning with the server message', () => {
    mount(makeResult([{ code: 'audit_failed', message: AUDIT_FAILED_MESSAGE }]))
    expect(screen.getByText(AUDIT_FAILED_MESSAGE)).toBeInTheDocument()
  })

  it('shows no audit warning when the answer carries no warnings (ruling 99)', () => {
    mount(makeResult(undefined))
    expect(screen.queryByText(AUDIT_OFF_MESSAGE)).not.toBeInTheDocument()
    expect(screen.queryByText(AUDIT_FAILED_MESSAGE)).not.toBeInTheDocument()
  })
})
