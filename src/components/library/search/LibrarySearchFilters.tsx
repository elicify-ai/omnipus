// LibrarySearchFilters — the filter row under the Library search box in a
// plain folder or mount (#2205, library-search-2205-spec.md sections 10-12).
//
// Four catalogued FilterMenus (Type: multiple; Modified, Created, Size:
// single) and one catalogued Dialog for a custom date range (D-17). The row
// is controlled: the search bar owns the filter state (D-13) and decides when
// the row is shown (files mode only, D-12). Every word on screen comes from
// fileSearchFilters.ts.
//
// Range dialog contract (sections 10.2 and 11): the dialog edits a DRAFT and
// the applied range changes only on Apply; a blank draft disables Apply and
// shows a hint; an inverted draft is refused with an error on the To field
// (through the kit Field); Cancel, Close and Escape discard the draft; Apply,
// Cancel and Close all return focus to the trigger that opened the dialog.

import { useId, useRef, useState } from 'react'
import { FilterMenu, type FilterMenuOption } from '@/components/ui/filter-menu'
import { Button } from '@/components/ui/button'
import { DatePicker } from '@/components/ui/date-picker'
import { Field } from '@/components/ui/field'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  CUSTOM_RANGE_LABEL,
  DATE_PRESET_OPTIONS,
  FILE_TYPE_IDS,
  SIZE_PRESET_OPTIONS,
  dateTriggerLabel,
  dateTriggerName,
  hasAnyFilter,
  isInvertedRange,
  localDayStart,
  sizeTriggerLabel,
  sizeTriggerName,
  toLocalDay,
  typeLabel,
  typeTriggerLabel,
  typeTriggerName,
  type DateFilter,
  type DatePresetId,
  type FileSearchFilters,
  type FileTypeId,
  type SizePresetId,
} from './fileSearchFilters'

type DateTarget = 'modified' | 'created'

const CUSTOM = 'custom'

const TYPE_OPTIONS: readonly FilterMenuOption[] = FILE_TYPE_IDS.map((id) => ({ value: id, label: typeLabel(id) }))

const DATE_OPTIONS: readonly FilterMenuOption[] = [
  ...DATE_PRESET_OPTIONS.map((o) => ({ value: o.value, label: o.label })),
  { value: CUSTOM, label: CUSTOM_RANGE_LABEL },
]

const SIZE_OPTIONS: readonly FilterMenuOption[] = SIZE_PRESET_OPTIONS.map((o) => ({ value: o.value, label: o.label }))

const RANGE_HINT = 'Pick a start date, an end date, or both.'
const RANGE_INVERTED = 'The start date must be on or before the end date.'

function isDatePreset(value: string): value is DatePresetId {
  return DATE_PRESET_OPTIONS.some((o) => o.value === value)
}

function isSizePreset(value: string): value is SizePresetId {
  return SIZE_PRESET_OPTIONS.some((o) => o.value === value)
}

function isFileType(value: string): value is FileTypeId {
  return (FILE_TYPE_IDS as readonly string[]).includes(value)
}

/** The FilterMenu value for a date filter: null, a preset id, or "custom". */
function dateMenuValue(filter: DateFilter | undefined): string | null {
  if (filter === undefined) return null
  return filter.preset ?? CUSTOM
}

/** A copy of `filters` with one key set, or removed when `next` is undefined. */
function withFilter<K extends keyof FileSearchFilters>(
  filters: FileSearchFilters,
  key: K,
  next: FileSearchFilters[K] | undefined,
): FileSearchFilters {
  const copy: FileSearchFilters = { ...filters }
  if (next === undefined) delete copy[key]
  else copy[key] = next
  return copy
}

interface RangeDraft {
  from: Date | null
  to: Date | null
}

export interface LibrarySearchFiltersProps {
  value: FileSearchFilters
  onChange: (next: FileSearchFilters) => void
  /** Clears all four filters (the row's "Clear filters" button). */
  onClearAll: () => void
}

