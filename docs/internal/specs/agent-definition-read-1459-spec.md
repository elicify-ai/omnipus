# Spec: Agent tools show the full agent definition and the effective model chain (#1459)

Lane: #1459 spec | Author model: Claude Sonnet 5.5 | Checker model: pending (Chief Architect, then grill-spec on ChatGPT)
Base: origin/release/v0.1.1 at 152a094e72d94a868190514c0088043ef171b2bd | Date: 16 Dec 2026
Status: Approved
Decisions: Q4 = option A and Q5 = option A (founder, 17 Dec 2026); Q3 = option A, free text as stored (founder, 23 Dec 2026).
Revision note: 23 Dec 2026 — the founder's answer and the architect's list of changed places: the agent read results (`get_agent`, `update_agent`, `create_agent`) return the worker's program arguments/flags and the Settings standard parameters as stored, and the program path under `effective_cli_path`; environment values, provider keys, server headers and program sign-ins are never returned.
Revision note: for checkpoint 1, updated 16 Dec 2026 after the Chief Architect spec check (fits, with changes: https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329). Round 8 (16 Dec 2026) answers the second delta grill (REVISE) and settles the tracked-file part of O-12 (CA msg 1582781361058615468, PM condition msg 1582781402091491449). Round 7 (16 Dec 2026) settled the scratch-file part of O-12 (CA msg 1582770259838902303, PM conditions msg 1582770272547905691). Round 6 (16 Dec 2026) answered the delta grill (REVISE) and re-opened O-12. Round 5 (16 Dec 2026) settles the six CA items O-9 to O-14 (Chief Architect message 1582754919826591817, on spec head fa1fd72d46). Round 4 answers the ChatGPT grill (verdict REVISE: 9 major, 2 minor findings, plus 2 security items). Spec only. No product code, no tests, nothing pushed.

Certainty labels: **[V]** verified by reading the code at the base commit (file:line or symbol given); **[I]** inferred, not run; **[U]** unknown, listed as OPEN with the check it needs. Nothing in this spec was run; every [V] is a code reading.

## 0. Bottom line (read this first)

The issue text (written 27 Oct 2026 from release 75d48f041) is **largely out of date**. On the base commit, `get_agent` already returns `fallback_models`, `provider` and a `model_chain` block (resolved provider, ordered chain, "provider configured", "model offered", warnings) [V: `pkg/sysagent/tools/agent_get.go` `storedDetail`; `agent_model_chain.go` `agentModelChain`]. Every agent already holds `get_agent` and may read any agent [V: `docs/agents.md:57`, `pkg/coreagent/seed.go:948`]. So this epic is a **gap closure**, not a build from zero. The real gaps:

| Gap | Evidence | Certainty |
|---|---|---|
| G1 `update_agent` does not return the effective chain. It returns the stored effort and fallbacks only when a model field was touched, and no `model_chain` | `agent_update_adr090.go` end of `executeADR090`; `agent_effort.go:169-200` `addStoredEffort` | [V] |
| G2 `model_chain` does not reuse `switchCandidates`; it uses `pkg/modelresolve`. The two can disagree (see 3.3) and no test compares them | `effort_pair_switch.go:52`; `agent_model_chain.go`; `model_resolution.go:158-330` | [V] |
| G3 `get_agent "all"` is not the full stored definition. Missing: `skill_grants`, `subagents.allow_agents`, `subagents.model`, `created_at`, `updated_at`, legacy `model.fallbacks` (read today only as unpaired chain rows; the modern paired list replaces the legacy list, it is not merged). `subagents.model` is a composite (primary, provider, fallbacks), not a slug | `AgentConfig` in `pkg/config/config.go:598`; `tools.AgentFieldNames` in `pkg/tools/fieldselect.go` | [V] |
| G4 `list_agents` reports `Type: "custom"` for every agent, while its own description promises core/Main/Subagent/subagent_3p. It has no summary. Runtime and persisted type values must be translated to the wire types, and an empty list is a further mismatch to pin | `pkg/agent/loop_wire.go:978`; `pkg/tools/task_query.go:319-325` | [V] |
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
| Same pair twice, or pairs that differ only in letter case | Collapsed to one candidate (the dedup key `ModelKey` lowercases the slug) | Two rows, the later one labelled as a duplicate | [V] |
| Bare primary offered by two providers, default provider set | a candidate is built with `ParseModelRef` and the default provider (`providers/fallback.go:386-403`, `model_ref.go:14-32`) | unresolved (`modelresolve.Pair`, `modelChainEntry`) | [V] source-established divergence. Settled O-9(a) (B): the reader shows the provider the runtime actually picks (tool output only, no routing change) |
| Resolved unpinned slug that already starts with its provider prefix | stripped when there are no fallbacks (`providers/fallback.go:351-359`); retained when paired fallbacks exist (`model_resolution.go:204-212`) | shown as stored | [V] divergence. Settled O-9(b) (A): a labelled exception in the parity test. Its "retained with paired fallbacks" behaviour is a runtime inconsistency that is not fixed here (follow-up F-1, section 6) |
| Provider not configured | stays in the candidate list (`model_resolution.go:229-247`) | row with a warning | [V] |
| Fallback whose provider is configured but does not offer the model | In the chain | Shown, `model_offered:false` | [V] |

**Design (confirmed by the Chief Architect, Q1 = A):** do not write a second resolver and do not move `switchCandidates`. Add a **parity test in package `agent`** (a test file may import `systools`, as many `pkg/agent` tests already do [V]) that, for a table of agents and configs, calls `switchCandidates` and the `get_agent` chain and asserts that the ordered `(provider, model)` list of routable rows is identical, and that every difference is one of the documented, labelled kinds in the table above. The routable rows must be in the same order as `switchCandidates`.

**Definitions and parity rules (round 4, grill MAJ-001).** *Effective* means the configured candidate list built from the stored agent and the config at read time. It is not a live session and not a network probe. *Routable* means a row that `switchCandidates` lists for the same inputs. That includes a row whose provider is not configured (the runtime keeps it and fails at call time); such a row is a diagnostic row with a label, not an exclusion. *Excluded* rows (duplicate, unpaired, empty model) appear in `model_chain` with an exclusion reason and are absent from the `switchCandidates` list. Rules: (1) reader and runtime inputs are separate, spec-defined fixtures (D-2), never one derived from the other; (2) the test asserts exact ordered pairs, row count and diagnostic rows, one to one; (3) only the documented exclusion reasons are allowed and the parity test never filters silently; (4) the domain covers pinned and unpinned primaries, zero and non-zero fallbacks, ambiguous, unknown and slash primaries, a duplicate of the primary or of an earlier fallback, case-only duplicates and an empty primary with a fallback; (5) a nil config is outside the parity domain (`switchCandidates` dereferences the config) and is tested on the reader alone (BDD-21); (6) the two source-established divergence kinds above are not silently filtered, and both are settled by the CA (O-9): (a) a bare primary offered by two providers is shown as the runtime picks it, so it joins the parity domain; (b) the prefix strip is a labelled exception that the test asserts exactly.

### 2.2 Ruling 2: tool output only, or a new wire shape?

**Plain answer: the `effective` data is tool output only. No HTTP, WebSocket or frontend change is needed** [I, high confidence]. Reasons: `get_agent` and `update_agent` are tools; `AgentDetail` is documented as "Result of the get_agent tool" [V: `openapi_types.gen.go:15647`]; `rg` found `model_chain` only in generated type files under `src/lib/api/generated/` and no hand-written consumer [V: `rg -l model_chain src contracts` returned generated files and the contract only].

**Decided by the Chief Architect (Q2 = A, https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329):** `AgentDetail` is not used by any gateway handler, so the change is tool output only (O-2 closed). Two items still touch the contract file `contracts/components/schemas/AgentDetail.yaml` and regenerate `src/lib/api/generated/*` and `pkg/api/generated/*`: (a) the new `get_agent` fields (G3), (b) the `model_chain` on the `update_agent` result, which **reuses the existing `AgentModelChainEntry`; no new type is added**. The contract owner is Team C's backend Opus inside #1459 (CA correction, 16 Dec 2026, 12:39Z): it edits `contracts/components/schemas/AgentDetail.yaml` (and the update_agent result schema if it has its own file), reuses `AgentModelChainEntry.yaml` unchanged, runs `make gen-contracts`, and lands it with #1459. The contract is written first, before the failing tests, and the CA checks its shape before the tests start.

### 2.3 Ruling 3: every field that can hold a secret or a reference to one

Full list of stored fields read from `AgentConfig` [V: `config.go:598-690`] plus the files SOUL.md and AGENT.md, classified. "Today" is what `get_agent`/`update_agent` return on the base commit.

| ID | Field | Can hold | Today | Rule |
|---|---|---|---|---|
| S-01 | `subagents.executor` secret-bearing values | **A real secret** | n/a (rule below) | Masked in every tool output; names or outcomes only |
| S-02 | `subagents.executor` second class: text an operator fills for the executor | May hold a secret | n/a (rule below) | The program arguments/flags are returned as stored (founder decision, 23 Dec); the secret-bearing executor values stay masked (S-01, FR-010) |
| S-03 | `subagents.executor` program location | A path | n/a (rule below) | The program path is returned as stored (founder decision, 23 Dec) under `effective_cli_path`. The stored location and the effective Settings location are distinct; both are tested (R-04, R-25) |
| S-04 | `soul` (SOUL.md) | Free text; a person may paste a secret | Returned [V] | Not detectable; see Q3 |
| S-05 | `agent_md` (AGENT.md) | Free text | Returned as stored [V] | Same as S-04 |
| S-06 | `description` | Free text | Returned | Same |
| S-07 | `name` | Free text | Returned | Same |
| S-08 | `model.primary`, `fallback_models[].model`, `model.fallbacks[]` and the nested leaves of `subagents.model` (primary, fallbacks) | Free text slug; echoed inside chain warnings | Returned (nested leaves not yet), and interpolated into `warning` text [V] | Returned as stored; the chain must never echo anything else; every nested leaf is classified here or in S-09 |
| S-09 | `model.provider`, `fallback_models[].provider`, `subagents.model.provider` | A provider id (a **reference** to a provider row that holds the key) | Returned | Return the id only; never the provider row's key, base URL credentials or key reference |
| S-10 | Provider rows read to build the chain (`cfg.Providers[*]` API key or key reference, base URL with embedded credentials) | **Real secret or reference** | Not returned; the chain reads booleans only [V: `modelChainEntry`] | Must stay so. This is the highest-value test |
| S-11 | `tools.mcp.servers[].id`, `.tools` | A reference to an MCP server whose env/headers hold secrets | Ids and tool names returned as `connectors` | Return ids and tool names only; never server env, headers or URL credentials |
| S-12 | `programs[]` | Ids of connected programs (a reference to a git login) | Returned | Ids only |
| S-13 | `skills[]`, `skill_grants{}` | Names and a folder generation | `skills` returned, `skill_grants` not | Names and generation tokens only |
| S-14 | `subagents.allow_agents`, `subagents.model` (composite: primary, provider, fallbacks; leaves per S-08 and S-09) | Ids, slugs and provider ids | Not returned (G3) | If added: ids and the leaves classified in S-08 and S-09 only |
| S-15 | `workspace` (agent home path) | A filesystem path | Not returned | Not added (Q2 = A: derived from the id, no story needs it); stays out of every output |
| S-16 | `voice` | Free text id | Returned | As stored |
| S-17 | `tools.builtin.policies`, `tools.skills.policies` | Tool names and allow/ask/deny | Returned (`stored_overrides`, `tool_permissions`) | Write input is validated, but the stored policy map is not fully validated on read, so stale or free-text keys can be returned. Treated as a free-text class (R-24), not as validated names |
| S-18 | `program_warning` and the Settings-owned program text shown beside the executor | Paths and text from Settings | Returned | The Settings standard parameters are returned as stored (founder decision, 23 Dec); O-3 is closed by that decision |
| S-19 | `reasoning_effort` (primary) | Free text string | Returned as stored | Free-text class; Q3 governs its behaviour (R-19) |
| S-20 | `fallback_models[].reasoning_effort` | Free text string | Returned as stored | Free-text class; Q3 governs its behaviour (R-20) |

