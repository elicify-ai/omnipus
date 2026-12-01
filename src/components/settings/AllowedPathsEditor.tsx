import { useState } from 'react'
import { Trash, Plus } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { settingsRow } from './settingsSections'

// Read-only badge with tooltip for allowed_paths rows.
// Deliberately a <span>, not a <button>: it performs no action (no onClick,
// cursor-default) — it is a static label that discloses more text on
// hover/focus, the same shape as a native `title` attribute. tabIndex={0}
// keeps it reachable for keyboard users so the tooltip is not mouse-only;
// it never claims the button/dialog/radio/switch/tab semantics the
// design-system `controls/raw-button` lock exists to catch, so it isn't a
// hand-built control under that rule.
function ReadOnlyBadge() {
  const [tip, setTip] = useState(false)
  return (
    <span className="relative inline-block">
      <span
        className="inline-flex items-center rounded px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-mono border border-[var(--color-border)] bg-[var(--color-surface-2)] text-[var(--color-muted)] cursor-default"
        onMouseEnter={() => setTip(true)}
        onMouseLeave={() => setTip(false)}
        onFocus={() => setTip(true)}
        onBlur={() => setTip(false)}
        tabIndex={0}
        aria-describedby={tip ? 'ro-tip' : undefined}
      >
        read-only
      </span>
      {tip && (
        <span
          id="ro-tip"
          role="tooltip"
          className="absolute bottom-full left-0 mb-[var(--space-1)] z-50 w-64 rounded border border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-muted)] shadow-lg pointer-events-none"
        >
          AllowedPaths entries grant read-only access. Write access is never available via this editor.
        </span>
      )}
    </span>
  )
}

interface AllowedPathsEditorProps {
  paths: string[]
  rowErrors: Record<number, string>
  restartedRows: Set<number>
  onDelete: (index: number) => void
  newPath: string
  onNewPathChange: (v: string) => void
  onAdd: () => void
  addError: string | null
  /** Restart and Password badges next to the heading (FR-025). */
  badges?: React.ReactNode
}

export function AllowedPathsEditor({
  paths,
  rowErrors,
  restartedRows,
  onDelete,
  newPath,
  onNewPathChange,
  onAdd,
  addError,
  badges,
}: AllowedPathsEditorProps) {
  return (
    <div className="space-y-[var(--space-2)]" {...settingsRow('Allowed folders')}>
      <p className="flex flex-wrap items-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)]">
        Allowed folders
        {badges}
      </p>

      {paths.length === 0 && (
        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] italic">No allowed paths configured.</p>
      )}

      <div className="space-y-[var(--space-1)]">
        {paths.map((p, i) => (
          <div key={i} className="flex flex-col gap-[var(--space-0-5)]">
            <div className="flex items-center gap-[var(--space-2)] rounded border border-[var(--color-border)] bg-[var(--color-surface-2)] px-[var(--space-2)] py-[var(--space-1)]">
              <span className="flex-1 text-[length:var(--type-utility-xs-size)] font-mono text-[var(--color-secondary)] break-all">
                {p}
              </span>
              <ReadOnlyBadge />
              {restartedRows.has(i) && (
                <span className="inline-block rounded px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] border border-[var(--color-warning)]/40 bg-[var(--color-warning)]/10 text-[var(--color-warning)]">
                  restart required
                </span>
              )}
              <IconButton
                variant="ghost"
                type="button"
                aria-label={`Delete path ${p}`}
                className="h-auto w-auto p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-error)]"
                onClick={() => onDelete(i)}
              >
                <Trash size={12} />
              </IconButton>
            </div>
            {rowErrors[i] && (
              <p role="alert" className="text-[length:var(--type-caption-size)] text-[var(--color-error)] pl-[var(--space-2)]">{rowErrors[i]}</p>
            )}
          </div>
        ))}
      </div>

      <div className="space-y-[var(--space-1)]">
        <div className="flex items-center gap-[var(--space-2)]">
          <Input
            value={newPath}
            onChange={(e) => onNewPathChange(e.target.value)}
            placeholder="/var/data/shared"
            className="h-7 text-[length:var(--type-utility-xs-size)] font-mono flex-1"
            aria-label="New allowed path"
            onKeyDown={(e) => {
              if (e.key === 'Enter') { e.preventDefault(); onAdd() }
            }}
          />
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="h-7 px-[var(--space-2)] gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)] shrink-0"
            onClick={onAdd}
            aria-label="Add path"
          >
            <Plus size={11} />
            Add
          </Button>
        </div>
        {addError && (
          <p role="alert" className="text-[length:var(--type-caption-size)] text-[var(--color-error)]">{addError}</p>
        )}
      </div>
    </div>
  )
}
