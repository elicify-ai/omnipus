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

// F72 round 3 ('field' only): SmartSelect ranks the matches itself instead of
// cmdk's fuzzy scorer. cmdk re-sorts by moving DOM nodes and breaks ties by
// the order left over from earlier searches, so the top row after a key
// depended on what had been typed before (validator VA-08). Here a match is a
// label containing the typed text (case-insensitive, "_" read as a space).
// Rank 0: its last "/" part starts with it (the city of a zone; a label with
// no "/" is its own last part); rank 1: the label, any other "/" part or any
// word starts with it (e.g. the region "America/"); rank 2: anywhere.
// Ties keep the caller's item order, so the ranking is the same every time.
function normaliseForSearch(text: string): string {
  return text.toLowerCase().replace(/_/g, ' ').trim()
}

function rankFieldMatches(items: SmartSelectItem[], search: string): SmartSelectItem[] {
  const query = normaliseForSearch(search)
  if (query === '') return items
  const ranked: Array<{ item: SmartSelectItem; rank: number; index: number }> = []
  items.forEach((item, index) => {
    const label = normaliseForSearch(item.label)
    if (!label.includes(query)) return
    const parts = label.split('/')
    const words = parts.flatMap((part) => part.split(' '))
    const rank = parts[parts.length - 1].startsWith(query)
      ? 0
      : label.startsWith(query) || parts.some((part) => part.startsWith(query)) || words.some((word) => word.startsWith(query))
        ? 1
        : 2
    ranked.push({ item, rank, index })
  })
  ranked.sort((a, b) => a.rank - b.rank || a.index - b.index)
  return ranked.map((entry) => entry.item)
}

// F72 rounds 4-5 ('field' only): with the highlighted row controlled by
// SearchableSelect, cmdk does not update the row it reports as active to
// assistive technology (`aria-activedescendant`), so the search field pointed
// at no row. This points the field and the list at the highlighted row, or at
// nothing when there is no match. It is rendered INSIDE the popup, after the
// field and the list, so its layout effect runs each time the popup's DOM
// mounts (including a reopen after Escape or a click outside), once the
// field's and list's refs are attached and the rows carry their values.
function FieldActiveRowSync({
  inputRef,
  listRef,
  highlighted,
  shownItems,
}: {
  inputRef: React.RefObject<HTMLInputElement | null>
  listRef: React.RefObject<HTMLDivElement | null>
  highlighted: string
  shownItems: SmartSelectItem[]
}) {
  React.useLayoutEffect(() => {
    const input = inputRef.current
    const list = listRef.current
    if (!input || !list) return
    const row = highlighted
      ? Array.from(list.querySelectorAll<HTMLElement>('[cmdk-item]')).find((el) => el.getAttribute('data-value') === highlighted) ?? null
      : null
    for (const el of [input, list]) {
      if (row) el.setAttribute('aria-activedescendant', row.id)
      else el.removeAttribute('aria-activedescendant')
    }
  }, [inputRef, listRef, highlighted, shownItems])
  return null
}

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

  // F72 rounds 2-3 ('field' only): after every search key the best match
  // (first row) must be at the top of the list. Two cmdk behaviours broke
  // that: it keeps the list's scroll position while the rows change, and on
  // a search change it scrolls the row it highlighted BEFORE the key into
  // view (its highlight update has not reached the page yet). So in 'field'
  // mode the highlighted row is controlled here and moved to the first match
  // in the same update as the search, and the list is put back at the top.
  // The default ('content') mode has the same cmdk behaviour; it is left
  // unchanged here and reported separately.
  const [highlighted, setHighlighted] = React.useState('')
  const inputRef = React.useRef<HTMLInputElement>(null)
  React.useEffect(() => {
    if (popupFit === 'field' && listRef.current) listRef.current.scrollTop = 0
  }, [search, popupFit])

  const selectedItem = React.useMemo(
    () => items.find((item) => item.value === value) ?? null,
    [items, value]
  )
  const selectedLabel = selectedItem?.label ?? null

  const fieldFit = popupFit === 'field'
  const shownItems = React.useMemo(
    () => (fieldFit ? rankFieldMatches(items, search) : items),
    [fieldFit, items, search],
  )

  function handleSearchChange(next: string) {
    setSearch(next)
    if (fieldFit) setHighlighted(rankFieldMatches(items, next)[0]?.label ?? '')
  }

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
        <Command
          shouldFilter={!fieldFit}
          value={fieldFit ? highlighted : undefined}
          onValueChange={fieldFit ? setHighlighted : undefined}
        >
          <CommandInput
            ref={inputRef}
            placeholder="Search..."
            value={search}
            onValueChange={handleSearchChange}
          />
          <CommandList ref={listRef}>
            <CommandEmpty>No results found.</CommandEmpty>
            <CommandGroup>
              {shownItems.map((item) => (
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
          {fieldFit && (
            <FieldActiveRowSync inputRef={inputRef} listRef={listRef} highlighted={highlighted} shownItems={shownItems} />
          )}
        </Command>
      </PopoverContent>
    </Popover>
  )
}
