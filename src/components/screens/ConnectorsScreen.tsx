import { useState, useEffect, useMemo, useRef, useCallback, useSyncExternalStore } from 'react'
import { useQuery, useQueries, useMutation, useQueryClient } from '@tanstack/react-query'
import { Gear, Envelope, Plus, Trash, Warning } from '@phosphor-icons/react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { IconButton } from '@/components/ui/icon-button'
import { Label } from '@/components/ui/label'
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetDescription } from '@/components/ui/sheet'
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from '@/components/ui/alert-dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { BrandIcon } from '@/components/ui/brand-icon'
import { BrandDisclaimer } from '@/components/ui/brand-disclaimer'
import { channelSlug } from '@/components/ui/channel-logo'
import {
  fetchChannels,
  fetchChannelConfig,
  enableChannel,
  disableChannel,
  createChannelInstance,
  deleteChannelInstance,
  fetchChannelRouting,
  setChannelRouting,
  fetchWorkspaces,
  fetchWorkspace,
  fetchAgents,
  fetchMailboxes,
  isApiError,
  isWorker,
  EMAIL_CHANNEL_ID,
} from '@/lib/api'
import type { ChannelEntry, ChannelCreateResponse, Mailbox } from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { ChannelConfigPanel } from '@/components/skills/ChannelConfigPanel'
import { EmailMailboxPanel } from '@/components/connectors/EmailMailboxPanel'
import { ConnectorsScreenSlot } from '@/lib/editionSlots'
import { SkeletonList, ErrorState } from '@/components/shared/ListStates'
import { ScreenHeader } from '@/components/layout/ScreenHeader'
import { logError } from '@/lib/telemetry'
import { formatDateTime } from '@/lib/dateFormat'
import { getWhatsAppEnableErrorMessage } from '@/lib/whatsappEnableError'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'

const WEBCHAT_ID = 'webchat'

/**
 * Derives the base channel type from a ChannelEntry. For bare-type entries
 * (e.g. "telegram") the id is the type. For namespaced entries (e.g.
 * "whatsapp.eu") the type is the pre-dot segment. `instance_id` (when
 * present) equals the config map key and is preferred over `id`, since the
 * backend's static "available but unconfigured" placeholder rows only set `id`.
 */
function deriveBaseType(channel: ChannelEntry): string {
  const key = channel.instance_id ?? channel.id
  const dotIdx = key.indexOf('.')
  return dotIdx >= 0 ? key.slice(0, dotIdx) : key
}

// ── Configured-instance typing (A6) ───────────────────────────────────────────
//
// A ChannelEntry is "configured" (FR-008) iff the backend set `instance_id`
// (only done for entries backed by a real config.Channels[] map key) AND it is
// not a DefaultConfig template stub. DefaultConfig seeds a DISABLED, UNBOUND
// stub for every base type under its bare-type key (telegram, discord, … — 12
// of 13 types), so `instance_id !== undefined` alone misclassifies a fresh
// install as "12 configured channels" and the roster never renders (the
// channels twin of the provider template bug, found in live UAT against real
// backend data). A bare-key entry that is neither enabled nor workspace-bound
// is a template — "available", not configured; the moment the operator enables
// it, binds it, or creates a namespaced <type>.<slug> instance it counts as
// real. The list wire has no credential marker, so a token saved on such a
// stub is indistinguishable from a never-configured one until GET
// /channels/{id} returns the "[configured]" sentinel (#1569). That read is
// limited to these disabled bare stubs. A sentinel promotes the stub to its
// own card; without one it stays a roster tile.

type ConfiguredChannelEntry = ChannelEntry & { instance_id: string }

/** Identity + capability snapshot ConnectorsScreen tracks for whichever channel
 *  instance ChannelConfigPanel is currently open (or was last open) for — both
 *  the live `configuringChannel` state and its close-animation-surviving ref
 *  carry this same shape. */
type ConfiguringChannel = { id: string; name: string; nativeAvailable?: boolean }

function isTemplateStub(channel: ChannelEntry): boolean {
  // Bare-type key = no "." (ADR-029 instance grammar is <type>.<slug>; only
  // DefaultConfig and legacy single-instance configs use bare keys). A
  // namespaced instance is always operator-created, so it is never a template
  // even while disabled and unbound.
  return (
    channel.instance_id !== undefined &&
    !channel.instance_id.includes('.') &&
    !channel.enabled &&
    channel.identity === undefined
  )
}

// CONFIGURED_SENTINEL is the redacted-config marker (rest_channels.go::redactChannelConfig).
// The same literal ChannelConfigPanel uses; it is never a secret value.
const CONFIGURED_SENTINEL = '[configured]'

function configHasSavedCredential(config: Record<string, unknown>): boolean {
  return Object.values(config).some((value) => value === CONFIGURED_SENTINEL)
}

interface StubClassification {
  credentialSaved: ReadonlySet<string>
  settingsUnchecked: ReadonlySet<string>
}

function isConfigured(
  channel: ChannelEntry,
  stubs: StubClassification,
): channel is ConfiguredChannelEntry {
  if (channel.instance_id === undefined) return false
  if (!isTemplateStub(channel)) return true
  const id = channel.instance_id
  return stubs.credentialSaved.has(id) || stubs.settingsUnchecked.has(id)
}

/** "Available but unconfigured" — the static placeholder rows (no instance_id)
 *  plus the DefaultConfig bare-type template stubs (see isTemplateStub). */
type UnconfiguredChannelEntry = ChannelEntry

function isUnconfigured(channel: ChannelEntry, stubs: StubClassification): channel is UnconfiguredChannelEntry {
  if (channel.instance_id === undefined) return true
  if (!isTemplateStub(channel)) return false
  const id = channel.instance_id
  // A read that has not settled yet stays a roster tile. Only a saved
  // credential or a failed read takes it off the roster.
  return !stubs.credentialSaved.has(id) && !stubs.settingsUnchecked.has(id)
}

// One saved-settings read per disabled bare stub. Each read settles on its
// own. A failed read keeps the card (it is not downgraded to a roster tile).
// A read still in flight stays a roster tile and does not hold the others.
function useBareStubCredentialReads(channels: ChannelEntry[]) {
  const stubIds = channels.filter(isTemplateStub).map((channel) => channel.instance_id as string).sort()
  const stubQueries = useQueries({
    queries: stubIds.map((id) => ({
      queryKey: ['channel-stub-credentials', id] as const,
      queryFn: () => fetchChannelConfig(id),
      retry: false,
    })),
  })

  const failureKey = stubIds
    .map((id, index) => {
      const query = stubQueries[index]
      if (!query?.isError) return ''
      const message = query.error instanceof Error ? query.error.message : 'config read failed'
      return `${id}\t${message}`
    })
    .filter((entry) => entry !== '')
    .join('\n')
  useEffect(() => {
    if (failureKey === '') return
    for (const entry of failureKey.split('\n')) {
      const tab = entry.indexOf('\t')
      logError({
        event: 'channelStubConfigReadFailed',
        instanceId: tab < 0 ? entry : entry.slice(0, tab),
        message: tab < 0 ? 'config read failed' : entry.slice(tab + 1),
      })
    }
  }, [failureKey])

  const credentialSaved = new Set<string>()
  const settingsUnchecked = new Set<string>()
  stubIds.forEach((id, index) => {
    const query = stubQueries[index]
    if (query === undefined || (!query.isSuccess && !query.isError)) return
    if (query.isError) {
      settingsUnchecked.add(id)
      return
    }
    if (query.data !== undefined && configHasSavedCredential(query.data)) credentialSaved.add(id)
  })

  function retry(id: string) {
    const index = stubIds.indexOf(id)
    const query = stubQueries[index]
    if (query !== undefined) void query.refetch()
  }

  return { credentialSaved, settingsUnchecked, retry }
}

