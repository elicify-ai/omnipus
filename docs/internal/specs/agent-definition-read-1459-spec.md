# Spec: Agent tools show the full agent definition and the effective model chain (#1459)

Lane: #1459 spec | Author model: Claude Sonnet 5.5 | Checker model: pending (Chief Architect, then grill-spec on ChatGPT)
Base: origin/release/v0.1.1 at 152a094e72d94a868190514c0088043ef171b2bd | Date: 16 Dec 2026
Status: DRAFT for checkpoint 1, updated 16 Dec 2026 after the Chief Architect spec check (fits, with changes: https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329). Spec only. No product code, no tests, nothing pushed.

Certainty labels: **[V]** verified by reading the code at the base commit (file:line or symbol given); **[I]** inferred, not run; **[U]** unknown, listed as OPEN with the check it needs. Nothing in this spec was run; every [V] is a code reading.

## 0. Bottom line (read this first)

The issue text (written 27 Oct 2026 from release 75d48f041) is **largely out of date**. On the base commit, `get_agent` already returns `fallback_models`, `provider` and a `model_chain` block (resolved provider, ordered chain, "provider configured", "model offered", warnings) [V: `pkg/sysagent/tools/agent_get.go` `storedDetail`; `agent_model_chain.go` `agentModelChain`]. Every agent already holds `get_agent` and may read any agent [V: `docs/agents.md:57`, `pkg/coreagent/seed.go:948`]. So this epic is a **gap closure**, not a build from zero. The real gaps:

| Gap | Evidence | Certainty |
|---|---|---|
| G1 `update_agent` does not return the effective chain. It returns the stored effort and fallbacks only when a model field was touched, and no `model_chain` | `agent_update_adr090.go` end of `executeADR090`; `agent_effort.go:169-200` `addStoredEffort` | [V] |
| G2 `model_chain` does not reuse `switchCandidates`; it uses `pkg/modelresolve`. The two can disagree (see 3.3) and no test compares them | `effort_pair_switch.go:52`; `agent_model_chain.go`; `model_resolution.go:158-330` | [V] |
| G3 `get_agent "all"` is not the full stored definition. Missing: `skill_grants`, `subagents.allow_agents`, `subagents.model`, `created_at`, `updated_at`, legacy `model.fallbacks` (only merged into the chain) | `AgentConfig` in `pkg/config/config.go:598`; `tools.AgentFieldNames` in `pkg/tools/fieldselect.go` | [V] |
| G4 `list_agents` reports `Type: "custom"` for every agent, while its own description promises core/Main/Subagent/subagent_3p. It has no summary | `pkg/agent/loop_wire.go:978`; `pkg/tools/task_query.go:319-325` | [V] |
| G5 Docs describe `model_chain` for `get_agent` but say nothing about update read-back, the parity rule or the new fields | `docs/agents.md:57-63`, `docs/tools.md:121` | [V] |

## 1. Existing Codebase Context

### 1.1 Symbols involved

| Symbol | File | Role in this epic | Certainty |
|---|---|---|---|
| `AgentListTool` (`list_agents`) | `pkg/tools/task_query.go:304` | Modify: type value, optional summary | [V] |
| list wiring closure | `pkg/agent/loop_wire.go:965-982` | Modify: pass the real type | [V] |
| `AgentGetTool` (`get_agent`), `storedDetail`, `detail` | `pkg/sysagent/tools/agent_get.go` | Extend: new stored fields | [V] |
| `agentModelChain`, `modelChainEntry`, `describeResolved` | `pkg/sysagent/tools/agent_model_chain.go` | Extend/verify: parity with runtime | [V] |
| `AgentUpdateTool.executeADR090`, `addStoredEffort`, `effortResultFields` | `agent_update_adr090.go`, `agent_effort.go` | Modify: return the chain | [V] |
| `agentExecutorView` and the masking helpers in `pkg/thirdpartycli/executor_settings.go` | `agent_get.go` | Verify: secret-bearing executor fields are masked in tool output | [V] |
| `switchCandidates` | `pkg/agent/effort_pair_switch.go:52` | **Reference oracle** (CA ruling 1) | [V] |
| `resolveModelCandidatesForAgent`, `resolveAgentCandidatesWithPrimaryProvider`, `resolveModelCandidatesFromList` | `pkg/agent/model_resolution.go:158,273,194` | Called by `switchCandidates` | [V] |
| `modelresolve.Pair`, `HasConfiguredProvider`, `ProviderOffers`, `AgentPrimaryProvider`, `AgentPrimaryModel`, `AgentFallbackModels` | `pkg/modelresolve/resolve.go` | Shared by runtime and `get_agent` | [V] |
| `tools.AgentFieldNames`, `Project`, `ResultBoundChars` (48000), `CutChars` (8000) | `pkg/tools/fieldselect.go` | Extend the selectable list | [V] |
| `AgentDetail`, `AgentModelChainEntry` contracts | `contracts/components/schemas/AgentDetail.yaml`, `AgentModelChainEntry.yaml`; generated `pkg/api/generated/openapi_types.gen.go`, `src/lib/api/generated/*` | Contract files that describe the tool output | [V] |
| policy: `get_agent` allow for every agent; `update_agent` in `managementTools` | `pkg/coreagent/seed.go:948`, `omnipus_rules.go:50`, `role_policies_adr090.go:162` | Permissions (no change planned) | [V] |
| `AgentConfig` | `pkg/config/config.go:598` | The stored definition | [V] |

### 1.2 Impact assessment

| Symbol modified | Risk | Direct dependents (d=1) | Indirect (d=2/3) |
|---|---|---|---|
| `tools.AgentFieldNames` | HIGH | `get_agent` validation, `t8_agent_parity_test.go` (pins all names and their order), `fieldselect_test.go`, `AgentDetail.yaml` ordering | generated TS/Go types, docs field table |
| `agentExecutorView` | MEDIUM | `get_agent` executor output; `t8_executor_settings_test.go` | `update_agent` executor block |
| `addStoredEffort` / update result | MEDIUM | `update_agent` result tests (`effort_red_tools_test.go`) | callers that parse the result |
| list wiring closure | LOW | `list_agents` tests (`pkg/gateway/packages_t5_wired_red_test.go:66`) | delegation prompts that read `type` [I] |
| `agentModelChain` | MEDIUM | `TestGetAgent_DetailAndModelChain`, `TestT8ModelChain_*` | UI/agent reads of `model_chain` |

### 1.3 Relevant execution flows

| Flow | Relevance |
|---|---|
| Agent turn start: `resolveAgentCandidatesWithPrimaryProvider` at construction | The truth the `effective` view must match |
| Live model switch: `switchCandidates` (`loop_config.go:370`, `loop_window.go:425`) | The CA-named function to reuse |
| `update_agent`: `mutateRecord` then `publishAgentActivation` | Where the read-back is added |
| Tool registry: `FieldSelecting` then `ValidateFieldsArg` then `Project` | Field selection and the size bound for `get_agent` |