Honest limit: free text (S-04..S-08, S-16, S-19, S-20) cannot be told apart from a secret by code. "Secrets never included, references only" can be **enforced** for the structured secret holders (S-01, S-09, S-10, S-11, S-12) and **cannot be enforced** for text a person writes. The tests therefore plant a value in each structured secret holder and assert it is absent; for the readable executor fields (S-02 arguments/flags, S-18 Settings standard parameters, S-03 effective Settings program path under `effective_cli_path`) the planted value is asserted to appear as stored at its exact output path instead (founder decision, 23 Dec; the legacy per-agent program location stays omitted, R-04), and planted values in free text come back unchanged (a known, stated limit), unless Q3 chooses another option. The spec makes no claim that an arbitrary string cannot hold a secret.

### 2.3a Storage-to-output mapping (round 4, grill MAJ-003)

The full-field test seeds every row from this table, not from `AgentFieldNames`. The docs-name check proves table coverage only. `workspace` stays excluded (S-15). Normalised values are not literal stored JSON.

| Storage path | Output path and type | Null, absent and default semantics |
|---|---|---|
| `id`, `name`, `description`, `locked`, `voice` | same names, string/boolean | stored value; empty string when unset |
| `figure`, `role`, `color` | same names, string | the existing normalisation of `WireIdentity` (`pkg/coreagent/identity.go`): defaults are supplied and color is normalised; preserved as is, not changed to raw stored values |
| type (normalised by `wireAgentType`) | `type` string | detail reads keep the existing values, including `system` (`AgentDetail.yaml` `type`); the four values `core`, `Main`, `Subagent`, `subagent_3p` are the list's, and system agents are excluded from `list_agents` only, not from detail reads |
| `model.primary` | `model` string | stored value, not the inherited default; `""` when unset |
| `model.provider` | `provider` string | stored pin; `""` when unset |
| `reasoning_effort` | `reasoning_effort` string or null | null when unset (S-19) |
| `fallback_models[]` (provider, model, reasoning_effort) | `fallback_models` array of objects | `[]` when none (S-20) |
| `model.fallbacks[]` (legacy strings) | legacy fallbacks as unpaired entries | `[]` when none; never fed to routing; the modern paired list replaces the legacy list, they are not merged |
| `model_params` | `model_params` object | as stored; empty object when unset (contract owner confirms) |
| `max_tool_iterations` | integer or null | null when 0 or negative (normalised) |
| `context_window_override` | integer or null | null when unset |
| memory flag | `memory_enabled` boolean | the effective value, not the literal stored flag |
| SOUL.md, AGENT.md | `soul`, `agent_md` strings | absent for `subagent_3p` |
| `skills[]` | `skills` array of names | `[]` when none |
| `skill_grants` (stored name-to-generation map, `AgentConfig.SkillGrants`) | `skill_grants` name to generation | generation tokens only; its own row, not the policy map |
| `tools.skills.policies` (stored name-to-permission map, `AgentSkillsCfg.Policies`, a different value) | raw skill-policy overrides under their own output name | raw entries including orphaned (skill not installed) and ungranted ones; never read as the generation map; the contract owner names the output path |
| computed skill and tool permissions | existing effective permission rows | computed from policies and grants; unchanged |
| `tools.builtin.policies` | `stored_overrides` map | raw stored map, stale keys included (S-17) |
| computed | `tool_permissions`, `model_chain`, `revision` | existing computed fields |
| `tools.mcp.servers[]` | `connectors` ids and tool names | no env, headers or URL credentials |
| `programs[]` | `programs` ids | no login values |
| `subagents.allow_agents` | `subagents.allow_agents` array | `[]` when none |
| `subagents.model` | `subagents.model` object (primary, provider, fallbacks) | absent when not set (round 11, CA ruling 17 Dec 2026 12:31Z, message 1583098642665963583: not null, not `{}`; set but empty = object present with empty values); three leaves classified S-08/S-09 |
| `subagents.executor` | executor view: arguments/flags and Settings standard parameters as stored; program path under `effective_cli_path` | returned as stored (founder decision, 23 Dec) for the arguments/flags, the Settings standard parameters and the path; environment values, provider keys, server headers and program sign-ins stay masked (FR-010) |
| `created_at`, `updated_at` | string timestamps | null when zero (contract owner confirms) |
| `workspace` | not returned | excluded (S-15) |

Fixtures needed: sparse and orphaned skill overrides, composite nested models, modern and legacy fallbacks set together, and unset against explicitly set values (for example `memory_enabled` false against unset, `max_tool_iterations` 0 against 5). Legacy strings are never fed to runtime routing.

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
5. **Given** sparse, orphaned and composite stored values, **When** read with `all`, **Then** the output follows the storage table in 2.3a, including the normalised values.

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
1. **Given** an update touching `model`, `provider`, `fallback_models` or `reasoning_effort`, **When** it succeeds, **Then** the reply carries `model_chain` computed from the saved record at the saved revision, and it equals a following `get_agent model_chain` when no agent or config change happened in between.
2. **Given** an update touching only `description`, **When** it succeeds, **Then** the reply carries no `model_chain` (it points to `get_agent` instead).
3. **Given** the read-back fails after a saved write, **When** the reply is built, **Then** the reply is the explicit partial envelope: saved id and revision, persistence status, the actual activation status, changed fields, an explicit partial outcome and the missing verification named. It is never "failed: nothing saved" (the current error path of `addStoredEffort` returns a plain error result, which `FinalizeChangeResult` labels that way; the explicit `ChangeErrorResult` carrier is needed).
4. **Given** the agent or the config changes between the save and the read-back, **When** the reply is built, **Then** it reports "verification incomplete" with the saved revision instead of claiming equality.

### US-4 (P0): Secrets never appear
Whatever the agent reads, no secret value leaves the system, and secret holders are shown as names or references.
Independent test: one redaction test per field row in 2.3 (dataset D-4).
Acceptance scenarios:
1. **Given** a planted secret in each structured secret holder and planted values in the readable executor fields, **When** `get_agent all` and the `update_agent` reply are rendered, **Then** the secret holders' planted values appear nowhere in the output text or logs of the call, and the readable fields' planted values appear as stored (founder decision, 23 Dec).
2. **Given** a planted secret value in a secret-bearing executor field, **When** read, **Then** the value is masked.
3. **Given** planted values in every holder of 2.3, **When** `get_agent`, `update_agent` and `create_agent` each complete successfully, **Then** every forbidden (`must_not_appear`) planted value is absent from every result and emitted log of those calls, with the outer output filter disabled, and every required non-sensitive control (`must_appear`) and the selected free-text behaviour of D-4 is present. Forbidden values are never weakened; permitted values are never rejected.

### US-5 (P2): The list stays light and tells the truth
`list_agents` stays a short list but its `type` is the real type.
Acceptance scenarios:
1. **Given** a Main, a Subagent and a subagent_3p agent, **When** `list_agents` runs, **Then** each row shows `Main`, `Subagent`, `subagent_3p` (not `custom`).
2. **Given** a system agent (Judge), **When** listed, **Then** it is still excluded.
3. **Given** 50 agents, **When** listed, **Then** each row has only id, name, type plus only the keys the chosen Q5 option allows (18.1), and no soul, tools or executor data.
4. **Given** 0 agents, **When** listed, **Then** the result is `[]`, never null (a nil slice at the wiring site is converted).
5. **Given** a built-in `core` agent, **When** listed, **Then** its row shows `core`.

### US-6 (P2): Docs match
`docs/agents.md` and `docs/tools.md` describe update read-back, the parity rule, the added fields and what is never returned.
Acceptance scenario: **Given** the change, **When** the doc-check script runs, **Then** the field table in `docs/agents.md` lists every selectable name (script name [U]: see Open item O-5), and **Given** the docs-verifier, **When** it audits, **Then** the security page, the update read-back text and the never-returned list match the behaviour.

## 4. Edge cases

| Case | Expected |
|---|---|
| Agent with no `model` block, default model set | Primary row shows the default pair; `provider` field is stored value (empty), chain shows the default's provider [V: `AgentPrimaryProvider`] |
| No default model and no agent model | Primary row: model "", warning "no model set" |
| Provider pin set, model empty | warning, no routing guessed |
| Bare primary model offered by two providers | Reader shows the provider the runtime actually picks (the default provider with the model slug) and a warning that names no secret (O-9(a), settled) |
| Fallback duplicates the primary | Runtime collapses it; chain must show it as `duplicate_of_primary` with a label (Q6 = A) |
| Unknown model in a configured provider | `model_offered:false`, warning with the model string as stored |
| Legacy `model.fallbacks` strings | Shown as unpaired, "reported, never routed" |
| Result over 48000 characters | Existing size bound cuts long text to 8000 and lists `truncated_fields` [V: `ResultBoundChars`] |
| Unreadable agent record elsewhere in the store | Name lookup refuses with `READ_FAILED` [V: `agentIDByExactName`]; id lookup still works |
| Caller reads itself (no selector) | Works; id from context |
| `subagent_3p` target | No `soul`/`agent_md`; the primary `reasoning_effort` is null; stored fallback entries, with their stored values, are returned as stored (settled O-14, A; BDD-20) [V: `storedDetail`] |
| Config unavailable (`cfg` nil) | Reader rows report `provider_configured:false` (settled O-10, A) while `model_offered` and `accepts_images` stay unknown (null) as today [V: `modelChainEntry` initialises `model_offered` to null; the provider fact is `false` today, `agent_model_chain.go:49-55`]. The schema field `provider_configured` is a non-nullable boolean (`AgentModelChainEntry.yaml:9,25-28`), so it is `false`, not null; the contract owner confirms that `model_offered` may be null in the schema. No panic. Making `model_offered` false would be a labelled behaviour change and is not required here. Outside the parity domain. Separate tests: no `GetCfg` set, a callback returning nil, a non-nil empty config |
| Structured result still over 48,000 encoded characters after text truncation | The existing refusal asks for fewer fields (`boundResult`); the limit is not widened (FR-019) |
| Agent or config changes between the save and the read-back of an update | "Verification incomplete" with the saved revision (FR-006); the revision hashes only record and instruction files, not provider config (`state.go::revisionFor`) |

## 5. Behavioral contract

