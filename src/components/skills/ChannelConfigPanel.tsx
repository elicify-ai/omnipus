import { useState, useEffect, useRef } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  Eye,
  EyeSlash,
  FloppyDisk,
  Lightning,
} from '@phosphor-icons/react'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SmartSelect } from '@/components/ui/smart-select'
import { ErrorState } from '@/components/ui/error-state'
import {
  fetchChannelConfig,
  configureChannel,
  enableChannel,
  fetchChannelOutbound,
  fetchChannelRouting,
  setChannelRouting,
  fetchAgents,
  fetchWorkspace,
  isWorker,
  isApiError,
  programsQueryKeys,
} from '@/lib/api'
import { getChannelFields, splitIdListText, type ChannelField } from '@/lib/channel-fields'
import { AdvancedDisclosure } from '@/components/shared/AdvancedDisclosure'
import { useUiStore } from '@/store/ui'
import { WHATSAPP_CHANNEL_ID } from './whatsappChannelId'
import { WhatsAppNativeNotice } from './WhatsAppNativeNotice'
import { ChannelProgramsSection } from './ChannelProgramsSection'
import { ChannelOutboundSection } from '@/components/connectors/ChannelOutboundSection'
import { getWhatsAppEnableErrorMessage } from '@/lib/whatsappEnableError'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import type { ChannelConfigureResponse, ChannelRejectedSenders } from '@/lib/api/generated/openapi-types'
import {
  availabilityText,
  describeConfigureOutcome,
  type ConfigureOutcomeView,
} from './channelConfigureOutcome'

// CONFIGURED_SENTINEL is the backend's redaction placeholder for stored secrets
// (pkg/gateway/rest.go redactChannelConfig). GET responses carry it instead of
// the real value. It must NEVER be hydrated into a visible form field (that
// looks like a real, revealable secret — the eye-toggle would "reveal" the
// literal word "[configured]" — and a naive edit, e.g. backspacing one
// character, would submit "[configured" as a brand-new secret, destroying the
// stored credential). The hydration effect below strips it to an empty string
// and records the field in `hasStoredSecret` instead; buildSubmitPayload then
// OMITS any still-empty redactable field so the stored credential survives
// untouched. See EmailMailboxPanel's password field for the same write-only
// pattern.
const CONFIGURED_SENTINEL = '[configured]'

// STORED_SECRET_PLACEHOLDER replaces a redactable field's normal placeholder
// when a secret is already stored for it — the field itself always hydrates
// empty (never the sentinel, never the real value).
const STORED_SECRET_PLACEHOLDER = '(stored — enter a new value to replace)'

// STORED_SECRET_HELP_NOTE is shown under a redactable field instead of (or
// alongside) its catalog helpText when a secret is already stored, so the
// "leave blank to keep it" behavior is discoverable, not just inferred from
// the placeholder.
const STORED_SECRET_HELP_NOTE = 'A value is already stored — leave blank to keep it.'

interface ChannelConfigPanelProps {
  channelId: string
  channelName: string
  open: boolean
  onOpenChange: (open: boolean) => void
  /**
   * Capability flag from the channel's ChannelEntry (#299): whether this server
   * build can run native WhatsApp (whatsmeow). Only `false` gates the WhatsApp
   * linked-device QR pairing UI; `undefined`/`true` are treated as available so
   * the QR renders by default ("the UI must only offer what the binary can do").
   */
  nativeAvailable?: boolean
  /** Current ChannelEntry.enabled from the parent's live channels query. */
  enabled?: boolean
  /** A failed channels readback is unknown, not a confirmed disabled state. */
  enabledStateUnknown?: boolean
  /**
   * ChannelEntry.rejected_senders from the parent's live channels query
   * (channels spec FR-061): present only when the running adapter ignored at
   * least one message from a sender not on its allowed list.
   */
  rejectedSenders?: ChannelRejectedSenders
}

// #326: Map raw snake_case API field keys to human-readable labels using the
// channel descriptor. E.g. "bot_token" → "Bot Token".
// Dev-mode: emits console.warn for any snake_case token that looks like a field
// name but has no mapping — surfacing descriptor/backend drift early.
function mapErrorsToHumanLabels(
  fields: ChannelField[],
  raw: string,
): string {
  // Build a lookup from key → label for this channel.
  const labelMap: Record<string, string> = {}
  for (const f of fields) {
    // Support flat key and dotted key (e.g. "group_trigger.mention_only").
    labelMap[f.key] = f.label
    // Also map the leaf part of dotted keys (e.g. "mention_only" → label).
    if (f.key.includes('.')) {
      const leaf = f.key.split('.').pop()
      if (leaf) labelMap[leaf] = f.label
    }
  }

  const unmapped: string[] = []

  // Replace every snake_case token that matches a known field key; collect
  // candidates that look like field identifiers but have no mapping for
  // observability (dev-mode only, never in production log spam).
  const result = raw.replace(/\b([a-z][a-z0-9_]*)\b/g, (match) => {
    if (labelMap[match]) return labelMap[match]
    // Only flag tokens that look like field names (contain underscore or are
    // long enough to plausibly be an api key), not common English words.
    if (match.includes('_') || match.length > 12) {
      unmapped.push(match)
    }
    return match
  })

  if (import.meta.env.DEV && unmapped.length > 0) {
    console.warn(
      '[ChannelConfigPanel] mapErrorsToHumanLabels: unmapped snake_case tokens in error message — add to channel descriptor or check for backend/descriptor drift:',
      unmapped,
      '| raw message:', raw,
    )
  }

  return result
}

function PasswordField({
  field,
  value,
  onChange,
  hasStoredSecret,
  ariaDescribedBy,
  ariaInvalid,
}: {
  field: ChannelField
  value: string
  onChange: (val: string) => void
  hasStoredSecret?: boolean
  ariaDescribedBy?: string
  ariaInvalid?: boolean
}) {
  const [visible, setVisible] = useState(false)
  return (
    <div className="relative">
      <Input
        id={`field-${field.key}`}
        type={visible ? 'text' : 'password'}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={hasStoredSecret ? STORED_SECRET_PLACEHOLDER : field.placeholder}
        className="pr-[var(--space-5)] font-mono text-[length:var(--type-utility-xs-size)]"
        autoComplete="off"
        aria-describedby={ariaDescribedBy}
        aria-invalid={ariaInvalid || undefined}
      />
      <IconButton
        type="button"
        size="sm"
        variant="ghost"
        onClick={() => setVisible((v) => !v)}
        className="absolute right-2.5 top-1/2 -translate-y-1/2 h-auto w-auto p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)] transition-colors"
        aria-label={visible ? 'Hide password' : 'Show password'}
      >
        {visible ? <EyeSlash size={13} /> : <Eye size={13} />}
      </IconButton>
    </div>
  )
}

