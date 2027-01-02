// ToolsAndPermissions — FR-027, FR-029, FR-043, FR-044, FR-086, MAJ-008
//
// Changes from previous version (US-D2, US-D4, US-D5, #333, #331, #332, #337):
// - Replaced 4 ad-hoc POLICY_PRESETS + raw grid with shared <ToolPolicyEditor>
//   (#333 / US-D2). This automatically handles:
//     - Cautious / Balanced / Full access role presets
//     - category==='system' tools in the Advanced/system disclosure (B-1 fix)
//     - MCP tools grouped per-server with a source badge (US-E5 / #337)
//     - Mixed summary pill for heterogeneous categories
// - isLocked prop passed from agentType: locked core agents see the editor as
//   read-only (disabled=true); no write is fired (B-2 fix / US-D5 / #332).
// - Tool-policy saves are re-auth gated: when the user actually changes a policy,
//   the save obtains a consent token via useReAuthGate/runGated and replays it in
//   the X-Reauth-Token header (ADR-022 / Spec-6 FR-12.2).
// - Opening the Tools tab fires ZERO writes: server-hydrated config is reconciled
//   into the local editorValue without calling the parent onChange (hydration ≠
//   user edit) so the parent autoSave is never triggered on tab open.
// - Shell/fs conflict banner and fence badge are RETAINED from the previous
//   version; they operate at the raw-tool level and still apply.
// - Rapid edits use useAutoSave (debounce + latest-value ref) so no edit is ever
//   dropped and the editor never snaps back to a stale value mid-flight.

import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Info, Lock } from '@phosphor-icons/react'

import { DISCOVERY_TOOL_NAME, ToolPolicyEditor } from '@/components/shared/ToolPolicyEditor'
import type { ToolPolicyValue } from '@/components/shared/ToolPolicyEditor'
import type { ToolPolicy } from '@/components/shared/PolicyBadge'
import { resolvePolicy } from '@/lib/toolCategories'
import { isExternalType } from '@/lib/agentKind'
import {
  fetchRegistryTools,
  fetchAgentTools,
  fetchGodMode,
  fetchMcpServersForAgent,
  fetchPermissionSettings,
  updateAgentTools,
  type AgentKind,
  type AgentToolsCfg,
  type AgentToolsResponse,
} from '@/lib/api'
import { MCPServerPicker } from './MCPServerPicker'
import { AgentSkillsGroup } from './AgentSkillsGroup'
import { ToolsAndPermissionsSlot } from '@/lib/editionSlots'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { AutoSaveIndicator } from '@/components/ui/AutoSaveIndicator'
import { ReadErrorCallout } from '@/components/settings/ReadErrorCallout'
import { useReAuthGate, isReAuthCancelled } from '@/components/settings/useReAuthGate'
import { useUiStore } from '@/store/ui'
import { useAutoSave } from '@/hooks/useAutoSave'

interface ToolsAndPermissionsProps {
  agentId: string | null
  agentType: AgentKind
  /** Whether the agent is locked (core/identity-locked). Read-only when true. */
  isLocked?: boolean
  /** Backend field descriptor result for tool_policy_changes. Overrides blanket lock UI. */
  isEditable?: boolean
  /** Backend field descriptor result for mcp_servers. */
  isMcpEditable?: boolean
  tools: AgentToolsCfg
  /**
   * Called when the server-hydrated config has been loaded (to keep parent
   * toolsCfg in sync for display — e.g. the overrides count badge). This is
   * NOT used as a dirty-change signal: it fires only on server load, not on
   * every user edit. Real saves go through the re-auth-gated mutation below.
   */
  onChange: (tools: AgentToolsCfg) => void
  onRevisionChange?: (revision: string) => void
}

// ── Helpers ────────────────────────────────────────────────────────────────────

/** Convert AgentToolsCfg (wire shape) to ToolPolicyValue (editor shape). */
function cfgToValue(tools: AgentToolsCfg): ToolPolicyValue {
  return {
    policies: (tools.builtin?.policies as Record<string, ToolPolicy>) ?? {},
  }
}

