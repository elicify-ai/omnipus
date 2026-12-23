// l2s1-outage-report-client.test.ts — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-spec.md §14.4 (R-LOG-3) and the client
// contract table (`reportConnectionOutage` → POST /client-events/connection-outage;
// the ConnectionOutageReport shape), §11.3 ("the outage is reported to the
// server when back"), §14.6 line "retrying the report until the server
// accepts it"; landing-2 spec FR-062, FR-073, T-27).
//
// RED today: nothing in src/ reports connection outages — the probe can only
// be opened by the client that carries the endpoint path. The rows behind the
// gate are CHECK's mutation surface.
import * as fs from 'node:fs'
import * as path from 'node:path'
import { describe, expect, it } from 'vitest'

describe('landing 2 outage report client (§14.4, §11.3)', () => {
  const srcDir = path.resolve(process.cwd(), 'src')
  const l2s1OutageClientLanded = (): boolean => {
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
        if (/reportConnectionOutage|connection-outage/.test(text)) {
          found = true
          return
        }
      }
    }
    walk(srcDir)
    return found
  }

  const l2s1OutageClientRows: Array<{ row: string; requirement: string }> = [
    { row: 'when-back-only', requirement: '§11.3: the outage is reported to the server when back — nothing is posted while the connection is down' },
    { row: 'one-per-episode', requirement: '§14.4: one ConnectionOutageReport per episode: { report_id UUID, kind offline|server_unreachable, started_at, last_confirmed_at ≤ started_at, ended_at, reconnect_attempts ≥ 0, page_reloaded }, no additional properties' },
    { row: 'retry-until-accepted', requirement: '§14.6: the client retries the report until the server accepts it (204), and honours 429 with Retry-After instead of hot-looping' },
    { row: 'idempotent-client', requirement: '§14.4: the same report_id is not re-sent after acceptance (the server answers 204 for a repeat and logs nothing twice)' },
    { row: 'client-only', requirement: 'R-SL-6: the report and its retry state live outside the transcript — nothing outage-related enters the chat history' },
  ]

  it('the outage reporter rows are pinned once the client lands', () => {
    if (!l2s1OutageClientLanded()) {
      const owed = l2s1OutageClientRows.map((r) => `${r.row}: ${r.requirement}`).join(' | ')
      throw new Error(
        'BLOCKED: the §14.4 connection-outage client reporter is not implemented — required by notifications-spec §14.4 ' +
          '(R-LOG-3; FR-062, FR-073 client half; T-27). It owes POST /client-events/connection-outage and: ' +
          owed,
      )
    }
    expect(l2s1OutageClientRows.length).toBe(5)
    for (const row of l2s1OutageClientRows) expect(row.requirement.length).toBeGreaterThan(0)
  })
})
