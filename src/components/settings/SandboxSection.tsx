import { useCallback, useState, useEffect, useId, useMemo, useRef, useSyncExternalStore } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ShieldCheck,
  ShieldWarning,
  Shield,
  ArrowsClockwise,
  CaretDown,
  CaretUp,
  XCircle,
  Cpu,
  Warning,
} from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  fetchSandboxStatus,
  fetchSandboxConfig,
  updateSandboxConfig,
} from '@/lib/api'
import type { PendingRestartEntry, SandboxStatus, SandboxConfigResponse } from '@/lib/api'
import { Callout, CalloutDescription, CalloutTitle } from '@/components/ui/callout'
import { setByEnvironmentText } from './environmentLock'
import { CHANGES_KEPT_ACTION } from './ReadErrorCallout'
import { PasswordBadge, RestartBadge } from './SaveBar'
import { checkFormPart, sameValue, toWriteResponse, type PartCheck } from './saveOutcome'
import type { FormSavePart } from './useFormSaveBar'
import { useSectionSavePart } from './SectionSaveScope'
import { AllowedPathsEditor } from './AllowedPathsEditor'
import { SsrfEditor, SSRF_PRESETS } from './SsrfEditor'
import { settingsRow } from './settingsSections'
import { cn } from '@/lib/utils'
import { SectionLoading } from './SectionLoading'
import { errorCause } from './errorCause'
import { PENDING_RESTART_QUERY_KEY, usePendingRestart } from '@/hooks/restart'

// ── Constants ─────────────────────────────────────────────────────────────────

const ABI4_BANNER_SESSION_KEY = 'omnipus:abi4-banner-dismissed'

// SSRF entry validation — hostname/IP/CIDR check matching server-side rules.
function isValidSsrfEntry(entry: string): boolean {
  const trimmed = entry.trim()
  if (!trimmed) return false
  if (trimmed.includes('/')) {
    const slashIdx = trimmed.lastIndexOf('/')
    const ip = trimmed.slice(0, slashIdx)
    const prefixStr = trimmed.slice(slashIdx + 1)
    const prefixNum = parseInt(prefixStr, 10)
    if (isNaN(prefixNum) || prefixNum < 0 || prefixStr === '') return false
    const ipv4Re = /^(\d{1,3}\.){3}\d{1,3}$/
    if (ipv4Re.test(ip) && prefixNum <= 32) return true
    if (ip.includes(':') && prefixNum <= 128) return true
    return false
  }
  const ipv4Re = /^(\d{1,3}\.){3}\d{1,3}$/
  if (ipv4Re.test(trimmed)) return true
  if (trimmed.includes(':')) return true
  const hostnameRe = /^[A-Za-z0-9][A-Za-z0-9.-]*$/
  return hostnameRe.test(trimmed)
}

/**
 * Text that names a start option such as --sandbox=off, with the option kept
 * on one line. A browser may otherwise break the line after a hyphen.
 */
function OptionText({ text }: { text: string }) {
  return text.split(/(--[a-z][\w-]*(?:=\w+)?)/).map((part, i) =>
    i % 2 === 1 ? <span key={i} className="whitespace-nowrap">{part}</span> : part)
}

/** Why the sandbox is off, from SandboxStatus.disabled_by (S-06). */
function sandboxOffReason(disabledBy: string | undefined): string {
  switch (disabledBy) {
    case 'cli_flag':
      return 'Omnipus was started with --sandbox=off.'
    case 'config':
      return 'The saved sandbox mode is Off.'
    case 'kernel_unsupported':
      return 'This system does not support the kernel sandbox.'
    default:
      return 'Choose Enforce below and restart the gateway to turn it on.'
  }
}

function isWildcardEntry(entry: string): boolean {
  return entry === '0.0.0.0/0' || entry === '::/0'
}

const EMPTY_LIST: string[] = []

// Row labels of the restart-gated keys of PUT /security/sandbox-config, for
// the restart offer (round U). The workspace limit's key varies by gateway
// version (WORKSPACE_LIMIT_KEYS), so it is the fallback.
const SANDBOX_RESTART_LABELS: Record<string, string> = {
  mode: 'Sandbox mode',
  filesystem_model: 'Filesystem model',
  allowed_paths: 'Allowed folders',
}

/** Same entries in the same order (a removed or added row is a change). */
function sameList(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i])
}

function listsMatch(a: string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false
  const sortedA = [...a].sort()
  const sortedB = [...b].sort()
  return sortedA.every((v, i) => v === sortedB[i])
}

// ── Workspace file limit (ADR-068 §6) ─────────────────────────────────────────
//
// The workspace path guard is a DIFFERENT boundary from the kernel sandbox,
// and the two have been routinely confused: an operator turns the sandbox
// off, finds commands still refused, and nothing on this page names the rule
// that refused them (UAT defect 002). The kernel sandbox decides how the
// operating system polices a child process that has already been started; the
// workspace limit is a check Omnipus makes in-process and earlier, over the
// paths an agent's file tools and the text of a bash command may name.
//
// ── Why this is read defensively rather than off the generated type ──
//
// When this control was written the setting had no place in the sandbox-config
// payload at all: it was environment-variable only (pkg/config/config.go tags
// AgentDefaults.RestrictToWorkspace `json:"-"`), and its exposure was landing
// in parallel. The generated zod schema is .passthrough(), so a key the SPA
// does not know about survives response validation and arrives here intact —
// which means this control lights up the moment a gateway starts sending it,
// with no SPA release.
//
// Two spellings are accepted because the backend key was still being named
// while this shipped: `workspace_path_guard` (the settled name — a dedicated
// sandbox-scoped key, chosen so it can only be written through this
// re-auth-gated endpoint) and `restrict_to_workspace` (the name of the agent
// default it resolves into, in case the REST layer echoes that instead).
//
// Whichever spelling the server used on the way IN is the one written back
// out. That is not tidiness: PUTting the other name would be accepted with a
// 200 and silently ignored, which is precisely the "control that looks like it
// worked and did nothing" this section exists to stop.
const WORKSPACE_LIMIT_KEYS = ['workspace_path_guard', 'restrict_to_workspace'] as const
type WorkspaceLimitKey = (typeof WORKSPACE_LIMIT_KEYS)[number]

// The environment escape hatch outranks the saved setting on the backend
// (OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE — the FR-001 ops hatch, kept
// deliberately at the top of the precedence order). While it is in force a
// saved change here would persist and change nothing at runtime, so the
// control must not be offered. The gateway is expected to say so with this
// flag; when it is absent the UI falls back to a standing caveat, which is the
// most honest thing available without a signal.
const WORKSPACE_LIMIT_ENV_OVERRIDE_KEY = 'workspace_path_guard_env_override'
const WORKSPACE_LIMIT_ENV_VAR = 'OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE'

type WorkspaceLimit = {
  /** The exact key the server sent — the only key we send back. */
  key: WorkspaceLimitKey
  value: boolean
  /** True when the environment variable is overriding the saved value. */
  envOverride: boolean
}

// undefined means "this gateway does not report the setting" — NOT "off". A
// non-boolean (null, a string, a number) is treated the same way: a value the
// server never actually asserted must never be rendered as a chosen one.
function readWorkspaceLimit(data: SandboxConfigResponse | undefined | null): WorkspaceLimit | undefined {
  const raw = data as unknown as Record<string, unknown> | undefined | null
  if (!raw) return undefined
  for (const key of WORKSPACE_LIMIT_KEYS) {
    const value = raw[key]
    if (typeof value === 'boolean') {
      return { key, value, envOverride: raw[WORKSPACE_LIMIT_ENV_OVERRIDE_KEY] === true }
    }
  }
  return undefined
}

// PUT body for a sandbox-config mutation. SandboxConfigUpdate (generated from
// contracts/components/schemas/SandboxConfigUpdate.yaml) does not carry either
// workspace-limit spelling yet; the intersection keeps every other field
// checked against the real contract while letting this one through until the
// contract catches up.
type SandboxUpdateBody = Parameters<typeof updateSandboxConfig>[0] &
  Partial<Record<WorkspaceLimitKey, boolean>>

// ── Status dot ────────────────────────────────────────────────────────────────

type DotVariant = 'green' | 'amber' | 'red'

function StatusDot({ variant }: { variant: DotVariant }) {
  const colors: Record<DotVariant, string> = {
    green: 'var(--color-success)',
    amber: 'var(--color-warning)',
    red: 'var(--color-error)',
  }
  return (
    <span
      className="inline-block w-2 h-2 rounded-full flex-shrink-0"
      style={{ backgroundColor: colors[variant] }}
      aria-hidden="true"
    />
  )
}