/**
 * The agent's own stored skill overrides, read only from that agent's own
 * GET /agents/{id}/tools response (never from shared editor or parent state):
 * the stored config.skills.policies map, plus any configured_policy a skill
 * row reports (F2, #2051).
 */
function storedSkillOverrides(data: AgentToolsResponse | undefined): Record<string, ToolPolicy> {
  if (!data) return {}
  const fromEntries = Object.fromEntries(
    (data.skill_entries ?? []).flatMap((skill) => (skill.configured_policy ? [[skill.key, skill.configured_policy]] : [])),
  ) as Record<string, ToolPolicy>
  return { ...fromEntries, ...((data.config.skills?.policies ?? {}) as Record<string, ToolPolicy>) }
}

/**
 * What each tool row shows while God Mode is in force: Deny where the agent
 * has its own Deny, by name or as a wildcard, and Allow everywhere else. The
 * global value and the agent's own Ask do not count then. A tool that asks in
 * God Mode too (`asks_in_god_mode`) shows its stored value. The stored values
 * are not changed, and a save still sends those.
 *
 * GET /agents/{id}/tools fills in the global value for a tool the agent has no
 * value for, so an unlisted value that equals the global one is not the
 * agent's own.
 */
function shownUnderGodMode(
  policies: Record<string, ToolPolicy>,
  overrideNames: readonly string[],
  global: Record<string, ToolPolicy>,
  toolNames: readonly string[],
  askingInGodMode: readonly string[],
): Record<string, ToolPolicy> {
  const own: Record<string, ToolPolicy> = Object.fromEntries(
    overrideNames.filter((name) => name in policies).map((name) => [name, policies[name]]),
  )
  const shown: Record<string, ToolPolicy> = {}
  for (const name of new Set([...Object.keys(policies), ...toolNames])) {
    if (askingInGodMode.includes(name)) {
      const stored = resolvePolicy(name, policies)
      if (stored) shown[name] = stored
      continue
    }
    const filledIn = policies[name] === resolvePolicy(name, global)
    const ownValue = resolvePolicy(name, own) ?? (filledIn ? undefined : policies[name])
    shown[name] = ownValue === 'deny' ? 'deny' : 'allow'
  }
  return shown
}

// ── Component ──────────────────────────────────────────────────────────────────

