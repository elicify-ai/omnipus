// itemRowsAdapter — generated wire rows to the ItemRows view data (FE1, epic
// #1094 landing 1, base 2.2 and Part 3). The only place the screens touch
// the generated PackageItemRow; ItemRows itself takes plain view props.
import type { components } from '@/lib/api/generated/openapi-types'
import type { ItemMessage, ItemRowData, SkippedData } from './ItemRows'
import type { ItemTense, PlaceRow } from './itemRowsText'

type PackageItemRow = components['schemas']['PackageItemRow']
type PreviewWarning = components['schemas']['PackageImportPreview']['warnings'][number]
type ResultWarning = components['schemas']['PackageImportResult']['warnings'][number]
type SkippedElement = components['schemas']['PackageImportPreview']['skipped_elements'][number]

/**
 * One row. Absent wire fields stay absent. The new name shows only for a
 * renamed row: the planned name before the import, the final name after it
 * (falling back to the planned one when the result has no final name).
 */
export function toItemRowData(row: PackageItemRow, tense: ItemTense): ItemRowData {
  const out: ItemRowData = { ref: row.ref, kindLabel: row.kind_label, name: row.name, action: row.action }
  if (row.owner !== undefined) out.owner = row.owner
  if (row.agent_kind !== undefined) out.agentKind = row.agent_kind
  if (row.renamed === true) {
    const renamedTo = tense === 'done' ? (row.final_name ?? row.proposed_name) : row.proposed_name
    if (renamedTo !== undefined) out.renamedTo = renamedTo
  }
  if (row.target_name !== undefined) out.targetName = row.target_name
  if (row.bytes !== undefined) out.bytes = row.bytes
  if (row.details !== undefined) out.details = row.details
  if (row.secret_names !== undefined) out.secretNames = row.secret_names
  if (row.required_by !== undefined) out.requiredBy = row.required_by
  return out
}

/**
 * The rows in arrival order. An agent's memory whose agent is not among the
 * rows belongs to a built-in agent: the server lets no other memory travel
 * without its owner.
 */
export function toItemRows(rows: PackageItemRow[] | undefined, tense: ItemTense): ItemRowData[] {
  const all = rows ?? []
  const refs = new Set(all.map((row) => row.ref))
  return all.map((row) => {
    const out = toItemRowData(row, tense)
    if (row.kind === 'agent_memory' && row.owner?.startsWith('agent:') && !refs.has(row.owner)) out.ownerBuiltIn = true
    return out
  })
}

/** The message with its own items named in the same line, so no named item is hidden. */
function messageText(message: string, items: string[] | undefined): string {
  if (!items || items.length === 0) return message
  return `${message.replace(/\.$/, '')}: ${items.join(', ')}.`
}

/** A warning with a ref goes under its row; without one (or with an empty ref) it is bundle-wide (GB-12). */
export function toItemMessages(warnings: Array<PreviewWarning | ResultWarning> | undefined): ItemMessage[] {
  return (warnings ?? []).map((w) => {
    const ref = 'ref' in w ? w.ref : undefined
    const text = messageText(w.message, w.items)
    return ref ? { ref, text } : { text }
  })
}

export function toSkippedData(skipped: SkippedElement[] | undefined): SkippedData[] {
  return (skipped ?? []).map((s) => ({ key: s.ref ?? `${s.type}:${s.source_id}`, name: s.name ?? s.source_id }))
}

/** The preview rows the lost-answer places are built from (base Part 3). */
export function toPlaceRows(rows: PackageItemRow[] | undefined): PlaceRow[] {
  return (rows ?? []).map((row) => {
    const out: PlaceRow = { ref: row.ref }
    if (row.open_target !== undefined) out.openTarget = row.open_target
    if (row.requires !== undefined) out.requires = row.requires
    return out
  })
}
