'use client'

import * as React from 'react'
import { CaretUpDown, Check, CircleNotch, Keyboard, WarningCircle } from '@phosphor-icons/react'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from '@/components/ui/command'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'
import { useVirtualizer } from '@tanstack/react-virtual'
import { useMediaQuery } from '@/hooks/useMediaQuery'
import { isKnownModelSlugInList } from '@/lib/agents/model-validation'
import {
  RECOMMENDED_CHIP_LABEL,
  orderModels,
  recommendedModelIds,
  shouldVirtualiseModelList,
} from '@/lib/model-ordering'
import type { CatalogModel, components } from '@/lib/api/generated/openapi-types'
import type { ModelCatalogGroup } from '@/lib/providerModelGroups'


/** The six provider statuses, straight off the wire contract (ADR-068 FR-038). */
export type ProviderStatus = components['schemas']['Provider']['status']

export interface ModelGroup {
  providerName: string
  /** O3: explicit provider routing key (e.g. the provider's `id` field). Used to
   *  emit a `{model, provider}` pair via `onPairChange`. Optional — callers that
   *  do not set this get an empty string for the provider in `onPairChange`. */
  providerId?: string
  models: string[]
}

/** O3 two-field model: the value emitted by `onPairChange` when the user picks
 *  a model from a known provider group. */
export interface ModelPair {
  model: string
  /** Explicit provider routing key — matches the provider's `id` field on the
   *  backend. Empty string when the provider could not be resolved (e.g. the
   *  group has no `providerId` or the model was entered via free-text). */
  provider: string
}

/**
 * ADR-068 FR-019: narrow which providers the selector offers. Both fields are
 * ANDed; an omitted or empty field is "no restriction on this axis".
 *
 * - Settings → Providers *Change* passes `{ statuses: ['connected', 'signed_in'] }`.
 * - A row's *Set as default model…* passes `{ providerIds: ['<that row>'] }`.
 *
 * `providerIds` also narrows the legacy string `providerGroups`; `statuses`
 * cannot (a string group carries no status) and is ignored there.
 */
export interface ModelSelectorProviderFilter {
  providerIds?: string[]
  statuses?: ProviderStatus[]
}

interface ModelSelectorProps {
  models: string[]
  value: string
  /**
   * H6 (provider hotfix 2026-10-13): the provider id the current `value` was
   * picked under. When provided, "chosen" is the (provider, model) PAIR —
   * only the picked provider's row shows the check. Without it, chosen is
   * the bare model id, so a model served by TWO providers (e.g. a local
   * proxy row and a subscription row both listing `gpt-6.1-sol`) rendered
   * as selected under both at once — the founder's live-instance bug.
   *
   * `undefined` = the caller has no provider to compare against — legacy
   * model-id-only match, unchanged. `''` = a provider is known to be absent
   * and matches no row. A row whose group carries no `providerId` can never
   * contradict a known `valueProvider` (nothing to compare — legacy match).
   */
  valueProvider?: string
  onChange: (model: string) => void  // Named onChange (not onValueChange) since this supports free-text input, not just selection
  placeholder?: string
  disabled?: boolean
  /** When provided, renders models grouped by provider (shown when ≥2 providers configured). */
  providerGroups?: ModelGroup[]
  /**
   * Optional test ids for the combobox trigger and the pickable model
   * items. Defaults preserve the existing behavior (no data-testid on
   * the trigger or items) so the change is backward-compatible with
   * all current call sites.
   */
  triggerTestId?: string
  /**
   * Explicit tab-order position forwarded to the trigger element. Defaults
   * to 0 (not undefined) — the trigger renders a native `<button>`, and
   * `tabIndex={undefined}` omits the attribute entirely, making the button
   * unreachable via Tab on WebKit (Safari's default Tab policy visits only
   * form fields and elements with an explicit tabindex attribute). Every
   * call site historically relied on this being optional and omitted it,
   * which soft-locked keyboard users on Safari at any required Model field
   * (e.g. onboarding's first-agent step). Callers may still override.
   */
  tabIndex?: number
  /** Prefix for each item's data-testid. The full id is `${itemTestIdPrefix}${model}`. */
  itemTestIdPrefix?: string
  /**
   * Optional callback fired when the user picks a free-text model slug
   * that is NOT in the supplied `models` / `providerGroups` list (i.e.
   * the "Use <query>" row at the bottom of the popover). Lets callers
   * surface a warning toast. Not called for exact-match picks.
   */
  onUnknownModel?: (model: string) => void
  /**
   * O3 two-field: called alongside `onChange` when the user picks a model from
   * a known provider group. Emits `{ model, provider }` where `provider` is the
   * group's `providerId` (or empty string when not set). NOT called for free-text
   * "Use <slug>" picks because those have no resolvable provider.
   */
  onPairChange?: (pair: ModelPair) => void
  /**
   * W6-C4 / G12: when `true`, the trigger button shows an inline "unresolved"
   * chip next to the current value if the value is NOT in the supplied
   * `models` / `providerGroups` list (case-insensitive, also matches the
   * bare slug stripped of its protocol prefix). Defaults to `true` so the
   * indicator is always on when this component is wired into a free-text
   * picker — pass `false` to opt out (e.g. for read-only displays).
   *
   * Ignored when `constrainToCatalog` is `true` — a constrained picker can
   * only ever hold a catalogue value, so the unresolved state cannot occur.
   */
  showUnresolvedIndicator?: boolean
  /**
   * UAT model-catalog fix: when `true`, the picker is a *constrained*
   * dropdown — selection is limited to the supplied `models` /
   * `providerGroups` catalogue. The free-text "Use <slug>" row is suppressed
   * and the "unresolved" indicator never renders (a constrained value is
   * always in the catalogue, so it cannot be unresolved). When the catalogue
   * is empty, the picker renders a disabled "no models" state instead of a
   * free-text input — UNLESS `allowFreeTextWhenEmpty` is also set (the
   * onboarding bootstrap path for an endpoint-less provider, where the user
   * must type the first slug because no catalogue exists yet).
   *
   * Defaults to `false` to preserve the historical free-text behaviour for
   * call sites that have not opted in.
   */
  constrainToCatalog?: boolean
  /**
   * Only meaningful with `constrainToCatalog`. When `true` and the catalogue
   * is empty, the picker falls back to a free-text <input> so the user can
   * seed the first model slug for an endpoint-less provider (onboarding).
   * No unresolved warning is shown in this bootstrap mode.
   */
  allowFreeTextWhenEmpty?: boolean
  /**
   * Optional message rendered inside the disabled "no models" state of a
   * constrained picker. Defaults to a generic "connect a provider" hint.
   */
  emptyCatalogHint?: string
  /**
   * Distinguishes "the catalogue is empty" from "we don't know yet" /
   * "the fetch failed" — collapsing those into one state is the bug this
   * prop exists to fix (CI observed a healthy /providers endpoint whose
   * upstream model fetch failed 9x with `context canceled`; the picker
   * told the user no provider was connected, which was false — see
   * `Step1Identity.tsx`'s `catalogStatus` derivation for the full incident
   * note). Defaults to `'ready'` so every existing call site — which has
   * no loading/error concept of its own — renders exactly as before.
   */
  catalogStatus?: 'loading' | 'error' | 'ready'
  /** Message shown in the `catalogStatus === 'error'` state. Falls back to a generic message. */
  catalogErrorMessage?: string
  /** Retry action for the `catalogStatus === 'error'` state. Omit to render the error with no retry control. */
  onRetryCatalog?: () => void
  /**
   * Keeps the trigger, with the current model or `placeholder`, when the list
   * failed to load or is empty. The reason, Retry and Enter manually are then
   * inside the opened list instead of in place of the trigger, and a mark on
   * the trigger tells that the list failed. For narrow places such as the chat composer.
   */
  keepTrigger?: boolean
  /**
   * For a picker that switches a live setting. A model typed by hand is then
   * taken once, on Enter or on leaving the field, and Escape or going back to
   * the list drops it; the keyboard focus follows into the field and back. The
   * value names what is being edited: text typed for one key never reaches
   * another. Omit it in forms, where every letter is part of the draft.
   */
  typedModelFor?: string
  /**
   * Visual style of the trigger button.
   * - `'default'` (the default) — bordered form-field look: solid border, filled
   *   background, h-10, full-width. Preserves the existing appearance for all
   *   current call sites (backward-compatible).
   * - `'ghost'` — flat, compact, borderless: transparent background, h-7, smaller
   *   padding (px-2), muted text, hover-background only. Matches the ghost sibling
   *   controls in the chat header (New Chat / agent-picker buttons).
   */
  variant?: 'default' | 'ghost'
  /**
   * Controlled open state. When provided alongside `onOpenChange`, the popover
   * is driven externally (e.g. by the /model slash command setting a store flag).
   * When omitted the popover manages its own open state via internal useState.
   */
  open?: boolean
  onOpenChange?: (open: boolean) => void
  /**
   * ADR-068 FR-029: the field's accessible name, verbatim. Onboarding passes
   * "Model for your first agent". With no value the trigger's accessible name
   * is exactly this string; once a model is chosen the value is appended after
   * it, so the label still leads the announcement.
   *
   * Omitted → the historical "Model selector, …" name, unchanged.
   */
  label?: string
  /** ADR-068 FR-030 catalog mode — see `ModelCatalogGroup`. */
  catalogGroups?: ModelCatalogGroup[]
  /** ADR-068 FR-019 — see `ModelSelectorProviderFilter`. */
  filterProviders?: ModelSelectorProviderFilter
  /**
   * #1436: the agent's default model slug. When set, the matching row carries
   * a visible "Default" chip so the user can see which model is the default
   * and switch back to it deliberately — independent of which row is
   * currently chosen. Cosmetic only: it never changes selection or emits.
   */
  defaultModel?: string | null
  /**
   * #1436: the provider the agent's default model is served under. With it,
   * the Default chip marks the exact (provider, model) row — a second
   * provider serving the same slug stays unmarked. Without it, the chip
   * falls back to marking the slug wherever it appears.
   */
  defaultProvider?: string | null
  /**
   * #2062 (visual audit F14): the list popup's minimum width.
   * - `'default'` — at least 18rem (U7-1), the trigger width if wider.
   * - `'wide'` — at least 28rem, the trigger width if wider. The chat
   *   composer's picker sits on a 160 px trigger with long `vendor/model`
   *   ids; at 18rem most of them were cut at their start (U8-B).
   * Both are capped at the free viewport width, so on a narrow screen the
   * U8-B start cut stays the last resort.
   */
  popoverWidth?: 'default' | 'wide'
  /**
   * Catalog mode: one heading per provider, with its models in the order the
   * caller gave them. Default: headings per vendor, newest model first.
   */
  groupByProvider?: boolean
  /**
   * Catalog mode: show each model's `name` instead of its id, in the rows and
   * on the trigger. The id stays the row's title and the emitted value.
   */
  showModelNames?: boolean
  /** Catalog mode: a short muted note at the end of a model's row. */
  modelNote?: (model: CatalogModel, providerId: string) => string | undefined
}

