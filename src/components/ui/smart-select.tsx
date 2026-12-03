import * as React from 'react'
import { Check, CaretUpDown } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@/components/ui/select'
import { Popover, PopoverTrigger, PopoverContent } from '@/components/ui/popover'
import {
  Command,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} from '@/components/ui/command'

interface SmartSelectItem {
  value: string
  label: string
  className?: string
  /** Optional decorative glyph drawn before the label, in the list and on the
   *  trigger when this item is selected (e.g. a role badge, an agent mark).
   *  The label stays the accessible name; the icon must be aria-hidden. */
  icon?: React.ReactNode
}

interface SmartSelectProps {
  value: string
  onValueChange: (value: string) => void
  placeholder?: string
  disabled?: boolean
  className?: string
  triggerClassName?: string
  id?: string
  required?: boolean
  'aria-describedby'?: string
  'aria-invalid'?: React.AriaAttributes['aria-invalid']
  items: SmartSelectItem[]
  /** Accessible name for the trigger, forwarded to both the plain Radix
   *  trigger and the searchable cmdk trigger. Required — without it, the
   *  trigger's accessible name falls back to its current VALUE rather than
   *  identifying the field, which fails for screen-reader users. Name the
   *  field (e.g. "Default agent", "Priority", "Log level"). */
  ariaLabel: string
  /** How the searchable list (more than 5 items) is sized. `'content'`
   *  (default, U6-7) sizes it to its longest label. `'field'` keeps it inside
   *  the field's column and the viewport: exactly as wide as the field (long
   *  labels wrap), no taller than the room on the side it opens, and clear of
   *  the screen header. Use `'field'` for long lists in narrow cards (F72). */
  popupFit?: 'content' | 'field'
}

const SEARCHABLE_THRESHOLD = 5

// F72: room the `'field'` popup keeps from the viewport edges. The top value
// is the screen header's height (`--chrome-header-height`, 44px) plus
// `--space-2` (8px), so a list that opens upward never covers the header;
// the other sides keep `--space-2`. Radix takes collision padding in pixels.
const FIELD_POPUP_COLLISION_PADDING = { top: 52, right: 8, bottom: 8, left: 8 }

