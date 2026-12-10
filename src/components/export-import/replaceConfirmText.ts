// The Replace confirmation: one sentence and one button that name the mode,
// the items and the overwrites together (FE1, epic #1094 landing 1; wireframe
// v2.6 "Confirmation", approved by the founder 4 Dec 09:49Z; security review
// condition 3).
import type { components } from '@/lib/api/generated/openapi-types'
import { overwriteCount } from './overwriteWarningText'

type PackageItemRow = components['schemas']['PackageItemRow']

export interface ReplaceTotals {
  replaced: number
  added: number
  overwritten: number
}

/** What the Replace plan does: items replaced, items added, and every replaced row's full overwrite number. */
export function replaceTotals(rows: readonly PackageItemRow[]): ReplaceTotals {
  let replaced = 0
  let added = 0
  let overwritten = 0
  for (const row of rows) {
    if (row.action === 'add') added += 1
    if (row.action !== 'replace') continue
    replaced += 1
    overwritten += overwriteCount(row.overwrites ?? [], row.overwrite_count)
  }
  return { replaced, added, overwritten }
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** v2.6: "Replace changes 3 items you have to match the file, adds 1, and overwrites 14 work files." */
export function replaceConfirmSentence({ replaced, added, overwritten }: ReplaceTotals): string {
  if (replaced === 0) return ''
  const head = `Replace changes ${plural(replaced, 'item', 'items')} you have to match the file`
  const adds = added > 0 ? `adds ${added}` : ''
  const overwrites = overwritten > 0 ? `overwrites ${plural(overwritten, 'work file', 'work files')}` : ''
  if (adds && overwrites) return `${head}, ${adds}, and ${overwrites}.`
  if (adds || overwrites) return `${head} and ${adds || overwrites}.`
  return `${head}.`
}

/** v2.6: "Replace 3, add 1 and overwrite 14 files"; "Import" when nothing is replaced. */
export function replaceButtonLabel({ replaced, added, overwritten }: ReplaceTotals): string {
  if (replaced === 0) return 'Import'
  const parts = [`Replace ${replaced}`]
  if (added > 0) parts.push(`add ${added}`)
  if (overwritten > 0) parts.push(`overwrite ${plural(overwritten, 'file', 'files')}`)
  if (parts.length === 1) return parts[0] as string
  return `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`
}