// ── Capability badge ──────────────────────────────────────────────────────────

function CapBadge({ children }: { children: React.ReactNode }) {
  return (
    <span className="inline-block rounded px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-mono border border-[var(--color-border)] bg-[var(--color-surface-2)] text-[var(--color-secondary)]">
      {children}
    </span>
  )
}

// ── Skeleton ──────────────────────────────────────────────────────────────────

function SandboxSkeleton() {
  return (
    <Card className="p-[var(--space-3)] space-y-[var(--space-2-5)] animate-pulse">
      <div className="flex items-center gap-[var(--space-2)]">
        <div className="w-2 h-2 rounded-full bg-[var(--color-border)]" />
        <div className="h-4 w-32 rounded bg-[var(--color-border)]" />
      </div>
      <div className="h-3 w-full rounded bg-[var(--color-border)]" />
      <div className="h-3 w-2/3 rounded bg-[var(--color-border)]" />
    </Card>
  )
}

// ── Capabilities detail ───────────────────────────────────────────────────────

function CapabilitiesPanel({ data }: { data: SandboxStatus }) {
  const hasFeatures = data.landlock_features && data.landlock_features.length > 0
  const hasSyscalls = data.blocked_syscalls && data.blocked_syscalls.length > 0

  return (
    <div className="border-t border-[var(--color-border)] pt-[var(--space-2-5)] space-y-[var(--space-2-5)] mt-[var(--space-2-5)]">
      <p className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider text-[var(--color-muted)]">
        Capabilities
      </p>

      {data.abi_version != null && (
        <div className="flex items-center justify-between">
          <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Landlock ABI version</span>
          <CapBadge>{data.abi_version}</CapBadge>
        </div>
      )}

      {hasFeatures && (
        <div className="space-y-[var(--space-1)]">
          <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Landlock features</span>
          <div className="flex flex-wrap gap-[var(--space-1)]">
            {data.landlock_features!.map((f) => (
              <CapBadge key={f}>{f}</CapBadge>
            ))}
          </div>
        </div>
      )}

      <div className="flex items-center justify-between">
        <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Seccomp-BPF</span>
        <span
          className="text-[length:var(--type-utility-xs-size)] font-medium"
          style={{ color: data.seccomp_enabled ? 'var(--color-success)' : 'var(--color-muted)' }}
        >
          {data.seccomp_enabled ? 'Enabled' : 'Disabled'}
        </span>
      </div>

      {hasSyscalls && (
        <div className="space-y-[var(--space-1)]">
          <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
            Blocked syscalls ({data.blocked_syscalls!.length})
          </span>
          <div
            className="flex flex-wrap gap-[var(--space-1)] max-h-28 overflow-y-auto pr-[var(--space-1)]"
            style={{ scrollbarWidth: 'thin' }}
          >
            {data.blocked_syscalls!.map((sc) => (
              <CapBadge key={sc}>{sc}</CapBadge>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}

// S-08: with no mode stored the gateway runs its default; the reply's
// applied_mode names it, so the screen shows that mode instead of none (and
// no false restart note).
function shownMode(data: SandboxConfigResponse | undefined): 'enforce' | 'permissive' | 'off' | undefined {
  const mode = data?.mode || data?.applied_mode || undefined
  return mode as 'enforce' | 'permissive' | 'off' | undefined
}

// ── ABI v4 Banner ─────────────────────────────────────────────────────────────

function Abi4Banner({
  abiVersion,
  issueRef,
  onDismiss,
}: {
  abiVersion: number
  issueRef: string
  onDismiss: () => void
}) {
  return (
    <div
      role="alert"
      className="flex flex-col sm:flex-row sm:items-start gap-[var(--space-2)] rounded-lg border border-[var(--color-warning)]/40 bg-[var(--color-warning)]/10 px-[var(--space-2-5)] py-[var(--space-2)]"
    >
      <Warning size={14} className="mt-[var(--space-0-5)] shrink-0 text-[var(--color-warning)]" weight="fill" />
      <p className="flex-1 text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)] leading-relaxed">
        Your Linux kernel uses Landlock v{abiVersion}, which is not yet supported (issue {issueRef}).
        Enforce mode will exit with code 78 at boot. Use &lsquo;permissive&rsquo; or &lsquo;off&rsquo; until Landlock support is upgraded.
      </p>
      <Button
        variant="link"
        type="button"
        onClick={onDismiss}
        className="h-auto w-auto shrink-0 p-0 text-[length:var(--type-caption-size)] text-[var(--color-warning)] underline hover:text-[var(--color-warning)]/80"
      >
        Dismiss for session
      </Button>
    </div>
  )
}

// ── Main component ────────────────────────────────────────────────────────────

// F60: the Sandbox choices use the catalogued RadioGroup, as Protection's
// defense level does (PromptGuardSection.tsx): one shared radio control in
// Settings. Each option is a whole card that is the radio itself, so the card
// is the clickable label (U4-C4) and the kit Button base gives it a 44 px
// coarse-pointer box (FR-070). The group has one Tab stop and arrow keys.

/** One Sandbox option card: the glyph, the option name and its description. */
function SandboxOption({ checked, label, desc }: { checked: boolean; label: string; desc: string }) {
  return (
    <>
      <span
        aria-hidden="true"
        className={cn(
          'mt-[var(--space-0-5)] inline-block h-3.5 w-3.5 shrink-0 rounded-full border-2 transition-colors motion-reduce:transition-none',
          checked ? 'border-[var(--color-accent)] bg-[var(--color-accent)]' : 'border-[var(--color-border)]',
        )}
      />
      <span className="block min-w-0 flex-1">
        <span className="block text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">{label}</span>
        <span className="block text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)] leading-snug text-[var(--color-muted)]">{desc}</span>
      </span>
    </>
  )
}

// ── Saved values the gateway does not use yet ─────────────────────────────────
//
// GET /security/sandbox-config answers the running configuration. A value that
// is stored but not in use is named by GET /config/pending-restart, whose
// persisted_value is read from config.json (C-6). This table maps each value
// of this section between the two.

interface StoredValue { // not-wire-format: screen-side map from a pending-restart key to this section's value
  key: string
  label: string
  pick: (d: Partial<SandboxConfigResponse>) => unknown
  /** Writes a saved value into a configuration copy. */
  put: (d: SandboxConfigResponse, v: unknown) => SandboxConfigResponse
  /** False for a listed value this section cannot show as the saved one. */
  usable: (v: unknown, read: SandboxConfigResponse, entry: PendingRestartEntry) => boolean
}

const isList = (v: unknown) => v === null || (Array.isArray(v) && v.every((e) => typeof e === 'string'))
/** config.json drops an empty list, so the pending list names it as null. */
const emptyAsNull = (v: unknown) => (Array.isArray(v) && v.length === 0 ? null : v)

const STORED_VALUES: StoredValue[] = [
  {
    key: 'sandbox.mode',
    label: 'Sandbox mode',
    pick: (d) => d.mode,
    put: (d, v) => ({ ...d, mode: v } as SandboxConfigResponse),
    // The list names the mode a restart would run, which the --sandbox start
    // option can set. It is the saved mode only while the read still shows
    // the running one.
    usable: (v, read, entry) => (v === 'enforce' || v === 'permissive' || v === 'off') && entry.applied_value === read.mode,
  },
  {
    key: 'sandbox.filesystem_model',
    label: 'Filesystem model',
    pick: (d) => d.filesystem_model,
    put: (d, v) => ({ ...d, filesystem_model: v } as SandboxConfigResponse),
    usable: (v) => v === 'confined' || v === 'open',
  },
  ...WORKSPACE_LIMIT_KEYS.map((k): StoredValue => ({
    key: `sandbox.${k}`,
    label: 'Shell workspace limit',
    pick: (d) => (d as Record<string, unknown>)[k],
    put: (d, v) => ({ ...d, [k]: v } as SandboxConfigResponse),
    usable: (v, read) => typeof v === 'boolean' && readWorkspaceLimit(read)?.key === k,
  })),
  {
    key: 'sandbox.allowed_paths',
    label: 'Allowed folders',
    pick: (d) => d.allowed_paths,
    put: (d, v) => ({ ...d, allowed_paths: v ?? [] } as SandboxConfigResponse),
    usable: isList,
  },
  {
    key: 'sandbox.ssrf.allow_internal',
    label: 'Internal network addresses',
    pick: (d) => d.ssrf?.allow_internal,
    put: (d, v) => ({ ...d, ssrf: { ...d.ssrf, allow_internal: v ?? [] } } as SandboxConfigResponse),
    usable: isList,
  },
]

/** The saved configuration: the read, with each listed value that differs from it. */
function savedConfigOf(read: SandboxConfigResponse, waiting: PendingRestartEntry[]): SandboxConfigResponse {
  let saved = read
  for (const value of STORED_VALUES) {
    const entry = waiting.find((e) => e.key === value.key)
    if (!entry || !value.usable(entry.persisted_value, read, entry)) continue
    if (sameValue(emptyAsNull(value.pick(read)), emptyAsNull(entry.persisted_value))) continue
    saved = value.put(saved, entry.persisted_value)
  }
  return saved
}

/**
 * The pending list with the values a Save is known to have stored, until the
 * next read of the list confirms them: a listed key takes the stored value, a
 * value the running configuration does not hold is added.
 */
function withStored(
  waiting: PendingRestartEntry[] | undefined,
  running: SandboxConfigResponse | undefined,
  stored: Partial<SandboxConfigResponse>,
): PendingRestartEntry[] | undefined {
  let next = waiting
  for (const { key, pick } of STORED_VALUES) {
    const value = pick(stored)
    if (value === undefined) continue
    if (next?.some((e) => e.key === key)) {
      next = next.map((e) => (e.key === key ? { ...e, persisted_value: value } : e))
    } else if (running && !sameValue(emptyAsNull(pick(running)), emptyAsNull(value))) {
      next = [...(next ?? []), { key, persisted_value: value, applied_value: pick(running), reason: 'apply_failed' }]
    }
  }
  return next
}

/** Card layout on top of the kit RadioGroupItem look: glyph left, text wraps. */
const SANDBOX_OPTION_LAYOUT = 'items-start gap-[var(--space-2)] whitespace-normal p-[var(--space-2)]'

export function SandboxSection(): React.ReactElement {
  const queryClient = useQueryClient()

  // Settings redesign #1519 (FR-010, FR-019, FR-025 to FR-027): every value
  // here is a draft on the section's Save bar. Save sends the changed values
  // in ONE PUT /security/sandbox-config after ONE password prompt that lists
  // each changed setting by name. Nothing is sent while the person edits.

  // ── Status query ───────────────────────────────────────────────────────────
  const [statusExpanded, setStatusExpanded] = useState(false)
  const {
    data: statusData,
    isLoading: statusLoading,
    isError: statusIsError,
    error: statusError,
    refetch: statusRefetch,
    isFetching: statusFetching,
  } = useQuery({
    queryKey: ['sandbox-status'],
    queryFn: fetchSandboxStatus,
  })

  // ── Config query ──────────────────────────────────────────────────────────
  const {
    data: runningConfig,
    dataUpdatedAt: configReadAt,
    isLoading: configLoading,
    isError: configIsError,
    error: configError,
    refetch: configRefetch,
  } = useQuery({
    queryKey: ['sandbox-config'],
    queryFn: fetchSandboxConfig,
  })
  // FR-012, FR-020: what the form shows as saved is the stored value, also
  // while the gateway still runs the old one.
  const pendingRestart = usePendingRestart()
  const waiting = pendingRestart.entries
  // A value that left the list is no longer waiting (a later save, a reload or
  // a restart): the running configuration held here is older than that. Read
  // it again; until the answer is here the stored value stays the saved one.
  const listed = waiting.filter((e) => STORED_VALUES.some(({ key }) => key === e.key))
  const [held, setHeld] = useState({ listed, left: [] as PendingRestartEntry[], readAt: configReadAt })
  if (!sameValue(listed, held.listed) || (held.left.length > 0 && configReadAt !== held.readAt)) {
    const before = configReadAt === held.readAt ? [...held.listed, ...held.left] : held.listed
    setHeld({ listed, left: before.filter((e) => !listed.some(({ key }) => key === e.key)), readAt: configReadAt })
  }
  useEffect(() => {
    if (held.left.length > 0) void queryClient.invalidateQueries({ queryKey: ['sandbox-config'] })
  }, [held.left, queryClient])
  // Stored values go into the list and into what is held of it: two updates,
  // one after the other. The next read can drop a value before the list is
  // rendered with it; without the second update the value from before the Save
  // would then count as the saved one.
  const noteStored = (running: SandboxConfigResponse | undefined, stored: Partial<SandboxConfigResponse>) => {
    queryClient.setQueryData<PendingRestartEntry[]>(PENDING_RESTART_QUERY_KEY, (list) => withStored(list, running, stored))
    setHeld((h) => ({
      ...h,
      listed: withStored(h.listed, running, stored) ?? h.listed,
      left: withStored(h.left, undefined, stored) ?? h.left,
    }))
  }
  // How often the list was read or updated, and that number when a mode was
  // last saved here: a higher one means the list is newer than that Save.
  const readListCount = () => queryClient.getQueryState(PENDING_RESTART_QUERY_KEY)?.dataUpdateCount ?? 0
  const listReads = useSyncExternalStore(
    useCallback((changed: () => void) => queryClient.getQueryCache().subscribe(changed), [queryClient]),
    readListCount,
  )
  const [modeSavedAtRead, setModeSavedAtRead] = useState(-1)
  // True when that Save's answer does not say that the mode needs a restart:
  // it asked for none, or it spoke for the mode and other values together.
  const [modeRestartUnsaid, setModeRestartUnsaid] = useState(false)
  const configData = useMemo(
    () => runningConfig && savedConfigOf(runningConfig, [...waiting, ...held.left]),
    [runningConfig, waiting, held.left],
  )
  const pathsWaiting = waiting.some((e) => e.key === 'sandbox.allowed_paths')

  const configReadFailed = useRef(false)
  configReadFailed.current = configIsError

  // ── Mode state ─────────────────────────────────────────────────────────────
  const [currentMode, setCurrentMode] = useState<'enforce' | 'permissive' | 'off' | undefined>()
  // ADR-062 filesystem model. Separate from `mode`: mode decides whether the
  // kernel enforces at all, the model decides WHAT it enforces for reads and
  // execution. Both are restart-gated, and neither changes what may be written.
  const [currentFsModel, setCurrentFsModel] = useState<'confined' | 'open' | undefined>()
  // Workspace file limit — see readWorkspaceLimit above. Held as
  // `boolean | undefined` on purpose: undefined is not "off", it is "this
  // gateway never told us", and the two render very differently.
  const [currentWorkspaceLimit, setCurrentWorkspaceLimit] = useState<boolean | undefined>()
  const savedMode = shownMode(configData)
  const savedFsModel = configData?.filesystem_model as 'confined' | 'open' | undefined
  const serverWorkspaceLimit = readWorkspaceLimit(configData)
  const savedWorkspaceLimit = serverWorkspaceLimit?.value
  const workspaceLimitSupported = serverWorkspaceLimit !== undefined
  const workspaceLimitEnvLocked = serverWorkspaceLimit?.envOverride === true
  const limitLockId = useId()
  const savedPaths = configData?.allowed_paths ?? EMPTY_LIST
  const savedSsrf = configData?.ssrf?.allow_internal ?? EMPTY_LIST

  const restartPending = !!(
    configData &&
    configData.applied_mode !== undefined &&
    configData.applied_mode !== '' &&
    shownMode(configData) !== configData.applied_mode
  )
  // CA ruling 2026-11-30 (Q-FLAG1, option C): the saved mode differs from
  // the running one, but the server's pending-restart list (read without
  // error) does not list it, so a restart would not apply it: the --sandbox
  // start option or OMNIPUS_SANDBOX_MODE outranks the saved mode. The note
  // then says so instead of asking for a restart. Right after a Save the list
  // is still the old one, so the note waits for the next read of it.
  const listRead = !pendingRestart.isLoading && !pendingRestart.isError && listReads > modeSavedAtRead
  const modeListed = [...pendingRestart.entries, ...held.left].some((entry) => entry.key === 'sandbox.mode')
  const modeOutranked = restartPending && listRead && !modeListed
  // Then only a newer list that names the mode asks for a restart: until it is
  // read the note says which modes differ and asks for nothing.
  const modeAsksRestart = !modeOutranked && (!modeRestartUnsaid || (listRead && modeListed))

  // ── ABI v4 banner state ────────────────────────────────────────────────────
  const [bannerDismissed, setBannerDismissed] = useState(() => {
    if (typeof sessionStorage === 'undefined') return false
    return sessionStorage.getItem(ABI4_BANNER_SESSION_KEY) === 'dismissed'
  })

  function handleBannerDismiss() {
    sessionStorage.setItem(ABI4_BANNER_SESSION_KEY, 'dismissed')
    localStorage.setItem(ABI4_BANNER_SESSION_KEY, new Date().toISOString())
    setBannerDismissed(true)
  }

  const showAbi4Banner =
    !bannerDismissed &&
    typeof statusData?.abi_version === 'number' &&
    statusData.abi_version >= 4 &&
    typeof (statusData as SandboxStatus & { issue_ref?: string }).issue_ref === 'string'

  // ── Paths/SSRF editor state ───────────────────────────────────────────────
  const [pathList, setPathList] = useState<string[]>([])
  const [newPath, setNewPath] = useState('')
  const [pathAddError, setPathAddError] = useState<string | null>(null)
  const [pathRowErrors, setPathRowErrors] = useState<Record<number, string>>({})
  const [pathRestartedRows, setPathRestartedRows] = useState<Set<number>>(new Set())

  const [ssrfList, setSsrfList] = useState<string[]>([])
  const [ssrfActivePreset, setSsrfActivePreset] = useState<number | null>(null)
  const [ssrfAdvancedOpen, setSsrfAdvancedOpen] = useState(false)
  const [ssrfAdvancedErrors, setSsrfAdvancedErrors] = useState<Record<number, string>>({})
  const [newSsrfEntry, setNewSsrfEntry] = useState('')
  const [ssrfAddError, setSsrfAddError] = useState<string | null>(null)
  // A refusal of the whole write that names no single row.
  const [saveError, setSaveError] = useState<string | null>(null)
  // U10-F6: true once the person cleared the add box or removed an entry
  // after a refused Save; the Save's refusal line then no longer applies.
  const [refusalCorrected, setRefusalCorrected] = useState(false)
  const lastSaveRefusedRef = useRef(false)
  const markRefusalCorrected = () => { if (lastSaveRefusedRef.current) setRefusalCorrected(true) }

  // ── Modal state ───────────────────────────────────────────────────────────
  // Both confirms run when the value is picked (wireframe: "asks you to
  // confirm first"); Confirm makes it a draft, Cancel leaves the draft as it was.
  const [showWildcardModal, setShowWildcardModal] = useState(false)
  const [showEnforceModal, setShowEnforceModal] = useState(false)
  const pendingDraftRef = useRef<(() => void) | null>(null)

  // ── Sync drafts from the saved configuration ──────────────────────────────
  const syncFromServer = useCallback((data: SandboxConfigResponse) => {
    setPathList(data.allowed_paths ?? [])
    const allowInternal = data.ssrf?.allow_internal ?? []
    setSsrfList(allowInternal)
    const matchedPreset = SSRF_PRESETS.findIndex((p) => listsMatch(allowInternal, p.list))
    if (matchedPreset >= 0) {
      setSsrfActivePreset(matchedPreset)
      setSsrfAdvancedOpen(false)
    } else {
      setSsrfActivePreset(null)
      setSsrfAdvancedOpen(true)
    }
    setCurrentMode(shownMode(data))
    setCurrentFsModel(data.filesystem_model as 'confined' | 'open' | undefined)
    setCurrentWorkspaceLimit(readWorkspaceLimit(data)?.value)
  }, [])

  // What the last Save sent (set by the part's write below).
  const sentRef = useRef<SandboxUpdateBody | null>(null)
  // The same once that Save is known to be stored. Until then, and after any
  // other outcome, what was sent stays a draft (FR-012, FR-020).
  const storedSentRef = useRef<SandboxUpdateBody | null>(null)
  // The page's drafts as of the last render, read when the saved
  // configuration changes (FR-010, FR-011, F03).
  const draftsRef = useRef<{
    mode?: { changed: boolean; value: string | undefined }
    fs?: { changed: boolean; value: string | undefined }
    ws?: { changed: boolean; value: boolean | undefined }
    paths?: { changed: boolean; value: string[] }
    ssrf?: { changed: boolean; value: string[] }
    // The two add inputs, read by a Save's late refusal (FR-015a).
    pathInput?: string
    ssrfInput?: string
  }>({})
  useEffect(() => {
    if (!configData) return
    const incoming = configData
    // A new saved configuration replaces a field only when the field holds
    // no newer draft: a draft typed after the Save went out (not sent, or
    // different from what was sent) stays a draft (FR-010, FR-011, F03).
    const sent = storedSentRef.current ?? {}
    const d = draftsRef.current
    const newer = <T,>(draft: { changed: boolean; value: T } | undefined, sentValue: T | undefined, same: (a: T, b: T) => boolean) =>
      !!draft && draft.changed && (sentValue === undefined || !same(draft.value, sentValue))
    const eq = <T,>(a: T, b: T) => a === b
    const eqList = (a: string[], b: string[]) => sameList(a, b)
    let merged: SandboxConfigResponse = incoming
    if (newer(d.mode, sent.mode, eq)) merged = { ...merged, mode: d.mode!.value } as SandboxConfigResponse
    if (newer(d.fs, sent.filesystem_model, eq)) merged = { ...merged, filesystem_model: d.fs!.value } as SandboxConfigResponse
    const wsKey = readWorkspaceLimit(incoming)?.key
    if (wsKey && newer(d.ws, sent[wsKey], eq)) merged = { ...merged, [wsKey]: d.ws!.value } as SandboxConfigResponse
    if (newer(d.paths, sent.allowed_paths, eqList)) merged = { ...merged, allowed_paths: d.paths!.value }
    if (newer(d.ssrf, sent.ssrf?.allow_internal, eqList)) {
      merged = { ...merged, ssrf: { ...merged.ssrf, allow_internal: d.ssrf!.value } } as SandboxConfigResponse
    }
    syncFromServer(merged)
    if (!pathsWaiting) setPathRestartedRows(new Set())
  }, [configData, pathsWaiting, syncFromServer])

  // ── Drafts ────────────────────────────────────────────────────────────────
  const modeChanged = currentMode !== undefined && currentMode !== savedMode
  const fsChanged = currentFsModel !== undefined && currentFsModel !== savedFsModel
  const wsChanged =
    workspaceLimitSupported && !workspaceLimitEnvLocked && currentWorkspaceLimit !== undefined && currentWorkspaceLimit !== savedWorkspaceLimit
  const pathsChanged = !sameList(pathList, savedPaths)
  const ssrfChanged = !sameList(ssrfList, savedSsrf)
  // Declared after the sync effect on purpose: effects run in order, so the
  // sync reads the drafts measured against the saved configuration they
  // were typed over, not against the incoming one.
  useEffect(() => {
    draftsRef.current = {
      mode: { changed: modeChanged, value: currentMode },
      fs: { changed: fsChanged, value: currentFsModel },
      ws: { changed: wsChanged, value: currentWorkspaceLimit },
      paths: { changed: pathsChanged, value: pathList },
      ssrf: { changed: ssrfChanged, value: ssrfList },
      pathInput: newPath,
      ssrfInput: newSsrfEntry,
    }
  })

  // Visible label, changed?, needs a gateway restart? (FR-025, FR-037)
  const rows: [string, boolean, boolean][] = [
    ['Sandbox mode', modeChanged, true],
    ['Filesystem model', fsChanged, true],
    ['Shell workspace limit', wsChanged, true],
    ['Allowed folders', pathsChanged, true],
    ['Internal network addresses', ssrfChanged, false],
  ]
  const changedLabels = rows.filter(([, changed]) => changed).map(([label]) => label)
  const restartLabels = rows.filter(([, changed, restart]) => changed && restart).map(([label]) => label)

  function buildBody(): SandboxUpdateBody {
    const body: SandboxUpdateBody = {}
    if (modeChanged) body.mode = currentMode
    if (fsChanged) body.filesystem_model = currentFsModel
    // The key is echoed back, never hardcoded — see WORKSPACE_LIMIT_KEYS.
    if (wsChanged && serverWorkspaceLimit) body[serverWorkspaceLimit.key] = currentWorkspaceLimit
    if (pathsChanged) body.allowed_paths = pathList
    if (ssrfChanged) body.ssrf = { allow_internal: ssrfList }
    return body
  }
  // The saved configuration when the Save started: the C-6 check tells
  // "before" from a third value with it.
  const sentBeforeRef = useRef<SandboxConfigResponse | null>(null)

  const part: FormSavePart = {
    id: 'sandbox-config',
    count: changedLabels.length,
    // FR-066: after a failed refresh the form stays, but nothing is sent.
    blocked: () => configReadFailed.current,
    invalidCount: 0,
    restartLabels,
    // S-15 F8: the sandbox reply's requires_restart says whether a saved
    // value still differs from the one running.
    restartFromReply: true,
    // Round U: the label and config key of each restart-gated change, so
    // the shell can match them with the pending list read after the Save.
    restartKeys: () => {
      const sent = sentRef.current
      if (!sent) return []
      return Object.keys(sent)
        .filter((key) => key !== 'ssrf')
        // The workspace limit key is the one the server echoed (buildBody).
        .map((key) => ({ label: SANDBOX_RESTART_LABELS[key] ?? 'Shell workspace limit', key: `sandbox.${key}` }))
    },
    // FR-025: every value of this section is password-marked.
    passwordLabels: changedLabels,
    write: ({ reauthToken }) => {
      const body = buildBody()
      sentRef.current = body
      storedSentRef.current = null
      sentBeforeRef.current = configData ?? null
      setSaveError(null)
      setPathRowErrors({})
      setSsrfAdvancedErrors({})
      return toWriteResponse(() => updateSandboxConfig(body, reauthToken))
    },
    // C-6: PUT /security/sandbox-config lists a stored value that is not in
    // use before it answers, so a read equal to the value before the Save can
    // prove "not saved" (the Save bar asks for the gateway's answer first). A
    // third value is "changed somewhere else" (FR-020).
    check: async (): Promise<PartCheck> => {
      const sent = sentRef.current
      const before = sentBeforeRef.current
      if (!sent || !before) return { kind: 'unknown' }
      const items = STORED_VALUES.flatMap(({ key, label, pick, put }) => {
        const draft = pick(sent as Partial<SandboxConfigResponse>)
        return draft === undefined ? [] : [{ key, label, draft: emptyAsNull(draft), before: emptyAsNull(pick(before)), pick, put }]
      })
      const fresh: { read: SandboxConfigResponse | null } = { read: null }
      const result = await checkFormPart(items, async (key) => {
        const read = fresh.read ?? (fresh.read = await fetchSandboxConfig())
        const item = items.find((i) => i.key === key)
        if (!item) throw new Error(`no saved-state read for ${key}`)
        return emptyAsNull(item.pick(read))
      })
      if (result.kind === 'saved' && fresh.read) queryClient.setQueryData(['sandbox-config'], fresh.read)
      if (result.kind !== 'changed-elsewhere') return result
      // "Changed somewhere else": the saved configuration must be refreshed
      // even when every changed value came from the restart list and no
      // server read ran. One read, as on the normal path; if it fails,
      // nothing is known and the result stays unknown with Retry (C-6).
      let read: SandboxConfigResponse
      try {
        read = fresh.read ?? (await fetchSandboxConfig())
      } catch {
        return { kind: 'unknown' }
      }
      // A listed key's saved value is its persisted_value, not the running
      // read (C-6). What was sent stays a draft on top of it.
      let elsewhere = {} as SandboxConfigResponse
      for (const item of items) {
        if (item.key in result.saved) elsewhere = item.put(elsewhere, result.saved[item.key])
      }
      queryClient.setQueryData(['sandbox-config'], read)
      noteStored(read, elsewhere)
      return result
    },
    onOutcome: (outcome) => {
      // Every Save outcome is current until the person corrects a refusal (U10-F6).
      setRefusalCorrected(false)
      lastSaveRefusedRef.current = outcome.kind === 'not-saved'
      if (outcome.kind === 'saved' || outcome.kind === 'saved-not-in-use') {
        const body = outcome.body as SandboxConfigResponse | undefined
        // The reply leaves out what only a read reports (filesystem model,
        // workspace limit and its lock): that stays as last read. The time of
        // that read stays too, so held.left is kept until the next one.
        if (body && typeof body === 'object' && 'mode' in body) {
          queryClient.setQueryData<SandboxConfigResponse>(['sandbox-config'], (read) => ({ ...read, ...body }), {
            updatedAt: queryClient.getQueryState(['sandbox-config'])?.dataUpdatedAt,
          })
        }
        storedSentRef.current = sentRef.current
        const stored = (sentRef.current ?? {}) as Partial<SandboxConfigResponse>
        // Stored but not in use: the running configuration still differs.
        const running = outcome.kind === 'saved-not-in-use' ? queryClient.getQueryData<SandboxConfigResponse>(['sandbox-config']) : undefined
        noteStored(running, stored)
        if (stored.mode !== undefined) {
          setModeSavedAtRead(readListCount())
          setModeRestartUnsaid(Object.keys(stored).length > 1 || (outcome.kind === 'saved' && body?.requires_restart === false))
        }
        if (sentRef.current?.allowed_paths && (outcome.kind === 'saved-not-in-use' || body?.requires_restart)) {
          setPathRestartedRows(new Set(sentRef.current.allowed_paths.map((_, i) => i)))
        }
        void queryClient.invalidateQueries({ queryKey: ['sandbox-config'] })
        return
      }
      if (outcome.kind !== 'not-saved') return
      // U10-F5 / FR-015a: every refusal below has one owner, under its row,
      // its add input or the whole sandbox configuration, so the Save does
      // not repeat it as a second block-level alert.
      const SHOWN = { recovered: 0, shown: true }
      // FR-015a (release B09): a refusal naming one entry belongs to what
      // this Save sent. A refused entry that was a new draft in this Save
      // leaves the list and goes back into its own add input with the
      // server's message under it, so a later Save does not send it again;
      // every other draft stays. A refused entry that was already saved keeps
      // its row and the message. When the add input holds newer text or the
      // row no longer holds what was sent (4a7d2f269, SFH-03), nothing moves:
      // the message shows under the whole sandbox configuration. The entry is
      // named either by an indexed error (allowed_paths[i]: reason) or, as
      // the program-folder refusal does, by quoting its exact path; a quoted
      // path is matched only when it is exactly one new draft of this Save.
      // A recovered entry whose list is then back to its saved value is no
      // longer an unsaved change, so it is not counted as failed.
      const sent = sentRef.current
      const savedBefore = sentBeforeRef.current
      const drafts = draftsRef.current
      const lists = {
        paths: { sent: sent?.allowed_paths, saved: savedBefore?.allowed_paths ?? [], current: drafts.paths?.value },
        ssrf: { sent: sent?.ssrf?.allow_internal, saved: savedBefore?.ssrf?.allow_internal ?? [], current: drafts.ssrf?.value },
      }
      type ListKey = keyof typeof lists
      let target: { key: ListKey; idx: number; reason: string } | null = null
      const pathRowMatch = /allowed_paths\[(\d+)\]:\s*(.+)/.exec(outcome.message)
      const ssrfRowMatch = /ssrf\.allow_internal\[(\d+)\]:\s*(.+)/.exec(outcome.message)
      if (pathRowMatch) {
        target = { key: 'paths', idx: parseInt(pathRowMatch[1], 10), reason: pathRowMatch[2] }
      } else if (ssrfRowMatch) {
        target = { key: 'ssrf', idx: parseInt(ssrfRowMatch[1], 10), reason: ssrfRowMatch[2] }
      } else {
        const named: { key: ListKey; idx: number }[] = []
        for (const key of ['paths', 'ssrf'] as const) {
          const { sent: sentList, saved } = lists[key]
          sentList?.forEach((entry, idx) => {
            if (!saved.includes(entry) && outcome.message.includes(`"${entry}"`)) named.push({ key, idx })
          })
        }
        if (named.length === 1) target = { ...named[0], reason: outcome.message }
      }
      if (target === null) {
        setSaveError(outcome.message)
        return SHOWN
      }
      const { key, idx, reason } = target
      const { sent: sentList, saved, current } = lists[key]
      const refused = sentList !== undefined && idx < sentList.length && current?.[idx] === sentList[idx] ? sentList[idx] : null
      if (refused === null) {
        setSaveError(outcome.message)
        return SHOWN
      }
      if (saved.includes(refused)) {
        if (key === 'paths') {
          setPathRowErrors({ [idx]: reason })
        } else {
          setSsrfAdvancedOpen(true)
          setSsrfAdvancedErrors({ [idx]: reason })
        }
        return SHOWN
      }
      if (((key === 'paths' ? drafts.pathInput : drafts.ssrfInput) ?? '') !== '') {
        setSaveError(outcome.message)
        return SHOWN
      }
      const remaining = (current ?? []).filter((_, i) => i !== idx)
      if (key === 'paths') {
        setPathList((list) => (list[idx] === refused ? list.filter((_, i) => i !== idx) : list))
        setNewPath(refused)
        setPathAddError(reason)
      } else {
        applySsrf(remaining)
        // The add input lives in the advanced editor.
        setSsrfAdvancedOpen(true)
        setNewSsrfEntry(refused)
        setSsrfAddError(reason)
      }
      return { recovered: sameList(remaining, saved) ? 1 : 0, shown: true }
    },
    discard: () => {
      if (configData) syncFromServer(configData)
      setNewPath('')
      setNewSsrfEntry('')
      setPathAddError(null)
      setSsrfAddError(null)
      setPathRowErrors({})
      setSsrfAdvancedErrors({})
      setSaveError(null)
    },
  }

  // One Save bar for the section with the proxy switch (CR-02, FR-010).
  const { outcome: sandboxOutcome, ownBar } = useSectionSavePart(part)

  // ── Allowed paths handlers ─────────────────────────────────────────────────
  function handleDeletePath(index: number) {
    setPathList((list) => list.filter((_, i) => i !== index))
    setPathRowErrors({})
    // U10-F6: the person removed the entry; its refusal no longer applies.
    setSaveError(null)
    markRefusalCorrected()
  }

  function handleAddPath() {
    const trimmed = newPath.trim()
    if (!trimmed) {
      setPathAddError('Path cannot be empty.')
      return
    }
    setPathAddError(null)
    setPathList((list) => [...list, trimmed])
    setNewPath('')
  }

  // ── SSRF handlers ─────────────────────────────────────────────────────────
  function applySsrf(next: string[]) {
    setSsrfList(next)
    setSsrfAdvancedErrors({})
    const matchedPreset = SSRF_PRESETS.findIndex((p) => listsMatch(next, p.list))
    setSsrfActivePreset(matchedPreset >= 0 ? matchedPreset : null)
  }

  function applySsrfWithWildcardCheck(next: string[]) {
    if (next.some(isWildcardEntry)) {
      pendingDraftRef.current = () => applySsrf(next)
      setShowWildcardModal(true)
      return
    }
    applySsrf(next)
  }

  function handlePresetClick(idx: number) {
    applySsrfWithWildcardCheck([...SSRF_PRESETS[idx].list])
  }

  function handleDeleteSsrfEntry(idx: number) {
    applySsrf(ssrfList.filter((_, i) => i !== idx))
    setSaveError(null)
    markRefusalCorrected()
  }

  function handleAddSsrfEntry() {
    const trimmed = newSsrfEntry.trim()
    if (!trimmed) {
      setSsrfAddError('Entry cannot be empty.')
      return
    }
    if (!isValidSsrfEntry(trimmed)) {
      setSsrfAddError('invalid entry — expected hostname, IP, or CIDR')
      return
    }
    setSsrfAddError(null)
    setNewSsrfEntry('')
    applySsrfWithWildcardCheck([...ssrfList, trimmed])
  }

  // ── Confirm modal handlers ────────────────────────────────────────────────
  function confirmPendingDraft() {
    setShowWildcardModal(false)
    setShowEnforceModal(false)
    pendingDraftRef.current?.()
    pendingDraftRef.current = null
  }

  function cancelPendingDraft() {
    setShowWildcardModal(false)
    setShowEnforceModal(false)
    pendingDraftRef.current = null
  }

  // ── Mode, filesystem model and workspace limit handlers ──────────────────
  function handleFilesystemModelChange(model: 'confined' | 'open') {
    setCurrentFsModel(model)
  }

  function handleWorkspaceLimitChange(next: boolean) {
    // Belt and braces: the radios are not rendered when the gateway does not
    // report the setting, and locked when the environment variable sets it.
    // Guarding here as well means no future refactor can turn
    // this into a draft for a key the server ignores.
    if (!serverWorkspaceLimit || workspaceLimitEnvLocked) return
    setCurrentWorkspaceLimit(next)
  }

  function handleModeChange(mode: 'enforce' | 'permissive' | 'off') {
    // The kit RadioGroup also reports a click on the option already chosen (a
    // native radio did not): that is no change, so it opens no confirm.
    if (mode === (currentMode ?? savedMode)) return

    const abiVersion = statusData?.abi_version
    const issueRef = (statusData as (SandboxStatus & { issue_ref?: string }) | undefined)?.issue_ref
    const isAbi4Incompatible =
      mode === 'enforce' &&
      typeof abiVersion === 'number' &&
      abiVersion >= 4 &&
      typeof issueRef === 'string'

    if (isAbi4Incompatible) {
      pendingDraftRef.current = () => setCurrentMode(mode)
      setShowEnforceModal(true)
      return
    }

    setCurrentMode(mode)
  }

  // ── Status display helpers ────────────────────────────────────────────────

  // S-06 (docs/security.md: only Enforce counts as an active kernel
  // sandbox): a kernel that could sandbox is not the same as a sandbox that
  // is on. With kernel_sandbox_active false the card shows no green state
  // and no isolation claim. A gateway that does not send the field keeps
  // the earlier reading.
  const kernelSandboxOn = !!statusData?.kernel_level && statusData.kernel_sandbox_active !== false

  function resolveDotVariant(): DotVariant {
    if (!statusData) return 'red'
    if (kernelSandboxOn) return 'green'
    if (statusData.kernel_level) return 'amber'
    if (statusData.available) return 'amber'
    return 'red'
  }

  function resolveBackendLabel(): string {
    if (!statusData) return 'Unknown'
    return statusData.kernel_level ? statusData.backend : 'Application fallback'
  }

  function resolveHeaderIcon(): typeof Shield {
    if (kernelSandboxOn) return ShieldCheck
    if (statusData?.available) return ShieldWarning
    return Shield
  }

  function resolveDescription(): string | null {
    if (!statusData) return null
    if (kernelSandboxOn) {
      return "The kernel sandbox is on. It limits which files agents' shell commands and environment setup can use."
    }
    if (statusData.kernel_level) {
      if (statusData.mode === 'permissive') {
        return 'The sandbox is in permissive mode: it records what it would block and blocks nothing, so child processes are not isolated. Only Enforce isolates them.'
      }
      return `The sandbox is off, so the operating system does not restrict child processes. ${sandboxOffReason(statusData.disabled_by)}`
    }
    return 'Kernel-level sandboxing is unavailable on this platform. Falling back to cooperative environment-variable enforcement — uncooperative binaries are NOT contained.'
  }

  const dotVariant = resolveDotVariant()
  const backendLabel = resolveBackendLabel()
  const HeaderIcon = resolveHeaderIcon()
  const description = resolveDescription()
  const backendColor = kernelSandboxOn ? 'var(--color-accent)' : 'var(--color-muted)'

  const hasCapabilities = !!(
    statusData &&
    (statusData.abi_version != null ||
      (statusData.landlock_features && statusData.landlock_features.length > 0) ||
      (statusData.blocked_syscalls && statusData.blocked_syscalls.length > 0) ||
      statusData.seccomp_enabled)
  )

  
/**
 * The two ADR-062 filesystem models, described by CONSEQUENCE rather than by
 * mechanism — an operator choosing between them cares what an agent can reach,
 * not how the profile is rendered.
 */
const FILESYSTEM_MODELS: { value: 'confined' | 'open'; label: string; desc: string }[] = [
  {
    value: 'confined',
    label: 'Confined',
    desc: 'Agents can only read and run things in places you have listed. Safest, and the most likely to break a tool that needs a file you did not anticipate.',
  },
  {
    value: 'open',
    label: 'Open',
    desc: 'Agents can read and run anything on this machine except Omnipus\u2019s own secrets. Tools work without a list to maintain; anything readable by you is readable by them.',
  },
]

/**
 * The three kernel-sandbox modes, described by CONSEQUENCE and each one
 * explicit about the boundary it does NOT cover.
 *
 * The previous copy named only the mechanism ("Landlock + seccomp denies
 * violating syscalls"), which is how this switch came to be read as the single
 * master control over what an agent may touch: operators turned it off, stayed
 * blocked by the shell workspace limit below, and had nothing on the page to
 * explain the contradiction (UAT defect 002, ADR-068 §6).
 */
const SANDBOX_MODES: Array<{ value: 'enforce' | 'permissive' | 'off'; label: string; desc: string }> = [
    {
      value: 'enforce',
      label: 'Enforce',
      desc: 'The operating system itself stops a program that reaches outside what you have allowed \u2014 even a program that ignores Omnipus\u2019s own rules. Uses Linux kernel Landlock and seccomp.',
    },
    {
      value: 'permissive',
      label: 'Permissive',
      desc: 'The same policy is worked out and every violation is written to the audit log, but nothing is blocked. Useful for seeing what enforcing would break before you commit to it.',
    },
    {
      value: 'off',
      label: 'Off',
      desc: 'No operating-system protection: a program an agent starts can reach whatever your own account can reach. Development only \u2014 the production warning banner will fire. It does not switch off the shell workspace limit below or the shell command rules in your configuration file; those are separate rules.',
    },
  ]

/**
 * The two postures of the shell workspace limit (ADR-068 §6), deliberately
 * described without the sandbox's vocabulary. The entire point of the control
 * is that an operator can tell it apart from the kernel switch above it.
 */
const WORKSPACE_LIMIT_OPTIONS: Array<{ value: 'on' | 'off'; label: string; desc: string }> = [
  {
    value: 'on',
    label: 'Confined to the working folder',
    desc: 'A shell command naming a file outside the agent\u2019s working folder is refused before it runs. Folders you have mounted into the workspace count as inside.',
  },
  {
    value: 'off',
    label: 'Any path on this machine',
    desc: 'Shell commands may name files anywhere your own account can reach. The shell command rules in your configuration file and the process sandbox above still apply \u2014 this setting lifts neither.',
  },
]

  const effectiveMode = currentMode ?? savedMode

  function renderStatusBody(): React.ReactNode {
    if (statusLoading) return <SandboxSkeleton />

    if (statusIsError) {
      const errorDetail = statusError instanceof Error ? statusError.message : undefined
      return (
        <Card className="p-[var(--space-3)] flex items-start gap-[var(--space-2)]">
          <XCircle size={14} style={{ color: 'var(--color-error)' }} className="mt-[var(--space-0-5)] shrink-0" />
          <div className="flex-1 min-w-0">
            <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-error)]">Failed to load sandbox status</p>
            {errorDetail && (
              <p className="mt-[var(--space-0-5)] text-[length:var(--type-utility-xs-size)] font-mono text-[var(--color-muted)] break-words">
                {errorDetail}
              </p>
            )}
          </div>
          <Button
            size="sm"
            variant="outline"
            className="h-7 px-[var(--space-2)] text-[length:var(--type-utility-xs-size)] shrink-0"
            onClick={() => { void statusRefetch() }}
            disabled={statusFetching}
          >
            Retry
          </Button>
        </Card>
      )
    }

    if (!statusData) return null

    return (
      <Card className="p-[var(--space-3)]">
        <div className="flex items-center gap-[var(--space-2)] mb-[var(--space-2-5)]">
          <StatusDot variant={dotVariant} />
          <HeaderIcon
            size={14}
            style={{ color: kernelSandboxOn ? 'var(--color-accent)' : 'var(--color-muted)' }}
            weight="duotone"
          />
          <span className="text-[length:var(--type-body-compact-size)] font-semibold font-mono" style={{ color: backendColor }}>
            {backendLabel}
          </span>
        </div>

        {description && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-relaxed"><OptionText text={description} /></p>
        )}

        {statusData.notes && statusData.notes.length > 0 && (
          <div className="mt-[var(--space-2)] rounded-md border border-[var(--color-warning)]/30 bg-[var(--color-warning)]/5 p-[var(--space-2)] space-y-[var(--space-1)]">
            {statusData.notes.map((note, i) => (
              <p key={i} className="text-[length:var(--type-caption-size)] text-[var(--color-warning)] leading-relaxed">
                <span className="font-semibold">Note:</span> <OptionText text={note} />
              </p>
            ))}
          </div>
        )}

        {hasCapabilities && (
          <>
            <Button
              variant="ghost"
              type="button"
              onClick={() => setStatusExpanded((e) => !e)}
              className="mt-[var(--space-2-5)] h-auto w-auto gap-[var(--space-1)] p-0 text-[length:var(--type-caption-size)] text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)]"
              aria-expanded={statusExpanded}
            >
              {statusExpanded ? <CaretUp size={10} /> : <CaretDown size={10} />}
              {statusExpanded ? 'Hide capabilities' : 'Show capabilities'}
            </Button>
            {statusExpanded && <CapabilitiesPanel data={statusData} />}
          </>
        )}
      </Card>
    )
  }

  // FR-065: the section's loading frame until both of its reads answer.
  if (statusLoading || configLoading) return <SectionLoading label="Sandbox & network" />

  return (
    <section className="space-y-[var(--space-2-5)]">
      <div className="flex items-center justify-between">
        <h3 className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)] flex items-center gap-[var(--space-1)]">
          <Cpu size={14} className="text-[var(--color-muted)]" />
          Process Sandbox
        </h3>
        <div className="flex items-center gap-[var(--space-2)]">
          <Button
            size="sm"
            variant="outline"
            className="h-7 px-[var(--space-2)] gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)]"
            aria-label="Refresh sandbox status"
            onClick={() => { void statusRefetch() }}
            disabled={statusFetching}
          >
            <ArrowsClockwise size={11} className={statusFetching ? 'animate-spin' : undefined} />
          </Button>
        </div>
      </div>

      {/* ABI v4 compatibility banner */}
      {showAbi4Banner && (
        <Abi4Banner
          abiVersion={statusData!.abi_version!}
          issueRef={(statusData as SandboxStatus & { issue_ref?: string }).issue_ref!}
          onDismiss={handleBannerDismiss}
        />
      )}

      {/* Status display */}
      {renderStatusBody()}

      {/* FR-066: the settings need only the sandbox-config read; a failed
          status read shows its own error above and blocks nothing here. */}
      {configIsError && (
        <Callout variant="error" data-testid="sandbox-config-error">
          <CalloutTitle>The sandbox settings could not be loaded</CalloutTitle>
          <CalloutDescription>
            {errorCause(configError, 'The gateway did not answer.')}{' '}
            {configData ? `${CHANGES_KEPT_ACTION} Nothing here can be saved until it loads.` : 'Check that the gateway is running, then retry.'}
          </CalloutDescription>
          <Button variant="outline" size="sm" onClick={() => void configRefetch()}>
            Retry
          </Button>
        </Callout>
      )}

      {(configData || !configIsError) && (
        <Card className="p-[var(--space-3)] space-y-[var(--space-3)]">
          {/* ── Mode radio — top of config section ── */}
          <div className="space-y-[var(--space-2)]" {...settingsRow('Sandbox mode')}>
            <p className="flex flex-wrap items-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)]">
              Sandbox mode
              <RestartBadge />
              <PasswordBadge />
            </p>
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-snug">
              Whether the operating system polices the programs an agent starts. It does not decide
              which files a shell command may name &mdash; that is the shell workspace limit further
              down, which has its own separate setting.
            </p>

            {/* Restart pending notice */}
            {restartPending && (
              <div
                className="flex items-start gap-[var(--space-2)] rounded-md border p-[var(--space-2)]"
                style={{
                  borderColor: 'color-mix(in srgb, var(--color-warning) 35%, transparent)',
                  backgroundColor: 'color-mix(in srgb, var(--color-warning) 8%, transparent)',
                }}
                role="status"
              >
                <Warning size={14} weight="fill" style={{ color: 'var(--color-warning)' }} className="mt-[var(--space-0-5)] shrink-0" />
                <p className="text-[length:var(--type-utility-xs-size)] leading-relaxed text-[var(--color-secondary)]">
                  {modeOutranked ? (
                    <>
                      Saved mode is{' '}
                      <code className="font-mono">{shownMode(configData)}</code> but the gateway is
                      currently running with{' '}
                      <code className="font-mono">{configData?.applied_mode || 'none'}</code>.{' '}
                      The gateway was started with a mode that outranks the saved one (the{' '}
                      <span className="whitespace-nowrap">--sandbox</span> start option or the OMNIPUS_SANDBOX_MODE variable). The saved mode applies at the next start
                      without them.
                    </>
                  ) : (
                    <>
                      {modeAsksRestart && (
                        <>
                          <span className="font-semibold" style={{ color: 'var(--color-warning)' }}>
                            Restart required.
                          </span>{' '}
                        </>
                      )}
                      Saved mode is{' '}
                      <code className="font-mono">{shownMode(configData)}</code> but the gateway is
                      currently running with{' '}
                      <code className="font-mono">{configData?.applied_mode || 'none'}</code>.
                      {modeAsksRestart && ' Restart the gateway for the change to take effect.'}
                    </>
                  )}
                </p>
              </div>
            )}

            <RadioGroup
              orientation="vertical"
              aria-label="Sandbox mode"
              value={effectiveMode ?? ''}
              onValueChange={(v) => handleModeChange(v as 'enforce' | 'permissive' | 'off')}
            >
              {SANDBOX_MODES.map((m) => (
                <RadioGroupItem
                  key={m.value}
                  value={m.value}
                  aria-label={`Sandbox mode: ${m.label}`}
                  className={SANDBOX_OPTION_LAYOUT}
                >
                  <SandboxOption checked={effectiveMode === m.value} label={m.label} desc={m.desc} />
                </RadioGroupItem>
              ))}
            </RadioGroup>

            {/* ── ADR-062 filesystem model ──
                Separate control from mode because they answer different
                questions: mode is WHETHER the kernel enforces, the model is
                WHAT it enforces for reads and execution. Surfaced because the
                two postures are indistinguishable from behaviour — an operator
                cannot tell whether a read succeeded because the model is open
                or because that path happened to be enumerated. Before this the
                only way to change it was to hand-edit config.json. */}
            <fieldset className="space-y-[var(--space-2)] mt-[var(--space-3)] border-t border-[var(--color-border)] pt-[var(--space-3)]" {...settingsRow('Filesystem model')}>
              <legend className="sr-only">Filesystem model</legend>
              <p className="flex flex-wrap items-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)]">
                Filesystem model
                <RestartBadge />
                <PasswordBadge />
              </p>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-snug">
                What an agent may READ and RUN. Neither option changes what it may WRITE —
                writes stay inside the workspace and any folders you have mounted.
              </p>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-snug">
                Helpers that run on Claude Code, Codex or OpenCode are not restricted by this
                sandbox. They can read and change any file your account can. Only Codex has a
                sandbox of its own that limits what it can change; on Linux with this sandbox set
                to Enforce, it runs without it.
              </p>
              <RadioGroup
                orientation="vertical"
                aria-label="Filesystem model"
                value={currentFsModel ?? ''}
                onValueChange={(v) => handleFilesystemModelChange(v as 'confined' | 'open')}
              >
                {FILESYSTEM_MODELS.map((m) => (
                  <RadioGroupItem
                    key={m.value}
                    value={m.value}
                    aria-label={`Filesystem model: ${m.label}`}
                    data-testid={`sandbox-fs-model-${m.value}`}
                    className={SANDBOX_OPTION_LAYOUT}
                  >
                    <SandboxOption checked={currentFsModel === m.value} label={m.label} desc={m.desc} />
                  </RadioGroupItem>
                ))}
              </RadioGroup>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                Takes effect after a restart — the kernel profile is built once at startup.
              </p>
            </fieldset>
          </div>

          {/* ── Shell workspace limit (ADR-068 §6) ──
              Its own block, not another fieldset inside the sandbox-mode
              group, because the defect being fixed is precisely that operators
              could not tell the two boundaries apart. It gets a rule above it,
              its own heading, and copy that names the difference in the first
              sentence.

              When the gateway does not report restrict_to_workspace the block
              renders an explanation instead of radios. Rendering a disabled
              pair of radios was rejected: with nothing to check they would
              have had to show an invented default, and a control showing a
              value the server never sent is exactly the lie this section is
              here to stop telling. */}
          <div
            className="space-y-[var(--space-2)] border-t border-[var(--color-border)] pt-[var(--space-3)]"
            data-testid="workspace-limit-section"
            {...settingsRow('Shell workspace limit')}
          >
            <p className="flex flex-wrap items-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)]">
              Shell workspace limit
              <RestartBadge />
              <PasswordBadge />
            </p>
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] leading-snug">
              A different boundary from the sandbox above, with its own setting. The sandbox is an
              operating-system protection wrapped around the programs an agent starts. This is a
              check Omnipus makes on the command text itself, before anything starts: it decides
              whether a shell command may name a file outside the agent&rsquo;s working folder.
              Turning the sandbox off does not turn this off.
            </p>

            {!workspaceLimitSupported ? (
              <div
                className="flex items-start gap-[var(--space-2)] rounded-md border border-[var(--color-border)] bg-[var(--color-surface-2)] p-[var(--space-2)]"
                role="status"
                data-testid="workspace-limit-unavailable"
              >
                <Warning
                  size={14}
                  weight="fill"
                  style={{ color: 'var(--color-muted)' }}
                  className="mt-[var(--space-0-5)] shrink-0"
                />
                <p className="text-[length:var(--type-utility-xs-size)] leading-relaxed text-[var(--color-secondary)]">
                  <span className="font-semibold">Cannot be changed from here.</span> This gateway
                  does not report the workspace limit, so Omnipus cannot show you whether it is on
                  or off, and a setting here would have no effect. On this version it is set only by
                  the{' '}
                  <code className="font-mono break-all">{WORKSPACE_LIMIT_ENV_VAR}</code>{' '}
                  environment variable, which is read once when the gateway starts. Upgrade the
                  gateway to manage it here.
                </p>
              </div>
            ) : (
              <fieldset className="space-y-[var(--space-2)]">
                <legend className="sr-only">Shell workspace limit</legend>
                <RadioGroup
                  orientation="vertical"
                  aria-label="Shell workspace limit"
                  aria-describedby={workspaceLimitEnvLocked ? limitLockId : undefined}
                  disabled={workspaceLimitEnvLocked}
                  value={currentWorkspaceLimit === undefined ? '' : currentWorkspaceLimit ? 'on' : 'off'}
                  onValueChange={(v) => handleWorkspaceLimitChange(v === 'on')}
                >
                  {WORKSPACE_LIMIT_OPTIONS.map((o) => (
                    <RadioGroupItem
                      key={o.value}
                      value={o.value}
                      aria-label={`Shell workspace limit: ${o.label}`}
                      data-testid={`sandbox-workspace-limit-${o.value}`}
                      className={SANDBOX_OPTION_LAYOUT}
                    >
                      <SandboxOption checked={currentWorkspaceLimit === (o.value === 'on')} label={o.label} desc={o.desc} />
                    </RadioGroupItem>
                  ))}
                </RadioGroup>
                {workspaceLimitEnvLocked && (
                  <p id={limitLockId} className="wrap-anywhere text-[length:var(--type-utility-xs-size)] leading-snug text-[var(--color-muted)]">
                    {setByEnvironmentText(WORKSPACE_LIMIT_ENV_VAR)}
                  </p>
                )}
              </fieldset>
            )}
          </div>

          {/* ── Paths / SSRF editor ── */}
          <div className="space-y-[var(--space-3)] border-t border-[var(--color-border)] pt-[var(--space-3)]">
            <p className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)]">Sandbox configuration</p>

            <>
              <AllowedPathsEditor
                paths={pathList}
                rowErrors={pathRowErrors}
                restartedRows={pathRestartedRows}
                onDelete={handleDeletePath}
                newPath={newPath}
                onNewPathChange={(v) => { setNewPath(v); setPathAddError(null); setSaveError(null); if (v === '') markRefusalCorrected() }}
                onAdd={handleAddPath}
                addError={pathAddError}
                badges={
                  <>
                    <RestartBadge />
                    <PasswordBadge />
                  </>
                }
              />

              <SsrfEditor
                list={ssrfList}
                activePreset={ssrfActivePreset}
                advancedOpen={ssrfAdvancedOpen}
                onAdvancedToggle={() => setSsrfAdvancedOpen((v) => !v)}
                onPresetClick={handlePresetClick}
                advancedErrors={ssrfAdvancedErrors}
                onDeleteAdvanced={handleDeleteSsrfEntry}
                newSsrfEntry={newSsrfEntry}
                onNewSsrfEntryChange={(v) => { setNewSsrfEntry(v); setSsrfAddError(null); setSaveError(null); if (v === '') markRefusalCorrected() }}
                onAddSsrfEntry={handleAddSsrfEntry}
                ssrfAddError={ssrfAddError}
                badges={<PasswordBadge />}
              />

              {saveError && (
                <p role="alert" className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
                  {saveError}
                </p>
              )}
              {!refusalCorrected && sandboxOutcome}
            </>
          </div>
        </Card>
      )}

      {/* Wildcard SSRF confirmation modal */}
      <ConfirmDialog
        open={showWildcardModal}
        onOpenChange={(open) => { if (!open) cancelPendingDraft() }}
        title="Disable SSRF protection?"
        description="Allowing every address lets agents reach any machine on your network and this server's own services, such as its admin pages."
        confirmLabel="Allow every address"
        destructive
        onConfirm={confirmPendingDraft}
      />

      {/* ABI v4 enforce-mode confirmation, asked when Enforce is picked */}
      <ConfirmDialog
        open={showEnforceModal}
        onOpenChange={(open) => { if (!open) cancelPendingDraft() }}
        title="Kernel incompatibility warning"
        description={
          statusData && typeof statusData.abi_version === 'number' && statusData.abi_version >= 4
            ? `This server's kernel (Landlock ABI v${statusData.abi_version}) cannot apply every Enforce rule. With Enforce the gateway may stop at its next start.`
            : "Enforce may not work with this server's kernel."
        }
        cancelLabel="Keep the current mode"
        confirmLabel="Choose Enforce anyway"
        onConfirm={confirmPendingDraft}
      />

      {ownBar}
    </section>
  )
}