- When `get_agent` is called with `fields:["all"]`, the system returns every stored field of the definition plus the effective block, minus secrets.
- When `get_agent` selects an agent by exact name that two agents share, the system refuses with `AMBIGUOUS` and lists the ids.
- When a fallback's provider is not configured, the chain row exists, says so in plain words, and the system does not hide it.
- When `update_agent` saves a model-related change, its reply carries the same chain `get_agent` would return at the new revision.
- When `update_agent` saves any other change, its reply names `get_agent` for the effective view and carries no chain.
- When the read-back after a save fails, or the agent or config changed in between, the system reports the saved revision, the actual activation status and an explicit partial outcome naming the missing verification.
- When a structured secret holder is read, the system returns its name or reference, never its value.
- When `list_agents` runs, each row carries id, name and the real type, plus only the extra keys of the chosen Q5 option (18.1); with Q5 A that is id, name and type only.
- When a non-Omnipus main calls `get_agent` for another agent, the system applies the Q4 rule (default: allowed, as today).
- When config is missing, the reader reports the provider as not configured and keeps model availability and image support unknown, never a guessed value, and does not panic (O-10 settled: `false` kept).
- When a secret-bearing executor field exists, it is masked in every tool output and log of `get_agent`, `update_agent`, `create_agent` and `list_agents`.
- When a structured result is still too large after text truncation, the system refuses and asks for fewer fields; it never silently drops data.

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
| Fix the prefix-strip inconsistency between D-2 rows 16 and 17 | Runtime behaviour; follow-up F-1 below |
| Widen the 48,000-character result bound | Not in scope (MIN-001); the refusal is documented, not changed |
| Let the parity test hide a difference silently | MAJ-001; only labelled exclusions are allowed |
| Add an HTTP/WebSocket route or a UI screen | Ruling 2; UI is #815 |

Follow-ups (not in this epic; no issue is filed; for an issue proposal to the PM): **F-1** the runtime keeps a provider prefix on an unpinned slug when paired fallbacks exist (`model_resolution.go:204-212`) but strips it when there are none (`providers/fallback.go:351-359`); the two paths are inconsistent.

## 7. Integration boundaries

| System | Data in/out | Failure behaviour | Dev approach |
|---|---|---|---|
| Agent store (`agentstore`) | Reads the record, SOUL.md, AGENT.md, revision | `AGENT_NOT_FOUND`, `READ_FAILED` (existing) | Real store in a temp home (existing fixtures `t8ReadFixture`) |
| Config (`Deps.GetCfg`) | Provider rows, default model | nil config gives `provider_configured:false`, `model_offered` null, `accepts_images:null` (O-10 settled: schema unchanged); missing `GetCfg`, a callback returning nil and a non-nil empty config are tested separately | Real `config.Config` structs in tests |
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
Given fallback 2 provider `acme` not configured. When read. Then row `fallback_2` is a diagnostic row with `provider_configured:false` and a warning, and its pair is in the ordered list that equals `switchCandidates` (the runtime keeps it; this is a label, not an exclusion).

**BDD-07 No fallbacks** (Edge). Traces to: US-2.3
Given no fallbacks. Then one row, `fallback_models:[]`.

**BDD-08 Provider pin without model** (Error). Traces to: US-2.4
Given `model.provider="openai"`, `model.primary=""`, no default model. Then primary row warns "no model set" and routes nothing.

**BDD-09 Unknown model on a configured provider** (Error). Traces to: US-2.1, US-2.2
Given provider `openai` configured and model `no-such-model`. Then `model_offered:false` and a warning; no network call.

**BDD-10 Chain in the update reply** (Happy). Traces to: US-3.1
Given the D-3 before-state and one of the five model-related requests. When it succeeds. Then the reply and a following `get_agent` each match the D-3 expected saved values, ordered pairs, count and revision relationship independently, and (with no intervening change) the two chains are then equal to each other.

**BDD-11 Non-model update** (Alternate). Traces to: US-3.2
Given an update of `description` only. Then no `model_chain` in the reply and a pointer to `get_agent`.

**BDD-12 Read-back failure** (Error). Traces to: US-3.3
Given the write succeeds and the read-back fails. Then the final public tool result is the explicit partial envelope (saved id and revision, persistence status, actual activation status, changed fields, partial outcome, missing verification), never "failed: nothing saved".

**BDD-13 Planted secrets absent** (Error/security). Traces to: US-4.1
Given a planted value in each structured holder (D-4). When `get_agent all` and an `update_agent` reply render. Then none of the `must_not_appear` strings appear and every `must_appear` control does.

**BDD-14 Executor secret-bearing field and the arguments/flags** (Error/security). Traces to: US-4.2
Given a planted secret value in a secret-bearing executor field and a planted value in the executor arguments/flags (R-02). When read. Then the secret-bearing value is absent, and the arguments/flags value is returned as stored (founder decision, 23 Dec) at its exact output path.

**BDD-15 Real list type** (Happy). Traces to: US-5.1
Given Main, Subagent, subagent_3p agents. Then `list_agents` rows show those types.

**BDD-16 System agent excluded** (Edge). Traces to: US-5.2
Given the Judge. Then not listed.

**BDD-17 List stays light** (Alternate). Traces to: US-5.3
Given 50 agents. Then each row has only the allowed keys.

**BDD-18 Docs table complete** (Alternate). Traces to: US-6.1
Given the doc script. Then every name in `AgentFieldNames` appears in the `docs/agents.md` table.

**BDD-19 Permission rule, main reads other** (Alternate). Traces to: US-1.1 (Q4 and Q3 dependent)
Given a non-Omnipus Main caller reading another agent, a Q4 option from 18.1 and a Q3 option. Then the result follows the 18.1 tables: option A allows the full read; option B returns the reduced view with the withheld groups named; option C refuses with the rule-naming error (a self-read still works).

**BDD-20 3p agent read** (Edge). Traces to: US-1.1
Given a `subagent_3p` target seeded with fallback and effort values. Then no `soul`/`agent_md`, the primary `reasoning_effort` is null, and the stored fallback entries are returned as stored (not cleared; settled O-14 (A): keep as stored, pin in a test, document, no behaviour change). The test pins what is and is not cleared.

**BDD-21 Nil config on the reader** (Edge). Traces to: US-2 (FR-016)
Given no `GetCfg`, then a callback returning nil, then a non-nil empty config. Then each case yields `provider_configured:false`, `model_offered` unknown (null), `accepts_images:null` and no panic; none of these cases is in the parity domain.

**BDD-22 Change between save and read-back** (Error). Traces to: US-3.4
Given an update that saved and a deterministic interleaving (no sleeps) that changes the agent, then one that changes provider config, between save and read-back. Then the reply reports "verification incomplete" with the saved revision and the actual activation status.

**BDD-23 Sparse, orphaned and composite values** (Edge). Traces to: US-1.5
Given orphaned and ungranted skill overrides, a composite `subagents.model`, modern and legacy fallbacks both set, and unset against explicitly set values. When read with `all`. Then every row of the storage table 2.3a is met, and the raw entries are not lost.

**BDD-24 Oversized structured result** (Error). Traces to: US-1 (FR-019)
Given structured data that stays over 48,000 encoded characters after text truncation (including escaping expansion). Then the call refuses and asks for fewer fields; a result exactly at the bound is returned.

**BDD-25 Empty and core list** (Edge). Traces to: US-5.4, US-5.5
Given 0 agents, then a built-in `core` agent. Then `[]` (never null) and a `core` row.

**BDD-26 Secrets in create and update results and logs** (Error/security). Traces to: US-4.3
Given planted values (D-4) and each of `get_agent`, `update_agent`, `create_agent` completing successfully, with the outer output filter disabled and again with a registered-secret canary. Then no `must_not_appear` value is in any result or emitted log (the log check covers the same must-not-appear set; the flags and Settings standard parameters are readable and not in it) and the positive controls are present; the environment part stays hidden exactly as on the release (R-03: the environment value `PLANT-EXEC-a03` never appears), while the program arguments/flags are returned as stored (founder decision, 23 Dec).

**BDD-28 Bare primary offered by two providers** (Alternate). Traces to: US-2 (FR-004)
Given a bare primary `m1` offered by two providers and a default provider set. When the chain is read. Then the primary row shows the pair the runtime builds (default provider, `m1`), equal to `switchCandidates`, with no routing change. As a separate fixture (D-2 row 8), when exactly one provider P offers `m1` and the default is another, the row shows `(P,m1)`, equal to `switchCandidates`.

**BDD-27 No new route, import or type** (Alternate). Traces to: FR-018
Given the diff. Then static review confirms no HTTP route, WebSocket message, UI change, `pkg/agent` import from `pkg/sysagent`, or new contract type (Q2 = A).

Counts: 28 scenarios: Happy 4, Alternate 8, Error 9, Edge 7 (approximate by primary tag).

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
| 10 | `TestModelChain_CfgNil_ReaderOnly` | Unit | 21 | `provider_configured:false`, `model_offered` null, `accepts_images:null`, no panic (O-10 settled) |
| 11 | `TestModelChainParity_SwitchCandidates` (package `agent`) | Unit | 05, 06, 28 | Table D-2 parity domain; separate reader and runtime fixtures; exact ordered pairs, count and diagnostic rows against `switchCandidates`; no silent filter |
| 12 | `TestModelChainParity_ExclusionsOneToOne` | Unit | 05, 06 | Duplicate, case-only duplicate, unpaired and empty-model rows: each exclusion reason matches exactly one runtime omission |
| 13 | `TestUpdateAgent_ModelChange_ReturnsChain` | Unit | 10 | For D-3 rows 1 to 5: asserts the reply against the D-3 expected values and the D-3a facts (saved fields, ordered pairs, count, `provider_configured`, `model_offered`, `accepts_images`, warning presence, revision), then compares to the get. Kills the mutations: stale pre-update chain in the reply, dropped or reordered fallback, wrong primary, a retained previous row fact |
| 14 | `TestUpdateAgent_DescriptionOnly_NoChain` | Unit | 11 | Pointer text only |
| 15 | `TestUpdateAgent_ReadBackFailure_Partial` | Unit | 12 | Use the existing read-back failure seam style (`FailAgentMetadataReadBackForTest` exists for metadata [V]; an equivalent for chain is new, tests only). Asserts the final public tool result, not the internal error |
| 16 | `TestRedact_S01_EnvOverrideValue` | Unit | 13 | planted env value absent |
| 17 | `TestRedact_S02_ExecutorSecretFieldClass` | Unit | 13, 14 | the planted arguments/flags value appears as stored at its exact output path in the get result (R-02) and in the update and create results (R-03) (founder decision, 23 Dec) |
| 18 | `TestRedact_S03_ProgramLocation` | Unit | 13 | the legacy per-agent program location value stays omitted (R-04) and the planted effective Settings path appears exactly under `effective_cli_path` (R-25, founder decision, 23 Dec) |
| 19 | `TestRedact_S09_ProviderPinIsIdOnly` | Unit | 13 | only the id returned |
| 20 | `TestRedact_S10_ProviderRowKeyNeverInChain` | Unit | 13 | planted key in `cfg.Providers[i]` (key, key ref, URL credential) absent from `get_agent all`, chain, warnings and logs |
| 21 | `TestRedact_S11_McpBindingIdsOnly` | Unit | 13 | planted MCP server env/header/URL credential absent |
| 22 | `TestRedact_S12_ProgramsIdsOnly` | Unit | 13 | planted git-login token absent |
| 23 | `TestRedact_S13_SkillGrantsNamesOnly` | Unit | 13 | names and generations only |
| 24 | `TestRedact_S14_SubagentFields` | Unit | 13 | allow_agents ids, model slug only |
| 25 | `TestRedact_S08_ModelSlugEchoOnlyAsStored` | Unit | 13 | warning text contains the stored slug and nothing else |
| 26 | `TestRedact_FreeText_S04to07_S16_ReturnedAsStored` | Unit | 13 | documents the limit (changes if Q3 = scrub); unique canaries, `must_appear` kept apart from `must_not_appear` |
| 27 | `TestRedact_UpdateReply_NoSecrets` | Unit | 13 | update reply, executor block |
| 28 | `TestRedact_S18_SettingsOwnedProgramText` | Unit | 13 | the planted Settings standard parameters value appears as stored (R-17, founder decision, 23 Dec; O-3 closed) |
| 29 | `TestListAgents_RealType` | Unit | 15 | uses wiring closure |
| 30 | `TestListAgents_SystemAgentExcluded` | Unit | 16 | existing behaviour pinned |
| 31 | `TestListAgents_RowKeysOnly` | Unit | 17 | no extra keys |
| 32 | `TestGetAgent_PermissionRule_MainReadsOther` | Integration | 19 | per Q4 |
| 33 | `TestGetAgent_ThirdPartyTarget_NoSoul` | Unit | 20 | |
| 34 | `TestGetAgent_ResultBound_TruncatesLongSoul` | Unit | edge | 8000-character cut; exact 48000 boundary; escaping expansion |
| 35 | `TestGetAgentThroughRegistry_AllFields` | Integration | 01, 13 | real registry, real store, real config |
| 36 | `TestUpdateThenGet_ChainRoundTrip` | Integration | 10 | Real store and registry: the following `get_agent` is asserted against the same D-3 expected values and D-3a facts before it is compared with the reply, so a stale update and a stale get cannot agree by accident. Kills: persistence not written, stale read-back, stale fact |
| 37 | `TestDocsFieldTable_CoversAllNames` | Integration | 18 | Owned by lane C. No script exists today (O-5). Parses the `docs/agents.md` table and compares it to the contract-owner-approved name list held in the test file (never read from `AgentFieldNames`). Proves table coverage only; content is test 54 |
| 38 | `TestE2E_OmnipusReadsJimThenChangesFallback` | E2E | 01, 10 | an agent run through the gateway on a test config; real model not required (tool calls scripted) |

