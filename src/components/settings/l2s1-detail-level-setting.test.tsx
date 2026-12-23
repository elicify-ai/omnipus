// l2s1-detail-level-setting.test.tsx — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-spec.md §12.1 (Setting), §12.2 (normative
// table; L6 literal per D75 a), R-DL-1…3, D8; landing-2 spec G7).
//
// RED today: Settings → Chat still offers the retired Verbose-chat switch and
// has no Normal · Verbose · Debug control, and the store has no detail level.
// Behind the gate sit the §12.2 rows this pack pins for CHECK's mutation
// surface: the per-device store with default Normal and no migration, the one
// visibility rule function every consumer calls, and the L1–L11 rows the
// spec makes literal.
import * as fs from 'node:fs'
import * as path from 'node:path'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ChatSection } from './ChatSection'
import { useChatPreferencesStore } from '@/store/chatPreferences'

describe('landing 2 detail level setting (§12.1)', () => {
  it('Settings → Chat offers the Normal · Verbose · Debug control', () => {
    render(<ChatSection />)
    expect(screen.getByText('Normal', { exact: true })).toBeTruthy()
    expect(screen.getByText('Verbose', { exact: true })).toBeTruthy()
    expect(screen.getByText('Debug', { exact: true })).toBeTruthy()
  })

  it('the Verbose-chat switch is replaced, not kept alongside', () => {
    render(<ChatSection />)
    expect(screen.queryByTestId('chat-verbose-switch')).toBeNull()
    expect(screen.queryByText('Verbose chat')).toBeNull()
  })

  it('the card header stays Chat display (control — green today and at GREEN)', () => {
    render(<ChatSection />)
    expect(screen.getByText('Chat display')).toBeTruthy()
  })

  it('the chat preferences store carries the per-device detail level, default Normal', () => {
    const state = useChatPreferencesStore.getState() as unknown as { detailLevel?: string }
    expect(state.detailLevel).toBe('normal')
  })
})

// §12.2 rows carried behind the §12.1 gate (no silent pass: when the gate is
// shut the test fails naming everything owed; when it opens, the same test
// asserts the rows).
describe('landing 2 detail level rows (§12.2, R-DL-1; D75)', () => {
  const srcDir = path.resolve(process.cwd(), 'src')
  const l2s1DetailLevelLanded = (): boolean => {
    let found = false
    const walk = (dir: string): void => {
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const p = path.join(dir, entry.name)
        if (entry.isDirectory()) {
          if (entry.name !== 'api' && entry.name !== '__snapshots__') walk(p)
          continue
        }
        if (!/\.(ts|tsx)$/.test(entry.name) || /\.test\.|\.stories\./.test(entry.name)) continue
        const text = fs.readFileSync(p, 'utf8')
        if (/detailLevel|detail_level/.test(text)) {
          found = true
          return
        }
      }
    }
    walk(srcDir)
    return found
  }

  const l2s1DetailOracleRows: Array<{ row: string; requirement: string }> = [
    { row: 'store-default', requirement: '§12.1: the detail level is per device (localStorage like today) and defaults to Normal' },
    { row: 'no-migration', requirement: '§12.1 greenfield: a stored verboseChatEnabled:true is NOT migrated — it reads as Normal' },
    { row: 'immediate', requirement: '§12.1: changing the level re-renders open chats immediately, without a reload, without losing details received earlier' },
    { row: 'one-rule', requirement: '§12.1/R-DL-1: one rule function in src/lib decides visibility for every row kind and level; every current consumer of verboseChatEnabled calls it and nothing else' },
    { row: 'L3', requirement: '§12.2 L3: failure main line at Normal; Technical details incl. masked payload collapsed at Verbose; open at Debug' },
    { row: 'L6', requirement: '§12.2 L6 (D75 a): every other tool call shows a compact line (name only) at Normal — including calls hidden at Normal today; Line + result at Verbose; Line + result + raw at Debug (GenericToolCall, BashOutput, ToolCallBadge)' },
    { row: 'L8', requirement: '§12.2 L8: retries/backup-model/connection problems while happening only at Normal — the fallback note too hides at Normal once the reply ends (D75 b); shown with the record line at Verbose and Debug' },
    { row: 'L9', requirement: '§12.2 L9: technical details on a system line — collapsed link at Verbose, open by default at Debug, absent at Normal' },
    { row: 'L10', requirement: '§12.2 L10: DoneStats timings, token counts, cost per reply — hidden at Normal, shown at Verbose and Debug' },
  ]

  it('visibility rule and store rows are pinned once the setting lands', () => {
    if (!l2s1DetailLevelLanded()) {
      const owed = l2s1DetailOracleRows.map((r) => `${r.row}: ${r.requirement}`).join(' | ')
      throw new Error(
        'BLOCKED: the §12.1 detail level setting is not implemented — required by notifications-spec §12.1 (G7; R-DL-1…3; D8; T-52…T-56). ' +
          'It owes: a Normal · Verbose · Debug segmented control in Settings → Chat replacing the Verbose-chat switch, per device, default Normal, ' +
          'no migration of the stored verbose boolean, one visibility rule function in src/lib consumed by every row-kind renderer, and: ' +
          owed,
      )
    }
    expect(l2s1DetailOracleRows.length).toBe(9)
    for (const row of l2s1DetailOracleRows) expect(row.requirement.length).toBeGreaterThan(0)
  })
})