// ── Channel instance row (US-9 AS-2: binding-first title) ────────────────────

// Hoisted to module scope (A10) — a fixed lookup table, not per-render state.
type ConnectionStatus = 'degraded' | 'enabled' | 'off'

const STATUS_BADGE: Record<ConnectionStatus, { variant: 'error' | 'success' | 'muted'; label: string }> = {
  degraded: { variant: 'error',   label: 'Failed to start' },
  enabled:  { variant: 'success', label: 'Enabled' },
  // A disabled card is a real connector (bound, namespaced, or a saved
  // credential). A never-configured stub is a roster tile and never reaches
  // this badge, so it is not labelled "Not configured" here either.
  off:      { variant: 'muted',   label: 'Off' },
}

function connectionStatusOf(channel: ChannelEntry): ConnectionStatus {
  // "Failed to start" is the status of an enabled connector only. A disabled
  // connector is Off even when the gateway still reports a routing drop
  // (degraded stays on the channel; it is not the card's status while off).
  if (channel.enabled && channel.degraded === true) return 'degraded'
  if (channel.enabled) return 'enabled'
  return 'off'
}

interface ChannelInstanceRowProps {
  channel: ConfiguredChannelEntry
  settingsUnchecked: boolean
  onRetrySettingsCheck: () => void
  workspaceNameById: Map<string, string>
  agentNameById: Map<string, string>
  onConfigure: () => void
  onToggle: () => void
  onDelete: () => void
}

function ChannelInstanceRow({
  channel,
  settingsUnchecked,
  onRetrySettingsCheck,
  workspaceNameById,
  agentNameById,
  onConfigure,
  onToggle,
  onDelete,
}: ChannelInstanceRowProps) {
  const instanceId = channel.instance_id

  // Resolve the ADR-029 workspace→agent binding via the same routing endpoint
  // ChannelConfigPanel uses (shared TanStack Query cache key). A fetch failure
  // must never crash the row — it renders a distinct error state (A1) instead
  // of masquerading as "No workspace bound" (those are different facts: one
  // means "we don't know", the other means "we know there's nothing").
  const { data: routing, isLoading: routingLoading, isError: routingIsError } = useQuery({
    queryKey: ['channel-routing', instanceId],
    queryFn: () => fetchChannelRouting(instanceId),
    retry: false,
  })

  useEffect(() => {
    if (routingIsError) {
      logError({ event: 'channelRoutingFetchFailed', instanceId })
    }
  }, [routingIsError, instanceId])

  const workspaceId = routing?.workspace_id
  const agentId = routing?.default_agent_id
  // Fall back to the raw id when the name lookup misses (e.g. an archived
  // workspace absent from the resolved list, or a deleted agent) — never hide
  // the binding just because a name couldn't be resolved.
  const workspaceName = workspaceId ? workspaceNameById.get(workspaceId) ?? workspaceId : undefined
  const agentName = agentId ? agentNameById.get(agentId) ?? agentId : undefined
  // FR-128: an unbound instance is reported truthfully — bound:false with
  // empty ids. Never an invented or legacy destination.
  const isUnbound = routing?.bound === false

  const connectionStatus = connectionStatusOf(channel)
  const isDegraded = connectionStatus === 'degraded'

  return (
    <Card
      data-testid={`channel-card-${instanceId}`}
      className={settingsUnchecked
        ? 'flex flex-col gap-[var(--space-2)] p-[var(--space-3)]'
        : 'flex items-center gap-[var(--space-2-5)] p-[var(--space-3)]'}
    >
      <div className={settingsUnchecked ? 'flex items-center gap-[var(--space-2-5)]' : 'contents'}>
      <div className="flex-1 min-w-0">
        <div className="flex items-center gap-[var(--space-2)] flex-wrap">
          {routingIsError ? (
            <span
              className="font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-error)]"
              data-testid={`channel-binding-${instanceId}`}
            >
              Couldn&apos;t load binding
            </span>
          ) : routingLoading ? (
            <span className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]" data-testid={`channel-binding-${instanceId}`}>
              Loading binding…
            </span>
          ) : workspaceName ? (
            <span
              className="font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]"
              data-testid={`channel-binding-${instanceId}`}
            >
              {workspaceName} → {agentName ?? 'unassigned agent'}
            </span>
          ) : (
            <span
              className="font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] italic"
              data-testid={`channel-binding-${instanceId}`}
            >
              {isUnbound
                ? 'Not bound — choose a workspace and agent'
                : 'No workspace bound'}
            </span>
          )}
          <Badge variant="outline" className="text-[length:var(--type-caption-size)] font-mono">
            {instanceId}
          </Badge>
          <Badge
            variant={STATUS_BADGE[connectionStatus].variant}
            className="text-[length:var(--type-caption-size)]"
          >
            {STATUS_BADGE[connectionStatus].label}
          </Badge>
        </div>
        {isDegraded && channel.degraded_reason && (
          <p className="mt-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-muted)] truncate max-w-xs">
            {/* K15: degraded also carries a routing drop — a channel that
                dropped an inbound message it could not route. The drop time
                rides the same display as the reason (present only while the
                degradation is active). */}
            {channel.degraded_reason}
            {channel.last_dropped_at && (
              <> · last dropped {formatDateTime(channel.last_dropped_at)}</>
            )}
          </p>
        )}
      </div>
      <div className="flex items-center gap-[var(--space-2)] shrink-0">
        <Button
          type="button"
          variant="ghost"
          onClick={onConfigure}
          className="h-auto gap-[var(--space-1)] p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)] transition-colors font-medium"
          aria-label={`Configure ${instanceId}`}
        >
          <Gear size={13} />
          Configure
        </Button>
        <Button
          type="button"
          variant="link"
          onClick={onToggle}
          className="text-[length:var(--type-utility-xs-size)] text-[var(--color-accent)] hover:text-[var(--color-accent-hover)] transition-colors font-medium no-underline hover:no-underline"
          aria-label={`${channel.enabled ? 'Disable' : 'Enable'} ${instanceId}`}
          data-testid={`channel-toggle-${instanceId}`}
        >
          {channel.enabled ? 'Disable' : 'Enable'}
        </Button>
        <IconButton
          type="button"
          size="sm"
          variant="ghost"
          onClick={onDelete}
          className="h-auto w-auto p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-error)] transition-colors"
          aria-label={`Delete ${instanceId} instance`}
          data-testid={`channel-delete-btn-${instanceId}`}
        >
          <Trash size={13} />
        </IconButton>
      </div>
      </div>
      {settingsUnchecked && (
        <ErrorState
          message="Saved settings could not be checked."
          onRetry={onRetrySettingsCheck}
        />
      )}
    </Card>
  )
}