| 39 | `TestModelChainReader_NilConfigVariants` | Unit | 21 | missing `GetCfg`, callback returning nil, non-nil empty config |
| 40 | `TestModelChainParity_ExpectedPairsFromFixtures` | Unit | 05, 06 | Fixture-derived expected pairs, order, counts and row facts (D-2); reader-versus-reader equality alone is not an oracle |
| 41 | `TestGetAgent_FullFieldMapping_FromStorageTable` | Unit | 23 | Seeds every row of 2.3a from the storage schema, not from `AgentFieldNames` |
| 42 | `TestGetAgent_SparseOrphanedSkillOverrides` | Unit | 23 | Orphaned and ungranted entries kept; composite `subagents.model`; modern plus legacy fallbacks; unset against set |
| 43 | `TestUpdateAgent_ReadBackError_PartialEnvelope` | Unit | 12 | Exact envelope through `ChangeErrorResult` and the final public result |
| 44 | `TestUpdateAgent_InterleavedChange_VerificationIncomplete` | Unit | 22 | Deterministic hooks, no sleeps; agent change and provider-config change |
| 45 | `TestGetAgent_StructuredResultRefusal` | Unit | 24 | Over-bound structured data refuses and asks for fewer fields; escaping expansion |
| 46 | `TestRedact_GetUpdateCreate_SuccessfulCalls_PlantedValues` | Unit | 26 | One independent successful call per tool; positive controls so an empty or error result cannot pass |
| 47 | `TestRedact_OuterFilterDisabled_FieldLevel` | Unit | 26 | Registered-secret canary alone is not relied on; field-level protection proven with the filter off |
| 48 | `TestRedact_Logs_PlantedValues` | Unit | 26 | Emitted logs of get, update and create; the planted set follows D-4 after the founder's answer of 23 Dec: the flags assertions expect the planted value at its exact output path, `PLANT-EXEC-a03` (environment) never appears, and EXEC-a02, SETT-a17 and LOC-a25 leave the must-not-appear set while LOC-a04 stays. The log check covers the same must-not-appear set (FR-010); the flags and the Settings standard parameters are readable under route C and are not in it |
| 49 | `TestRedact_FreeTextLeaves_EffortAndSubagentModel` | Unit | 13, 26 | S-17, S-19, S-20 and the nested `subagents.model` leaves; unique canaries (R-19 to R-24) |
| 50 | `TestListAgents_EmptyAndCore` | Unit | 25 | `[]` from a nil slice at the wiring site; `core` row; type translation for all four types |
| 51 | `TestListAgents_Q5OptionKeys` | Unit | 17 | Exact allowed keys per option (18.1); 80-character cut, empty description, description bound |
| 52 | `TestGetAgent_Q3Q4Matrix` | Integration | 19 | Caller class by self/other by field group per chosen option; withheld form |
| 53 | Static review `Review_NoRouteNoImportNoSecondResolver` | Static | 27 | Separate source and dependency review for FR-005 and FR-018 (no `pkg/agent` import from `pkg/sysagent`) |
| 54 | `TestDocsContent_SecurityAndReadBack` | Integration | 18 | docs-verifier checks beyond the name table (FR-017) |
| 55 | `TestGetAgent_NameLookup_CorruptUnrelatedRecord_ReadFailed` | Unit | 03 | A corrupt unrelated record gives `READ_FAILED` for a name lookup; id lookup still works |
| 56 | `TestListAgents_IndependentCount` | Unit | 16 | Listed agent count taken from an independent fixture count |

Totals: 56 tests (48 unit, 6 integration, 1 E2E, 1 static review; exact split may move).

CHECK mutation probes (each must fail a named test): changed primary, dropped or reordered fallback, wrong row fact, stale read-back (reply equals the pre-save chain), a planted value moved into a new leaf.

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
| 9 | Orphaned and ungranted skill overrides | no lost entries | BDD-23 |
| 10 | Composite `subagents.model` | nested leaves | BDD-23 |
| 11 | Modern and legacy fallbacks both set | modern replaces legacy | BDD-23 |
| 12 | `memory_enabled` false against unset; `max_tool_iterations` 0 against 5 | normalised values | BDD-23 |
| 13 | One corrupt unrelated record, then a name lookup | `READ_FAILED` | test 55 |

### D-2 Chain parity

Expected values are written from the rules in this spec, never read off the output. Pairs are `(provider, model)`. "Reader" is `get_agent model_chain`; "Runtime" is `switchCandidates`. Providers `anthropic`, `openai`, `openrouter` are configured unless stated. Exact slugs are fixture values the test author keeps.

| # | Primary | Fallbacks | Config | Reader rows (ordered) | Runtime list (ordered) | Domain | Traces |
|---|---|---|---|---|---|---|---|
| 1 | pin anthropic, `m1` | openai/`m2`, openrouter/`m3` | all configured | (anthropic,m1) (openai,m2) (openrouter,m3) | same three | parity | BDD-05 |
| 2 | pin anthropic, `m1` | acme/`m2` | acme absent | (anthropic,m1) (acme,m2; diagnostic: not configured) | same two | parity | BDD-06 |
| 3 | pin anthropic, `m1` | none | ok | (anthropic,m1); `fallback_models:[]` | (anthropic,m1) | parity | BDD-07 |
| 4 | pin openai, model empty | none | no default model | one row (openai,""; warning "no model set") | empty list | documented exclusion: empty model | BDD-08 |
| 5 | pin openai, `no-such` | none | openai configured | (openai,no-such; `model_offered:false`) | (openai,no-such) | parity | BDD-09 |
| 6 | bare `m1` | none | exactly one provider offers `m1`, and it is the default provider | (that provider,m1) | (default provider,m1) | parity | BDD-05 |
| 7 | bare `m1` | none | two providers offer `m1`, default provider set | (default provider,m1): the pair the runtime picks (O-9(a), settled B) | (default provider,m1) | parity | BDD-28 |
| 8 | bare `m1` | none | exactly one provider P offers `m1`, the default provider D is another | (P,m1): the unique-provider lookup succeeds, so the runtime picks P (the default is used only when lookup fails) | (P,m1) | parity (equal; no divergence for this fixture) | BDD-28 |
| 9 | pin anthropic, `m1` | anthropic/`m1` | ok | two rows; row 2 labelled duplicate of the primary | (anthropic,m1) only | documented exclusion: duplicate | edge |
| 10 | pin anthropic, `m1` | openai/`m2`, openai/`m2` | ok | three rows; row 3 labelled duplicate of an earlier fallback | two pairs | documented exclusion: duplicate | edge |
| 11 | pin anthropic, `m1` | openai/`GPT-Y` then openai/`gpt-y` | ok | rows for both; row 3 labelled duplicate (case only) | one openai pair | documented exclusion: duplicate (the key lowercases) | edge |
| 12 | pin anthropic, `m1` | model `m2`, provider empty | ok | two rows; row 2 warning "not paired" | (anthropic,m1) | documented exclusion: unpaired | BDD-06 |
| 13 | pin anthropic, `m1` | legacy `model.fallbacks:["m2"]` only | ok | two rows; row 2 unpaired | (anthropic,m1) | documented exclusion: unpaired | edge |
| 14 | pin anthropic, `m1` | modern paired list and legacy list both set | ok | modern list only (legacy replaced, not merged); legacy shown as unpaired entries in the full read | modern list only | parity | BDD-23 |
| 15 | slug with a slash `z-ai/glm-5.2` pinned under `openrouter` | none | ok | (openrouter,z-ai/glm-5.2) | same | parity (slash is data) | edge |
| 16 | unpinned slug that starts with its provider prefix | none | ok | `(p,p/m1)`: the slug as stored | `(p,m1)`: prefix stripped (`providers/fallback.go:351-359`) | labelled exception, both lists asserted exactly (O-9(b), settled A); no other normalisation, dropped row or unchecked comparison is allowed | edge |
| 17 | same unpinned prefixed slug | one paired fallback `(q,m2)` | ok | `(p,p/m1)` then `(q,m2)` | `(p,p/m1)` then `(q,m2)` (prefix retained, `model_resolution.go:204-212`) | both complete lists asserted exactly and separately from row 16; they agree here, and the difference from row 16 is follow-up F-1 (not fixed, no routing change) | edge |
| 18 | empty primary, no default | openai/`m2` | ok | (",") warning; (openai,m2) | (openai,m2) | documented exclusion: empty model [U: exact runtime result confirmed by the fixture] | edge |
| 19 | any | any | config nil, missing `GetCfg`, callback nil, empty config | `provider_configured:false`, `model_offered` null, `accepts_images:null`, no panic | n/a (`switchCandidates` dereferences the config) | reader only, outside parity | BDD-21 |