export function ToolsAndPermissions({
  agentId,
  agentType,
  isLocked = false,
  isEditable,
  isMcpEditable = false,
  tools,
  onChange,
  onRevisionChange,
}: ToolsAndPermissionsProps) {
  const queryClient = useQueryClient()
  const addToast = useUiStore((s) => s.addToast)

  // Field matrix (docs/internal/architecture/agent-types-field-matrix.md):
  // tools_cfg is "—" for subagent_3p — the external runner has its own
  // tools; per-tool CLI flags govern instead. AgentProfile already hides
  // the whole Tools & Permissions section for external agents; this is the
  // defense-in-depth guard for any other caller of this component.
  const isExternal = isExternalType(agentType)
  const toolsEditable = isEditable ?? !isLocked

  // Re-auth gate.
  // The gate opens a consent dialog if the server returns a re-auth 403.
  // On confirmation, the minted token is replayed into the mutation retry.
  const { runGated, dialog: reAuthDialog } = useReAuthGate({
    title: 'Confirm to change tool access',
    description: "Re-type your password to change this agent's tool policies.",
  })

  // FR-027, FR-029: central registry — includes both builtin and MCP tools.
  const { data: registryTools = [], isLoading: toolsLoading, isError: toolsError } = useQuery({
    queryKey: ['registry-tools'],
    queryFn: fetchRegistryTools,
  })

  const {
    data: agentToolsData,
    isError: agentToolsError,
    refetch: refetchAgentTools,
  } = useQuery({
    queryKey: ['agent-tools', agentId],
    queryFn: () => fetchAgentTools(agentId!),
    enabled: !!agentId,
  })

  const {
    data: mcpServers = [],
    isError: mcpServersError,
    refetch: refetchMcpServers,
  } = useQuery({
    queryKey: ['mcp-servers'],
    queryFn: fetchMcpServersForAgent,
    enabled: isMcpEditable && !!agentId,
  })

  // The global permissions (Skills & Tools, GET /security/permissions) — they
  // lock per-agent controls that would contradict a global deny/ask
  // (most-restrictive-wins; no contradictions).
  const {
    data: globalPolicies,
    isError: globalPoliciesError,
    refetch: refetchGlobalPolicies,
  } = useQuery({
    queryKey: ['permission-settings'],
    queryFn: fetchPermissionSettings,
  })
  const globalPolicyValue: ToolPolicyValue | undefined = globalPolicies
    ? { policies: globalPolicies.policies ?? {} }
    : undefined
  const ceilingReady = globalPolicyValue !== undefined
  // In God Mode a global Ask and a global Deny both read as Allow, so they
  // lock nothing, except for the tools that ask in God Mode too: their stored
  // values count. What a row shows then is worked out in `shownPolicies`.
  // While loading or after a failed read, show the stored values without
  // assuming they apply. A failed read is explained above the editor.
  const {
    data: godMode,
    isError: godModeError,
    error: godModeReadError,
    refetch: refetchGodMode,
    isFetching: godModeFetching,
  } = useQuery({ queryKey: ['god-mode'], queryFn: fetchGodMode })
  const godOn = !godModeError && godMode?.enabled === true
  const askingInGodMode = useMemo(
    () => registryTools.filter((tool) => tool.asks_in_god_mode).map((tool) => tool.name).sort(),
    [registryTools],
  )
  const displayedGlobal = useMemo<ToolPolicyValue | undefined>(() => {
    if (!globalPolicyValue || !godOn) return globalPolicyValue
    return {
      policies: Object.fromEntries(
        Object.entries(globalPolicyValue.policies).map(
          ([name, stored]) => [name, askingInGodMode.includes(name) ? stored : 'allow' as const],
        ),
      ),
    }
  }, [globalPolicyValue, godOn, askingInGodMode])

  // Local copy for ToolPolicyEditor (controlled).
  const [editorValue, setEditorValue] = useState<ToolPolicyValue>(() => cfgToValue(tools))
  const [overrideNames, setOverrideNames] = useState<string[]>([])
  const shownPolicies = useMemo(
    () => godOn && globalPolicies
      ? shownUnderGodMode(
          editorValue.policies, overrideNames, globalPolicies.policies ?? {}, registryTools.map((tool) => tool.name), askingInGodMode,
        )
      : undefined,
    [godOn, globalPolicies, editorValue.policies, overrideNames, registryTools, askingInGodMode],
  )
  // undefined = GET omitted mcp (preserve on policy-only save).
  // { servers: [] } = operator explicitly assigned none.
  const [mcpConfig, setMcpConfig] = useState<AgentToolsCfg['mcp']>(undefined)
  // The agent's own skill overrides once edited here; undefined = not
  // touched, so a save does not name skills and the stored ones stay (C-21).
  // The edit is tagged with the agent it was made on and only counts for
  // that agent, so it can never travel into another agent's save (F2, #2051).
  const [skillEdit, setSkillEdit] = useState<{ agentId: string; policies: Record<string, ToolPolicy> } | undefined>(undefined)
  const skillOverrides = agentId && skillEdit?.agentId === agentId ? skillEdit.policies : undefined

  // isDraftReady gates useAutoSave: stays false until the server data has
  // arrived and hydrated editorValue. This prevents a spurious save on open.
  const [isDraftReady, setIsDraftReady] = useState(false)

  // agentIdRef always holds the latest agentId so the save closure captures
  // the current id even if the agent changes between debounce and fire.
  const agentIdRef = useRef(agentId)
  agentIdRef.current = agentId
  const revisionRef = useRef<string | null>(null)
  const overrideNamesRef = useRef<string[]>([])

  // Hydrate editorValue from the dedicated GET /agents/{id}/tools response.
  // This fires once when agentToolsData arrives (and again if the agent id
  // changes). It does NOT trigger a save and does NOT call the parent
  // onChange — server data arriving is hydration, not a user edit.
  //
  // The parent (AgentProfile) already hydrates toolsCfg from agent.tools_cfg
  // in its own useEffect; the overrides-count badge is accurate without a
  // second onChange call here. Calling onChange would also risk triggering
  // any parent logic that treats it as a dirty-change signal.
  //
  // We compare ToolPolicyValue shapes (not raw AgentToolsCfg shapes) so the
  // comparison is apples-to-apples and key ordering never causes a false diff.
  //
  // Guard: only snap to server data when there are no pending user edits
  // (isDraftReady=false means we haven't diverged from server yet). Once the
  // user has made edits, we never snap back to stale server data.
  useEffect(() => {
    if (!agentToolsData || !agentId) return
    if (isDraftReady) return // user has edited — do NOT snap back
    const incomingValue = cfgToValue(agentToolsData.config)
    revisionRef.current = agentToolsData.revision
    const names = (agentToolsData.override_names ?? []).filter((name) => name !== DISCOVERY_TOOL_NAME)
    overrideNamesRef.current = names
    setOverrideNames(names)
    setMcpConfig(
      Object.prototype.hasOwnProperty.call(agentToolsData.config, 'mcp')
        ? agentToolsData.config.mcp
        : undefined,
    )
    setEditorValue(incomingValue)
    setIsDraftReady(true)
     
  }, [agentToolsData, agentId])

  // Keep editorValue in sync with parent `tools` prop when the agent changes
  // (e.g. navigating to a different agent). Reset isDraftReady so the next
  // agentToolsData hydration is accepted. This is also hydration — no save.
  const prevAgentIdRef = useRef(agentId)
  useEffect(() => {
    if (agentId !== prevAgentIdRef.current) {
      // Agent switched — reset so the incoming agentToolsData hydrates fresh.
      prevAgentIdRef.current = agentId
      setIsDraftReady(false)
      setSkillEdit(undefined)
      setEditorValue(cfgToValue(tools))
    }
     
  }, [agentId])

  // useAutoSave: debounces user edits and fires the re-auth-gated PUT with the
  // LATEST editorValue (held in useAutoSave's internal latestDataRef). This
  // guarantees:
  //   - No edit is dropped (latest-wins: the ref is always up-to-date).
  //   - No stale snap-back (isDraftReady gate prevents hydration effects from
  //     overwriting the editor after the first user edit).
  //   - The save is coalesced (debounce collapses rapid edits into one PUT).
  //   - The unmount flush fires the final edit even if the user navigates away
  //     before the debounce settles.
  const draft = useMemo(
    () => ({
      agentId,
      policies: editorValue.policies,
      overrideNames,
      mcp: mcpConfig,
      skills: skillOverrides,
    }),
    [agentId, editorValue.policies, overrideNames, mcpConfig, skillOverrides],
  )
  const mcpEditable = isMcpEditable && !isExternal

  const { status: saveStatus, error: saveError } = useAutoSave(
    draft,
    async (value) => {
      // The draft names the agent it was edited on. A draft for another
      // agent than the open sheet is never sent (F2, #2051).
      const id = value.agentId
      if (!id) return
      if (id !== agentIdRef.current) {
        throw new Error("This change was made on another agent's sheet and was not saved. Open that agent and make it again.")
      }
      // Built only from this sheet's own state, which was hydrated from this
      // agent's own GET /agents/{id}/tools. Nothing is copied from the parent
      // `tools` prop: that prop outlives an agent switch and can still hold
      // another agent's saved config (F2, #2051).
      const cfg: AgentToolsCfg = { builtin: { policies: value.policies } }
      // Omit mcp when GET did not return it and the operator has not edited
      // connectors. Sending { servers: [] } would unassign every server.
      if (mcpEditable && value.mcp !== undefined) cfg.mcp = { servers: value.mcp.servers ?? [] }
      // The complete set of the agent's skill overrides, only once edited.
      if (value.skills !== undefined) cfg.skills = { policies: value.skills }
      const revision = revisionRef.current
      if (!revision) throw new Error('Tool settings have no reviewed revision. Reload before saving.')
      const nextOverrideNames = [...value.overrideNames]
        .filter((name) => name !== DISCOVERY_TOOL_NAME)
        .sort()
      overrideNamesRef.current = nextOverrideNames
      const result = await runGated((token) => updateAgentTools(id, {
        revision,
        override_names: nextOverrideNames,
        config: cfg,
      }, token))
      revisionRef.current = result.revision
      onRevisionChange?.(result.revision)
      // Do not write the response override list into live React state.
      // A response acknowledges its request snapshot. Replacing the current
      // draft with it can overwrite newer edits and trigger another save.
      onChange(result.config)
      queryClient.invalidateQueries({ queryKey: ['agent-tools', id] })
    },
    // Finding C (7-reviewer-gate, fix/uat-v0.1.1-defects) — AUDITED, NOT
    // REACHABLE TODAY: this `disabled` conflates three distinct meanings
    // under one flag — "not hydrated yet" (transient, safe to re-baseline
    // via useAutoSave's D3/`wasDisabledRef` re-arm), "permanently
    // read-only" (`isLocked`), and "externally managed" (`isExternal`). If
    // `isLocked`/`isExternal` could flip true→false (or vice versa) on an
    // ALREADY-MOUNTED instance — independent of a hydration cycle — the
    // re-arm would reseed the baseline from whatever `editorValue` happens
    // to be at that instant, silently dropping a real pending edit exactly
    // like Finding A. Audited and confirmed this cannot happen today, for
    // THREE independent, reinforcing reasons — if ANY of them stops holding,
    // this comment's assumption breaks and the gap becomes live:
    //   1. `isLocked` = `agent.locked === true` (`agentKindFlags`) is never
    //      part of any PUT payload the SPA sends (only ever read/stripped —
    //      see AgentProfile.tsx's locked-field-stripping in its saveFn) and
    //      is not exposed as an editable field in any create/edit form —
    //      for a fixed `agentId` it cannot change between fetches.
    //   2. `isExternal` (`isExternalType(agent.type) || (type === 'worker'
    //      && executor.kind === 'external-cli')`) can only change via an
    //      edit to `agent.type` (immutable post-creation) or `executor.kind`
    //      — and `executor.kind` is editable ONLY on the Runtime tab, which
    //      AgentProfile renders MUTUALLY EXCLUSIVELY with the Tools tab
    //      (`{!isExternalAgent && <TabsContent value="tools">...}` vs.
    //      `{isExternalAgent && <TabsContent value="runtime">...}` —
    //      AgentProfile.tsx). An agent showing this component (Tools tab)
    //      never simultaneously shows the control that could flip
    //      `isExternal`; for a native worker the executor is a read-only
    //      summary in Advanced, not editable at all. Confirmed by the
    //      existing, passing `AgentProfile.test.tsx` "Wave 5 tab structure"
    //      suite (tab-tools XOR tab-runtive by type).
    //   3. Independent of (1)/(2): Radix `Tabs.Content`/`Accordion.Content`
    //      unmount inactive panels by default in this codebase's wrapper
    //      (no `forceMount` — see `src/components/ui/tabs.tsx`), so even a
    //      hypothetical future change to (1) or (2) would still need THIS
    //      component to stay mounted while the flip happens on the SAME
    //      instance — switching tabs to reach whatever control caused the
    //      flip already unmounts (and later remounts fresh) this component.
    // If a future change adds a live "lock/unlock this agent" toggle, or
    // renders Tools and Runtime concurrently (forceMount, a combined tab,
    // etc.), split this into two flags — a `disabled` that only ever means
    // "not hydrated" (safe to re-arm) and a separate `readOnly` for
    // isLocked/isExternal that hides/disables the UI WITHOUT going through
    // useAutoSave's `disabled` re-arm path at all.
    { disabled: (!toolsEditable && !mcpEditable) || isExternal || !isDraftReady },
  )

  // Surface runGated cancellation and API errors as toasts. useAutoSave catches
  // errors from the saveFn and sets status='error' + error string; we also want
  // a toast for discoverability. We use a ref to track the previous error so we
  // only toast on transitions (new error), not on every render.
  const prevSaveErrorRef = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (saveError && saveError !== prevSaveErrorRef.current) {
      if (!isReAuthCancelled(new Error(saveError))) {
        addToast({ message: `Tool policy save failed: ${saveError}`, variant: 'error' })
      }
    }
    prevSaveErrorRef.current = saveError
  }, [saveError, addToast])

  // handleEditorChange is the ONLY path for real user edits. It updates the
  // local controlled state immediately (responsive UI) and lets useAutoSave
  // observe the change and fire the debounced gated PUT with the latest value.
  // It never skips or drops an edit regardless of in-flight saves.
  function handleEditorChange(next: ToolPolicyValue) {
    // !isDraftReady: an edit recorded before hydration lands would be
    // overwritten by the hydration effect and could never save (see
    // handleMcpChange). The editor is disabled below until hydration.
    if (!toolsEditable || isExternal || !agentId || !ceilingReady || !isDraftReady) return
    const previous = editorValue.policies
    const changed = Object.keys(next.policies).filter((name) => next.policies[name] !== previous[name] && name !== DISCOVERY_TOOL_NAME)
    const nextOverrides = new Set(overrideNames)
    const ceiling = globalPolicyValue?.policies ?? {}
    if (changed.length > 1) {
      // Role presets rewrite many tools at once. Ignore them until the
      // global ceiling is loaded so an empty map cannot densify overrides.
      if (!ceilingReady) return
      nextOverrides.clear()
      for (const [name, policy] of Object.entries(next.policies)) {
        if (name === DISCOVERY_TOOL_NAME) continue
        if (policy !== ceiling[name]) nextOverrides.add(name)
      }
    } else {
      // A single badge click stays an explicit override even when the
      // value equals the ceiling. Inherit is the only unlist path.
      for (const name of changed) nextOverrides.add(name)
    }
    if (previous[DISCOVERY_TOOL_NAME] !== undefined) {
      next.policies[DISCOVERY_TOOL_NAME] = previous[DISCOVERY_TOOL_NAME]
    }
    setOverrideNames([...nextOverrides].sort())
    setEditorValue(next)
  }

  function handleInherit(toolName: string) {
    // Same pre-hydration window as handleEditorChange.
    if (!toolsEditable || isExternal || !agentId || !isDraftReady || toolName === DISCOVERY_TOOL_NAME) return
    const ceiling = (globalPolicyValue?.policies?.[toolName] as ToolPolicy | undefined)
      ?? editorValue.policies[toolName]
    setEditorValue({ policies: { ...editorValue.policies, [toolName]: ceiling } })
    setOverrideNames(overrideNames.filter((name) => name !== toolName))
  }

  function handleMcpChange(mcp: NonNullable<AgentToolsCfg['mcp']>) {
    // Pre-hydration edit swallow (browser acceptance run 3, 2026-09-18): the
    // hydration effect overwrites mcpConfig while isDraftReady is false and
    // useAutoSave is disabled, so an edit accepted here would be silently
    // reverted with no save and no toast. The picker's controls are disabled
    // below until hydration; this guard is the state-write boundary.
    if (!mcpEditable || !agentId || !isDraftReady) return
    setMcpConfig(mcp)
  }

  const mcpToolNamesByServer = useMemo(() => {
    const map: Record<string, string[]> = {}
    for (const tool of registryTools) {
      if (tool.source !== 'mcp' || !tool.server_id) continue
      ;(map[tool.server_id] ??= []).push(tool.name)
    }
    return map
  }, [registryTools])

  // Shell/fs conflict detection (retained from previous version).
  // Uses the per-tool policy map from `tools` prop. A tool with no explicit
  // entry resolves to `undefined` (unconfigured) — never treated as 'deny'.
  const policies = (tools.builtin?.policies as Record<string, ToolPolicy>) ?? {}

  const shellFsConflict = useMemo(() => {
    // ADR-036: `bash` is the unified shell tool (replaces exec / workspace_shell
    // / workspace_shell_bg) — it's the one whose policy determines whether the
    // filesystem-bypass conflict below applies.
    //
    // Deliberate: resolvePolicy() can return `undefined` for a genuinely
    // unconfigured tool (no exact/glob entry) — this check only ever compares
    // against the literal 'deny', so an unconfigured bash or fs-tool policy
    // reads as "no known conflict yet", not as an implicit allow/deny. That's
    // intentional for this soft-advisory banner (it should only fire on a
    // confirmed, saved deny), not a fallback to "fix" — the authoritative
    // "needs configuration" surfacing for an unconfigured tool is the
    // ToolPolicyEditor's own "Unset" badge/pill, not this banner.
    const shellPolicy = resolvePolicy('bash', policies)
    if (shellPolicy === 'deny') return false
    const fsTools = ['write_file', 'read_file', 'list_directory'] as const
    return fsTools.some((t) => resolvePolicy(t, policies) === 'deny')
  }, [policies])

  if (toolsLoading) {
    return (
      <div className="space-y-[var(--space-2)] py-[var(--space-3)]">
        {[1, 2, 3].map((i) => (
          <div key={i} className="h-9 rounded-md bg-[var(--color-surface-2)] animate-pulse" />
        ))}
      </div>
    )
  }

  if (toolsError) {
    return (
      <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] py-[var(--space-3)]">
        Failed to load tool list. Check that the backend is running.
      </p>
    )
  }

  if (agentToolsError) {
    return (
      <div className="space-y-[var(--space-2)] py-[var(--space-3)]" data-testid="agent-tools-load-error">
        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
          Failed to load this agent&apos;s tool settings.
        </p>
        <Button
          type="button"
          variant="link"
          size="sm"
          data-testid="agent-tools-retry"
          onClick={() => { void refetchAgentTools() }}
          className="h-auto p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] underline underline-offset-2 hover:text-[var(--color-secondary)]"
        >
          Retry
        </Button>
      </div>
    )
  }

  return (
    <div className="space-y-[var(--space-3)]">
      {/* B-2 (US-D5 / #332): locked agent read-only notice */}
      {!toolsEditable && (
        <div
          data-testid="locked-agent-readonly-notice"
          className="flex items-start gap-[var(--space-2)] rounded-md border border-[var(--color-border)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-2)]"
        >
          <Lock size={13} className="text-[var(--color-muted)] shrink-0 mt-[var(--space-0-5)]" />
          <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
            Tool policies are read-only for this agent: the backend marks this capability as fixed.
          </p>
        </div>
      )}

      {/* Field matrix: subagent_3p read-only notice (defense-in-depth — the
          parent AgentProfile already hides this whole section for external
          agents; this covers any other caller). */}
      {isExternal && !isLocked && (
        <div
          data-testid="external-cli-tools-notice"
          className="flex items-start gap-[var(--space-2)] rounded-md border border-[var(--color-border)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-2)]"
        >
          <Info size={13} className="text-[var(--color-muted)] shrink-0 mt-[var(--space-0-5)]" />
          <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
            Tool policies do not apply to agents running on an external CLI runner —
            the runner manages its own tool access. Configure per-tool flags on the
            runner instead.
          </p>
        </div>
      )}

      {/* Shell/filesystem conflict banner */}
      {shellFsConflict && (
        <div
          role="status"
          data-testid="shell-fs-conflict-banner"
          className="flex items-start gap-[var(--space-2)] rounded-md border border-[var(--color-border)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-2)]"
        >
          <Info size={13} className="text-[var(--color-secondary)] shrink-0 mt-[var(--space-0-5)]" />
          <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
            <code className="font-mono text-[var(--color-secondary)]">bash</code>{' '}
            can perform filesystem operations directly. Denying{' '}
            <code className="font-mono text-[var(--color-secondary)]">write_file</code>/
            <code className="font-mono text-[var(--color-secondary)]">read_file</code>/
            <code className="font-mono text-[var(--color-secondary)]">list_directory</code>{' '}
            won&apos;t stop the shell — to block filesystem access, deny{' '}
            <code className="font-mono text-[var(--color-secondary)]">bash</code>{' '}
            instead.
          </p>
        </div>
      )}

      {/* Save status — hidden for locked/external agents (no writes ever fire) */}
      {toolsEditable && !isExternal && (
        <div className="flex items-center gap-[var(--space-2-5)]">
          <AutoSaveIndicator status={saveStatus} error={saveError} />
          <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
            {overrideNames.length} local override{overrideNames.length !== 1 ? 's' : ''}
          </span>
        </div>
      )}

      {/* #333 (US-D2) / B-1 (#331) / US-E5 (#337):
          ToolPolicyEditor handles:
          - category==='system' tools in the Advanced disclosure (NOT scope-based)
          - MCP tools grouped per-server with a source badge
          - Summary pill per category
          - disabled=true when isLocked (B-2 / #332) */}
      {globalPoliciesError && (
        <div className="space-y-[var(--space-2)]" data-testid="global-policies-load-error">
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
            Failed to load the global permission ceiling. Tool policies remain read-only until it is available.
          </p>
          <Button
            type="button"
            variant="link"
            size="sm"
            data-testid="global-policies-retry"
            onClick={() => { void refetchGlobalPolicies() }}
            className="h-auto p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] underline underline-offset-2 hover:text-[var(--color-secondary)]"
          >
            Retry
          </Button>
        </div>
      )}
      {godModeError && !isExternal && (
        <ReadErrorCallout
          title="God Mode status could not be loaded. It’s unclear whether these rules apply right now."
          error={godModeReadError}
          onRetry={() => void refetchGodMode()}
          retrying={godModeFetching}
          blocksSaving={false}
          data-testid="agent-god-mode-read-error"
        />
      )}
      {godOn && !isExternal && (
        <Callout variant="info" data-testid="agent-god-mode-note">
          <CalloutDescription className="wrap-anywhere">
            God Mode runs everything without asking
            {askingInGodMode.length > 0 && `, except: ${askingInGodMode.join(', ')}`}. A Deny on the agent
            still counts. Other choices are saved and count again when it&apos;s off.
          </CalloutDescription>
        </Callout>
      )}
      <ToolPolicyEditor
        tools={registryTools}
        value={editorValue}
        onChange={handleEditorChange}
        disabled={!toolsEditable || isExternal || !ceilingReady || !isDraftReady}
        globalPolicies={displayedGlobal}
        shownPolicies={shownPolicies}
        overrideNames={overrideNames}
        onInherit={handleInherit}
      />

      {agentId && agentToolsData && (
        <AgentSkillsGroup
          agentId={agentId}
          skills={agentToolsData.skill_entries ?? []}
          overrides={skillOverrides ?? storedSkillOverrides(agentToolsData)}
          godMode={godOn}
          disabled={!toolsEditable || isExternal || !isDraftReady}
          onChange={(key, policy) => {
            if (!toolsEditable || isExternal || !isDraftReady) return
            // Start from this agent's own stored overrides, never another sheet's.
            setSkillEdit({ agentId, policies: { ...(skillOverrides ?? storedSkillOverrides(agentToolsData)), [key]: policy } })
          }}
        />
      )}

      {mcpEditable && (
        <section className="space-y-[var(--space-2)]" data-testid="mcp-assignment-section">
          <p className="text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-secondary)]">Assigned connectors</p>
          <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
            An installed server grants no execution access until it is assigned here.
            Empty means no connectors.
          </p>
          {mcpServersError ? (
            <div className="space-y-[var(--space-2)]" data-testid="mcp-servers-load-error">
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
                Failed to load configured MCP servers. Existing connector assignments are preserved.
              </p>
              <Button
                type="button"
                variant="link"
                size="sm"
                data-testid="mcp-servers-retry"
                onClick={() => { void refetchMcpServers() }}
                className="h-auto p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] underline underline-offset-2 hover:text-[var(--color-secondary)]"
              >
                Retry
              </Button>
            </div>
          ) : (
            <MCPServerPicker
              servers={mcpServers}
              mcpConfig={mcpConfig}
              onChange={handleMcpChange}
              disabled={!mcpEditable || !isDraftReady}
              serverToolNames={mcpToolNamesByServer}
            />
          )}
          {agentId !== null && (
            <ToolsAndPermissionsSlot
              agentId={agentId}
              mcpConfig={mcpConfig}
              onMcpChange={handleMcpChange}
              disabled={!mcpEditable || !isDraftReady}
            />
          )}
        </section>
      )}

      {/* Re-auth consent dialog — rendered once here; opened by runGated when
          the server demands re-auth on the tools PUT. */}
      {reAuthDialog}
    </div>
  )
}