// ── Channel type group (US-9 AS-1: type-grouped rows) ─────────────────────────

interface ChannelTypeGroupProps {
  baseType: string
  displayName: string
  instances: ConfiguredChannelEntry[]
  settingsUnchecked: ReadonlySet<string>
  onRetrySettingsCheck: (id: string) => void
  workspaceNameById: Map<string, string>
  agentNameById: Map<string, string>
  onConfigure: (channel: ConfiguredChannelEntry) => void
  onToggle: (channel: ConfiguredChannelEntry) => void
  onDelete: (channel: ConfiguredChannelEntry) => void
  onAddAnother: (baseType: string) => void
}

function ChannelTypeGroup({
  baseType,
  displayName,
  instances,
  settingsUnchecked,
  onRetrySettingsCheck,
  workspaceNameById,
  agentNameById,
  onConfigure,
  onToggle,
  onDelete,
  onAddAnother,
}: ChannelTypeGroupProps) {
  return (
    <div data-testid={`channel-type-group-${baseType}`}>
      <div className="flex items-center justify-between gap-[var(--space-2)] mb-[var(--space-2)]">
        <div className="flex items-center gap-[var(--space-2)]">
          <BrandIcon slug={channelSlug(baseType)} size={18} decorative />
          <h3 className="text-[length:var(--type-body-compact-size)] font-semibold text-[var(--color-secondary)]">{displayName}</h3>
        </div>
        <Button
          type="button"
          variant="ghost"
          onClick={() => onAddAnother(baseType)}
          data-testid={`channel-type-add-another-${baseType}`}
          className="h-auto gap-[var(--space-1)] p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-accent)] hover:bg-transparent hover:text-[var(--color-accent)]/80 transition-colors font-medium"
        >
          <Plus size={12} />
          Add another…
        </Button>
      </div>
      <div className="space-y-[var(--space-2)]">
        {instances.map((channel) => {
          const instanceId = channel.instance_id
          return (
            <ChannelInstanceRow
              key={instanceId}
              channel={channel}
              settingsUnchecked={settingsUnchecked.has(instanceId)}
              onRetrySettingsCheck={() => onRetrySettingsCheck(instanceId)}
              workspaceNameById={workspaceNameById}
              agentNameById={agentNameById}
              onConfigure={() => onConfigure(channel)}
              onToggle={() => onToggle(channel)}
              onDelete={() => onDelete(channel)}
            />
          )
        })}
      </div>
    </div>
  )
}

// ── Available-channels roster (US-9 AS-3, restored original behavior) ────────
//
// "Configure" on a roster entry opens ChannelConfigPanel DIRECTLY on the bare
// type key — the original one-click slide-over flow (token + routing + Save &
// Enable). The slug-based CreateChannelSheet is ONLY for additional instances
// ("+ Add another…" / "+ Add channel"); forcing it on the first configuration
// of a type was an operator-rejected regression. The roster renders in BOTH
// states: as the full empty-state grid when nothing is configured, and as a
// compact "Available" section under the configured groups otherwise — every
// channel stays reachable in one click at all times, like the original page.

interface ChannelRosterProps {
  types: UnconfiguredChannelEntry[]
  onConfigureType: (channel: UnconfiguredChannelEntry) => void
  // The populated list already shows the disclaimer under the groups. The
  // empty-state roster is the only surface, so it keeps its own.
  includeDisclaimer?: boolean
}

function ChannelRoster({ types, onConfigureType, includeDisclaimer = true }: ChannelRosterProps) {
  return (
    <div data-testid="channel-roster" className="space-y-[var(--space-3)]">
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-[var(--space-2)]">
        {types.map((channel) => {
          const baseType = deriveBaseType(channel)
          return (
            <Button
              key={baseType}
              type="button"
              variant="ghost"
              onClick={() => onConfigureType(channel)}
              data-testid={`channel-roster-connect-${baseType}`}
              className="h-auto items-center justify-start gap-[var(--space-2-5)] rounded-lg border border-[var(--color-border)] bg-[var(--color-surface-1)] p-[var(--space-3)] text-left font-[var(--font-weight-regular)] hover:bg-[var(--color-surface-1)] hover:border-[var(--color-accent)]/50 transition-colors"
            >
              <BrandIcon slug={channelSlug(baseType)} size={22} decorative />
              <span className="flex-1 min-w-0 font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)] truncate">
                {channel.name}
              </span>
              <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-accent)] font-medium shrink-0">Configure</span>
            </Button>
          )
        })}
      </div>
      {includeDisclaimer && <BrandDisclaimer />}
    </div>
  )
}

// ── Create-channel Sheet (US-10 — replaces the modal AddInstanceDialog) ──────

// Discriminated selection state (A7): either the sheet was opened from a
// group's "Add another…"/a roster "Connect" (type locked, no picker), or from
// the global "+ Add channel" entry point (type open for picking from the
// known roster). Replaces the old `defaultType?: string` + `knownTypes`
// pairing, which let a caller pass both/neither with no compile-time check
// that they were used consistently.
type CreateChannelSelection =
  | { mode: 'locked'; baseType: string }
  | { mode: 'pickable'; knownTypes: string[] }

interface CreateChannelSheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  selection: CreateChannelSelection
  typeDisplayName: Map<string, string>
  /** All existing instance keys — used to auto-generate a unique key. */
  existingInstanceIds: Set<string>
  onCreated: (created: ChannelCreateResponse) => void
}

// The instance key (<type>.<slug>) is a persistence detail the operator never
// sees or types (operator-mandated: "my mom must understand the app"). It is
// auto-derived from the chosen workspace's name and de-duplicated against the
// existing instances of that type.
function autoInstanceSlug(workspaceName: string, type: string, existing: Set<string>): string {
  let base = workspaceName
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 24)
    .replace(/-+$/g, '')
  if (!base) base = 'main'
  let slug = base
  let n = 2
  while (existing.has(`${type}.${slug}`)) {
    slug = `${base}-${n}`
    n += 1
  }
  return slug
}

