// fileSearchFilters — the pure half of the Library search filters (#2205,
// docs/internal/specs/library-search-2205-spec.md sections 3.3, 11, 15.5, 15.6).
//
// Everything here is deterministic and free of React: the filter state shape,
// the presets (D-3), the conversion of presets and custom ranges into instants
// (D-1, D-4), the size bounds (D-2, D-3), the request fields sent to the
// files-search endpoint, and every sentence the bar shows about filters
// (summary line, empty states, left-out line, skip-line parts, trigger names).
//
// Date rules (D-4): calendar arithmetic in the browser's local time zone.
// "Today" starts at 00:00 today; "Last N days" starts at 00:00 on the day N-1
// days before today; "Last 12 months" starts at 00:00 on the same calendar day
// one year earlier, clamped to the last valid day of that month (29 Feb ->
// 28 Feb). Day boundaries come from the Date constructor's own calendar
// normalisation (new Date(y, m, d - 6)), never from multiples of 24 hours, so
// clock-change days are exact. A custom range runs from the From day at 00:00
// (on or after) to the day after To at 00:00 (strictly before, D-1).

import type { components } from '@/lib/api/generated/openapi-types'

type FileSearchRequest = components['schemas']['FileSearchRequest']

/** One of the seven generated `file_types` values. */
export type FileTypeId = NonNullable<FileSearchRequest['file_types']>[number]

/** Screen labels for the seven generated enum values (no extensions shown).
 *  A Record keyed by the generated union, so a value added to the contract
 *  without a label fails the type check. Key order is the menu order. */
const FILE_TYPE_LABELS: Record<FileTypeId, string> = {
  documents: 'Documents',
  spreadsheets: 'Spreadsheets',
  slides: 'Slides',
  pdfs: 'PDFs',
  images: 'Images',
  code: 'Code',
  other: 'Other',
}

/** The seven type ids in menu (and request) order. */
export const FILE_TYPE_IDS = Object.keys(FILE_TYPE_LABELS) as FileTypeId[]

export function typeLabel(id: FileTypeId): string {
  return FILE_TYPE_LABELS[id]
}

export type DatePresetId = 'today' | 'last7days' | 'last30days' | 'last12months'

/** A custom range in local calendar days, `YYYY-MM-DD`; either side may be
 *  missing, never both (the range dialog refuses a blank draft). */
export interface CustomDateRange {
  from?: string
  to?: string
}

export type DateFilter = { preset: DatePresetId; from?: never; to?: never } | (CustomDateRange & { preset?: never })

export type SizePresetId = 'under100kb' | '100kb1mb' | '1mb10mb' | '10mb100mb' | '100mbup'

/** The filter state the search bar keeps (D-13: survives typing, folder moves
 *  and preview; reset when the Library panel closes). Absent = not set. */
export interface FileSearchFilters {
  types?: FileTypeId[]
  modified?: DateFilter
  created?: DateFilter
  size?: SizePresetId
}

export const NO_FILTERS: FileSearchFilters = Object.freeze({}) as FileSearchFilters

// ── Presets (D-3) ────────────────────────────────────────────────────────────

/** Menu labels of the date presets, in menu order (D-3). */
export const DATE_PRESET_OPTIONS: readonly { value: DatePresetId; label: string }[] = [
  { value: 'today', label: 'Today' },
  { value: 'last7days', label: 'Last 7 days' },
  { value: 'last30days', label: 'Last 30 days' },
  { value: 'last12months', label: 'Last 12 months' },
]

/** Menu label of the custom-range entry; choosing it opens the range dialog. */
export const CUSTOM_RANGE_LABEL = 'Custom range…'

/** Menu labels of the size presets, in menu order (D-3). */
export const SIZE_PRESET_OPTIONS: readonly { value: SizePresetId; label: string }[] = [
  { value: 'under100kb', label: 'Under 100 KB' },
  { value: '100kb1mb', label: '100 KB – 1 MB' },
  { value: '1mb10mb', label: '1 – 10 MB' },
  { value: '10mb100mb', label: '10 – 100 MB' },
  { value: '100mbup', label: '100 MB and up' },
]

const KB = 1024
const MB = 1024 * KB

/** Inclusive byte bounds of a size preset (D-2, D-3; 1 KB = 1,024 bytes).
 *  `max` is undefined for the open-ended top preset. */