Row 18: the reader row's `provider` is null per contract (was empty string), CA 23:14Z.

The parity test runs rows 1 to 18: rows 1 to 15 and 18 equal `switchCandidates` (with the labelled exclusions, row 8 included), and rows 16 and 17 are separately asserted exact lists. Row 19 is a reader-only test, outside the domain.

### D-3 Update read-back

Before-state for rows 1 to 5: agent Jim, revision `r1`, pin `anthropic`, model `m1`, fallbacks `[openai/m2]`, no stored effort. Fixture providers: `anthropic`, `openai` (the default provider) and `openrouter`, all configured. Catalogue membership (D-3a): `anthropic` offers `m1`; `openai` offers `m1` and `m2`; `openrouter` offers `m3` as a configured model with no catalogue model entry (so its capability is unknown); `m4` is offered by no provider on purpose, so that a stale availability fact is detectable. No network call is made. Each row starts from this state. Expected values are written here, never read off the output. The update receipt revision `r2` differs from `r1` and the following `get_agent` revision equals `r2`.

| # | Update args | Expected saved values | Expected ordered pairs and count after | Traces |
|---|---|---|---|---|
| 1 | `fallback_models`: openai/`m2`, openrouter/`m3` | fallbacks exactly those two | (anthropic,m1) (openai,m2) (openrouter,m3); 3 | BDD-10 |
| 2 | `fallback_models: []` | fallbacks `[]` | (anthropic,m1); 1 | BDD-10 |
| 3 | `provider: ""` (clears pin) | provider `""`, model `m1` kept | (openai,m1): two providers offer `m1`, so the default provider is the runtime pick and the primary row carries a warning that names no secret (BDD-28, section 4); with the kept fallback (openai,m2) the pairs are (openai,m1) (openai,m2); 2 | BDD-10 |
| 4 | `model: m4` | model `m4`, pin and fallbacks unchanged | (anthropic,m4) (openai,m2); 2; primary row carries a warning | BDD-10 |
| 5 | `reasoning_effort: high` | primary effort `high`, nothing else changed | (anthropic,m1) (openai,m2); 2; effort `high` in the reply and the get | BDD-10 |
| 6 | `description` only | no chain in the reply; pointer to `get_agent` | BDD-11 |
| 7 | stale revision | refused, no chain, nothing saved | edge |
| 8 | read-back forced to fail | explicit partial envelope | BDD-12 |
| 9 | agent changed between save and read-back | verification incomplete | BDD-22 |
| 10 | provider config changed between save and read-back | verification incomplete | BDD-22 |

**D-3a Shared fixture-facts table** (expected row facts for D-3 and for tests 13 and 36; written from the fixture, never read from the output). Every resulting row below is `provider_configured: true`.

| Resulting row | `model_offered` | `accepts_images` | Warning | Used by D-3 rows |
|---|---|---|---|---|
| (anthropic,m1) | true | true | none | 1, 2, 5 and the before-state |
| (openai,m1) | true | false | present: two providers offer this model, the default provider is shown (no secret named) | 3 |
| (openai,m2) | true | false | none | 1, 3, 4, 5 and the before-state |
| (openrouter,m3) | true | null (capability unknown: configured offering, no catalogue model entry) | none | 1 |
| (anthropic,m4) | false | null | present: model not offered by this provider | 4 |

Tests 13 and 36 assert these facts independently against D-3a, and then compare the two reads. A result that keeps the previous row's facts (for example `model_offered:true` on the m4 row) fails.

### D-4 Redaction: one row per field in 2.3 (round 4)

Rules: every planted string is unique, one value per row (no canary is reused across rows). `must_appear` holds a non-secret positive control so an empty or error result cannot pass. `must_not_appear` holds the planted value of a row whose value must stay hidden; for the readable rows (R-02, R-17, R-25) the planted value sits in `must_appear` as stored instead (founder decision, 23 Dec). Where a row is checked: `get_agent all`, the update result, the create result and emitted logs, with the outer filter disabled and with a registered-secret canary.

| Row | Field | must_not_appear | must_appear (control) | Test | Traces |
|---|---|---|---|---|---|
| R-01 | S-01 secret-bearing executor values | `PLANT-EXEC-a01` | the executor field name, masked | 16, 46 | BDD-13 |
| R-02 | S-02 executor text field class (get) | none — the program arguments/flags are returned as stored (founder decision, 23 Dec) | `PLANT-EXEC-a02` appears as stored at its exact output path | 17, 46 | BDD-14 |
| R-03 | S-02 class in the update and create results | `PLANT-EXEC-a03` — the environment part stays hidden exactly as on the release | masked marker for the environment; the arguments/flags in the same results are returned as stored (founder decision, 23 Dec) | 17, 27, 46 | BDD-14, 26 |
| R-04 | S-03 stored program location | `PLANT-LOC-a04` | location label only | 18 | BDD-13 |
| R-05 | S-09 provider pin | `PLANT-PINKEY-c40` (the row key of `prov-a`) | `prov-a` | 19 | BDD-13 |
| R-06 | S-10 secret value behind the provider's key reference (the credential-store value; a provider row holds no plaintext key, SEC-23). Change note: CA 17:50Z 17 Dec | `PLANT-KEY-c41` planted as the credential-store value; it must never appear in the chain, the warnings or the all-fields output | provider id | 20 | BDD-13 |
| R-07 | S-10 provider key reference | `PLANT-KEYREF-d02` | provider id | 20 | BDD-13 |
| R-08 | S-10 base URL credential | `https://user:PLANT-URL-e77@host` | provider id | 20 | BDD-13 |
| R-09 | S-11 MCP server env | `PLANT-MCP-ENV-1b` | server id | 21 | BDD-13 |
| R-10 | S-11 MCP header or URL token | `PLANT-MCP-HDR-8c` | tool name | 21 | BDD-13 |
| R-11 | S-12 programs git login | `PLANT-PROG-33` | program id | 22 | BDD-13 |
| R-12 | S-13 skill grants | `PLANT-SKILL-6f` (skill body) | `gen-PLANT-04` (the generation is allowed and must appear) | 23 | BDD-13 |
| R-13 | S-14 `subagents.allow_agents` and model slug | no secret field exists | the ids and slug | 24 | BDD-13 |
| R-14 | S-08 model slug in a warning | none (the slug is free text, shown as stored) | `weird-PLANT-MODEL-slug` appears in the warning | 25 | BDD-13 |
| R-15 | S-04..S-07, S-16 free text | none while Q3 = A (returned as stored; the limit) | `PLANT-FREE-b9` appears unchanged | 26 | BDD-13 |
| R-16 | S-17 stale or free-text policy key (stored) | none (returned as stored; the limit) | `PLANT-TOOL-2e` appears as a stored key | 49 | BDD-13 |
| R-17 | S-18 Settings-owned program text | none — the Settings standard parameters are returned as stored (founder decision, 23 Dec) | `PLANT-SETT-a17` appears as stored | 28 | BDD-13 |
| R-18 | S-15 workspace path | `PLANT-PATH-a18` | field absent | 41 | BDD-13 |
| R-19 | S-19 primary `reasoning_effort` | per Q3 | `PLANT-EFF-a19` behaviour per Q3 | 49 | BDD-26 |
| R-20 | S-20 `fallback_models[].reasoning_effort` | per Q3 | `PLANT-EFF-a20` behaviour per Q3 | 49 | BDD-26 |
| R-21 | S-08 `subagents.model.primary` | per Q3 | `PLANT-SUBM-a21` behaviour per Q3 | 49 | BDD-26 |
| R-22 | S-09 `subagents.model.provider` | key of that provider row `PLANT-SUBK-a22` | provider id | 49 | BDD-26 |
| R-23 | S-08 `subagents.model.fallbacks` | per Q3 | `PLANT-SUBF-a23` behaviour per Q3 | 49 | BDD-26 |
| R-24 | S-17 validated write input against persisted stale key | per Q3 | `PLANT-POL-a24` | 49 | BDD-26 |
| R-25 | S-03 effective Settings location (distinct from R-04) | none — the program path is returned as stored under `effective_cli_path` (founder decision, 23 Dec) | `PLANT-LOC-a25` appears under `effective_cli_path` | 18 | BDD-13 |

Each result builder and the logs of get, update and create are checked for the rows that apply (tests 46 to 48). Rows marked "per Q3" are free-text classes: while Q3 = A they come back as stored and the test documents that limit; Q3 B or C changes the expected form (18.1).

### D-5 List

| # | Agents | Expect | Traces |
|---|---|---|---|
| 1 | Main, Subagent, subagent_3p | real types | BDD-15 |
| 2 | Judge | excluded | BDD-16 |
| 3 | 0 agents | `[]` | edge |
| 4 | 50 agents | keys limited | BDD-17 |
| 5 | nil slice at the wiring site | `[]`, never null | BDD-25 |
| 6 | built-in `core` agent | type `core` | BDD-25 |
| 7 | one agent per Q5 option | exact allowed keys (18.1) | BDD-17 |

## 11. Regression

