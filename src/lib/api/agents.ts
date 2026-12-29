// agents.ts: Agent CRUD, assignee pickers, per-agent sessions

import type { ZodType } from 'zod'
import { z } from 'zod'
import type { QueryClient } from '@tanstack/react-query'
import {
  Agent as AgentSchema,
  AgentActivityRun as AgentActivityRunSchema,
  AgentSession as AgentSessionSchema,
  ConfigurationMutationState as ConfigurationMutationStateSchema,
  // Spec-4 — external-CLI runner connection test (contract-first #8):
  RunnerTestResponse as RunnerTestResponseSchema,
} from '@/lib/api/generated/schemas'
import type {
  AgentActivityRun,
  AgentSession,
  // Wire types migrated from hand-written interfaces to generated types:
  Agent,
  AgentUpdateRequest,
  AgentCreateRequest,
  ConfigurationMutationState,
  RunnerTestResponse,
} from '@/lib/api/generated/openapi-types'
import { request } from './http'
import { partitionAgentRows, reportInvalidAgentRows } from './agentRows'
import { requestConfiguration } from './configuration'
// invalidateAfterAgentCreate invalidates the workspaces LIST keys next to
// ['agents'] — sibling module, no cycle (workspaces.ts imports neither
// agents.ts nor this module's barrel).
import { workspacesQueryKeys } from './workspaces'
import { reloadAfterRunningRead } from '@/lib/reloadAfterRunningRead'

// ── Agents ────────────────────────────────────────────────────────────────────

// Agent — re-exported from generated openapi-types (contract-first #8).
// The generated type is the source of truth; see contracts/components/schemas/Agent.yaml.

// AgentKind — the agent's "kind" axis. Derived directly from the generated
// Agent['type'] so it is NOT a parallel wire type (Constraint #8): the generated
// Agent remains the single source of truth. Re-used everywhere the literal union
// 'core' | 'custom' | 'system' | 'worker' was previously repeated inline (session
// store, ToolsAndPermissions) so the literal isn't scattered.
export type AgentKind = NonNullable<Agent['type']>

// isWorker — a worker is a delegation-only labour agent: never a chat target,
// never a channel routing default, never a schedule owner. Used by the chat
// switcher, channel-routing picker, and schedule-owner picker to filter workers
// out of those selection sites. Accepts a loose shape so it works on partial
// agent objects too.
//
// W2 (agent-form-requirements): recognise both Subagent and subagent_3p (the
// wire enum values for the user-creatable worker types). Classification is
// type-based only — the legacy "worker" build-time/seed constant is not a
// recognised kind (DEL-F03).
export function isWorker(a: { type?: string | null }): boolean {
  return a.type === 'Subagent' || a.type === 'subagent_3p'
}

// AssigneeTeamScope — F2: an explicit choice, not an absent optional. The
// prior signature took `teamIds?: Set<string>` as a bare positional, which
// meant a future `buildTaskAssigneeItems(agents)` call silently compiled and
// returned the unscoped roster (the omission is invisible at the call site).
// Forcing callers to name their intent (`scoped` vs `unscoped`) makes that
// mistake a type error instead of a silent behavior change. Mirrors the
// `{ kind: '...' }` discriminated-union idiom already used for hook state in
// this codebase (see `CommandPreviewState` in useCommandPreview.ts).
// not-wire-format: UI-only helper type consumed by buildTaskAssigneeItems; never serialized across the gateway/SPA boundary
export type AssigneeTeamScope =
  | { kind: 'scoped'; ids: Set<string> }
  | { kind: 'unscoped' }

