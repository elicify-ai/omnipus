import * as React from 'react'
import { Command as CommandPrimitive } from 'cmdk'
import { clsx } from 'clsx'

const Command = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive>
>(({ className, label = 'Command search', ...props }, ref) => (
  <CommandPrimitive
    ref={ref}
    label={label}
    className={clsx("flex h-full w-full flex-col overflow-hidden rounded-md", className)}
    style={{ backgroundColor: 'var(--color-surface-1)', color: 'var(--color-secondary)' }}
    {...props}
  />
))
Command.displayName = CommandPrimitive.displayName

const CommandInput = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive.Input>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Input>
>(({ className, ...props }, ref) => (
  // The padding keeps the focus outline inside the clipped surface; h-8 offsets it, so a mouse row stays about as high.
  <div className="flex shrink-0 items-center border-b px-[var(--space-2-5)] py-[var(--space-1)]" style={{ borderColor: 'var(--color-border)' }}>
    <CommandPrimitive.Input
      ref={ref}
      // U7-4 / FR-070: on a coarse pointer the search field keeps the touch
      // minimum width too, so a flex row can never shrink it below it.
      className={clsx("flex h-8 w-full rounded-md bg-transparent text-[length:var(--type-body-compact-size)] outline-none [@media(pointer:coarse)]:min-h-[44px] pointer-coarse:min-w-[var(--target-touch-minimum)] disabled:cursor-not-allowed disabled:opacity-50", className)}
      style={{ color: 'var(--color-secondary)' }}
      {...props}
    />
  </div>
))
CommandInput.displayName = CommandPrimitive.Input.displayName

const CommandList = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive.List>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.List>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.List
    ref={ref}
    className={clsx("max-h-[300px] overflow-y-auto overflow-x-hidden", className)}
    {...props}
  />
))
CommandList.displayName = CommandPrimitive.List.displayName

const CommandEmpty = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive.Empty>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Empty>
>((props, ref) => (
  <CommandPrimitive.Empty ref={ref} className="py-[var(--space-4)] text-center text-[length:var(--type-body-compact-size)]" style={{ color: 'var(--color-muted)' }} {...props} />
))
CommandEmpty.displayName = CommandPrimitive.Empty.displayName

const CommandGroup = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive.Group>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Group>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Group
    ref={ref}
    className={clsx("overflow-hidden p-[var(--space-1)]", className)}
    style={{ color: 'var(--color-secondary)' }}
    {...props}
  />
))
CommandGroup.displayName = CommandPrimitive.Group.displayName

const CommandSeparator = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive.Separator>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Separator>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Separator
    ref={ref}
    className={clsx("-mx-[var(--space-1)] h-px", className)}
    style={{ backgroundColor: 'var(--color-border)' }}
    {...props}
  />
))
CommandSeparator.displayName = CommandPrimitive.Separator.displayName

// U6-1 / FR-070: on a coarse pointer a list option is at least the 44 px touch
// minimum high (the SegmentedControlItem pattern, design-system rule 12); a
// mouse keeps the compact row.
const CommandItem = React.forwardRef<
  React.ComponentRef<typeof CommandPrimitive.Item>,
  React.ComponentPropsWithoutRef<typeof CommandPrimitive.Item>
>(({ className, ...props }, ref) => (
  <CommandPrimitive.Item
    ref={ref}
    className={clsx("relative flex cursor-pointer select-none items-center pointer-coarse:min-h-[var(--target-touch-minimum)] rounded-sm px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-body-compact-size)] outline-none transition-colors data-[selected=true]:bg-[color-mix(in_srgb,var(--color-accent)_12%,transparent)] data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50", className)}
    style={{ color: 'var(--color-secondary)' }}
    {...props}
  />
))
CommandItem.displayName = CommandPrimitive.Item.displayName

export { Command, CommandInput, CommandList, CommandEmpty, CommandGroup, CommandItem, CommandSeparator }