// HelperLink renders the helpText and optional helpLink for a channel field.
// LOCAL component — single consumer (ChannelConfigPanel); see spec §2, M-11.
// Rendered as a one-liner under the input.
function HelperLink({ field, storedNote }: { field: ChannelField; storedNote?: string }) {
  if (!field.helpText && !field.helpLink && !storedNote) return null
  return (
    <p id={`help-${field.key}`} className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
      {storedNote}
      {storedNote && (field.helpText || field.helpLink) && ' '}
      {field.helpText}
      {field.helpText && field.helpLink && ' '}
      {field.helpLink && (
        <a tabIndex={0}
          href={field.helpLink.url}
          target="_blank"
          rel="noopener noreferrer"
          className="underline text-[var(--color-accent)] hover:text-[var(--color-accent)]/80 transition-colors"
        >
          {field.helpLink.label}
        </a>
      )}
    </p>
  )
}

// ── Dotted-key helpers ────────────────────────────────────────────────────────
//
// Both functions support exactly one level of nesting (a.b), which is the
// only depth used in the channel descriptor today.  Deep nesting (a.b.c)
// would require a recursive implementation — extend when needed.

/**
 * Return a shallow-merged copy of `obj` with `dottedKey` set to `value`.
 * "group_trigger.mention_only" → obj["group_trigger"]["mention_only"] = value.
 * Flat keys are set directly.
 */
function setNested(
  obj: Record<string, unknown>,
  dottedKey: string,
  value: unknown,
): Record<string, unknown> {
  if (!dottedKey.includes('.')) {
    return { ...obj, [dottedKey]: value }
  }
  const dot = dottedKey.indexOf('.')
  const parent = dottedKey.slice(0, dot)
  const child = dottedKey.slice(dot + 1)
  return {
    ...obj,
    [parent]: {
      ...((obj[parent] as Record<string, unknown>) ?? {}),
      [child]: value,
    },
  }
}

/**
 * Read `dottedKey` from `obj`.
 * "group_trigger.mention_only" → (obj["group_trigger"] ?? {})["mention_only"].
 * Flat keys are read directly.
 */
function getNested(obj: Record<string, unknown>, dottedKey: string): unknown {
  if (!dottedKey.includes('.')) return obj[dottedKey]
  const dot = dottedKey.indexOf('.')
  const parent = dottedKey.slice(0, dot)
  const child = dottedKey.slice(dot + 1)
  return (obj[parent] as Record<string, unknown> | undefined)?.[child]
}

// Google Chat auth method groups for the pick-one radio (#324 / US-C2).
type GChatAuthMethod = 'webhook' | 'service_account'

const GCHAT_AUTH_OPTIONS: Array<{ value: GChatAuthMethod; label: string; description: string }> = [
  {
    value: 'webhook',
    label: 'Webhook URL',
    description: 'Simplest setup — send messages to a Google Chat space via an incoming webhook.',
  },
  {
    value: 'service_account',
    label: 'Service account',
    description: 'Full bot mode — create spaces, post as a bot, receive events.',
  },
]

// ChannelFieldRow renders a single field with its label, input, and help text.
// The `descriptionId` is used as the aria-describedby target for the sheet.
function ChannelFieldRow({
  field,
  getValue,
  setValue,
  error,
  hasStoredSecret,
}: {
  field: ChannelField
  getValue: (key: string) => unknown
  setValue: (key: string, value: unknown) => void
  error?: string
  hasStoredSecret?: boolean
}) {
  // Validation-error association triple: (a) the error <p> owns a stable id,
  // (b) the input's aria-describedby points at it when present, else at the
  // help/stored-note paragraph when one renders, never dangling, (c)
  // aria-invalid on the control itself.
  const errorId = `error-${field.key}`
  const isRedactable = field.type === 'password' || field.type === 'textarea'
  const showStoredNote = isRedactable && hasStoredSecret === true
  const hasHelp = Boolean(field.helpText || field.helpLink || showStoredNote)
  const describedBy = error ? errorId : hasHelp ? `help-${field.key}` : undefined
  const invalid = error ? true : undefined

  return (
    <div className="space-y-[var(--space-2)]">
      <Label
        htmlFor={`field-${field.key}`}
        id={`field-label-${field.key}`}
      >
        {field.label}
        {field.required && (
          <span className="text-[var(--color-error)] ml-[var(--space-0-5)]">*</span>
        )}
      </Label>

      {field.type === 'toggle' ? (
        <div className="flex items-center gap-[var(--space-2)] py-[var(--space-1)]">
          <Switch
            id={`field-${field.key}`}
            checked={Boolean(getValue(field.key))}
            onCheckedChange={(checked) => setValue(field.key, checked)}
            aria-describedby={describedBy}
            aria-invalid={invalid}
            aria-labelledby={`field-label-${field.key}`}
          />
        </div>
      ) : field.type === 'password' ? (
        <PasswordField
          field={field}
          value={String(getValue(field.key) ?? '')}
          onChange={(val) => setValue(field.key, val)}
          hasStoredSecret={showStoredNote}
          ariaDescribedBy={describedBy}
          ariaInvalid={invalid}
        />
      ) : field.type === 'textarea' ? (
        <Textarea
          id={`field-${field.key}`}
          value={String(getValue(field.key) ?? '')}
          onChange={(e) => setValue(field.key, e.target.value)}
          placeholder={showStoredNote ? STORED_SECRET_PLACEHOLDER : field.placeholder}
          className="font-mono text-[length:var(--type-utility-xs-size)] resize-none h-20"
          aria-describedby={describedBy}
          aria-invalid={invalid}
        />
      ) : (
        <Input
          id={`field-${field.key}`}
          type={field.type === 'number' ? 'number' : 'text'}
          value={field.type === 'list' ? listFieldText(getValue(field.key)) : String(getValue(field.key) ?? '')}
          onChange={(e) =>
            setValue(
              field.key,
              field.type === 'number'
                ? e.target.value === '' ? '' : Number(e.target.value)
                : e.target.value,
            )
          }
          placeholder={field.placeholder}
          className="text-[length:var(--type-utility-xs-size)]"
          aria-describedby={describedBy}
          aria-invalid={invalid}
        />
      )}

      {error ? (
        <p id={errorId} role="alert" className="text-[length:var(--type-caption-size)] text-[var(--color-error)]">{error}</p>
      ) : (
        <HelperLink field={field} storedNote={showStoredNote ? STORED_SECRET_HELP_NOTE : undefined} />
      )}
    </div>
  )
}

