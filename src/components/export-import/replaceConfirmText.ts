// The Replace confirmation: one sentence and one button that name the mode,
// the items and the overwrites together (FE1, epic #1094 landing 1; wireframe
// v2.6 "Confirmation", approved by the founder 4 Dec 09:49Z; security review
// condition 3). RED stub: written in the GREEN commit.
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

export interface ReplaceTotals {
  replaced: number
  added: number
  overwritten: number
}

export function replaceTotals(rows: readonly PackageItemRow[]): ReplaceTotals {
  void rows
  return { replaced: 0, added: 0, overwritten: 0 }
}

export function replaceConfirmSentence(totals: ReplaceTotals): string {
  void totals
  return ''
}

export function replaceButtonLabel(totals: ReplaceTotals): string {
  void totals
  return ''
}
