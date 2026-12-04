import * as React from 'react'
import * as SwitchPrimitives from '@radix-ui/react-switch'
import { cn } from '@/lib/utils'

const Switch = React.forwardRef<
  React.ElementRef<typeof SwitchPrimitives.Root>,
  React.ComponentPropsWithoutRef<typeof SwitchPrimitives.Root>
>(({ className, ...props }, ref) => (
  <SwitchPrimitives.Root
    data-ds-action=""
    // WebKit tabbability (repo convention): Radix renders the switch button,
    // so the explicit tabIndex stamp lives here; {...props} may override.
    tabIndex={0}
    // F-DIM option B (FR-051): under a coarse pointer the track itself is
    // drawn at the touch minimum height, with the thumb and its travel scaled
    // from the spacing scale (thumb space-6, track two thumbs plus the border).
    className={cn(
      'pointer-coarse:h-[var(--target-touch-minimum)] pointer-coarse:w-[calc(var(--space-6)*2+var(--space-1))]',
      'peer relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border-2 border-transparent transition-colors motion-reduce:transition-none forced-colors:border-[CanvasText] forced-colors:[forced-color-adjust:none] disabled:cursor-not-allowed disabled:opacity-50',
      'data-[state=unchecked]:bg-[var(--color-surface-3)] forced-colors:data-[state=unchecked]:bg-[Canvas]',
      'data-[state=checked]:bg-[var(--color-accent)] forced-colors:data-[state=checked]:bg-[Highlight]',
      className
    )}
    {...props}
    ref={ref}
  >
    <SwitchPrimitives.Thumb
      className={cn(
        'pointer-events-none block h-4 w-4 rounded-full bg-[var(--color-secondary)] shadow-lg ring-0 transition-transform motion-reduce:transition-none',
        'data-[state=unchecked]:translate-x-0 forced-colors:data-[state=unchecked]:bg-[CanvasText]',
        'data-[state=checked]:translate-x-4 forced-colors:data-[state=checked]:bg-[HighlightText]',
        'pointer-coarse:size-[var(--space-6)] pointer-coarse:data-[state=checked]:translate-x-[var(--space-6)]'
      )}
    />
  </SwitchPrimitives.Root>
))
Switch.displayName = SwitchPrimitives.Root.displayName

export { Switch }