// buildTaskAssigneeItems — shared task-assignee `SmartSelect` item list,
// deduped out of `TaskDetailPanel` and `CreateTaskSlideOver` (Simplify
// finding, Agent System P0 fix-wave). Scoped to the task's WORKSPACE TEAM
// (core_team ∪ every delegation edge endpoint — see `useWorkspaceTeamIds`)
// so the picker mirrors what the backend actually allows instead of the
// global agent roster: `validateTaskAgentID` (`pkg/gateway/rest_tasks.go`)
// 400s any assignee outside that set. subagent_3p (external-CLI) workers are
// NO LONGER unconditionally excluded here (Fix B) — team membership is the
// only gate task assignment goes through now that external-CLI task
// execution is being wired up alongside this change, so a 3p worker that IS
// on the team is a legitimate, non-dead-end assignee. A " · Worker" suffix
// keeps every delegation-only kind (Subagent / subagent_3p / legacy worker)
// visually distinguishable (mirrors AddAgentPicker's " · leaf" convention).
// Callers prepend their own "Unassigned" (`__none__`) item.
//
// `options.teamScope` (F2 — see `AssigneeTeamScope` above):
//   - `{ kind: 'scoped', ids }` → scope the list to `ids`' members (the
//     normal, team-scoped case).
//   - `{ kind: 'unscoped' }` → NO scoping — every known agent is offered.
//     Callers pass this explicitly for the deliberate fallback when the
//     team-set query ERRORS (or has no data yet) — the backend still
//     enforces team membership server-side, so an unscoped list here is a
//     graceful degrade (matches this picker's pre-scoping behaviour) rather
//     than an empty, unusable picker. Pair an error-driven `unscoped` choice
//     with an inline "team unavailable" hint at the call site (see
//     `useWorkspaceTeamIds`) so the degrade is visible, not silent.
//
// `options.currentAssigneeId`, when given, is always included even if it
// falls outside a `scoped` set — an existing task's already-assigned agent
// (e.g. one later dropped from the workspace team — legacy data) must still
// render as the selected value instead of silently vanishing from its own
// picker.
export function buildTaskAssigneeItems(
  agents: Agent[],
  options: { teamScope: AssigneeTeamScope; currentAssigneeId?: string | null },
): { value: string; label: string; className: string }[] {
  const { teamScope, currentAssigneeId } = options
  return agents
    .filter((a) => teamScope.kind === 'unscoped' || teamScope.ids.has(a.id) || a.id === currentAssigneeId)
    .map((a) => ({
      value: a.id,
      label: isWorker(a) ? `${a.name} · Worker` : a.name,
      className: 'text-xs',
    }))
}

// GitHub #1076: the list is an array checked as a whole, but each row is
// validated on its own (agentRows.ts) — one invalid agent is dropped and named,
// the healthy rows stay usable. A payload that is not an array still fails.
export async function fetchAgents(): Promise<Agent[]> {
  const rows = await request<unknown[]>('/agents', undefined, z.array(z.unknown()) as ZodType<unknown[]>)
  const { agents, invalid } = partitionAgentRows(rows)
  if (invalid.length > 0) reportInvalidAgentRows(invalid)
  return agents
}

export function fetchAgent(id: string): Promise<Agent> {
  return request<Agent>(`/agents/${encodeURIComponent(id)}`, undefined, AgentSchema as ZodType<Agent>)
}

/** Open task and scheduler runs an agent should see in Activity (FR-033). */
export function fetchAgentActivityRuns(agentId: string): Promise<AgentActivityRun[]> {
  return request<AgentActivityRun[]>(
    `/agents/${encodeURIComponent(agentId)}/activity-runs`,
    undefined,
    z.array(AgentActivityRunSchema) as ZodType<AgentActivityRun[]>,
  )
}

export function createAgent(data: AgentCreateRequest): Promise<Agent> {
  return requestConfiguration<Agent>('/agents', { method: 'POST', body: JSON.stringify(data) }, AgentSchema as ZodType<Agent>)
}

