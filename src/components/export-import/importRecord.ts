// importRecord — the per-tab import record (spec "Per-tab import record").
//
// One record per browser tab, in session storage under
// `omnipus.exportImport.import`. It holds no bundle bytes, no password and no
// secret names: the staging ID, the phase, the chosen workspace, the time it
// was written, and after a success the result summary. It is evidence for
// reloads only and is never sent to the server. A record older than two hours
// is discarded on read.

import type { OutcomePlace } from './itemRowsText'

export const IMPORT_RECORD_KEY = 'omnipus.exportImport.import'
const MAX_AGE_MS = 2 * 60 * 60 * 1000

export type ImportRecordPhase = 'previewed' | 'apply_sent' | 'done'

export interface ImportRecordResult { // not-wire-format: per-tab session-storage summary of a finished import, never sent
  name: string
  new_id: string
  workspace_name: string
  activation: string
  /** How many agents were added; absent on a record written before B2 (one agent). */
  count?: number
  /** Distinct destinations of the added agents; absent on earlier tab records. */
  workspace_count?: number
}

export interface ImportRecord { // not-wire-format: per-tab session-storage reload evidence (spec "Per-tab import record"), never sent
  staging_id: string
  phase: ImportRecordPhase
  workspace_id?: string
  workspace_name?: string
  written_at: string
  result?: ImportRecordResult
  /** The places to check after a lost answer, stored when Import is pressed (base Part 3, GBR2-08). */
  places?: OutcomePlace[]
}

function storage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.sessionStorage
  } catch {
    return null
  }
}

const PHASES: readonly string[] = ['previewed', 'apply_sent', 'done']
const PLAIN_PLACES: readonly string[] = ['skills', 'mcp', 'workspaces', 'agents']

// One stored place: a known code and nothing else (no item names, ids or
// secrets, base Part 3); a team place may carry the workspace name.
function isPlace(value: unknown): value is OutcomePlace {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const entry = value as Record<string, unknown>
  const keys = Object.keys(entry)
  if (entry.place === 'team') {
    return keys.every((k) => k === 'place' || k === 'workspace') &&
      (entry.workspace === undefined || typeof entry.workspace === 'string')
  }
  return keys.length === 1 && typeof entry.place === 'string' && PLAIN_PLACES.includes(entry.place)
}

// Stored places that cannot all be read are dropped as a whole, so the page
// falls back to the generic text instead of naming half the places. An empty
// list reads as none.
function readPlaces(value: unknown): OutcomePlace[] | undefined {
  if (!Array.isArray(value) || value.length === 0 || !value.every(isPlace)) return undefined
  return value
}

export function readImportRecord(): ImportRecord | null {
  const store = storage()
  const raw = store?.getItem(IMPORT_RECORD_KEY)
  if (!raw) return null
  let parsed: Partial<ImportRecord>
  try {
    parsed = JSON.parse(raw) as Partial<ImportRecord>
  } catch {
    store?.removeItem(IMPORT_RECORD_KEY)
    return null
  }
  if (typeof parsed.staging_id !== 'string' || !PHASES.includes(String(parsed.phase))) {
    store?.removeItem(IMPORT_RECORD_KEY)
    return null
  }
  const writtenAt = Date.parse(String(parsed.written_at))
  if (Number.isNaN(writtenAt) || Date.now() - writtenAt > MAX_AGE_MS) {
    store?.removeItem(IMPORT_RECORD_KEY)
    return null
  }
  const { places: storedPlaces, ...rest } = parsed
  const places = readPlaces(storedPlaces)
  return (places ? { ...rest, places } : rest) as ImportRecord
}

export function writeImportRecord(record: Omit<ImportRecord, 'written_at'>): void {
  storage()?.setItem(IMPORT_RECORD_KEY, JSON.stringify({ ...record, written_at: new Date().toISOString() }))
}

/** Merges a change into the current record for the same staging ID; no record, no write. */
export function updateImportRecord(stagingId: string, patch: Partial<Omit<ImportRecord, 'staging_id' | 'written_at'>>): void {
  const current = readImportRecord()
  if (!current || current.staging_id !== stagingId) return
  const { written_at: _writtenAt, ...rest } = current
  void _writtenAt
  writeImportRecord({ ...rest, ...patch })
}

export function clearImportRecord(): void {
  storage()?.removeItem(IMPORT_RECORD_KEY)
}
