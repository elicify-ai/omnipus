// ModeChoice — how to import: Add as new, Replace or Merge (FE1, epic #1094
// landing 1; spec-b8 screen text; Q123 A, Q126 B). Built on the kit's
// RadioGroup (lead decision 3 Dec): one Tab stop, arrow keys move and choose.
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'

export type ImportMode = 'new' | 'replace' | 'merge'

export const MODE_TEXT = {
  groupLabel: 'How to import',
  new: { label: 'Add as new', help: "Keep what you have and add the bundle's items next to it, with new names." },
  replace: {
    label: 'Replace',
    help: "Update your items with the bundle's settings and instructions. Notes, team members and lists are added to. Work files are added; one at the same place as yours is overwritten, after a warning. A skill's files and an MCP server's settings are replaced as a whole.",
  },
  merge: { label: 'Merge', help: 'Only add what is missing. Nothing you have is changed or removed.' },
} as const

const MODES: readonly ImportMode[] = ['new', 'replace', 'merge']

/** spec-b8 "Confirm warning", naming the number of items Replace or Merge changes. */
export function overwriteWarningText(count: number): string {
  const items = count === 1 ? '1 item' : `${count} items`
  return `This overwrites the settings and instructions of ${items}. You can undo the whole import afterwards; items you change after the import are kept.`
}

interface ModeChoiceProps {
  value: ImportMode
  onChange: (mode: ImportMode) => void
  disabled?: boolean
}

export function ModeChoice({ value, onChange, disabled }: ModeChoiceProps) {
  return (
    <RadioGroup
      className="flex flex-col gap-[var(--space-2)]"
      orientation="vertical"
      aria-label={MODE_TEXT.groupLabel}
      value={value}
      onValueChange={(next) => onChange(next as ImportMode)}
      disabled={disabled}
    >
      {MODES.map((mode) => {
        const active = value === mode
        return (
          <RadioGroupItem
            key={mode}
            value={mode}
            className={[
              'flex-col items-start gap-0 rounded-md border p-[var(--space-2-5)] transition-colors',
              active
                ? 'border-[var(--color-accent)]/60 bg-[var(--color-accent)]/8 hover:bg-[var(--color-accent)]/8'
                : 'border-[var(--color-border)] bg-[var(--color-surface-2)] hover:border-[var(--color-border)]/80 hover:bg-[var(--color-surface-2)]',
            ].join(' ')}
          >
            <span className="flex items-center gap-[var(--space-2)]">
              <span
                className={[
                  'inline-block h-3.5 w-3.5 flex-shrink-0 rounded-full border-2 transition-colors',
                  active ? 'border-[var(--color-accent)] bg-[var(--color-accent)]' : 'border-[var(--color-border)]',
                ].join(' ')}
                aria-hidden="true"
              />
              <span className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">
                {MODE_TEXT[mode].label}
              </span>
            </span>
            <span className="ml-[var(--space-5)] mt-[var(--space-1)] whitespace-normal text-left text-[length:var(--type-caption-size)] leading-relaxed text-[var(--color-muted)]">
              {MODE_TEXT[mode].help}
            </span>
          </RadioGroupItem>
        )
      })}
    </RadioGroup>
  )
}