/** One rendered line of catalog mode: a vendor heading or a pickable model. */
type CatalogRow =
  | { kind: 'heading'; key: string; label: string }
  | {
      kind: 'model'
      key: string
      model: CatalogModel
      providerId: string
      recommended: boolean
    }

/** Height used to lay out the virtualised list, in px. Rows are a fixed size. */
const CATALOG_ROW_HEIGHT = 32
/**
 * Row slot on a coarse pointer, in px: the 44 px `--target-touch-minimum`
 * that CommandItem grows to there (FR-070, U6-1). The virtual list places rows
 * absolutely, so the slot must grow with the row or 44 px rows would overlap.
 */
const CATALOG_TOUCH_ROW_HEIGHT = 44

/** The hand-typed model: per letter without `entryKey`, else kept here until it is confirmed. */
function useTypedModel(entryKey: string | undefined, value: string, tabIndex: number, onChange: (model: string) => void) {
  const [draft, setDraft] = React.useState<{ key: string; text: string } | null>(null)
  if (entryKey === undefined) {
    return { drop: () => {}, area: {}, field: { value, onChange: (event: React.ChangeEvent<HTMLInputElement>) => onChange(event.target.value) } }
  }
  const text = draft?.key === entryKey ? draft.text : null
  const take = () => {
    if (text === null) return
    setDraft(null)
    if (text.trim() !== value) onChange(text.trim())
  }
  return {
    drop: () => setDraft(null),
    // On the area, not the field: moving on to "Back to catalogue picker" does not take the text yet.
    area: {
      onBlur: (event: React.FocusEvent<HTMLElement>) => {
        const windowLeft = !document.hasFocus() && document.activeElement === event.target
        if (!windowLeft && !event.currentTarget.contains(event.relatedTarget)) take()
      },
    },
    field: {
      value: text ?? value,
      autoFocus: true,
      // The same tab slot as "Back to catalogue picker", so Tab goes there next.
      tabIndex,
      onChange: (event: React.ChangeEvent<HTMLInputElement>) => setDraft({ key: entryKey, text: event.target.value }),
      onKeyDown: (event: React.KeyboardEvent) => {
        if (event.nativeEvent.isComposing || (event.key !== 'Enter' && (event.key !== 'Escape' || text === null))) return
        event.preventDefault()
        event.stopPropagation()
        if (event.key === 'Enter') take()
        else setDraft(null)
      },
    },
  }
}

/** Puts the focus on what replaced a pressed control: the box after going back,
 *  the search field after Retry, or the box when Retry ends without a list. */
function useFocusAfterSwap(catalogStatus: 'loading' | 'error' | 'ready', open: boolean) {
  const box = React.useRef<HTMLButtonElement | null>(null)
  const search = React.useRef<HTMLInputElement | null>(null)
  const next = React.useRef<'box' | 'list' | null>(null)
  React.useEffect(() => {
    // The person closed the list before Retry ended: the focus stays where they went.
    if (next.current === 'list' && !open) next.current = null
    if (next.current === null || (next.current === 'list' && catalogStatus !== 'ready')) return
    const lost = document.activeElement === null || document.activeElement === document.body
    if (next.current === 'box' || (lost && !search.current)) box.current?.focus()
    next.current = null
  })
  return {
    box,
    search,
    toBox: () => { next.current = 'box' },
    toList: () => { next.current = 'list'; search.current?.focus() },
  }
}