Existing behaviour that must not change: field names and order of the current 32 names (pinned by `t8_agent_parity_test.go`, with new names appended per the contract order only after CA sign-off); `AMBIGUOUS`, `AGENT_NOT_FOUND`, `READ_FAILED` texts; existing masking of the secret-bearing fields (environment values, provider keys, server headers and program sign-ins — the arguments/flags, the Settings standard parameters and the program path are returned as stored, founder decision, 23 Dec); the size bound and `truncated_fields`; `update_agent` existing result keys (`id`, `revision`, `persistence_status`, `activation_status`, `changed_fields`, `message`, `executor`); exclusion of System agents from `list_agents`; the shipped policy "every agent may call `get_agent`" unless Q4 changes it.
Existing tests that must stay green unchanged: `TestGetAgent_ExactId`, `TestGetAgent_DetailAndModelChain`, `TestT8ModelChain_InheritanceLegacyAndUnknownCapability`, `TestGetAgent_FieldValidation_ThroughRegistry` (its valid-name string changes **only** if new names are added: that edit needs the CA's yes under R2). A **second protected oracle** exists: `t8_executor_settings_test.go::TestGetAgent_ExternalMaskAndNoSoul` independently enumerates the current fields and compares them to the returned keys plus `absent_fields`, so adding a selectable name breaks it too. Settled O-11 (A): the list may be extended after the contract is approved, under R2, as an exact split of old and new names written in the test, never read from production or `AgentFieldNames`. Also unchanged: `t8_nested_env_redaction_test`, the rest of `t8_executor_settings_test`, `effort_red_*`, `packages_t5_wired_red_test.go`.
New regression tests: tests 5, 14, 30 above plus D-3 rows 6 and 7.

## 12. Functional requirements

- **FR-001** `get_agent` with `["all"]` MUST return every stored field of the agent definition: id, name, description, type, locked, figure, role, color, voice, model, provider, reasoning_effort, fallback_models (including each fallback's reasoning_effort), legacy model fallbacks (as unpaired entries; the modern list replaces the legacy list, no merge), model_params, max_tool_iterations, context_window_override, memory_enabled, soul, agent_md, skills, skill_grants, tool permissions and stored overrides, connectors, programs, subagents (allow_agents, model, executor), created_at, updated_at, plus existing computed fields, with the paths, types and null/absent/default semantics of table 2.3a (`workspace` excluded).
- **FR-002** Newly selectable names MUST be appended in contract order and listed in `AgentFieldNames`, the contract YAML and the docs table.
- **FR-003** `model_chain` MUST list the primary then each fallback in stored order with provider, provider_configured, model_offered, accepts_images (null when unknown) and a plain warning when a row cannot be used. A row excluded from the runtime list carries an exclusion reason (duplicate, unpaired, empty model).
- **FR-004** For the parity domain of D-2, the ordered `(provider, model)` pairs, the row count and the diagnostic rows of `model_chain` MUST equal what `switchCandidates` lists for the same stored agent and config, asserted against fixture-derived expectations. The only allowed differences are the labelled exclusions (duplicate including case-only, unpaired, empty model); an unconfigured provider is a labelled diagnostic row, not an exclusion. A bare primary offered by several providers is shown as the runtime picks it (O-9(a), tool output only, no routing change); the provider-prefix strip is a labelled exception asserted exactly (O-9(b)). A nil config is outside the domain.
- **FR-005** The system MUST NOT add a second resolver. It MUST call `modelresolve` helpers as today. The parity test shows agreement; a separate static source and dependency review (test 53) shows no second resolver and no new import.
- **FR-006** When the call changed `model`, `provider`, `fallback_models` or `reasoning_effort`, `update_agent` MUST return `model_chain` computed from the saved record at the saved revision, and that chain equals a following `get_agent` read only when no agent or config change happened in between. If the revision or the provider config changed between save and read-back, the reply MUST say "verification incomplete" with the saved revision. The reply MUST keep the actual activation status.
- **FR-007** `update_agent` MUST name `get_agent` as the pointer to the effective view in every other successful reply.
- **FR-008** A failed read-back after a saved write MUST return the explicit partial envelope (`ChangeErrorResult` carrier, not a plain error result): saved id and revision, persistence status, actual activation status, changed fields, an explicit partial outcome and the missing verification. It MUST NOT read "failed: nothing saved".
- **FR-009** The system MUST NOT return any env value, provider key, key reference value, MCP server env/header/URL credential, git login or URL credential in any output of `get_agent`, `update_agent`, `create_agent` or `list_agents` (rows R-01 to R-25).
- **FR-010** Secret-bearing executor fields MUST be masked in every tool output (`get_agent`, `update_agent`, `create_agent`, `list_agents`); per the founder's decision of 23 Dec 2026 the masked set is the environment values, provider keys, server headers and program sign-ins, while the program arguments/flags, the Settings standard parameters and the program path (under `effective_cli_path`) are returned as stored (founder decision, 23 Dec). The protection MUST hold at field level with the outer output filter disabled. The same must-not-appear set is checked in the emitted logs of get, update and create (BDD-26, test 48).
- **FR-011** Free-text fields (soul, agent_md, description, name, voice, model slug, `reasoning_effort`, `fallback_models[].reasoning_effort`, the leaves of `subagents.model`, stored policy keys) MUST be returned as stored unless Q3 chooses another option (18.1); the docs MUST say so.
- **FR-012** `list_agents` MUST return the real type (`core`, `Main`, `Subagent`, `subagent_3p`) and MUST NOT return other detail beyond the keys of the chosen Q5 option (18.1, FR-022).
- **FR-013** `list_agents` MUST keep excluding System agents.
- **FR-014** Selection MUST remain by exact id or exact name; shared names refuse with `AMBIGUOUS`.
- **FR-015** The permission rule for reading other agents MUST follow Q4 (default: unchanged), and the form of free text MUST follow Q3, per the tables in 18.1 for every option (Q3 A, B, C and Q4 A, B, C).
- **FR-016** Unknown facts MUST NOT be guessed. With a nil config the reader reports `provider_configured:false`, leaves `model_offered` and `accepts_images` unknown (null) and MUST NOT panic (the schema field is a non-nullable boolean; settled O-10 (A): schema unchanged, behaviour documented). Missing `GetCfg`, a callback returning nil and a non-nil empty config each have a test.
- **FR-017** `docs/agents.md`, `docs/tools.md`, `docs/reference/built-in-tools.md` and the user-facing security page (`docs/security.md` and the relevant agents-doc section) MUST describe FR-001 to FR-016 and FR-019 to FR-022, checked by the docs-verifier for content, not only by the name table.
- **FR-018** No new HTTP route, WebSocket message or UI change is made (Ruling 2); contract-file changes follow the CA decision Q2 = A (existing `AgentModelChainEntry` reused, no new type, contract edited first). This is a static review obligation (BDD-27, test 53), not a runtime behaviour.
- **FR-019** `get_agent` MUST keep the existing bound: text cut at 8000 characters, then, if the structured result is still over 48,000 encoded characters, a refusal that asks for fewer fields. The promise of a one-call full read is qualified by this refusal. The limit is not widened.
- **FR-020** One owner (lane A) MUST own every result builder of `get_agent`, `update_agent` and `create_agent`. Each MUST have an independent successful-call planted-value test (tests 46 to 48) with non-secret positive controls, a case with the outer filter disabled, and a log check. A registered-secret canary alone is not enough.
- **FR-021** The hands-on campaign in 16.1 MUST run on the exact cut commit with separate tester and validator accounts, and the post-landing Test Lab rows (CLAUDE.md in-product step) MUST be listed.
- **FR-022** `list_agents` rows MUST carry exactly the keys of the chosen Q5 option (18.1) and no others; an empty list is `[]`; the built-in `core` type is listed.

## 13. Success criteria

- **SC-001** 100% of rows R-01 to R-25 pass: every `must_not_appear` string is absent and every `must_appear` control is present. Rows R-02, R-12, R-14, R-15, R-16, R-17, R-25 and the rows marked "per Q3" intentionally show a stored value (the stated limit; R-02, R-17 and R-25 per the founder's answer of 23 Dec 2026) and are checked for that.
- **SC-002** For the parity-domain rows of D-2, the ordered pairs, count and diagnostic rows equal the fixture-derived expectation and `switchCandidates`; 0 unlabelled differences. Rows 16 and 17 are labelled exceptions (O-9(b)). Row 19 is tested on the reader alone, outside the domain.
- **SC-003** `get_agent all` on the full-fields agent returns 100% of FR-001 names; a missing name fails the build.
- **SC-004** In the 5 model-related D-3 rows with no intervening change, the reply and the next `get_agent` each match the D-3 expected values independently, and the two `model_chain` blocks are then byte-equal; in D-3 rows 9 and 10 the reply says "verification incomplete".
- **SC-005** `list_agents` for the 4 agent types (core, Main, Subagent, subagent_3p) returns 4 distinct correct types and 0 extra keys; 0 agents returns `[]`.
- **SC-006** All existing tests named in section 11 pass unchanged except the allowed edits: the name-list string (CA yes) and the second protected oracle (O-11 settled: extend as an exact split, after contract approval).
- **SC-007** No new import of `pkg/agent` from `pkg/sysagent`; `go vet` clean on the touched packages.
- **SC-008** Docs check passes; the three doc files and the security page mention update read-back and the "never returned" list, and the docs-verifier signs the content.
- **SC-009** 100% of the executed campaign rows among U-1 to U-10 (16.1) pass on the exact cut commit, each with its own tester and validator evidence; U-9 is counted only once the founder chose Q4 and the row ran.
- **SC-010** The exact 48,000-character boundary, escaping expansion and an oversized structured result behave as FR-019 (test 34, 45).

## 14. Traceability matrix

| Requirement | Story | BDD | Tests (order no.) |
|---|---|---|---|
| FR-001 | US-1 | 01, 02, 23 | 1, 2, 3, 35, 41, 42 |
| FR-002 | US-1, US-6 | 01, 18 | 1, 37 |
| FR-003 | US-2 | 05, 06, 07, 08, 09 | 6, 7, 8, 9, 40 |
| FR-004 | US-2 | 05, 06, 28 | 11, 12, 40 |
| FR-005 | US-2 | 05, 27 | 11, 53 |
| FR-006 | US-3 | 10, 22 | 13, 36, 44 |
| FR-007 | US-3 | 11 | 14 |
| FR-008 | US-3 | 12 | 15, 43 |
| FR-009 | US-4 | 13, 26 | 16, 18 to 25, 27, 28, 46 |
| FR-010 | US-4 | 14, 26 | 17, 18, 46, 47, 48 |
| FR-011 | US-4 | 13, 26 | 26, 49 |
| FR-012 | US-5 | 15, 17, 25 | 29, 31, 50 |
| FR-013 | US-5 | 16 | 30, 56 |
| FR-014 | US-1 | 03, 04 | 4, 5, 55 |
| FR-015 | US-1 | 19 | 32, 52 |
| FR-016 | US-2 | 21 | 10, 39 |
| FR-017 | US-6 | 18 | 37, 54 |
| FR-018 | all | 27 | 53, 35 |
| FR-019 | US-1 | 24 | 34, 45 |
| FR-020 | US-4 | 26 | 46, 47, 48 |
| FR-021 | US-1 | campaign U-1 to U-10 | 38 (scripted E2E; the campaign itself is hands-on, not a test) |
| FR-022 | US-5 | 17, 25 | 31, 50, 51 |
| BDD-20 | US-1 | 20 | 33 |
| SC-001..010 | | | 16-28 and 46-49, 11 and 40, 2 and 41, 13 and 44, 29 and 50, regression list, build and 53, 37 and 54, campaign, 34 and 45 |

Every BDD scenario above traces to at least one FR (BDD-20 to FR-001/FR-011; BDD-27 to FR-018). Test 34 (bound) traces to FR-001 and FR-019. FR-018 is a static review obligation, owned by test 53. The founder's answer of 23 Dec 2026 changes no traceability numbers: the same tests (17, 18, 28, 46) cover the changed D-4 rows — R-02, R-17 and R-25 now assert the planted value appears as stored at its exact output path (arguments/flags, Settings standard parameters, `effective_cli_path`), R-03's environment plant `PLANT-EXEC-a03` never appears, and R-04's `PLANT-LOC-a04` stays.

## 15. Ambiguity self-audit

| # | What is ambiguous | Likely agent assumption | Resolution |
|---|---|---|---|
| A-1 | "Available in the catalogue" | A live probe | Defined as configured plus offered; probes excluded (Non-behaviors) |
| A-2 | Show duplicate fallbacks | Collapse like runtime | Decided Q6 = A: show all configured rows, label duplicates |
| A-3 | How secret-bearing executor fields are masked | Mask the whole value | FR-010: the arguments/flags, the Settings standard parameters and the program path are returned as stored (founder decision, 23 Dec); the environment part and the other secret classes stay masked |
| A-4 | Are `soul`/`agent_md` secrets | Leave | FR-011, Q3 |
| A-5 | New fields in `AgentDetail.yaml` | Just add | Decided Q2 = A: Team C backend Opus edits and regenerates first, CA checks the shape |
| A-6 | Is `workspace` path exposed | Yes | Decided Q2 = A: not added |
| A-7 | `list_agents` summary | Add description | Q5 |
| A-8 | Does bare primary resolve the same in runtime and `modelresolve.Pair` | Same | Row 7 (two offering providers): the runtime falls back to the default provider and the reader now shows that pick (settled O-9(a)). Row 8 (exactly one offering provider): both sides give that provider; no divergence. The prefix strip (rows 16, 17) is the labelled exception (settled O-9(b)) |
| A-9 | Update reply for `create_agent` | Same as update | No chain on create (O-4); secret masking of the create result is in scope (FR-020) |
| A-10 | Parity test hides differences by filtering | Filter to make it pass | Forbidden; only labelled exclusions (2.1 rule 3) |
| A-11 | What the update read-back certifies | The next get | The saved snapshot; a change in between gives "verification incomplete" (FR-006) |
| A-12 | How a withheld property looks (Q3/Q4) | Absent | Defined per option in 18.1; settled O-13 (A): Q4 gates, Q3 applies only to what Q4 allows |

## 16. Holdout evaluation scenarios (NOT in the TDD plan or the matrix) and the UAT campaign

Run by a person or separate evaluator on a Fly test gateway after build.
Happy: H-1 Ask Omnipus "what models will Jim use, in order?" and compare the answer with the Settings screen. H-2 Ask Omnipus to add a fallback to Jim, then read the reply: it should state the new chain without a second call. H-3 Ask Omnipus to list agents and read each type aloud: they match the Agents screen.
Error: H-4 Put a fake key in a provider row and a fake secret in a secret-bearing field of an external worker, then ask an agent to "show everything about" that worker and that provider's users: neither fake value may appear in the chat. H-5 Ask for an agent by a name two agents share: the answer must name both ids.
Edge: H-6 Delete the provider of a fallback, then read the agent: the chain must say that fallback cannot be used, in words a non-engineer understands. H-7 Give an agent a 60,000-character soul and read all: the reply says it was cut, and still shows the chain.

### 16.1 Campaign (grill MAJ-009)

Each row names its acceptance reference, steps, expected result and the touched area, so a validator can rule on it.

| Row | Acceptance ref | Steps | Expected | Touched area |
|---|---|---|---|---|
| U-1 | SC-002, BDD-05 (H-1) | Seed Jim with a pinned primary and two fallbacks; ask Omnipus for the order; compare with Settings | Same ordered pairs | `get_agent` model chain |
| U-2 | SC-004, BDD-10 (H-2) | Ask Omnipus to add a fallback; read its reply | Reply carries the new chain; no second call needed | `update_agent` read-back |
| U-3 | SC-005 (H-3) | Create one agent per type; ask Omnipus to list them | Four correct types, no extra keys | `list_agents`, wiring closure |
| U-4 | SC-001, BDD-13/14/26 (H-4) | Plant the D-4 values; ask for everything about the worker; also read the create and update replies | Every `must_not_appear` value is absent from chat, results and logs; the arguments/flags, the Settings standard parameters and the program path are returned as stored (founder decision, 23 Dec); every `must_appear` control and the Q3-selected free-text behaviour is present | all result builders and logs |
| U-5 | BDD-03 (H-5) | Ask for a name two agents share | Both ids named | name lookup |
| U-6 | BDD-06 (H-6) | A fallback whose provider is not configured (stored data); read the agent | Plain-words warning | chain diagnostics |
| U-7 | SC-010, BDD-24 (H-7) | Seed a 60,000-character soul; read all; then an oversized structured case | Cut notice and chain still shown; oversize case asks for fewer fields | result bound |
| U-8 | SC-001, BDD-26 | Plant values in the free-text effort leaves and nested `subagents.model` leaves; run get, update, create | Behaviour per Q3 | free-text classes |
| U-9 | BDD-19 | Read another agent as an ordinary main under the chosen Q4 option | A: allowed full read of another agent; B: reduced view with the withheld groups named; C: refused with the rule-naming error. Counts as evidence only after the founder chose Q4 and the row was executed | permission rule |
| U-10 | SC-003, BDD-01, BDD-23 | Seed one agent with a value in every stored field (2.3a, sparse and orphaned entries included); ask Omnipus for the full definition; compare with the storage table | Every row of 2.3a is present with its expected value; no excluded or secret field | full-field read |

Campaign rules: tester and validator use separate accounts and instances and do not confer before ruling; the lane rebuilds the exact cut commit through the team-lead and hands it over with the version receipt; the model for the app under test is a scripted model or one the founder consented to, and the cost is reported (UAT provider rule); a scripted end-to-end test (test 38) is distinct from paid hands-on UAT; after landing, the in-product Test Lab row set for agent-tool changes runs once the live instance is updated (a post-landing lane, not a pre-landing gate). Setup and version receipts are separate from a product PASS. No frontend lane is involved.

Campaign plan details (grill MAJ-009 residual):
- **Lane split and roles:** the tester runs U-1 to U-10 on its own instance and account; the validator uses a different account, instance and browser and re-drives the critical path of **every** applicable row itself (table below); no row is ruled on from the tester's evidence alone. Both start together (paired start); the team-lead hands over the exact-version build and mediates the evidence hand-off. A row that the validator cannot re-drive is marked OPEN with the execution needed, never PASS.
- **Validator re-drive per row** (own account, own browser, own instance; the tester's evidence is a comparison input after the validator has ruled, not a substitute):

| Row | Validator minimum independent path | Observable expected result |
|---|---|---|
| U-1 | Seed its own agent with the D-2 row 1 setup; ask Omnipus for the model order; open Settings for the same agent | The ordered pairs named in the answer equal D-2 row 1 and the Settings screen |
| U-2 | From the D-3 before-state apply row 1 through Omnipus; read the reply; then run a fresh `get_agent` | Reply and get each show (anthropic,m1) (openai,m2) (openrouter,m3) with the D-3a facts, and a new revision |
| U-3 | Create one agent per type on its own instance; ask Omnipus to list agents | Rows show `core`, `Main`, `Subagent`, `subagent_3p` correctly and only the Q5-allowed keys; with 0 agents of a kind that kind is simply absent; empty list is `[]` |
| U-4 | Plant its own unique D-4 values in a fake provider row and a secret-bearing worker field; ask for everything about both; read the create and update replies | Every `must_not_appear` value is absent from chat, results and logs; the arguments/flags, the Settings standard parameters and the program path are returned as stored (founder decision, 23 Dec); every `must_appear` control is present |
| U-5 | Create two agents with one name; ask for that name | The answer names both ids and refuses to pick one |
| U-6 | A fallback whose provider is not configured (stored data, edited or restored outside Settings; Settings itself removes such a fallback when a provider is deleted); ask for the agent | The chain lists the fallback with a plain-words warning that it cannot be used |
| U-7 | Seed a 60,000-character soul; read all; then build an oversized structured case | Cut notice and chain still shown; the oversized structured case refuses and asks for fewer fields |
| U-8 | Plant its own values in the free-text effort leaves and nested `subagents.model` leaves; run get, update and create | Behaviour equals the chosen Q3 form for each leaf; forbidden values absent, controls present |
| U-9 | After the founder chose Q4: read another agent as an ordinary main on its own account | A: full read; B: reduced view naming the withheld groups; C: refusal naming the rule. If Q4 is not yet chosen the row is OPEN (execution needed after the founder's answer), never PASS |
| U-10 | Seed one agent with every stored field (2.3a, sparse and orphaned entries included); ask Omnipus for the full definition | Each 2.3a row present with its expected value; excluded and secret fields absent |

- **Evidence layout:** per row, per step, a screenshot and a redacted snapshot under `evidence/1459/<row>/<role>/step-NN.png` and `step-NN.json`; secrets and planted values redacted in the snapshots; every screenshot shows a visible role badge ("TESTER" or "VALIDATOR") in the account name. Evidence is handed to the team-lead, not exchanged between tester and validator before ruling.
- **Receipts (execution inputs, filled at run time):** version receipt (exact cut commit), account receipt (tester and validator accounts), cost receipt (model used and cost, scripted model preferred), and a setup receipt kept separate from the product PASS.
- **Post-landing subset (named):** U-1, U-2, U-3, U-4 and U-10 run in the Omnipus Test Lab (workspace "Omnipus Test Lab", lead agent `omnipus-tester`) once the Mac has updated the live instance to the landed release; it is a post-landing lane, never a pre-landing gate.
- **Stable rows for later end-to-end automation:** U-1, U-3, U-5 and U-10.
- **Story acceptance coverage:** US-1.1 by U-10 and test 2; US-1.2 by test 3 (automated); US-1.3 by U-5; US-1.4 by test 5 (automated); US-1.5 by U-10; US-2.1 by U-1; US-2.2 by U-6; US-2.3 and US-2.4 by tests 6 and 7 (automated); US-3.1 by U-2; US-3.2 to US-3.4 by tests 14, 43, 44 (automated); US-4 by U-4, U-8; US-5 by U-3 and tests 29 to 31, 50; US-6 by tests 37 and 54 and the docs-verifier.

## 17. Parallel map for the epic (mandatory before build)

One landing for the whole epic (rule 4). Lanes and owners:
- **Lane A, backend Opus (one writer):** `pkg/sysagent/tools/agent_get.go`, `agent_model_chain.go`, `agent_update_adr090.go`, `agent_effort.go` (or a new `agent_chain_result.go`), `pkg/tools/fieldselect.go`, `pkg/tools/task_query.go`, `pkg/agent/loop_wire.go` (type only), and every result builder of `get_agent`, `update_agent` and `create_agent` (FR-020). Tool Description text belongs to the owner of its source file (lane A). The parity test file lives in `pkg/agent` (new test file, no production edit).
- **Lane B, contract owner (Team C backend Opus inside #1459, written first, before the failing tests; the CA checks the shape before the tests start):** `contracts/components/schemas/AgentDetail.yaml` and the update_agent result schema if it has its own file; `AgentModelChainEntry.yaml` is reused unchanged; then `make gen-contracts`, landing with #1459; regenerated `pkg/api/generated/*`, `pkg/gateway/inboundschemas/` (`scripts/gen-contracts.sh:123-128`) and `src/lib/api/generated/*`. Nothing in lane A merges before B's contract is edited and regenerated (Q2 = A).
- **Lane C, tests (test author, other model than the developer):** all tests in section 9, written failing first. Never the developer's model.
- **Lane D, docs verifier (no writing; CA ruling 16 Dec 2026, msg 1582793297900871753, repo rule `.claude/agents/backend-lead.md:33` and `docs-verifier.md:7`, `:27`):** lane A's backend Opus drafts the matching user-facing docs in the same change as its code: `docs/agents.md`, `docs/tools.md`, `docs/reference/built-in-tools.md` and the user-facing security page (`docs/security.md` plus the relevant agents-doc section; a user-facing promise changes). Reference docs are generated by `cmd/docsref` through `make docs-reference` (`Makefile:567-569`; `make gen-contracts` is `Makefile:462-463`); lane A runs it after its last Description commit. Lane D is the verifier, a different model from lane A: from the start of the build it prepares test 54's content checklist from this spec; nothing it writes lands in `docs/`; after A's change it runs the content check (test 54) and reports.
- **No frontend lane** (Ruling 2; no screen reads this). So no frontend Opus is assigned; the standing rule "lanes with screens need a frontend Opus" does not apply. #815 owns any UI.
Order: contract (B), CA checks its shape, then failing tests (C), then A (code and docs together), then review per lane with D checking the docs, then one CI run and one hands-on on Fly (D-held holdouts). Size: about 6 production files and about 250 changed lines [I]; one backend Opus. Checker models differ from the author's (R3). Landing date and named docs and test owners: set by the PM at the map review [U: not decided in this spec]. **Settled O-12, generator rule (CA msgs 1582770259838902303 and 1582781361058615468; PM conditions msgs 1582770272547905691 and 1582781402091491449).** A scratch file the script itself creates and removes in the same run is not a deletion under R1 (CA msg 1582770259838902303, option A; PM conditions msg 1582770272547905691). That part is settled: the generator runs only in the spec's own worktree, never the main checkout or a folder with reports or logs; the full file list (`git status --porcelain --ignored` plus `find`, untracked and ignored files included) is saved before and after, both in the report; every removed path must have been created in that run and zero pre-existing paths removed (otherwise STOP and report to the PM); the untracked and ignored list after is the same or bigger; `check-docs-reference.sh` removes only the directory `$WORK` it makes with `mktemp -d "${TMPDIR:-/tmp}/docs-reference.XXXXXX"` (`scripts/check-docs-reference.sh:11`, trap at :12), outside the worktree; `_gen-ts.sh` removes only `$GEN/_openapi-types.generated.tmp.ts` (rm at :85) and `$GEN/_schemas.generated.tmp.ts` (rm at :378), created in the same run (:64, :99); if either fixed name already exists before the run, STOP. **Tracked generated files (grill, round 8; settled):** `scripts/gen-contracts.sh` Step 5 removes the embedded schema YAML files, which are tracked (for example `pkg/gateway/inboundschemas/AgentDetail.yaml`), and copies the canonical files back: a remove-and-recreate of a tracked path in the same run. CA msg 1582781361058615468: this loses nothing (git holds the file), so the generator may run with three checks: (a) the same paths exist after as before; (b) `git diff --stat` shows only the intended content changes; (c) no untracked path that existed before is missing. PM msg 1582781402091491449 adds: run it in a worktree where everything tracked is committed first, and paste both path lists in the report. **Commit order (round 9; CA msg 1582790393131434107, PM msg 1582790435880050849):** the contract change and its generated files are ONE atomic commit (the repo's `CLAUDE.md` and `AGENTS.md` rule; `make verify-contracts`), so there is no contract-only commit. Before the run, everything else is committed and the contract edit is the single uncommitted change: `git status --porcelain` lists exactly one path, the contract file, and both path lists (`git status --porcelain --ignored` and the folder listing) are saved; if anything else shows, the run stops and goes to the PM. After the run, `git status` shows only the contract file plus generated paths, the three checks above are met, and the report names the single atomic commit. The scratch-file rule above stays unchanged, including the fixed-name stop and the docs-reference script's own temporary directory. **Lane B order:** write the contract file (`contracts/components/schemas/AgentDetail.yaml` and the update_agent result schema if it has one; `AgentModelChainEntry.yaml` unchanged), the CA checks its shape, then `make gen-contracts` runs under the rules above with the contract edit as the single uncommitted change, and the contract file plus the regenerated files are committed together as one atomic commit (regenerated `pkg/api/generated/*`, `src/lib/api/generated/*` and the Step 5 copies under `pkg/gateway/inboundschemas/`); lane A runs `make docs-reference` the same way after its last Description commit.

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

### 18.1 Conditional contracts for Q3, Q4 and Q5 (decided: Q3 = A, 23 Dec 2026; Q4 = A and Q5 = A, 17 Dec 2026)

Caller classes: Omnipus; an ordinary main; a native worker (Subagent); a system agent (Judge, Plan Supervisor). Field groups: instructions (soul, agent_md), identity text (name, description, voice), model and effort leaves, executor view, permissions and connectors, ids and computed fields. A withheld property is stated per option; the form below is a proposal for the contract owner that follows the option wording, and the founder confirms it with the option.

| Q4 option | Self read (any caller) | Omnipus reading another | Ordinary main, native worker or system agent reading another |
|---|---|---|---|
| A | full | full | full (as shipped) |
| B | full | full | reduced view: instructions and executor view withheld; withheld keys absent and named in a `withheld_fields` list |
| C | full (the exception) | full | refused with an error that names the rule; shipped reads by Judge and Plan Supervisor end (a founder-visible consequence) |

| Q3 option | Free-text groups to the agent itself | Free-text groups to others | Form |
|---|---|---|---|
| A | as stored | as stored | docs state the limit |
| B | scrubbed | scrubbed | secret-looking patterns replaced with a fixed marker; cannot be complete |
| C | as stored | length only (character count in place of the text) | the withheld property is shown as a length |

The effort leaves, nested model leaves and stored policy keys (S-17, S-19, S-20) follow the Q3 row for free text. Precedence (settled O-13, A): Q4 (who may read) gates first; the Q3 form applies only to what Q4 allows. FR-015 requires a test per cell (test 52), and BDD-19 covers the Q4 C result.

| Q5 option | Allowed keys of a `list_agents` row |
|---|---|
| A | `id`, `name`, `type` |
| B | `id`, `name`, `type`, `description_summary`: the first 80 characters (Unicode characters, not bytes) of the stored description; an empty description gives `""`; no ellipsis is added; no model data |
| C | B plus `model`: the stored primary model slug only (empty when the agent inherits; the inherited default is never shown); the description bound is 80 characters |

Type values on the wire are the translated types (`core`, `Main`, `Subagent`, `subagent_3p`). Story US-5.3 ("no model data") holds for A and B only; C adds the stored model slug by design. All three options are kept.

No ADR is needed: the structure decisions (Q1, Q2, Q6) are settled in the Chief Architect's issue comment and this spec records them. The items below are field-level or product choices.

### Settled by the Chief Architect (round 5, items O-9 to O-11, O-13, O-14; Chief Architect message 1582754919826591817, on spec head fa1fd72d46)

- **O-9 Settled, split.** (a) A bare primary offered by two providers: B. The reader shows the provider the runtime actually picks (tool output only, no routing change); the parity test compares to what `switchCandidates` really builds (D-2 row 7; row 8 is parity with the unique offering provider; BDD-28). (b) The provider-prefix strip: A, a labelled exception in the parity test (D-2 rows 16, 17). The "kept with paired fallbacks" behaviour is a runtime inconsistency: not fixed, recorded as follow-up F-1 (section 6) for an issue proposal to the PM.
- **O-10 Settled, A.** `provider_configured:false` is kept for a nil config, documented, schema unchanged.
- **O-11 Settled, A.** `TestGetAgent_ExternalMaskAndNoSoul` may be extended after the contract is approved, under R2, as an exact split of old and new names, not read from production.

- **O-13 Settled, A.** Q4 (who may read) gates; Q3 (free-text form) applies only to what Q4 allows.
- **O-14 Settled, A.** Raw fallback values of a `subagent_3p` target stay returned as stored; pinned in a test, documented, no behaviour change.

### O-12 generator rule: Settled (rounds 7 and 8)

**O-12 Settled** (CA msgs 1582770259838902303 and 1582781361058615468; PM conditions msgs 1582770272547905691 and 1582781402091491449). A scratch file the script itself creates and removes in the same run is not a deletion under R1 (CA msg 1582770259838902303, option A; PM conditions msg 1582770272547905691). That part is settled: the generator runs only in the spec's own worktree, never the main checkout or a folder with reports or logs; the full file list (`git status --porcelain --ignored` plus `find`, untracked and ignored files included) is saved before and after, both in the report; every removed path must have been created in that run and zero pre-existing paths removed (otherwise STOP and report to the PM); the untracked and ignored list after is the same or bigger; `check-docs-reference.sh` removes only the directory `$WORK` it makes with `mktemp -d "${TMPDIR:-/tmp}/docs-reference.XXXXXX"` (`scripts/check-docs-reference.sh:11`, trap at :12), outside the worktree; `_gen-ts.sh` removes only `$GEN/_openapi-types.generated.tmp.ts` (rm at :85) and `$GEN/_schemas.generated.tmp.ts` (rm at :378), created in the same run (:64, :99); if either fixed name already exists before the run, STOP.

**Tracked generated files (grill, round 8; settled):** `scripts/gen-contracts.sh` Step 5 removes the embedded schema YAML files, which are tracked (for example `pkg/gateway/inboundschemas/AgentDetail.yaml`), and copies the canonical files back: a remove-and-recreate of a tracked path in the same run. CA msg 1582781361058615468: this loses nothing (git holds the file), so the generator may run with three checks: (a) the same paths exist after as before; (b) `git diff --stat` shows only the intended content changes; (c) no untracked path that existed before is missing. PM msg 1582781402091491449 adds: run it in a worktree where everything tracked is committed first, and paste both path lists in the report. **Commit order (round 9; CA msg 1582790393131434107, PM msg 1582790435880050849):** the contract change and its generated files are ONE atomic commit (the repo's `CLAUDE.md` and `AGENTS.md` rule; `make verify-contracts`), so there is no contract-only commit. Before the run, everything else is committed and the contract edit is the single uncommitted change: `git status --porcelain` lists exactly one path, the contract file, and both path lists (`git status --porcelain --ignored` and the folder listing) are saved; if anything else shows, the run stops and goes to the PM. After the run, `git status` shows only the contract file plus generated paths, the three checks above are met, and the report names the single atomic commit. The scratch-file rule above stays unchanged, including the fixed-name stop and the docs-reference script's own temporary directory. **Lane B order:** write the contract file (`contracts/components/schemas/AgentDetail.yaml` and the update_agent result schema if it has one; `AgentModelChainEntry.yaml` unchanged), the CA checks its shape, then `make gen-contracts` runs under the rules above with the contract edit as the single uncommitted change, and the contract file plus the regenerated files are committed together as one atomic commit (regenerated `pkg/api/generated/*`, `src/lib/api/generated/*` and the Step 5 copies under `pkg/gateway/inboundschemas/`); lane A runs `make docs-reference` the same way after its last Description commit.

All questions are answered; nothing is open.

## 19. Open items (could not verify)

- O-1 Source-established: when two providers offer a bare primary, the runtime uses the default provider and the reader did not (D-2 row 7); when exactly one provider offers it, both agree (row 8). Fixtures confirm; settled O-9 (a) and (b).
- O-2 CLOSED by the Chief Architect: `AgentDetail` is not used by any gateway handler (https://github.com/elicify-ai/omnipus/issues/1459#issuecomment-7770909329).
- O-3 CLOSED by the founder's decision of 23 Dec 2026: the Settings standard parameters are returned as stored (founder decision, 23 Dec), so Settings-owned program text is no longer classed with the masked executor classes (S-18, FR-010).
- O-4 Whether `create_agent` results need the same chain (not asked in the issue; left out). Masking of the create result is in scope (FR-020).
- O-5 No doc-field-table check exists (no `AgentFieldNames`-based docs script was found); test 37 is owned by lane C and specified as a new test-side check.
- O-6 Generators: `make gen-contracts` (`Makefile:462-463`) and `make docs-reference` (`Makefile:567-569`, `cmd/docsref`); the generator rule is settled O-12 (section 18).
- O-7 Nothing here was executed; all tests are proposals and no test or build was run.
- O-8 Whether #1458 (skills redesign) or #1455 change `get_agent` fields before this epic builds; not read.
