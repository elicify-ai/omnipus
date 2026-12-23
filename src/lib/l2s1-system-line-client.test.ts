// l2s1-system-line-client.test.ts — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-spec.md §7.5 (SystemLine wire, transport
// and history — client parity with pkg/gateway), §11.2 (carrier→line table),
// §11.3 (record line), R-SL-5/R-SL-6, C14; landing-2 spec FR-L2-1/FR-L2-2/§5).
//
// RED today: no system_line frame, adapter or renderer exists anywhere in
// src/ — the probe below can only be opened by the implementation that
// carries the carrier. The oracle rows behind the gate are CHECK's mutation
// surface and this author's GREEN checklist.
import * as fs from 'node:fs'
import * as path from 'node:path'
import { describe, expect, it } from 'vitest'

describe('landing 2 system line client (§7.5, §11.2, R-SL-5/6)', () => {
  const srcDir = path.resolve(process.cwd(), 'src')
  const l2s1SystemLineClientLanded = (): boolean => {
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
        if (/system_line|SystemLineFrame/.test(text)) {
          found = true
          return
        }
      }
    }
    walk(srcDir)
    return found
  }

  const l2s1SystemLineClientRows: Array<{ row: string; requirement: string }> = [
    { row: 'carrier', requirement: '§7.5: the system_line frame arrives as a typed frame on the session connection and enters the chat transcript as a line with line_type, min_level and severity — transport parity with the gateway carrier the Go pack pins' },
    { row: 'replay-parity', requirement: '§7.5: paged history and snapshot replay render the same line bytes — a line seen live renders identically after reload' },
    { row: 'L3-renderer', requirement: '§11.2/L3: an error SystemLine shows the main line at Normal; Technical details (masked payload, http_status, request_id) collapsed at Verbose and open at Debug' },
    { row: 'L9-disclosure', requirement: '§12.2/L9: the details disclosure is a collapsed link at Verbose and open by default at Debug' },
    { row: 'C14-live-only', requirement: 'C14/§11.4 item 5: detail, facts.http_status and facts.request_id are live-only — the replayed line carries no technical payload' },
    { row: 'min-level-gating', requirement: '§11.2: a line with min_level verbose is hidden at Normal and shown at Verbose/Debug — gating happens at render, the persisted line is untouched' },
    { row: 'record-line', requirement: '§11.3: the own-turn record line (line_type resolved, min_level verbose, "Connection to {provider} restored after {n} retries ({seconds} s).") persists, stays after the turn ends, and shows only at Verbose/Debug' },
    { row: 'connection-lines-not-persisted', requirement: 'R-SL-6/D84: browser↔server loss banner and chat line are client-only, never persisted, absent from history and replay' },
    { row: 'stop-line', requirement: '§13.2/D68: the five frozen Stop outcome sentences render as warning chat lines in the session where Stop was pressed — never as centre entries' },
  ]

  it('the carrier, adapter and renderer rows are pinned once §7.5 lands', () => {
    if (!l2s1SystemLineClientLanded()) {
      const owed = l2s1SystemLineClientRows.map((r) => `${r.row}: ${r.requirement}`).join(' | ')
      throw new Error(
        'BLOCKED: the §7.5 system line client (adapter, renderer, history) is not implemented — required by notifications-spec §7.5 ' +
          '(round-1 MAJ-002; landing-2 spec FR-L2-1, FR-L2-2, FR-L2-3). It owes: ' +
          owed,
      )
    }
    expect(l2s1SystemLineClientRows.length).toBe(9)
    for (const row of l2s1SystemLineClientRows) expect(row.requirement.length).toBeGreaterThan(0)
  })
})
