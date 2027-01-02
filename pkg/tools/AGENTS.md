# pkg/tools — builtin catalog + policy compositor

Every tool an agent can call, and the single authority that decides
allow/ask/deny. The child package `pkg/tools/browser` has its own
CLAUDE.md — this file is the parent only.

## Running tests here

The package is enormous; scope to one symbol
(`CGO_ENABLED=0 go test -tags goolm,stdjson -count=1 -p 1 -run
'^TestFilterToolsByPolicy_GlobalAsk_AgentAllow_EffectiveAsk$'
./pkg/tools/`). CI is the authority for full-suite results.

## Strictest-wins — compositor.go::resolveEffectivePolicyWith

deny on either side beats everything; then ask; "allow" only when both
sides are allow. A per-agent allow NEVER overrides a global deny — nor a
global ask. When only ONE side has an entry, that side alone decides
(coverage requires an entry on one side, not both); when both are empty:
logged Error + fail-closed deny, except for a tool-source tool when a build
registered a default layer (`policy_defaults.go::RegisterPolicyDefaults`,
ask or deny only; Hard Constraint #6's dated exception); nil cfg → deny.
There is no hardcoded default anywhere else (Hard Constraint #6): `DefaultPolicy`/
`GlobalDefaultPolicy` were removed project-wide, and the retired
fail-closed per-agent deny backfill (`RepairIncompleteToolPolicyCoverage`,
`ValidateAgentOwnToolPolicyCoverage` — ADR-077) must not come back
(guard: `scripts/check-no-fail-closed-backfill.sh`). Both approval paths
(loop-sent defs and the gateway WS exec gate) call
`compositor.go::EffectiveToolPolicy` precisely so the two verdicts cannot
drift.

## In God Mode, an agent's own Deny and the twelve listed tools still count

`ToolPolicyCfg.GodMode` makes `resolveEffectivePolicyWith` return Deny for
an exact or wildcard per-agent Deny and Allow otherwise. Global Ask and
Deny and per-agent Ask are lifted. `agentToolsCfgToPolicy`
(`pkg/agent/instance.go`) must still supply the agent's policy map so its
Deny can be enforced.

The tools on `always_ask.go::GodModeAskToolList` are the exception: God
Mode does not lift their settings. Both stored layers are merged as without
God Mode, so Ask asks, a Deny of either layer refuses, and a person's own
Allow runs. The tool registry reports them as `asks_in_god_mode`. One of
them, `set_channel_outbound`, is also on `AlwaysAskTools`: there an Allow
becomes Ask, with and without God Mode, no policy writer stores an Allow,
and no approval of it is remembered.

A listed tool without a stored entry is not covered by God Mode
(`ResolveEffectivePolicyIfCovered`). Only for such a tool is the
source-tool default layer consulted in this mode.

The verdict Ask is not yet a card. `send_email` and `reply` ask in a chat
and run in a task whose own Auto setting is on, in God Mode too
(`pkg/agent/auto_approve_gate.go::autoApproveFor`). For every other tool
God Mode switches Auto off, so an Ask that is left asks.

The stored maps are unchanged, so turning God Mode off restores the prior
permissions. Second, independent site: `ExecToolDeps.GodMode` in
shell.go skips ApplyChildHardening/sandbox.Run entirely (and the egress
proxy), resolved ONCE at wiring time — that one is unchanged by #761.
`compositor.go::BuildFallbackPolicyCfg` deliberately never sets GodMode.

## Wildcards: rejected at write time, still parsed at resolution

Write-time, `pkg/config`'s `ValidateSubmittedToolPolicyMap` rejects any
wildcard key for the static builtin catalog; the one carve-out is keys
prefixed `mcp_` (`config.MCPToolPolicyKeyPrefix`). MCP tool names
(`mcp_<server>_<tool>`, composed at runtime in mcp_tool.go) are not
knowable until an operator connects the server.

Resolution-time, `compositor.go::buildWildcardIndex` still honours
trailing `.*` (dot-namespaced builtins, e.g. a leftover `system.*`) and
trailing `_*` (MCP). Exact match always wins; among wildcards,
most-specific prefix first. Do not delete the `.*` resolver as "dead
MCP-only code" — a hand-edited config.json can still carry one.

## The registry is global and boot-frozen

`builtin_registry.go::RegisterBuiltin` fills one name→Tool map per
process, populated synchronously at boot by
`pkg/gateway/central_builtin_registry.go` (built twice — metadata pass,
then live deps — via one shared function so the passes cannot drift) and
read-only afterwards; duplicate registration is boot-fatal.
`builtin_registry.go::ValidateMCPName` reserves builtin names and the
`system.` prefix.

## Behaviour that surprises

- `ask_user_question` NEVER returns the answer as a tool result: Execute
  validates, persists the pending set, returns a `ParksTurn` stub; the
  answer arrives server-side (`askuser.Registry.Submit`) and starts the
  resume turn. Web-SPA channel only (`webchat`).
- `delegate` launches **a worker in its own session** through the
  `pkg/steer.SessionLauncher` interface — there is no special-case delegate
  class. It is a single tool (formerly the merged spawn / run_subagent /
  check_spawn_status) and it returns as soon as launch and dispatch have
  returned; the child may already be running. The delegating agent's chat
  sees only the one line `delegate` produces; the side panel lists each
  worker with a one-line status and an Open control. The remaining
  `delegate` actions — `steer`, `respond`, `peek`, `inbox`, `inbox_ack`,
  `follow_up`, `cancel`, `status` — operate on any steered session for which
  the caller holds authority (any ancestor, or the human operator at the
  keyboard). There is **no wait-inline**: `async:false` and
  `allow_blocking_question` were deleted in ADR-091 D4; if the concurrency
  cap is reached the launch is queued and the parent's tool result tells it
  its place in line. The upward path from a worker to its parent goes
  through the injected `pkg/steer.UpwardDeliverer`, which replaces the
  previous `MessageParentWaker`. `create_task` exposes the same surface;
  one primitive, two front doors.
- ADR-090 makes `ToolSearch` infrastructure that is always registered,
  discoverable, and non-deniable. Its resolution-time availability is
  intentional and must not be replaced with seeded policy data. This does
  not grant access to any discovered target: the target tool still passes
  its own effective policy, MCP assignment, session, and execution checks.