function CreateChannelSheet({
  open,
  onOpenChange,
  selection,
  typeDisplayName,
  existingInstanceIds,
  onCreated,
}: CreateChannelSheetProps) {
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()

  const lockedType = selection.mode === 'locked' ? selection.baseType : undefined

  // No `''` sentinel (A7) — "nothing chosen yet" is represented by `undefined`.
  const [selectedType, setSelectedType] = useState<string | undefined>(lockedType)
  const [selectedWorkspaceId, setSelectedWorkspaceId] = useState<string | undefined>(undefined)
  const [selectedAgentId, setSelectedAgentId] = useState<string | undefined>(undefined)
  const [serverError, setServerError] = useState<string | null>(null)

  // Re-sync the locked/pre-filled type + reset the picks whenever the sheet is
  // (re)opened for a different entry point.
  useEffect(() => {
    if (open) {
      setSelectedType(lockedType)
      setSelectedWorkspaceId(undefined)
      setSelectedAgentId(undefined)
      setServerError(null)
    }
  }, [open, lockedType])

  // Workspace + agent pickers — same sources ChannelConfigPanel's routing
  // section uses (active workspaces for picking; agent must be a non-worker
  // member of the chosen workspace's core team, per ADR-029).
  const { data: workspaces = [] } = useQuery({
    ...activeWorkspacesQueryOptions,
    enabled: open,
  })
  const { data: agents = [] } = useQuery({
    queryKey: ['agents'],
    queryFn: fetchAgents,
    enabled: open,
  })
  const { data: workspaceDetail } = useQuery({
    queryKey: ['workspace', selectedWorkspaceId],
    queryFn: () => fetchWorkspace(selectedWorkspaceId as string),
    enabled: open && selectedWorkspaceId !== undefined,
  })

  const coreTeam = workspaceDetail?.core_team
  const eligibleAgents = (() => {
    const nonWorkers = agents.filter((a) => !isWorker(a))
    if (!selectedWorkspaceId) return []
    if (!coreTeam) return nonWorkers // detail loading or roster absent → don't block on it
    return nonWorkers.filter((a) => coreTeam.includes(a.id))
  })()

  const selectedWorkspace = workspaces.find((w) => w.id === selectedWorkspaceId)
  const canSubmit =
    selectedType !== undefined && selectedWorkspaceId !== undefined && selectedAgentId !== undefined

  const { mutate: doCreate, isPending } = useMutation({
    mutationFn: async () => {
      const type = selectedType as string
      const slug = autoInstanceSlug(selectedWorkspace?.name ?? 'main', type, existingInstanceIds)
      const created = await createChannelInstance({ type, slug })
      // Persist the ADR-029 binding chosen in this dialog. A failure here must
      // not orphan the flow — the instance exists; binding can be finished in
      // Configure — so it is reported, not fatal.
      try {
        // canSubmit (checked in handleSubmit before doCreate) guarantees both
        // picks are named; the routing PUT requires the nonblank pair (K14).
        await setChannelRouting(created.id, {
          workspace_id: selectedWorkspaceId as string,
          default_agent_id: selectedAgentId as string,
        })
      } catch (err) {
        logError({ event: 'createChannelBindingFailed', instanceId: created.id, message: (err as Error).message })
        addToast({
          message: 'Channel added, but assigning the workspace/agent failed — open Configure to finish.',
          variant: 'error',
        })
      }
      return created
    },
    onSuccess: (created) => {
      queryClient.invalidateQueries({ queryKey: ['channels'] })
      queryClient.invalidateQueries({ queryKey: ['channel-routing', created.id] })
      addToast({
        message: `${typeDisplayName.get(created.type) ?? created.type} added — configure it to go live`,
        variant: 'success',
      })
      setServerError(null)
      onOpenChange(false)
      onCreated(created)
    },
    onError: (err: Error) => {
      if (isApiError(err) && err.status === 409) {
        // The auto-key dedupes against the loaded list; a 409 means a race
        // with another session. Retrying via a fresh submit regenerates.
        setServerError('That channel was just added elsewhere — please try again.')
      } else if (isApiError(err)) {
        setServerError(err.userMessage)
      } else {
        // Never surface a raw Error.message (e.g. an ApiSchemaError's
        // internals — zod issue paths, raw response body) to the user (A5).
        setServerError('Unexpected response from the server. Please refresh and try again.')
        logError({ event: 'createChannelInstanceFailed', message: err.message })
      }
    },
  })

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!canSubmit || isPending) return
    setServerError(null)
    doCreate()
  }

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) setServerError(null)
    onOpenChange(nextOpen)
  }

  const lockedTypeName = lockedType ? typeDisplayName.get(lockedType) ?? lockedType : null

  return (
    <Sheet open={open} onOpenChange={handleOpenChange}>
      <SheetContent
        side="right"
        className="sm:w-[420px] bg-[var(--color-surface-0)] border-[var(--color-border)] overflow-y-auto p-0"
        data-testid="create-channel-sheet"
      >
        <SheetHeader className="px-[var(--space-4)] pr-[var(--space-7)]">
          <SheetTitle>
            Add a channel
          </SheetTitle>
        </SheetHeader>
        <SheetDescription className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-relaxed px-[var(--space-4)] pt-[var(--space-2-5)]">
          Pick the channel, the workspace it serves, and the agent that answers.
          It goes live once you configure its credentials.
        </SheetDescription>

        <form onSubmit={handleSubmit} className="px-[var(--space-4)] pt-[var(--space-3)] space-y-[var(--space-3)]">
          {/* Channel type — locked when opened from a group's "Add another…" */}
          <div className="space-y-[var(--space-2)]">
            <Label htmlFor="channel-type-select">
              Channel
            </Label>
            {selection.mode === 'locked' ? (
              <div
                className="flex items-center gap-[var(--space-2)] p-[var(--space-2)] rounded-md border border-[var(--color-border)] bg-[var(--color-surface-2)]"
                data-testid="create-channel-type-locked"
              >
                <BrandIcon slug={channelSlug(selection.baseType)} size={18} label={lockedTypeName ?? selection.baseType} />
                <span className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">{lockedTypeName}</span>
              </div>
            ) : (
              <Select
                value={selectedType}
                onValueChange={(v) => { setSelectedType(v); setServerError(null) }}
              >
                <SelectTrigger
                  id="channel-type-select"
                  data-testid="create-channel-type-select"
                  className="w-full text-[length:var(--type-body-compact-size)]"
                >
                  <SelectValue placeholder="Select a channel" />
                </SelectTrigger>
                <SelectContent>
                  {selection.knownTypes.map((t) => (
                    <SelectItem key={t} value={t}>
                      {typeDisplayName.get(t) ?? t}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </div>

          {/* Workspace (ADR-029: an instance serves exactly one workspace) */}
          <div className="space-y-[var(--space-2)]">
            <Label htmlFor="channel-workspace-select">
              Workspace
            </Label>
            <Select
              value={selectedWorkspaceId}
              onValueChange={(v) => { setSelectedWorkspaceId(v); setSelectedAgentId(undefined); setServerError(null) }}
            >
              <SelectTrigger
                id="channel-workspace-select"
                data-testid="create-channel-workspace-select"
                className="w-full text-[length:var(--type-body-compact-size)]"
              >
                <SelectValue placeholder="Select a workspace" />
              </SelectTrigger>
              <SelectContent>
                {workspaces.map((w) => (
                  <SelectItem key={w.id} value={w.id}>
                    {w.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          {/* Agent (member of the chosen workspace) */}
          <div className="space-y-[var(--space-2)]">
            <Label htmlFor="channel-agent-select">
              Agent
            </Label>
            <Select
              value={selectedAgentId}
              onValueChange={(v) => { setSelectedAgentId(v); setServerError(null) }}
            >
              <SelectTrigger
                id="channel-agent-select"
                data-testid="create-channel-agent-select"
                className="w-full text-[length:var(--type-body-compact-size)]"
              >
                <SelectValue placeholder={selectedWorkspaceId ? 'Select an agent' : 'Pick a workspace first'} />
              </SelectTrigger>
              <SelectContent>
                {eligibleAgents.map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
              Messages on this channel go to this agent in this workspace.
            </p>
          </div>

          {/* Server error */}
          {serverError && (
            <div
              className="flex items-start gap-[var(--space-2)] rounded-md border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 px-[var(--space-2-5)] py-[var(--space-2)]"
              data-testid="create-channel-server-error"
              role="alert"
            >
              <Warning size={14} className="text-[var(--color-error)] mt-[var(--space-0-5)] shrink-0" />
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{serverError}</p>
            </div>
          )}

          <div className="flex gap-[var(--space-2)] pt-[var(--space-2)] border-t border-[var(--color-border)]">
            <Button
              type="button"
              variant="outline"
              className="flex-1"
              onClick={() => handleOpenChange(false)}
              disabled={isPending}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              className="flex-1"
              disabled={!canSubmit || isPending}
              data-testid="create-channel-submit-btn"
            >
              {isPending ? 'Adding…' : 'Add channel'}
            </Button>
          </div>
        </form>
      </SheetContent>
    </Sheet>
  )
}

// ── Delete confirmation dialog ────────────────────────────────────────────────

interface DeleteConfirmDialogProps {
  channel: ConfiguredChannelEntry | null
  onClose: () => void
}

function DeleteConfirmDialog({ channel, onClose }: DeleteConfirmDialogProps) {
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()
  const [deleteError, setDeleteError] = useState<string | null>(null)

  const instanceId = channel?.instance_id ?? ''
  const isEnabled = channel?.enabled === true

  const { mutate: doDelete, isPending } = useMutation({
    mutationFn: () => deleteChannelInstance(instanceId),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['channels'] })
      addToast({ message: `Channel instance "${instanceId}" deleted`, variant: 'success' })
      setDeleteError(null)
      onClose()
    },
    onError: (err: Error) => {
      if (isApiError(err) && err.status === 404) {
        // Already gone — refresh the list and close
        queryClient.invalidateQueries({ queryKey: ['channels'] })
        setDeleteError(null)
        onClose()
      } else {
        // Keep the dialog open and show the error inline so a failed
        // destructive delete does not appear to succeed (dialog stays open).
        setDeleteError(isApiError(err) ? err.userMessage : err.message)
      }
    },
  })

  function handleOpenChange(open: boolean) {
    if (!open) {
      setDeleteError(null)
      onClose()
    }
  }

  return (
    <AlertDialog open={channel !== null} onOpenChange={handleOpenChange}>
      <AlertDialogContent data-testid="delete-instance-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle className="font-headline text-[var(--color-secondary)]">
            Delete channel instance
          </AlertDialogTitle>
          <AlertDialogDescription className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
            This will permanently remove{' '}
            <span className="font-mono text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)]">
              {instanceId}
            </span>{' '}
            including its configuration, credentials, and per-instance state. This cannot be undone.
          </AlertDialogDescription>
          {isEnabled && (
            <p className="mt-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]" data-testid="delete-instance-enabled-warning">
              This channel is enabled; deleting will stop it and remove its credentials and state.
            </p>
          )}
        </AlertDialogHeader>

        {/* Inline error — keep dialog open on failure so the user knows the delete did not succeed */}
        {deleteError && (
          <div
            className="flex items-start gap-[var(--space-2)] rounded-md border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 px-[var(--space-2-5)] py-[var(--space-2)]"
            data-testid="delete-instance-error"
            role="alert"
          >
            <Warning size={14} className="text-[var(--color-error)] mt-[var(--space-0-5)] shrink-0" />
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{deleteError}</p>
          </div>
        )}

        <AlertDialogFooter>
          <AlertDialogCancel
            disabled={isPending}
            onClick={() => { setDeleteError(null); onClose() }}
            data-testid="delete-instance-cancel-btn"
          >
            Cancel
          </AlertDialogCancel>
          <AlertDialogAction
            disabled={isPending}
            onClick={() => { setDeleteError(null); doDelete() }}
            className="bg-[var(--color-error)] hover:bg-[var(--color-destructive-action-hover)] text-[var(--color-primary)]"
            data-testid="delete-instance-confirm-btn"
          >
            {isPending ? 'Deleting…' : 'Delete'}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

// ── Email mailbox row (multi-mailbox — one row per (agent, workspace) pair) ──
//
// Mirrors the visual style of the section's original single card (icon,
// title, badges, Configure on the right) rather than ChannelInstanceRow's
// binding-first layout — email rows lead with the owning agent's name, not a
// workspace→agent binding string. A mailbox belongs to exactly one
// (agent, workspace) pair, so the same agent can legitimately appear in two
// rows (a different role/inbox per workspace) — testids key off BOTH ids to
// avoid collisions.

/**
 * Stable key for an (agent, workspace) mailbox pair — the row's identity (an
 * agent can legitimately own a mailbox in more than one workspace, so
 * agent_id alone is not unique). Shared between MailboxRow's testids and the
 * roster's `.map` key so the two never drift apart.
 */
function mailboxPairKey(mailbox: Pick<Mailbox, 'agent_id' | 'workspace_id'>): string {
  return `${mailbox.agent_id}-${mailbox.workspace_id}`
}

interface MailboxRowProps {
  mailbox: Mailbox
  agentNameById: Map<string, string>
  workspaceNameById: Map<string, string>
  onConfigure: () => void
}

function MailboxRow({ mailbox, agentNameById, workspaceNameById, onConfigure }: MailboxRowProps) {
  // Fall back to the raw id when the name lookup misses (deleted agent,
  // archived workspace) — never hide the row just because a name is unresolved.
  const agentName = agentNameById.get(mailbox.agent_id) ?? mailbox.agent_id
  const workspaceName = workspaceNameById.get(mailbox.workspace_id) ?? mailbox.workspace_id
  // #1277 — the backend's `status` is authoritative over the local
  // enabled+configured derivation: a mailbox it reports "degraded" is enabled
  // but cannot start (e.g. its password secret reference is missing), so it
  // must never render as Active. `status` is optional (omitted by servers
  // that do not report it) — absent means no signal, and the historical
  // enabled+configured badge stands.
  const isDegraded = mailbox.status === 'degraded'
  const isActive = mailbox.enabled && mailbox.configured && !isDegraded
  // The pair (agent_id, workspace_id) is the row's identity — an agent can
  // legitimately appear in two rows (a different mailbox per workspace), so
  // testids must key off both ids to avoid collisions.
  const pairKey = mailboxPairKey(mailbox)

  return (
    <Card
      data-testid={`mailbox-row-${pairKey}`}
      className="flex items-center gap-[var(--space-2-5)] p-[var(--space-3)]"
    >
      <Envelope size={20} weight="duotone" className="text-[var(--color-accent)] shrink-0" />
      <div className="flex-1 min-w-0">
        <div className="flex items-center gap-[var(--space-2)] flex-wrap">
          <span className="font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
            {agentName}
          </span>
          <Badge variant="outline" className="text-[length:var(--type-caption-size)] font-mono">
            imap + smtp
          </Badge>
          {isActive ? (
            <Badge variant="success" className="text-[length:var(--type-caption-size)]">
              Active
            </Badge>
          ) : isDegraded ? (
            <Badge variant="error" className="text-[length:var(--type-caption-size)]">
              Degraded
            </Badge>
          ) : (
            <Badge variant="muted" className="text-[length:var(--type-caption-size)]">
              Not configured
            </Badge>
          )}
        </div>
        {/* #1277 — the status_reason names the exact cause (e.g. the missing
            secret reference). Mirrors the channel rows' degraded_reason line,
            without its truncate: this reason is the diagnostic the operator
            must read in full, and clipping it could hide exactly the
            reference name it exists to show. */}
        {isDegraded && mailbox.status_reason && (
          <p className="mt-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
            {mailbox.status_reason}
          </p>
        )}
        <p className="mt-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-muted)] truncate">
          {mailbox.username || 'No address set'}
          {workspaceName ? ` · ${workspaceName}` : ''}
        </p>
      </div>
      <div className="flex items-center gap-[var(--space-2)] shrink-0">
        <Button
          type="button"
          variant="ghost"
          onClick={onConfigure}
          className="h-auto gap-[var(--space-1)] p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)] transition-colors font-medium"
          aria-label={`Configure ${agentName} mailbox${workspaceName ? ` (${workspaceName})` : ''}`}
          data-testid={`mailbox-configure-btn-${pairKey}`}
        >
          <Gear size={13} />
          Configure
        </Button>
      </div>
    </Card>
  )
}

// ── ConnectorsScreen ──────────────────────────────────────────────────────────

export function ConnectorsScreen() {
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()

  const [configuringChannel, setConfiguringChannel] = useState<ConfiguringChannel | null>(null)
  // Retains the last non-null configuringChannel so ChannelConfigPanel can stay
  // ALWAYS mounted (mirrors EmailMailboxPanel/CreateChannelSheet below) — its props
  // must survive the close animation instead of unmounting immediately when
  // configuringChannel is cleared to null. Written in an effect (not during
  // render) per React's rules-of-refs; the effect from the last non-null render
  // always commits before configuringChannel can transition back to null.
  const lastConfiguringChannelRef = useRef<ConfiguringChannel | null>(null)
  useEffect(() => {
    if (configuringChannel) lastConfiguringChannelRef.current = configuringChannel
  }, [configuringChannel])
  const configuringChannelProps = configuringChannel ?? lastConfiguringChannelRef.current
  const [mailboxPanel, setMailboxPanel] = useState<{ open: boolean; target: Mailbox | null }>({ open: false, target: null })

  // Create-channel Sheet state (US-10)
  const [createChannelOpen, setCreateChannelOpen] = useState(false)
  const [createChannelBaseType, setCreateChannelBaseType] = useState<string | undefined>(undefined)

  // Delete confirmation state
  const [channelToDelete, setChannelToDelete] = useState<ConfiguredChannelEntry | null>(null)

  const { data: allChannels = [], isLoading, isError } = useQuery({
    queryKey: ['channels'],
    queryFn: fetchChannels,
  })
  // Query observer notifications are deferred. Read the same cache synchronously
  // so a settled mutation cannot briefly unmount the viewer and erase its QR
  // before the parent's enabled prop catches up with the completed readback.
  const subscribeToChannels = useCallback((onChange: () => void) =>
    queryClient.getQueryCache().subscribe((event) => {
      if (event.query.queryKey[0] === 'channels') onChange()
    }), [queryClient])
  const readChannelsState = useCallback(
    () => queryClient.getQueryState<ChannelEntry[]>(['channels']), [queryClient],
  )
  const channelsState = useSyncExternalStore(subscribeToChannels, readChannelsState)
  // Selection retains identity for the close animation, not mutable state.
  const currentConfiguringChannel = channelsState?.data?.find(
    (channel) => (channel.instance_id ?? channel.id) === configuringChannelProps?.id,
  )

  // Split channels: email is surfaced separately as a "mailbox account" (M11 decision —
  // email is a tool, not a conversational channel), and webchat is a singleton
  // built-in with no ADR-029 multi-instance/binding concept — both are excluded
  // from the type-grouped instance list so they don't appear twice or confuse
  // the "N instances per type" model.
  const channels = allChannels.filter((c) => c.id !== EMAIL_CHANNEL_ID && c.id !== WEBCHAT_ID)
  const webchatChannel = allChannels.find((c) => c.id === WEBCHAT_ID)

  // Email mailbox roster (M11, multi-mailbox follow-up — every (agent,
  // workspace) pair may own one): a mailbox is per-pair, NOT a channel — the
  // /channels list has no email entry. GET /mailboxes lists every configured
  // mailbox without 404s (empty list = none), so no per-pair probing.
  const { data: mailboxes = [], isLoading: mailboxesLoading, isError: mailboxesError } = useQuery({
    queryKey: ['agent-mailboxes'],
    queryFn: fetchMailboxes,
  })

  // Disabled bare stubs look like never-configured templates on the list.
  // One config read each — and only those — separates a saved credential
  // (#1569). Each read settles on its own.
  const stubReads = useBareStubCredentialReads(channels)

  // "Configured" (FR-008) = has a persisted instance — the backend only sets
  // instance_id on entries backed by a real config.Channels[] map key; the
  // static "available but unconfigured" placeholder rows omit it. A disabled
  // bare stub joins this list when its config read shows a saved credential,
  // or when that read failed (the card stays, with a notice).
  const configuredInstances = channels.filter((channel) => isConfigured(channel, stubReads))
  // Every instance key currently in use — the create Sheet dedupes its
  // auto-generated key against this set.
  const existingInstanceIds = useMemo(
    () => new Set(allChannels.map((c) => c.instance_id).filter((v): v is string => v !== undefined)),
    [allChannels],
  )
  const unconfiguredChannels = channels.filter((channel) => isUnconfigured(channel, stubReads))

  // Derive the set of known base types (both configured and connectable) for
  // the create-Sheet's type picker.
  const knownBaseTypes = Array.from(new Set(channels.map(deriveBaseType))).sort()

  // Single pass over `channels` (A12) — baseType -> display name, baseType ->
  // native_available (WhatsApp-only capability flag), and baseType -> its
  // configured instances all fall out of one iteration instead of three
  // separate O(n) useMemos with an identical [channels] dependency.
  const { typeDisplayName, nativeAvailableByType, groupedInstances } = useMemo(() => {
    const typeDisplayName = new Map<string, string>()
    const nativeAvailableByType = new Map<string, boolean | undefined>()
    const groupedInstances = new Map<string, ConfiguredChannelEntry[]>()
    for (const c of channels) {
      const baseType = deriveBaseType(c)
      if (!typeDisplayName.has(baseType)) typeDisplayName.set(baseType, c.name)
      if (c.native_available !== undefined) nativeAvailableByType.set(baseType, c.native_available)
      if (isConfigured(c, stubReads)) {
        const arr = groupedInstances.get(baseType) ?? []
        arr.push(c)
        groupedInstances.set(baseType, arr)
      }
    }
    return { typeDisplayName, nativeAvailableByType, groupedInstances }
  }, [channels, stubReads])

  const groupedTypeOrder = useMemo(() => Array.from(groupedInstances.keys()).sort(), [groupedInstances])

  // Workspace + agent name-resolution lists — same query keys ChannelConfigPanel
  // uses (agents) so the TanStack Query cache is shared; workspaces are fetched
  // with status "all" (not "active") so an archived-but-bound workspace still
  // resolves to a name instead of falling back to its raw id.
  const { data: workspaces = [], isError: workspacesError } = useQuery({
    queryKey: ['workspaces', { status: 'all' }],
    queryFn: () => fetchWorkspaces({ status: 'all' }),
    enabled: configuredInstances.length > 0 || mailboxes.length > 0,
  })
  const { data: agentsList = [], isError: agentsListError } = useQuery({
    queryKey: ['agents'],
    queryFn: fetchAgents,
    enabled: configuredInstances.length > 0 || mailboxes.length > 0,
  })
  const workspaceNameById = useMemo(() => new Map(workspaces.map((w) => [w.id, w.name])), [workspaces])
  const agentNameById = useMemo(() => new Map(agentsList.map((a) => [a.id, a.name])), [agentsList])

  // A3 — a workspaces/agents fetch failure silently degrades every row's
  // binding to raw ids; log it once (per transition) rather than staying quiet.
  useEffect(() => {
    if (workspacesError) logError({ event: 'workspacesFetchFailed' })
  }, [workspacesError])
  useEffect(() => {
    if (agentsListError) logError({ event: 'agentsFetchFailed' })
  }, [agentsListError])

  const { mutate: doToggleChannel } = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      enabled ? disableChannel(id) : enableChannel(id),
    onSuccess: (_, { enabled }) => {
      addToast({ message: enabled ? 'Channel disabled' : 'Channel enabled', variant: 'success' })
    },
    onError: (err: Error, { id, enabled }) =>
      addToast({
        message: !enabled && id.split('.')[0] === 'whatsapp'
          ? getWhatsAppEnableErrorMessage(err, 'Failed to enable channel')
          : isApiError(err) ? err.userMessage : err.message,
        variant: 'error',
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['channels'] }),
  })

  function openCreateFor(baseType?: string) {
    setCreateChannelBaseType(baseType)
    setCreateChannelOpen(true)
  }

  function handleCreated(created: ChannelCreateResponse) {
    // The create flow is a deliberate two-step handoff (US-10 AS-2), not a
    // single combined form: CreateChannelSheet only mints the instance
    // (type + slug); this callback then immediately opens ChannelConfigPanel
    // for it so the operator sets its workspace→agent binding as the very
    // next step, without an extra click to find and open Configure themselves.
    setConfiguringChannel({
      id: created.id,
      name: typeDisplayName.get(created.type) ?? created.type,
      nativeAvailable: nativeAvailableByType.get(created.type),
    })
  }

  const createChannelSelection: CreateChannelSelection = createChannelBaseType
    ? { mode: 'locked', baseType: createChannelBaseType }
    : { mode: 'pickable', knownTypes: knownBaseTypes }

  // Roster "Configure" — the restored ORIGINAL flow: open ChannelConfigPanel
  // directly on the bare type key (token + routing + Save & Enable in one
  // slide-over). No slug, no instance creation for the first configuration.
  const configureType = (channel: UnconfiguredChannelEntry) =>
    setConfiguringChannel({
      id: channel.instance_id ?? channel.id,
      name: channel.name,
      nativeAvailable: channel.native_available,
    })

  // A11 — a single if/else render function instead of a 4-way nested ternary.
  // Composes with the outer isError gate (A2): the caller never invokes this
  // while `isError` is true (the whole content area is replaced by one
  // hoisted ErrorState instead), so it only has loading/empty/populated to handle.
  function renderChannelsBody() {
    if (isLoading) return <SkeletonList />
    if (configuredInstances.length === 0) {
      return <ChannelRoster types={unconfiguredChannels} onConfigureType={configureType} />
    }
    return (
      <div className="space-y-[var(--space-4)]">
        {groupedTypeOrder.map((baseType) => (
          <ChannelTypeGroup
            key={baseType}
            baseType={baseType}
            displayName={typeDisplayName.get(baseType) ?? baseType}
            instances={groupedInstances.get(baseType) ?? []}
            settingsUnchecked={stubReads.settingsUnchecked}
            onRetrySettingsCheck={stubReads.retry}
            workspaceNameById={workspaceNameById}
            agentNameById={agentNameById}
            onConfigure={(channel) =>
              setConfiguringChannel({
                id: channel.instance_id,
                name: channel.name,
                nativeAvailable: channel.native_available,
              })
            }
            onToggle={(channel) =>
              doToggleChannel({ id: channel.instance_id, enabled: channel.enabled })
            }
            onDelete={(channel) => setChannelToDelete(channel)}
            onAddAnother={openCreateFor}
          />
        ))}
        {unconfiguredChannels.length > 0 && (
          <ChannelRoster
            types={unconfiguredChannels}
            onConfigureType={configureType}
            includeDisclaimer={false}
          />
        )}
        <BrandDisclaimer />
      </div>
    )
  }

  return (
    <div className="absolute inset-0 flex flex-col">
      <ScreenHeader title="Connectors" />
      <div className="flex-1 overflow-y-auto pb-[env(safe-area-inset-bottom,var(--space-0))]">
      <div className="max-w-4xl mx-auto px-[var(--space-3)] py-[var(--space-4)]">
        {/* Header */}
        <div className="mb-[var(--space-4)] flex items-start justify-between gap-[var(--space-3)]">
          <div>
            <h1 className="font-headline text-2xl font-bold text-[var(--color-secondary)]">Connectors</h1>
            <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
              Connect Telegram, Discord, Slack and more, and choose which agent answers each.
            </p>
          </div>
          {/* Global create action (shown when the channel list is loaded) */}
          {!isLoading && !isError && knownBaseTypes.length > 0 && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="shrink-0 gap-[var(--space-1)]"
              onClick={() => openCreateFor(undefined)}
              data-testid="add-channel-instance-btn"
              aria-label="Add channel"
            >
              <Plus size={14} />
              Add channel
            </Button>
          )}
        </div>

        <ConnectorsScreenSlot />

        {/* A2 — a channels-list fetch failure must not silently degrade the
            Email/Web Chat sections (both read from the same `allChannels`
            query) into misleading "Not configured" / dropped states. One
            hoisted error banner replaces all three data sections; the panels
            and dialogs below stay mounted since they're independent overlays,
            not part of the list. */}
        {isError ? (
          <ErrorState message="Could not load channels." />
        ) : (
          <>
            {/* ── Email Mailboxes (M11, multi-mailbox follow-up — email is a
                tool, not a channel; every (agent, workspace) pair may own
                its own mailbox) ── */}
            <div className="mb-[var(--space-5)]">
              <div className="flex items-center justify-between gap-[var(--space-2)] mb-[var(--space-2-5)]">
                <h2 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)] uppercase tracking-wider">
                  Email
                </h2>
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setMailboxPanel({ open: true, target: null })}
                  data-testid="email-mailbox-add-btn"
                  className="h-auto gap-[var(--space-1)] p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-accent)] hover:bg-transparent hover:text-[var(--color-accent)]/80 transition-colors font-medium"
                >
                  <Plus size={12} />
                  Add mailbox
                </Button>
              </div>
              <div data-testid="email-mailbox-card" className="space-y-[var(--space-2)]">
                {mailboxesLoading ? (
                  <Card className="h-16 animate-pulse" />
                ) : mailboxesError ? (
                  <Card className="flex items-center gap-[var(--space-2-5)] p-[var(--space-3)]">
                    <Envelope size={20} weight="duotone" className="text-[var(--color-muted)] shrink-0" />
                    <span className="text-[length:var(--type-body-compact-size)] text-[var(--color-error)]">Could not load mailboxes.</span>
                  </Card>
                ) : mailboxes.length === 0 ? (
                  <Card className="flex items-center gap-[var(--space-2-5)] p-[var(--space-3)]">
                    <Envelope size={20} weight="duotone" className="text-[var(--color-accent)] shrink-0" />
                    <div className="flex-1 min-w-0">
                      <div className="flex items-center gap-[var(--space-2)] flex-wrap">
                        <span className="font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                          Email Mailbox
                        </span>
                        <Badge variant="outline" className="text-[length:var(--type-caption-size)] font-mono">
                          imap + smtp
                        </Badge>
                        <Badge variant="muted" className="text-[length:var(--type-caption-size)]">
                          Not configured
                        </Badge>
                      </div>
                      <p className="mt-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                        Give an agent its own inbox. It reads mail on heartbeat; unhandled mail becomes Board tasks.
                      </p>
                    </div>
                  </Card>
                ) : (
                  mailboxes.map((mb) => (
                    <MailboxRow
                      key={mailboxPairKey(mb)}
                      mailbox={mb}
                      agentNameById={agentNameById}
                      workspaceNameById={workspaceNameById}
                      onConfigure={() => setMailboxPanel({ open: true, target: mb })}
                    />
                  ))
                )}
              </div>
            </div>

            {/* ── Web Chat (built-in, singleton, always on — no ADR-029 binding) ── */}
            {webchatChannel && (
              <div className="mb-[var(--space-5)]">
                <div className="flex items-center gap-[var(--space-2)] mb-[var(--space-2-5)]">
                  <h2 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)] uppercase tracking-wider">
                    Built-in
                  </h2>
                </div>
                <Card
                  data-testid={`channel-card-${webchatChannel.id}`}
                  className="flex items-center gap-[var(--space-2-5)] p-[var(--space-3)]"
                >
                  <div className="flex-1 min-w-0">
                    <div className="flex items-center gap-[var(--space-2)] flex-wrap">
                      <span className="font-medium text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                        {webchatChannel.name}
                      </span>
                      <Badge variant="success" className="text-[length:var(--type-caption-size)]">
                        Always on
                      </Badge>
                    </div>
                    <p className="mt-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                      Built into every Omnipus install. No configuration needed.
                    </p>
                  </div>
                </Card>
              </div>
            )}

            {/* ── Channels (conversational, type-grouped instances) ── */}
            <div>
              <div className="flex items-center gap-[var(--space-2)] mb-[var(--space-2-5)]">
                <h2 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)] uppercase tracking-wider">
                  Channels
                </h2>
              </div>

              {/* A3 — a workspaces/agents fetch failure silently degrades every
                  row's binding to raw ids; surface it once, near the heading. */}
              {(workspacesError || agentsListError) && (
                <p
                  className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] mb-[var(--space-2)]"
                  data-testid="channel-names-error-notice"
                >
                  Couldn&apos;t load workspace/agent names — showing raw IDs
                </p>
              )}

              {renderChannelsBody()}
            </div>
          </>
        )}

        {/* Channel config slide-over — always mounted (mirrors EmailMailboxPanel
            and CreateChannelSheet below) so its props survive the close
            animation instead of unmounting immediately.
            key={configuringChannelProps?.id}: forces a fresh ChannelConfigPanel
            instance whenever the CONFIGURED channel identity changes. This
            covers the one case the panel's own close-effect can't: clicking
            "Configure" on a different row while the panel is already open for
            another channel — configuringChannel jumps straight from A to B,
            `open` never transitions to false, so the panel's `!open` reset
            effect never runs and B would otherwise inherit A's leftover
            formValues/dirty flag/auth-method selection.
            A same-instance close+reopen of the SAME channel does NOT rely on
            this key — it does not remount at all, and does not need to: the
            panel's own `!open` reset effect clears formValues/isDirtyRef/
            gChatAuthMethod on close, and its hydration effect re-runs on every
            reopen because `open` is itself one of that effect's dependencies
            (see ChannelConfigPanel.tsx), so it re-hydrates from the query data
            even when that data is the same object reference TanStack Query's
            structural sharing handed back from before the close.
            Keyed on `configuringChannelProps` (the close-animation-surviving
            ref), not `configuringChannel` directly: keying on the latter would
            go to the `'none'` key the instant the panel starts closing
            (configuringChannel -> null), destroying the instance mid-close and
            killing the exit animation. Keying on the ref-backed value keeps
            the key — and the instance — stable for the whole close animation
            of a given channel, and only changes when a genuinely different
            channel becomes current. */}
        <ChannelConfigPanel
          key={configuringChannelProps?.id ?? 'none'}
          channelId={configuringChannelProps?.id ?? ''}
          channelName={configuringChannelProps?.name ?? ''}
          nativeAvailable={configuringChannelProps?.nativeAvailable}
          enabled={channelsState?.status === 'success' ? currentConfiguringChannel?.enabled : undefined}
          enabledStateUnknown={channelsState?.status === 'error'}
          rejectedSenders={currentConfiguringChannel?.rejected_senders}
          open={configuringChannel !== null}
          onOpenChange={(open) => {
            if (!open) setConfiguringChannel(null)
          }}
        />

        {/* Email mailbox account config slide-over */}
        <EmailMailboxPanel
          open={mailboxPanel.open}
          onOpenChange={(next) => setMailboxPanel((prev) => ({ ...prev, open: next }))}
          mailbox={mailboxPanel.target}
          mailboxes={mailboxes}
        />

        {/* Create-channel Sheet (US-10) */}
        <CreateChannelSheet
          open={createChannelOpen}
          onOpenChange={setCreateChannelOpen}
          selection={createChannelSelection}
          typeDisplayName={typeDisplayName}
          existingInstanceIds={existingInstanceIds}
          onCreated={handleCreated}
        />

        {/* Delete confirmation dialog */}
        <DeleteConfirmDialog
          channel={channelToDelete}
          onClose={() => setChannelToDelete(null)}
        />
      </div>
      </div>
    </div>
  )
}
