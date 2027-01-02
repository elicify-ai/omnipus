import { useEffect, useRef } from 'react'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

/**
 * The switch "Auto" of a task (wire field `ask_before_approval_steps`, the
 * other way round: on sends false, off sends true): the switch, its label and
 * its text in one place, for the New task form, the task panel and the
 * Calendar entry.
 *
 * `checked` is the Auto state the switch shows: on, the task works by itself;
 * off, it waits before every step that is set to Ask.
 *
 * `disabled` locks the switch while a save runs. A browser takes the focus
 * away from a switch that gets locked, so the switch takes it back
 * afterwards: the person can try again with the keyboard at once.
 */
export function AskBeforeStepsField({
  id,
  checked,
  onCheckedChange,
  disabled = false,
}: {
  id: string
  checked: boolean
  onCheckedChange: (checked: boolean) => void
  disabled?: boolean
}) {
  const switchRef = useRef<HTMLButtonElement>(null)
  const hadFocus = useRef(false)
  useEffect(() => {
    if (disabled || !hadFocus.current) return
    hadFocus.current = false
    if (document.activeElement === null || document.activeElement === document.body) switchRef.current?.focus()
  }, [disabled])

  const helpId = `${id}-help`
  return (
    <div className="grid grid-cols-[auto_1fr] items-center gap-x-[var(--space-2)] gap-y-[var(--space-0-5)]">
      <Switch
        ref={switchRef}
        id={id}
        checked={checked}
        onCheckedChange={(next) => {
          hadFocus.current = document.activeElement === switchRef.current
          onCheckedChange(next)
        }}
        disabled={disabled}
        aria-describedby={helpId}
        // On a touch screen the area to tap is larger than the switch and its
        // label; the text below stays where it is.
        className="pointer-coarse:before:absolute pointer-coarse:before:left-1/2 pointer-coarse:before:top-1/2 pointer-coarse:before:size-[var(--target-touch-minimum)] pointer-coarse:before:-translate-x-1/2 pointer-coarse:before:-translate-y-1/2 pointer-coarse:before:content-['']"
      />
      <Label
        htmlFor={id}
        className="relative pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:top-1/2 pointer-coarse:before:h-[var(--target-touch-minimum)] pointer-coarse:before:-translate-y-1/2 pointer-coarse:before:content-['']"
      >
        Auto
      </Label>
      <p id={helpId} className="col-start-2 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
        On: the task works by itself and waits only before it changes the setup or destroys something. Off: it waits
        before every step that is set to Ask.
      </p>
    </div>
  )
}