export function sizePresetBounds(preset: SizePresetId): { min: number; max: number | undefined } {
  switch (preset) {
    case 'under100kb':
      return { min: 0, max: 100 * KB - 1 }
    case '100kb1mb':
      return { min: 100 * KB, max: MB - 1 }
    case '1mb10mb':
      return { min: MB, max: 10 * MB - 1 }
    case '10mb100mb':
      return { min: 10 * MB, max: 100 * MB - 1 }
    case '100mbup':
      return { min: 100 * MB, max: undefined }
  }
}

// ── Instants (D-1, D-4) ──────────────────────────────────────────────────────

/** The start instant of a date preset, resolved against `now` in local time. */
export function resolveDatePreset(preset: DatePresetId, now: Date): { from: Date } {
  const y = now.getFullYear()
  const m = now.getMonth()
  const d = now.getDate()
  switch (preset) {
    case 'today':
      return { from: new Date(y, m, d) }
    case 'last7days':
      return { from: new Date(y, m, d - 6) }
    case 'last30days':
      return { from: new Date(y, m, d - 29) }
    case 'last12months': {
      // Day 0 of the following month is the last day of this one.
      const lastDayOfMonthAYearAgo = new Date(y - 1, m + 1, 0).getDate()
      return { from: new Date(y - 1, m, Math.min(d, lastDayOfMonthAYearAgo)) }
    }
  }
}

const DAY_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/

/** Parses a `YYYY-MM-DD` local calendar day; throws on anything else, so a
 *  malformed value can never silently widen a search. */
function parseLocalDay(day: string): { y: number; m: number; d: number } {
  const match = DAY_PATTERN.exec(day)
  if (match === null) throw new RangeError(`not a YYYY-MM-DD day: ${day}`)
  const y = Number(match[1])
  const m = Number(match[2]) - 1
  const d = Number(match[3])
  const probe = new Date(y, m, d)
  if (probe.getFullYear() !== y || probe.getMonth() !== m || probe.getDate() !== d) {
    throw new RangeError(`not a calendar day: ${day}`)
  }
  return { y, m, d }
}

