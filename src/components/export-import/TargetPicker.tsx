// TargetPicker — which existing item a Replace or Merge row acts on, when
// several match (FE1, epic #1094 landing 1; contract
// PackageItemRow.target_choices and PackageImportDecision; spec-b8 B8R-25,
// B8R-25a, screen text "Row, many matches"; base Part 3 "Target picker:
// Select, at most 20 choices plus Add as new").
//
// One Select per row with two or more choices. The choice is the person's
// decision {ref, action, target_id?}; the Confirm step replans with it and
// resets a choice the new plan no longer offers (announced here).
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import type { PackageImportDecision } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

export const TARGET_PICKER_TEXT = {
  manyMatches: (n: number, name: string) =>
    `${n} items are called ${name}. Choose which one to update, or add this one as new.`,
  addAsNew: 'Add as new',
  placeholder: 'Choose an item',
  reset: (name: string) => `The item you chose for ${name} no longer matches. Choose again.`,
  groupLabel: (name: string) => `Which ${name} to update`,
} as const

/** The Select value for "Add as new" (Radix refuses an empty value). */
export const ADD_AS_NEW_VALUE = '__add_as_new__'

/** The rows the person must choose for: two or more existing items match. */
export function rowsWithChoices(rows: PackageItemRow[] | undefined): PackageItemRow[] {
  return (rows ?? []).filter((row) => (row.target_choices?.length ?? 0) > 1)
}

/** The decision a picker value stands for in the given mode. */
export function decisionFor(row: PackageItemRow, value: string, mode: 'replace' | 'merge'): PackageImportDecision {
  return value === ADD_AS_NEW_VALUE ? { ref: row.ref, action: 'add' } : { ref: row.ref, action: mode, target_id: value }
}

/**
 * The refs whose chosen target the plan no longer offers: the row is gone, or
 * its choices (or its single target) no longer hold the chosen ID.
 */
export function staleDecisionRefs(
  decisions: Record<string, PackageImportDecision>,
  rows: PackageItemRow[] | undefined,
): string[] {
  const byRef = new Map((rows ?? []).map((row) => [row.ref, row]))
  return Object.values(decisions)
    .filter((d) => {
      if (d.target_id === undefined) return !byRef.has(d.ref)
      const row = byRef.get(d.ref)
      if (!row) return true
      if (row.target_choices && row.target_choices.length > 0) return !row.target_choices.some((c) => c.id === d.target_id)
      return row.target_id !== d.target_id
    })
    .map((d) => d.ref)
}

export interface TargetPickerProps {
  rows: PackageItemRow[]
  decisions: Record<string, PackageImportDecision>
  resetRefs: readonly string[]
  onChoose: (row: PackageItemRow, value: string) => void
  disabled?: boolean
}

export function TargetPicker({ rows, decisions, resetRefs, onChoose, disabled }: TargetPickerProps) {
  if (rows.length === 0) return null
  return (
    <div className="flex flex-col gap-[var(--space-3)]">
      {rows.map((row) => {
        const choices = row.target_choices ?? []
        const decision = decisions[row.ref]
        const value = decision ? (decision.action === 'add' ? ADD_AS_NEW_VALUE : (decision.target_id ?? undefined)) : undefined
        const id = `import-target-${row.ref}`
        return (
          <div key={row.ref} role="group" aria-label={TARGET_PICKER_TEXT.groupLabel(row.name)} className="flex flex-col gap-[var(--space-1)]">
            <Label htmlFor={id}>{TARGET_PICKER_TEXT.manyMatches(choices.length, row.name)}</Label>
            <Select value={value} onValueChange={(next) => onChoose(row, next)} disabled={disabled}>
              <SelectTrigger id={id}>
                <SelectValue placeholder={TARGET_PICKER_TEXT.placeholder} />
              </SelectTrigger>
              <SelectContent>
                {choices.map((choice) => (
                  <SelectItem key={choice.id} value={choice.id}>
                    {`${choice.name} · ${choice.id}`}
                  </SelectItem>
                ))}
                <SelectItem value={ADD_AS_NEW_VALUE}>{TARGET_PICKER_TEXT.addAsNew}</SelectItem>
              </SelectContent>
            </Select>
            {resetRefs.includes(row.ref) && (
              <p aria-live="polite" className="text-[length:var(--type-caption-size)] text-[var(--color-warning)]">
                {TARGET_PICKER_TEXT.reset(row.name)}
              </p>
            )}
          </div>
        )
      })}
    </div>
  )
}