export function LibrarySearchFilters({ value, onChange, onClearAll }: LibrarySearchFiltersProps) {
  const rowRef = useRef<HTMLDivElement>(null)
  const [rangeTarget, setRangeTarget] = useState<DateTarget | null>(null)
  // The target survives the dialog's close so focus can return to its
  // trigger after rangeTarget has already been reset.
  const lastRangeTargetRef = useRef<DateTarget>('modified')
  const [draft, setDraft] = useState<RangeDraft>({ from: null, to: null })
  const [draftError, setDraftError] = useState<string | null>(null)

  const types = value.types ?? []

  function openRange(target: DateTarget) {
    const applied = value[target]
    const custom = applied !== undefined && applied.preset === undefined ? applied : undefined
    setDraft({
      from: custom?.from !== undefined ? localDayStart(custom.from) : null,
      to: custom?.to !== undefined ? localDayStart(custom.to) : null,
    })
    setDraftError(null)
    lastRangeTargetRef.current = target
    setRangeTarget(target)
  }

  function onDateMenu(target: DateTarget, next: string | null) {
    if (next === null) onChange(withFilter(value, target, undefined))
    else if (next === CUSTOM) openRange(target)
    else if (isDatePreset(next)) onChange(withFilter(value, target, { preset: next }))
  }

  function updateDraft(next: RangeDraft) {
    setDraft(next)
    setDraftError(null)
  }

  function applyRange() {
    if (rangeTarget === null) return
    const range = {
      ...(draft.from !== null ? { from: toLocalDay(draft.from) } : {}),
      ...(draft.to !== null ? { to: toLocalDay(draft.to) } : {}),
    }
    if (range.from === undefined && range.to === undefined) return
    if (isInvertedRange(range)) {
      setDraftError(RANGE_INVERTED)
      return
    }
    onChange(withFilter(value, rangeTarget, range))
    setRangeTarget(null)
  }

  function focusTrigger(target: DateTarget) {
    rowRef.current
      ?.querySelector<HTMLElement>(`[data-testid="library-search-filter-${target}"] button`)
      ?.focus()
  }

  const verbTitle = lastRangeTargetRef.current === 'modified' ? 'Modified' : 'Created'

  return (
    <div
      ref={rowRef}
      role="group"
      aria-label="Search filters"
      data-testid="library-search-file-filters"
      className="flex flex-wrap items-center gap-x-[var(--space-1)] gap-y-[var(--space-0-5)]"
    >
      <FilterMenu
        mode="multiple"
        label={typeTriggerLabel(types)}
        aria-label={typeTriggerName(types)}
        options={TYPE_OPTIONS}
        value={types}
        onChange={(next) => {
          const chosen = FILE_TYPE_IDS.filter((id) => next.some((v) => isFileType(v) && v === id))
          onChange(withFilter(value, 'types', chosen.length > 0 ? chosen : undefined))
        }}
        data-testid="library-search-filter-type"
      />
      {(['modified', 'created'] as const).map((target) => (
        <FilterMenu
          key={target}
          mode="single"
          label={dateTriggerLabel(target, value[target])}
          aria-label={dateTriggerName(target, value[target])}
          options={DATE_OPTIONS}
          value={dateMenuValue(value[target])}
          clearLabel="Any time"
          onChange={(next) => onDateMenu(target, next)}
          data-testid={`library-search-filter-${target}`}
        />
      ))}
      <FilterMenu
        mode="single"
        label={sizeTriggerLabel(value.size)}
        aria-label={sizeTriggerName(value.size)}
        options={SIZE_OPTIONS}
        value={value.size ?? null}
        clearLabel="Any size"
        onChange={(next) =>
          onChange(withFilter(value, 'size', next !== null && isSizePreset(next) ? next : undefined))
        }
        data-testid="library-search-filter-size"
      />
      {hasAnyFilter(value) && (
        <Button
          variant="ghost"
          size="sm"
          onClick={onClearAll}
          data-testid="library-search-clear-filters"
          className="text-[var(--color-muted)] pointer-coarse:min-h-[var(--target-touch-minimum)]"
        >
          Clear filters
        </Button>
      )}

      <CustomRangeDialog
        open={rangeTarget !== null}
        verbTitle={verbTitle}
        draft={draft}
        draftError={draftError}
        onDraftChange={updateDraft}
        onApply={applyRange}
        onCancel={() => setRangeTarget(null)}
        onReturnFocus={() => focusTrigger(lastRangeTargetRef.current)}
      />
    </div>
  )
}

interface CustomRangeDialogProps {
  open: boolean
  verbTitle: 'Modified' | 'Created'
  draft: RangeDraft
  draftError: string | null
  onDraftChange: (next: RangeDraft) => void
  onApply: () => void
  onCancel: () => void
  /** Called after the dialog closes; returns focus to the filter trigger. */
  onReturnFocus: () => void
}

/** The custom-range dialog (D-17, sections 10.2 and 11): edits a draft that
 *  the parent applies or discards. */
function CustomRangeDialog({
  open,
  verbTitle,
  draft,
  draftError,
  onDraftChange,
  onApply,
  onCancel,
  onReturnFocus,
}: CustomRangeDialogProps) {
  const hintId = useId()
  const blankDraft = draft.from === null && draft.to === null
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel()
      }}
    >
      <DialogContent
        data-testid="library-search-range-dialog"
        className="max-w-sm"
        onCloseAutoFocus={(event) => {
          // No DialogTrigger exists (the menu item that opened this dialog
          // is gone by now), so focus goes back to the filter trigger.
          event.preventDefault()
          onReturnFocus()
        }}
      >
        <DialogHeader>
          <DialogTitle>{verbTitle}: custom range</DialogTitle>
          <DialogDescription>
            Files {verbTitle === 'Modified' ? 'modified' : 'created'} on these days are shown. Leave one side empty
            for an open-ended range.
          </DialogDescription>
        </DialogHeader>
        <Field label={`${verbTitle} from`}>
          <DatePicker
            value={draft.from}
            onChange={(from) => onDraftChange({ ...draft, from })}
            aria-label={`${verbTitle} from`}
          />
        </Field>
        <Field label={`${verbTitle} to`} error={draftError ?? undefined}>
          <DatePicker
            value={draft.to}
            onChange={(to) => onDraftChange({ ...draft, to })}
            aria-label={`${verbTitle} to`}
          />
        </Field>
        {blankDraft && (
          <p id={hintId} className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
            {RANGE_HINT}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>
            Cancel
          </Button>
          <Button onClick={onApply} disabled={blankDraft} aria-describedby={blankDraft ? hintId : undefined}>
            Apply
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