/** Formats a Date's local calendar day as `YYYY-MM-DD`. */
export function toLocalDay(date: Date): string {
  const y = String(date.getFullYear()).padStart(4, '0')
  const m = String(date.getMonth() + 1).padStart(2, '0')
  const d = String(date.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

/** 00:00 local on a `YYYY-MM-DD` day. */
export function localDayStart(day: string): Date {
  const { y, m, d } = parseLocalDay(day)
  return new Date(y, m, d)
}

/** The instants of a custom range: From day 00:00 (on or after) and the day
 *  after To at 00:00 (strictly before). A missing side has no bound. */
export function resolveCustomRange(range: { from: string; to: string }): { from: Date; to: Date }
export function resolveCustomRange(range: { from: string; to?: undefined }): { from: Date; to: undefined }
export function resolveCustomRange(range: { from?: undefined; to: string }): { from: undefined; to: Date }
export function resolveCustomRange(range: CustomDateRange): { from: Date | undefined; to: Date | undefined }
export function resolveCustomRange(range: CustomDateRange): { from: Date | undefined; to: Date | undefined } {
  const from = range.from === undefined ? undefined : localDayStart(range.from)
  let to: Date | undefined
  if (range.to !== undefined) {
    const { y, m, d } = parseLocalDay(range.to)
    to = new Date(y, m, d + 1)
  }
  return { from, to }
}

/** True when the custom range's From day is after its To day (both set). */
export function isInvertedRange(range: CustomDateRange): boolean {
  if (range.from === undefined || range.to === undefined) return false
  return localDayStart(range.from).getTime() > localDayStart(range.to).getTime()
}

function resolveDateFilter(filter: DateFilter, now: Date): { after: Date | undefined; before: Date | undefined } {
  if (filter.preset !== undefined) return { after: resolveDatePreset(filter.preset, now).from, before: undefined }
  const { from, to } = resolveCustomRange(filter)
  return { after: from, before: to }
}

// ── Request fields ───────────────────────────────────────────────────────────

/** The filter half of a FileSearchRequest. Only set filters appear. */
export type FileSearchFilterFields = Pick<
  FileSearchRequest,
  | 'file_types'
  | 'modified_after'
  | 'modified_before'
  | 'created_after'
  | 'created_before'
  | 'min_size_bytes'
  | 'max_size_bytes'
>

export function hasAnyFilter(filters: FileSearchFilters): boolean {
  return (
    (filters.types !== undefined && filters.types.length > 0) ||
    filters.modified !== undefined ||
    filters.created !== undefined ||
    filters.size !== undefined
  )
}

/** True when a Created filter is set — the response then carries
 *  `files_without_created_date` and hits carry `created_at`. */
export function hasCreatedFilter(filters: FileSearchFilters): boolean {
  return filters.created !== undefined
}

/** Resolves the filters into request fields against ONE clock reading. The
 *  caller resolves once per logical request and reuses the result for that
 *  request's retry (D-4), so a retry across midnight keeps its instants. */
export function filtersToRequestFields(filters: FileSearchFilters, now: Date): FileSearchFilterFields {
  const fields: FileSearchFilterFields = {}
  if (filters.types !== undefined && filters.types.length > 0) {
    fields.file_types = FILE_TYPE_IDS.filter((id) => filters.types?.includes(id))
  }
  if (filters.modified !== undefined) {
    const { after, before } = resolveDateFilter(filters.modified, now)
    if (after !== undefined) fields.modified_after = after.toISOString()
    if (before !== undefined) fields.modified_before = before.toISOString()
  }
  if (filters.created !== undefined) {
    const { after, before } = resolveDateFilter(filters.created, now)
    if (after !== undefined) fields.created_after = after.toISOString()
    if (before !== undefined) fields.created_before = before.toISOString()
  }
  if (filters.size !== undefined) {
    const { min, max } = sizePresetBounds(filters.size)
    fields.min_size_bytes = min
    if (max !== undefined) fields.max_size_bytes = max
  }
  return fields
}

/** A stable identity for a filter state (type order does not matter). */
export function filtersKey(filters: FileSearchFilters): string {
  return JSON.stringify([
    filters.types === undefined ? [] : FILE_TYPE_IDS.filter((id) => filters.types?.includes(id)),
    filters.modified ?? null,
    filters.created ?? null,
    filters.size ?? null,
  ])
}

// ── Wording (15.6, 10.1) ─────────────────────────────────────────────────────

/** A custom day in the browser locale's medium date format (15.6). */
function mediumDay(day: string): string {
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format(localDayStart(day))
}

const DATE_PRESET_PHRASE: Record<DatePresetId, string> = {
  today: 'today',
  last7days: 'in the last 7 days',
  last30days: 'in the last 30 days',
  last12months: 'in the last 12 months',
}

const SIZE_PHRASE: Record<SizePresetId, string> = {
  under100kb: 'under 100 KB',
  '100kb1mb': '100 KB–1 MB',
  '1mb10mb': '1–10 MB',
  '10mb100mb': '10–100 MB',
  '100mbup': '100 MB and up',
}

function datePhrase(verb: 'modified' | 'created', filter: DateFilter): string {
  if (filter.preset !== undefined) return `${verb} ${DATE_PRESET_PHRASE[filter.preset]}`
  if (filter.from !== undefined && filter.to !== undefined) {
    return `${verb} from ${mediumDay(filter.from)} to ${mediumDay(filter.to)}`
  }
  if (filter.from !== undefined) return `${verb} from ${mediumDay(filter.from)}`
  if (filter.to !== undefined) return `${verb} until ${mediumDay(filter.to)}`
  return ''
}

export function sizePhrase(preset: SizePresetId): string {
  return SIZE_PHRASE[preset]
}

/** The summary line's filter phrases, in the order type, modified, created,
 *  size; type names joined with ", " into one phrase (15.6). */
export function filterPhrases(filters: FileSearchFilters): string[] {
  const phrases: string[] = []
  if (filters.types !== undefined && filters.types.length > 0) {
    phrases.push(FILE_TYPE_IDS.filter((id) => filters.types?.includes(id)).map(typeLabel).join(', '))
  }
  if (filters.modified !== undefined) {
    const phrase = datePhrase('modified', filters.modified)
    if (phrase !== '') phrases.push(phrase)
  }
  if (filters.created !== undefined) {
    const phrase = datePhrase('created', filters.created)
    if (phrase !== '') phrases.push(phrase)
  }
  if (filters.size !== undefined) phrases.push(SIZE_PHRASE[filters.size])
  return phrases
}

/** The summary line for a filtered request (15.6). Empty when no filter is
 *  set — the bar then keeps its existing, unfiltered line. */
export function summaryLine({ words, folder, phrases }: { words?: string; folder: string; phrases: string[] }): string {
  if (phrases.length === 0) return ''
  const filters = phrases.join(', ')
  if (words !== undefined && words !== '') {
    return `Searching “${words}” under “${folder}” — ${filters}. Only files are shown.`
  }
  return `Listing files under “${folder}” — ${filters}. Only files are shown.`
}

/** The left-out line under a Created filter (15.6, D-15). */
export function leftOutLine(count: number): string {
  if (count === 1) return '1 file has no creation date and was left out.'
  return `${count.toLocaleString('en-US')} files have no creation date and were left out.`
}

/** The two filter parts of the skip line, each only when above zero (15.6). */
export function skipLineParts({ filteredType, filteredMetadata }: { filteredType: number; filteredMetadata: number }): string[] {
  const parts: string[] = []
  if (filteredType > 0) parts.push(`${filteredType.toLocaleString('en-US')} outside the type filter`)
  if (filteredMetadata > 0) parts.push(`${filteredMetadata.toLocaleString('en-US')} outside the date or size filters`)
  return parts
}

/** Empty state: words and filters, no hits (10.1). */
export function emptyWithFiltersSentence(words: string): string {
  return `No results for “${words}” with these filters.`
}

/** Empty state: filters alone, no hits (10.1). */
export function noFilesMatchFiltersSentence(folder: string): string {
  return `No files under “${folder}” match these filters.`
}

// ── Filter triggers (section 11, BS-4) ───────────────────────────────────────

/** Visible label of the Type trigger: "Type", one name, or the first name
 *  and "+N" (US-1 AS-5, BS-4). */
export function typeTriggerLabel(types: readonly FileTypeId[]): string {
  const chosen = FILE_TYPE_IDS.filter((id) => types.includes(id))
  if (chosen.length === 0) return 'Type'
  const first = typeLabel(chosen[0] as FileTypeId)
  return chosen.length === 1 ? first : `${first} +${chosen.length - 1}`
}

/** Accessible name of the Type trigger, naming every chosen type (section 11). */
export function typeTriggerName(types: readonly FileTypeId[]): string {
  const chosen = FILE_TYPE_IDS.filter((id) => types.includes(id))
  return `Type filter: ${chosen.length === 0 ? 'any type' : chosen.map(typeLabel).join(', ')}`
}

function datePresetLabel(preset: DatePresetId): string {
  return DATE_PRESET_OPTIONS.find((o) => o.value === preset)?.label ?? preset
}

function customRangeShort(range: CustomDateRange): string {
  if (range.from !== undefined && range.to !== undefined) return `${mediumDay(range.from)} – ${mediumDay(range.to)}`
  if (range.from !== undefined) return `from ${mediumDay(range.from)}`
  if (range.to !== undefined) return `until ${mediumDay(range.to)}`
  return ''
}

/** Visible label of a Modified/Created trigger. */
export function dateTriggerLabel(verb: 'modified' | 'created', filter: DateFilter | undefined): string {
  const title = verb === 'modified' ? 'Modified' : 'Created'
  if (filter === undefined) return title
  if (filter.preset !== undefined) return `${title}: ${datePresetLabel(filter.preset)}`
  return `${title}: ${customRangeShort(filter)}`
}

/** Accessible name of a Modified/Created trigger (section 11): "Modified
 *  filter: any time", "Modified filter: last 7 days", or, for a custom range,
 *  the summary phrase ("Modified filter: modified from … to …"). */
export function dateTriggerName(verb: 'modified' | 'created', filter: DateFilter | undefined): string {
  const title = verb === 'modified' ? 'Modified filter' : 'Created filter'
  if (filter === undefined) return `${title}: any time`
  if (filter.preset !== undefined) return `${title}: ${datePresetLabel(filter.preset).toLowerCase()}`
  return `${title}: ${datePhrase(verb, filter)}`
}

/** Visible label of the Size trigger. */
export function sizeTriggerLabel(preset: SizePresetId | undefined): string {
  if (preset === undefined) return 'Size'
  return SIZE_PRESET_OPTIONS.find((o) => o.value === preset)?.label ?? 'Size'
}

/** Accessible name of the Size trigger (section 11). */
export function sizeTriggerName(preset: SizePresetId | undefined): string {
  return `Size filter: ${preset === undefined ? 'any size' : SIZE_PHRASE[preset]}`
}
