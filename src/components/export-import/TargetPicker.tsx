// TargetPicker — RED stub (FE1, epic #1094 landing 1; spec-b8 B8R-25a,
// "Row, many matches"; base Part 3 "Target picker: Select, at most 20 choices
// plus Add as new"). Not built yet: renders nothing.
import type { PackageImportDecision } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

export const TARGET_PICKER_TEXT = {
  manyMatches: (n: number, name: string) =>
    `${n} items are called ${name}. Choose which one to update, or add this one as new.`,
  addAsNew: 'Add as new',
  placeholder: 'Choose an item',
  reset: (name: string) => `The item you chose for ${name} is no longer here. Choose again.`,
  groupLabel: (name: string) => `Which ${name} to update`,
} as const

export interface TargetPickerProps {
  rows: PackageItemRow[]
  decisions: Record<string, PackageImportDecision>
  resetRefs: readonly string[]
  onChoose: (row: PackageItemRow, value: string) => void
  disabled?: boolean
}

export function TargetPicker(_props: TargetPickerProps) {
  return null
}