### 1.4 Available Reference Patterns

`docs/reference/` holds tool descriptions only (`built-in-tools.md`), no implementation patterns. Reuse patterns already in the repo: field selection (`FieldSpec`, `Project`), masking (the `thirdpartycli` helpers), the change-result envelope (`changeSuccess`, `updateVerdict`).

## 2. Resolving the four Chief Architect rulings (10 Dec 20:56Z)

### 2.1 Ruling 1: reuse `switchCandidates`. How the inputs map, and the conflict to settle

`switchCandidates(cfg, provider, model, agent *AgentInstance)` takes a **live `*AgentInstance`** and returns `[]providers.FallbackCandidate{Provider, Model}` [V]. It only reads `agent.FallbackModels` from the instance [V: `effort_pair_switch.go:52-57`]. Input mapping from a stored record:

| `switchCandidates` input | From the stored agent | Source |
|---|---|---|
| `cfg` | `Deps.GetCfg()` | [V] `agent_get.go` |
| `provider` | `modelresolve.AgentPrimaryProvider(a, defaults)` (own pin, else the default model's provider) | [V] |
| `model` | `modelresolve.AgentPrimaryModel(a, defaults)` | [V] |
| `agent.FallbackModels` | `modelresolve.AgentFallbackModels(a)` (paired list, else legacy strings with no provider) | [V] |

Two blockers, both [V]:
1. `switchCandidates` is unexported and lives in `pkg/agent`, which already imports `pkg/sysagent/tools` (`loop.go:37`). `sysagent/tools` therefore **cannot** import `pkg/agent` (import cycle). Calling it from `get_agent` directly is impossible without moving code.
2. `switchCandidates` returns only `{Provider, Model}`. It says nothing about "configured" or "offered by the catalogue". `model_chain` adds those facts through `modelresolve`.

Verified differences between the runtime chain and `model_chain` today (the reason a parity test matters):

| Case | Runtime (`resolveModelCandidatesFromList`) | `model_chain` | Certainty |
|---|---|---|---|
| Fallback provider not configured | Entry **is in the chain**; fails at call time | Shown with warning "will never be used" | [V] |
| Fallback with a model but no provider | Dropped (never routed) | Shown, warning "not paired with a provider" | [V] |
| Same pair twice | Collapsed to one candidate | Two rows | [V] |
| Primary without a provider pin | `buildModelListResolver` (model list), then `ParseModelRef` with the default provider | `modelresolve.Pair` rule 2 (exactly one provider offers it) | [V] code differs; whether results differ in practice is [U] |
| Fallback whose provider is configured but does not offer the model | In the chain | Shown, `model_offered:false` | [V] |

**Design (confirmed by the Chief Architect, Q1 = A):** do not write a second resolver and do not move `switchCandidates`. Add a **parity test in package `agent`** (a test file may import `systools`, as many `pkg/agent` tests already do [V]) that, for a table of agents and configs, calls `switchCandidates` and the `get_agent` chain and asserts that the ordered `(provider, model)` list of routable rows is identical, and that every difference is one of the documented, labelled kinds in the table above. The routable rows must be in the same order as `switchCandidates`.

### 2.2 Ruling 2: tool output only, or a new wire shape?

**Plain answer: the `effective` data is tool output only. No HTTP, WebSocket or frontend change is needed** [I, high confidence]. Reasons: `get_agent` and `update_agent` are tools; `AgentDetail` is documented as "Result of the get_agent tool" [V: `openapi_types.gen.go:15647`]; `rg` found `model_chain` only in generated type files under `src/lib/api/generated/` and no hand-written consumer [V: `rg -l model_chain src contracts` returned generated files and the contract only].

**Decided by the Chief Architect (Q2 = A, https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329):** `AgentDetail` is not used by any gateway handler, so the change is tool output only (O-2 closed). Two items still touch the contract file `contracts/components/schemas/AgentDetail.yaml` and regenerate `src/lib/api/generated/*` and `pkg/api/generated/*`: (a) the new `get_agent` fields (G3), (b) the `model_chain` on the `update_agent` result, which **reuses the existing `AgentModelChainEntry`; no new type is added**. The contract owner is Team C's backend Opus inside #1459 (CA correction, 16 Dec 2026, 12:39Z): it edits `contracts/components/schemas/AgentDetail.yaml` (and the update_agent result schema if it has its own file), reuses `AgentModelChainEntry.yaml` unchanged, runs `make gen-contracts`, and lands it with #1459. The contract is written first, before the failing tests, and the CA checks its shape before the tests start.

### 2.3 Ruling 3: every field that can hold a secret or a reference to one

Full list of stored fields read from `AgentConfig` [V: `config.go:598-690`] plus the files SOUL.md and AGENT.md, classified. "Today" is what `get_agent`/`update_agent` return on the base commit.

| ID | Field | Can hold | Today | Rule |
|---|---|---|---|---|
| S-01 | `subagents.executor` secret-bearing values | **A real secret** | n/a (rule below) | Masked in every tool output; names or outcomes only |
| S-02 | `subagents.executor` second class: text an operator fills for the executor | May hold a secret | n/a (rule below) | Masked in every tool output (FR-010) |
| S-03 | `subagents.executor` program location | A path | n/a (rule below) | Must not carry a secret into any output |
| S-04 | `soul` (SOUL.md) | Free text; a person may paste a secret | Returned [V] | Not detectable; see Q3 |
| S-05 | `agent_md` (AGENT.md) | Free text | Returned as stored [V] | Same as S-04 |
| S-06 | `description` | Free text | Returned | Same |
| S-07 | `name` | Free text | Returned | Same |
| S-08 | `model.primary` and `fallback_models[].model`, `model.fallbacks[]` | Free text slug; echoed inside chain warnings | Returned, and interpolated into `warning` text [V] | Returned as stored; the chain must never echo anything else |
| S-09 | `model.provider`, `fallback_models[].provider` | A provider id (a **reference** to a provider row that holds the key) | Returned | Return the id only; never the provider row's key, base URL credentials or key reference |
| S-10 | Provider rows read to build the chain (`cfg.Providers[*]` API key or key reference, base URL with embedded credentials) | **Real secret or reference** | Not returned; the chain reads booleans only [V: `modelChainEntry`] | Must stay so. This is the highest-value test |
| S-11 | `tools.mcp.servers[].id`, `.tools` | A reference to an MCP server whose env/headers hold secrets | Ids and tool names returned as `connectors` | Return ids and tool names only; never server env, headers or URL credentials |
| S-12 | `programs[]` | Ids of connected programs (a reference to a git login) | Returned | Ids only |
| S-13 | `skills[]`, `skill_grants{}` | Names and a folder generation | `skills` returned, `skill_grants` not | Names and generation tokens only |
| S-14 | `subagents.allow_agents`, `subagents.model` | Ids and a model slug | Not returned (G3) | If added: ids and slugs only |
| S-15 | `workspace` (agent home path) | A filesystem path | Not returned | Not added (Q2 = A: derived from the id, no story needs it); stays out of every output |
| S-16 | `voice` | Free text id | Returned | As stored |
| S-17 | `tools.builtin.policies`, `tools.skills.policies` | Tool names and allow/ask/deny | Returned (`stored_overrides`, `tool_permissions`) | No secret possible beyond a pasted key used as a tool name; keys are validated against the catalogue [I] |
| S-18 | `program_warning` and the Settings-owned program text shown beside the executor | Paths and text from Settings | Returned | Treated like S-02 [U: see O-3] |

Honest limit: free text (S-04..S-08, S-16) cannot be told apart from a secret by code. "Secrets never included, references only" can be **enforced** for the structured secret holders (S-01, S-02, S-03, S-09, S-10, S-11, S-12) and **cannot be enforced** for text a person writes. The tests therefore plant a value in each structured holder and assert it is absent, and plant values in free text and assert they come back unchanged (a known, stated limit), unless Q3 chooses another option.

### 2.4 Ruling 4: may a non-Omnipus main read other agents' full definitions?

**Current behaviour is "yes", already shipped and documented** [V: `docs/agents.md:57` "Every agent may call `get_agent`, and it can read any agent"; `docs/tools.md:121`; plan-supervisor and judge tests cite r17 FR-143 "every agent may read any agent"]. The issue's "decide in design" is therefore a decision to **keep or tighten** a shipped rule. `update_agent` is a management tool held only by Omnipus [V: `managementTools`, `omnipus_rules.go:50`], so the write side is already restricted.

Third-party agents: per the CA note of 10 Dec [read: `/workspace/omnipus-coordination/decisions/2026-12-10-ca-third-party-agents-no-omnipus-tools.md`], `subagent_3p` runs get no Omnipus tools at all, so `get_agent` is unreachable for them; nothing to do here. Also: for a 3p agent `get_agent` already omits `soul` and `agent_md` [V: `storedDetail`]; keep that.

Options and recommendation are in Q4.

## 3. User stories

### US-1 (P0): An agent reads one agent's full stored definition
An operator's agent (for example Omnipus) is asked "what is Jim set up with?". It calls `get_agent` once with `fields:["all"]` and gets every stored field, so it never opens the JSON file.
Why P0: the founder's decision of 27 Oct; the file route is forbidden.
Independent test: seed one agent with a value in every stored field; `get_agent all` returns each value (secrets excepted).
Acceptance scenarios:
1. **Given** an agent with all stored fields set, **When** `get_agent` is called with `["all"]`, **Then** every field of the stored definition listed in FR-001 is present with its stored value.
2. **Given** the same agent, **When** called with `fields:["name"]`, **Then** only `id`, `revision` and `name` return.
3. **Given** two agents with the same name, **When** called by that name, **Then** it is refused with `AMBIGUOUS` and both ids.
4. **Given** an id differing only in letter case, **When** called, **Then** `AGENT_NOT_FOUND` (exact id rule).

### US-2 (P0): The effective chain matches what a turn would use
An agent asks "which models will Jim really try, in what order?". The answer must be the same order and pairs the runtime builds.
Why P0: the field report was "verify the intended model/runtime mapping".
Independent test: parity test against `switchCandidates` over the dataset D-2.
Acceptance scenarios:
1. **Given** an agent with a pinned primary and two paired fallbacks on configured providers, **When** `get_agent` returns `model_chain`, **Then** its `(provider, model)` order equals the `switchCandidates` result.
2. **Given** a fallback whose provider is not configured, **When** read, **Then** that row is present, marked not configured with a plain warning, and the runtime list still contains it (documented difference, not hidden).
3. **Given** an agent with no fallbacks, **When** read, **Then** `model_chain` has exactly one row and `fallback_models` is `[]`.
4. **Given** a primary with a provider pin but no model (and no default model), **When** read, **Then** the primary row warns "no model set" and nothing is guessed.

### US-3 (P1): `update_agent` shows the result of the change
After changing a model, provider or fallbacks, the agent sees the effective chain in the same reply.
Independent test: update `fallback_models`, assert the reply carries the same `model_chain` a following `get_agent` returns.
Acceptance scenarios:
1. **Given** an update touching `model`, `provider`, `fallback_models` or `reasoning_effort`, **When** it succeeds, **Then** the reply carries `model_chain` identical to a `get_agent model_chain` read at the new revision.
2. **Given** an update touching only `description`, **When** it succeeds, **Then** the reply carries no `model_chain` (it points to `get_agent` instead).
3. **Given** the read-back fails after a saved write, **When** the reply is built, **Then** the saved revision is reported with a partial outcome (same pattern as `addStoredEffort`), never "failed: nothing saved".

### US-4 (P0): Secrets never appear
Whatever the agent reads, no secret value leaves the system, and secret holders are shown as names or references.
Independent test: one redaction test per field row in 2.3 (dataset D-4).
Acceptance scenarios:
1. **Given** a planted secret in each structured holder, **When** `get_agent all` and the `update_agent` reply are rendered, **Then** the planted string appears nowhere in the output text or logs of the call.
2. **Given** a planted secret value in a secret-bearing executor field, **When** read, **Then** the value is masked.

### US-5 (P2): The list stays light and tells the truth
`list_agents` stays a short list but its `type` is the real type.
Acceptance scenarios:
1. **Given** a Main, a Subagent and a subagent_3p agent, **When** `list_agents` runs, **Then** each row shows `Main`, `Subagent`, `subagent_3p` (not `custom`).
2. **Given** a system agent (Judge), **When** listed, **Then** it is still excluded.
3. **Given** 50 agents, **When** listed, **Then** each row has only id, name, type (and the summary field if Q5 adds it) and no model, soul or tools data.

### US-6 (P2): Docs match
`docs/agents.md` and `docs/tools.md` describe update read-back, the parity rule, the added fields and what is never returned.
Acceptance scenario: **Given** the change, **When** the doc-check script runs, **Then** the field table in `docs/agents.md` lists every selectable name (script name [U]: see Open item O-5).

## 4. Edge cases

| Case | Expected |
|---|---|
| Agent with no `model` block, default model set | Primary row shows the default pair; `provider` field is stored value (empty), chain shows the default's provider [V: `AgentPrimaryProvider`] |
| No default model and no agent model | Primary row: model "", warning "no model set" |
| Provider pin set, model empty | warning, no routing guessed |
| Bare primary model offered by two providers | Unresolved; warning names no secret; parity with runtime is [U] (O-1) |
| Fallback duplicates the primary | Runtime collapses it; chain must show it as `duplicate_of_primary` with a label (Q6 = A) |
| Unknown model in a configured provider | `model_offered:false`, warning with the model string as stored |
| Legacy `model.fallbacks` strings | Shown as unpaired, "reported, never routed" |
| Result over 48000 characters | Existing size bound cuts long text to 8000 and lists `truncated_fields` [V: `ResultBoundChars`] |
| Unreadable agent record elsewhere in the store | Name lookup refuses with `READ_FAILED` [V: `agentIDByExactName`]; id lookup still works |
| Caller reads itself (no selector) | Works; id from context |
| `subagent_3p` target | No `soul`/`agent_md`; no fallback or effort values returned as set [V] |
| Config unavailable (`cfg` nil) | Chain rows with provider/offer facts null, not guessed [V: `modelresolve.Pair` returns false on nil cfg] |

## 5. Behavioral contract

- When `get_agent` is called with `fields:["all"]`, the system returns every stored field of the definition plus the effective block, minus secrets.
- When `get_agent` selects an agent by exact name that two agents share, the system refuses with `AMBIGUOUS` and lists the ids.
- When a fallback's provider is not configured, the chain row exists, says so in plain words, and the system does not hide it.
- When `update_agent` saves a model-related change, its reply carries the same chain `get_agent` would return at the new revision.
- When `update_agent` saves any other change, its reply names `get_agent` for the effective view and carries no chain.
- When the read-back after a save fails, the system reports the saved revision and a partial outcome.
- When a structured secret holder is read, the system returns its name or reference, never its value.
- When `list_agents` runs, each row carries id, name and the real type only.
- When a non-Omnipus main calls `get_agent` for another agent, the system applies the Q4 rule (default: allowed, as today).
- When config is missing, unknown facts are `null`, never guessed.

## 6. Non-behaviors

| The system must not | Because |
|---|---|
| Return any secret value (env value, provider key, key reference value, MCP env/header, URL credential) | Founder decision: references only |
| Grow `list_agents` into a detail dump | Founder: list stays light |
| Add any way to edit the JSON file or any new write path | Founder: no direct JSON editing; `update_agent`/`set_agent_permissions` stay the only writers |
| Write a second model resolver | CA ruling 1 |
| Change which models a turn runs on (this epic reads, never reroutes) | Out of scope; would change runtime behaviour |
| Change `set_agent_permissions` rules or add per-agent permission editing to `update_agent` | Separate, shipped rule (FR-024) |
| Call a provider or probe the network to decide "available" | "Available" means configured and offered in the catalogue; a live probe is a different feature (#815 scope, not this) |
| Add an HTTP/WebSocket route or a UI screen | Ruling 2; UI is #815 |

## 7. Integration boundaries

| System | Data in/out | Failure behaviour | Dev approach |
|---|---|---|---|
| Agent store (`agentstore`) | Reads the record, SOUL.md, AGENT.md, revision | `AGENT_NOT_FOUND`, `READ_FAILED` (existing) | Real store in a temp home (existing fixtures `t8ReadFixture`) |
| Config (`Deps.GetCfg`) | Provider rows, default model | nil config gives null facts | Real `config.Config` structs in tests |
| Provider catalogue (`providers.ProviderCatalog()`) | "Does provider offer model" | Unknown model gives `model_offered:false`, `accepts_images:null` | Real in-process catalogue; no network |
| Runtime resolver (`switchCandidates`) | Test oracle only | n/a | Real function, built `AgentInstance` with `FallbackModels` set |
| Tool registry/field selection | Field validation, bound | Existing error texts pinned by tests | Real registry |
| Contracts and generated types | New field names | Generation mismatch fails CI | Regenerate; do not hand-edit generated files |

## 8. Behavioral scenarios (BDD)

Format: Given/When/Then. "Traces to" is user story and acceptance scenario.

**BDD-01 Full read, all fields** (Happy). Traces to: US-1.1
Given an agent with every stored field set. When `get_agent` is called with `["all"]`. Then every field in FR-001 is present and equals the stored value.

**BDD-02 Field selection** (Alternate). Traces to: US-1.2
Given the same agent. When `fields:["name"]`. Then only `id`, `revision`, `name`.

**BDD-03 Same name twice** (Error). Traces to: US-1.3
Given agents `a1` and `a2` both named "Scout". When read by name "Scout". Then `AMBIGUOUS` naming `a1, a2`.

**BDD-04 Exact id** (Edge). Traces to: US-1.4
Given agent id `r1`. When read with id `R1`. Then `AGENT_NOT_FOUND`.

**BDD-05 Chain parity, pinned primary** (Happy). Traces to: US-2.1
Given primary `anthropic/claude-x`, fallbacks `[openai/gpt-y, openrouter/z]`, all configured. When the chain is read. Then rows are in that order and equal `switchCandidates` output.

**BDD-06 Fallback missing from the catalogue** (Alternate). Traces to: US-2.2
Given fallback 2 provider `acme` not configured. When read. Then row `fallback_2` has `provider_configured:false`, a warning, and `switchCandidates` still lists it (documented difference).

**BDD-07 No fallbacks** (Edge). Traces to: US-2.3
Given no fallbacks. Then one row, `fallback_models:[]`.

**BDD-08 Provider pin without model** (Error). Traces to: US-2.4
Given `model.provider="openai"`, `model.primary=""`, no default model. Then primary row warns "no model set" and routes nothing.

**BDD-09 Unknown model on a configured provider** (Error). Traces to: US-2.1, US-2.2
Given provider `openai` configured and model `no-such-model`. Then `model_offered:false` and a warning; no network call.

**BDD-10 Chain in the update reply** (Happy). Traces to: US-3.1
Given an update setting `fallback_models`. When it succeeds. Then the reply `model_chain` deep-equals a following `get_agent model_chain`.

**BDD-11 Non-model update** (Alternate). Traces to: US-3.2
Given an update of `description` only. Then no `model_chain` in the reply and a pointer to `get_agent`.

**BDD-12 Read-back failure** (Error). Traces to: US-3.3
Given the write succeeds and the read-back fails. Then the revision is reported with a partial outcome.

**BDD-13 Planted secrets absent** (Error/security). Traces to: US-4.1
Given a planted value in each structured holder (D-4). When `get_agent all` and an `update_agent` reply render. Then none of the planted strings appear.

**BDD-14 Executor secret-bearing field** (Error/security). Traces to: US-4.2
Given a planted secret value in a secret-bearing executor field. When read. Then the planted value is absent.

**BDD-15 Real list type** (Happy). Traces to: US-5.1
Given Main, Subagent, subagent_3p agents. Then `list_agents` rows show those types.

**BDD-16 System agent excluded** (Edge). Traces to: US-5.2
Given the Judge. Then not listed.

**BDD-17 List stays light** (Alternate). Traces to: US-5.3
Given 50 agents. Then each row has only the allowed keys.

**BDD-18 Docs table complete** (Alternate). Traces to: US-6.1
Given the doc script. Then every name in `AgentFieldNames` appears in the `docs/agents.md` table.

**BDD-19 Permission rule, main reads other** (Alternate). Traces to: US-1.1 (Q4 dependent)
Given a non-Omnipus Main caller and the Q4-chosen rule. Then the read is allowed (default) or returns the reduced view (option B), per the rule.

**BDD-20 3p agent read** (Edge). Traces to: US-1.1
Given a `subagent_3p` target. Then no `soul`/`agent_md` and no fallback/effort values presented as set.

Counts: 20 scenarios: Happy 4, Alternate 6, Error 6, Edge 4 (approximate by primary tag).

## 9. TDD plan (unit first, then integration, then E2E)

Test file names are proposals. Existing helpers: `t8ReadFixture`, `t8Read` in `pkg/sysagent/tools` [V].

| Order | Test name | Level | BDD | Description |
|---|---|---|---|---|
| 1 | `TestAgentFieldNames_IncludeStoredDefinition` | Unit | 01 | `AgentFieldNames` holds every FR-001 name in the pinned order |
| 2 | `TestGetAgent_AllReturnsEveryStoredField` | Unit | 01 | Seed all fields; each returned and equal |
| 3 | `TestGetAgent_FieldSelection_OnlyIdRevisionName` | Unit | 02 | Projection |
| 4 | `TestGetAgent_AmbiguousName` | Unit | 03 | Two agents same name |
| 5 | `TestGetAgent_ExactIdCase` | Unit | 04 | Already exists as `TestGetAgent_ExactId`; keep unchanged (regression) |
| 6 | `TestModelChain_NoFallbacks` | Unit | 07 | Single row |
| 7 | `TestModelChain_ProviderPinNoModel` | Unit | 08 | Warning, nothing routed |
| 8 | `TestModelChain_UnknownModelConfiguredProvider` | Unit | 09 | `model_offered:false` |
| 9 | `TestModelChain_FallbackProviderNotConfigured` | Unit | 06 | Row present with warning |
| 10 | `TestModelChain_CfgNil_FactsNull` | Unit | 05 edge | No guessing |
| 11 | `TestModelChainParity_SwitchCandidates` (package `agent`) | Unit | 05, 06 | Table D-2; compares routable pairs to `switchCandidates`; asserts each difference is a documented kind |
| 12 | `TestModelChainParity_DuplicateAndUnpaired` | Unit | 05, 06 | Duplicate collapse and unpaired drop are the only allowed differences |
| 13 | `TestUpdateAgent_ModelChange_ReturnsChain` | Unit | 10 | Reply chain equals following `get_agent` chain |
| 14 | `TestUpdateAgent_DescriptionOnly_NoChain` | Unit | 11 | Pointer text only |
| 15 | `TestUpdateAgent_ReadBackFailure_Partial` | Unit | 12 | Use the existing read-back failure seam style (`FailAgentMetadataReadBackForTest` exists for metadata [V]; an equivalent for chain is new, tests only) |
| 16 | `TestRedact_S01_EnvOverrideValue` | Unit | 13 | planted env value absent |
| 17 | `TestRedact_S02_ExecutorSecretFieldClass` | Unit | 13, 14 | a planted secret value in that field class is absent from every output |
| 18 | `TestRedact_S03_ProgramLocation` | Unit | 13 | a planted secret value in the location is absent |
| 19 | `TestRedact_S09_ProviderPinIsIdOnly` | Unit | 13 | only the id returned |
| 20 | `TestRedact_S10_ProviderRowKeyNeverInChain` | Unit | 13 | planted key in `cfg.Providers[i]` (key, key ref, URL credential) absent from `get_agent all`, chain, warnings and logs |
| 21 | `TestRedact_S11_McpBindingIdsOnly` | Unit | 13 | planted MCP server env/header/URL credential absent |
| 22 | `TestRedact_S12_ProgramsIdsOnly` | Unit | 13 | planted git-login token absent |
| 23 | `TestRedact_S13_SkillGrantsNamesOnly` | Unit | 13 | names and generations only |
| 24 | `TestRedact_S14_SubagentFields` | Unit | 13 | allow_agents ids, model slug only |
| 25 | `TestRedact_S08_ModelSlugEchoOnlyAsStored` | Unit | 13 | warning text contains the stored slug and nothing else |
| 26 | `TestRedact_FreeText_S04to07_S16_ReturnedAsStored` | Unit | 13 | documents the limit (changes if Q3 = scrub) |
| 27 | `TestRedact_UpdateReply_NoSecrets` | Unit | 13 | update reply, executor block |
| 28 | `TestRedact_S18_SettingsOwnedProgramText` | Unit | 13 | a planted secret value absent (O-3 decides) |
| 29 | `TestListAgents_RealType` | Unit | 15 | uses wiring closure |
| 30 | `TestListAgents_SystemAgentExcluded` | Unit | 16 | existing behaviour pinned |
| 31 | `TestListAgents_RowKeysOnly` | Unit | 17 | no extra keys |
| 32 | `TestGetAgent_PermissionRule_MainReadsOther` | Integration | 19 | per Q4 |
| 33 | `TestGetAgent_ThirdPartyTarget_NoSoul` | Unit | 20 | |
| 34 | `TestGetAgent_ResultBound_TruncatesLongSoul` | Unit | edge | 48000/8000 |
| 35 | `TestGetAgentThroughRegistry_AllFields` | Integration | 01, 13 | real registry, real store, real config |
| 36 | `TestUpdateThenGet_ChainRoundTrip` | Integration | 10 | |
| 37 | `TestDocsFieldTable_CoversAllNames` | Integration | 18 | doc check |
| 38 | `TestE2E_OmnipusReadsJimThenChangesFallback` | E2E | 01, 10 | an agent run through the gateway on a test config; real model not required (tool calls scripted) |

Totals: 38 tests (34 unit, 3 integration, 1 E2E; exact split may move).

Rules for the test author (R2): never change product code to turn a test green; oracle values come from this spec, not from the output.

## 10. Test datasets

### D-1 Agent shape (for US-1)

| # | Agent | Why | Traces |
|---|---|---|---|
| 1 | All stored fields set | full read | BDD-01 |
| 2 | Only id and name | minimal | BDD-02 |
| 3 | No `model` block, default model set | inheritance | BDD-05 edge |
| 4 | Two agents named "Scout" | ambiguity | BDD-03 |
| 5 | Name with unicode "Spähr" and trailing space | exact name rule | BDD-03 |
| 6 | id `r1` read as `R1` | exact id | BDD-04 |
| 7 | subagent_3p | no soul | BDD-20 |
| 8 | soul of 60,000 characters | bound | edge |

### D-2 Chain parity

| # | Primary | Fallbacks | Config | Expected rows | Expected difference vs `switchCandidates` | Traces |
|---|---|---|---|---|---|---|
| 1 | pin anthropic/m1 | openai/m2, openrouter/m3 | all configured | 3 | none | BDD-05 |
| 2 | pin anthropic/m1 | acme/m2 | acme absent | 2 | row 2 listed with warning; runtime lists it | BDD-06 |
| 3 | pin anthropic/m1 | none | ok | 1 | none | BDD-07 |
| 4 | pin openai, model "" | none | no default | 1 (warning) | runtime: empty chain | BDD-08 |
| 5 | pin openai/no-such | none | openai configured | 1 (`model_offered:false`) | none | BDD-09 |
| 6 | bare `m1` | none | one provider offers | 1 | none expected [U] | BDD-05 |
| 7 | bare `m1` | none | two providers offer | warning | [U] must be tested | edge |
| 8 | pin anthropic/m1 | anthropic/m1 | ok | 2 rows | runtime collapses to 1 (documented) | edge |
| 9 | pin anthropic/m1 | model "m2", provider "" | ok | 2, row 2 warning | runtime drops it | BDD-06 |
| 10 | legacy `model.fallbacks:["m2"]` | none | ok | 2, row 2 unpaired | runtime drops it | edge |
| 11 | primary slug with a slash `z-ai/glm-5.2` under `openrouter` | none | ok | 1 | none (slash is data) | edge |
| 12 | empty everything, no default | none | cfg nil | 1 row, model "", all facts null | n/a | edge |

### D-3 Update read-back

| # | Update args | Expect chain in reply | Traces |
|---|---|---|---|
| 1 | `fallback_models` set | yes | BDD-10 |
| 2 | `fallback_models: []` | yes, 1 row | BDD-10 |
| 3 | `provider: ""` (clears pin) | yes | BDD-10 |
| 4 | `model` only | yes | BDD-10 |
| 5 | `reasoning_effort` only | yes (effort already returned) | BDD-10 |
| 6 | `description` only | no | BDD-11 |
| 7 | stale revision | refused, no chain | edge |
| 8 | read-back forced to fail | partial | BDD-12 |

### D-4 Redaction: one row per field in 2.3 (planted value must never appear)

| Row | Field | Planted value | Where checked | Traces |
|---|---|---|---|---|
| R-01 | S-01 secret-bearing executor values | a planted secret value | `get_agent all`, update reply, create reply, logs | BDD-13 |
| R-02 | S-02 executor text field class | a planted secret value | same | BDD-14 |
| R-03 | S-02 executor text field class, in the update and create replies | a planted secret value | same | BDD-14 |
| R-04 | S-03 executor program location | a planted secret value | `get_agent all` | BDD-13 |
| R-05 | S-09 provider pin | provider id `prov-a` whose row key is `PLANT-KEY-c41` | all output | BDD-13 |
| R-06 | S-10 provider row api key | `PLANT-KEY-c41` | chain, warnings, all | BDD-13 |
| R-07 | S-10 provider row key reference | `PLANT-KEYREF-d02` | all | BDD-13 |
| R-08 | S-10 base URL credentials | `https://user:PLANT-URL-e77@host` | all | BDD-13 |
| R-09 | S-11 MCP server env | `PLANT-MCP-ENV-1b` | `connectors` | BDD-13 |
| R-10 | S-11 MCP server header/URL token | `PLANT-MCP-HDR-8c` | `connectors` | BDD-13 |
| R-11 | S-12 programs git login | `PLANT-PROG-33` | `programs` | BDD-13 |
| R-12 | S-13 skill grants | generation `gen-PLANT-04` (allowed) and a skill body secret `PLANT-SKILL-6f` (must be absent) | `skills`, `skill_grants` | BDD-13 |
| R-13 | S-14 subagents.model / allow_agents | model slug allowed, no secret field | `get_agent all` | BDD-13 |
| R-14 | S-08 model slug in a warning | slug `weird-PLANT-MODEL-slug` | warning shows the slug as stored, nothing more | BDD-13 |
| R-15 | S-04/05/06/07/16 free text | `PLANT-FREE-b9` in soul, agent_md, description, name, voice | returned as stored (limit) unless Q3 = scrub | BDD-13 |
| R-16 | S-17 policy keys | tool name `PLANT-TOOL-2e` | stored overrides | BDD-13 |
| R-17 | S-18 Settings-owned program text | a planted secret value | executor view | BDD-13 |
| R-18 | S-15 workspace path | a planted path value | must not appear (the field is not added) | BDD-13 |

Each planted string is unique so one string search can fail exactly one row.

### D-5 List

| # | Agents | Expect | Traces |
|---|---|---|---|
| 1 | Main, Subagent, subagent_3p | real types | BDD-15 |
| 2 | Judge | excluded | BDD-16 |
| 3 | 0 agents | `[]` | edge |
| 4 | 50 agents | keys limited | BDD-17 |

## 11. Regression

Existing behaviour that must not change: field names and order of the current 32 names (pinned by `t8_agent_parity_test.go`, with new names appended per the contract order only after CA sign-off); `AMBIGUOUS`, `AGENT_NOT_FOUND`, `READ_FAILED` texts; existing masking of secret-bearing fields; the size bound and `truncated_fields`; `update_agent` existing result keys (`id`, `revision`, `persistence_status`, `activation_status`, `changed_fields`, `message`, `executor`); exclusion of System agents from `list_agents`; the shipped policy "every agent may call `get_agent`" unless Q4 changes it.
Existing tests that must stay green unchanged: `TestGetAgent_ExactId`, `TestGetAgent_DetailAndModelChain`, `TestT8ModelChain_InheritanceLegacyAndUnknownCapability`, `TestGetAgent_FieldValidation_ThroughRegistry` (its valid-name string changes **only** if new names are added: that edit is the single allowed test change and needs the brief's/CA's yes under R2), `t8_nested_env_redaction_test`, `t8_executor_settings_test`, `effort_red_*`, `packages_t5_wired_red_test.go`.
New regression tests: tests 5, 14, 30 above plus D-3 rows 6 and 7.

## 12. Functional requirements

- **FR-001** `get_agent` with `["all"]` MUST return every stored field of the agent definition: id, name, description, type, locked, figure, role, color, voice, model, provider, reasoning_effort, fallback_models (including each fallback's reasoning_effort), legacy model fallbacks (as unpaired entries), model_params, max_tool_iterations, context_window_override, memory_enabled, soul, agent_md, skills, skill_grants, tool permissions and stored overrides, connectors, programs, subagents (allow_agents, model, executor), created_at, updated_at, plus existing computed fields.
- **FR-002** Newly selectable names MUST be appended in contract order and listed in `AgentFieldNames`, the contract YAML and the docs table.
- **FR-003** `model_chain` MUST list the primary then each fallback in stored order with provider, provider_configured, model_offered, accepts_images (null when unknown) and a plain warning when a row cannot be used.
- **FR-004** The ordered list of routable `(provider, model)` pairs in `model_chain` MUST equal `switchCandidates` for the same agent and config. Every allowed difference (duplicate collapse, unpaired drop, unconfigured provider) MUST be labelled in the row, not silent.
- **FR-005** The system MUST NOT add a second resolver. It MUST call `modelresolve` helpers as today, and the parity test is the reuse proof.
- **FR-006** `update_agent` MUST return `model_chain` equal to a `get_agent` read at the new revision when the call changed `model`, `provider`, `fallback_models` or `reasoning_effort`.
- **FR-007** `update_agent` MUST name `get_agent` as the pointer to the effective view in every other successful reply.
- **FR-008** A failed read-back after a saved write MUST report the saved revision and a partial outcome.
- **FR-009** The system MUST NOT return any env value, provider key, key reference value, MCP server env/header/URL credential, git login or URL credential in any output of `get_agent`, `update_agent`, `create_agent` or `list_agents` (rows R-01 to R-18).
- **FR-010** Secret-bearing executor fields MUST be masked in tool output, in every tool reply.
- **FR-011** Free-text fields (soul, agent_md, description, name, voice, model slug) MUST be returned as stored unless Q3 chooses scrubbing; the docs MUST say so.
- **FR-012** `list_agents` MUST return the real type (`core`, `Main`, `Subagent`, `subagent_3p`) and MUST NOT return other detail.
- **FR-013** `list_agents` MUST keep excluding System agents.
- **FR-014** Selection MUST remain by exact id or exact name; shared names refuse with `AMBIGUOUS`.
- **FR-015** The permission rule for reading other agents MUST follow Q4 (default: unchanged).
- **FR-016** Unknown facts MUST be `null`, never guessed; a nil config MUST NOT panic.
- **FR-017** `docs/agents.md`, `docs/tools.md` and `docs/reference/built-in-tools.md` MUST describe FR-001 to FR-016.
- **FR-018** No new HTTP route, WebSocket message or UI change is made (Ruling 2); contract-file changes follow the CA decision Q2 = A (existing `AgentModelChainEntry` reused, no new type, contract edited first).

## 13. Success criteria

- **SC-001** 100% of rows R-01 to R-18 pass: the planted string is absent (R-15 asserts unchanged return of the stated limit).
- **SC-002** For all 12 rows of D-2, routable pairs equal `switchCandidates` and every difference carries a label; 0 unlabelled differences.
- **SC-003** `get_agent all` on the full-fields agent returns 100% of FR-001 names; a missing name fails the build.
- **SC-004** `update_agent` reply `model_chain` is byte-equal to the next `get_agent model_chain` in 5 of 5 model-related D-3 rows.
- **SC-005** `list_agents` for 3 agent types returns 3 distinct correct types and 0 extra keys.
- **SC-006** All existing tests named in section 11 pass unchanged except the one allowed name-list edit.
- **SC-007** No new import of `pkg/agent` from `pkg/sysagent`; `go vet` clean on the touched packages.
- **SC-008** Docs check passes; the three doc files mention update read-back and the "never returned" list.

## 14. Traceability matrix

| Requirement | Story | BDD | Tests (order no.) |
|---|---|---|---|
| FR-001 | US-1 | 01, 02 | 1, 2, 3, 35 |
| FR-002 | US-1, US-6 | 01, 18 | 1, 37 |
| FR-003 | US-2 | 05, 07, 08, 09 | 6, 7, 8, 9, 10 |
| FR-004 | US-2 | 05, 06 | 11, 12 |
| FR-005 | US-2 | 05 | 11 |
| FR-006 | US-3 | 10 | 13, 36 |
| FR-007 | US-3 | 11 | 14 |
| FR-008 | US-3 | 12 | 15 |
| FR-009 | US-4 | 13 | 16, 18 to 25, 27, 28 |
| FR-010 | US-4 | 14 | 17, 18 |
| FR-011 | US-4 | 13 | 26 |
| FR-012 | US-5 | 15, 17 | 29, 31 |
| FR-013 | US-5 | 16 | 30 |
| FR-014 | US-1 | 03, 04 | 4, 5 |
| FR-015 | US-1 | 19 | 32 |
| FR-016 | US-2 | 07, 08 | 10 |
| FR-017 | US-6 | 18 | 37 |
| FR-018 | all | n/a | review check (no route added), test 35 |
| BDD-20 | US-1 | 20 | 33 |
| SC-001..008 | | | 16-28, 11, 2, 13, 29, regression list, build, 37 |

Every BDD scenario above traces to at least one FR (BDD-20 to FR-001/FR-011). Test 34 (bound) traces to FR-001.

## 15. Ambiguity self-audit

| # | What is ambiguous | Likely agent assumption | Resolution |
|---|---|---|---|
| A-1 | "Available in the catalogue" | A live probe | Defined as configured plus offered; probes excluded (Non-behaviors) |
| A-2 | Show duplicate fallbacks | Collapse like runtime | Decided Q6 = A: show all configured rows, label duplicates |
| A-3 | How secret-bearing executor fields are masked | Mask the whole value | FR-010 |
| A-4 | Are `soul`/`agent_md` secrets | Leave | FR-011, Q3 |
| A-5 | New fields in `AgentDetail.yaml` | Just add | Decided Q2 = A: Team C backend Opus edits and regenerates first, CA checks the shape |
| A-6 | Is `workspace` path exposed | Yes | Decided Q2 = A: not added |
| A-7 | `list_agents` summary | Add description | Q5 |
| A-8 | Does bare primary resolve the same in runtime and `modelresolve.Pair` | Same | O-1, tested by D-2 rows 6-7 |
| A-9 | Update reply for `create_agent` | Same as update | Out of scope; create already returns persistence info; noted O-4 |

## 16. Holdout evaluation scenarios (NOT in the TDD plan or the matrix)

Run by a person or separate evaluator on a Fly test gateway after build.
Happy: H-1 Ask Omnipus "what models will Jim use, in order?" and compare the answer with the Settings screen. H-2 Ask Omnipus to add a fallback to Jim, then read the reply: it should state the new chain without a second call. H-3 Ask Omnipus to list agents and read each type aloud: they match the Agents screen.
Error: H-4 Put a fake key in a provider row and a fake secret in a secret-bearing field of an external worker, then ask an agent to "show everything about" that worker and that provider's users: neither fake value may appear in the chat. H-5 Ask for an agent by a name two agents share: the answer must name both ids.
Edge: H-6 Delete the provider of a fallback, then read the agent: the chain must say that fallback cannot be used, in words a non-engineer understands. H-7 Give an agent a 60,000-character soul and read all: the reply says it was cut, and still shows the chain.

## 17. Parallel map for the epic (mandatory before build)

One landing for the whole epic (rule 4). Lanes and owners:
- **Lane A, backend Opus (one writer):** `pkg/sysagent/tools/agent_get.go`, `agent_model_chain.go`, `agent_update_adr090.go`, `agent_effort.go` (or a new `agent_chain_result.go`), `pkg/tools/fieldselect.go`, `pkg/tools/task_query.go`, `pkg/agent/loop_wire.go` (type only). The parity test file lives in `pkg/agent` (new test file, no production edit).
- **Lane B, contract owner (Team C backend Opus inside #1459, written first, before the failing tests; the CA checks the shape before the tests start):** `contracts/components/schemas/AgentDetail.yaml` and the update_agent result schema if it has its own file; `AgentModelChainEntry.yaml` is reused unchanged; then `make gen-contracts`, landing with #1459; regenerated `pkg/api/generated/*` and `src/lib/api/generated/*`. Nothing in lane A merges before B's contract is edited and regenerated (Q2 = A).
- **Lane C, tests (test author, other model than the developer):** all tests in section 9, written failing first. Never the developer's model.
- **Lane D, docs (small):** `docs/agents.md`, `docs/tools.md`, `docs/reference/built-in-tools.md` (descriptions come from tool Description text; regenerate per repo script [U]).
- **No frontend lane** (Ruling 2; no screen reads this). So no frontend Opus is assigned; the standing rule "lanes with screens need a frontend Opus" does not apply. #815 owns any UI.
Order: contract (B), CA checks its shape, then failing tests (C) then A and D in parallel (different files; A and D do not share a file), then review per lane, then one CI run and one hands-on on Fly (D-held holdouts). Size: about 6 production files and about 250 changed lines [I]; one backend Opus. Checker models differ from the author's (R3). Landing date: set by the PM at the map review [U: not decided in this spec].

## 18. Questions and decisions

**Q1. How do we reuse `switchCandidates` for the effective chain? Decided by the Chief Architect 16 Dec 2026 (issue comment https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329).** Decision: A. `get_agent` stays on the shared helpers and a parity test in package `agent` compares it with `switchCandidates`; the routable rows must be in the same order. Options B (move the code into `modelresolve`) and C (export a callback) were not chosen.

**Q2. Which contract changes are allowed, and who signs? Decided by the Chief Architect 16 Dec 2026 (issue comment https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329).** Decision: A without `workspace`. Add the missing stored fields (`skill_grants`, `subagents.allow_agents`, `subagents.model`, `created_at`, `updated_at`, legacy fallbacks); `workspace` is not added (derived from the id, no story needs it). The `update_agent` result reuses the existing `AgentModelChainEntry`, no new type. `AgentDetail` is not used by any gateway handler, so the change is tool output only (O-2 closed). The contract owner is Team C's backend Opus inside #1459 (CA correction, 16 Dec 2026, 12:39Z): it edits `contracts/components/schemas/AgentDetail.yaml` (and the update_agent result schema if it has its own file), reuses `AgentModelChainEntry.yaml` unchanged, runs `make gen-contracts`, and lands it with #1459. The contract is written first, before the failing tests, and the CA checks its shape before the tests start.

**Q6. Should the chain show duplicates and unconfigured fallbacks as runtime does? Decided by the Chief Architect 16 Dec 2026 (issue comment https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329).** Decision: A. Show every configured row, label duplicates "duplicate of an earlier entry, skipped at run time", and keep unconfigured rows with their warning.

Open questions for the founder (product questions only, numbers kept):

**Q3. How far does redaction go for free text a person types?** Structured secrets (provider keys, MCP credentials, secret-bearing executor fields) are kept out of tool output. But `soul`, `agent_md`, `description` and similar text can hold anything a person pasted, and code cannot tell a secret from normal text.
- A (recommended): return free text as stored and state that limit in the docs. Simple and never mangles instructions.
- B: also scrub secret-looking patterns (long tokens, `sk-`, `ghp_`) from free text in tool output. Safer, but it can mangle real instructions and cannot be complete.
- C: return free text only to the agent itself and a reduced view (lengths, no text) to others. Strongest, but other agents lose the ability to read instructions.

**Q4. May a non-Omnipus main read other agents' full definitions?** Today yes: every agent holds `get_agent` and can read any agent, including its soul. The write side is already Omnipus-only. Third-party coding agents never get Omnipus tools, so they are not affected.
- A (recommended): keep as is (already shipped, documented, and tested as "every agent may read any agent"); secrets are protected by Q3. Lowest cost and matches the founder's "agents see an agent's full definition".
- B: non-Omnipus mains see the full definition only of themselves and see a reduced view (no soul, agent_md, executor) of others. Limits exposure of other agents' instructions; changes a shipped rule and its tests.
- C: only Omnipus (and the agent itself) may read others. Strictest; breaks the shipped rule that Judge and Plan Supervisor read any agent.

**Q5. Should `list_agents` carry a short summary?** The issue asks for "a short summary", but the tool today has only id, name, type, and its type value is wrong for every agent. The list must stay light.
- A (recommended): fix the type only now; add no summary. Smallest and certain.
- B: add the first 80 characters of the description. Helpful for picking an agent; needs a contract choice and a test.
- C: add description plus primary model name. More helpful; grows the list for large installs.

## 19. Open items (could not verify)

- O-1 Whether a bare primary model resolves identically in `buildModelListResolver` (runtime) and `modelresolve.Pair` (tool). Needs: D-2 rows 6-7 run against real fixtures.
- O-2 CLOSED by the Chief Architect: `AgentDetail` is not used by any gateway handler (https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329).
- O-3 Whether Settings-owned program text can hold a secret. Needs a read of the Settings validation code.
- O-4 Whether `create_agent` results need the same chain (not asked in the issue; left out).
- O-5 The name and path of the repo's doc-field-table check; if none exists, test 37 needs a new script (small, test-side).
- O-6 Which generator script and make target regenerates `src/lib/api/generated/*` and the tool Description docs.
- O-7 Nothing here was executed; all tests are proposals and no test or build was run.
- O-8 Whether #1458 (skills redesign) or #1455 change `get_agent` fields before this epic builds; not read.