export function ModelSelector({ models, value, valueProvider, onChange, placeholder, disabled, providerGroups, triggerTestId, tabIndex = 0, itemTestIdPrefix, onUnknownModel, onPairChange, showUnresolvedIndicator = true, constrainToCatalog = false, allowFreeTextWhenEmpty = false, emptyCatalogHint, catalogStatus = 'ready', catalogErrorMessage, onRetryCatalog, keepTrigger = false, typedModelFor, variant = 'default', open: controlledOpen, onOpenChange: controlledOnOpenChange, label, catalogGroups, filterProviders, defaultModel, defaultProvider, popoverWidth = 'default', groupByProvider = false, showModelNames = false, modelNote }: ModelSelectorProps) {
  const [internalOpen, setInternalOpen] = React.useState(false)
  const isControlled = controlledOpen !== undefined
  const open = isControlled ? controlledOpen : internalOpen
  const setOpen = React.useCallback((next: boolean) => {
    if (isControlled) {
      controlledOnOpenChange?.(next)
    } else {
      setInternalOpen(next)
    }
  }, [isControlled, controlledOnOpenChange])
  const [query, setQuery] = React.useState('')
  // Unique id for the sr-only description the popover's aria-describedby
  // points at. useId() guarantees uniqueness even if multiple
  // ModelSelectors are mounted on the same page.
  const descriptionId = React.useId()

  // Catalogue-unreachable escape hatch (dead-end fix). A CONSTRAINED picker
  // (constrainToCatalog) intentionally cannot hold a non-catalogue value —
  // that rule is sound when the catalogue loaded and simply doesn't contain
  // the model. It stops being sound the moment the catalogue itself cannot
  // be produced at all (the `catalogStatus === 'error'` and the
  // connected-but-empty branches below): the operator is then blocked from
  // creating or editing ANY agent, forever, through no typo of their own —
  // e.g. Ollama configured with no local server running, where the /providers
  // call succeeds but that row's live model list comes back empty with a
  // `warning`. Retry (already wired via `onRetryCatalog`) is the first line
  // of recovery and costs nothing since it doesn't touch the "no free text"
  // rule at all. `manualOverride` is the deliberate, explicit fallback for
  // when retry keeps failing (a genuinely down local server won't start
  // itself): it lets the operator type the exact slug they know is correct,
  // clearly marked "unresolved" everywhere that value is shown afterward —
  // the SAME unresolved-chip machinery every unconstrained picker in the
  // product already uses for a free-text value, not a new, silent
  // free-for-all. It is reachable ONLY from the two states where the
  // catalogue could not be produced; a picker whose catalogue loaded fine
  // still refuses free text exactly as before.
  const [manualEntry, setManualEntry] = React.useState<{ key: string | undefined } | null>(null)
  const manualOverride = manualEntry !== null
  const setManualOverride = (on: boolean) => setManualEntry(on ? { key: typedModelFor } : null)
  const typedModel = useTypedModel(typedModelFor, value, tabIndex, onChange)
  const endManualEntry = () => {
    typedModel.drop()
    setManualOverride(false)
  }
  // Another chat never gets the field, or the unfinished text, of this one.
  if (manualEntry !== null && manualEntry.key !== typedModelFor) endManualEntry()
  const focusAfter = useFocusAfterSwap(catalogStatus, open)

  // ---------------------------------------------------------------------
  // ADR-068 FR-030 / FR-019 — catalog mode.
  //
  // Every hook below runs unconditionally and BEFORE this component's early
  // returns (error state, empty catalogue, text-input fallback). A hook placed
  // after them would be called on some renders and skipped on others, which
  // React forbids.
  // ---------------------------------------------------------------------
  const catalogMode = catalogGroups !== undefined
  // Call sites pass `filterProviders` as an inline object literal, so its
  // identity changes on every render. Memoise on its CONTENT instead.
  const filterKey = `${(filterProviders?.providerIds ?? []).join(',')}|${(filterProviders?.statuses ?? []).join(',')}`

  const visibleCatalogGroups = React.useMemo<ModelCatalogGroup[]>(() => {
    if (!catalogGroups) return []
    const ids = filterProviders?.providerIds
    const statuses = filterProviders?.statuses
    return catalogGroups.filter((group) => {
      if (ids && ids.length > 0 && !ids.includes(group.providerId)) return false
      if (statuses && statuses.length > 0 && !(group.status && statuses.includes(group.status))) return false
      return group.models.length > 0
    })
    // filterKey stands in for filterProviders (see above).
  }, [catalogGroups, filterKey])

  // FR-019 also narrows the legacy string groups, by id only — a string group
  // carries no status, so a `statuses` filter cannot apply to it.
  const effectiveProviderGroups = React.useMemo<ModelGroup[] | undefined>(() => {
    if (!providerGroups) return providerGroups
    const ids = filterProviders?.providerIds
    if (!ids || ids.length === 0) return providerGroups
    return providerGroups.filter((g) => g.providerId !== undefined && ids.includes(g.providerId))
  }, [providerGroups, filterKey])

  // FR-030 ordering + chips, computed once per catalog change. Recommended is
  // scoped PER PROVIDER (at most three each), so it is computed inside the
  // per-group loop rather than over the flattened list.
  const catalogRows = React.useMemo<CatalogRow[]>(() => {
    const rows: CatalogRow[] = []
    const multiProvider = visibleCatalogGroups.length > 1
    for (const group of visibleCatalogGroups) {
      const recommended = new Set(recommendedModelIds(group.models))
      const sections = groupByProvider
        ? [{ vendor: group.providerName, models: group.models }]
        : orderModels(group.models, { fallbackVendor: group.providerName })
      for (const vendorGroup of sections) {
        const vendorLabel = vendorGroup.vendor || group.providerName
        rows.push({
          kind: 'heading',
          key: `heading:${group.providerId}:${vendorGroup.vendor}`,
          // With one provider the vendor alone is unambiguous; with several,
          // two providers can both expose an "anthropic" vendor group.
          label:
            multiProvider && vendorLabel !== group.providerName
              ? `${group.providerName} · ${vendorLabel}`
              : vendorLabel,
        })
        for (const model of vendorGroup.models) {
          rows.push({
            kind: 'model',
            key: `${group.providerId}:${model.id}`,
            model,
            providerId: group.providerId,
            recommended: recommended.has(model.id),
          })
        }
      }
    }
    return rows
  }, [visibleCatalogGroups, groupByProvider])

  // The rows actually on screen: the query drops non-matching models, and any
  // heading whose whole group went with them.
  const visibleCatalogRows = React.useMemo<CatalogRow[]>(() => {
    const needle = query.trim().toLowerCase()
    if (needle === '') return catalogRows
    const kept: CatalogRow[] = []
    for (const row of catalogRows) {
      if (row.kind === 'heading') {
        kept.push(row)
        continue
      }
      if (
        row.model.id.toLowerCase().includes(needle) ||
        row.model.name.toLowerCase().includes(needle)
      ) {
        kept.push(row)
      }
    }
    // Drop headings left with no models under them.
    return kept.filter(
      (row, i) => row.kind === 'model' || (kept[i + 1] !== undefined && kept[i + 1].kind === 'model'),
    )
  }, [catalogRows, query])

  const catalogModelCount = catalogRows.reduce((n, r) => n + (r.kind === 'model' ? 1 : 0), 0)
  const visibleCatalogModelCount = visibleCatalogRows.reduce(
    (n, r) => n + (r.kind === 'model' ? 1 : 0),
    0,
  )
  // aria-posinset is 1-based over the models actually offered, so it has to be
  // assigned after filtering, not baked into catalogRows.
  const catalogPositions = React.useMemo(() => {
    const positions = new Map<string, number>()
    let pos = 0
    for (const row of visibleCatalogRows) {
      if (row.kind === 'model') positions.set(row.key, ++pos)
    }
    return positions
  }, [visibleCatalogRows])

  // FR-030: 100 renders whole, 101 does not.
  const virtualiseCatalog = catalogMode && shouldVirtualiseModelList(visibleCatalogModelCount)
  // U6-3: the list is held in state, not a ref. The popover mounts its
  // content one render after it opens (the portal waits for its own mount), so
  // a ref filled then never re-renders this component: the virtualiser kept no
  // scroll element, showed zero rows and the list said "No models found" until
  // something unrelated re-rendered. Setting state on attach re-renders once
  // and the virtualiser measures the list on the first open.
  const [catalogListElement, setCatalogListElement] = React.useState<HTMLDivElement | null>(null)
  const coarsePointer = useMediaQuery('(pointer: coarse)')
  const catalogRowHeight = coarsePointer ? CATALOG_TOUCH_ROW_HEIGHT : CATALOG_ROW_HEIGHT
  const catalogVirtualizer = useVirtualizer({
    count: virtualiseCatalog ? visibleCatalogRows.length : 0,
    getScrollElement: () => catalogListElement,
    estimateSize: () => catalogRowHeight,
    overscan: 10,
  })
  // A pointer change (a tablet's keyboard cover) changes the slot size; the
  // virtualiser caches row sizes, so it re-measures.
  React.useEffect(() => { catalogVirtualizer.measure() }, [catalogRowHeight, catalogVirtualizer])

  // #2062 (visual audit F14): the list opens on the current model. Each time
  // the popup opens, the chosen row is brought into view once — rows are
  // sorted, so the current model was often below the fold, its tick unseen.
  // Runs after every render while open until it has scrolled, because the
  // rows can arrive after the list element mounts (catalogue still loading).
  // A virtualised catalogue keeps only a window of rows in the DOM, so there
  // the virtualiser scrolls to the row's index instead. With nothing chosen the
  // plain list opens on the agent's default row, which then carries no tick.
  const scrolledToChosenRef = React.useRef(false)
  React.useEffect(() => {
    if (!open) {
      scrolledToChosenRef.current = false
      return
    }
    if (scrolledToChosenRef.current || !catalogListElement || (value === '' && !defaultModel)) return
    if (virtualiseCatalog) {
      const index = visibleCatalogRows.findIndex((row) =>
        row.kind === 'model'
        && row.model.id === value
        && (valueProvider === undefined || valueProvider === row.providerId))
      if (index >= 0) {
        catalogVirtualizer.scrollToIndex(index, { align: 'center' })
        scrolledToChosenRef.current = true
      }
      return
    }
    const chosenRow = catalogListElement.querySelector<HTMLElement>(
      value === '' ? '[cmdk-item][data-agent-default]' : '[cmdk-item][data-chosen]')
    if (chosenRow) {
      chosenRow.scrollIntoView({ block: 'center' })
      scrolledToChosenRef.current = true
    }
  })

  // Loading / error catalogue states pre-empt every other render path below.
  // A providers fetch that is still in flight, or has failed outright, must
  // never render as "no models available" — that copy reads as user error
  // ("you haven't connected a provider") when the real cause is transient:
  // CI observed exactly this, the gateway's upstream fetch to openrouter.ai
  // failing 9 times in a row with `context canceled` (zero successes) while
  // the /providers endpoint itself was healthy (a direct curl from the same
  // worker returned 200 in 0.46s) — and the picker still told the user no
  // provider was connected. `catalogStatus` defaults to `'ready'`, so a
  // caller that never sets it (every existing call site) is unaffected.
  // catalogStatus === 'loading' deliberately has NO early return: it renders
  // the SAME interactive combobox every other ready state does, and shows
  // "Loading models…" INSIDE the popover (see CommandList below).
  //
  // WHY (root-caused 2026-08-14, reproduced locally): this state used to
  // return a non-interactive <div role="status"> carrying triggerTestId —
  // an element that LOOKS like the trigger and answers to its test id, but
  // cannot be opened. The provider catalog is fetched live on every mount
  // (0.13s idle, measured 1.2-4.5s under a full e2e shard), so for that
  // whole window a click on "Model" hit the placeholder, did nothing, and
  // was LOST: when the catalog landed the real combobox replaced the div,
  // but nothing re-opened the popover. The user clicks, gets no feedback,
  // and must click again with no idea why. It failed the create-agent e2e
  // spec exactly this way — and passed in isolation, where the window is
  // ~0ms, which is why it read as flake for weeks.
  //
  // An earlier pass at this only changed the placeholder's TEXT (from a
  // false "Connect a provider in Settings" to "Loading models…"). That
  // fixed the lie and left the swallowed click untouched. Rendering one
  // trigger in every state is what actually fixes it.

  if (catalogStatus === 'error' && !manualOverride && !keepTrigger) {
    const isGhost = variant === 'ghost'
    return (
      <div
        data-testid={triggerTestId}
        role="alert"
        className={
          isGhost
            ? 'flex items-center gap-[var(--space-1)] h-7 rounded-md px-[var(--space-1)] text-[length:var(--type-utility-xs-size)]'
            : 'flex w-full items-center gap-[var(--space-2)] h-10 rounded-md border px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)]'
        }
        style={
          isGhost
            ? { color: 'var(--color-warning)' }
            : {
                borderColor: 'var(--color-warning)',
                backgroundColor: 'var(--color-surface-1)',
                color: 'var(--color-warning)',
              }
        }
      >
        <WarningCircle size={12} weight="fill" className="shrink-0" aria-hidden="true" />
        <span className="truncate text-[length:var(--type-utility-xs-size)] flex-1">
          {catalogErrorMessage ?? 'Failed to load providers'}
        </span>
        {onRetryCatalog && (
          <Button
            type="button"
            variant="ghost"
            onClick={onRetryCatalog}
            // Explicit tabIndex: src/lib/tabindex-convention.test.ts requires
            // every native interactive element in src/ to declare one — WebKit
            // does not make buttons tabbable by default, so an omitted tabIndex
            // silently costs keyboard users this control on Safari.
            tabIndex={tabIndex}
            data-testid={triggerTestId ? `${triggerTestId}-retry` : undefined}
            className="h-auto w-auto shrink-0 p-0 text-[length:var(--type-utility-xs-size)] font-medium underline underline-offset-2 hover:bg-transparent hover:opacity-80"
            style={{ color: 'var(--color-accent)' }}
          >
            Retry
          </Button>
        )}
        {/* Dead-end fix: Retry alone is not enough when the underlying
            problem is not transient (e.g. the network path really is down).
            "Enter manually" hands the operator the same free-text + always-
            visible "Unresolved" chip every unconstrained picker already
            uses for an unverified value — an explicit, visibly-flagged
            escape hatch, not a silent reopening of free text. */}
        <Button
          type="button"
          variant="ghost"
          onClick={() => setManualOverride(true)}
          tabIndex={tabIndex}
          data-testid={triggerTestId ? `${triggerTestId}-enter-manually` : undefined}
          className="h-auto w-auto shrink-0 p-0 text-[length:var(--type-utility-xs-size)] font-medium underline underline-offset-2 hover:bg-transparent hover:opacity-80"
          style={{ color: 'var(--color-muted)' }}
        >
          Enter manually
        </Button>
      </div>
    )
  }

  // Catalog mode counts as "has models" through its own groups; a filter that
  // matches nothing (FR-019) legitimately lands here as an empty catalogue.
  const catalogEmpty =
    models.length === 0 &&
    (!effectiveProviderGroups || effectiveProviderGroups.every((g) => g.models.length === 0)) &&
    catalogModelCount === 0

  // The list has arrived and replaces the field: typing for a live setting ends here.
  if (manualOverride && typedModelFor !== undefined && !catalogEmpty) endManualEntry()

  // Constrained empty-catalogue state. The operator decision is that a
  // non-catalogue model must not be selectable, so when there is nothing to
  // pick we render a disabled, non-editable placeholder rather than a
  // free-text input that would flag every value as "unresolved". The
  // onboarding bootstrap path (`allowFreeTextWhenEmpty`) is the one
  // exception — there the user must type the first slug for an
  // endpoint-less provider.
  // catalogStatus !== 'loading' is load-bearing: while the catalog is in
  // flight `models` is legitimately empty, and without this guard the
  // loading state falls into this disabled "no models" placeholder — the
  // same non-interactive, click-swallowing element the loading branch was
  // just fixed to stop rendering. Empty-because-loading is not
  // empty-because-there-is-nothing.
  //
  // Retry: a provider can report `status: "connected"` (credentials
  // resolvable) while its live models fetch itself failed (e.g. Ollama
  // configured with no local server reachable) — the backend represents
  // that as `models: []` plus a `warning`, NOT as `catalogStatus === 'error'`
  // (Provider.yaml: "Empty array when the upstream fetch fails ..."). Before
  // this fix that state was a dead end: the hint explained WHY but gave the
  // operator no way to try again short of closing the wizard and reopening
  // it, and the "Missing: Model" gate on Next never lifted. `onRetryCatalog`
  // re-runs the SAME providers fetch the "error" state's Retry button uses
  // (`onRetryProviders` → `providersQuery.refetch()`), so a fix made out of
  // band (starting the local server, correcting the endpoint) becomes
  // visible without leaving this screen. This does not reopen the no-free-
  // text rule: retrying can only ever populate the catalogue with real
  // entries, never make an arbitrary slug selectable.
  if (catalogEmpty && constrainToCatalog && !allowFreeTextWhenEmpty && !manualOverride && !keepTrigger && catalogStatus !== 'loading') {
    const isGhost = variant === 'ghost'
    const hint = emptyCatalogHint ?? 'No models available — connect a provider first'
    return (
      <div
        data-testid={triggerTestId}
        aria-disabled={isGhost ? undefined : true}
        className={
          isGhost
            ? 'flex w-full min-w-0 items-center gap-[var(--space-1)] h-7 pointer-coarse:min-h-[var(--target-touch-minimum)] rounded-md px-[var(--space-1)] text-[length:var(--type-utility-xs-size)] cursor-not-allowed opacity-70'
            : 'flex w-full items-center gap-[var(--space-2)] h-10 rounded-md border px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)] cursor-not-allowed opacity-70'
        }
        style={
          isGhost
            ? { color: 'var(--color-muted)' }
            : {
                borderColor: 'var(--color-border)',
                backgroundColor: 'var(--color-surface-1)',
                color: 'var(--color-muted)',
              }
        }
      >
        <span title={isGhost ? hint : undefined} className="truncate text-[length:var(--type-utility-xs-size)] flex-1">
          {hint}
        </span>
        {onRetryCatalog && (
          <Button
            type="button"
            variant="ghost"
            onClick={onRetryCatalog}
            // Explicit tabIndex, opted out of the parent's cursor-not-allowed
            // styling (this control itself IS actionable — only the picker
            // as a whole is not). See the `catalogStatus === 'error'` Retry
            // button above for the identical rationale on tabIndex.
            tabIndex={tabIndex}
            data-testid={triggerTestId ? `${triggerTestId}-retry` : undefined}
            className="h-auto w-auto shrink-0 p-0 cursor-pointer text-[length:var(--type-utility-xs-size)] font-medium underline underline-offset-2 hover:bg-transparent hover:opacity-80"
            style={{ color: 'var(--color-accent)' }}
          >
            Retry
          </Button>
        )}
        {/* Dead-end fix (see the block comment above): the operator decision
            was "non-catalogue model not selectable", which is sound only
            while a catalogue CAN be produced. When it genuinely cannot
            (Retry keeps coming back empty — a down local server does not
            start itself), "Enter manually" is the deliberate, explicit,
            visibly-flagged way out — never a silent reopening of free text
            for a picker whose catalogue is simply working fine. */}
        <Button
          ref={focusAfter.box}
          type="button"
          variant="ghost"
          onClick={() => setManualOverride(true)}
          tabIndex={tabIndex}
          data-testid={triggerTestId ? `${triggerTestId}-enter-manually` : undefined}
          className="h-auto w-auto shrink-0 p-0 cursor-pointer text-[length:var(--type-utility-xs-size)] font-medium underline underline-offset-2 hover:bg-transparent hover:opacity-80"
          style={{ color: 'var(--color-muted)' }}
        >
          Enter manually
        </Button>
      </div>
    )
  }

  // Text input mode — no models available.
  // Excluded while loading for the same reason as the branch above: an empty
  // `models` during the fetch means "not here YET", and falling into free-text
  // entry mid-load would swap the control out from under a user who is
  // waiting for a list — a second way to lose their interaction.
  // Typing for a live setting stays open while the list is asked for again.
  const typingWhileLoading = manualOverride && typedModelFor !== undefined
  if (catalogEmpty && (!keepTrigger || manualOverride) && (catalogStatus !== 'loading' || typingWhileLoading)) {
    // W6-C4 / G12: in text-input mode the trigger is just an <input>; we
    // surface the unresolved state via a small inline note beneath the
    // input when a non-empty value isn't in the supplied flat list (which
    // is always empty here, so EVERY non-empty value is unresolved).
    // A constrained bootstrap picker (onboarding manual provider) never
    // shows the warning — the typed slug becomes the catalogue.
    //
    // `overriding`: constrainToCatalog is still true, but the operator
    // explicitly clicked "Enter manually" from one of the two dead-end
    // states above (the catalogue could not be produced at all). Unlike the
    // bootstrap path (allowFreeTextWhenEmpty, where the typed slug IS the
    // catalogue by definition), this value is never trusted — it is flagged
    // "Unresolved" exactly like any other unconstrained free-text pick, and
    // a "back to catalogue" link lets the operator return once they'd
    // rather retry instead.
    const overriding = constrainToCatalog && manualOverride && !allowFreeTextWhenEmpty
    const valueUnresolved =
      showUnresolvedIndicator && (!constrainToCatalog || overriding) && value.trim() !== ''
    return (
      <div className="space-y-[var(--space-1)]" {...typedModel.area}>
        <Input
          {...typedModel.field}
          placeholder={placeholder ?? 'Enter model slug (e.g. MiniMax-M2.7)'}
          aria-label="Model slug"
          aria-invalid={valueUnresolved || undefined}
          aria-describedby={valueUnresolved ? `${descriptionId}-unresolved` : undefined}
          disabled={disabled}
          {...(triggerTestId ? { 'data-testid': triggerTestId } : {})}
          className="font-mono text-[length:var(--type-body-compact-size)]"
        />
        {overriding && (
          <Button
            type="button"
            variant="ghost"
            // Pressing it must not take the text by leaving the field first.
            onMouseDown={typedModelFor === undefined ? undefined : (event) => event.preventDefault()}
            onClick={() => {
              if (typedModelFor !== undefined) focusAfter.toBox()
              endManualEntry()
            }}
            tabIndex={tabIndex}
            data-testid={triggerTestId ? `${triggerTestId}-use-catalog` : undefined}
            className="h-auto w-auto p-0 text-[length:var(--type-caption-size)] font-medium underline underline-offset-2 hover:bg-transparent hover:opacity-80"
            style={{ color: 'var(--color-muted)' }}
          >
            ← Back to catalogue picker
          </Button>
        )}
        {valueUnresolved && (
          <p
            id={`${descriptionId}-unresolved`}
            data-testid={triggerTestId ? `${triggerTestId}-unresolved` : undefined}
            className="flex items-center gap-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-warning)]"
            role="status"
          >
            <WarningCircle size={11} weight="fill" aria-hidden="true" />
            Model not found in any connected provider — add a matching provider to use this model.
          </p>
        )}
      </div>
    )
  }

  // Build the effective flat model list (used for exactMatch check and allModels filter)
  const allModels: string[] = catalogMode
    ? visibleCatalogGroups.flatMap((g) => g.models.map((m) => m.id))
    : effectiveProviderGroups && effectiveProviderGroups.length > 0
      ? effectiveProviderGroups.flatMap((g) => g.models)
      : models

  // W6-C4 / G12: when the current `value` doesn't appear in the flat model
  // list, render an "unresolved" chip on the trigger. The chip persists
  // across re-renders (no toast, no flicker) so the user always knows the
  // saved value can't be routed at chat time.
  // A constrained picker can only hold a catalogue value, so the unresolved
  // state cannot occur — never render the chip there.
  const valueUnresolved =
    showUnresolvedIndicator && !constrainToCatalog && value.trim() !== '' && !isKnownModelSlugInList(value, allModels)

  // Combobox mode — searchable dropdown
  const chosenModel = showModelNames
    ? visibleCatalogGroups
        .find((g) => (valueProvider === undefined || g.providerId === valueProvider) && g.models.some((m) => m.id === value))
        ?.models.find((m) => m.id === value)
    : undefined
  const shownValue = chosenModel?.name ?? value
  const displayValue = shownValue || placeholder || 'Select a model...'
  // queryRaw: exact user input (preserved case) — used for save and display
  // queryLower: lowercased copy — used only for case-insensitive filtering and exactMatch
  const queryRaw = query.trim()
  const queryLower = queryRaw.toLowerCase()

  // Filter models by model name (not provider name) — case-insensitive comparison only
  const filterModel = (model: string) =>
    queryLower === '' || model.toLowerCase().includes(queryLower)

  const exactMatch = allModels.some((m) => m.toLowerCase() === queryLower)

  // O3: provider-headed sections even with one provider — always group when
  // providerGroups is provided with at least one non-empty group. This lets
  // the provider name act as a stable visual heading. Previously grouped only
  // when ≥2 providers, which hid the heading for single-provider installs.
  const groupsWithModels = effectiveProviderGroups
    ? effectiveProviderGroups
        .filter((g) => g.models.length > 0)
        // O3: sort models within each group alphabetically for consistent discovery.
        .map((g) => ({ ...g, models: [...g.models].sort((a, b) => a.localeCompare(b)) }))
    : []
  const useGrouped = groupsWithModels.length >= 1

  // H6 R2 (review round 1): the slug scan REMOVED from the pick path — when
  // two groups serve the same slug, a scan returns the FIRST one, which is a
  // cross-row guess, not the clicked row's provider. A row without provider
  // context now emits '' (unresolved) instead of another row's id.
  // H6 (provider hotfix 2026-10-13): the "chosen" half of the selection
  // identity. With `valueProvider` the check marks the (provider, model)
  // PAIR; without it (`undefined`) the legacy model-id match stands, so a
  // call site with no provider to compare against is unchanged. A row whose
  // group carries no `providerId` has nothing to compare and never
  // contradicts a known `valueProvider`.
  const matchesValueProvider = (rowProviderId: string | undefined): boolean =>
    valueProvider === undefined || rowProviderId === undefined || valueProvider === rowProviderId

  // #1436: the agent-default mark is pair-scoped like the chosen mark — with
  // a known default provider, only that provider's row for the slug carries
  // the chip; without one (legacy flat lists, unresolved agent provider) the
  // slug is marked wherever it appears.
  const isAgentDefaultRow = (model: string, rowProviderId: string | undefined): boolean =>
    !!defaultModel
    && defaultModel === model
    && (defaultProvider === undefined || defaultProvider === null || defaultProvider === ''
      || rowProviderId === undefined
      || defaultProvider === rowProviderId)

  // The chip itself: same token treatment as the Recommended chip (color-mix
  // over the accent token — never a raw rgba), uppercase label, no icon.
  const renderDefaultChip = () => (
    <span
      className="ml-[var(--space-2)] shrink-0 rounded border px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider"
      style={{
        backgroundColor: 'color-mix(in srgb, var(--color-accent) 15%, transparent)',
        color: 'var(--color-accent)',
        borderColor: 'color-mix(in srgb, var(--color-accent) 40%, transparent)',
      }}
    >
      Default
    </span>
  )

  // H6 (provider hotfix 2026-10-13): the ROW's providerId is the picked one —
  // never re-derived from the slug (see the removed scan above).
  const handleSelect = (model: string, rowProviderId?: string) => {
    onChange(model)
    onPairChange?.({ model, provider: rowProviderId ?? '' })
    setOpen(false)
    setQuery('')
  }

  const handleUnknownSelect = (model: string) => {
    onUnknownModel?.(model)
    onChange(model)
    setOpen(false)
    setQuery('')
  }

  // FR-030 catalog rendering. Headings are plain rows rather than CommandGroup
  // headings so that the virtualised and whole lists are the SAME row sequence
  // — a virtualiser can only window a flat list, and having one code path means
  // the 101st model cannot render differently from the 100th.
  const renderCatalogHeading = (row: Extract<CatalogRow, { kind: 'heading' }>) => (
    <div
      key={row.key}
      data-testid="model-selector-vendor-heading"
      role="presentation"
      className="px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider"
      style={{ color: 'var(--color-muted)' }}
    >
      {row.label}
    </div>
  )

  const renderCatalogItem = (row: Extract<CatalogRow, { kind: 'model' }>) => {
    // H6: pair identity — valueProvider narrows the check to the picked
    // provider's row (see matchesValueProvider).
    const chosen = value === row.model.id && matchesValueProvider(row.providerId)
    const note = modelNote?.(row.model, row.providerId)
    return (
      <CommandItem
        key={row.key}
        // H6 R2 (review round 1 — F1): cmdk identifies the keyboard-active row
        // by its item `value`, so two providers serving the same slug both
        // went aria-selected and Enter dispatched to the FIRST of them —
        // keyboard selection emitted the first provider even after the click
        // path was fixed. The value is the same (provider, model) pair the
        // check mark uses; the visible text and the emitted model slug are
        // unchanged (onSelect closes over both).
        value={`${row.providerId}:${row.model.id}`}
        onSelect={() => handleSelect(row.model.id, row.providerId)}
        data-model={row.model.id}
        // U7-2: a virtual row fills its slot exactly and clips anything taller
        // (a recommended badge made a row 33.19 px in a 32 px slot, so its
        // bottom edge picked the next model).
        className={virtualiseCatalog ? 'h-full overflow-hidden' : undefined}
        // FR-029: "chosen" is the operator's pick. cmdk's own aria-selected
        // tracks the keyboard cursor, which lands on the first row the moment
        // the list opens — it can never answer "did the user choose one?".
        data-chosen={chosen || undefined}
        data-recommended={row.recommended || undefined}
        // Virtualisation puts only a window of rows in the DOM; without these
        // a screen reader would announce "1 of 11" for a 359-model catalog.
        aria-setsize={visibleCatalogModelCount}
        aria-posinset={catalogPositions.get(row.key)}
        {...(itemTestIdPrefix ? { 'data-testid': `${itemTestIdPrefix}${row.model.id}` } : {})}
      >
        <Check
          size={14}
          className="mr-[var(--space-2)] shrink-0"
          style={{ opacity: chosen ? 1 : 0, color: 'var(--color-accent)' }}
        />
        {/* U6-6: the name keeps at least half the row and the badge gives way
            first (it truncates), so a recommended row is never badge-only.
            The title carries the full name when it is cut short.
            U8-B: the name is cut at its START (globals.css
            [data-id-start-cut]), so the end that tells models apart stays
            visible and the characters keep their order. */}
        {showModelNames ? (
          <span title={row.model.id} className="line-clamp-2 min-w-0 flex-1 break-words text-[length:var(--type-utility-xs-size)] leading-tight">{row.model.name}</span>
        ) : (
          <span data-id-start-cut="" title={row.model.id} className="min-w-[50%] flex-1 truncate font-mono text-[length:var(--type-utility-xs-size)]">{row.model.id}</span>
        )}
        {note && (
          <span className="ml-[var(--space-2)] shrink-0 text-[length:var(--type-caption-size)] text-[var(--color-muted)]">{note}</span>
        )}
        {row.recommended && (
          <span
            className="ml-[var(--space-2)] min-w-0 truncate rounded border px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider"
            style={{
              backgroundColor: 'color-mix(in srgb, var(--color-accent) 15%, transparent)',
              color: 'var(--color-accent)',
              borderColor: 'color-mix(in srgb, var(--color-accent) 40%, transparent)',
            }}
          >
            {RECOMMENDED_CHIP_LABEL}
          </span>
        )}
        {isAgentDefaultRow(row.model.id, row.providerId) && renderDefaultChip()}
      </CommandItem>
    )
  }

  const renderCatalogRow = (row: CatalogRow) =>
    row.kind === 'heading' ? renderCatalogHeading(row) : renderCatalogItem(row)

  const catalogList = virtualiseCatalog ? (
    // Above model-ordering's virtualisation threshold the list is windowed:
    // OpenRouter's 359 rows are ~360 DOM nodes of pure scroll cost otherwise.
    <div
      style={{ height: catalogVirtualizer.getTotalSize(), width: '100%', position: 'relative' }}
      data-testid="model-selector-virtual-list"
    >
      {catalogVirtualizer.getVirtualItems().map((virtualRow) => {
        const row = visibleCatalogRows[virtualRow.index]
        if (!row) return null
        return (
          <div
            key={virtualRow.key}
            style={{
              position: 'absolute',
              top: 0,
              left: 0,
              width: '100%',
              height: virtualRow.size,
              transform: `translateY(${virtualRow.start}px)`,
            }}
          >
            {renderCatalogRow(row)}
          </div>
        )
      })}
    </div>
  ) : (
    <div className="p-[var(--space-1)]">{visibleCatalogRows.map(renderCatalogRow)}</div>
  )

  const isGhost = variant === 'ghost'
  const listFailed = catalogStatus === 'error' && keepTrigger
  const listFailedText = catalogErrorMessage ?? 'Failed to load providers'
  // The list picks its marked row on every Enter inside it; on a button Enter presses the button.
  // Its buttons follow the search field in the normal tab order, not the trigger's place in the page.
  const keepEnterOnButton = (event: React.KeyboardEvent) => { if (event.key === 'Enter') event.stopPropagation() }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          ref={focusAfter.box}
          type="button"
          role="combobox"
          variant="ghost"
          aria-expanded={open}
          aria-busy={catalogStatus === 'loading' || undefined}
          aria-label={
            label
              // FR-029: with no value the accessible name is the caller's label
              // verbatim ("Model for your first agent"), nothing appended.
              ? value
                ? `${label}, currently ${shownValue}${valueUnresolved ? ' (unresolved)' : ''}`
                : label
              : value
                ? `Model selector, currently ${shownValue}${valueUnresolved ? ' (unresolved)' : ''}`
                : `Model selector, ${displayValue}`
          }
          aria-invalid={valueUnresolved || undefined}
          aria-describedby={valueUnresolved ? `${descriptionId}-unresolved` : listFailed ? `${descriptionId}-list-failed` : undefined}
          disabled={disabled}
          tabIndex={tabIndex}
          data-testid={triggerTestId}
          data-unresolved={valueUnresolved || undefined}
          className={
            isGhost
              ? 'h-7 w-full min-w-0 justify-start gap-[var(--space-1)] rounded-md px-[var(--space-1)] font-[var(--font-weight-regular)] text-[length:var(--type-utility-xs-size)] disabled:cursor-not-allowed hover:bg-[var(--color-surface-2)]'
              : 'h-10 w-full justify-between gap-[var(--space-2)] rounded-md border px-[var(--space-2-5)] py-[var(--space-2)] font-[var(--font-weight-regular)] text-[length:var(--type-body-compact-size)] disabled:cursor-not-allowed'
          }
          style={
            isGhost
              ? { color: 'var(--color-muted)' }
              : {
                  borderColor: open ? 'var(--color-accent)' : valueUnresolved ? 'var(--color-warning)' : 'var(--color-border)',
                  backgroundColor: 'var(--color-surface-1)',
                  color: value ? 'var(--color-secondary)' : 'var(--color-muted)',
                }
          }
        >
          <span className="flex items-center gap-[var(--space-2)] min-w-0 flex-1">
            <span className="truncate font-mono text-[length:var(--type-body-compact-size)]">{displayValue}</span>
            {valueUnresolved && (
              <span
                id={`${descriptionId}-unresolved`}
                data-testid={triggerTestId ? `${triggerTestId}-unresolved` : undefined}
                className="inline-flex shrink-0 items-center gap-[var(--space-1)] px-[var(--space-1)] py-[var(--space-0-5)] rounded text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider border"
                style={{
                  backgroundColor: 'color-mix(in srgb, var(--color-warning) 15%, transparent)',
                  color: 'var(--color-warning)',
                  borderColor: 'color-mix(in srgb, var(--color-warning) 40%, transparent)',
                }}
                role="status"
              >
                <WarningCircle size={10} weight="fill" aria-hidden="true" />
                Unresolved
              </span>
            )}
            {listFailed && (
              <span id={`${descriptionId}-list-failed`} title={listFailedText} className="inline-flex shrink-0" style={{ color: 'var(--color-warning)' }}>
                <WarningCircle size={12} weight="fill" aria-hidden="true" />
                <span className="sr-only">{listFailedText}</span>
              </span>
            )}
          </span>
          <CaretUpDown size={14} className="shrink-0 opacity-50" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        // U6-6: Tailwind v4 compiles `w-[--x]` to the invalid `width: --x`,
        // which left this popup at the primitive's narrow default width.
        // U7-1: at least 18rem (the agent form's trigger is ~110 px at 390),
        // the trigger width if wider, capped at the free viewport width.
        // #2062: `popoverWidth="wide"` raises the floor to 28rem (see the prop).
        className={popoverWidth === 'wide'
          ? 'w-[max(28rem,var(--radix-popover-trigger-width))] max-w-[var(--radix-popover-content-available-width)] p-0'
          : 'w-[max(18rem,var(--radix-popover-trigger-width))] max-w-[var(--radix-popover-content-available-width)] p-0'}
        align="start"
        // WAI-ARIA Combobox Pattern 1.2 (WCAG 1.3.1, 2.4.6, 4.1.2):
        // the trigger above carries `role="combobox"` + `aria-expanded`
        // + `aria-controls` (via PopoverTrigger), and the picker is a
        // generic container for the Command listbox below. We do NOT
        // set `role="dialog"` + `aria-modal="true"` because Radix
        // Popover is intentionally non-modal — there is no focus trap
        // or inert overlay, so claiming modal semantics would mislead
        // screen-reader users. The sr-only <p> below provides the
        // longer description via `aria-describedby` so the combobox
        // has an accessible name and description. The description id is
        // generated via useId() to keep it unique if multiple
        // ModelSelectors ever mount on the same page.
        aria-label="Select model"
        aria-describedby={descriptionId}
      >
        <p id={descriptionId} className="sr-only">
          {/* #1492: the "Use your-slug" row below is hidden when
              constrainToCatalog is set, so the description must not
              promise it there. */}
          {constrainToCatalog
            ? 'Search or scroll to pick a model from the list. Press Enter on a suggestion to select it.'
            : 'Search or scroll to pick a model from the list. Press Enter on a suggestion to select it, or type a custom model slug and choose “Use your-slug” to save the exact value.'}
        </p>
        {/* shouldFilter=false: we handle filtering ourselves so search targets model name only */}
        <Command shouldFilter={false}>
          {/* data-no-focus-ring: the sanctioned opt-out for a composite widget
              whose focus is shown by its parent surface (globals.css, "Central
              focus ring"). This input is auto-focused the instant the popover
              opens and is the only focusable thing in it, so the gold ring
              fires immediately on every open and boxes a field the bordered
              popover already frames — noise, not a focus cue. Same rationale
              as the chat textarea inside the composer card. Operator-requested
              2026-08-13. */}
          <CommandInput
            ref={focusAfter.search}
            data-no-focus-ring
            placeholder="Search models..."
            value={query}
            onValueChange={setQuery}
          />
          {/* Above the scrolling rows: the list opens on the marked row, which would hide it. */}
          {listFailed && (
            <div
              role="alert"
              className="flex items-center gap-[var(--space-2)] px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)]"
              style={{ color: 'var(--color-warning)' }}
            >
              <WarningCircle size={14} weight="fill" className="shrink-0" aria-hidden="true" />
              <span className="min-w-0 flex-1">{listFailedText}</span>
              {onRetryCatalog && (
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  onClick={() => { focusAfter.toList(); onRetryCatalog() }}
                  onKeyDown={keepEnterOnButton}
                  tabIndex={0}
                  data-testid={triggerTestId ? `${triggerTestId}-retry` : undefined}
                >
                  Retry
                </Button>
              )}
            </div>
          )}
          <CommandList ref={setCatalogListElement} style={{ maxHeight: 300 }}>
            {catalogStatus === 'loading' ? (
              <div
                className="flex items-center gap-[var(--space-2)] px-[var(--space-2-5)] py-[var(--space-4)] text-[length:var(--type-body-compact-size)]"
                style={{ color: 'var(--color-muted)' }}
                role="status"
                aria-live="polite"
                data-testid={triggerTestId ? `${triggerTestId}-loading` : undefined}
              >
                <CircleNotch size={14} className="animate-spin shrink-0" aria-hidden="true" />
                <span>Loading models…</span>
              </div>
            ) : !listFailed && (
              <CommandEmpty>No models found.</CommandEmpty>
            )}
            {keepTrigger && catalogEmpty && catalogStatus !== 'loading' && (
              <Button
                type="button"
                variant="link"
                size="sm"
                onClick={() => { setOpen(false); setManualOverride(true) }}
                onKeyDown={keepEnterOnButton}
                tabIndex={0}
                data-testid={triggerTestId ? `${triggerTestId}-enter-manually` : undefined}
              >
                Enter manually
              </Button>
            )}
            {catalogMode ? (
              catalogList
            ) : useGrouped ? (
              // ≥2 providers: render one CommandGroup per provider with a heading
              groupsWithModels.map((group) => {
                const filteredModels = group.models.filter(filterModel)
                if (filteredModels.length === 0) return null
                return (
                  <CommandGroup
                    key={group.providerName}
                    heading={group.providerName}
                  >
                    {filteredModels.map((model) => {
                      // H6: pair identity — valueProvider narrows the check to
                      // the picked provider's row (see matchesValueProvider).
                      // data-chosen: same chosen-marker contract the catalog
                      // path uses (cmdk's own aria-selected tracks the
                      // keyboard cursor, never the user's pick).
                      const chosen = value === model && matchesValueProvider(group.providerId)
                      return (
                        <CommandItem
                          key={model}
                          // H6 R2 (review round 1 — F1): provider/model-qualified
                          // cmdk identity — see the catalog path above for why
                          // the bare slug made keyboard Enter pick the first
                          // provider's row. providerName (the CommandGroup key)
                          // stands in when a legacy group carries no providerId,
                          // keeping values unique across groups.
                          value={`${group.providerId ?? group.providerName}:${model}`}
                          onSelect={() => handleSelect(model, group.providerId)}
                          data-chosen={chosen || undefined}
                          data-agent-default={isAgentDefaultRow(model, group.providerId) || undefined}
                          {...(itemTestIdPrefix ? { 'data-testid': `${itemTestIdPrefix}${model}` } : {})}
                        >
                          <Check
                            size={14}
                            className="mr-[var(--space-2)] shrink-0"
                            style={{ opacity: chosen ? 1 : 0, color: 'var(--color-accent)' }}
                          />
                          {/* U7-1: a long name is cut short with an ellipsis; the full name stays on the row.
                              U8-B: cut at the start (globals.css [data-id-start-cut]). */}
                          <span data-id-start-cut="" title={model} className="min-w-0 flex-1 truncate font-mono text-[length:var(--type-utility-xs-size)]">{model}</span>
                          {isAgentDefaultRow(model, group.providerId) && renderDefaultChip()}
                        </CommandItem>
                      )
                    })}
                  </CommandGroup>
                )
              })
            ) : (
              // Single provider or flat list
              <CommandGroup>
                {(providerGroups && groupsWithModels.length === 1
                  ? groupsWithModels[0].models
                  : models
                )
                  .filter(filterModel)
                  .map((model) => {
                    // H6 R2 (review round 1): this branch only renders when
                    // there are NO non-empty provider groups (≥1 group takes
                    // the grouped branch above — O3 made grouping always-on),
                    // so a row here has no provider context on either side:
                    // matchesValueProvider(undefined) is the legacy model-id
                    // match, and the emitted provider is '' (unresolved).
                    // data-chosen: same chosen-marker contract the catalog
                    // path uses.
                    const chosen = value === model && matchesValueProvider(undefined)
                    return (
                      <CommandItem
                        key={model}
                        value={model}
                        onSelect={() => handleSelect(model)}
                        data-chosen={chosen || undefined}
                        data-agent-default={isAgentDefaultRow(model, undefined) || undefined}
                        {...(itemTestIdPrefix ? { 'data-testid': `${itemTestIdPrefix}${model}` } : {})}
                      >
                        <Check
                          size={14}
                          className="mr-[var(--space-2)] shrink-0"
                          style={{ opacity: chosen ? 1 : 0, color: 'var(--color-accent)' }}
                        />
                        {/* U8-B: cut at the start, like the grouped rows. */}
                        <span data-id-start-cut="" title={model} className="min-w-0 flex-1 truncate font-mono text-[length:var(--type-utility-xs-size)]">{model}</span>
                        {isAgentDefaultRow(model, undefined) && renderDefaultChip()}
                      </CommandItem>
                    )
                  })}
              </CommandGroup>
            )}
            {queryRaw && !exactMatch && !constrainToCatalog && (
              <CommandGroup>
                <CommandItem
                  value={`custom:${queryLower}`}
                  onSelect={() => handleUnknownSelect(queryRaw)}
                >
                  <Keyboard size={14} className="mr-[var(--space-2)] shrink-0" style={{ color: 'var(--color-muted)' }} />
                  <span className="text-[length:var(--type-utility-xs-size)]">
                    Use "<span className="font-mono" style={{ color: 'var(--color-accent)' }}>{queryRaw}</span>"
                  </span>
                </CommandItem>
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
