import { useState } from 'react'
import { ShieldCheck, ShieldWarning, Prohibit } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

export type ToolPolicy = 'allow' | 'ask' | 'deny'

const POLICY_CONFIGS: Record<ToolPolicy, { icon: typeof ShieldCheck; label: string; color: string; activeColor: string }> = {
  allow: { icon: ShieldCheck, label: 'Allow', color: 'text-[var(--color-muted)]', activeColor: 'bg-[var(--color-status-done)]/20 text-[var(--color-status-done)] border-[var(--color-status-done)]/40' },
  ask: { icon: ShieldWarning, label: 'Ask', color: 'text-[var(--color-muted)]', activeColor: 'bg-[var(--color-warning)]/20 text-[var(--color-warning)] border-[var(--color-warning)]/40' },
  deny: { icon: Prohibit, label: 'Deny', color: 'text-[var(--color-muted)]', activeColor: 'bg-[var(--color-status-failed)]/20 text-[var(--color-status-failed)] border-[var(--color-status-failed)]/40' },
}

interface PolicyBadgeProps {
  policy: ToolPolicy
  onClick: () => void
  active: boolean
  /** Not usable for a reason the row already shows (saving, read-only, a rule with its own note). */
  disabled?: boolean
  /** Native hover text for an unlocked badge. A locked badge uses `lockedReason` instead. */
  title?: string
  /** Id of the element that explains the badge (its accessible description). */
  describedBy?: string
  /**
   * Set when a stricter global value locks this choice (Skills & Tools spec
   * line 1029, FR-023): the badge stays focusable with aria-disabled, a click
   * changes nothing, and the reason opens in the kit tooltip on hover,
   * keyboard focus and tap. The kit tooltip does not open on touch by itself
   * (founder Q2 A, 2026-11-06), so the badge holds the open state and a tap
   * opens it through the kit's own controlled `open` API; the kit is unchanged.
   */
  lockedReason?: string
}

export function PolicyBadge({ policy, onClick, active, disabled, title, describedBy, lockedReason }: PolicyBadgeProps) {
  const [reasonOpen, setReasonOpen] = useState(false)
  const cfg = POLICY_CONFIGS[policy]
  const Icon = cfg.icon
  const locked = lockedReason !== undefined
  const badge = (
    <Button
      type="button"
      variant="ghost"
      onClick={locked ? (event) => {
        // A tap on a touch screen focuses the badge first, which already opens
        // the reason; preventDefault stops the kit trigger's own click handler
        // from closing it again, so the tap leaves the reason open (spec 1031, ST-31).
        event.preventDefault()
        setReasonOpen(true)
      } : onClick}
      disabled={locked ? undefined : disabled}
      aria-disabled={locked ? true : undefined}
      title={locked ? undefined : title}
      // While the reason is open, the kit tooltip adds its own content to the
      // description, and that content is the same lock sentence the row's
      // describedBy element holds; the badge then drops describedBy, so the
      // sentence is described once, open or closed (S-127).
      aria-describedby={locked && reasonOpen ? undefined : describedBy}
      aria-pressed={active}
      className={cn(
        'h-auto items-center gap-[var(--space-1)] rounded px-[var(--space-2)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-medium border hover:bg-[var(--color-surface-2)]',
        active ? cfg.activeColor : `border-transparent ${cfg.color}`,
      )}
    >
      <Icon size={11} weight="bold" />
      {cfg.label}
    </Button>
  )
  if (!locked) return badge
  return (
    <Tooltip open={reasonOpen} onOpenChange={setReasonOpen}>
      <TooltipTrigger asChild>{badge}</TooltipTrigger>
      <TooltipContent>{lockedReason}</TooltipContent>
    </Tooltip>
  )
}
