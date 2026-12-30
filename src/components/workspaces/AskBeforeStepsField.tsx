import { useEffect, useRef } from 'react'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'

/**
 * The box "Ask me before steps that need approval" of a task (wire field
 * `ask_before_approval_steps`): the box, its label and its text in one place,
 * for the New task form, the task panel and the Calendar entry.
 *
 * `disabled` locks the box while a save runs. A browser takes the focus away
 * from a box that gets locked, so the box takes it back afterwards: the person
 * can try again with the keyboard at once.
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
  const boxRef = useRef<HTMLButtonElement>(null)
  const hadFocus = useRef(false)
  useEffect(() => {
    if (disabled || !hadFocus.current) return
    hadFocus.current = false
    if (document.activeElement === null || document.activeElement === document.body) boxRef.current?.focus()
  }, [disabled])

  const helpId = `${id}-help`
  return (
    <div className="grid grid-cols-[auto_1fr] items-center gap-x-[var(--space-2)] gap-y-[var(--space-0-5)]">
      <Checkbox
        ref={boxRef}
        id={id}
        checked={checked}
        onCheckedChange={(next) => {
          hadFocus.current = document.activeElement === boxRef.current
          onCheckedChange(next === true)
        }}
        disabled={disabled}
        aria-describedby={helpId}
        // On a touch screen the area to tap is larger than the box and its
        // label; the text below stays where it is.
        className="pointer-coarse:before:absolute pointer-coarse:before:left-1/2 pointer-coarse:before:top-1/2 pointer-coarse:before:size-[var(--target-touch-minimum)] pointer-coarse:before:-translate-x-1/2 pointer-coarse:before:-translate-y-1/2 pointer-coarse:before:content-['']"
      />
      <Label
        htmlFor={id}
        className="relative pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:top-1/2 pointer-coarse:before:h-[var(--target-touch-minimum)] pointer-coarse:before:-translate-y-1/2 pointer-coarse:before:content-['']"
      >
        Ask me before steps that need approval
      </Label>
      <p id={helpId} className="col-start-2 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
        Off: the task runs by itself, even if Auto-approve is off, and waits only before it destroys something, for
        example deletes a task. On: it waits before every step that is set to Ask.
      </p>
    </div>
  )
}