// validateRequired serves the same purpose as EmailMailboxPanel's `validate`
// — required-field pre-check now runs at save time (the removed Test button
// used to run an equivalent check before hitting /test; that logic moved
// here, see FR "Stage 1 of the channel-Test redesign") — though the two are
// mechanically different: this one derives required-ness from the channel
// field descriptor (+ the selected GChat authGroup), while EmailMailboxPanel's
// checks a fixed set of named fields.
//
// Google Chat's webhook_url/service_account_json are a mutually-exclusive
// pick-one — neither carries `required: true` in the catalog (either one is
// valid depending on the chosen auth method), but whichever group is
// currently selected must be filled before Save. Treat the selected group's
// field as required even without the flag.
//
// `hasStoredSecret` (keyed by field.key) marks redactable fields that already
// have a credential stored server-side. Those fields always hydrate BLANK
// (the sentinel never round-trips into form state — see CONFIGURED_SENTINEL),
// so a blank value alone can no longer distinguish "never configured" from
// "configured, just not retyped". A stored secret satisfies the requirement.
function validateRequired(
  fields: ChannelField[],
  getValue: (key: string) => unknown,
  isGoogleChat: boolean,
  gChatAuthMethod: GChatAuthMethod,
  hasStoredSecret: Record<string, boolean>,
): Record<string, string> {
  const errors: Record<string, string> = {}
  for (const f of fields) {
    // Only check fields visible in the current context (authGroup filtering for GChat).
    if (isGoogleChat && f.authGroup && f.authGroup !== gChatAuthMethod) continue
    const isRequired = f.required || (isGoogleChat && f.authGroup === gChatAuthMethod)
    if (!isRequired) continue
    if (hasStoredSecret[f.key]) continue
    const val = getValue(f.key)
    if (val === undefined || val === null || val === '') {
      errors[f.key] = `${f.label} is required`
    }
  }
  return errors
}

// listFieldText shows a 'list' field's value in its text box: a saved list
// reads "a, b"; text the user is typing (or an older saved string) shows as is.
function listFieldText(value: unknown): string {
  if (Array.isArray(value)) return value.map(String).join(', ')
  return String(value ?? '')
}

// focusFirstInvalidField moves keyboard/AT focus to the first field with a
// validation error after a blocked Save — otherwise the error is set but
// nothing tells a keyboard or screen-reader user where to go. `errors` keys
// follow field-catalog order (validateRequired iterates `fields` in order),
// which matches the panel's visual/tab order.
function focusFirstInvalidField(errors: Record<string, string>) {
  const firstKey = Object.keys(errors)[0]
  if (!firstKey) return
  requestAnimationFrame(() => {
    document.getElementById(`field-${firstKey}`)?.focus()
  })
}