// Post-create freshness, ONE shared helper for every agent-create entry point
// (founder bug 2026-10-11): the sidebar roster is membership-driven
// (workspaceRoster.ts::memberRoster reads the workspace's core_team +
// member_configs), so invalidating only ['agents'] left a newly created
// Main agent's sidebar row waiting for the 30 s workspaces poll. The WS
// 'agent_created' frame (frames.ts) calls this — nobody re-copies the key
// set. (The app has no create form; Omnipus creates agents, FR-108.)
//
// The list keys are spelled per status on purpose: workspacesQueryKeys.list()
// with NO params produces ['workspaces', undefined], which matches ZERO
// registered queries under TanStack's partial matching — every real list
// query is registered as {status:'active'} / {status:'archived'} (the same
// no-op-invalidate pitfall documented in WorkspaceTeamTab.tsx and
// WorkspaceSettingsTab.tsx).
//
// FR-056 (T-7, epic #1094): the frame carries no workspace ID, so EVERY
// cached workspace detail and delegation graph is invalidated too — an open
// Team tab then shows the new member. A predicate matches exactly those two
// key shapes; a blanket ['workspaces'] invalidate would also hit both list
// queries above and refetch each twice (duplicate refetch storm), and would
// needlessly refetch instructions and media.
//
// An import reports each of its agents by itself. A list that is being read is
// read once more afterwards, however many reports came meanwhile.
//
// Callers own the client (useQueryClient() in components, the singleton in
// the WS frame path); fire-and-forget, returns void.
export function invalidateAfterAgentCreate(client: QueryClient): void {
  reloadAfterRunningRead(client, { queryKey: ['agents'] })
  for (const status of ['active', 'archived'] as const) {
    reloadAfterRunningRead(client, { queryKey: workspacesQueryKeys.list({ status }) })
  }
  void client.invalidateQueries({ predicate: (query) => isWorkspaceDetailOrDelegationKey(query.queryKey) })
}

// isWorkspaceDetailOrDelegationKey — true for workspacesQueryKeys.detail(id)
// (['workspaces', id]) and .delegation(id) (['workspaces', id, 'delegation']).
// List keys carry an object (or undefined) at index 1, so they never match.
function isWorkspaceDetailOrDelegationKey(key: readonly unknown[]): boolean {
  if (key[0] !== 'workspaces' || typeof key[1] !== 'string') return false
  return key.length === 2 || (key.length === 3 && key[2] === 'delegation')
}

export function updateAgent(id: string, data: AgentUpdateRequest): Promise<Agent> {
  return requestConfiguration<Agent>(`/agents/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(data) }, AgentSchema as ZodType<Agent>)
}

// Delete uses the revision the user reviewed. A stale revision conflicts;
// built-in identities remain protected from deletion.
export function deleteAgent(id: string, revision: string): Promise<ConfigurationMutationState> {
  return requestConfiguration<ConfigurationMutationState>(
    `/agents/${encodeURIComponent(id)}?${new URLSearchParams({ revision })}`,
    { method: 'DELETE' },
    ConfigurationMutationStateSchema as ZodType<ConfigurationMutationState>,
  )
}

// Spec-4 FR-4.2 — external-CLI runner connection test.
// POST /api/v1/agents/{id}/runner/test validates the agent's configured external
// CLI (claude-code / codex / opencode) without running any real agent work:
// binary present + version handshake + authenticated. The response carries a
// distinct `reason` (missing-binary | unauthenticated | handshake-failed |
// unknown-cli | not-external-cli) so the UI can show a precise remedy. The
// generated RunnerTestResponse type + Zod schema are the source of truth.
export function testAgentRunner(id: string): Promise<RunnerTestResponse> {
  return request<RunnerTestResponse>(
    `/agents/${encodeURIComponent(id)}/runner/test`,
    { method: 'POST' },
    RunnerTestResponseSchema as ZodType<RunnerTestResponse>,
  )
}

// AgentSession — re-exported from generated openapi-types (no local body needed).

export function fetchAgentSessions(agentId: string): Promise<AgentSession[]> {
  return request<AgentSession[]>(`/agents/${encodeURIComponent(agentId)}/sessions`, undefined, z.array(AgentSessionSchema))
}
