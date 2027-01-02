// factories.ts — typed fixture builders for tests.
//
// Traces to: gap 12 (test-quality review, bugfixes3 QA hardening wave) —
// hand-rolled agent fixtures across useSlashMenu.test.ts,
// ChatScreen.agent-mention.test.tsx, and useChatAgents.test.ts drifted from
// the real `Agent` wire type (contracts/components/schemas/Agent.yaml) in
// two ways: (1) some used the legacy persisted-config value `type: 'worker'`
// instead of the real wire enum value `Subagent`/`subagent_3p`
// (contracts/components/schemas/Agent.yaml's `type` enum never emits
// "worker" — `ToWireType` normalizes it before the value ever reaches the
// wire), and (2) none satisfied the schema's `required` field list, relying
// on partial object literals (often silently cast `as Agent`) that would
// happily typecheck even if a genuinely-required field were missing.
//
// `makeAgent` fills every schema-required field (id, name, type, locked,
// status, soul, max_tool_iterations, memory_enabled — the
// last added by ADR-052 FR-039) with a realistic default so a test only has
// to specify what actually varies for its scenario — the rest can't
// silently go missing from the fixture.
//
// Deliberately NOT a counter-based id/name generator: every call site in
// this codebase's tests passes an explicit `id`/`name` (needed for the
// assertions that key off them), so a fixed default keeps output
// deterministic without adding hidden cross-test-order coupling.

import type { Agent } from '@/lib/api'
import type { SessionSnapshotFrame } from '@/lib/api/generated/asyncapi-types'

export function makeAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'agent-fixture',
    name: 'Agent Fixture',
    type: 'Main',
    locked: false,
    needs_model: false,
    status: 'active',
    soul: '',
    max_tool_iterations: 50,
    max_tool_iterations_source: 'global',
    max_tool_iterations_override_ignored: false,
    // ADR-052 FR-039: memory_enabled is required on the wire Agent type.
    memory_enabled: true,
    ...overrides,
    revision: overrides.revision ?? '0'.repeat(64),
    // Navigation contract: figure and role are required. After the spread so a
    // Partial override cannot leave them undefined. Defaults are the contract
    // examples (AgentFigure Omnipus, AgentRole general).
    figure: overrides.figure ?? 'Omnipus',
    role: overrides.role ?? 'general',
    editable_fields: overrides.editable_fields ?? [
      'name', 'description', 'model', 'provider', 'fallback_models', 'model_params',
      'soul', 'memory_enabled', 'voice', 'max_tool_iterations',
      'context_window_override', 'skills', 'tool_policy_changes', 'mcp_servers', 'executor', 'default',
    ].map((name) => ({ name, editable: true })),
  }
}

// Terminal latest-page metadata for the small narration-only replay fixtures.
export function makeSnapshotHistory(rowCount: 0 | 1 | 2 | 3): Pick<SessionSnapshotFrame, 'has_earlier' | 'has_later' | 'page_info'> {
  const firstPosition = `hp1_${'A'.repeat(43)}`
  return {
    has_earlier: false,
    has_later: false,
    page_info: {
      mode: 'latest',
      limit: 40,
      min_rows: 20,
      row_count: rowCount,
      source_group_count: rowCount,
      soft_byte_budget: 4194304,
      byte_ceiling: 8_388_608, // #1452 D2 A2.3: required server-owned 8 MiB ceiling.
      projected_bytes: 1024,
      byte_budget_exceeded: false,
      stop_reason: 'end',
      retention_generation: 'snapshot-fixture',
      context: { spans: [], duplicate_ids: [] },
      ...(rowCount > 0 ? {
        first_position: firstPosition,
        last_position: rowCount === 1 ? firstPosition : `hp1_${'A'.repeat(42)}E`,
      } : {}),
    },
  }
}