export function ChannelConfigPanel({
  channelId,
  channelName,
  open,
  onOpenChange,
  nativeAvailable,
  enabled,
  enabledStateUnknown = false,
  rejectedSenders,
}: ChannelConfigPanelProps) {
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()
  const fields = getChannelFields(channelId)

  const isDirtyRef = useRef(false)
  const markDirty = () => { isDirtyRef.current = true }
  // 'list' fields the user has typed into since the panel opened. Their text
  // is split into ids on submit (U7); an untouched value travels as loaded.
  const editedListKeysRef = useRef(new Set<string>())

  const [formValues, setFormValues] = useState<Record<string, unknown>>({})
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  // Which redactable (password/textarea) fields already have a secret stored
  // server-side — derived from the hydration effect below, never from
  // formValues (which never carries the sentinel). Drives the "(stored —
  // enter a new value to replace)" placeholder/help note and satisfies
  // required-field validation without requiring a retype.
  const [hasStoredSecret, setHasStoredSecret] = useState<Record<string, boolean>>({})
  // Subscribe after Configure succeeds, before Enable settles. This is only
  // observation interest, never evidence that the channel enabled or started.
  const [configuredForEnable, setConfiguredForEnable] = useState<string | null>(null)
  const panelSessionRef = useRef(0)
  useEffect(() => {
    panelSessionRef.current += 1
    setConfiguredForEnable(null)
    return () => {
      // Closing, switching channel or unmounting makes old local callbacks inert.
      panelSessionRef.current += 1
    }
  }, [channelId, open])

  // #324 — Google Chat auth method picker. Switching method clears the other
  // group's useState value so a stale secret cannot be resurrected on switch-back (F-G08).
  const [gChatAuthMethod, setGChatAuthMethod] = useState<GChatAuthMethod>('webhook')

  const {
    data: currentConfig,
    isLoading,
    isError: configError,
    refetch: refetchConfig,
  } = useQuery({
    queryKey: ['channel-config', channelId],
    queryFn: () => fetchChannelConfig(channelId),
    enabled: open,
  })

  // Per-type flags compare the BASE TYPE (pre-dot segment) so ADR-029
  // namespaced instances ("google-chat.sales") behave exactly like their bare
  // counterparts — exact-id matches silently dropped type-specific UI/flows
  // for every operator-created instance (live-UAT regression, 2026-07-03).
  const baseType = channelId.split('.')[0]
  const isWebchat = baseType === 'webchat'
  const isGoogleChat = baseType === 'google-chat'

  const { data: agents = [], isError: agentsError } = useQuery({
    queryKey: ['agents'],
    queryFn: fetchAgents,
    enabled: open && !isWebchat,
  })

  const { data: routing, isError: routingError } = useQuery({
    queryKey: ['channel-routing', channelId],
    queryFn: () => fetchChannelRouting(channelId),
    enabled: open && !isWebchat,
  })

  // Picker state — empty string = nothing chosen. Empty (not a sentinel with
  // no list entry) is what lets each closed picker draw its hint (#2058).
  const [selectedAgentId, setSelectedAgentId] = useState<string>('')
  const [selectedWorkspaceId, setSelectedWorkspaceId] = useState<string>('')

  useEffect(() => {
    if (routing === undefined) return
    // FR-128: an unbound instance is reported truthfully — `bound` false with
    // EMPTY ids. Hydrate the pickers as "nothing chosen"; never seed them with
    // an invented destination.
    setSelectedWorkspaceId(routing.bound ? routing.workspace_id : '')
    setSelectedAgentId(routing.bound ? routing.default_agent_id : '')
  }, [routing])

  // workspace list — always loaded when panel is open (non-webchat)
  const { data: workspaces = [] } = useQuery({
    ...activeWorkspacesQueryOptions,
    enabled: open && !isWebchat,
  })

  // selected workspace detail — needed for core_team membership
  const {
    data: selectedWorkspace,
    isError: workspaceLoadError,
    isLoading: workspaceDetailLoading,
  } = useQuery({
    queryKey: ['workspaces', selectedWorkspaceId],
    queryFn: () => fetchWorkspace(selectedWorkspaceId),
    enabled: open && !isWebchat && selectedWorkspaceId !== '',
  })

  // Agent picker lists only the selected workspace's core_team (non-workers).
  // There is no unbound flow: a channel must name a workspace and an agent
  // before it can route (omnipus-system-agent K14).
  const coreTeam = selectedWorkspace?.core_team ?? null
  const filteredAgents = (() => {
    const nonWorkers = agents.filter((a) => !isWorker(a))
    if (!selectedWorkspaceId) return [] // nothing to pick from until a workspace is chosen
    if (workspaceDetailLoading || workspaceLoadError) return [] // workspace loading or errored
    if (!coreTeam) return [] // workspace loaded but core_team absent
    return nonWorkers.filter((a) => coreTeam.includes(a.id))
  })()

  // A workspace is selected (FR-001). The agent is required but not yet chosen.
  const isBoundFlow = selectedWorkspaceId !== ''

  const { mutate: doSaveRouting } = useMutation({
    mutationFn: (payload: { agentId: string; workspaceId: string }) =>
      setChannelRouting(channelId, {
        default_agent_id: payload.agentId,
        workspace_id: payload.workspaceId,
      }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['channel-routing', channelId] })
      // Rebinding turns the channel's program switch off in the same write
      // (spec cli-credentials FR-009): read it again.
      queryClient.invalidateQueries({ queryKey: programsQueryKeys.channel(channelId) })
      addToast({ message: 'Routing saved', variant: 'success' })
    },
    onError: (err: unknown) => {
      addToast({ message: isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Routing save failed', variant: 'error' })
      // Revert the optimistic select by resyncing from server
      queryClient.invalidateQueries({ queryKey: ['channel-routing', channelId] })
    },
  })
  // Reset transient state when the dialog closes so next open starts fresh.
  // Must clear EVERYTHING the form can carry between channels, not just the
  // routing selects — this panel is always-mounted (ConnectorsScreen keeps it
  // in the tree across the close animation), so nothing here is naturally
  // torn down by unmount. The cross-CHANNEL leak (typing a secret into A,
  // closing without saving, opening B) is actually prevented one layer up —
  // ConnectorsScreen remounts a fresh ChannelConfigPanel instance (via
  // `key={configuringChannelProps?.id}`) whenever the configured channel
  // identity changes, which tears this state down for free. This effect's
  // real, non-redundant job is the SAME-CHANNEL close→reopen path (no
  // remount, same key): without it, isDirtyRef/formValues/gChatAuthMethod
  // would survive the close, and isDirtyRef.current staying true would make
  // the hydration effect below bail forever on reopen — leaving the form
  // stuck on stale/dirty values (or a stale auth-method selection) instead
  // of re-showing the real stored config.
  useEffect(() => {
    if (!open) {
      setSelectedWorkspaceId('')
      setSelectedAgentId('')
      setFieldErrors({})
      setFormValues({})
      setHasStoredSecret({})
      isDirtyRef.current = false
      editedListKeysRef.current.clear()
      setGChatAuthMethod('webhook')
    }
  }, [open])

  // useRef (not useState) — timer ID mutation must not trigger re-render
  const routingDebounceRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => {
    if (routingDebounceRef.current !== null) clearTimeout(routingDebounceRef.current)
  }, [])
  const doSaveRoutingDebounced = (agentId: string, workspaceId: string) => {
    if (routingDebounceRef.current) clearTimeout(routingDebounceRef.current)
    routingDebounceRef.current = setTimeout(() => {
      routingDebounceRef.current = null
      doSaveRouting({ agentId, workspaceId })
    }, 400)
  }

  // Populate form when config loads — skip if user has unsaved edits.
  // For google-chat, also detect which auth group is pre-configured.
  //
  // `open` is deliberately in the dependency list (and gated on first) even
  // though the effect body never reads it: on a same-channel close→reopen
  // (no remount — ConnectorsScreen's `key` only changes for a genuinely
  // different channel) TanStack Query's structural sharing returns the SAME
  // `currentConfig` object reference once the reopen's refetch resolves to
  // an unchanged value, so `currentConfig` alone never changes identity and
  // this effect would otherwise never re-fire — leaving the form permanently
  // blank (Telegram: token shows empty instead of "[configured]"; Google
  // Chat: gChatAuthMethod stays reset to 'webhook' and never re-detects a
  // stored service-account config). Including `open` forces re-hydration on
  // every reopen regardless of whether the underlying data object changed.
  useEffect(() => {
    if (!open) return
    if (!currentConfig) return
    if (isDirtyRef.current) return
    // Strip server-managed keys before hydrating the form. The ADR-029 binding
    // fields live in the SAME config object for a bound instance, but configure
    // REJECTS them with 400 (binding must go through PUT /channels/{id}/routing,
    // which enforces CoreTeam membership) — echoing them back broke Save/Save &
    // Enable for every instance bound at creation (live-UAT: WhatsApp QR never
    // appeared because the enable never happened).
    const editable: Record<string, unknown> = { ...(currentConfig as Record<string, unknown>) }
    delete editable.identity
    delete editable.workspace_id
    // Channels spec FR-023 / S-34: "Starting messages" is saved only through
    // its own route (the section below), and Configure rejects `outbound` with
    // 400. Echoing it back would also let a form opened before a revocation
    // restore the old grant. The apply_* keys are a Configure response's
    // outcome, never settings.
    delete editable.outbound
    delete editable.apply_outcome
    delete editable.apply_reason
    delete editable.apply_note

    // SECURITY / UX: redactable (password/textarea) fields never hydrate the
    // raw "[configured]" sentinel into the form (see CONFIGURED_SENTINEL) — a
    // real input showing "[configured]" looks like a live secret, the
    // eye-toggle would "reveal" the literal word, and a naive edit (e.g.
    // backspacing one character) would submit "[configured" as a brand-new
    // secret, destroying the stored credential. Hydrate these fields EMPTY
    // instead, and record which ones already have a stored secret so the
    // placeholder/help note and the required-field check can reflect it
    // without ever putting the sentinel in form state.
    const storedFlags: Record<string, boolean> = {}
    for (const f of fields) {
      if (f.type !== 'password' && f.type !== 'textarea') continue
      if (editable[f.key] === CONFIGURED_SENTINEL) {
        storedFlags[f.key] = true
        editable[f.key] = ''
      }
    }
    setHasStoredSecret(storedFlags)
    setFormValues(editable)
    // Detect pre-existing method on load: prefer service_account if any SA field is set.
    // Reads the RAW currentConfig (not the stripped `editable`/formValues) —
    // this detection only needs to know a secret WAS stored, which the sentinel
    // still signals here even though it never reaches form state.
    if (isGoogleChat) {
      const cfg = currentConfig as Record<string, unknown>
      if (cfg['service_account_json'] || cfg['service_account_file']) {
        setGChatAuthMethod('service_account')
      } else {
        setGChatAuthMethod('webhook')
      }
    }
  }, [open, currentConfig, isGoogleChat, fields])

  const { mutate: doSave, isPending: saving } = useMutation({
    mutationFn: () => {
      const errors = validateRequired(fields, getValue, isGoogleChat, gChatAuthMethod, hasStoredSecret)
      if (Object.keys(errors).length > 0) {
        setFieldErrors(errors)
        focusFirstInvalidField(errors)
        throw new Error('Please fill in the required fields')
      }
      return configureChannel(channelId, buildSubmitPayload())
    },
    onSuccess: (response: ChannelConfigureResponse) => {
      isDirtyRef.current = false
      setFieldErrors({})
      queryClient.invalidateQueries({ queryKey: ['channels'] })
      queryClient.invalidateQueries({ queryKey: ['channel-config', channelId] })
      // The Connectors list classifies a disabled bare stub from this read.
      // Save must refresh that one stub, or a newly stored credential stays a tile.
      queryClient.invalidateQueries({ queryKey: ['channel-stub-credentials', channelId] })
      // A first save creates the connection; Starting messages unlocks on re-read.
      queryClient.invalidateQueries({ queryKey: ['channel-outbound', channelId] })
      showConfigureOutcome(channelId, describeConfigureOutcome(response, 'save'))
    },
    onError: (err: unknown) => {
      if (err instanceof Error && err.message === 'Please fill in the required fields') return
      const rawMsg = isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Save failed'
      addToast({ message: mapErrorsToHumanLabels(fields, rawMsg), variant: 'error' })
    },
  })

  const { mutate: doSaveAndEnable, isPending: savingAndEnabling } = useMutation({
    mutationFn: async ({ channelId: targetId, panelSession }: { channelId: string; panelSession: number }) => {
      const errors = validateRequired(fields, getValue, isGoogleChat, gChatAuthMethod, hasStoredSecret)
      if (Object.keys(errors).length > 0) {
        setFieldErrors(errors)
        focusFirstInvalidField(errors)
        throw new Error('Please fill in the required fields')
      }
      const response = await configureChannel(targetId, buildSubmitPayload())
      // T-6c: the save outcome is shown first; enable runs only after
      // `applied` or `no_reload_needed`.
      const outcome = describeConfigureOutcome(response, 'save-and-enable')
      if (panelSessionRef.current === panelSession) showConfigureOutcome(targetId, outcome)
      if (!outcome.mayEnable) return { enabled: false }
      if (panelSessionRef.current === panelSession) setConfiguredForEnable(targetId)
      await enableChannel(targetId)
      return { enabled: true }
    },
    onSuccess: ({ enabled: didEnable }, { channelId: targetId, panelSession }) => {
      if (panelSessionRef.current !== panelSession) return
      isDirtyRef.current = false
      setFieldErrors({})
      // Saved but not enabled: the outcome toast already told the operator why.
      if (!didEnable) return
      // Keep WhatsApp's viewer open; enabled is not proof of a QR or linked phone.
      const hasPairingFlow = targetId.split('.')[0] === WHATSAPP_CHANNEL_ID
      addToast({
        message: hasPairingFlow
          ? 'Channel enabled — waiting for pairing status'
          : 'Channel configured and enabled',
        variant: 'success',
      })
      if (!hasPairingFlow) onOpenChange(false)
    },
    onError: (err: unknown, { channelId: targetId, panelSession }) => {
      if (panelSessionRef.current !== panelSession) return
      if (err instanceof Error && err.message === 'Please fill in the required fields') return
      // Do not remap the server's WhatsApp pairing instructions as form fields.
      const rawMsg = targetId.split('.')[0] === WHATSAPP_CHANNEL_ID
        ? getWhatsAppEnableErrorMessage(err, 'Failed to enable channel')
        : mapErrorsToHumanLabels(fields, isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Failed to enable channel')
      addToast({ message: rawMsg, variant: 'error' })
    },
    onSettled: async (_, __, { channelId: targetId }) => {
      // Even a 500 can follow a durable enable. Keep observing until readback
      // finishes, then use current ChannelEntry state, never the error's wording.
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['channels'] }),
        queryClient.invalidateQueries({ queryKey: ['channel-config', targetId] }),
        queryClient.invalidateQueries({ queryKey: ['channel-outbound', targetId] }),
      ])
    },
  })

  // T-6c: show a Configure outcome. For `failed` the panel then re-reads the
  // connection's availability and, only when that read succeeds, adds the
  // observed state; it never claims the old settings are still running.
  function showConfigureOutcome(targetId: string, outcome: ConfigureOutcomeView) {
    for (const toast of outcome.toasts) addToast(toast)
    if (!outcome.readAvailability) return
    fetchChannelOutbound(targetId).then(
      (read) => addToast({ message: availabilityText(read.availability), variant: 'default' }),
      () => {
        // T-6c appends the state only "when that read succeeds"; the failed
        // outcome's error toast is already shown and stands on its own.
      },
    )
  }

  function setValue(key: string, value: unknown) {
    markDirty()
    if (fields.some((f) => f.key === key && f.type === 'list')) editedListKeysRef.current.add(key)
    // Support nested keys like "group_trigger.mention_only"
    setFormValues((prev) => setNested(prev, key, value))
    // Clear this field's validation error as soon as the user edits it.
    if (key in fieldErrors) {
      setFieldErrors((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  function getValue(key: string): unknown {
    return getNested(formValues, key)
  }

  // #324 — on method switch: clear the deselected group's field values so a
  // stale secret cannot be resurrected on switch-back (M-13 / F-G08).
  function handleGChatMethodSwitch(method: GChatAuthMethod) {
    if (method === gChatAuthMethod) return
    markDirty()

    const clearGroup = method === 'webhook' ? 'service_account' : 'webhook'
    const fieldsToClear = fields.filter((f) => f.authGroup === clearGroup)

    setFormValues((prev) => {
      let next = { ...prev }
      for (const f of fieldsToClear) {
        next = setNested(next, f.key, '')
      }
      return next
    })
    setGChatAuthMethod(method)
  }

  // #324 — build the payload, explicitly clearing deselected authGroup fields.
  //
  // SECURITY: must NOT omit/delete deselected fields — configureChannel's
  // deep-merge path (pkg/gateway/rest.go) leaves an absent field untouched,
  // so a previously-stored service_account_json_ref would survive in
  // config.json + the credential store after switching to Webhook. Instead,
  // we send an explicit '' for each deselected field so configureChannel's
  // clear path fires: presence with empty string → clear the _ref and delete
  // the stored credential.
  function buildSubmitPayload(): Record<string, unknown> {
    // SECURITY / write-only pattern: password/textarea fields never hydrate
    // with the real secret OR the "[configured]" sentinel (see the hydration
    // effect above) — they always start empty, whether or not a secret is
    // already stored. So an empty value on submit ALWAYS means "the user did
    // not enter a new secret": omit the key so configureChannel's merge
    // leaves whatever is (or isn't) stored untouched (pinned by
    // channel_secret_ref_test). This mirrors EmailMailboxPanel's password
    // field exactly — there is no way to actively revoke a single secret
    // field by leaving it blank; the GChat auth-method switch below is a
    // separate, deliberate action that explicitly sends '' to clear the
    // DESELECTED group, not an accidental consequence of a blank submit. A
    // plain text/number/toggle field is never redacted server-side, so it
    // always travels as entered — including a legitimately empty string, and
    // including a user who literally types the string "[configured]" into
    // one of those.
    const redactableKeys = new Set(
      fields.filter((f) => f.type === 'password' || f.type === 'textarea').map((f) => f.key),
    )
    const payload: Record<string, unknown> = {}
    for (const [key, value] of Object.entries(formValues)) {
      if (redactableKeys.has(key) && (value === '' || value === undefined || value === null)) continue
      payload[key] = value
    }
    // U7: a 'list' field the user typed into is submitted as its ids
    // (string[], the Configure contract's allow_from), never as the typed
    // text; clearing it submits [] (allow all). A saved list the user did not
    // touch is already an array and travels unchanged. An untouched legacy
    // value that is not a list (an old saved string) is left out entirely,
    // so Save never writes it back (CHECK F7); the server keeps it as stored.
    for (const field of fields) {
      if (field.type !== 'list') continue
      const value = getNested(formValues, field.key)
      if (editedListKeysRef.current.has(field.key)) {
        if (typeof value === 'string') payload[field.key] = splitIdListText(channelId, value)
      } else if (!Array.isArray(value)) {
        delete payload[field.key]
      }
    }

    if (!isGoogleChat) return payload

    let gchatPayload = { ...payload }
    const deselectedGroup = gChatAuthMethod === 'webhook' ? 'service_account' : 'webhook'
    const fieldsToClear = fields.filter((f) => f.authGroup === deselectedGroup)
    // Send '' (not delete) so the backend detects the clear and revokes any
    // stored credential for this field. Dotted keys do not appear in GChat
    // descriptors but handle them defensively for future-proofing.
    for (const f of fieldsToClear) {
      gchatPayload = setNested(gchatPayload, f.key, '')
    }
    return gchatPayload
  }

  // WhatsApp is always native (whatsmeow) — the legacy bridge + the `use_native`
  // toggle were removed, so there is no user-facing native toggle. The
  // linked-device QR pairing UI is still capability-gated (#299): on a lite/stub
  // build the backend reports native_available:false on the whatsapp ChannelEntry,
  // and we must NOT show a QR that can never pair. Only `false` gates;
  // `undefined`/`true` default to available.
  // Matches the BASE TYPE so ADR-029 namespaced instances ("whatsapp.sales")
  // get the pairing UI too — an exact match on 'whatsapp' silently hid the QR
  // for every operator-created instance.
  const isWhatsApp = baseType === WHATSAPP_CHANNEL_ID
  const whatsAppNativeUnavailable = isWhatsApp && nativeAvailable === false

  const isBusy = saving || savingAndEnabling

  // #326 — a unique id for the sheet's aria-describedby pointing at the channel
  // description element ("How to connect" intro text).
  const descriptionId = `channel-config-desc-${channelId}`

  if (fields.length === 0) return null

  // Split fields into primary and advanced groups.
  const primaryFields = fields.filter((f) => !f.advanced)
  const advancedFields = fields.filter((f) => f.advanced)

  // For Google Chat, further split primary fields by authGroup for the picker.
  // Fields with no authGroup render unconditionally (e.g. space, allow_from in primary).
  const gChatGroupedFields = isGoogleChat
    ? primaryFields.filter((f) => f.authGroup === gChatAuthMethod || !f.authGroup)
    : null

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="sm:w-[480px] bg-[var(--color-surface-0)] border-[var(--color-border)] overflow-y-auto p-0"
        aria-describedby={descriptionId}
      >
        <SheetHeader className="px-[var(--space-4)] pr-[var(--space-7)]">
          <SheetTitle>
            Configure {channelName}
          </SheetTitle>
        </SheetHeader>
        {/* #326 — aria-describedby target: the "How to connect" intro.
            Description sits below the 44px chrome title row so multi-line
            copy does not push the panel header taller than the shell.

            Rendered as a plain <p> rather than <SheetDescription> because
            Radix's DialogPrimitive.Content auto-appends its own Description
            child's id to the Content's aria-describedby attribute, which
            produces a space-separated ID-reference list (ARIA permits
            multiple whitespace-separated IDs in aria-describedby, but
            passing that entire list to getElementById to fetch a single
            element is invalid usage and returns null). Using a plain
            <p id={descriptionId}> here keeps this component's description
            reference as a single id, which is what the AC2 assertion
            expects. */}
        <p
          id={descriptionId}
          className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-relaxed px-[var(--space-4)] pt-[var(--space-2-5)]"
        >
          {isGoogleChat
            ? 'Choose how you want to connect Google Chat, then fill in the credentials below.'
            : isWhatsApp
            ? 'Link your WhatsApp account by scanning the QR code with your phone.'
            : `Enter your ${channelName} credentials to connect the bot.`}
        </p>

        {/* Channels spec FR-061 / S-53: one line from the roster entry's
            rejected_senders (present only when count >= 1). Each canonical id
            is its own text span so it can be selected and copied whole. */}
        {rejectedSenders && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-relaxed px-[var(--space-4)] pt-[var(--space-2)]">
            {`Ignored ${rejectedSenders.count} messages from senders not on the allowed list. Latest: `}
            {rejectedSenders.recent.map((id, i) => (
              <span key={`${i}-${id}`}>
                {i > 0 && ', '}
                <span className="select-all text-[var(--color-secondary)]">{id}</span>
              </span>
            ))}
          </p>
        )}

        {isLoading ? (
          <div className="px-[var(--space-4)] pt-[var(--space-4)] space-y-[var(--space-3)]">
            {[1, 2, 3].map((i) => (
              <div key={i} className="h-10 rounded-md bg-[var(--color-surface-2)] animate-pulse" />
            ))}
          </div>
        ) : configError ? (
          // A failed config fetch must not fall through to an empty/stale form —
          // that would look like "this channel has no config yet" and Save could
          // submit a payload built from nothing over a real stored config. Mirrors
          // the app-level fetch-error banner pattern (AppShell's
          // app-state-fetch-error-banner: role="alert" + explicit retry copy)
          // rather than the routing sub-section's inline red text, since this
          // failure blocks the whole form, not one field.
          <div className="px-[var(--space-4)] pt-[var(--space-4)]">
            <div
              data-testid="channel-config-fetch-error"
              role="alert"
              className="flex flex-col items-start gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2-5)] rounded-md bg-[var(--color-warning)]/10 border border-[var(--color-warning)]/30 text-[var(--color-warning)] text-[length:var(--type-utility-xs-size)] font-medium"
            >
              <span>Couldn&apos;t load {channelName} configuration. Check your connection and try again.</span>
              <Button
                type="button"
                variant="link"
                className="underline text-[var(--color-warning)] hover:text-[var(--color-warning)] hover:no-underline"
                onClick={() => refetchConfig()}
              >
                Retry
              </Button>
            </div>
          </div>
        ) : (
          <div className="px-[var(--space-4)] pt-[var(--space-3)] space-y-[var(--space-3)]">
            {/* #324 — Google Chat auth method picker */}
            {isGoogleChat && (
              <div className="space-y-[var(--space-2-5)]">
                <p className="text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-secondary)]">
                  How do you want to connect?
                </p>
                <p className="text-[length:var(--type-caption-size)] text-[var(--color-warning)] leading-relaxed">
                  Switching connection method clears any values already entered for the other method.
                </p>
                <div className="flex flex-col gap-[var(--space-2)]" role="radiogroup" aria-label="Connection method">
                  {GCHAT_AUTH_OPTIONS.map((opt) => (
                    <Label
                      key={opt.value}
                      className={`flex items-start gap-[var(--space-2-5)] p-[var(--space-2-5)] rounded-md border cursor-pointer transition-colors ${
                        gChatAuthMethod === opt.value
                          ? 'border-[var(--color-accent)]/60 bg-[var(--color-accent)]/5'
                          : 'border-[var(--color-border)] bg-[var(--color-surface-2)] hover:border-[var(--color-border)]/80'
                      }`}
                    >
                      <input tabIndex={0}
                        type="radio"
                        name="gchat-auth-method"
                        value={opt.value}
                        checked={gChatAuthMethod === opt.value}
                        onChange={() => handleGChatMethodSwitch(opt.value)}
                        className="mt-[var(--space-0-5)] accent-[var(--color-accent)]"
                        aria-label={opt.label}
                        aria-describedby={`gchat-auth-desc-${opt.value}`}
                      />
                      <div>
                        <p className="text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-secondary)]">{opt.label}</p>
                        <p id={`gchat-auth-desc-${opt.value}`} className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">{opt.description}</p>
                      </div>
                    </Label>
                  ))}
                </div>
              </div>
            )}

            {/* Primary fields (not advanced); GChat applies authGroup filter */}
            {(isGoogleChat ? gChatGroupedFields! : primaryFields).map((field) => (
              <ChannelFieldRow
                key={field.key}
                field={field}
                getValue={getValue}
                setValue={setValue}
                error={fieldErrors[field.key]}
                hasStoredSecret={hasStoredSecret[field.key]}
              />
            ))}

            {/* Advanced fields — collapsed under the shared AdvancedDisclosure (#323). */}
            {advancedFields.length > 0 && (
              <AdvancedDisclosure>
                <div className="space-y-[var(--space-3)]">
                  {advancedFields.map((field) => (
                    <ChannelFieldRow
                      key={field.key}
                      field={field}
                      getValue={getValue}
                      setValue={setValue}
                      error={fieldErrors[field.key]}
                      hasStoredSecret={hasStoredSecret[field.key]}
                    />
                  ))}
                </div>
              </AdvancedDisclosure>
            )}

            {/* WhatsApp is always native (whatsmeow): show the live linked-device
                QR pairing UI (#283) — but only when the server build can run
                native WhatsApp. On a lite/stub build (native_available:false) show
                a hint instead of a QR that can never pair (#299).
                Observe as soon as Configure succeeds while enable is pending;
                after readback, only a currently enabled entry keeps the viewer.
                A failed readback is unknown, not a disabled or enabled claim. */}
            {isWhatsApp &&
              (whatsAppNativeUnavailable ? (
                <p
                  data-testid="native-unavailable-hint"
                  className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-relaxed mt-[var(--space-1)] p-[var(--space-2-5)] rounded-md bg-[var(--color-surface-2)] border border-[var(--color-border)]"
                >
                  WhatsApp requires the native build (whatsmeow); this server build
                  doesn&apos;t include it, so linked-device pairing is unavailable.
                </p>
              ) : open && (enabled === true || (savingAndEnabling && configuredForEnable === channelId)) ? (
                <WhatsAppNativeNotice channelId={channelId} />
              ) : enabledStateUnknown ? (
                <ErrorState
                  message="Could not confirm whether WhatsApp is enabled."
                  onRetry={() => queryClient.invalidateQueries({ queryKey: ['channels'] })}
                />
              ) : (
                <p
                  data-testid="whatsapp-enable-prompt"
                  className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-relaxed mt-[var(--space-1)] p-[var(--space-2-5)] rounded-md bg-[var(--color-surface-2)] border border-[var(--color-border)]"
                >
                  Save &amp; Enable WhatsApp to start pairing. Once enabled, the QR code will appear here automatically.
                </p>
              ))}

            {/* Routing — hidden for webchat (no agent-routing concept) */}
            {!isWebchat && (
              <div className="pt-[var(--space-2)] border-t border-[var(--color-border)] space-y-[var(--space-2-5)]">
                <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)] uppercase tracking-wider">
                  Routing
                </h3>
                {routingError ? (
                  <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
                    Couldn&apos;t load routing — save may overwrite current setting.
                  </p>
                ) : (
                  <div className="space-y-[var(--space-2-5)]">
                    {/* FR-128: a not-yet-bound channel is stated truthfully —
                        there is no unbound mode to fall back on, and until the
                        pair below is chosen every inbound message is dropped. */}
                    {routing !== undefined && !routing.bound && (
                      <p
                        data-testid="routing-unbound-hint"
                        className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed"
                      >
                        Not bound — choose a workspace and an agent. Until bound, inbound messages on this channel are dropped.
                      </p>
                    )}

                    {/* Workspace selector (US-1 / FR-001). No "no workspace"
                        option: a channel is always bound to a workspace
                        (omnipus-system-agent K14) — there is no unbind. */}
                    <div className="space-y-[var(--space-2)]">
                      <Label
                        htmlFor="routing-workspace-select"
                      >
                        Workspace
                      </Label>
                      <div data-testid="routing-workspace-select">
                        <SmartSelect
                          value={selectedWorkspaceId}
                          onValueChange={(v) => {
                            setSelectedWorkspaceId(v)
                            // Changing workspace clears the agent selection (member set changed)
                            setSelectedAgentId('')
                            // Never persists here: the routing PUT requires the
                            // nonblank (workspace, agent) pair (K14) — wait until
                            // the agent is chosen too.
                          }}
                          placeholder="Choose a workspace"
                          ariaLabel="Workspace"
                          items={workspaces.map((ws) => ({ value: ws.id, label: ws.name }))}
                        />
                      </div>
                      <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
                        Bind this channel to a workspace. Only that workspace&apos;s member agents are eligible.
                      </p>
                    </div>

                    {/* Agent selector (US-2 / FR-002) — disabled until workspace chosen */}
                    <div className="space-y-[var(--space-2)]">
                      {/* "Main agent" (omnipus-system-agent FR-121, FR-140): the
                          bound agent that answers this channel. Not a default
                          — there is no default agent to fall back to. */}
                      <Label>
                        Main agent
                      </Label>
                      {agentsError ? (
                        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
                          Couldn&apos;t load agent list.
                        </p>
                      ) : isBoundFlow && workspaceLoadError ? (
                        // Workspace detail fetch failed — show a distinct, actionable error.
                        // Distinct from the loading/empty-core_team states (Finding #1).
                        <p
                          data-testid="routing-workspace-load-error"
                          className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]"
                        >
                          Couldn&apos;t load workspace members — try again.{' '}
                          <Button
                            type="button"
                            variant="link"
                            className="underline text-[var(--color-error)] hover:text-[var(--color-error)] hover:no-underline"
                            onClick={() =>
                              queryClient.invalidateQueries({ queryKey: ['workspaces', selectedWorkspaceId] })
                            }
                          >
                            Retry
                          </Button>
                        </p>
                      ) : isBoundFlow && coreTeam !== null && coreTeam.length === 0 ? (
                        // FR-009: empty core_team — can't select anything
                        <p
                          data-testid="routing-empty-core-team-hint"
                          className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]"
                        >
                          Add a member to this workspace first.
                        </p>
                      ) : (
                        <div data-testid="routing-agent-select">
                          <SmartSelect
                            value={selectedAgentId}
                            disabled={!isBoundFlow}
                            ariaLabel="Main agent"
                            onValueChange={(v) => {
                              setSelectedAgentId(v)
                              // Persist only when BOTH picks are named (MAJ-001):
                              // the wire pair is required and nonblank (K14), so a
                              // half-made choice never goes out.
                              if (isBoundFlow && v !== '') {
                                doSaveRoutingDebounced(v, selectedWorkspaceId)
                              }
                            }}
                            // #2058: a disabled picker says why, as the Add
                            // channel dialog does (ConnectorsScreen).
                            placeholder={isBoundFlow ? 'Select an agent from this workspace' : 'Pick a workspace first'}
                            items={filteredAgents.map((a) => ({ value: a.id, label: a.name }))}
                          />
                        </div>
                      )}

                      {/* FR-004 / US-3 AC-1: hint when workspace chosen but no agent selected.
                          Not shown during a workspace load error (separate error state handles that). */}
                      {isBoundFlow && !workspaceLoadError && selectedAgentId === '' && !(coreTeam !== null && coreTeam.length === 0) && (
                        <p
                          data-testid="routing-agent-required-hint"
                          className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]"
                        >
                          Select an agent from this workspace to enable routing.
                        </p>
                      )}
                      <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
                        The agent that answers messages on this channel.
                      </p>
                    </div>

                  </div>
                )}
              </div>
            )}

            {/* Programs — spec cli-credentials FR-009 / S-148: the channel's
                program switch, beside the binding it applies to. Hidden for
                webchat, whose setting lives in Settings → Programs. */}
            {!isWebchat && (
              <ChannelProgramsSection
                channelId={channelId}
                open={open}
                routing={routingError ? undefined : routing}
                workspaces={workspaces}
                agents={agents}
              />
            )}

            {/* Actions */}
            <div className="flex flex-col gap-[var(--space-2)] pt-[var(--space-2)] border-t border-[var(--color-border)]">
              <Button
                className="w-full gap-[var(--space-1)]"
                onClick={() => doSaveAndEnable({ channelId, panelSession: panelSessionRef.current })}
                disabled={isBusy}
              >
                <Lightning size={13} weight="fill" />
                Save &amp; Enable
              </Button>
              <Button
                variant="outline"
                className="w-full gap-[var(--space-1)]"
                onClick={() => doSave()}
                disabled={isBusy}
              >
                <FloppyDisk size={13} />
                Save
              </Button>
            </div>

            {/* Channels spec FR-026: "Starting messages" has its own Save and
                route; the buttons above never save it. Webchat has no
                outbound setting. */}
            {!isWebchat && <ChannelOutboundSection channelId={channelId} channelName={channelName} />}
          </div>
        )}
      </SheetContent>
    </Sheet>
  )
}