export function SmartSelect({
  value,
  onValueChange,
  placeholder = 'Select...',
  disabled = false,
  className,
  triggerClassName,
  items,
  ariaLabel,
  id,
  required,
  'aria-describedby': ariaDescribedBy,
  'aria-invalid': ariaInvalid,
  popupFit = 'content',
}: SmartSelectProps) {
  if (items.length <= SEARCHABLE_THRESHOLD) {
    return (
      <Select value={value} onValueChange={onValueChange} disabled={disabled}>
        <SelectTrigger
          id={id}
          className={cn(triggerClassName, className)}
          aria-label={ariaLabel}
          aria-describedby={ariaDescribedBy}
          aria-invalid={ariaInvalid}
          aria-required={required || undefined}
        >
          <SelectValue placeholder={placeholder} />
        </SelectTrigger>
        <SelectContent>
          {items.map((item) => (
            <SelectItem key={item.value} value={item.value} className={item.className}>
              {item.icon ? (
                <span className="flex items-center gap-[var(--space-2)]">
                  {item.icon}
                  <span>{item.label}</span>
                </span>
              ) : (
                item.label
              )}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    )
  }

  return (
    <SearchableSelect
      value={value}
      onValueChange={onValueChange}
      placeholder={placeholder}
      disabled={disabled}
      className={className}
      triggerClassName={triggerClassName}
      items={items}
      ariaLabel={ariaLabel}
      id={id}
      required={required}
      aria-describedby={ariaDescribedBy}
      aria-invalid={ariaInvalid}
      popupFit={popupFit}
    />
  )
}

function SearchableSelect({
  value,
  onValueChange,
  placeholder,
  disabled,
  className,
  triggerClassName,
  items,
  ariaLabel,
  id,
  required,
  'aria-describedby': ariaDescribedBy,
  'aria-invalid': ariaInvalid,
  popupFit,
}: SmartSelectProps) {
  const [open, setOpen] = React.useState(false)
  const [search, setSearch] = React.useState('')
  const listRef = React.useRef<HTMLDivElement>(null)

  // F72 round 2 ('field' only): cmdk re-sorts matches by moving DOM nodes but
  // keeps the list's scroll position, so typing a search one key at a time can
  // leave the best match (first row) scrolled out of view above. Bring the
  // list back to the top on every search change. This child-first effect runs
  // after cmdk's own input effect has applied the search and re-sorted.
  // The default ('content') mode has the same cmdk behaviour; it is left
  // unchanged here and reported separately.
  React.useEffect(() => {
    if (popupFit === 'field' && listRef.current) listRef.current.scrollTop = 0
  }, [search, popupFit])

  const selectedItem = React.useMemo(
    () => items.find((item) => item.value === value) ?? null,
    [items, value]
  )
  const selectedLabel = selectedItem?.label ?? null

  function handleSelect(itemValue: string) {
    onValueChange(itemValue)
    setOpen(false)
    setSearch('')
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          disabled={disabled}
          id={id}
          role="combobox"
          aria-expanded={open}
          aria-haspopup="dialog"
          aria-label={ariaLabel}
          aria-describedby={ariaDescribedBy}
          aria-invalid={ariaInvalid}
          aria-required={required || undefined}
          className={cn(
            'flex w-full items-center justify-between px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)]',
            'bg-[var(--color-surface-1)] text-[var(--color-secondary)]',
            'ring-offset-[var(--color-primary)] transition-colors motion-reduce:transition-none',
            '',
            'disabled:cursor-not-allowed disabled:opacity-50',
            open
              ? 'border-[var(--color-accent)]'
              : 'border-[var(--color-border)]',
            triggerClassName,
            className
          )}
        >
          <span className={cn('flex min-w-0 items-center gap-[var(--space-2)]', !selectedLabel ? 'text-[var(--color-muted)]' : undefined)}>
            {selectedItem?.icon}
            <span className="line-clamp-1">{selectedLabel ?? placeholder}</span>
          </span>
          <CaretUpDown size={14} className="ml-[var(--space-2)] shrink-0 opacity-50" aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      {/* U6-7 ('content'): the popup sizes to its longest label (never
          narrower than the trigger) within the width Radix reports free in the
          viewport; a label that still does not fit wraps instead of being
          clipped. F72 ('field'): the popup takes the trigger's width and is
          capped at the height Radix reports free on the side it opens, so the
          search field and list stay on screen and inside the card. */}
      <PopoverContent
        className={
          popupFit === 'field'
            ? 'flex w-[var(--radix-popover-trigger-width)] max-w-[var(--radix-popover-content-available-width)] max-h-[var(--radix-popover-content-available-height)] flex-col p-0'
            : 'w-max min-w-[max(8rem,var(--radix-popover-trigger-width))] max-w-[var(--radix-popover-content-available-width)] p-0'
        }
        align="start"
        sideOffset={4}
        collisionPadding={popupFit === 'field' ? FIELD_POPUP_COLLISION_PADDING : undefined}
      >
        <Command>
          <CommandInput
            placeholder="Search..."
            value={search}
            onValueChange={setSearch}
          />
          <CommandList ref={listRef}>
            <CommandEmpty>No results found.</CommandEmpty>
            <CommandGroup>
              {items.map((item) => (
                <CommandItem
                  key={item.value}
                  value={item.label}
                  onSelect={() => handleSelect(item.value)}
                  className={item.className}
                >
                  {item.icon}
                  <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{item.label}</span>
                  {item.value === value && (
                    <Check size={14} style={{ color: 'var(--color-accent)' }} className="ml-[var(--space-2)] shrink-0" aria-hidden="true" />
                  )}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
