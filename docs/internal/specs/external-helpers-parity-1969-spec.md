# Feature Spec — Epic #1969: same user experience for Claude Code, Codex and OpenCode helpers (draft v8)

**Created**: 2026-12-23, after four independent re-check rounds (the last one
returned no build-blocking finding), the decision round of 23 Dec 2026 (the
founder's three answers, §15, and the CA's resolved questions Q4/Q6/Q9/Q10,
§14 — §20 lists every change this round made and what it removed), and spec
round 6 the same day (Q1 and Q3 answered, the founder's stopped-text answer,
the OpenCode shared-database row, the WP-A recordings marked DONE — §21), and
spec round 7 the same day (the round-6 checker's four Check-B findings
applied, and Q2 closed by the CA ruling of 14:29Z — §22), and spec round 8
the same day (the CA's fits applied: the FR-B5 turn-counter contract
decided, one sandbox function for the Codex builders, the Codex recordings
marked existent, Status Approved — §23).
Status: Approved
Approved: CA fits 23 Dec 2026 (comment on the epic) after round 8
Provenance note (lead, after the round-4 re-check WARN R4-W02): "this round"
below means the round of the receipt it cites. The open-PR sweep ("23 open
PRs", only #1343 touches the two ErrorFrame schema files) was made in round 3
and carried into round 4 without a rerun by the author; the independent
checker reran it in round 4 and reproduced it (report
the round-4 re-check report (coordination repo)). Source facts were read at
`cebd684781a35702428e7639c1fd28f765d76dca`. Re-check the PR sweep at kickoff.
Explanation: every load-bearing code claim below was re-verified at worktree
the release head `cebd684781a35702428e7639c1fd28f765d76dca`
(= `origin/release/v0.1.1`) during this round; §18 lists round 3's changes to
v2 finding by finding, §19 lists round 4's changes to v3b the same way —
what changed, what was checked and what was rejected. Certainty labels:
**Verified** (I ran or read it, with file:line or command), **Inferred**
(logical, confidence stated), **Unknown** (the capture that settles it is
named). No PASS is claimed anywhere. The CA rulings are applied, not
re-opened; every ruling's code premise was re-verified here, including the
checker's reverse-order counterexample (round 3) and the
canonical-history-first counterexample (round 4), which are pinned
constraints on the decided design (FR-H5).

---

## 0. How to read this draft

- Requirements are numbered `FR-<WP><n>` (WP = work-package letter). Each FR
  names the files it touches and the evidence it stands on. §12 gives every
  one of the 57 FRs a BDD scenario and a test/hands-on/audit row; rows whose
  verification is an audit (documentation, process, evidence receipts) are
  labelled **audit-oracle** and name the concrete audit check — that is the
  accepted verification for those FRs, stated per row, not a silently
  missing product test.
- Anything that a real-stream capture must settle first is written as the
  **decision procedure**, not as guessed content. No wording, flag name or
  stream shape is invented: where the map or epic says "from captures", the
  FR says which capture and what happens if the capture cannot be produced.
- §5 lists where this draft **corrects the map**; §18 lists where round 3
  corrects v2 (checker findings R2-F01–R2-F09 — every one re-verified against
  the code at `cebd684` and accepted; none rejected); §19 lists where round 4
  corrects v3b (checker findings R3-F01–R3-F07 — every one re-verified against
  the code at `cebd684` and accepted; none rejected); §20 lists what the
  decision round of 23 Dec 2026 changed (the founder's three answers and the
  CA's resolved questions applied — what was removed and why); §21 lists what
  round 6 changed the same day (Q1/Q3 answered, the founder's stopped-text
  answer, the OpenCode shared-database row, WP-A's recordings DONE); §22
  lists what round 7 changed the same day (the round-6 checker's four
  findings applied, Q2 closed per the CA ruling of 14:29Z); §23 lists what
  round 8 changed the same day (the CA's fits: the FR-B5 turn-counter
  contract decided, one sandbox function for the Codex builders, the Codex
  recordings marked existent, Status Approved). v1's
  findings and their round-2 disposition remain recorded in v2's §18,
  untouched.

## 1. Problem statement

A person delegating work to an external command-line helper must see the same
things regardless of which program (Claude Code, Codex, OpenCode) runs it:

1. **The answer once.** Claude repeats it today (G1); a task-run chat repeats
   it after a reload on old builds (G17 — already fixed, §5.1).
2. **Tool activity while it happens.** Codex shows none (G2), Claude shows
   neither live calls nor outcomes (G3, G11) and may drop the text written
   before a call (G13).
3. **The same typed failure notice for the same failure.** Structured fields
   the programs already send are ignored (G7) and Codex's out-of-credit
   wording is misclassified (G8).
4. **A working turn limit.** Claude's own `error_max_turns` ends as a reported
   success (G4); its count basis stops helpers early (G14 — the basis is now
   decided: count each assistant message.id once, Q3 answered, FR-B5); Codex's cap
   counts `turn.completed` events (`driver_codex.go:422-443` — how many a
   real run emits is **Unknown until the FR-A2 capture**: the epic says one
   per run, the driver's own M4 comment says one per turn, `:421-426`;
   FR-C2's redesign counts tool items instead, so the answer changes only the
   baseline statement, not the fix) and has never been observed to fire (G5).
5. **The same chat behaviours.** Continue a finished helper (G15 — refused
   today once the in-memory driver is gone), saved refusals that survive a
   reconnect without duplicating or corrupting a streaming answer (G19),
   task-run chats a person can talk to while the CLI runs (G16, H3), and
   save-failure handling on every path that can lose history (H2's warning;
   H1 closed by the founder's §15.2 answer — a stopped helper's parent notice
   carries nothing about missing messages; the wording is answered — today's
   sentence stays, founder 13:41Z, §15.2).
6. **Two founder scope additions.** Each program's hard-coded permission
   bypass was revisited (scope 1 — decided: Codex unchanged, OpenCode moves to
   its documented non-interactive mechanism, Claude stays exactly as today,
   §15.1), and screens show only options a third-party
   helper can actually use (scope 2: Personality/Memory hidden, no stored tool
   policies — including none **created and stored** today, see FR-F3 — and a
   sweep of every other screen).

Out of scope (differences the programs force; epic): OpenCode's ~2 s follow-up
queueing window, Codex's own workspace sandbox (#488), OpenCode's
`provider/model` name requirement (documented at `docs/agents.md:383`), and
word-by-word streaming.

## 2. Glossary

| Term | Meaning |
|---|---|
| helper / 3p agent | A `subagent_3p` worker whose executor is an external CLI (Claude Code, Codex, OpenCode) |
| driver | `pkg/agent/runner/driver_{claude,codex,opencode}.go` — spawns the CLI, parses its stream into RunEvents |
| typed notice | A catalogue sentence from `pkg/agent/cli_failure_kinds.go::classifyCLIFailure` (e.g. turn limit, needs sign-in, out of credit) |
| holder | The in-memory retained driver of a live/finished external run (`pkg/agent/external_run_session.go`) |
| `cli_resume` | New internal, persisted `{program, conversation_id}` pair (WP-G); never a wire field |
| policy-free | A subagent_3p record whose persisted state carries no per-agent tool-policy map at all (FR-F3: `Tools` absent) |
| person's entry id | The saved transcript id of the message the refusal answers (`ErrorPayload.RefusedInputEntryID`, `pkg/agent/events.go:753-757`) — feeds the `client_message_id` lookup |
| refusal row id | The saved transcript id of the refusal row `AppendSessionRefusal` wrote (`session_refusal.go:61` mints it) — the G19 dedup key (`ReplayErrorFrame.entry_id`, and from option A the live `ErrorFrame.entry_id`) |
| shared check | The CA's one identity question, applied at every SPA arrival site: "is this record already shown?" — `m.errorEntryId === id || m.id === id` (FR-H5) |
| steered / task run | The two external-CLI run bodies: a person-steered helper turn (`steer_turn_body.go`) vs a Board task run (`task_run_loop.go` → `external_dispatch.go`) |

## 3. Decisions already made (binding on this spec)

| # | Decision | Source |
|---|---|---|
| D1 | One fixed permission posture per program; **no new Settings choice in this epic** | CA design §2 (16 Dec) |
| D2 | Codex posture unchanged (`--ask-for-approval never exec --sandbox workspace-write`) | CA design §1–2; `driver_codex.go:328-331` (Verified) |
| D3 | OpenCode moves to its documented non-interactive mechanism (`--auto`, + generated deny-only config if needed) **after** the real headless run check — **done (Q1 answered, 23 Dec 2026): the current flag is accepted on both tested versions (2.6.6 and 1.19.6) with no hang, and tasks also run without it; the move to the documented mechanism proceeds as decided** | CA design §2; Q1 answered on the HO-1 receipts v1/v3 (checker-verified) — §14, §21 |
| D4 | Claude posture: **stays exactly as today (asks for nothing) — no Claude permission-flag code change in this epic**; the user docs say plainly what the risk is (Anthropic advises this mode only for isolated machines) and where it is stated (`docs/agents.md`, FR-X1) | Founder §15.1 option A (23 Dec 2026, 09:33Z); CA design §2 |
| D5 | Omnipus adds no sandbox around the CLIs (ADR-032); env scrub + egress proxy stay; consent stays unconditional auto-approve | Ruling 10 Dec; `external_dispatch.go:615-625`, `:1118-1123` (Verified) |
| D6 | **G19 wire shape — option A (CA addendum 23 Dec; supersedes the 16 Dec "live path, no schema change" note, which was wrong: `ErrorFrame` has no `entry_id` property, Verified).** Two contract edits, both by the WP-H backend owner in one commit with regenerated trees: (a) `ReplayErrorFrame.yaml` gains an optional `refused_input: boolean`, projected from a persisted refusal marker whose sole writer is `AppendSessionRefusal`; (b) `ErrorFrame.yaml` gains an optional `entry_id` = the saved refusal row's id, set only when the save succeeded, on all three refusal paths (helper tagged, helper untagged, task chat). No new error code, no new kind. The SPA dedups by id via the one shared check (FR-H5) | CA addendum §Q5; epic G19 comment; round-3 verification |
| D7 | G15 needs no wire change; persist an internal `cli_resume {program, conversation_id}`; keep today's refusal sentence when the record is missing or the CLI refuses the id | CA design §4 |
| D8 | Hide (not disable) every option a third-party helper cannot use, like Tools/Skills today | Epic scope-addition 2; founder ruled hide ("unless the founder says otherwise") |
| D9 | Capture-first rule: no stream shape, CLI flag or error wording enters a table or test without a real capture (or an explicit Unknown + named capture). Applies to **copy** too: no invented sentences | Epic "Verification required"; map evidence rows |
| D10 | The queued-helper refusal sentence (G18) is approved by prometheus/founder **before** coding | Epic G18 comment (founder Q19 A) |
| D11 | Policy-free representation for subagent_3p: the persisted record carries **no `Tools` value at all** (`Tools: nil`). Under the two-layer policy model (ADR-077, `pkg/gateway/gateway_sandbox.go:233-283`: the reconciled **global ceiling** `cfg.Sandbox.ToolPolicies` is the default for every tool a per-agent map does not mention), an agent with no per-agent map is fully covered — `pkg/config/validate.go::ValidateToolPolicyCoverage` already treats `Tools == nil` as "no per-agent entries" (`:444-447`). The validator is **not** weakened or bypassed | Round-2 verification (checker F01); ADR-077 comments at `gateway_sandbox.go:241-256` (Verified) |
| D12 | G19 keeps two distinct ids and never repurposes one for the other: `ErrorPayload.RefusedInputEntryID` stays **the person's refused message id** (it feeds `clientMessageIDLookup`, `pkg/gateway/ws_refused_input.go:35-67`); the **refusal row id** is the dedup key carried by the untagged live notice, `ReplayErrorFrame.entry_id`, and — from option A — the live `ErrorFrame.entry_id`. The persisted marker is a session-store fact (`TranscriptEntry`), projected to the wire by `pkg/gateway/replay.go::buildReplayErrorFrame` (`:1670-1699`) | Round-2 verification (checker F04); `events.go:753-757` (Verified) |
| D13 | **G15 restore composition (CA addendum §Q7):** `NativeConversationReporter` gains two methods — read the captured conversation id, and restore it into a fresh driver before `ResumeWith`. `resumeNativeID` stays private. `pkg/agent/runner` owns the methods; `pkg/agent` saves and restores. ONE restore point in front of all three admission guards, not three copies. Reference-write-failure outcomes pinned: holder still retained → a follow-up **works** (the retained holder is the fast path and does not need the reference); holder gone (restart/release) → refusal as today. The pre-spawn "started" marker stays strict: its failure refuses the first run | CA addendum §Q7; round-3 verification (`runner.go:228-234`, `:348-360`; `external_run_session.go:224-244`, `:353-385`, `:430-448`, `:470-484`; `external_dispatch.go:227-238`, `:439-447`) |
| D14 | **G11 endpoint policy (CA addendum §Q11): no change.** The Runtime "Send a test message" denial stays as designed; its protecting test is never weakened; there is no founder question. The fault is in the driver — `driver_claude.go:482-499` reports **every** `tool_use` block as a PermissionRequest (and returns, dropping collected text) — and FR-B2 (G3) fixes that mapping. Proof: an endpoint regression test running the real Claude driver over the FR-A1 `tool` capture (the established stub-script-binary technique of `rest_executor_smoketest_test.go`). HO-10 uses the built-in fixed prompt only (`smokeTestPrompt` is deliberately nonconfigurable, `rest_executor_smoketest.go:128-132`, used at `:526`). If after FR-B2 a recorded stream still yields a genuine PermissionRequest, the case goes back to the CA | CA addendum §Q11; round-3 verification |
| D15 | **#1343 is not a gate (PM ruling, CA addendum §#1343).** WP-H proceeds without waiting for PR #1343; whoever resumes #1343 rebases over WP-H (#1343 is OPEN at `218b9b3e` and does touch both ErrorFrame schema files, `frames.ts`, `replay-and-status-frames.ts`, `types.ts` — re-verified this round). Every "gate on #1343" wording is removed from WP-H | CA addendum §#1343; `gh pr view 1343` re-run this round |

---

## 4. What already exists (do not rebuild)

All three drivers with lifecycle, pinning, cancel, resume support and caps
(`driver_claude.go`, `driver_codex.go`, `driver_opencode.go`); OpenCode ≥2.x
live tool-call+result parsing (`driver_opencode.go:609-667`, Verified) with
real fixtures and six matching test/helper files (`driver_opencode_226_*_test.go`,
Verified by `ls` — a mix of parser tests, process-level runs and fixture
helpers; several are process-level, this is not six independent process
suites — wording narrowed per round-3 R2-F09) **plus real-driver
stub-process Run/Resume tests for all three programs**
(`sessioncore_u5b_cli_driver_test.go::
TestSessionCoreU5b_ResumeReferencesCapturedNativeConversationID`,
`sessioncore_u5b_followup_delivery_test.go::
TestSessionCoreU5bFollowup_ResumeDeliversInstructionAndRetainsCaps` — keep and
reuse these; round-2 verification, checker ledger row 14); synthetic fixtures
for all three (`testdata/fixtures/{claude,codex,opencode}_stream_json.ndjson`,
Verified); the typed CLI failure classifier (`cli_failure_kinds.go`) +
structured-type plumbing (`SanitizeRunnerErrorWithType`,
`external_dispatch.go:1221-1250`, Verified); the shown-and-saved refusal
machinery (`session_refusal.go:47-145`, Verified); resume-or-refuse infra
(`external_run_session.go:353-385`, `:438-443`, `lifecycle.go:287-298` durable
`ExternalRunStarted`, Verified); the task-chat refusal machinery —
`classifyExternalTaskRunChat` + `refuseTaskChat`
(`ws_task_chat_refusal.go:69-125`, Verified; **refuseTaskChat already saves
the refusal row before sending the error**, `:110-115` — round-3 verification,
CA premise for the task-chat path) — which is the **controlling**
refusal for task-chat frames today (see FR-I1); the worker gate + steered
exemption (`websocket_chat.go:631-644`, `:1297-1312`, Verified); the **tools
PUT refusal for external subagents** (`rest_tools.go:163-170` inside
`restAPIUpdateAgentTools.validateRequest`: "external subagents run their own
tools — tools_cfg is not configurable" — keep as regression, do not re-add,
round-2 verification); the tools GET/read registry
(`rest_tool_registry.go::HandleAgentToolsRegistry`; routing:
`rest_agents.go:177` GET → registry, `:179` PUT → `updateAgentTools`);
connection test (`conntest.go`); field rules refusing
tools_cfg/skills/fallback_models/model_params/soul for subagent_3p on PUT
(`agent_field_rules.go:129-149`, Verified) **and the agentmutation layer
already refusing `memory_enabled` for external CLI workers**
(`pkg/agentmutation/policy.go::externalUnsupported` includes `memory_enabled`,
`:65-68`; `ValidateFields` rejects it when `agent.IsExternalCLIWorker()`,
`:176-183`; `rest_agents_update.go::suppliedFields` collects a supplied value
`:94` and `updateAgent` calls `ValidateFields` at `:500` — round-2
verification); the **SPA's existing positive-id dedup branch**
(`src/store/chat/slices/replay-and-status-frames.ts:1072-1077`: checks **all**
messages for `m.errorEntryId === replayEntryId || m.id === replayEntryId` and
returns before the legacy matcher — reuse, do not duplicate, round-2
verification); **the SPA's live error path already reads and threads
`entry_id`** (`src/lib/llm-error.ts:269` `readEntryIdFromFrame`; consumed at
`src/store/chat/slices/frames.ts:1869` and passed into
`appendMessageScopedRefusal` at `frames.ts:1936`; both notice helpers dedup on
a supplied id — `src/store/chat/slices/error-notice-frames.ts:27` and `:67`:
`if (entryId && messages.some((m) => m.errorEntryId === entryId)) return {}` —
round-3 verification; the server simply never sends the field today, so the
live frame reader itself needs no change under option A — **but the helpers'
dedup predicate matches `errorEntryId` only, not the canonical row id, so the
shared check (FR-H5) must be extended into these helpers: a saved refusal row
loaded from history carries the row id as its canonical `id` with no
`errorEntryId` (`src/lib/api/sessions.ts:824` maps a saved system error to
`id: raw.id`; `src/store/chat/history-merge.ts:389-408` adopts a live error
owner only when one already exists), so a history-first arrival followed by
the tagged live frame duplicates under today's predicate — round-4 R3-F01,
verified)**; **the asymmetric
`replay_message` dedup** (`replay-and-status-frames.ts:714-760`
`replayAlreadyApplied`: checks canonical message ids and merged-id sets only,
**never** `errorEntryId`, `:748` — the verified gap the shared-check
extension closes, round-3); Tools/Skills tabs already hidden
(`AgentProfile.tsx:2458-2467`, Verified); the **memory switch already
descriptor-disabled** for 3p (`AgentProfile.tsx:1665-1666`:
`disabled={!isFieldEditable('memory_enabled')}`, fed by server
`editable_fields`; the "allowed on all agents" comment at `:1630-1632` is
**stale**, round-2 verification); the G9 model-shape guard
(`driver_opencode.go`, documented at `docs/agents.md:383`); **the G17 one-save
guard** (`task_run_loop.go:885-905`, Verified — see §5.1); **the smoke test's
deliberate deny-by-default consent**
(`rest_executor_smoketest.go:50-61`: nil ConsentHandler,
deliberately different from production `policyApproverConsent`;
`drainSmokeTestRun:799-804` returns failure on PermissionRequest; protected by
`TestPostAgentsExecutorSmokeTest_PermissionRequestDeniedByDefault`,
`rest_executor_smoketest_test.go:349+` — round-2 verification; **its test
suite already drives the real driver dispatch path against a stub-script
binary**, `rest_executor_smoketest_test.go:1-7` — the technique the D14
endpoint regression reuses) and its fixed, nonconfigurable prompt
(`:128-132`, used at `:526` — round-3 verification). Sub-issues
#1880/#1894/#1895/#1899 are CLOSED (map, Verified via `gh issue view`; not
re-run in this draft).

## 5. Corrections to the map this draft applies

1. **G17 is already fixed.** `saveRunTurnAnswer` returns early for external-CLI
   runs (`|| state.externalCLI`, `pkg/agent/task_run_loop.go:892`) with the
   ruling comment "#1999 (ruling C): an external-CLI turn already saved its
   answer … saving it again here showed it twice after a reload. Native runs
   are unchanged." (`:885-888`). Introduced by commit `9fc9e8118` (3 Dec 2026,
   "fix(#1999): an external-CLI task answer is saved once"; `git log -S
   'state.externalCLI'`, Verified). The map's evidence row 16 saw the append
   statement but missed the guard. **WP-I therefore carries a regression test,
   not a fix**; the map's architect question Q8 (which duplicate row to drop)
   is answered: neither — neither row is written twice today, and the test
   keeps it that way.
2. **`memory_enabled` is already refused for subagent_3p on BOTH write paths**
   (round-2 correction of v1's correction 2 — checker F06). Create refuses it
   structurally: `AgentCreateRequestSubagent3p.yaml` has exactly 10 properties
   (type, name, description, model, provider, figure, role, color, executor,
   max_tool_iterations — Verified) and create decodes with
   `DisallowUnknownFields` (`pkg/gateway/rest_agents_create.go::
   decodeAgentCreateVariant`, `:32-34` — the strict decode lives **here**, not
   in the explanatory comment of the field-rules file). PUT refuses it via the
   agentmutation layer (`externalUnsupported` + `ValidateFields`, §4). WP-F's
   backend work for memory is therefore **regression coverage only**, plus the
   FR-F1 UI hiding; the real new backend work in scope 2 is the
   **policy-free create/storage** (FR-F3), whose baseline is the opposite of
   what the map assumed (§18, R2 carries forward round-2 F01).
3. **The CA's 16 Dec "G19 live path: no schema change" note was wrong, and the
   CA corrected it** (round-3 correction — addendum §Q5). `ErrorFrame.yaml`
   indeed has no `entry_id` property (properties: `type, session_id, message,
   client_message_id, first_message_error, payload, seq`; closed object —
   Verified), which is exactly why the tagged live path could not carry the
   refusal row id. The correction is **option A**: `ErrorFrame.yaml` gains an
   optional `entry_id` = the saved refusal row's id, plus the same optional
   field on `pkg/gateway/inboundschemas/ErrorFrame.yaml` (that copy is made
   by `scripts/gen-contracts.sh`, never edited by hand; the WP-H backend owner
   changes the contract file and commits the regenerated copy in the same commit). The SPA's live path already consumes
   such a field (`§4` — the frame reader itself needs no change); the
   untagged path keeps the notice-id mechanism (FR-H3), and the shared check
   closes every arrival order — live-first, replay-first **and
   history-first** (the helpers' predicate extension, round-4 R3-F01)
   (FR-H5).
4. **The task-chat refusal is controlled by the classifier/adoption path, not
   by the worker gate** (round-2 correction — checker F02). `resolveTargetAgent`
   classifies the frame (`websocket_chat.go:601`) and `adoptExistingSession`
   refuses it (`:997-1002`) **before** the worker gate is ever reached;
   extending only the worker gate (`:631-644`) admits nothing. WP-I owns both
   interception points (FR-I1).

## 6. Load-bearing symbols (all Verified at cebd684 unless noted)

| Symbol / site | Fact this spec relies on |
|---|---|
| `driver_claude.go:503-509` / `:578-585` | assistant text emitted, then result text emitted again (G1) |
| `driver_claude.go:482-499` / `:405-433` | `tool_use` → PermissionRequestEvent **only**, then `return` (dropping collected `textParts`); no `user`/`tool_result` case (G3, G11/D14 — round-3 re-read) |
| `driver_claude.go:476-500` | first `tool_use` returns, dropping collected `textParts` (G13) |
| `driver_claude.go:541-552`, `:562-598` | result struct reads subtype/result/error/session_id/is_error only; `error_max_turns` falls to `default:` → clean End (G4); `errors` list unread; **`is_error` is checked only inside the `success` subtype today** (`:551`) — the authority rule must be pinned across subtypes (FR-B4, round-2 ledger row 2) |
| `driver_claude.go:444-446`, `:353-355` | `*turnCount++` per assistant event; `--max-turns` passed to Claude (G14). **Q3 (round 6): the per-event count over-counts a message the CLI streams as several `assistant` events sharing one message.id — the decided fix counts each message.id once (FR-B5; the `multievent` recording is the RED test)** |
| `driver_claude.go:416-426` | session id captured on system/init (`storeNativeID`) |
| `driver_codex.go:53-61`, `:381-419` | item struct; only `agent_message`/`tool_call` parsed (G2) |
| `driver_codex.go:421-443` | cap counts `turn.completed` events and fires when `*turnCount > maxTurns` (`:427-428`, `:429-439`); the M4 comment at `:421-426` says the CLI emits one **per turn**, the epic says one per run — the real frequency is **Unknown until the FR-A2 capture** (round-3 R2-F09 relabel); the cap redesign itself is FR-C2's tool-item count |
| `driver_codex.go:306-326`, `:314-329` | resume passes no sandbox; recorded check: `exec resume` rejects `--sandbox`, `--color`, `-C` (G6). **Q2 (round 7): CLOSED — the resume branch will carry `-c 'sandbox_mode="workspace-write"'` (a read-only request translated, never appended; never wider than the first run; `danger-full-access` blocked — FR-C3); the bare-resume finding is Verified (wpa-report-v6 runs 5–6: writes fail while the run exits 0 with no error)** |
| `driver_opencode.go:353` | `--dangerously-skip-permissions` always (scope 1) |
| `driver_opencode.go:705-710` | `ErrorEvent.Type` = 2.x `error.type` only; 1.x `error.name` deliberately out (G7) |
| `driver_opencode.go:248-268` | a non-zero exit with no inline terminal event emits exactly **one** fatal `EventKindError` whose message carries the stderr tail (`opencode exited: …\nstderr:\n<tail>`) — the FR-E7 seam (read-verified round 6, **not run**); the fatal event goes down the typed CLI-failure path (`external_run_error.go:42-84`): the shown sentence is the classified catalogue sentence and the raw text is retained only in gateway.log (ADR-051 B2) |
| `cli_failure_kinds.go:230-243`, `:264`, `:290-303` | `cliModelUnavailableTypes` = {provider.no-route}; sign-in phrase "run \`opencode auth login\`"; turn-cap pattern; classification order; **billing (`isBillingEvidence`) and rate limit both yield `CodeExternalCLIUpstreamRefused` but only billing sets `cliVariantOutOfCredit`** (`:299-303`, round-3 re-read) |
| `contracts/components/schemas/LLMError.yaml:249-256` | `external_cli_upstream_refused` default message is the rate-limit sentence; `variants.out_of_credit` is a **different** sentence — same code ≠ same notice (round-3 re-read) |
| `translate_error_provider_messages.go:28-35`; `translate_error.go:654` | 5 provider billing phrases (mirror-ruled); "quota exceeded" sits in the rate-limit set (G8) |
| `session_refusal.go:47-84`, `:96-112`, `:120-145` | save mints fresh uuid (:61); queued helpers deliberately unclassified (:96-112); **live notice emitted before save** (`:132-137`); `RefusedInputEntryID` = person's message id (:128); **save failure returns a zero entry and the not-saved warning is emitted** (:137-144, `helperRefusalNotSavedText` :113-116) — save-first is a real change (round-3 re-read) |
| `events.go:753-757`; `ws_refused_input.go:33-67` | `RefusedInput`/`RefusedInputEntryID` semantics (person's message id, feeds `clientMessageIDLookup`); uncoded notice = `replay_message` with **fresh `uuid.NewString()`** (:53-58, round-3 re-read); coded notice message-scoped by client_message_id (:66-69) + failed-tick mark |
| `ws_task_chat_refusal.go:69-95`, `:98-125` | classifier tests only SteeredBy/Is3P/Origin — **no liveness check today**; read failure is returned as a refusal (never "not a task chat", SFH-R5-3); `refuseTaskChat` **saves the refusal first** (`AppendSessionRefusal` :110-115), then sends the message-scoped error, then the not-saved notice (round-3 re-read) |
| `pkg/session/daypartition.go:339+` | `TranscriptEntry` has **no refused-input field** today (controlled grep exit 1, round-3 re-run) — the G19 durable marker is new; existing fields `ErrorCode`/`ProviderMessage` show replay markers are persisted facts projected by replay, not reconstructed from error text |
| `pkg/gateway/replay.go:1670-1699` | `buildReplayErrorFrame` projects saved-entry facts (`entry.ID` → `EntryId`, `ErrorCode`, `ProviderMessage`) into `ReplayErrorFrame` — the seam the refused-input projection uses (round-3 re-read) |
| `ReplayErrorFrame.yaml` | `entry_id` is a **required** property ("Matches TranscriptEntry.ID … so the SPA can dedup against live entries", :33-40); its description is **stale** — it claims the frame is produced only by rate-limit and provider failures (`:2-13`), but refusals are Type=system/Status=error entries too (round-3 re-read) |
| `src/lib/llm-error.ts:266-272`; `frames.ts:1869`, `:1936`; `error-notice-frames.ts:27`, `:67` | the live error path already reads `entry_id` (`readEntryIdFromFrame`) and threads it into the message-scoped refusal branch; both notice helpers dedup on a supplied id **by `errorEntryId` only** (`:27`/`:67`: `m.errorEntryId === entryId` — no canonical-id half; the per-bucket non-scoped pre-check `frames.ts:1980-1982` has the same gap) — the shared check (FR-H5) extends these predicates; the frame reader's field threading is correct and is **not** the change (round-4 R3-F01 re-read; round-3's "no SPA change" conclusion withdrawn) |
| `src/lib/api/sessions.ts:822-858`; `src/store/chat/history-merge.ts:389-408` | a saved system-error entry loads from REST/history with its canonical `id` (`id: raw.id`, `:824`) and **no `errorEntryId`**; history-merge adopts an existing live error owner only when one exists (`row.errorEntryId === entry.id`, `:391-397`) — otherwise the saved row stays its own canonical row. The canonical-history-first arrival order (saved row in the bucket, tagged live frame later) is real and is the duplicate R3-F01 pins (round-4 verification) |
| `src/store/chat/slices/replay-and-status-frames.ts:1017-1041` | legacy matcher: post-last-user slice, text+code+time window, requires live copy to carry **no** entry id |
| `…replay-and-status-frames.ts:1032-1038` | `isSameMoment` compares **two event timestamps** (`SAME_EVENT_WINDOW_MS = 15_000`) — the window is a timestamp comparator, not an arrival-delay measure (round-3 R2-F09 relabel) |
| `…replay-and-status-frames.ts:1072-1077` | **outer positive-id dedup already exists**: `getMessages(b).some(m => m.errorEntryId === replayEntryId || m.id === replayEntryId)` across all messages, returns before the legacy matcher (round-2 F12 — part of the shared check) |
| `…replay-and-status-frames.ts:714-760` | `replayAlreadyApplied` (the `replay_message` dedup) checks canonical message ids / merged-id sets only — **never `errorEntryId`** (`:748`); with a replay-first rendered row (generated id, `errorEntryId = X`), a live notice with id `X` duplicates today — the verified reverse-order gap FR-H5's extension closes (round-3) |
| `…replay-and-status-frames.ts:1049-1064` | no-live-copy replay error **coalesces into the trailing streaming assistant bubble** (G19 case 1 mechanism) |
| `error-notice-frames.ts:47-62` | `appendSystemErrorNotice` mints a **generated** row id and stores the supplied id in `errorEntryId` — why replay-first rows do not carry the row id canonically (round-3) |
| `runner/runner.go:228-234` | `resumeNativeID` deliberately **unexported**: "only a driver's own Resume sets it, from the id it captured during a prior Run's stream — never a caller" (round-3 re-read) |
| `runner/runner.go:348-360` | `NativeConversationReporter` exposes only `HasNativeConversation() bool` — no id accessor today; D13 adds two methods to it (round-3 re-read) |
| `driver_claude.go:682-692` / `driver_codex.go:573-583` / `driver_opencode.go:862-872` | each `ResumeWith` reads its **own instance's** `nativeID`, refuses when absent, sets the private option itself — a freshly constructed driver cannot resume from a persisted id (round-2 F03) |
| `external_run_session.go:224-244`; `external_dispatch.go:439-447` | `markExternalRunStarted` is written durably **before any driver exists** and its failure refuses the run ("starting a CLI conversation that a later entry could not recognise is exactly the silent fresh fallback FR-043 forbids") — this strict pre-spawn barrier is preserved unchanged (round-3 re-read, D13) |
| `external_run_session.go:364-371`, `:430-448`, `:470-484`; `external_dispatch.go:227-238` | three admission points refuse when no retained driver exists (`reserveExternalConversation`, `beginExternalRun`, `externalResumeMissing` asked before driver construction) — a restart kills every continuation today; D13's one restore point feeds all three (round-3 re-read) |
| `websocket_chat.go:596-604`, `:631-644`, `:997-1002` | task-chat classification (records `hcm.taskChat`, returns before the worker gate); worker gate; adoption refusal (`refuseTaskChat`) after session/workspace checks — **both** points must change for live admission (round-2 F02) |
| `steer_route.go:88-105`, `:162-185` | `deliverHumanHelperInput`'s task branch is bus-level only today ("Web chat does not reach this branch … epic #1969 G16 re-enables it for web chat"); `liveExternalTaskRecord` (:166) requires a run in flight — **this file is the home of the exported liveness query WP-I adds** (round-3) |
| `steer_turn_body.go:203`; `turn.go:632-637`; `external_live_view.go:34-45` | `externalLiveOutput` set only on steered turns; task runs save-only |
| `steer_launcher.go:157-165`; `pkg/tools/delegate_run.go:51-58`, `:94-103` | **a goal-bearing launch to an external-CLI helper is refused before any write** (`req.Goal != nil && targetIs3P` → `ErrDelegateGoalUnsupported`, rendered by `delegateGoalUnsupportedResult`) — the epic H2 premise of a goal-bearing external helper is unreachable today; protected by `opencode_gate_r4_goal_refusal_test.go` (sentinel assertions :33-38, :170-171) — round-3 re-read (R2-F05) |
| `steer_launcher.go:1357-1377` | Stop returns before completion/warning work (H1) |
| `steer_completion.go:626-661` | `finishSteeredGoalTurn`: dead/failed/stopped outcomes route to common completion (`completeSteeredTurnForExecution`, :652); `runErr != nil` returns; otherwise `checkGoalLoopAfterTurn` → follow-ups → goal adjudication — the goal path serves **native** goal-bearing steered helpers (external ones are refused at launch, row above); save-failure warning exists only on the non-goal completion path (`withSaveFailureWarning` at `:122`; neutral copy `:1236-1240`) — round-3 re-read (R2-F05) |
| `execution_disposition.go:270-283` | typed `transcript_save_failed` code exists |
| `external_live_view.go:363-382` | `announceExternalSaveFailure`: every external-CLI transcript-save failure is logged server-side at error level with the raw cause (`:368-369`, announced once per turn via the `externalSaveFailureAnnounced` CAS) — the log line the H1 closure stands on (§15.2); announced from the steered drain (`steer_turn_drain.go:348`), the task finalizer (`task_external_live_done.go:46`, `:78`) and `finishExternalLiveView` (`:111`, `:128`) |
| `rest_executor_smoketest.go:128-132`, `:526` | `smokeTestPrompt` is a fixed, deliberately nonconfigurable constant ("What is 1+1? …"), used as the run's `Input` — HO-10 cannot supply its own prompt (round-3 re-read, R2-F06) |
| `rest_executor_smoketest_test.go:1-7`, `:349+` | the suite's happy-path tests drive the **real driver dispatch path** against a stub-script binary; the denial test protects the nil-handler policy — the D14 endpoint regression reuses the stub-binary technique with the FR-A1 `tool` capture (round-3 re-read) |
| `conntest.go:221-250` | `testConnectionBinary` probes the binary and its **version handshake first** (`probeVersion`, :223), then checks credentials — "ready" requires binary + version + evidence, never a bare file alone (round-3 R2-F09 relabel) |
| `conntest.go:339-357`, `:359-373`, `:108-117` | Claude "ready" on a bare non-empty `~/.claude.json` (one of several gates, row above); OpenCode checks only auth.json + OPENAI/ANTHROPIC env keys (G10) |
| `argsafety.go:96-125`, `:199-208` | claude `--permission-mode` drop + redundant-bypass drop; opencode bypass drop entry |
| `pkg/gateway/agent_create_core.go:403-446`, `:467-477` | **create is NOT policy-free**: `buildToolConfig` seeds `coreagent.NewCustomAgentToolsCfg()` ("subagent_3p … keeps the Worker seed"), assigns `b.ac.Tools` unconditionally, backfills every known builtin tool not present with `ToolPolicyDeny`, then `persistAgentCreateLocked` → `agentstore.CreateState` stores the full map (`pkg/agentstore/state.go:412` strips nothing) (round-2 F01) |
| `pkg/coreagent/seed.go:928+` | `NewCustomAgentToolsCfg` builds an explicitly enumerated policy map (round-2 F01) |
| `pkg/config/validate.go:440-460`; `pkg/gateway/gateway_sandbox.go:233-283` | coverage: `Tools == nil` ⇒ no per-agent entries ⇒ covered by the reconciled global ceiling (ADR-077 two-layer model); `ReconcileToolPolicyCeiling` keeps the ceiling complete; the validator is a "never-firing correctness tripwire" (round-2 F01/D11) |
| `rest_tools.go:163-170`; `rest_agents.go:177-179` | tools PUT already refuses external subagents (in `restAPIUpdateAgentTools.validateRequest`); routing: GET → `HandleAgentToolsRegistry`, PUT → `updateAgentTools`; the legacy global tool-policies route is retired (`rest.go:958`) (round-2 F01) |
| `pkg/agentmutation/policy.go:65-68`, `:176-183`; `rest_agents_update.go:94`, `:500`; `AgentProfile.tsx:1665-1666`; `agentDraft.ts:50-55` | `memory_enabled` PUT refusal + descriptor non-editability + UI switch disabled + draft skipping unchanged/protected values **already exist** (round-2 F06) |
| `docs/agents.md:341`, `:342`, `:383`, `:393` | :341 = external-CLI worker paragraph — "started and is no longer retained ⇒ refused … Start a new delegation." (changes with WP-G) and "It cannot take a goal … refused before anything starts" (stays true — external goals stay refused, D14-adjacent); :342 = task-chat "is refused, for now" paragraph (changes with WP-I); :383 = provider/model requirement; :393 = "for Codex and OpenCode Omnipus counts the turns" (round-3 re-read of all four lines) |

---

## 7. Functional requirements

### WP-A — Real-stream captures (backend + qa-lead)

- **FR-A1**: Create `pkg/agent/runner/testdata/claude-<installed-version>/` with
  `plain.stdout.ndjson`, `tool.stdout.ndjson`, `badmodel.stdout.ndjson`,
  `turnlimit.stdout.ndjson` — real headless captures from the installed Claude
  Code version, mirroring the existing OpenCode set
  (`testdata/opencode-2.2.6/{plain,tool,badmodel}.stdout.ndjson`, Verified).
  `turnlimit` = a real run that ends in Claude's own `error_max_turns` result
  (achieved by passing a small `--max-turns` to a task that needs several
  turns). Each capture ships with a receipt (program version, exact args,
  date, who captured) in the epic evidence folder. Sign-in and credit-error
  captures are attempted in the same pass; each one that cannot be produced
  honestly falls under FR-A4. *(Status, round 6: **DONE** — the four named
  captures plus `signin-notoken.stdout.ndjson` and `multievent.stdout.ndjson`
  exist at `testdata/claude-2.1.357/` on branch `work/1969-wpa-public-1`
  (the scrubbed public snapshot; receipts v1–v6; the bytes were
  checker-verified at the private scrub head `25491c935`, and the public
  branch's one deliberate difference is the multievent `signature` replaced
  by a same-length placeholder — receipts v6, checker O12 stays open); the
  `turnlimit` capture really ends in `error_max_turns`
  (`num_turns: 2`, `is_error: true`, the `result` key absent) and the
  sign-in wording is captured. **Qualification (round 7, checker
  B-MAJ-02): this does not clear every Claude capture gate** — a dependent
  FR stays capture-gated wherever its own required shape is absent from the
  recordings, explicitly **FR-B1 / B-B2** (a successful result that is the
  only answer): none of the six Claude recordings has that shape, so B-B2
  stays OPEN and is not waived.)*
- **FR-A2**: Same for `pkg/agent/runner/testdata/codex-<installed-version>/`
  (`plain`, `tool`, `badmodel`, `multiturn`). Codex has no native turn-limit
  event, so its fourth capture is a real multi-tool run (≥ 3 tool items) over
  which the cap logic is exercised in tests — the limit firing is Omnipus code,
  not CLI output (D9: nothing synthesized). The same receipt records how many
  `turn.completed` events a real run emits (today Unknown; the M4 comment and
  the epic disagree, §6). *(Status, round 8: **the recordings exist** — the
  four named captures are committed at `testdata/codex-0.179.0/` (`plain`,
  `tool`, `badmodel`, `multiturn`; Codex 0.179.0, the thread id
  neutralized) at commit `0a671b525` on branch `work/1969-wpa-public-1`
  (previously only `codex-0.179.0/auth-failed.stdout.ndjson` existed,
  receipt v1 R-8, the real 401-refresh wording). The receipts'
  observations — the `turn.completed` count and the out-of-credit wording
  — stay with their receipts and FR-A4's rule. HO-3's pass-when is met at
  that commit (round 8). Q2 was closed separately, round 7, by
  the CA ruling of 14:29Z on the resume runs of that session
  (wpa-report-v6) — §14/§22.)*
- **FR-A3**: Fixture-driven process-level tests for both connectors beside the
  OpenCode pattern (`driver_opencode_226_*` files — a mix of parser tests,
  process-level runs and fixture helpers, Verified) **and beside the existing
  real-driver stub-process tests**
  (`sessioncore_u5b_cli_driver_test.go`,
  `sessioncore_u5b_followup_delivery_test.go` — preserved, not replaced;
  round-2 ledger row 14): `driver_claude_<ver>_fixture_test.go`,
  `driver_codex_<ver>_fixture_test.go`, exercising the full driver over the
  captured bytes, not a mocked parser.
- **FR-A4**: Every capture attempt that fails (e.g. a billing refusal cannot be
  forced on a funded account) is recorded as **Unknown + why** in the epic
  evidence folder, and the dependent FR stays capture-gated (D9). The
  out-of-credit wording may alternatively be sourced from the installed CLI's
  own documented messages and marked Inferred — never typed into a table
  without that source named. Same for sign-in wording (the CLI's documented
  sign-in flow is an acceptable named source). *(Verification: audit-oracle —
  the evidence receipts are the check, §12.)*
- **WP-A is the prerequisite for WP-B/C/D verdicts and for open questions
  Q1–Q3.** **Status (round 6): the Claude half is DONE** — the capture set
  exists on branch `work/1969-wpa-public-1` (receipts v1–v6,
  checker-verified; §21), and Q1 and Q3 are ANSWERED (§14). **The Codex
  half exists too (round 8)**: the four FR-A2 captures are committed at
  `testdata/codex-0.179.0/` at commit `0a671b525` on the same branch
  (Codex 0.179.0, thread id neutralized) — the capture gate FR-A2 recorded
  is closed; the receipts' observations (`turn.completed` count,
  out-of-credit wording) stay with the receipts and FR-A4's rule. Q2 was
  closed separately in round 7 by the CA ruling of 14:29Z on the resume
  runs of that session (§14/§22).

### WP-B — Claude connector correctness (G1, G3, G11, G13, G4, G14)

- **FR-B1 (G1, answer once)**: `parseResultEvent` must not emit the result
  text as a second Output when it repeats the last emitted assistant text
  (today: `driver_claude.go:578-585` after `:503-509`). Drop condition pinned:
  byte-equal after trimming trailing whitespace → drop and emit End; any other
  result text → emit (it may be the only copy of the answer). **Boundary kept
  deliberately**: a tool-only run can have zero assistant text events, so an
  unconditional drop would lose the answer — the `tool` capture settles whether
  this shape occurs (Unknown until FR-A1's tool capture).
- **FR-B2 (G3/G11, live tool activity)**: Map Claude `tool_use` blocks to
  ToolCall events and `user`-event `tool_result` blocks to ToolResult events
  (pattern to copy: `driver_opencode.go:609-667`). The consent/Decide
  machinery stays intact and auto-approved on **normal delegation runs**
  (`external_dispatch.go:1118-1123`). No approval UI, no run pause.
  **G11's endpoint half is settled by D14 (CA addendum)**: the Runtime "Send a
  test message" policy does **not** change — the nil-ConsentHandler denial and
  its protecting test stay exactly as they are; the fault is in this driver
  (every `tool_use` → PermissionRequest, `driver_claude.go:482-499`), and this
  FR's mapping fix removes the false permission requests from tool activity.
  The endpoint proof is a **regression test**: the smoke-test path driving the
  real Claude dispatcher over the FR-A1 `tool.stdout.ndjson` capture bytes
  (stub-script-binary technique, `rest_executor_smoketest_test.go:1-7`),
  asserting the run succeeds with ToolCall/ToolResult events and no
  PermissionRequest deny. If the recorded capture still yields a genuine
  PermissionRequest after this FR, the case returns to the CA (recorded OPEN
  at that point — no silent weakening, no policy change without a new ruling).
  HO-10 keeps using the built-in fixed prompt (`D14`).
- **FR-B3 (G13, no dropped text)**: Text collected before the first `tool_use`
  block in the same assistant message is emitted before the tool event
  (today the first `tool_use` returns and discards `textParts`,
  `driver_claude.go:476-500`).
- **FR-B4 (G4, typed turn limit, no false success)**: result subtype
  `error_max_turns` is fatal and maps to the typed turn-limit notice, not a
  clean End (today `default:` → `EventKindEnd`, `driver_claude.go:597-598`).
  Pinned mechanism: the driver emits the drivers' own cap-message shape
  (`turn cap exceeded: <count> turns (max <cap>)`) so the existing classifier
  route (`cliTurnCapPattern`, `cli_failure_kinds.go:264`, `:293-296`) types it
  with no new table; `<count>` = Omnipus's own turn count at that moment
  (what Claude reports, if anything, comes from the capture). **`is_error`
  authority is pinned across subtypes, not inherited from today's
  success-only check** (`:551` — round-2 ledger row 2): any result event
  carrying `is_error: true` is fatal regardless of subtype, including
  `error_during_execution` and any capture-unknown subtype (DS-1 row 9 pins
  the oracle; read captured error shapes without inventing fields). The
  result struct also reads the `errors` list (`:541-552` reads only `error`
  today) so `error_during_execution` keeps its cause.
- **FR-B5 (G14, turn counting — Q3 ANSWERED by the CA, 23 Dec 2026, 12:31Z;
  contract decided round 8 — no new contract)**:
  The Omnipus-side backstop must not fire before Claude's own `--max-turns`
  limit, and it must count real turns, not streamed events. **Decided basis:
  count each assistant message.id once**; an assistant event that carries no
  message id counts as one. **The comparison stays today's** (no new
  contract): the backstop fires when the count is greater than the
  configured limit — exactly today's check, now over the per-message-id
  count — so Claude's own `--max-turns` limit always fires first and the
  Omnipus backstop never pre-empts the native cap. Today's
  per-assistant-event counter
  (`driver_claude.go:444`) over-counts a message the CLI streams as several
  `assistant` events sharing one message.id. **RED test (recording, round 3
  of WP-A; ids neutralized round 7)**:
  `testdata/claude-2.1.357/multievent.stdout.ndjson` — three
  `assistant` events sharing one message id (**message A**; thinking, text,
  Write tool-use), then a second message (**message B**),
  native `num_turns: 2`; the driver must count **2, not 4** — and a helper
  still allowed 1 turn must **not** be stopped because 3 events streamed (the
  3-event group of one message is one turn; the real limit stays reachable).
  **Stop ordering (decided round 8 — the round-6 OPEN design point is
  closed)**: the native `num_turns` is
  **not** always the number of distinct assistant message ids —
  `turnlimit.stdout.ndjson` carries ONE assistant message id and native
  `num_turns: 2`, the cap firing after the `tool_result` event (checker
  report v1 §5) — and that fact is the ordering test's oracle, not an open
  item. **Its test**: driven over
  `turnlimit.stdout.ndjson`, the run ends by the native `error_max_turns`
  cap and the Omnipus backstop does not stop it earlier.
- **FR-B6 (docs)**: `docs/agents.md` sentences that describe Claude's answer,
  tool-activity and turn-limit behaviour change with FR-B1/B2/B4 (drafted by
  the docs writer, audited by docs-verifier). *(audit-oracle)*

### WP-C — Codex connector correctness (G2, G5, G6, G8)

- **FR-C1 (G2, tool activity)**: Parse `command_execution`, `file_change` and
  `mcp_tool_call` items into ToolCall/ToolResult events (today only
  `agent_message`/`tool_call`, `driver_codex.go:381-419`; the item struct
  already carries command/status/exit_code/output, `:53-61`). Tool display
  names per item type pinned from the FR-A2 `tool` capture; `started` vs
  `completed` item phases mapped call→result as OpenCode does. **Each logical
  tool item counts once across its phases** (round-2 acceptance wording):
  the pair (`item.started`, `item.completed`) for the same item id yields one
  ToolCall and one ToolResult, never two counted units.
- **FR-C2 (G5, cap that fires)**: Count Codex tool items against the cap once
  FR-C1 exists (today the cap counts `turn.completed` events,
  `driver_codex.go:421-443` — a real run's event frequency is Unknown until
  the FR-A2 receipt, and the cap has never been observed to fire). **Counted
  basis pinned**: tool items only (`command_execution`, `file_change`,
  `mcp_tool_call`), counted at their completed phase (a started-but-never-
  completed item is not counted; repeated ids are the same item). **At-limit
  behaviour pinned as a specification choice** (round-3 R2-F04; this is a
  choice, not a claimed current CLI fact): with configured cap `N`, the run
  terminates with the typed turn-limit notice when the observed unique
  completed-item count `C` **reaches** `N` — the Nth counted item triggers the
  fatal notice and the run never processes a further counted item (`C = N+1`
  is unreachable). The counter is de-duplicated by item id and preserves the
  bare-start case (a run with zero items never trips the cap). Correct the
  doc claim at `docs/agents.md:393` to state what counts as a turn per
  program.
- **FR-C3 (G6, resume keeps its sandbox — Q2 CLOSED per the CA ruling, 23 Dec
  2026, 14:29Z; one sandbox function — round 8)**: **The real finding
  (Verified, wpa-report-v6 runs 5–6)**: a
  resumed run today passes no sandbox (the resume branch of `buildArgs`
  builds none — `driver_codex.go:314-329`, read this round, §17 row 24;
  `exec resume` rejects `--sandbox`/`--color`/`-C`, `:306-313`), so Codex
  falls back to read-only: writes fail while the run exits 0 with **no
  error** — no `error` event, no `turn.failed`; the failure is silent to the
  driver. **New fact, verified 23 Dec by running the installed Codex parser
  (no model — round 8)**: two sandbox settings in one first-run command make
  Codex refuse to start (exit 2, "cannot be used multiple times"; `-s`
  counts as `--sandbox`), and `exec resume` rejects both spellings — so
  today a person's extra `--sandbox read-only` breaks every first run (the
  driver's own posture setting is already present in the command).
  **One sandbox function (decided round 8)**: ONE function decides the
  effective Codex sandbox value, and the first-run builder and the resume
  builder BOTH call it, so they cannot drift. Input: the person's wish —
  their extra `--sandbox` / `-s` value if one is present, else none.
  Output: exactly one of `read-only` or `workspace-write`;
  `danger-full-access` is never output. Our default is workspace-write.
  The command carries exactly one sandbox setting: on a first run via
  `--sandbox <value>`, on resume via the resume config form already ruled
  in round 7 (kept below, unchanged). A person's extra sandbox argument is
  REMOVED from the extra arguments and read by this function — translated,
  not appended. **The required fix (decided)**: the resume branch carries
  `-c 'sandbox_mode="workspace-write"'`. A user's extra `--sandbox
  read-only` is **translated** to `-c sandbox_mode="read-only"` on resume —
  never appended (the flag is rejected on resume); our value wins over any extra argument that would widen it; `danger-full-access` stays
  blocked on resume; **a resumed run never gets more rights than the first
  run**. The `docs/agents.md` resume sentence changes with FR-C5's docs
  pass. **Tests (red first — §9)**: B-C6 (resume carries workspace-write),
  B-C7 (resume carries read-only when set), B-C8 (danger-full-access never
  passes on resume), B-C10 (a person's wish lands as exactly one sandbox
  setting on the first run, and the same wish on resume — added round 8) —
  argv-assertion tests, no recording needed — plus
  **one real proof run**: write inside the workspace works, write outside it
  is refused, network behaves as on the first run. The write halves are
  demonstrated (wpa-report-v6 runs 5–6); the network half was not exercised
  in those runs and stays OPEN. The resume recordings stay private; the red
  tests need none (their oracle is the driver's argv). **WP-C notes from the
  same ruling (round 7)**: (d) **usage counting** — one `turn.completed` per
  run is the usage-counting rule (observed: exactly one per successful run
  on the round-6 single-turn captures, wpa-report-v6; whether a genuinely
  multi-turn conversation emits one per turn is Unknown — FR-A2's receipt;
  FR-C2's cap counts tool items regardless, so the cap is unaffected); (e)
  **badmodel** — the driver's `parseLine` has no case for the non-fatal
  warning `error` item (`severity: "warning"`), so the item is dropped:
  **acceptable if the error reaches the chat** — the fatal `turn.failed`
  error still ends the run as a typed error; one test row (**B-C9**); (f)
  **`--ask-for-approval never`** — the parser accepts it, but it is absent
  from the saved 0.179.0 `codex exec --help`; whether it still sets anything
  is Unknown: left as is (D2 unchanged), recorded OPEN as Q12 (§14).
- **FR-C4 (G8, out-of-credit wording)**: Codex's out-of-credit wording
  classifies as the out-of-credit **variant** (`CodeExternalCLIUpstreamRefused` +
  `cliVariantOutOfCredit`); "quota exceeded"-style wording stops landing in
  the rate-limit sentence for CLI failures (today: `isBillingEvidence` knows
  only five provider phrases, `translate_error_provider_messages.go:28-35`;
  "quota exceeded" is in the rate-limit set, `translate_error.go:654`; order
  at `cli_failure_kinds.go:298-302`). The wording enters only from a capture
  or the CLI's documented messages (FR-A4). **Source for Codex (CA, 23 Dec 2026, 22:06Z; wording from the public source code of Codex 0.179.0, **not seen live**: `openai/codex`, tag `rust-v0.179.0` (commit `def35dcf1e9d26e96d542cbe87d9db15d088cb6b`), `codex-rs/protocol/src/error.rs` lines 253 and 896-1002, https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/protocol/src/error.rs#L896-L1002).** Four texts mean "limit or credit used up": (1) `You’ve hit your usage limit` (several endings, sometimes with a time); (2) `Your workspace is out of credits.` (two endings); (3) `You hit your spend cap set` (two endings); (4) the whole sentence `Quota exceeded. Check your plan and billing details.` — only as this complete sentence; any other "quota exceeded" stays a rate limit. **Trap:** the apostrophe in (1) is the curly one (U+2019), not `'`; the epic's straight-apostrophe example would never match, so the table entry is the part without it: `hit your usage limit`. The genuine rate-limit control reads `rate limit exceeded: …` (same file, line 163). The wording is *from the source code, not seen live*; the entries live in the CLI-side table, `billingPhrases` is unchanged. Where the phrase list lives is
  decided (Q4 resolved by the CA, 23 Dec 2026, 08:32Z: **the CLI programs get
  their own table** — CLI wording lives in its own CLI-side tables in
  `cli_failure_kinds.go`, not in a shared table with the native agents): the
  provider-mirrored `billingPhrases` list keeps exactly its five native-agent
  phrases and is not extended with CLI wording; classifier order unchanged
  (billing before rate-limit).
  **Captured billing context and genuine rate limiting keep distinct expected
  results per program** — a CLI "quota exceeded" string is not converted to
  billing merely for coming from a CLI (round-2 F08).
- **FR-C5 (docs)**: `docs/agents.md` sentences about Codex tool activity and
  the turn cap change with FR-C1/C2. *(audit-oracle)*

### WP-D — Same failure → same notice (G7)

- **FR-D1**: The Claude driver reads `api_error_type` / `api_error_status`
  from the result event into `ErrorEvent.Type` (the struct reads neither
  today, `driver_claude.go:541-552`). Exact field names/spelling confirmed
  against the FR-A1 captures before the struct gains them. A fatal outcome is
  defined by `is_error: true` or a fatal subtype (FR-B4 rule); `Type` is the
  structured classification; both are represented in the emitted ErrorEvent.
- **FR-D2**: The OpenCode driver fills `ErrorEvent.Type` from the 1.x
  `error.name` when the 2.x `error.type` is absent (today `error.type` only,
  with the 1.x name deliberately kept out, `driver_opencode.go:705-710`). 2.x
  typing (`provider.no-route`) must not regress.
- **FR-D3**: The classifier's structured tables are set from captures, never
  guessed (these are the CLI-side tables Q4 resolved — §14; the provider
  mirror is untouched): `cliModelUnavailableTypes` (`cli_failure_kinds.go:230-232`) gains
  each program's captured model-unavailable types; `cliSignInPhrases`
  (`:237-243`) gains each program's real sign-in wording — the epic records
  that "run \`opencode auth login\`" never matches OpenCode 2.x's actual
  wording. Catalogue sentences already exist (`LLMError.yaml`); no new code
  unless a capture shows a failure no existing code covers.
- **FR-D4**: Classification input keeps arriving via
  `SanitizeRunnerErrorWithType` (`external_dispatch.go:1221-1250`, Verified) —
  no plumbing change. (Sharper path per round-2 ledger: the main run reaches
  it via `external_run_error.go::handleExternalRunError` →
  `sanitizeRunnerErrorTyped`; the exported wrapper is the Settings-test entry.
  No rebuild needed to fill the driver's structured type.)
- **Boundary requirement (rewritten — round-2 F08; split per round-3 R2-F03)**:
  two distinct rules, never merged:
  1. **Same failure kind, different programs** → the classification must be
     identical across programs: same code, same **variant**, same
     retryability, and the same **catalogue template**, rendered with each
     program's own `{cli}`/`{model}`/`{n}` slot values. Program-name
     substitutions are **not** byte-identical sentences and must not be
     asserted as such; WP-D's parity rule is about kind + code + variant +
     retryability + template, and a regression that classifies one program's
     billing failure as rate limiting **fails** this rule even though the
     rendered sentences would "differ".
  2. **Different failure kinds that share a code** (billing vs genuine rate
     limit, both `CodeExternalCLIUpstreamRefused`, `cli_failure_kinds.go:299-303`)
     → the variant (and therefore the rendered template) **must differ**
     (`LLMError.yaml:249-256`). Equal codes alone prove nothing.
  DS-4 asserts both rules per case.

### WP-E — Permission posture per program (scope addition 1)

- **FR-E1**: Fixed postures (D1–D4): Codex unchanged; OpenCode replaces
  `--dangerously-skip-permissions` (`driver_opencode.go:353`) with its
  documented non-interactive mechanism (`--auto`, plus a generated deny-only
  config if the capture shows it is needed). **The check is done (Q1
  answered, 23 Dec 2026 — bounded to its HO-1 check): the current flag is
  accepted in the recorded invocations on both tested versions (2.6.6 and
  1.19.6); those file-write and shell samples completed with and without it,
  no hang (receipts v1/v3, checker-verified); the flag's internal permission
  effect is Unknown (checker B-MAJ-03: a rejected bogus flag cannot
  distinguish an effective flag from an accepted no-op, and the effect was
  never exercised). The flag stays undocumented in `--help` on both; the
  move to the documented mechanism proceeds as decided — acceptance does not
  make an undocumented flag the documented posture.** **Claude: no change (founder §15.1, option A — the helper stays
  exactly as today and asks for nothing)**. No `driver_claude.go` or
  `argsafety.go` claude-entry change for a Claude posture in this epic; the
  user docs say plainly what the risk is — Anthropic advises this mode only
  for isolated machines — and that it suits isolated machines
  (`docs/agents.md`, FR-X1).
- **FR-E2**: `argsafety.go` entries follow the landed posture: the claude
  `--permission-mode` drop + redundant-bypass drop (`:96-125`) and the opencode
  bypass drop (`:199-208`) keep their comments true after the change (a drop
  whose reason no longer exists is removed or rewritten, never left lying) —
  for the landed programs: **OpenCode's** bypass-drop entry is rewritten to
  its new reason or removed with the drop it justified (B-E9); **Codex's**
  entries are a regression (B-E7 — unchanged and still true); **Claude's
  entries are not edited** — the Claude posture does not change (§15.1), so
  their comments stay true without edits.
- **FR-E3**: `src/components/agents/CommandPreview.tsx` lists the real args —
  its copy/drop listing matches any flag change (frontend, small). Prefer the
  server-computed preview it already renders; no second flag builder
  (round-2 simplicity note).
- **FR-E4**: Unchanged by design (D5): no Omnipus sandbox; env scrub + egress
  proxy (`external_dispatch.go:615-625`); unconditional auto-approve consent
  (`:1118-1123`). **Non-regression is an explicit FR with its own scenario and
  tests** (round-2 F07: B-E4 + unit tests over `prepareRunOptions` env
  scrub/proxy handling and consent approval — including the documented
  "no proxy injection when no proxy address" behavior).
- **FR-E5**: What a person sees when the tool itself refuses to run is a typed
  notice **only if** a capture shows a refusal that ends the run; otherwise
  refusals stay inside the helper chat as the tool reports them (CA design
  §2). Tested with a capture, not a guess (D9). Capture-dependent → stays
  OPEN until the capture exists.
- **FR-E6**: One real headless-run receipt per program under the landed
  posture (hands-on HO-5) before WP-E closes.
- **FR-E7 (OpenCode incompatible-database abort — a clear error, never
  "no answer"; added round 6 — CA, 23 Dec 2026, 12:31Z)**: When an OpenCode
  binary refuses to run against existing database state its schema does not
  match (recorded: 1.19.6 pointed at the pod 2.6.6's shared DB died with
  `Error: Unexpected error` / `Database is not empty and has no session
  table` — receipt v3 A1a: exit 1, stdout 0 bytes, stderr 85 bytes, 11 s, no
  model call, no hang), the helper's run must end as a **clearly reported
  fatal error** — the person is shown the typed failure sentence, shown and
  saved — never a silent stop with no answer. **Verified by reading, NOT
  run**: the driver already turns such a process-level abort into exactly one
  fatal error event carrying the stderr tail (`driver_opencode.go:248-268`:
  non-zero exit, no inline terminal event → `EventKindError`, `Fatal: true`,
  message `opencode exited: …\nstderr:\n<tail>`), and a fatal event goes
  down the typed CLI-failure path (`external_run_error.go:42-84`:
  classified, rendered from the catalogue, emitted, persisted; raw text to
  gateway.log only, ADR-051 B2). **What the helper screen shows (read
  today)**: the classified catalogue sentence — this wording matches no
  typed table today (`cli_failure_kinds.go:271-312`), so the person sees the
  **generic** `external_cli_failed` sentence (`LLMError.yaml:235-239`); the
  raw database wording itself is **not shown** on the screen (log-only by
  design). Whether this wording deserves its own typed entry stays with the
  catalogue's capture rule (FR-D3), not with this FR. **No code to merge
  database versions across OpenCode releases is added** (CA: not wanted).
  Tests: (a) a driver unit test with a fake process that exits 1 with that
  stderr — exactly one fatal error event, its message carries the stderr
  tail; (b) the helper-screen check — the run ends shown-and-saved as the
  typed failure sentence (today: the generic `external_cli_failed`
  sentence), not "no answer".

### WP-F — Screens show only usable options (scope addition 2)

- **FR-F1**: `AgentProfile.tsx` hides the Personality tab (today uncondition-
  ally rendered, `:2456`) and the Memory switch (already descriptor-disabled
  for 3p, `:1665-1666` — hiding it entirely is the change; the "allowed on all
  agents" comment at `:1630-1632` is stale and goes with the code) for
  `isExternalAgent`, the same way Tools/Skills are hidden (`:2458-2467`).
- **FR-F2 (rewritten — round-2 F06; UI wording fixed round-3 R2-F07)**: The
  server already refuses `memory_enabled` for subagent_3p on PUT — via
  `agentmutation.ValidateFields` (`externalUnsupported`,
  `pkg/agentmutation/policy.go:65-68`; check at `rest_agents_update.go:500`),
  not via `firstForbiddenSubagent3pField` (which lists only
  tools_cfg/skills/fallback_models/model_params/soul,
  `agent_field_rules.go:129-149`), and create already refuses it structurally
  (§5.2). WP-F's backend memory work is therefore **regression coverage**:
  tests pinning the existing PUT refusal, the descriptor's non-editability
  (`FieldDescriptors` uses the same validation, projected by
  `rest_agents.go::applyAgentEditableFields`), and `agentDraft.ts::
  buildAgentUpdate` behaviour (skips unchanged values, throws on changed
  protected fields, `:50-55`). **The UI side is covered by FR-F1/B-F1's
  absence test — there is deliberately no "disabled switch" UI regression**,
  because FR-F1 hides the switch for 3p (a hidden control cannot also be
  required to stay rendered-and-disabled; round-3 R2-F07). Native-agent
  memory behaviour unchanged. If the refusal copy should name the field more
  directly, that is a small separate error-copy item, not a new guard, and
  does not move the check site.
- **FR-F3 (rewritten — round-2 F01)**: **No tool policy is created or durably
  stored for third-party agents.** Today's baseline is the opposite of the
  map's claim: `agent_create_core.go::buildToolConfig` (`:403-446`) seeds a
  full enumerated policy map (`coreagent.NewCustomAgentToolsCfg`,
  `pkg/coreagent/seed.go:928+`; "subagent_3p … keeps the Worker seed"),
  backfills every known builtin tool with `ToolPolicyDeny`, and
  `persistAgentCreateLocked` (`:467-477`) stores it via
  `agentstore.CreateState` (`pkg/agentstore/state.go:412`, which strips
  nothing). The change: for subagent_3p, create leaves `b.ac.Tools` **nil**
  (representation per D11 — no `Tools` value persisted at all; coverage stays
  green through the reconciled global ceiling per ADR-077,
  `gateway_sandbox.go:233-283`; `ValidateToolPolicyCoverage` is **not**
  weakened or bypassed). The existing PUT refusal
  (`rest_tools.go:163-170` in `restAPIUpdateAgentTools.validateRequest`) is
  kept as a **regression**, not re-added — and it is **not** placed in
  `pkg/gateway/rest_tool_registry.go` (that file is the GET/read surface the
  PUT routes away from; `rest_agents.go:177` GET → registry, `:179` PUT →
  `updateAgentTools`; the legacy global tool-policies route is retired,
  `rest.go:958`). Nothing lands in `pkg/tools/` (clash avoidance, map §4).
  Regression: create → read → **restart** → the record still carries no
  policy map, and boot coverage reports no gaps.
- **FR-F4 (rewritten — founder §15.3, decision round)**: **No migration code
  and no live-record rewrite by this epic.** The old inert tool settings on
  **existing** third-party helper agents (e.g. the Test Lab coder agents'
  stored Deny maps) are cleaned **by hand on the live instance by the Mac
  team after #1969 lands**, with a copy of the records saved first (founder
  §15.3). This epic's deliverable for existing records is therefore **a
  hand-clean-up receipt from the Mac team — not a code change**: no migration
  code, no record-rewrite code, and no value-edit masquerading as removal
  (setting values changes policies; it does not remove a stored map). Until
  the receipt exists, existing records keep their inert entries (ruling §4:
  never read at run time — `external_dispatch.go:1118-1123` consults no
  policy). Scope-addition 2's "store no tool policy" outcome is delivered by
  FR-F3 for **newly created** agents and by the receipt for existing ones.
  **Verification is B-F6 (the receipt checks), not B-F3** — B-F3 tests
  new-agent creation and cannot verify a live-record clean-up (round-3
  R2-F07). This FR's row stays OPEN until the Mac team's receipt is in the
  epic evidence folder. *(audit-oracle — the receipt is the check.)*
- **FR-F5**: Sweep every other screen that lists agents with tool or
  permission options — agent pickers, tool/skill assignment, connected apps,
  the chat Auto-approve switch — and hide those options for third-party
  helpers. Exact component list produced by the audit pass; candidates per
  map: `src/components/chat/`, `src/components/settings/`,
  `src/components/skills/SkillsToolsPage.tsx` (that screen and its
  external-agent test are **directly changed by open PR #2189** — coordinate,
  round-2 F09). The audited screen list is **enumerated and frozen before the
  frontend ownership list is declared final**.
- **FR-F6**: One colocated UI test per screen (`*.test.tsx`) that fails if an
  option a third-party helper cannot use is shown for it (including that
  native-agent controls on the same screens stay usable — round-2 OPEN list).
- **FR-F7**: The hiding must not suggest Omnipus confines the CLI (ruling
  note): wherever the profile states permissions, it keeps the fact that the
  tool runs with its own settings (`docs/agents.md:392` sentence stays true).
  *(audit-oracle)*

### WP-G — Continue a finished helper (G15) — composed per D13 (CA addendum), round-3

- **FR-G1 (capture seam, rewritten per D13)**: Persist one internal field on
  the helper's lifecycle record — `cli_resume {program, conversation_id}` —
  beside the existing durable `ExternalRunStarted`
  (`pkg/session/lifecycle.go:287-298`, whose "not-wire-format" comment pattern
  is reused). **The reference capture needs the D13 seam**: `NativeConversationReporter`
  gains two methods — one reading the driver's captured native conversation
  id, one restoring a persisted id into a fresh driver before `ResumeWith`;
  `resumeNativeID` stays private (`runner.go:228-234`); `pkg/agent/runner`
  owns the methods, `pkg/agent` saves and restores. Today nothing of this
  exists (`NativeConversationReporter` is bool-only, `:348-360`; each driver's
  `ResumeWith` is instance-bound, §6). The holder persists
  `{program, conversation_id}` **atomically beside the durable started
  marker** when the driver first reports the id (drivers capture it on
  system/init `driver_claude.go:416-426`, thread.started
  `driver_codex.go:371-379`, session id `driver_opencode.go:431-433`), kept
  after the answer, read after a gateway restart, never exposed on any frame
  (D7). **Reference-write-failure outcomes pinned (D13; round-3 R2-F02 — v2's
  contradictory clause is withdrawn)**: the write failure never kills the
  live run; **while the retained holder exists, a follow-up still works**
  (the fast path needs no persisted reference — `reserveExternalConversation`
  serves it from the live driver, `external_run_session.go:353-385`); once
  the holder is gone (restart or episode-end release), the follow-up gets
  today's refusal sentence — no fabricated resume reference is invented. The
  strict pre-spawn started marker is untouched: its failure refuses the first
  run (`external_run_session.go:224-244`, `external_dispatch.go:439-447`).
- **FR-G2 (restoration, rewritten per D13)**: A person's message to a finished
  external helper whose `cli_resume` is set resumes that CLI conversation
  **after a restart or holder release**: **one restore point** — a single
  resolution step that, when the holder is absent and a persisted reference
  exists, constructs that program's fresh driver and restores the reference
  into it (D13's second method) — sits **in front of all three admission
  points** (`reserveExternalConversation` `:364-371`, `beginExternalRun`
  `:430-448`, `externalResumeMissing` `:470-484` asked in
  `runExternalCLISubTurn`, `external_dispatch.go:227-238`), so the revival is
  not refused before it begins and no guard re-derives the decision itself
  (not three copies). The in-memory retained driver stays the fast path;
  persistence is consulted only when the holder is gone (released at episode
  end `steer_launcher.go:1357-1372`, or after restart). Preserved unchanged:
  program/environment validation, owner/session/workspace checks, execution
  claims, reservations, Stop fencing, and the no-fresh-run rule (a needed
  resume never silently starts a fresh conversation). Binding: the restored
  reference is used only for the same program as the record's `program` field
  (a mismatch refuses — DS-5 row) and for the session/workspace of the record
  itself.
- **FR-G3**: When the record is missing, the persistence write failed (and the
  holder is gone), or the CLI rejects the stored id, the refusal is exactly
  today's saved sentence ("…its previous conversation can't be resumed. Start
  a new delegation." — `newResumeUnavailableRefusal`,
  `cli_failure_kinds.go:465-471`, via `refuseHumanHelperInput`), shown and
  saved as today. Resume flags per program (`--resume <id>` / `exec resume
  <id>` / `run --session <id>`) are already implemented in the drivers and
  are recorded in the WP-A capture receipts from each supported version's
  `--help` (CA ❓ discharged by receipt, not by guess).
- **FR-G4**: No wire change (D7): the browser already sends a normal chat
  message; every change is server-side.

### WP-H — Saved refusals in a reconnecting view (G19) — option A per D6 (CA addendum), round-3

- **FR-H1 (rewritten — option A)**: Two-layer marker (D6 + D12). **Persisted
  layer**: the transcript entry `AppendSessionRefusal` writes
  (`session_refusal.go:47-84`) gains a refused-input marker (a session-store
  field on `TranscriptEntry`, `pkg/session/daypartition.go:339+` — none
  exists today, controlled grep exit 1; sole writer `AppendSessionRefusal`;
  entries written before the field default to false on read). **Wire layer —
  two contract edits, one commit (D6)**: (a)
  `contracts/components/schemas/ReplayErrorFrame.yaml` gains an optional
  `refused_input: boolean` (absent = false), **projected by
  `pkg/gateway/replay.go::buildReplayErrorFrame` (`:1670-1699`) from the
  persisted fact** — replay renders what was saved, not reconstructed error
  text; its stale description — today it claims the frame is produced only by
  rate-limit and provider failures (`ReplayErrorFrame.yaml:2-13`, Verified
  stale) — is corrected. (b) `contracts/components/schemas/ErrorFrame.yaml`
  gains an optional `entry_id` (string) = the saved refusal row's id, and the
  same field appears in `pkg/gateway/inboundschemas/ErrorFrame.yaml` — that
  copy is produced by `scripts/gen-contracts.sh` (never edited by hand); the
  WP-H backend owner edits the contract schema and commits **in one commit**
  the regenerated copy and both generated trees (CA addendum; verified this round that no other
  open PR touches these two files except #1343, which rebases over WP-H per
  D15). `entry_id` on `ReplayErrorFrame` stays the dedup key (`:34-40`) and
  keeps meaning the refusal row's id — the same id the live frame now also
  carries. No new error code, no new kind (D6).
- **FR-H2 (save-first, + round-3 no-id-on-failure pin)**:
  `refuseHumanHelperInput` appends the saved refusal **before** emitting the
  live notice (today the live error is emitted first,
  `session_refusal.go:132-137`, Verified), so the live notice can carry the
  saved row's id. **Save-failure behaviour pinned** (round-2 F04 scenario 4;
  CA addendum): on save failure the live refusal is still shown, truthfully
  followed by the existing not-saved warning (`helperRefusalNotSavedText`),
  the emitted notice carries **no** `entry_id` (none exists — none is
  fabricated; **the "couldn't save" notice never has one**, CA), and the
  person's turn is not terminated. The task-chat path's own not-saved notice
  (`taskChatRefusalNotSavedText`, `ws_task_chat_refusal.go:38-44`) is
  unchanged and likewise never carries an id.
- **FR-H3 (rewritten — three paths pinned, option A; carrier ownership
  completed round-4 R3-F05)**: The refusal row id rides whichever carrier
  each path uses, and the two ids stay distinct (D12):
  - **Helper chat, tagged sender** (the browser always tags): the live
    message-scoped `ErrorFrame` now carries `entry_id` = the saved refusal
    row's id (option A). The SPA's existing live path already reads and
    threads it (§4: `frames.ts:1869` → `appendMessageScopedRefusal` → the
    helpers `error-notice-frames.ts:27/:67`) — **the frame reader needs no
    change on this path, but the helpers' dedup predicate does**: it must
    gain the canonical-id half of the shared check (FR-H5, round-4 R3-F01),
    or a history-first arrival of the saved row duplicates the notice.
    `ErrorPayload.RefusedInputEntryID` keeps its existing
    meaning — the **person's** refused message id feeding
    `clientMessageIDLookup` (`ws_refused_input.go:35-67`) and the failed tick
    — and is **not** repurposed.
  - **Helper chat, untagged sender** (no client message id — today a
    `replay_message` system notice with a fresh `uuid.NewString()`,
    `ws_refused_input.go:53-58`): the notice id becomes the saved **refusal
    row's** id, so both the SPA's outer positive-id branch (live-first) and
    the shared-check extension (replay-first, FR-H5) match it.
  - **Task chat**: `refuseTaskChat` already saves first
    (`ws_task_chat_refusal.go:110-115`, Verified) — but it today **discards
    the saved entry** (`_, saveErr := …AppendSessionRefusal(…)`, `:116`) and
    its carrier `sendRecipientRefusalError` (`pkg/gateway/ws_recipient.go:
    204-217`) accepts no saved-row id (Verified, round-4 R3-F05). The change,
    owned by WP-H in a serial window before WP-I touches the same file (§11):
    `refuseTaskChat` keeps the returned entry and passes its id **only when
    the save succeeded**; `sendRecipientRefusalError` gains an optional
    saved-row-id parameter that sets the frame's `entry_id` (changing this
    shared builder is the small option taken — it is shared by the task-chat
    and recipient send paths only; the helper tagged path builds its own
    ErrorFrame in `ws_refused_input.go:35-67` and publishes it through the
    session hub, so the saved-row id is added there separately (FR-H3),
    keeping its typed payload and failed tick — no second builder, no
    redesign). The not-saved notice call
    passes no id (FR-H2). Message scoping (session + `client_message_id`) and
    the ordering are unchanged on this path.
  **Requirement pinned for all three paths** (the CA's live-ID rule): after a
  reconnect — however late the replay's event timestamp is, even after a newer
  user message, and whichever arrived first (live, replay, or the saved row
  via history) — exactly one copy of the refusal is visible (FR-H5, B-H6,
  B-H9).
- **FR-H4 (unchanged from v2)**: The SPA keys "this is a refusal notice" on
  `refused_input`, never on "no error code". Verified current behaviour: the
  `replay_error` case looks for a live copy first (outer positive-id branch,
  then `findLiveCopyOfSavedError`, `replay-and-status-frames.ts:1072-1077`,
  `:1017-1041`) and, when none is found, **coalesces the replayed error into
  the trailing streaming assistant bubble** (case comment at `:1049-1064` —
  "a partial assistant reply followed by the error in the same turn is one
  logical unit"). That coalesce path is what turns a reconnecting view's
  healthy answer into an error (G19 case 1): with `refused_input` set, the
  frame must route to the refusal-notice path instead (message-scoped-notice
  shape, like the live C2 branch in `src/store/chat/slices/frames.ts` — keyed
  there on `client_message_id`, which replayed frames do not carry). A
  replayed refusal that arrives while an answer is streaming must show the
  refusal sentence and leave the streaming answer healthy.
- **FR-H5 (rewritten — one shared check, every arrival site; completed
  round-4 R3-F01)**: **One shared check** — "is this record already shown?":
  `m.errorEntryId === id || m.id === id` (CA addendum; §2) — is the single
  identity oracle at every SPA arrival site. The CA addendum names the sites:
  "used in the live refusal, `replay_error` and `replayAlreadyApplied"`.
  Round 3 wrongly marked the live sites as already implementing the full
  predicate; verified this round (R3-F01), they implement only the
  `errorEntryId` half, so the shared check is **extended** into them:
  1. **Live refusal helpers — the predicate extension (SPA change)**:
     `error-notice-frames.ts:27` (`appendErrorNotice`) and `:67`
     (`appendSystemErrorNotice`) and the non-scoped per-bucket pre-check
     (`frames.ts:1980-1982`) today check `m.errorEntryId === id` only.
     Each gains the `|| m.id === id` half. The frame reader's field
     threading (`frames.ts:1869`/`:1936`) is already correct and is **not**
     the change.
  2. **`replay_error` arrival — already present**: the outer positive-id
     branch (`:1072-1077`) already checks both id forms, before the legacy
     matcher — reused, not duplicated.
  3. **`replay_message` arrival (`replayAlreadyApplied`) — the extension**:
     today it checks canonical message ids / merged-id sets only
     (`:714-760`, `:748`), never `errorEntryId`. The extension makes it also
     match `errorEntryId === messageId`.
  **Two verified counterexamples pin why both halves are needed** (constraints
  on this design, not runtime claims):
  - **Reverse order (round-3, checker R2-F01, verified in code)**: replay
    first renders via `appendSystemErrorNotice(b, display, X)` (generated row
    id, `errorEntryId = X`, `error-notice-frames.ts:47-62`); a later live
    untagged notice with id `X` finds no canonical-id match in
    `replayAlreadyApplied` and renders a second copy — closed by change 3.
  - **History-first (round-4, checker R3-F01, verified in code)**: a saved
    refusal row loaded from REST/history sits in the bucket as its own
    canonical row — `sessions.ts:824` maps a saved system error to
    `id: raw.id` with no `errorEntryId`; `history-merge.ts:389-408` adopts a
    live error owner only when one exists. A later tagged live frame (helper
    coded, or uncoded task chat) carrying `entry_id = X` matches neither
    `errorEntryId` under today's helpers — a second notice is appended —
    closed by change 1. The legacy matcher's text+code+same-moment heuristic
    does not save the case (a task-chat refusal row is role system/status
    error with the row id as canonical id; `findLiveCopyOfSavedError`
    requires the live copy to carry no entry id and matches on content
    heuristics only).
  No other matcher branch and no new parameter is added; the legacy matcher
  (`findLiveCopyOfSavedError`, `:1017-1041`: text + code + same-moment
  window, live copy must carry no entry id) stays **only** for rows without
  identity (frames that predate the field). Reverse arrival order (B-H6) and
  canonical-history-first order (B-H9 — uncoded task-chat path and the coded
  tagged path: one notice, failed-tick correlation preserved, healthy stream
  unaffected) are **tested explicitly** — this static analysis does not
  claim the runtime behaves until its tests pass.

### WP-I — Task-run chats (G16 + H3 + G17-regression) — rewritten, round-2 F02

- **FR-I1 (G16)**: A web-chat frame addressed to a session that is a task run
  of the same external worker **with a CLI run in flight** is delivered to
  that CLI conversation. The controlling refusal is **not** the worker gate —
  it is the earlier classifier/adoption path (round-2 F02): `resolveTargetAgent`
  classifies the frame (`classifyExternalTaskRunChat`,
  `websocket_chat.go:601`/`ws_task_chat_refusal.go:69-95` — today it tests
  only SteeredBy/Is3P/Origin, **no liveness**) and `adoptExistingSession`
  refuses it (`refuseTaskChat`, `websocket_chat.go:997-1002` /
  `ws_task_chat_refusal.go:98-125` — saves the refusal, not the person's
  input, publishes nothing to the bus) **before** the worker gate is reached.
  The change therefore covers **both** interception points: (a) the classifier
  returns "not a refusal" for a task-origin 3p worker session whose CLI run is
  in flight (the exported liveness query built on `liveExternalTaskRecord`,
  `steer_route.go:166` — **this file is the query's home**, §11) so the frame
  proceeds through normal intake (saved person row → bus →
  `deliverHumanExternalCLIInput`, whose bus-level branch already exists,
  `steer_route.go:88-105`); (b) the worker gate (`websocket_chat.go:631-644`)
  exempts that same live case, otherwise it still refuses the admitted frame
  ("this agent is a worker and cannot be a chat target"). The agent's own
  worker guard stays as the second check (epic). **A security-lead review of
  the relaxed gate happens before any code** (epic requirement). Pinned
  behaviours (round-2 F02): live admission as above; **lifecycle-read failure
  still refuses** (`taskChatReadFailureText`, `ws_task_chat_refusal.go:31-36`
  — never collapsed into ordinary absence and admitted); untraced startup
  window → FR-I2's refusal; finished task runs keep today's refusal (out of
  G16's scope — a finished task chat is not a live conversation; recorded in
  DS-8); the person's message is persisted through normal intake only on the
  delivered path. Admission must preserve the existing owner/session/workspace
  validation order (classification acts only after session/workspace checks
  pass — `architect F2` comment, `websocket_chat.go:997`).
- **FR-I2 (startup window)**: A message sent while the task run is accepted
  but its CLI run is not yet traced (so `liveExternalTaskRecord` is nil) is
  **refused with the approved queued-helper sentence (WP-L), shown and saved**
  — never silently dropped, never queued into an unknown consumer (Q6 resolved
  by the CA, 23 Dec 2026, 08:32Z: refuse during start-up with the approved
  sentence). This refusal flows through the same
  classifier/refuseTaskChat machinery (with the startup-window sentence
  replacing the task refusal sentence), so it stays shown-and-saved.
- **FR-I3 (H3)**: Task runs stream live: the task-run external body enables
  the live path (`ts.externalLiveOutput`, today set only at
  `steer_turn_body.go:203`; the flag's own comment says "Other external
  callers (the task path) leave it false", `turn.go:632-637`; the save-only
  fallback is `external_live_view.go:38-40`). The dedup-by-id scheme
  (`recordExternalOutput`: live text under the id of its saved row,
  `external_live_view.go:34-45`) applies unchanged, so a reload never shows
  text twice. **Which body sets the flag — Q10 resolved by the CA, 23 Dec
  2026, 08:32Z: the task-run body sets it.** The task-run external body
  (`pkg/agent/task_executor_run.go`, which today constructs the turn without
  the flag, `:712`) sets `ts.externalLiveOutput` before the run; the steered
  body (`steer_turn_body.go:203`) and `recordExternalOutput` stay untouched;
  a fixture test proves live ids == saved row ids.
- **FR-I4 (G17 — regression only)**: The external-CLI task answer stays saved
  exactly once (`saveRunTurnAnswer` guard `state.externalCLI`,
  `task_run_loop.go:892`, commit `9fc9e8118`; §5.1). Add/keep a test proving
  an external-CLI task answer appears once after a reload; no behaviour change
  is planned. (Map correction — the map's G17 fix item is dropped.)
- **FR-I5 (docs)**: `docs/agents.md:342` (the "is refused, for now" task-chat
  paragraph, Verified) is rewritten to the new behaviour: what a person may
  send, when it interrupts vs queues, the startup-window refusal, and that a
  finished task chat still refuses. *(audit-oracle)*
- **Dependency**: WP-I is scheduled last in the backend lane; PR #2197 (Team C)
  touches `task_run_loop.go` and lands first (map §4).

### WP-J — Save-failure warnings (H2; H1 closed by the founder's §15.2 answer — decision round)

- **FR-J1 (H2, rewritten per the CA ruling)**: `finishSteeredGoalTurn` gets
  the transcript-save warning the non-goal completion path already has
  (`withSaveFailureWarning` called at `steer_completion.go:122` only; the goal
  path `:626-705` has none, Verified). Reuse `transcriptSaveFailedNeutral`
  (`:1236-1240`) — same neutral sentence, placed by the existing
  `withSaveFailureWarning` rules. **Scope resolved against the pinned head
  (round-3 R2-F05)**: a goal-bearing **external** helper cannot exist — the
  launch refuses it before any write (`steer_launcher.go:157-165`,
  `ErrDelegateGoalUnsupported`; rendered at `delegate_run.go:94-103`;
  protected by `opencode_gate_r4_goal_refusal_test.go`) — **and that refusal
  stays** (no goal support for external helpers is added by this epic; #1973
  is not implemented here). The launchable goal path is a **native** steered
  helper, so B-J1 tests the supported path: a native goal-bearing helper whose
  save failed, through the real adjudication/continuation composition
  (`checkGoalLoopAfterTurn` → follow-ups → completion, `:663-705`) to the
  actual parent result — not an isolated invocation of the warning formatter.
  Dead/failed/stopped goal turns already route to common completion (`:651-661`)
  and are warned there — FR-J1 covers the successful goal completion only,
  adds no duplicate warning there, and distinguishes a cancellation reaching
  common completion from an accepted Stop (which exits earlier,
  `steer_launcher.go:1374-1377`; the stopped path ships no warning — H1 is
  closed by §15.2, FR-J2 removed).
- **Removed in this decision round — FR-J2 (H1); H1 is closed (founder §15.2
  + CA 09:34Z)**: the founder fixed the stopped sentence, so a prepared
  warning path for the stopped case would have no user — the preparation and
  its scenario B-J2 are gone. **What the parent sees on a stopped helper:
  today's sentence stays — "The helper was stopped by <who>. It will not
  resume on its own." (`helper_event_stop.go:24`) — and nothing about
  missing messages. ANSWERED (founder, 23 Dec 2026, 13:41Z, option A): the
  A/B follow-up is closed, the shorter "This helper was stopped." is not
  taken, and no stopped-text change ships in this epic (§15.2, §21).** The baseline fact stays true and unchanged: a Stop
  exits `disposeSteeredTurnResult` before any completion/warning work
  (`steer_launcher.go:1374-1377`), so no warning attaches there today and
  none is added. A failed history save stays a **server log line** — that log
  line already exists today and no change is planned:
  `announceExternalSaveFailure` (`external_live_view.go:363-382`) logs every
  external-CLI transcript-save failure at error level with the raw cause
  (`:368-369`, once per turn), called from the steered drain
  (`steer_turn_drain.go:348`), the task finalizer
  (`task_external_live_done.go:46`, `:78`) and `finishExternalLiveView`
  (`:111`, `:128`). The existing normal stopped/non-failed lifecycle
  behaviour is unchanged.
- **FR-J3 (rewritten — option A)**: No new error code; no new kind (D6). The
  only contract edits in this epic are the two G19 schema changes of FR-H1
  (`ErrorFrame.yaml` + its inbound copy: optional `entry_id`;
  `ReplayErrorFrame.yaml`: optional `refused_input` + corrected stale
  description), made by the WP-H backend owner in one commit with regenerated
  trees — **v2's "no ErrorFrame.yaml change" clause is withdrawn (CA
  addendum)**. **Evidence**: a contract-diff audit row — `git diff` over
  `contracts/` at the epic's landing shows exactly those edits and no others,
  and `make verify-contracts` is green (round-3 R2-F07: this FR's verification
  is the named audit, stated here). *(audit-oracle)*

### WP-K — Picker and auth-guess polish (G12, G10)

- **FR-K1 (G12)**: The program label reads "OpenCode" everywhere it names the
  program: `src/components/agents/ExecutorSelector.tsx:43` and
  `src/components/settings/ThirdPartyAgentsSection.tsx:51` (both lowercase
  today, Verified); any other lowercase occurrence found by the sweep gets the
  same fix (display labels only — protocol ids stay lowercase, round-2
  ledger row on G12).
- **FR-K2 (G10; labels narrowed round-3 R2-F09)**: Both auth guesses become
  honest. Claude: `claudeAuthFilePresent` stops accepting a bare
  `~/.claude.json` (today one of `.credentials.json`/`credentials.json` under
  the config dir **or** any non-empty `~/.claude.json`, `conntest.go:339-357`
  — a machine that never signed in shows "ready"). OpenCode: the evidence set
  covers what OpenCode actually honours at run time (today only `auth.json` +
  `OPENAI_API_KEY`/`ANTHROPIC_API_KEY`, `conntest.go:108-117`, `:359-373` — an
  OpenRouter-key setup reads "not authenticated"). The exact evidence list per
  program is pinned from real-install checks (Q9 resolved by the CA, 23 Dec
  2026, 08:32Z: **only sign-ins that are really honoured** may count as
  evidence — a file merely present or a key exported but unused is not
  evidence); "supported
  evidence" means the credential mechanism the installed CLI documents and
  demonstrably honours (receipt: its docs/config plus a real check); when the
  evidence is absent the test says "not verified" honestly rather than
  guessing a state — **"not verified" = reported as unauthenticated-unverified,
  never "ready"** (round-2). Labels narrowed: "ready" today requires binary
  presence + a successful version handshake + the credential evidence
  (`conntest.go:221-250` — the bare-file acceptance is one gate of several,
  and none of it verifies a working account); what a specific installed CLI
  honours at run time is settled by the real-install receipts, not assumed
  (the evidence rule itself is decided per Q9 — §14). This FR has a scheduled
  backend implementation step (§11 backend order step 10).
- **FR-K3**: `conntest_test.go` updated; SPA label tests colocated.

### WP-L — Queued-helper refusal sentence (G18)

- **FR-L1**: A message typed into an external helper that is queued **or
  dispatched but not yet started** gets its own approved sentence, shown
  **and saved** via `AppendSessionRefusal` (today this path keeps the old
  generic unsaved line — `humanHelperRefusal` deliberately does not classify
  it, `session_refusal.go:96-112`, Verified). Both sub-cases and the
  save-failure case are rows in DS-9 (queued; dispatched-unstarted; save
  failure → live sentence + truthful not-saved notice — round-2 F07).
- **FR-L2**: The sentence is drafted by prometheus and approved by the founder
  flow **before coding** (D10, epic G18 = founder decision Q19 A). Until
  approved, WP-L does not start. Evidence link: the approved sentence + the
  founder receipt live in the epic evidence folder before implementation;
  B-L2/audit row checks that order (round-2 F07). *(audit-oracle)*

### Cross-cutting

- **FR-X1 (docs)**: `docs/agents.md` is updated wherever behaviour changes
  (FR-B6, FR-C5, FR-I5, WP-E posture sentences — including §15.1's Claude
  risk note: the helper asks for nothing and Anthropic advises this mode only
  for isolated machines; `docs/settings.md` if the
  posture sentence changes); docs-verifier audits the sweep (repo CLAUDE.md
  makes the doc mandatory). *(audit-oracle)*
- **FR-X2 (rewritten — round-2 F13; scenario link fixed round-3 R2-F07)**:
  The map's backup carry-over
  (`origin/backup/mac-2026-12-23/opencode-tests`, commit `382afb7b8`,
  "stabilizes `u2_cascade_lock_serialization_test.go`") is **already present
  on this line**: `382afb7b8` is not an ancestor of the checked head, but its
  test file is **blob-identical** (`29c86f8acbed27d8f1d12a3f7127f0fa04fbb168`)
  to the copy landed under `c779b8043a5645750467373b41c93740c849c381`, which
  **is** an ancestor (`git merge-base --is-ancestor` exit 0; the map's
  `58349f98c` is also already an ancestor, exit 0), and the current worktree
  file has moved further (blob `3447ebc1…`, a later stronger shard-aware
  boundary check, `pkg/agent/u2_cascade_lock_serialization_test.go:78-86`,
  `:134-157`). **No import, cherry-pick or re-land happens**; the current
  test is kept and its suite run is part of the epic's own-test rule. The
  receipt (ancestry + blob hashes) is recorded in the epic evidence folder;
  if execution reveals genuinely missing content, the lead-confirmation rule
  applies before anything is carried over. Its scenario is **B-X2** (declared
  below) — v2's "B-A4-style receipt" named no declared scenario (round-3
  R2-F07). *(audit-oracle)*
- **FR-X3**: Contract files and their ownership (map §2): backend lead owns
  `ReplayErrorFrame.yaml` **and both G19 schema files** (WP-H, option A),
  `contracts/openapi.yaml` + agent/tool schemas (WP-F, only if editable
  fields are listed per kind), regenerates `pkg/api/generated/` +
  `src/lib/api/generated/` via `scripts/gen-contracts.sh`; `make
  verify-contracts` gates it; the frontend never hand-edits generated
  TypeScript (it consumes; generated files under the backend's generation
  ownership are a deliberate exception, not a frontend edit surface —
  round-2 F09). WP-B/C/E/G/I/J add no new wire shape.

## 8. Explicit non-behaviors

1. No new Settings screen or per-CLI permission picker (D1).
2. No Omnipus sandbox around the CLIs; env scrub/egress/consent unchanged (D5).
3. No new error codes or kinds for G19 (D6); no wire exposure of `cli_resume`
   (D7); **no ErrorFrame edit beyond option A's optional `entry_id`** (and its
   inbound copy) — no other ErrorFrame change in this epic (FR-H1/FR-J3).
4. No guessed wording, flag or stream shape anywhere (D9): each table entry
   traces to a capture or a named document source. No invented founder
   decisions either: pending founder items stay pending (§15).
5. Nothing in `pkg/tools/` for the tool-policy work (clash avoidance, map §4).
6. OpenCode's ~2 s follow-up queueing window, Codex's workspace sandbox,
   OpenCode's `provider/model` requirement, and word-by-word streaming stay as
   they are (epic out-of-scope).
7. G9's silent part stays fixed; only an optional user-visible surfacing of the
   existing run-log warning could be added and is not required by this epic.
8. **No weakening of `config.ValidateToolPolicyCoverage`** to make the
   policy-free create green (round-2 F01); coverage stays satisfied through
   the ADR-077 global ceiling.
9. **No change to the Runtime test-message consent policy** (D14, CA
   addendum): the nil-ConsentHandler denial and
   `TestPostAgentsExecutorSmokeTest_PermissionRequestDeniedByDefault` stay
   exactly as they are; there is no founder question; the driver mapping is
   the fix. If a recorded capture still yields a genuine PermissionRequest
   after FR-B2, the case returns to the CA (round-2 F05 → round-3 D14).
10. **No re-import of the `u2_cascade_lock_serialization_test.go` stabilization**
    — its content is already on this line (FR-X2, round-2 F13).
11. **Nothing about missing messages ships in the stopped path** (founder
    §15.2; H1 closed by the decision): the stopped helper's parent notice
    carries no missing-messages text, and the wording is decided — today's
    sentence stays (founder 13:41Z, option A; §15.2) — no save-failure warning, no
    substitute or interim copy attaches to it (a failed history save stays a
    server log line, `external_live_view.go:368-369`).
12. **No goal support for external helpers is added** (round-3 R2-F05): the
    launch refusal (`ErrDelegateGoalUnsupported`) and its protecting test stay;
    B-J1 tests the supported native goal path only.
13. **No external-goal waiting on #1343** (D15): WP-H does not gate on it;
    whoever resumes #1343 rebases over WP-H.

## 9. BDD scenarios (Given / When / Then)

**Captures and process (WP-A)**

- **B-A1 capture provenance**: Given a capture directory for a program
  version, When its receipt is checked, Then it names the program version,
  exact args, date and capturer, and the bytes match that run (no synthesis).
- **B-A2 supported version (rewritten — round-3 R2-F07)**: Given the installed
  CLI version recorded in the receipt, When the fixture test selects its
  capture set, Then it uses the directory for that recorded version. A
  mismatch between the receipt's recorded version and the capture directory a
  test would use is an **evidence-gate failure recorded OPEN — never a silent
  skip and never a silent pass on another version's bytes**. The recorded-byte
  process harness supplies its own version stub (the OpenCode fixtures' stub
  binary reports its own version, `driver_opencode_226_r2_test.go::opencode226R2Stub`),
  so replaying recorded bytes does not depend on the installed binary, and a
  missing capture for a needed shape is an OPEN item of the evidence gate
  (FR-A4), not a green lane.
- **B-A3 full-driver replay**: Given any capture in the set, When the
  process-level fixture test drives the full driver over the captured bytes,
  Then the emitted RunEvent sequence matches the pinned expectations for that
  capture.
- **B-A4 unavailable capture**: Given a capture that could not be produced
  honestly, When the epic evidence is checked, Then it records Unknown + why,
  and every dependent FR/table row is still marked capture-gated (OPEN), not
  passed. *(audit-oracle)*

**Claude connector (WP-B)**

- **B-B1 answer once**: Given a captured Claude run whose final assistant text
  equals the `result` text, When the fixture test drives the driver over the
  capture, Then exactly one Output event carries the answer and the run ends
  with End.
- **B-B2 tool-only answer**: Given a captured run with tool calls and no
  assistant text events, When driven, Then the result text (the only copy of
  the answer) is emitted exactly once. (Conditional on the capture showing
  this shape exists; stays OPEN otherwise.)
- **B-B3 live tool rows**: Given a captured run with one `tool_use` block and
  its `user`-event `tool_result`, When driven, Then a ToolCall event and a
  later ToolResult event are emitted, and no permission prompt is raised to a
  person.
- **B-B4 pre-tool text kept**: Given an assistant message with text followed by
  `tool_use`, When driven, Then the text is emitted before the tool event.
- **B-B5 typed turn limit**: Given a `turnlimit` capture ending in
  `error_max_turns`, When driven, Then the run ends in a fatal error whose
  classification is the typed turn-limit notice, not a success.
- **B-B6 error cause kept**: Given a captured `error_during_execution` with a
  non-empty `errors` list, When driven, Then the error message is the list's
  cause, not "unknown error from claude".
- **B-B7 is_error authority across subtypes**: Given a result event with
  `is_error: true` on a non-success (or capture-unknown) subtype, When driven,
  Then the run ends fatally — the authority is not skipped outside `success`.
- **B-B8 G11 endpoint (rewritten — D14)**: Given the Runtime "Send a test
  message" endpoint regression running the real Claude dispatcher over the
  FR-A1 `tool.stdout.ndjson` capture bytes (stub-script-binary technique),
  When the recorded run carries a tool call, Then the endpoint reports
  success with ToolCall/ToolResult events and no PermissionRequest deny — the
  consent policy is untouched and the denial test passes unchanged. If the
  capture still yields a genuine PermissionRequest after FR-B2, this scenario
  is recorded OPEN and returns to the CA.
- **B-B9 one message streamed as several events counts once (new — round 6,
  Q3; ids neutralized round 7)**: Given the `multievent` capture (three
  `assistant` events sharing one message id — **message A** — then a second
  message, **message B**, native `num_turns: 2`), When the fixture test
  drives the driver over it
  with the cap at or above 2, Then the Omnipus turn count is **2, not 4**;
  and given the same capture with cap 1, Then the backstop does **not** stop
  the run because 3 events streamed (one message = one turn). The
  counter/backstop stop ordering is decided (round 8): the native
  `error_max_turns` cap fires before any Omnipus backstop stop (pinned over
  the `turnlimit` capture — FR-B5); the backstop keeps today's
  greater-than comparison over the per-message-id count, and an assistant
  event without an id counts as one. No OPEN design point remains here.

**Codex connector (WP-C)**

- **B-C1 tool activity**: Given a captured `tool` run containing
  `command_execution`/`file_change`/`mcp_tool_call` items, When driven, Then
  each item yields one ToolCall and, on completion, one ToolResult with its
  exit/output (a started/completed pair never counts twice).
- **B-C2 cap fires**: Given a multi-tool capture and configured cap `N`, When
  driven, Then the run terminates with the typed turn-limit notice when the
  observed unique completed-item count reaches `N` (DS-3 boundary sequences).
- **B-C3 resume sandbox (rewritten — round 7, Q2 closed)**: Given the
  driver's landed resume branch, When a thread is resumed, Then the spawned
  command carries `-c 'sandbox_mode="workspace-write"'` — a user's
  `--sandbox read-only` translated, never appended, a widening override
  does not win, `danger-full-access` blocked (B-C6/B-C7/B-C8) — and the
  HO-4 proof run records the effective configuration (write halves met,
  runs 5–6; the network half OPEN).
- **B-C4 out of credit**: Given each of the four source-code texts of FR-C4 (the full original sentence including the curly apostrophe; one with a time; marked "from the source code, not seen live"), When
  classified, Then the notice is the out-of-credit **variant**, not the
  generic and not the rate-limit sentence.
- **B-C5 genuine rate limit stays rate limit**: Given a captured genuine
  rate-limit wording from the same program, When classified, Then it is the
  rate-limit sentence — a different kind from B-C4's (round-2 F08).
- **B-C6 resume carries workspace-write (new — round 7, Q2 closed; default
  value from the one sandbox function — round 8)**: Given the driver's
  resume branch, When a thread is resumed with the landed args,
  Then the spawned command carries `-c 'sandbox_mode="workspace-write"'` and
  never the rejected `--sandbox` flag (asserted on the built argv; no
  recording needed). With no person's wish the one sandbox function outputs
  the default, workspace-write (round 8).
- **B-C7 resume carries read-only when set (new — round 7, Q2 closed; start
  corrected round 8)**: Given the person's wish `--sandbox read-only` —
  recorded fact (round 8, verified 23 Dec by running the installed Codex
  parser, no model): today, before the fix, that wish breaks the first run
  outright, because two sandbox settings in one first-run command make
  Codex refuse to start (exit 2, "cannot be used multiple times"; `-s`
  counts as `--sandbox`) — When that thread is resumed (after the landed
  fix translates the wish), Then the resume command carries
  `-c sandbox_mode="read-only"` — translated, never appended — so the
  resumed run never gets more rights than the first run.
- **B-C8 danger-full-access never passes on resume (new — round 7, Q2
  closed; output space pinned round 8)**: Given a resume request that asks
  for wider rights (a person's extra argument that asks for wider rights), When the
  driver builds the resume args, Then our decided value wins and
  `danger-full-access` never reaches the spawned command (a resumed run is
  never wider than its first run; the one sandbox function's output is only
  ever `read-only` or `workspace-write` — `danger-full-access` is never
  output, on a first run or a resume — round 8).
- **B-C9 badmodel warning item dropped, the error reaches the chat (new —
  round 7, CA)**: Given the recorded `badmodel` stream shape (a non-fatal
  `error` item with `severity: "warning"`, then the fatal error and
  `turn.failed` — wpa-report-v6), When the fixture test drives the driver
  over the `badmodel` capture (the Codex recordings exist — `0a671b525` on
  `work/1969-wpa-public-1`, round 8 — so this test can start now), Then the
  warning item produces no user-visible content (dropped — accepted per the
  CA) and the run still ends as a typed fatal error that reaches the helper
  chat.
- **B-C10 exactly one sandbox setting, first run and resume (new — round 8,
  CA)**: Given a person's extra argument `--sandbox read-only` (and,
  separately, `-s read-only`), When the first-run command is built, Then it
  contains exactly one sandbox setting, `read-only` — the extra argument is
  removed from the extra arguments and read by the one sandbox function
  (translated, not appended; today, before the fix, the second setting
  makes Codex refuse to start, exit 2); and the same wish on a resume gives
  exactly one setting, `read-only` (carried in the resume config form
  ruled in round 7). Red test: argv-assertion on the built command; no
  recording needed.

**Same failure → same notice (WP-D)**

- **B-D1 structured types**: Given each program's captured model-unavailable
  failure, When classified, Then all three produce
  `CodeExternalCLIModelUnavailable` (same sentence).
- **B-D2 sign-in**: Given each program's captured (or documented-sourced)
  sign-in refusal, When classified, Then all three produce
  `CodeExternalCLINeedsSignin`.
- **B-D3 2.x typing kept**: Given a captured OpenCode 2.x `provider.no-route`
  error, When classified, Then typing is unchanged from today.
- **B-D4 kind parity across programs (rewritten — round-3 R2-F03)**: Given the
  **same** captured failure kind (e.g. out of credit) on every program, When
  classified and rendered, Then each program yields the **same code, same
  variant, same retryability, and the same catalogue template** with only its
  own `{cli}`/`{model}`/`{n}` slot values differing — program-name
  substitutions are not asserted as byte-identical sentences, and a build
  that classifies one program's billing failure as rate limiting **fails**
  this scenario even though the rendered sentences differ. (Companion rule,
  asserted by B-C4/B-C5 and DS-4: different kinds that share a code must
  render their different templates.)

**Permission posture (WP-E)**

- **B-E1 supported flags**: Given the real headless run under the landed
  OpenCode posture, When the run meets an action that would ask, Then the run
  proceeds (no hang) and the receipt shows only documented flags.
- **B-E2 preview truth**: Given the landed posture, When the Runtime tab
  renders the command preview, Then it lists exactly the args the driver
  passes.
- **B-E4 boundary unchanged (non-regression)**: Given a normal external run,
  When its environment, proxy injection and consent are inspected, Then they
  match today's behavior exactly (scrubbed env, proxy only when an address
  exists, unconditional auto-approve) — no new sandbox, no new approval UI.
- **B-E5 tool self-refusal visibility**: Given a capture of a refusal that
  ends the run, When the run fails, Then the typed notice appears; given no
  such capture, Then nothing new surfaces (capture-gated; OPEN until then).
- **B-E6 posture receipts**: Given each program, When WP-E closes, Then one
  real headless-run receipt per program under the landed posture exists
  (HO-5).
- **B-E7 Codex posture unchanged (new — round-3 R2-F07)**: Given the landed
  WP-E, When a Codex run's argv is inspected and the `argsafety_test.go`
  comment-truth rows run, Then Codex's flags match today exactly and the
  argsafety entries' comments remain true.
- **B-E9 OpenCode argument-filter truth (new — round-4 R3-F06)**: Given the
  landed OpenCode posture (FR-E1 replaced the driver's unconditional
  `--dangerously-skip-permissions`), When the `argsafety.go` opencode
  comment-truth rows run and a filtered argv is inspected, Then the
  bypass-drop entry's **reason is true of the landed posture** — today it
  says the dropped copy is redundant because the driver's own flag "is
  already applied unconditionally" (`argsafety.go:199-210`), which FR-E1
  makes false, so the entry is rewritten to its new reason (or removed with
  the drop it justified, per FR-E2) and the filter still drops a redundant
  or dangerous bypass copy supplied via `cli_args`. (Closes FR-E2's
  OpenCode-branch BDD gap: B-E1 checks the real run, not the filter's
  reason.)
- **B-E10 incompatible-database abort is a clear error (new — round 6,
  FR-E7)**: Given an OpenCode run whose process exits 1 at startup with
  stderr `Error: Unexpected error` / `Database is not empty and has no
  session table` (a fake process in the unit test; the real recording is
  receipt v3 A1a — 1.19.6 against the pod 2.6.6's shared DB), When the
  driver drains the run, Then exactly one fatal error event is emitted and
  its message carries the stderr tail; and given the same fatal event on the
  dispatch path, Then the run ends shown-and-saved as the typed CLI failure
  sentence (today the generic `external_cli_failed` sentence; the raw
  wording stays in gateway.log) — never a silent stop and never a missing
  answer.

**Screens show only usable options (WP-F)**

- **B-F1 profile hides**: Given a subagent_3p agent, When its profile opens,
  Then Personality and Memory are absent, Tools/Skills/Runtime behave as
  today.
- **B-F2 server refuses memory**: Given a PUT setting `memory_enabled` on a
  subagent_3p, When sent, Then the server refuses naming the field (existing
  behaviour, pinned as regression).
- **B-F3 policy-free create and storage**: Given a subagent_3p create request,
  When it is created, then read, then the gateway restarts, Then the persisted
  record carries **no** tool-policy map at any of the three points, boot
  coverage reports no gaps, and the validator is untouched. Given a
  `PUT /agents/{id}/tools` addressed to it, When sent, Then the existing
  refusal still applies (regression).
- **B-F4 sweep**: Given each screen in the FR-F5 audit list, When rendered for
  a subagent_3p, Then no tool/permission option a 3p helper cannot use is
  shown (one test per screen fails otherwise) and native-agent controls on the
  same screens stay usable.
- **B-F6 existing-record hand clean-up (rewritten — founder §15.3, decision
  round)**: Given #1969 has landed and the Mac team has run the hand
  clean-up on the live instance (a copy of the records saved first — founder
  §15.3), When the clean-up receipt is checked, Then it records a
  before/after read and a post-restart read showing each cleaned record
  carrying no per-agent policy map with all unrelated fields preserved (the
  diff limited to `Tools`), and boot coverage reports no gaps. The clean-up
  is a hand procedure by the Mac team — **no migration code and no
  record-rewrite code exists in this epic**. **OPEN until the receipt is in
  the epic evidence folder** (FR-F4's verification is this scenario, not
  B-F3). *(audit-oracle)*
- **B-F7 honest hiding copy**: Given the profile's permission wording, When
  read, Then it keeps stating the tool runs with its own settings (no implied
  Omnipus confinement). *(audit-oracle)*

**Continue a finished helper (WP-G)**

- **B-G1 fast path kept**: Given a finished helper whose holder is still
  retained, When a person types into its chat, Then the message continues that
  conversation (today's behaviour unchanged).
- **B-G2 survives restart**: Given a finished helper, its `cli_resume` saved,
  and a gateway restart, When a person types into its chat, Then a resumed run
  continues the same CLI conversation and the answer lands in the same chat —
  the one restore point fed all three admission points
  (reserve/begin/externalResumeMissing) instead of being refused.
- **B-G3 truly unresumable (Given corrected — round-4 R3-F02)**: Given the
  holder is gone (restart or episode-end release) **and** no saved
  `cli_resume` exists (or the resumed CLI rejects the stored id), When a
  person types, Then today's saved refusal sentence is shown exactly as
  today. (The holder-absent precondition is what keeps B-G3 and B-G5 from
  describing the same achievable state with opposite outcomes: with the
  write failed but the holder still retained, B-G5's follow-up **works** —
  `reserveExternalConversation` serves the fast path from the live driver
  alone, `external_run_session.go:353-378`.)
- **B-G4 nothing on the wire**: Given any frame of the resumed run, When
  inspected, Then no `cli_resume` field appears.
- **B-G5 reference write failure, holder retained (rewritten — round-3
  R2-F02/D13)**: Given the `cli_resume` persistence write failing during a
  live run **whose retained holder still exists**, When the run proceeds and
  later a person types, Then the live run was not killed and **the follow-up
  works** — it continues the conversation through the retained holder (the
  fast path needs no persisted reference).
- **B-G5b reference lost after holder release (new — round-3 R2-F02/D13)**:
  Given the reference write failed (or is absent) **and** the holder is later
  gone (restart or episode-end release), When a person types, Then the
  follow-up gets today's saved refusal sentence — no fabricated reference.
- **B-G6 corrupt or mismatched record**: Given a `cli_resume` whose program
  differs from the agent's executor (or which is malformed), When a person
  types after a restart, Then the revival refuses with today's sentence — the
  reference never reaches the wrong program's driver.
- **B-G7 concurrent follow-ups**: Given two messages arriving while a
  post-restart revival is being constructed, When both are processed, Then
  exactly one claim wins and the other follows the existing queue/refusal
  rules — no double run, no lost message without a visible outcome.
- **B-G8 Stop racing restoration**: Given a Stop issued while a post-restart
  revival is starting, When both settle, Then Stop fencing behaves as today
  (the run is stopped, not half-started; no fresh conversation is silently
  started).
- **B-G9 pre-spawn marker stays strict (new — D13)**: Given the durable
  started-marker write failing before the first CLI run spawns, When the run
  is attempted, Then the run refuses — the strict pre-spawn barrier is
  unchanged (`external_run_session.go:224-244`, `external_dispatch.go:439-447`).

**Saved refusals in a reconnecting view (WP-H)**

- **B-H1 replay during streaming**: Given a second view disconnected while an
  answer was finishing and a saved refusal, When it reconnects during the
  next answer's stream, Then the refusal sentence is shown once and the
  streaming answer stays healthy (not marked as an error).
- **B-H2 one copy after switch back**: Given a refusal of a message without a
  client message id (live notice id = refusal row id), When the user switches
  back to the chat before a reload, Then exactly one refusal is visible (the
  existing outer positive-id branch).
- **B-H3 tagged path carries the row id (rewritten — option A)**: Given the
  browser (always tags messages), When a refusal of its message arrives live
  on any of the three paths (helper tagged, helper untagged, task chat), Then
  the refusal is message-scoped where it was before, the failed tick behaves
  as today, and the live carrier (ErrorFrame `entry_id`, or the untagged
  notice's id) equals the saved refusal row's id.
- **B-H4 disk round-trip**: Given a saved refusal row with the persisted
  marker, When the transcript is re-read from disk and replayed (gateway
  restart between save and replay), Then the replayed `replay_error` frame
  carries `refused_input: true`; given an entry written before the field
  existed, Then it projects false.
- **B-H5 long-delay / newer-user replay (rewritten — round-3 R2-F09)**: Given
  a refusal shown live and its replay arriving when the saved entry's
  timestamp differs from the live notice's by more than the 15 s same-event
  window (`isSameMoment`, `replay-and-status-frames.ts:1032-1038`), **or
  after a newer user message** has excluded the matcher's search range, When
  it is rendered, Then exactly one copy is visible on **all three paths** —
  tagged and task chat via the live `entry_id` (option A), untagged via the
  row id plus the shared check. (The 15 s window compares **two event
  timestamps**; a slow reconnect arrival is not what defeats the legacy
  matcher — the round-1 wording is corrected here.)
- **B-H6 reverse arrival order**: Given the replay frame arriving **before**
  the live refusal notice, on both the untagged and the tagged path, When
  both have arrived, Then exactly one copy is visible — untagged via the
  `replayAlreadyApplied` shared-check extension (FR-H5), tagged/task via the
  live helpers' shared-check dedup (their `errorEntryId` half today plus the
  canonical-id half FR-H5 adds; tested explicitly, not assumed from the
  live-first case).
- **B-H9 canonical-history-first (new — round-4 R3-F01)**: Given the saved
  refusal row already in the bucket from a REST/history load (canonical
  `id` = row id, **no** `errorEntryId` — `sessions.ts:824`,
  `history-merge.ts:389-408`), When the tagged live refusal frame with
  `entry_id` = that row id arrives afterwards, Then exactly one notice is
  visible (the live helpers' shared check matches the canonical row), the
  failed-tick correlation of the refused message is preserved, and a healthy
  streaming answer in the same chat is unaffected. Tested for the **uncoded
  task-chat path** (system-row shape via `appendSystemErrorNotice`) and the
  **coded tagged path** (`appendErrorNotice`) — the two predicates FR-H5
  extends.
- **B-H7 save failure**: Given the refusal save failing, When the person is
  told, Then the live refusal is still shown, the truthful not-saved warning
  follows, no saved-row id (`entry_id`) is fabricated anywhere — the
  "couldn't save" notice never carries one — and the turn is not terminated.
- **B-H8 two ids stay distinct**: Given a coded refusal of a tagged message,
  When the wire frames are inspected, Then the person's entry id still drives
  `client_message_id` scoping/failed tick and the refusal row id drives dedup
  — neither is repurposed.

**Task-run chats (WP-I)**

- **B-I1 message reaches the worker**: Given a task run of an external worker
  with its CLI run in flight, When a person types into the task chat **over a
  real websocket intake**, Then the message is delivered to that CLI
  conversation (interrupt or queue per the documented rules), the old blanket
  refusal is gone, and the person's row is persisted through normal intake.
- **B-I2 gate still closed elsewhere**: Given a new/unrelated chat addressed
  to a worker, When sent, Then the worker refusal still applies.
- **B-I3 live streaming**: Given a task run producing output, When a second
  view is open, Then segments appear live under their saved ids and a reload
  shows each once.
- **B-I4 startup window**: Given a message sent while the run is not yet
  traced, When sent, Then the approved queued-refusal sentence is shown and
  saved (Q6 resolved: refuse during start-up with the approved sentence).
- **B-I5 answer saved once (regression)**: Given an external-CLI task run that
  produced an answer, When the transcript is reloaded, Then the answer appears
  exactly once (guards `task_run_loop.go:892`).
- **B-I6 lifecycle-read failure still refuses**: Given a task chat whose
  lifecycle record cannot be read, When a message is sent, Then the
  read-failure refusal (`taskChatReadFailureText`) is shown — the unreadable
  record is never treated as "not a task chat" and admitted.
- **B-I7 finished task chat refuses**: Given a task run that has finished (no
  CLI run in flight), When a person types into the task chat, Then today's
  refusal behaviour holds (out of G16's scope).

**Save-failure warnings (WP-J)**

- **B-J1 goal path warns (rewritten — round-3 R2-F05/CA)**: Given a **native**
  steered helper carrying a goal (the only launchable goal path — external
  helpers are refused at launch and stay refused), whose transcript save
  failed, When it completes successfully through the real adjudication/
  continuation composition (`checkGoalLoopAfterTurn` → follow-ups →
  completion) to the parent's result, Then the parent's completion carries the
  "recent messages may be missing" warning (neutral sentence). Also given a
  save that succeeds, When the same path completes, Then no warning is added;
  and dead/failed/stopped goal turns warn once via the existing common
  completion (no duplicate).
- **B-J3 contract diff is exactly the G19 edits (rewritten — option A)**:
  Given the epic's landing diff over `contracts/`, When audited, Then the only
  schema edits are FR-H1's two (ErrorFrame.yaml + inbound copy: optional
  `entry_id`; ReplayErrorFrame.yaml: optional `refused_input` + corrected
  description), there is no new error code or kind, and `make
  verify-contracts` is green. *(audit-oracle)*

**Picker and auth guess (WP-K)**

- **B-K1 label**: Given the program picker and the settings rows, When
  rendered, Then the label reads "OpenCode".
- **B-K2 honest Claude guess**: Given a machine with a `~/.claude.json` but no
  credentials file, When Check CLI runs, Then it does not report "ready".
- **B-K3 honest OpenCode guess**: Given an OpenCode configured with an
  OpenRouter key it honours, When Check CLI runs, Then it does not report
  "not authenticated".
- **B-K4 not-verified meaning**: Given a machine whose supported auth evidence
  is absent, When Check CLI runs, Then it reports unauthenticated-unverified —
  never "ready" (round-2 F09).

**Queued refusal (WP-L)**

- **B-L1 shown and saved**: Given a queued (or dispatched-but-not-started)
  external helper, When a person types into its chat, Then the approved
  sentence is shown in the helper chat and saved below the person's message
  (reload-stable); given the save failing, Then the truthful not-saved notice
  follows (DS-9).
- **B-L2 approval before code**: Given the epic evidence folder, When WP-L
  starts, Then the approved sentence and the founder receipt are already
  there (D10) — the audit checks the order, not the wording. *(audit-oracle)*

**Backup carry-over (cross-cutting)**

- **B-X2 backup content already present (new — round-3 R2-F07)**: Given the
  map's backup commit `382afb7b8` and the checked head, When the ancestry +
  blob audit runs, Then `382afb7b8`'s test file is blob-identical
  (`29c86f8a…`) to the ancestor `c779b8043`'s copy, the current worktree file
  has moved further (`3447ebc1…`), and no import/cherry-pick/re-land is
  performed; the receipt is recorded in the epic evidence folder.
  *(audit-oracle)*

**Docs (WP-B/C/I/X)**

- **B-DOC changed behaviour documented**: Given each landed behaviour change
  (FR-B6, FR-C5, FR-I5, WP-E sentences, FR-X1), When docs-verifier audits
  `docs/agents.md`/`docs/settings.md`, Then every changed sentence matches
  the landed behaviour and no stale sentence remains (e.g. `:341`'s
  "no longer retained ⇒ refused" changes with WP-G, `:342` with WP-I, `:393`
  with FR-C2). *(audit-oracle)*

## 10. Test datasets (boundaries)

**DS-1 Claude result-event dataset** (drives FR-B1/B4/B5, FR-D1; rows from the
FR-A1 captures):

| Row | result event shape | Expected |
|---|---|---|
| 1 | `success`, `result` == last assistant text (byte-equal after trailing-whitespace trim) | one answer, End |
| 2 | `success`, `result` differs from last assistant text | result text emitted (distinct content) |
| 3 | `success`, no assistant text events (tool-only run) | result text emitted once — the only answer |
| 4 | `success`, `is_error: true`, result text "Not logged in …" (today's observed shape, `driver_claude.go:564-576`) | fatal typed error |
| 5 | `error_max_turns` (+ whatever the capture shows: `errors` list, api_error fields) | fatal typed turn-limit |
| 6 | `error_during_execution` with `errors` list | fatal error carrying the list's cause |
| 7 | `success`, `api_error_type`/`api_error_status` present | Type filled for WP-D; **not** by itself a verified failure shape — fatal status comes only with `is_error: true` or a fatal subtype (FR-B4/FR-D1 rule) |
| 8 | result text == assistant text modulo trailing whitespace only | one answer (trim boundary) |
| 9 | `is_error: true` on a non-success or capture-unknown subtype | fatal (is_error authority across subtypes, FR-B4) — expected behaviour pinned as a rule; the capture decides which subtypes occur |

**DS-2 Claude assistant-message dataset** (FR-B2/B3): text only; text + one
`tool_use`; `tool_use` first (no text); text + multiple `tool_use` blocks;
empty text blocks interleaved; `user`-event with `tool_result` success /
error / absent id.

**DS-3 Codex item dataset (rewritten — round-3 R2-F04; two named variables)**:
`N` = the **configured cap** (RunOptions.MaxTurns); `C` = the **observed
count** of unique completed tool items (`command_execution`/`file_change`/
`mcp_tool_call` counted at their completed phase; repeated ids dedup; a bare
`item.started` without `completed` is not counted). Rows: `agent_message`;
`command_execution` completed exit 0; completed exit ≠ 0; failed;
`file_change`; `mcp_tool_call`; `item.started` vs `item.completed` ordering
(counted once per item id); `thread.started` id capture; `turn.completed`
events recorded as observed facts (count is Unknown until the FR-A2 receipt —
never assumed). **Boundary sequences over the `multiturn` capture (K
completed items, K ≥ 3), pinning concrete expected events for each**:
- cap `N = 1`: the 1st completed item triggers the fatal typed turn-limit
  notice immediately after its ToolResult; no further item is processed.
- cap `N = 2` (and any `N ≤ K−1`): items 1…N−1 emit ToolCall/ToolResult and
  pass through; the Nth completed item triggers the notice and terminates;
  item N+1 is never emitted.
- cap `N = K`: the Kth (Nth) completed item triggers the fatal notice —
  terminate-at-`C = N` applies at equality (FR-C2's explicit choice; the old
  `>` comparison at `driver_codex.go:429-433` is today's code, not this
  dataset's oracle).
- cap `N > K`: the run completes normally (End, answer emitted) — the cap
  never fires (normal completion requires the count never to reach `N`;
  `N = K` is the boundary row above, not a normal completion).
- started-but-never-completed item, observed count still below the cap
  (`C < N`, the run still live — a prior `C = N` has already terminated it
  under the chosen rule): not counted and never advances `C` — the run does
  not terminate on it.
- repeated item id: counted once (the second completion does not advance `C`).
- a run with zero items and any `N`: completes; the bare-start case never
  trips the cap.

**DS-4 Classifier wording dataset (FR-C4/D3; entries only from captures or
named doc sources)**: per program — model unavailable (structured type per
program), sign-in (real wording per program), out of credit (the four Codex texts of FR-C4, full original sentences incl. U+2019, one row each plus one with a time, from the source code, not seen live; +
the five provider phrases stay), genuine rate limit (distinct expected result
from billing), generic fallback. Each case asserts **both round-3 rules**
(B-D4): (1) same kind across programs → same code + variant + retryability +
same catalogue template, with per-program slots; (2) billing vs genuine rate
limit (same code) → different variants and therefore different rendered
templates. Boundary rows: provider-mirror "quota exceeded" message →
rate-limit sentence (unchanged mirror); CLI billing refusal → out-of-credit
variant.

**DS-5 G15 dataset (FR-G1/G2/G3; extended, round-2 F03; outcomes re-pinned
round-3 R2-F02/D13)**: holder present (fast path — works with or without a
saved reference); holder released + `cli_resume` saved (persisted resume, same
process); holder released + record missing (refusal); holder released + CLI
rejects id (refusal); **gateway restart between answer and follow-up
(persisted resume — the one restore point reaches reserve/begin/
externalResumeMissing)**; `cli_resume` for program X offered to driver Y
(never happens — mismatch refuses, B-G6); **reference-persistence write
failure during the live run, holder still retained** (run continues;
**follow-up works via the holder** — B-G5); **reference write failure/absent
reference after holder loss** (refusal today-style — B-G5b); **pre-spawn
started-marker write failure** (refuses the first run — B-G9, unchanged);
**corrupt/malformed record** (refuses, B-G6); **concurrent follow-ups across
the revival** (B-G7); **Stop racing the revival** (B-G8).

**DS-6 G19 dataset (FR-H1–H5; extended, round-2 F04/F12; wording and orders
re-pinned round-3)**: tagged sender (browser) refusal — live message-scoped
**with `entry_id` = row id** (option A), replay once; task-chat refusal —
live message-scoped with `entry_id` (path already saves first), replay once;
untagged sender — live notice id == refusal row id, one copy (existing outer
branch); refusal replayed during a streaming answer — sentence shown, answer
healthy (marker routing); refusal replayed after reload — one copy; **refusal
replayed when the saved entry's timestamp is outside the 15 s same-event
window of the live notice** — one copy (all three paths; the window compares
event timestamps, not arrival delay); **refusal replayed after a newer user
message** — one copy (legacy matcher's range excluded; id checks are not);
**reverse arrival order (replay first, live second) — one copy on the
untagged path via the `replayAlreadyApplied` shared-check extension and on
the tagged/task paths via the live helpers' shared-check dedup**;
**canonical-history-first order (saved row loaded from REST/history, then
the tagged live frame) — one copy on the coded tagged path and the uncoded
task-chat path via the helpers' extended predicate** (round-4 R3-F01,
B-H9); **disk
round-trip**: saved marker entry → restart → replay projects `refused_input:
true`; **pre-field entry** → projects false; **non-refusal replay_error
frames unchanged** (no `refused_input` → SPA behaves as today); **save-failure
rows** (B-H7 — no `entry_id` anywhere); **two distinct ids** on the
coded/tagged path (B-H8).

**DS-7 WP-F dataset (restored — round-4 R3-F04; boundaries checked against
the code this round)**: subagent_3p vs native subagent vs main, across:
profile tabs (Basics/Personality/Tools/Runtime/Skills/Heartbeat/Advanced),
Memory switch, agent pickers, tool/skill assignment, connected apps, chat
Auto-approve, tool-policy PUT, `memory_enabled` PUT. Boundary rows: PUT
`memory_enabled` on subagent_3p → refuse (existing — regression,
`agentmutation` ValidateFields); same PUT on native → accept; 3p create with
`memory_enabled` → refused structurally (§5.2 — regression row, strict
10-property create schema); **3p create → read → restart → no policy map,
coverage green** (FR-F3, D11); **`PUT /agents/{id}/tools` on 3p → existing
refusal** (regression, `rest_tools.go:163-170`); profile shows no
Personality/Memory for 3p and native controls stay usable (FR-F1/B-F1 —
absence, no disabled-switch row).

**DS-8 WP-I dataset (restored — round-4 R3-F04; extended round-2 F02)**:
task run in flight (gate open for that worker's task session — **exercised
through the real websocket intake**, not only the later predicate); steered
helper (gate open as today); new chat to worker (refused); task run not yet
traced (Q6 resolved: refused with the approved sentence, shown and saved);
task run finished (today's refusal — B-I7); **lifecycle record unreadable**
(read-failure refusal — B-I6); owner/session/workspace checks still order
first; external-CLI answer rows after reload (exactly once — FR-I4).

**DS-9 WP-J/WP-L dataset (restored — round-4 R3-F04; goal rows per the CA
ruling: the launchable goal path is a **native** steered helper, external
goal launches stay refused — non-behavior 12; the stopped-warning row was
removed in the decision round — H1 closed, §20)**: normal non-goal completion
with failed save → warning (existing, `withSaveFailureWarning`,
`steer_completion.go:122`); goal-completion with failed save → warning
through the real adjudication/continuation composition to the parent result
on a **native** goal helper (FR-J1/B-J1); dead/failed/stopped goal turn with
failed save → common-completion warning, no duplicate (existing routing,
`steer_completion.go:626-661`); successful save
on every path → **no warning**; two saves failing on one path → warning
appears **once**; WP-L queued → approved sentence shown + saved; WP-L
dispatched-but-not-started → same; WP-L save failure → live sentence +
truthful not-saved notice.

## 11. Work packages, ownership and order — executable handoff map (rewritten round-2 F09; completed per round-3 R2-F08 + CA addendum)

**Ownership rules.** One backend developer and one frontend developer; **one
named test author** owns the new/changed test files; **one docs writer** owns
`docs/agents.md`/`docs/settings.md` (docs-verifier reviews, never
concurrently writes); **no two writers in one file** — the per-WP lists below
are exclusive-file assignments; **one owner per shared contract file** (the
WP-H backend owner; the generator/root handoff recorded separately).
Author/checker and developer/test-author model independence remain required
(R3/R9). **The lead fills the four named slots (backend developer, frontend
developer, test author, docs writer) at kickoff and records the names and the
per-WP windows in the epic evidence folder before the first implementation
commit** (label corrected round-4 R3-F07 — four roles are listed) — the map
below is the exclusive-file agreement those names drop into. **Failing tests before implementation is the default per file** (the
test author's window for a WP opens before its developer's); any exception is
recorded in the evidence folder with its reason before the file is touched.
The FR-F5 screen list is **enumerated before the frontend ownership list is
frozen**; all PR gates are **re-checked at execution** (heads move).

**Backend lane — order and files (owner: backend developer; test files: test
author):**

| # | WP | Files (exclusive) | Test window / files (test author) | Gate |
|---|---|---|---|---|
| 1 | WP-A | new `testdata/{claude,codex}-<ver>/` (with qa-lead) | `driver_{claude,codex}_<ver>_fixture_test.go` — **with WP-A, before WP-B/C/D** | Claude recordings DONE (branch `work/1969-wpa-public-1`, receipts v1–v6); Q1/Q3 answered (§14/§21); **Q2 CLOSED round 7** (the CA ruling of 14:29Z — §14/§22); the FR-A2 Codex captures stay as FR-A2 records them |
| 2 | WP-D | `driver_claude.go` (D1), `driver_opencode.go` (D2), `cli_failure_kinds.go` (D3) — serial, one at a time | classifier/driver test files before each driver edit | captures from WP-A |
| 3 | WP-B | `driver_claude.go` | driver test files; **then** the G11 endpoint regression `pkg/gateway/rest_executor_smoketest_test.go` (new test only — `rest_executor_smoketest.go` is **not** edited; D14) | WP-A |
| 4 | WP-C | `driver_codex.go` | driver + cap-boundary test files, **then the four sandbox red tests (B-C6/B-C7/B-C8/B-C10, argv-assertion) before the sandbox-function change + the badmodel row (B-C9 — the Codex recordings exist at `0a671b525` on `work/1969-wpa-public-1`, round 8, so it can start now)** | WP-A; **Q2 CLOSED round 7 (the CA ruling of 14:29Z — §14/§22): the resume fix and its reds are this row's first work; one sandbox function decided round 8 (§23)** |
| 5 | WP-E | `driver_opencode.go`, `argsafety.go` (OpenCode entries only — no Claude posture change, §15.1; `driver_claude.go` is not edited for a posture) — same serial owner as WP-D/WP-B, never a second writer | `driver_buildargs_test.go`, `argsafety_test.go` rows before the flag change, plus the FR-E7 fake-process abort test (`driver_opencode` test file — B-E10) | Q1 answered (receipts v1/v3 — §21); FR-E7 needs no product change (the behavior exists; the tests pin it) |
| 6 | WP-G | `pkg/agent/runner/runner.go` (D13's two interface methods; driver files only if a driver must implement the restore method), `pkg/agent/external_run_session.go`, `pkg/agent/external_dispatch.go`, `pkg/session/lifecycle.go` | `runner`/`external_run_session` test files (DS-5 rows incl. B-G5/B-G5b/B-G9) before the seam lands | biggest structural item; no wire change |
| 7 | WP-H backend | `pkg/agent/session_refusal.go`, `pkg/agent/events.go`, `pkg/gateway/ws_refused_input.go`, **`pkg/gateway/ws_task_chat_refusal.go` (the G19 carrier: `refuseTaskChat` keeps the saved entry and passes its id — added round-4 R3-F05; WP-I edits this file later, serial window after WP-H's, same backend owner)**, **`pkg/gateway/ws_recipient.go` (`sendRecipientRefusalError` gains the optional saved-row-id parameter — added round-4 R3-F05)**, `pkg/session/daypartition.go`, `pkg/gateway/replay.go`, **`contracts/components/schemas/ErrorFrame.yaml` + `pkg/gateway/inboundschemas/ErrorFrame.yaml` + `contracts/components/schemas/ReplayErrorFrame.yaml` + regen (one commit, D6/D15 — #1343 rebases over this)** | `session_refusal`/`ws_refused_input`/`ws_task_chat_refusal` carrier/replay-projection test files (DS-6, incl. the task-chat saved-row-id rows) before the schema commit | no PR gate on the schema files (D15); #2241 recorded handoff for the generated trees; **H→I serial handoff on `ws_task_chat_refusal.go` recorded in the evidence folder** |
| 8 | WP-F backend | `pkg/gateway/agent_create_core.go` (policy-free create/storage), `pkg/gateway/rest_tools.go` (regression only), `pkg/agentmutation` (regression tests), `agent_field_rules_test.go`; openapi regen only if per-kind editable fields are listed | create→read→restart persistence test + boot-coverage test + PUT-refusal regression before the create change | — |
| 9 | WP-L | `pkg/agent/session_refusal.go` (queued path — same file as WP-H; serial after it) | `session_refusal` queued-path tests (DS-9) | approved wording landed (D10) |
| 10 | **WP-K backend** (added — round-2 F09) | `pkg/agent/runner/conntest.go`, `conntest_test.go` | `conntest_test.go` rows (B-K2–B-K4) before the evidence-set change | Q9 resolved (§14): only honoured sign-ins count |
| 11 | WP-J | `pkg/agent/steer_completion.go` (typed code exists in `execution_disposition.go` — likely no change there; no stopped-save-warning preparation is required: FR-J2/B-J2 stay retired and H1 is closed by §15.2. The stopped wording is decided — today's sentence stays (founder 13:41Z, option A, §15.2/§21); there is no conditional copy change and no copy test in WP-J) | `pkg/agent` completion tests (DS-9) before the plumbing | H1 closed by §15.2 |
| 12 | WP-I | `pkg/gateway/ws_task_chat_refusal.go` (**serial after WP-H's carrier window — H→I handoff, one writer at a time, round-4 R3-F05**; WP-I's changes here are the admission-gate work, never a second G19 carrier change), `pkg/gateway/websocket_chat.go`, **`pkg/agent/steer_route.go` (home of the exported liveness query — added round-3)**, `pkg/agent/task_executor_run.go` (the task-run body sets the live-output flag — Q10 resolved, §14; the steered body `steer_turn_body.go` is not touched) | `pkg/gateway` websocket-intake tests + `steer_route` tests (DS-8) before the gate change | #2197 landed; security-lead review before code; WP-H carrier window closed |
| 13 | Docs sweep + HO-1…HO-10 | docs files (docs writer) | — | cut commit |

Rough size: ~18–22 backend files, est. 1,300–1,900 changed lines incl. tests
(~450–650 test lines) + regenerated contract artifacts. **Inferred (medium)** —
no code written yet.

**Frontend lane — order and files (owner: frontend developer; test files:
test author):**

| # | WP | Files (exclusive) | Test window / files (test author) | Gate |
|---|---|---|---|---|
| 1 | WP-F hides + per-screen UI tests | `AgentProfile.tsx`; the enumerated FR-F5 screen files (`src/components/chat/…`, `src/components/settings/…`, `src/components/skills/SkillsToolsPage.tsx` — coordinate with #2189) | one colocated test per screen, written before its hiding change | hide-first rule D8; settings audit after #2235; SkillsToolsPage after/agreed with #2189 |
| 2 | WP-K labels | `ExecutorSelector.tsx`, `ThirdPartyAgentsSection.tsx` | colocated label tests | trivial, do with WP-F |
| 3 | WP-H SPA | `src/store/chat/slices/replay-and-status-frames.ts` (the FR-H4 routing + the FR-H5 `replayAlreadyApplied` shared-check extension), **`src/store/chat/slices/error-notice-frames.ts` (the shared check's canonical-id half in both notice helpers — added round-4 R3-F01)**, **`src/store/chat/slices/frames.ts` (the non-scoped per-bucket pre-check only, `:1980-1982` — the live reader's `entry_id` threading at `:1869`/`:1936` is already correct and is not edited)** + `src/store/chat/types.ts` **only if** generated types require it | SPA slice tests (DS-6: B-H1/B-H2/B-H5/B-H6/B-H9 rows) before the reducer change | WP-H generated types |
| 4 | WP-I task-chat live refresh | task-chat UI files per audit (prove existing frame consumption is insufficient before adding a refresh mechanism — round-2 simplicity note) | task-chat SPA tests | backend FR-I3 |
| 5 | WP-E preview copy | `CommandPreview.tsx` | colocated preview test | only if flags change |

Rough size: ~8–12 files, est. 400–800 changed lines incl. colocated tests.
**Inferred (medium).**

**Shared/contract ownership:** one backend owner for `ReplayErrorFrame.yaml`,
**both ErrorFrame schema files**, `contracts/openapi.yaml` + agent/tool
schemas and both generated trees (`pkg/api/generated/`,
`src/lib/api/generated/`); the SPA consumes generated types only; shared
generator/root-schema changes need the recorded handoff (#2241 owns root
contracts today). Docs: one writer for `docs/agents.md` +
`docs/settings.md` (open PR #1379 touches both — handoff at execution,
round-2 F09). No file is written by both lanes; the per-WP tables are the
exclusive-file agreement.

**Still-conditional rows (named, so the map is honest about what is not yet
final):** FR-F5's exact screen list and WP-I's task-chat UI files remain
OPEN until their audit passes run — the frontend ownership list is declared
final only after they are enumerated (rule above). Every other row above is
complete.

**Dependencies on other lanes/PRs** (map §4; overlaps re-verified this
round): #2197 (Team C) before WP-I; #2241/#2189 (Team B) before WP-H's
generated-tree handoff; **#2189 also before FR-F5's SkillsToolsPage work**;
**WP-H does not gate on #1343 (D15 — removed round-3; #1343 rebases over
WP-H)**; #2235 (Mac) before the WP-F settings-screen audit; 1969 stays out of
`pkg/tools/` (#2156/#2125). PR heads re-checked at execution; the open-PR set
is a live snapshot (**23 open PRs when re-read this round**; a sweep of all
23 found only #1343 touching the ErrorFrame schema files — D15's premise
verified). PR heads re-checked at execution; the open-PR set is a live
snapshot.

## 12. Traceability (requirement → BDD → tests) — complete; semantic links fixed round-3 R2-F07

Every FR appears. "Hands-on" rows are §13; rows labelled **audit-oracle** are
verified by the named audit/evidence check in the epic evidence folder — the
accepted verification for documentation and process FRs, stated per row.
Tests are proposals to write/pass during implementation — none is executed
yet (no PASS is claimed).

| FR | BDD | Tests (level) / evidence |
|---|---|---|
| FR-A1 | B-A1, B-A2, B-A3 | capture receipts (audit-oracle); `driver_claude_<ver>_fixture_test.go` (process) |
| FR-A2 | B-A1, B-A2, B-A3 | capture receipts incl. the `turn.completed` frequency observation (audit-oracle); `driver_codex_<ver>_fixture_test.go` (process) |
| FR-A3 | B-A3 | fixture tests above + preserved `sessioncore_u5b_*` stub-process tests (process) |
| FR-A4 | B-A4 | evidence-folder Unknown receipts (**audit-oracle**: the receipts are the check — documentation/process FR exemption, stated) |
| FR-B1 | B-B1, **B-B2** (the only-answer exception — link added round-3) | `driver_claude_test.go` additions + DS-1 rows 1–3, 8 (unit/fixture) |
| FR-B2 | B-B3, B-B8 | DS-2 rows (fixture + unit); **G11 endpoint regression: real Claude dispatcher over the `tool` capture through the smoke-test path** (`rest_executor_smoketest_test.go`, D14 — no policy change; OPEN only if a genuine PermissionRequest remains in the capture) |
| FR-B3 | B-B4 | DS-2 rows (fixture + unit) |
| FR-B4 | B-B5, B-B6, B-B7 | DS-1 rows 4–6, 9 + classifier test for the cap route (`pkg/agent` tests) |
| FR-B5 | B-B5, **B-B9** (one message.id counted once — link added round 6) | RED test over `multievent.stdout.ndjson` in `driver_claude_2.1.357_fixture_test.go` (count 2, not 4; cap 1 not tripped by the 3-event group) + the stop-ordering test over `turnlimit.stdout.ndjson` (the native cap fires; the backstop does not stop earlier); the counter/backstop contract is **decided** (round 8 — today's greater-than comparison over the per-message-id count; the native `--max-turns` cap always fires first; an id-less event counts as one; no OPEN design point remains — Q3 answered §21, §23) |
| FR-B6 | B-DOC | docs-verifier audit receipt (**audit-oracle**) |
| FR-C1 | B-C1 | DS-3 rows (fixture + `driver_codex_toolname_test.go` extension) |
| FR-C2 | B-C2 | DS-3 cap boundary sequences (unit) |
| FR-C3 | B-C3, **B-C6, B-C7, B-C8** (the resume reds — links added round 7), **B-C10** (the first-run one-setting red — link added round 8), **B-C9** (the badmodel warning-item row — link added round 7) | hands-on HO-4 proof-run receipt (write halves met, runs 5–6 — wpa-report-v6; the network half OPEN) + `driver_codex` unit tests (the four reds, argv-assertion — B-C6/B-C7/B-C8/B-C10; the one sandbox function and its output space pinned) + the badmodel capture row (the recordings exist at `0a671b525` — round 8); **the mechanism is decided (CA ruling 14:29Z — §14/§22; one sandbox function both builders call — round 8, §23)** — no "no supported mechanism" branch remains |
| FR-C4 | B-C4, B-C5 (the distinct rate-limit control — link added round-3) | DS-4 rows (classifier unit tests, `pkg/agent`) |
| FR-C5 | B-DOC | docs-verifier audit receipt (**audit-oracle**) |
| FR-D1 | B-D1, B-D4 | DS-4 + DS-1 row 7/9 (unit/fixture) |
| FR-D2 | B-D1, B-D3 | `opencode_captured_error_test.go` pattern for 1.x/2.x shapes (unit) |
| FR-D3 | B-D1, B-D2, B-D4 | DS-4 rows per program (classifier unit tests) |
| FR-D4 | B-D4 | sanitizer invariant test (typed input → unchanged classification through `sanitizeRunnerErrorTyped`) |
| FR-E1 | B-E1, **B-E7** (Codex regression — link added round-3) | `driver_buildargs_test.go`, `argsafety_test.go` + HO-5 receipts (Q1 answered, round 6 — §21) |
| FR-E2 | B-E7, **B-E9** (OpenCode filter/reason truth — link added round-4 R3-F06) | `argsafety_test.go` comment-truth rows (unit) |
| FR-E3 | B-E2 | colocated CommandPreview test |
| FR-E4 | B-E4 | `external_dispatch` env/proxy/consent unit tests (non-regression) |
| FR-E5 | B-E5 | capture-gated classifier/driver test — OPEN until capture (D9) |
| FR-E6 | B-E6 | HO-5 receipts (hands-on, audit) |
| FR-E7 | B-E10 | driver unit test — a fake process exits 1 with the recorded database stderr → exactly one fatal error event carrying the stderr tail; dispatch-path check — the typed failure sentence shown and saved (today the generic `external_cli_failed` sentence; the raw wording is log-only — read-verified, `external_run_error.go`) |
| FR-F1 | B-F1 | `AgentProfile` colocated test (DS-7) — asserts **absence** (no disabled-switch regression; round-3 R2-F07) |
| FR-F2 | B-F2 | `agent_field_rules_test.go` + `agentmutation` regression rows + `agentDraft` behaviour test (DS-7); UI side covered by FR-F1/B-F1's absence test |
| FR-F3 | B-F3 | create→read→restart persistence test + boot-coverage-green test + `rest_tools` PUT-refusal regression (DS-7) |
| FR-F4 | **B-F6** (its own scenario — link fixed round-3), §15.3 | Mac-team hand-clean-up receipt (**audit-oracle**); no code in this epic; checks per B-F6 after the clean-up; OPEN until the receipt exists |
| FR-F5 | B-F4 | one colocated test per enumerated audited screen |
| FR-F6 | B-F4 | the same per-screen tests (they are FR-F6's deliverable) |
| FR-F7 | B-F7 | docs-verifier audit of profile permission wording (**audit-oracle**) |
| FR-G1 | B-G2, B-G4, B-G5, **B-G5b**, **B-G9** | lifecycle persistence unit test + the two write-failure tests + the pre-spawn marker test (DS-5) |
| FR-G2 | B-G1 (fast-path control — link added round-3), B-G2, B-G6, B-G7, B-G8 | restart round-trip test; mismatch test; concurrency test; Stop-race test (`pkg/agent`, DS-5) |
| FR-G3 | B-G3 | `session_refusal`/resume-refusal tests (existing + new rows, DS-5) |
| FR-G4 | B-G4 | wire-inspection assertion in the restart test (no `cli_resume` on any frame) |
| FR-H1 | B-H4 | session-store marker unit test + replay projection test + disk round-trip/restart test (DS-6); contract edits per B-J3 |
| FR-H2 | B-H7 | save-failure test (live shown, truthful warning, **no `entry_id` anywhere**, no turn end) |
| FR-H3 | B-H3, B-H5, B-H8 | backend `ws_refused_input`/`ws_task_chat_refusal`/`ws_recipient` carrier tests: live `entry_id` == refusal row id (tagged + task chat, id set only on successful save); untagged notice id == refusal row id; client_message_id scoping untouched (tagged); one copy on all three paths |
| FR-H4 | B-H1 | SPA slice test: marker routing bypasses the streaming-answer coalesce (DS-6) |
| FR-H5 | B-H2, B-H5, B-H6, **B-H9** (canonical-history-first — link added round-4 R3-F01) | SPA slice tests: outer positive-id branch (live-first), **`replayAlreadyApplied` shared-check extension (replay-first, the verified reverse-order fix)**, **the live helpers' canonical-id half (history-first — uncoded task-chat and coded tagged paths, B-H9)**, long-delay (timestamp-window) and newer-user replay (DS-6) |
| FR-I1 | B-I1, B-I2, B-I6 | **`pkg/gateway` websocket-intake tests** (real intake, both interception points), `pkg/agent` steer_route tests (DS-8) |
| FR-I2 | B-I4 | websocket-intake startup-window test (approved sentence, shown + saved) |
| FR-I3 | B-I3 | task-run live-view tests + SPA task-chat refresh test |
| FR-I4 | B-I5 | regression test over DS-8 (answer saved once) |
| FR-I5 | B-DOC, B-I7 (the finished-task refusal the docs must keep stating — link added round-3) | docs-verifier audit receipt (`:342` paragraph) (**audit-oracle**) |
| FR-J1 | B-J1 | `pkg/agent` completion tests over DS-9 rows — through the real adjudication/continuation path on a **native** goal helper (round-3 R2-F05) |
| FR-J3 | B-J3 | contract-diff audit (**audit-oracle**: the diff shows exactly FR-H1's two edits) + `make verify-contracts` receipt |
| FR-K1 | B-K1 | colocated label tests |
| FR-K2 | B-K2, **B-K3** (link added round-3), B-K4 | `conntest_test.go` rows incl. not-verified semantics (evidence rule resolved per Q9 — §14; the per-program list is still pinned from real-install receipts) |
| FR-K3 | B-K1–B-K4 | `conntest_test.go` + colocated label tests |
| FR-L1 | B-L1 | `pkg/agent` session_refusal tests over DS-9 (queued; dispatched-unstarted; save failure) |
| FR-L2 | B-L2 | evidence-folder approval receipt checked by audit before WP-L code (**audit-oracle**) |
| FR-X1 | B-DOC | docs-verifier audit receipt (sweep) (**audit-oracle**) |
| FR-X2 | **B-X2** (its own declared scenario — link fixed round-3) | ancestry + blob-hash receipt in the evidence folder (**audit-oracle**; no import; round-2 F13) |
| FR-X3 | B-J3 (verify), §11 ownership | `make verify-contracts` green + generated-tree diff reviewed by the backend owner (**audit-oracle**) |

Totals: 57 FRs (FR-E7 added round 6 — §21; no FR added round 7 or round 8), each with a
scenario and a test/hands-on/audit-oracle row; **77 declared BDD scenarios**
(76 numbered plus B-DOC — the mechanical count of §9's declared bullets,
B-DOC included; B-H9 and B-E9 added round-4; B-E8 and B-J2 removed in the
decision round — §20; B-B9 and B-E10 added round 6 — §21; **B-C6, B-C7,
B-C8 and B-C9 added round 7 — §22; B-C10 added round 8 — §23**; round 6's
correction is withdrawn: round 5's stated "70" was correct — round 6's
count of 71 excluded B-DOC,
checker B-MIN-01). Six of them
(FR-B2's endpoint row if a genuine PermissionRequest remains, FR-C3's
proof-run network half — the write halves are demonstrated by the round-6
resume runs, the network half was not exercised, and the driver change plus
the four red scenarios await implementation, **B-C9** — no longer
capture-gated, the recordings exist at `0a671b525`; the test awaits
implementation, FR-E5,
**FR-F4 via
B-F6** until the Mac team's clean-up receipt exists — labels corrected round-4 R3-F07,
B-H5/B-H6/**B-H9** at runtime) are **explicitly OPEN** pending their named
capture, receipt or execution — stated per row, not silently passed.
(Round 8 removes one OPEN item: FR-B5's counter/backstop design point is
decided — §23; B-C9 is no longer capture-gated — the Codex recordings exist
at `0a671b525` — and stays OPEN only as an unimplemented test.)
Documentation/process FRs
(A4, B6, C5, F7, I5, L2, X1, X2, J3, X3, F4) are verified by
their named audit-oracle rows — the stated exemption, not missing tests.

## 13. Hands-on rows (set-up + pass-when)

| # | What | Set-up (accounts, keys, files) | Pass-when |
|---|---|---|---|
| HO-1 | OpenCode posture check (Q1) — **ANSWERED, round 6: yes on both versions.** 2.6.6 (receipts v1 R-7a–e) and 1.19.6 (receipts v3 A1–A5): file-write and shell tasks run with and without `--dangerously-skip-permissions`, no hang (4–112 s against 120/240 s caps); checker-verified (wpa-checker-report-v1 §4). Wrong-flag note: 2.6.6 names the flag (`Unrecognized flag: …`); 1.19.6 prints only bare usage byte-identical to `run --help` — **match by exit code, never by text** | Pod OpenCode 1.19.6 authenticated (provider key present, e.g. `OPENROUTER_API_KEY` or `auth.json`); a scratch work folder; the current driver args | A real headless run completes without hanging on a permission-relevant action (a file write); the receipt (args, version, outcome) is saved to the epic evidence folder — **met: the receipts above** |
| HO-2 | Claude Code captures (FR-A1) — **met, round 6** | Claude Code signed in on the pod (OAuth credentials under the config dir); model access; scratch folder; small `--max-turns` for the turn-limit run | The four `.stdout.ndjson` captures exist with receipts; the `turnlimit` capture really ends in `error_max_turns`; sign-in/credit wording captured or recorded Unknown with a named source (FR-A4) — **all met: `testdata/claude-2.1.357/` on `work/1969-wpa-public-1`, receipts v1–v6 (credit wording = the named documentary source, FR-A4's allowed alternative)** |
| HO-3 | Codex captures (FR-A2) — **met, round 8: the recordings exist** at commit `0a671b525` on branch `work/1969-wpa-public-1` (previously pending the founder's Codex login, approved 13:41Z) | Codex CLI authenticated (its own login); scratch folder; a task that makes ≥ 3 tool calls | The four captures exist with receipts (incl. the observed `turn.completed` count — recorded by the receipts); the out-of-credit wording is either captured or recorded Unknown with the doc source named (FR-A4) |
| HO-4 | Codex resume sandbox (Q2/FR-C3) — **write halves met, round 6 (runs 5–6, wpa-report-v6); the mechanism decided by the CA ruling of 14:29Z (§14/§22)** | Same Codex auth; the captured thread id from HO-3's `tool` run | **The CA's one proof run**: a real resumed run writes a file inside the workspace (succeeds), a write outside the workspace is refused, and network behaviour is the same as on the first run — **met: the write halves** (runs 5–6: the in-workspace write completed, the outside write was refused and the probe file never existed); **OPEN: the network half** (not exercised in those runs); the receipts record the exact args and outcomes (round 1's `resume --help` + flag-rejection record included) |
| HO-5 | Posture receipts per program (FR-E6) | The candidate build; each program authenticated as in HO-1..3 | One real headless run per program under the landed posture; receipts show only documented flags; no hang; no new approval UI |
| HO-6 | Same-steps UX pass per program (epic "Verification required") | Candidate build; all three programs authenticated; a helper per program with tool use; a task for WP-I; a second browser view for WP-H | For each program: start → answer once → follow-up continues (WP-G, incl. after a gateway restart) → tool rows live with outcomes → Stop → one forced error gives the same typed notice across programs; receipts in the evidence folder with cost and candidate identity |
| HO-7 | Continue-after-restart (FR-G2) | Candidate build; one finished helper per program; gateway restart between answer and follow-up | The follow-up after restart continues the same CLI conversation; a helper without a saved record still gives today's saved refusal |
| HO-8 | Reconnecting view (FR-H3/H4/H5) | Candidate build; a helper chat in two browser views; one disconnected during the answer's finish | The reconnecting view shows the refusal once — including one reconnect after a long wait and one after a newer message; a streaming answer stays healthy; switch-back shows no duplicate; the reverse-arrival and canonical-history-first cases are covered by their slice tests (B-H6, B-H9). (Reworded round-4 R3-F07: the long wait is a real-app convenience case — it changes **arrival time**, not the two **event timestamps** the 15 s `isSameMoment` matcher compares; the timestamp boundary itself is established by the slice tests with controlled distinct event timestamps, B-H5/DS-6) |
| HO-9 | Screens sweep (FR-F5) | Candidate build; one subagent_3p + one native agent; every screen in the enumerated audit list | No option a 3p helper cannot use is visible anywhere; the per-screen tests fail if one reappears; native-agent controls still usable |
| HO-10 | Runtime test message (G11 — rewritten per D14) | Candidate build; Claude Code authenticated; the Runtime tab | "Send a test message" runs the **built-in fixed prompt only** (`smokeTestPrompt` is deliberately nonconfigurable, `rest_executor_smoketest.go:128-132`, `:526`) and succeeds against the landed Claude driver; the **tool-activity proof is B-B8's endpoint regression** (real dispatcher over the recorded `tool` capture — no consent-policy change, no prompt editor). If the recording still yields a genuine PermissionRequest after FR-B2, record OPEN and return to the CA |

## 14. Open questions for the architect (real ones only)

Q5, Q7 and Q11 are **resolved by the CA addendum** (applied above as D6/D13/D14
and verified against the code this round); Q8 was resolved in round 2; Q4,
Q6, Q9 and Q10 were **resolved by the CA at 08:32Z the same day** (applied in
this decision round — §20). **Round 6 (23 Dec 2026): Q1 and Q3 are
ANSWERED** — Q1 by the CA ruling on the HO-1 receipts (both versions accept
the driver flag, no hang), Q3 by the CA (count each assistant message.id
once); both applied in this round (§21). **Round 7 (23 Dec 2026, later): Q2
is CLOSED** by the CA ruling of 14:29Z on the real resume runs
(wpa-report-v6 runs 5–6) — a supported mechanism exists and is decided
(applied in FR-C3/B-C3 — §22). **Q12 is new and OPEN**
(`--ask-for-approval`'s effect in 0.179.0 — Unknown, left as is). HO-3 and
FR-A2's four Codex captures stay as FR-A2 records them. They stay listed so
the resolution and its verification are traceable.

| # | Question | Status | Resolution / why it is real |
|---|---|---|---|
| Q1 | Does installed OpenCode 1.19.6 accept `--dangerously-skip-permissions`, or silently ignore it (then an `ask` could hang)? | **ANSWERED (CA ruling, 23 Dec 2026, 12:31Z)** | **Yes — accepted on both tested versions, and unnecessary besides.** 2.6.6 (pod) and 1.19.6 (the spec's version): file-write and shell tasks run **with and without** the flag, no hang (4–112 s against 120/240 s caps; receipts v1 R-7a–e, v3 A1–A5; both versions' `run --help` leave the flag undocumented). **Wrong-flag note (one row in this wording table; match by exit code, never by text)**: on a bogus flag, 2.6.6 names the error (`Unrecognized flag: …`) while 1.19.6 prints only bare usage byte-identical to `run --help` (stderr diff-verified, receipt v3 A3). Evidence independently checker-verified (wpa-checker-report-v1 §4 — the invocation/result ledger, the saved file contents and the bogus-flag outputs; wpa-checker-report-v2 §4 — the corrected, bounded acceptance wording). Applied in D3 and FR-E1: the move to the documented `--auto` posture proceeds as decided — acceptance does not make an undocumented flag the documented posture |
| Q2 | How does a resumed Codex run keep workspace-write when `exec resume` rejects `--sandbox` (recorded check, `driver_codex.go:306-313`)? | **CLOSED (CA ruling, 23 Dec 2026, 14:29Z)** | **A supported mechanism exists and works: `-c 'sandbox_mode="workspace-write"'` on `exec resume`** (`-c` is a documented, help-listed flag; resume has no dedicated sandbox flag — wpa-report-v6 runs 5–6, exit 0). **The real finding (Verified)**: a bare resume passes no sandbox — Codex falls back to read-only, writes fail while the run exits 0 with **no error** (silent to the driver). **Rules (applied in FR-C3)**: a user's extra `--sandbox read-only` is translated to `sandbox_mode="read-only"` on resume, never appended; our value wins over any extra argument that would widen it; `danger-full-access` stays blocked; a resumed run never gets more rights than the first run. **Tests**: the red scenarios B-C6/B-C7/B-C8 + the one real proof run (HO-4: the write halves met by runs 5–6; the network half stays OPEN). The resume recordings stay private |
| Q3 | What is one Claude "turn" for the Omnipus backstop (assistant event vs message vs API round), and what does the `error_max_turns` result carry? | **ANSWERED (CA, 23 Dec 2026, 12:31Z)** | **Today's per-assistant-event counter over-counts** — one assistant message streamed as several `assistant` events sharing one message.id is counted several times (`driver_claude.go:444`). **Fix specified: count each assistant message.id once.** RED test: `claude-2.1.357/multievent.stdout.ndjson` (three assistant events sharing one message id — message A — then a second message, message B, native `num_turns: 2`; the real ids were neutralized round 7, checker B-MAJ-01) — expected Omnipus count **2, not 4**, and a helper allowed 1 turn must not be stopped because 3 events streamed (FR-B5, B-B9). **Contract decided (round 8, CA — §23)**: the native `num_turns` is not always the distinct-message-id count (`turnlimit.stdout.ndjson`: ONE assistant message id, native `num_turns: 2`, the cap firing after the `tool_result` event — checker v1 §5), but that fact is now the ordering test's oracle, not an open item: the backstop keeps today's comparison — it fires when the count is greater than the configured limit — over the per-message-id count (an assistant event without an id counts as one), and Claude's own `--max-turns` limit therefore always fires first, pinned by the ordering test over `turnlimit.stdout.ndjson`. The `error_max_turns` result shape is captured (`is_error: true`, `terminal_reason: max_turns`, `num_turns: 2` with `--max-turns 1`, the `errors` list carrying the reached-maximum sentence, the `result` key absent — not null) |
| Q4 | Home for CLI billing wording: new CLI-side table in `cli_failure_kinds.go` vs extending the provider-mirrored `billingPhrases` (SC-3 "must agree" rule, comment `translate_error_provider_messages.go:23-27`) | **RESOLVED (CA, 23 Dec 2026, 08:32Z)** | **The CLI programs get their own table** — CLI wording lives in its own CLI-side tables in `cli_failure_kinds.go`, not in a shared table with the native agents. The provider-mirrored `billingPhrases` list keeps exactly its five native-agent phrases and is not extended with CLI wording; classifier order unchanged (billing before rate-limit). Applied in FR-C4 and FR-D3 |
| Q5 | G19 tagged-path replay identity | **RESOLVED (CA addendum, option A)** — applied as D6, verified: `ErrorFrame.yaml`/`ErrorPayload.yaml` carry no refused-input field (closed objects); the SPA live path already reads `entry_id` (`src/lib/llm-error.ts:269`, `frames.ts:1869`) and both notice helpers dedup on a supplied id (**by `errorEntryId` only — the canonical-id half the CA's shared check requires is missing there and is added by FR-H5, round-4 R3-F01**); `refuseTaskChat` already saves first (its saved entry is discarded today — carrier completed round-4 R3-F05); only #1343 among 23 open PRs touches the two schema files. **The checker's reverse-order counterexample was verified in code and became FR-H5's pinned constraint** (the `replayAlreadyApplied` shared-check extension); **round 4 added the canonical-history-first counterexample as a second pinned constraint** (the live helpers' extension) | — |
| Q6 | What happens to a message sent during the task run's startup window (untraced)? | **RESOLVED (CA, 23 Dec 2026, 08:32Z)** | **Refuse during start-up with the approved sentence** (WP-L): the message is refused with the approved queued-helper sentence, shown and saved — never silently dropped, never queued into a consumer that does not exist (`liveExternalTaskRecord` requires a run in flight, `steer_route.go:162-185`); queue-after-startup was rejected as it needs a new holding mechanism. Applied in FR-I2, B-I4 and DS-8 |
| Q7 | G15 mechanics | **RESOLVED (CA addendum)** — applied as D13, verified: `resumeNativeID` unexported (`runner.go:228-234`); `NativeConversationReporter` bool-only (`:348-360`); `ResumeWith` instance-bound; three admission points refuse without a holder; the pre-spawn marker is strict (`external_run_session.go:224-244`) | — |
| Q8 | ~~Which duplicate G17 row to drop~~ — **resolved (round 2)**: neither is written twice today (`task_run_loop.go:892` guard, §5.1) | **RESOLVED** | WP-I carries the regression test only (FR-I4) |
| Q9 | What evidence may each "Check CLI" auth guess honestly use (Claude: which file; OpenCode: which auth.json/env keys does the installed version actually honour)? | **RESOLVED (CA, 23 Dec 2026, 08:32Z)** | **Only sign-ins that are really honoured** count as evidence: the evidence set per program may contain only the credential mechanisms/sign-ins the installed CLI demonstrably honours at run time (receipt: its docs/config plus a real check) — a file merely present or a key exported but unused is not evidence. The per-program evidence list is still pinned from real-install checks. Applied in FR-K2 and §11 row 10 |
| Q10 | Which body sets `externalLiveOutput` for task runs without disturbing the dedup-by-id scheme? | **RESOLVED (CA, 23 Dec 2026, 08:32Z)** | **The task-run body sets the flag**: the task-run external body (`pkg/agent/task_executor_run.go`, which today constructs the turn without the flag, `:712`) sets `ts.externalLiveOutput` before the run; the steered body (`steer_turn_body.go:203`) and `recordExternalOutput` stay untouched; a fixture test proves live ids == saved row ids. Applied in FR-I3 and §11 row 12 |
| Q11 | G11 endpoint policy | **RESOLVED (CA addendum)** — applied as D14, verified: the fixed nonconfigurable prompt (`rest_executor_smoketest.go:128-132`, `:526`); the nil-handler denial and its protecting test; `driver_claude.go:482-499` reports every `tool_use` as a PermissionRequest (the fault FR-B2 fixes); the endpoint regression reuses the suite's real-driver stub-binary technique | — |
| Q12 | Does `--ask-for-approval never` still set anything in codex 0.179.0 (the parser accepts it; the flag is absent from the saved `codex exec --help`; fresh workspace-write runs needed no approval, so it was never exercised)? | **OPEN (Unknown — ❓; new round 7, CA)** | Left as is: D2's posture keeps the flag (the driver's own flags are never filtered by `buildArgs`), and no driver change is briefed for it. If a future driver change touches the approval posture, the CLI's own banner points at `--config 'approval_policy="never"'` as the documented mechanism — a decision for the lead/CA, not this spec's (wpa-report-v6 item 7) | — |

## 15. Founder decisions (answered 23 Dec 2026, 09:33Z)

**Answers (founder, 23 Dec 2026, 09:33Z, relayed by the Project Manager):**
1. §15.1 **Option A: the Claude Code helper stays as today** (asks for nothing); the user docs say plainly what the risk is and that this mode suits isolated machines (FR-X1, `docs/agents.md`). No Claude permission-flag code change.
2. §15.2 **ANSWERED (founder, 23 Dec 2026, 13:41Z): option A — today's text stays.** The parent sees exactly today's sentence, "The helper was stopped by <who>. It will not resume on its own." (`pkg/agent/helper_event_stop.go:24`) — and nothing about missing messages. The A/B follow-up is **closed**: the shorter "This helper was stopped." is **not** taken; no stopped-text change ships in this epic (§21). CA correction that produced the follow-up (23 Dec 2026, 10:41Z, kept for the record): the question originally put to the founder left out today's wording — the shorter sentence would drop who stopped it and that it will not resume. FR-J2 stays out (CA, 09:34Z: with the sentence decided, a prepared warning path for the stopped case would have no user); **H1 is closed by this decision**. A failed history save stays a server log line: that log line already exists today (`announceExternalSaveFailure`, `external_live_view.go:368-369` — error level, raw cause, once per turn; §6) and no change is planned. The evidence row records the approved sentence and its source.
3. §15.3 **No migration code and no live-record rewrite by this epic.** The old inert tool settings on existing third-party helper agents are cleaned by hand on the live instance by the Mac team after #1969 lands (copy saved first). New helpers get none (FR-F3). FR-F4 and B-F6 below become: a hand-clean-up receipt from the Mac team, not a code change.

The original question text follows for the record.

1. **Claude Code permission posture** (scope 1): keep the full bypass (it asks
   for nothing; Claude's own sandbox is off until someone turns it on, and the
   bypass only lets a command leave it without asking), move to
   `--permission-mode dontAsk` + fixed allow list (refuses rather than hangs
   in `-p`, but blocks shell commands a coding helper needs), or let Claude's
   own checker decide (auto mode: in between; not available with every
   provider and not tried here). CA recommendation: keep as today and say
   plainly in the docs that Anthropic advises this mode only for isolated
   machines. CA design already queued it for the PM
   inbox. WP-E's Claude part is frozen until answered; Codex/OpenCode need no
   founder choice (D1–D3).
2. **H1 warning wording** — *(answered 23 Dec 2026, 13:41Z — option A:
   today's text stays, §15.2; the historical question text below is kept for
   the record)*: the exact sentence shown to the parent when a
   stopped helper's history is partly unsaved (epic H1 "pending founder
   decision"). Prometheus drafts the candidates; the founder picks. **Until
   the answer lands, nothing parent-facing ships in the stopped path — no
   interim or substitute copy** (round-2 F10; FR-J2 is internal plumbing
   only; *(decision round: FR-J2 was removed and H1 is closed — answer 2
   above*)). The options put to the founder are exactly the epic's two framings:
   reuse the existing neutral `transcript_save_failed` sentence for the
   stopped path too, or a distinct stopped-specific sentence drafted by
   prometheus. The approved sentence and its source are recorded in the
   evidence folder before the row closes.
3. **Clearing inert tool policies** on existing third-party agents (e.g. the
   Test Lab coder agents' Deny entries): removing a stored policy map from
   live records is a data change on live instances — founder's yes needed;
   executed by the owner as a record rewrite (value edits alone cannot
   produce absence, and R1 forbids deletion; *(decision round: no migration
   code and no live-record rewrite by this epic — answer 3 above; the
   clean-up is the Mac team's hand procedure after landing, copy saved
   first*)). The entries are inert meanwhile
   (ruling §4). New creations need no decision — they become policy-free by
   FR-F3. Verification after approval: B-F6.
4. Nothing else: hide-vs-disable is ruled (hide, D8); G15/G19 are CA-ruled
   (D6/D13); the G11 endpoint policy is CA-ruled with no founder question
   (D14); surfacing G9's existing warning is optional and not planned.

## 16. Docs updates (FR-X1)

`docs/agents.md`: Claude answer/tool/turn-limit behaviour (FR-B6); Codex tool
activity, cap semantics (`:393`) and the resume-sandbox fact (FR-C2/C3/C5);
task-chat behaviour (`:342`, FR-I5); posture sentences (WP-E — for Claude,
§15.1's risk note: the helper asks for nothing and Anthropic advises this
mode only for isolated machines);
`docs/settings.md` only if the posture sentence changes. The
resume/refusal paragraph (`:341` — "started and is no longer retained ⇒
refused", Verified; round-2 ledger row 15) changes with WP-G where "no longer
retained" stops meaning "refused"; the same paragraph's "It cannot take a
goal … refused before anything starts" sentence **stays true** (external
goals remain refused, FR-J1).

## 17. Evidence table (this draft's own verification)

| # | Claim | Evidence | Certainty |
|---|---|---|---|
| 1 | Commit read = `cebd684781a35702428e7639c1fd28f765d76dca`, clean | `git rev-parse HEAD` + `git status --short` on the release head | Verified |
| 2 | G19 option-A premises: ErrorFrame/ErrorPayload have no refused-input field; SPA live path reads/threads `entry_id`; notice helpers dedup on a supplied id **by `errorEntryId` only** (canonical-id half missing — FR-H5 extends them) | `contracts/components/schemas/ErrorFrame.yaml` (closed properties list), `ErrorPayload.yaml` (llm_error only); `src/lib/llm-error.ts:266-272`; `frames.ts:1869`, `:1936`, `:1980-1982`; `error-notice-frames.ts:27`, `:47-62`, `:67` — all read this round | Verified |
| 2b | Canonical-history-first arrival order is real: saved system errors load canonically (`id`, no `errorEntryId`); history-merge adopts a live owner only when one exists | `src/lib/api/sessions.ts:822-858` (`id: raw.id`, `:824`); `src/store/chat/history-merge.ts:389-408` (errorOwner branch `:391-397`, fall-through to own row) — read this round (round-4 R3-F01) | Verified |
| 2c | Task-chat G19 carrier gap: the saved entry is discarded and the shared sender takes no row id | `pkg/gateway/ws_task_chat_refusal.go:116` (`_, saveErr :=`), `pkg/gateway/ws_recipient.go:204-217` (signature, no entry id; callers `:120`, `:124` — and `sendRecipientRefusal` callers `websocket_chat.go:238`, `:254`, `ws_recipient.go:87`, `:137`, `:141`) — read this round (round-4 R3-F05) | Verified |
| 3 | Checker's reverse-order counterexample is real: `replayAlreadyApplied` checks canonical/merged ids only; replay-first rows get generated ids | `replay-and-status-frames.ts:714-760` (`:748` id check; :754+ tuple branch), `error-notice-frames.ts:47-62` — read this round | Verified |
| 4 | Outer positive-id branch; legacy matcher's same-moment window compares two event timestamps | `replay-and-status-frames.ts:1072-1077`, `:1017-1041`, `:1032-1038` — read this round | Verified |
| 5 | Refusal writers: live-before-save on the helper path; save-first on the task-chat path; fresh uuid untagged notice; fresh row id | `session_refusal.go:47-84`, `:120-145`; `ws_refused_input.go:33-67`; `ws_task_chat_refusal.go:98-125` — read this round | Verified |
| 6 | Projection seam + stale ReplayErrorFrame description + no persisted marker field | `replay.go:1670-1699`; `ReplayErrorFrame.yaml:2-13`, `:33-40`; `daypartition.go:339+` (grep refused-input exit 1, re-run) | Verified |
| 7 | G15: unexported id; bool-only reporter; three admission points; strict pre-spawn marker | `runner.go:225-240`, `:345-365`; `external_run_session.go:222-250`, `:353-390`, `:430-490`; `external_dispatch.go:224-245`, `:435-450` — read this round | Verified |
| 8 | G15 write-failure outcomes are a real spec choice; v2's clauses were contradictory | Same sources as row 7 (holder fast path needs no reference; marker strictness differs from the later reference write) | Verified (contradiction); runtime consequences Inferred |
| 9 | Billing/rate-limit: same code, variant only for billing; catalogue copies differ | `cli_failure_kinds.go:285-310`; `LLMError.yaml:249-256` — read this round | Verified |
| 10 | Codex cap: counts `turn.completed`, fires on `>`; M4 comment says per turn (frequency Unknown) | `driver_codex.go:415-445` — read this round | Verified (code); CLI frequency Unknown |
| 11 | OpenCode cap-vs-count test exists as the boundary pattern | `driver_opencode_226_r2_test.go:66-84` — read this round | Verified |
| 12 | External goal launch refused; protecting test; goal completion composition | `steer_launcher.go:150-170`; `delegate_run.go:45-105`; `opencode_gate_r4_goal_refusal_test.go` (sentinel assertions); `steer_completion.go:618-712` — read this round | Verified |
| 13 | Smoke test: fixed nonconfigurable prompt used as Input; nil-handler denial; real-driver stub-binary test technique | `rest_executor_smoketest.go:120-145`, `:515-535`; `rest_executor_smoketest_test.go:1-7`, `:349` — read this round | Verified |
| 14 | Claude tool_use → PermissionRequest only, dropping text | `driver_claude.go:470-505` (case at `:482`, return at `:494`) — read this round | Verified |
| 15 | "ready" requires binary + version handshake + credential evidence | `conntest.go:218-252` — read this round | Verified |
| 16 | G16: both interception points; liveness query home | `websocket_chat.go:596-604`, `:631-644`, `:995-1004`; `steer_route.go:85-105`, `:162-185` — read this round | Verified |
| 17 | Docs line references | `docs/agents.md` lines 341/342/383/393 read this round | Verified |
| 18 | PR sweep: only #1343 among 23 open PRs touches the ErrorFrame schema files; #2235 clean; #1096/#2229/#2183 are issues | `gh pr list` (23) + per-PR file query sweep; `gh issue view 1096/2229/2183` — this round | Verified (snapshot — re-check at execution) |
| 19 | Scope-2 baselines (create stores a map; PUT refusal; memory refusal; validator tolerance) | Carried from round 2 (`agent_create_core.go:403-446,467-477`; `seed.go:928+`; `rest_tools.go:163-170`; `validate.go:440-460`; `gateway_sandbox.go:233-283`; `agentmutation/policy.go`; `rest_agents_update.go`) — not re-read line-by-line this round; unchanged file set at the same commit | Verified (round 2, same commit) |
| 20 | Backup content already present | Carried from round 2 (ancestry exits; blob hashes `29c86f8a…`/`3447ebc1…`) — same commit | Verified (round 2) |
| 21 | Status-line guard syntax | `scripts/check-spec-status.sh` (anchored whole-line regex over five values) — read rounds 1–2; v4 line 7 is exactly `Status: Draft` | Verified |
| 22 | Runtime unknowns | The proof run's network half (FR-C3/HO-4 — the write halves met, runs 5–6); `turn.completed` frequency in a genuinely multi-turn conversation; real Codex error wordings (out-of-credit — FR-C4: now sourced from the Codex 0.179.0 source code, not seen live; any other wording stays Unknown); tool-only-run shape; tagged/task/untagged **and history-first** replay behaviour at runtime; `--ask-for-approval`'s effect in 0.179.0 (Q12); all test outcomes | Unknown (named captures/decisions: HO-10, B-H5/B-H6/B-H9, B-E9 tests; Q1/Q3 answered 23 Dec 2026 — §21; **Q2 closed round 7 — §22**; Q12 OPEN; round 8 — §23: FR-B5's counter/backstop contract decided, the Codex recordings exist at `0a671b525`) |
| 23 | Round-6 code reads (the FR-E7 seam and the shown-sentence fact; the Q3 counter) | `driver_opencode.go:248-268` (non-zero exit → exactly one fatal `EventKindError` carrying the stderr tail); `external_run_error.go:42-84` (fatal error → classified catalogue sentence shown/persisted, raw text log-only, ADR-051 B2); `cli_failure_kinds.go:271-312` (the database wording matches no typed table → generic `CodeExternalCLIFailed`); `LLMError.yaml:235-239` (the generic sentence); `driver_claude.go:444-457` (per-assistant-event counter and its cap) — all read this round, **not run** | Verified (reading) |
| 24 | Round-7 reads and rulings (the Q2 closure; checker findings applied) | The CA ruling of 23 Dec 2026, 14:29Z (`ca-ruling-q2-codex-resume-20261223.md`); wpa-report-v6 runs 5–6 (a bare resume loses workspace-write — the in-workspace write fails while the run exits 0 with no error; `-c 'sandbox_mode="workspace-write"'` restores it, the outside write still refused); `driver_codex.go::buildArgs` re-read this round — the resume branch builds no sandbox (`CodexDriver.buildArgs`, `:300-325`), the fresh run passes `--sandbox workspace-write` (`:330`); the four Check-B findings applied (§22) | Verified (reading + the ruling); the proof run's network half Unknown |

**Gaps this draft deliberately leaves open**: FR-C3's proof-run network
half and the implementation of its red tests and the badmodel row (Q2
CLOSED by the CA ruling of 14:29Z — §22; Q1 and Q3 answered — §21; Q4–Q11
resolved — §14; **Q12 new and OPEN — §22**; the WP-A Codex recordings exist
at `0a671b525` on `work/1969-wpa-public-1` — round 8, §23; FR-B5's
counter/backstop contract decided, its stop ordering pinned over the two
recordings — round 8, §23); the WP-L approved
sentence (D10 —
prometheus/founder approval before WP-L code); the Mac-team hand-clean-up
receipt for existing records (§15.3 — the founder's decision is made; the
receipt is owed); the FR-F5 enumerated screen list and WP-I's task-chat UI files
(produced by their audit passes before the frontend list freezes); the four
named ownership slots (backend developer, frontend developer, test author, docs writer) (filled by the lead at kickoff, §11); all test
execution and hands-on receipts. The founder's decisions (§15.1–15.3 and the
13:41Z stopped-text answer) are answered and applied (§20, §21). v2's
Q5-mechanism and Q7-composition OPEN items are closed by the CA rulings;
round 6 adds one new OPEN design point (FR-B5's counter/backstop contract);
round 7 closes Q2 (the CA ruling of 14:29Z), adds Q12
(`--ask-for-approval`, Unknown) and corrects the round-6 counts (§22).
Round 8 applies the CA's fits: the FR-B5 counter/backstop contract is
decided (the round-6 design point is closed), one sandbox function is
decided for the Codex builders, the Codex recordings are marked existent at
`0a671b525`, and the status moves to Approved (§23).

## 18. Changes since v2 (checker findings R2-F01–R2-F09)

The checker's report (the round-2 re-check report (kept in the coordination repo))
returned BLOCK (1 blocker, 7 important, 1 nit). Every finding was re-verified
in the code at `cebd684` this round before being acted on; none was rejected.
The CA addendum (the Chief Architect's rulings addendum of 23 Dec 2026 (kept in the coordination repo))
ruled the design questions; every ruling's code premise was verified here
and held (no repo/ruling disagreement to report).

| Finding | Re-verified in code | Action in v3b |
|---|---|---|
| R2-F01 (blocker) G19 tagged-path identity | Yes — option-A premises verified (ErrorFrame has no `entry_id`; SPA already reads it: `llm-error.ts:269`, `frames.ts:1869`; helpers dedup on it: `error-notice-frames.ts:27/:67`; `refuseTaskChat` saves first: `ws_task_chat_refusal.go:110-115`) **and** the checker's reverse-order counterexample verified (`replayAlreadyApplied` checks canonical ids only, `replay-and-status-frames.ts:748`; replay-first rows get generated ids, `error-notice-frames.ts:47-62`) | **Changed.** Q5 closed as option A (D6): FR-H1 now edits both ErrorFrame schema files + ReplayErrorFrame in one commit; FR-H2 pins save-first + no id on save failure; FR-H3 pins all three paths (tagged entry_id / untagged notice id / task-chat entry_id, no SPA change on the tagged live path); FR-H5 rewritten as the one shared check at three SPA sites, with the verified reverse-order duplicate written in as the pinned constraint the `replayAlreadyApplied` extension closes; FR-J3's "no ErrorFrame change" withdrawn; D6 rewritten; §5.3 corrected; B-H3/B-H5/B-H6 and DS-6 updated; #1343 gates removed (D15); §11 WP-H file lists extended |
| R2-F02 G15 contradictory save-failure outcomes | Yes — holder fast path needs no reference (`reserveExternalConversation`, `external_run_session.go:353-385`); the pre-spawn marker's failure refuses (`:224-244`, `external_dispatch.go:439-447`); the three admission points refuse without a holder | **Changed.** D13 records the CA composition; FR-G1/FR-G2 rewritten (two interface methods, one restore point in front of all three guards); FR-G1's "follow-up gets the refusal" clause replaced by the pinned split: holder retained → follow-up **works** (B-G5 rewritten), holder gone → refusal (new B-G5b); strict pre-spawn marker pinned (new B-G9); DS-5 rows re-pinned; three separate tests named |
| R2-F03 B-D4 permits different notices for the same failure kind | Yes — same code, variant only for billing (`cli_failure_kinds.go:299-303`), different catalogue copies (`LLMError.yaml:249-256`) | **Changed.** Boundary requirement and B-D4 split into the two rules: same kind across programs → identical code/variant/retryability/template (slots differ; byte-identical sentences not asserted; a misclassification fails the oracle); different kinds sharing a code → different templates. DS-4 asserts both |
| R2-F04 DS-3 swaps the configured cap and the counted items | Yes — cap fires on `*turnCount > maxTurns` (`driver_codex.go:421-443`); the OpenCode test distinguishes cap from observed count (`driver_opencode_226_r2_test.go:66-84`) | **Changed.** DS-3 rewritten with two named variables (configured cap N; observed unique completed-item count C) and concrete expected event sequences (N=1; N≤K−1; N≥K; started-not-completed; repeated id; bare start). FR-C2 pins the at-limit choice (terminate when C reaches N) explicitly as a specification choice, keeping dedup and the bare-start case |
| R2-F05 B-J1 assumes an unreachable external-goal launch | Yes — `req.Goal != nil && targetIs3P` refuses before writes (`steer_launcher.go:157-165`); refusal rendered (`delegate_run.go:94-103`) and protected (`opencode_gate_r4_goal_refusal_test.go`); goal completion composition read (`steer_completion.go:618-712`) | **Changed.** Per the CA ruling: external goals stay refused (new non-behavior 12); FR-J1/B-J1 rewritten to the supported path — a **native** goal-bearing steered helper, warning propagated through the real adjudication/continuation composition to the parent result, plus no-failure/no-duplicate cases; cancellation-vs-Stop distinction pinned |
| R2-F06 HO-10 cannot supply its prompt; capture-vs-event confusion | Yes — `smokeTestPrompt` fixed and nonconfigurable, used at `:526` (`rest_executor_smoketest.go:128-132`, `:526`); nil-handler denial + protecting test; the suite already drives the real dispatcher via a stub binary (`rest_executor_smoketest_test.go:1-7`); `driver_claude.go:482-499` turns every `tool_use` into a PermissionRequest | **Changed.** Q11 closed per the CA (D14): no policy change, denial test untouched, no founder question; the fault is the driver mapping FR-B2 fixes; the proof is B-B8's endpoint regression (real dispatcher over the FR-A1 `tool` capture); HO-10 rewritten to the built-in prompt only; Q11's raw-capture-vs-RunEvent distinction folded into FR-B2/B-B8 wording |
| R2-F07 semantic traceability incomplete | Yes — v2's FR-X2 row named no declared scenario ("B-A4-style receipt"); FR-F4 linked B-F3 (new-creation only); FR-E1/E2 linked only B-E1 (OpenCode); FR-K2 omitted B-K3; FR-B1 omitted B-B2; FR-F2's disabled-switch regression contradicted FR-F1's hiding; audit rows had no stated exemption; B-A2 allowed a skip | **Changed.** New declared scenarios B-X2 (backup audit), B-F6 (founder-gated rewrite outcome), B-E7 (Codex posture regression), B-E8 (Claude posture conditional); FR-B1's row now links B-B2; FR-K2's row now links B-K3; FR-E1/E2 rows link B-E7/B-E8; FR-F2 drops the disabled-switch UI regression (absence test only); FR-F4's row links B-F6 + founder gate; audit-oracle labels with concrete checks on A4/B6/C5/F7/I5/L2/X1/X2/J3/X3; B-A2 rewritten (mismatch = evidence-gate failure OPEN, never a skip; the harness stubs its own version) |
| R2-F08 ownership table not yet an exclusive, executable handoff map | Yes — WP-I's row omitted `pkg/agent/steer_route.go` (`liveExternalTaskRecord` at `:166`); no lane listed the smoke-test endpoint test; WP-E omitted the conditional `driver_claude.go`; test-author identity/windows absent; "where practical" weakened tests-first; FR-F5/WP-I UI lists still open | **Changed.** §11 rebuilt as an executable handoff map: per-WP files **and test windows** (test author's window opens before the developer's; exceptions recorded); the three named slots are filled by the lead at kickoff and recorded before the first implementation commit; WP-H backend now owns both ErrorFrame schema files (one commit, D6) and loses the #1343 gate (D15); frontend WP-H pins `replay-and-status-frames.ts` (+ conditional `types.ts`) and records that `frames.ts` needs no change under option A; WP-I gains `steer_route.go`; WP-B gains the endpoint-regression test row (no production edit to the smoke-test file); WP-E gains the conditional Claude driver file under the same serial owner; the still-conditional rows (FR-F5 screens, WP-I task-chat UI) are named as such instead of implied final |
| R2-F09 "Verified" labels overstate source inspection | Yes — M4 comment says `turn.completed` per turn (`driver_codex.go:421-426`); the 15 s window compares two event timestamps (`replay-and-status-frames.ts:1032-1038`); the six `driver_opencode_226*` files are a mix (`ls`); "ready" requires version handshake first (`conntest.go:221-250`) | **Changed.** §1 item 4, §6 rows 3/19/12 and §17 row 22 re-labelled (event frequency Unknown until FR-A2; timestamp comparator, not arrival delay; "six matching test/helper files, several process-level"); §4's file-count wording narrowed; FR-K2's labels narrowed (ready = binary + handshake + evidence; real authentication stays Unknown per Q9); DS-6/B-H5/HO-8 re-worded to the timestamp basis |

**Also applied this round**: §14 restructured (Q5/Q7/Q11 resolved with their
verification; Q8 stays resolved); §8 gains non-behaviors 12 (no external-goal
support) and 13 (no #1343 gate); §12 totals updated (70 declared scenarios);
the PR sweep (23 open; only #1343 touches the ErrorFrame files) recorded in
D15/§11/§17.

*(Round 4 amends two of the actions above — the FR-H5 "already present" claim
and the "no SPA change on the tagged live path" wording — and completes the
FR-H3 carrier ownership; §19 records exactly what and why. This table is the
historical record of what changed in v3b and is left as written.)*

## 19. Changes since v3b (checker findings R3-F01–R3-F07)

The checker's round-3 report
(the round-3 re-check report (kept in the coordination repo)) returned
BLOCK (5 important, 2 nits, no blocker). Every finding was re-verified in the
code at `cebd684` this round before being acted on; **none was rejected**.
The CA rulings (addendum 23 Dec 06:10Z) were not re-opened. Note on R3-F01:
the CA addendum itself names the shared-check sites — "used in the live
refusal, `replay_error` and `replayAlreadyApplied`" — so this round
**completes the application of that ruling** (round 3 had wrongly marked the
live sites as already implementing the full predicate); the ruling is
unchanged.

| Finding | Re-verified in code | Action in v4 |
|---|---|---|
| R3-F01 (important) live refusal helpers lack the shared check's canonical-id half | Yes — `error-notice-frames.ts:27`/`:67` and `frames.ts:1980-1982` check `m.errorEntryId === id` only; `sessions.ts:824` maps saved system errors to `id: raw.id` with no `errorEntryId`; `history-merge.ts:389-408` adopts a live owner only when one exists (commands: `sed -n` reads of all four ranges). The history-first → tagged-live duplicate is real | **Changed.** FR-H5 rewritten: the shared check is now pinned at all its sites with the live helpers' `|| m.id === id` extension named as a required SPA change; the history-first counterexample written in as the second pinned constraint (with the reverse-order one); new declared scenario **B-H9** (canonical-history-first: uncoded task-chat path + coded tagged path, one notice, failed-tick preserved, healthy stream unaffected) linked from FR-H5's §12 row; DS-6 gains the history-first row; the "no SPA change on the tagged path" wording withdrawn from §4, §5.3, FR-H3 and §11 (the frame reader's field threading stays unchanged — the checker's own narrowing); §6 rows amended; §17 rows 2/2b/2c |
| R3-F02 (important) B-G3 still refuses where the ruling requires success | Yes — FR-G3 `:649-650` has "(and the holder is gone)"; B-G3's Given lacked it; `reserveExternalConversation` (`external_run_session.go:353-378`) serves the fast path from the retained driver alone | **Changed.** B-G3's Given now requires the holder gone **and** no usable saved reference (or a resumed CLI rejecting the id); a note separates it from B-G5's retained-holder success case. B-G5/B-G5b/B-G9 untouched |
| R3-F03 (important) DS-3 contradicts terminate-at-N at N = K | Yes — spec-internal contradiction read directly: FR-C2/B-C2 require the fatal notice when C reaches N; DS-3's "cap `N ≥ K`: completes normally … the cap never fires" denies it at equality. Code context re-read (`driver_codex.go:421-443`: old `>` counter — today's behaviour, not the new oracle) | **Changed.** DS-3's normal-completion row now requires `N > K`; a new explicit `N = K` fatal boundary row (terminate-at-N at equality, marked as the FR-C2 specification choice); the started-without-completion row gains the still-running precondition `C < N` (a prior `C = N` has already terminated) |
| R3-F04 (important) v3b dropped DS-7/DS-8/DS-9 while tests still reference them | Yes — grep over v3b: 8 matrix rows (FR-F1/F2/F3, FR-I1/I4, FR-J1/J2, FR-L1), 3 §11 rows (WP-L/WP-J/WP-I), FR-L1 prose and B-L1 reference them; no `**DS-7|8|9` definition exists (grep exit 1 for definitions). v2's definitions read at `spec-draft-1969-v2.md:1183-1211` and each boundary checked against the code (memory PUT refusal, strict create schema, rest_tools PUT refusal, read-failure refusal text, save-warning sites, WP-L paths) | **Changed.** All three datasets restored into §10 after DS-6 — DS-7 and DS-8 essentially as v2 wrote them (still consistent with the code); **DS-9's goal rows rewritten to the CA-authorized native goal path** (external-goal premise not restored — non-behavior 12). No reference was deleted; all 11 referencing sites now resolve |
| R3-F05 (important) WP-H's task-chat entry-ID change had no file/window handoff | Yes — `ws_task_chat_refusal.go:116` discards the saved entry (`_, saveErr :=`); `ws_recipient.go:204-217` `sendRecipientRefusalError` accepts no saved-row id (its callers read); WP-H's §11 row 7 omitted both files while FR-H3/WP-H tests include task chat | **Changed.** FR-H3's task-chat bullet now names the concrete carrier change (`refuseTaskChat` keeps the entry; `sendRecipientRefusalError` gains the optional id parameter — the small shared-builder option, no second writer, no redesign); §11 row 7 gains `ws_task_chat_refusal.go` + `ws_recipient.go` with the **serial H→I window** (WP-I's later admission-gate edit of the same file happens after WP-H's carrier window, same backend owner); WP-I's row and gate cell updated; FR-H3's §12 test row names the carrier builder |
| R3-F06 (nit) FR-E2's OpenCode branch had no linked scenario | Yes — `argsafety.go:199-210` opencode entry's reason says the dropped bypass is redundant "already applied unconditionally" by the driver, which FR-E1's change makes false; FR-E2's §12 row linked only B-E7/B-E8; B-E1 checks the real run, not the filter reason | **Changed.** New declared scenario **B-E9** (opencode argument-filter truth: the entry's reason must be true of the landed posture — rewritten or removed — and the filter still drops a redundant/dangerous bypass copy) linked from FR-E2's §12 row |
| R3-F07 (nit) HO-8's timestamp causality and three label errors | Yes — `replay-and-status-frames.ts:1032-1038` `isSameMoment` compares two event timestamps (re-read); HO-8 still claimed waiting moves them; §12 totals said "FR-E8" (undefined — B-E8 is the scenario) and "FR-F6 until the founder approves" (the founder-gated FR is FR-F4, verified by B-F6); §11 called four listed roles "three named slots" | **Changed.** HO-8 keeps the long-wait reconnect as a real-app case and states it changes arrival time, not the compared timestamps (the boundary stays with the controlled slice tests, B-H5/DS-6); totals labels corrected to B-E8 and FR-F4-via-B-F6; B-H9 added to the at-runtime OPEN item; §11 says four named slots |

No finding was rejected. No CA decision re-opened. v3b, v3, v2, v1 and all
earlier reports are untouched files; this draft is a new file (v4).

## 20. Changes in this decision round (23 Dec 2026)

This round applies decisions and opens no new design question: the founder's
three answers of 09:33Z (§15) and the CA's four resolved questions of 08:32Z
(§14) were applied to the operative text. The draft is renamed **v5** for this
round (the report reviewing it is the v5 round's report). No requirement not
named below was weakened; Q1–Q3 stay OPEN; FR-J1 (the warning for a
**finished** helper with a goal) stays — it is a different case from the
closed H1; the G11 driver fault stays with FR-B2 (D14 — every `tool_use`
reported as a permission request is fixed by the mapping, not by a posture
change); FR-E1/E2 stay for OpenCode and Codex. The historical sections §18
and §19 are left exactly as written.

| Decision | What changed (every place touched) |
|---|---|
| **D-F1** (founder §15.1, option A: the Claude Code helper stays exactly as today, asks for nothing) | §1 item 6 (scope 1 decided); §3 D4 rewritten (the answer recorded, no longer pending); FR-E1 rewritten — the "if the founder chooses the safer mode" text and the conditional `driver_claude.go`/`argsafety.go` Claude posture are gone; the docs risk sentence kept (Anthropic advises this mode only for isolated machines — FR-E1, FR-X1, §16); FR-E2 rewritten (Claude's argsafety entries are not edited); §9 scenario **B-E8 deleted** (it existed only for the conditional founder branch); §11 row 5 — the conditional Claude driver file row and the "Claude part waits for the founder" gate removed; §12 rows FR-E1/FR-E2 lose their B-E8 links; §12 totals and OPEN list updated |
| **D-F2** (founder §15.2: the parent sees exactly "This helper was stopped.", nothing about missing messages; CA 09:34Z) | **FR-J2 removed** (a prepared warning path for the stopped case would have no user) — replaced in §7 by a tombstone note stating that H1 is closed and what the parent sees; **B-J2 deleted**; the DS-9 stopped-warning row removed; §8 non-behavior 11 rewritten from "no copy before the founder answers" to the decided "nothing about missing messages ships"; §11 row 11 — WP-J's files, test window and gate narrowed (no stopped-save-warning preparation; stopped wording unchanged unless the founder picks B, §15.2); §12 FR-J2 row removed; FR-J1's cross-reference to FR-J2 fixed; §15 answer 2 updated (the earlier "internal typed warning may stay attached" clause is superseded by the CA's 09:34Z ruling) and the historical question text marked superseded. A failed history save stays a **server log line** — verified to exist today (`announceExternalSaveFailure`, `external_live_view.go:363-382`; new §6 row) — so no new log requirement was added. FR-J1 stays |
| **D-F3** (founder §15.3: no migration code and no live-record rewrite by this epic; the Mac team hand-cleans the existing records after landing, copy saved first) | FR-F4 rewritten (the deliverable is a hand-clean-up receipt from the Mac team — not a code change); B-F6 rewritten (the receipt is the check; no migration/rewrite code exists in this epic); §12 FR-F4 row rewritten (audit-oracle = the receipt; OPEN until the receipt exists); §12 totals' OPEN list updated; §15's historical question 3 marked superseded. FR-F3 (new helpers get no stored policy) is untouched |
| **Q4/Q6/Q9/Q10 resolved (CA 08:32Z; §14)** | §14: the four rows moved to RESOLVED with their answers; the preamble updated. Q4 applied in FR-C4 (own CLI-side tables; the provider mirror keeps its five phrases) and FR-D3; Q6 applied in FR-I2, B-I4 and DS-8 (refuse during start-up with the approved sentence); Q9 applied in FR-K2 and §11 row 10 (only sign-ins that are really honoured count as evidence); Q10 applied in FR-I3 and §11 row 12 (the task-run body `pkg/agent/task_executor_run.go` sets the flag; the steered body stays untouched). §7 WP-A's prerequisite line and §11 row 1's gate updated (Q4 resolved; Q1–Q3 stay OPEN until the HO-1/HO-4 receipts and the Q3 capture exist) |

Counts: **56 FRs** (was 57 — FR-J2 removed), **70 declared BDD scenarios**
(was 72 — B-E8 and B-J2 removed), 56 traceability rows (was 57), and **six**
explicitly OPEN items in §12's totals (was seven — B-E8's founder-gated item
is gone; FR-F4's item stays, now gated on the Mac team's receipt). Nothing
else was renumbered: the FR-J2/B-J2 numbers are retired (not reused), so
older reports' references stay unambiguous.

## 21. Changes in round 6 (23 Dec 2026)

This round puts the answered questions and the new recordings into the spec.
Sources: the CA rulings of 12:31Z (relayed by the lead), the founder's
answers of 13:41Z, the WP-A receipts v1–v6
(`wpa-receipts-v1..v6*.md`)
and reports (`wpa-report-v2.md`, `wpa-report-v3.md`),
the two checker reports (`wpa-checker-report-v1.md`,
`-v2.md`), and the recordings on branch `work/1969-wpa-public-1` (the
scrubbed public snapshot of the capture work; one commit `cd37484e4` on the
release tip `cebd68478`; the private capture branch stays unpublished per
checker finding O11). Every existing ID is unchanged; one FR and two
scenarios are added; no requirement was weakened.

| Item | What changed (every place touched) |
|---|---|
| **Q1 ANSWERED** (CA ruling, 12:31Z) | §14 Q1 row OPEN → ANSWERED: `--dangerously-skip-permissions` is accepted on both tested versions — OpenCode 2.6.6 (pod; receipts v1 R-7a–e) and 1.19.6 (the spec's version; receipts v3 A1–A5) — and file-write and shell tasks run **with and without** it, no hang; the evidence is checker-verified (wpa-checker-report-v1 §4 — invocation ledger, file results, bogus-flag outputs; wpa-checker-report-v2 §4 — the corrected, bounded acceptance wording). **Wrong-flag note (recorded in the one §14 row — no new table)**: on a bogus flag 2.6.6 prints a named error (`Unrecognized flag: …`) while 1.19.6 prints only bare usage byte-identical to `run --help` (receipt v3 A3, stderr diff-verified) — **anything matching on exact wording must use the exit code, not the text**. Applied: §3 D3 (the check is done; the move to `--auto` proceeds as decided), FR-E1, §11 row 5's gate, HO-1 (met), §12 FR-E1 row, §17 row 22 |
| **Q3 ANSWERED** (CA, 12:31Z) | §14 Q3 row OPEN → ANSWERED: today's per-assistant-event counter (`driver_claude.go:444`) over-counts — one assistant message streamed as several `assistant` events sharing one message.id is counted several times. **Fix specified: count each assistant message.id once.** The recording `claude-2.1.357/multievent.stdout.ndjson` (three assistant events sharing one message id — message A; thinking, text, Write tool-use — then a second message, message B, native `num_turns: 2`; verified by this round's re-read of the public bytes; the real ids were neutralized round 7, checker B-MAJ-01) is the **RED test**: expected Omnipus count **2, not 4**, and a helper still allowed 1 turn must **not** be stopped because 3 events streamed. FR-B5 rewritten on the decided basis; new scenario **B-B9**; §12 FR-B5 row; §6 counter-row note; §1 item 4 note. **Explicit OPEN design point kept, not solved (checker report v1 §5)**: the native `num_turns` is **not** always the distinct-message-id count — `turnlimit.stdout.ndjson` carries ONE assistant message id with native `num_turns: 2`, the cap firing after the `tool_result` event — so the exact counter/backstop contract and its stop ordering stay the implementer's design item with the two recordings as oracles, written OPEN in FR-B5 with its ordering test (driven over `turnlimit`, the native cap fires and the backstop does not stop earlier) |
| **New row — OpenCode shared-database abort** (CA, 12:31Z) | New **FR-E7** (WP-E) + scenario **B-E10** + §12 traceability row + §6 load-bearing row: two OpenCode versions on one database abort — 1.19.6 against the pod 2.6.6's shared database died with `Error: Unexpected error` / `Database is not empty and has no session table` (receipt v3 A1a: exit 1, stdout 0 bytes, stderr 85 bytes, no model call). **Requirement: the driver shows this as a clear error, never as "no answer."** Code evidence (verified by reading, NOT run): `driver_opencode.go:248-268` turns the non-zero exit into exactly one fatal error event whose message contains the stderr tail; the helper screen shows the classified catalogue sentence — today the generic `external_cli_failed` sentence (`LLMError.yaml:235-239`) — **not** the raw wording, which is log-only (`external_run_error.go:42-84`, ADR-051 B2); stated in the FR. **No code to merge versions** (CA: not wanted). Tests: the fake-process driver unit test (one fatal event, stderr tail carried) and the shown-and-saved typed-failure check; §11 row 5's test window names them |
| **Founder 13:41Z — the stopped text stays as today** | §15 answer 2 rewritten as **ANSWERED, option A**: the parent sees exactly today's sentence "The helper was stopped by <who>. It will not resume on its own." (`helper_event_stop.go:24`) — nothing about missing messages; the A/B follow-up is closed and the shorter "This helper was stopped." is not taken. FR-J2's tombstone OPEN wording replaced by the answered sentence; §8 non-behavior 11 and §1 item 5 updated (no "unless the founder picks B" remains anywhere); §11 row 11: the conditional copy-change line ("if B, a copy-only change in the existing stopped-notice publisher plus a delivery/reload test") **removed** — WP-J carries no stopped-text work. No test-pin on today's wording existed in the spec to keep (round 5's only wording test was the removed B-branch conditional). H1 stays closed |
| **Q2 stays OPEN** (founder 13:41Z) | §14 Q2 row: still OPEN, reason recorded — the founder approved the Codex login and will perform it himself; HO-3/HO-4 and FR-A2's four captures follow that login. FR-A2 marked OPEN (only the real `auth-failed` capture exists, receipt v1 R-8); §11 row 1's gate updated |
| **WP-A recordings DONE** | FR-A1 marked DONE (the four named captures plus `signin-notoken` and `multievent` at `testdata/claude-2.1.357/` on branch `work/1969-wpa-public-1`; receipts v1–v6; checker-verified at the private scrub head `25491c935` — the public snapshot's one deliberate difference is the multievent thinking `signature` replaced by a same-length placeholder, receipts v6, checker finding O12 stays open; the `turnlimit` capture really ends in `error_max_turns`); the WP-A prerequisite paragraph updated (Claude half DONE, Codex half waits for the founder's login); HO-2 marked met, HO-3 pending; §17 row 22 and the gaps paragraph updated. The checker's own OPEN items (O2 the database no-change oracle, O3 the overwritten A1a raw bytes, O5 full spend, O6 service-side attestation, O7 receipt home-root references, O12 the opaque thinking signature, O13 wording follow-ups) remain **evidence-side facts recorded in the checker reports and receipts v6** — the spec has no checker-OPEN section, so they are listed here as history only, not turned into spec requirements |
| **Counts** | 56 → **57 FRs** (FR-E7 added); declared BDD scenarios stated as 71 this round — **corrected round 7: the true count after this round's two additions is 72 (71 numbered scenarios plus B-DOC)** (B-B9 and B-E10 added; round 6's "71" undercounted because its counting command excluded B-DOC, and its claim that round 5's stated "70" was one more than its own mechanical count is **withdrawn** — 70 was correct; checker B-MIN-01); 56 → **57 traceability rows**; **six** OPEN items in §12's totals as stated this round (**seven after round 7** — B-C9 joins, FR-C3's item reworded; FR-B5's item becomes the counter/backstop design point; no other change). All existing IDs stable — FR-E7, B-B9 and B-E10 are new numbers in free slots |

The draft is renamed **v6** for this round (title + Created line; §21
documents the round). §20 (the decision round) and §18/§19 (the earlier
re-check rounds) are left exactly as written.

## 22. Changes in round 7 (23 Dec 2026)

This round applies the four Check-B findings of the round-6 checker
(`wpa-checker-report-v3.md`: B-MAJ-01, B-MAJ-02,
B-MAJ-03, B-MIN-01) and closes Q2 per the CA ruling of 14:29Z
(`ca-ruling-q2-codex-resume-20261223.md`;
evidence: `wpa-report-v6.md`, runs 5–6). Every existing
FR/scenario ID is unchanged; four scenarios are added (B-C6…B-C9); no
requirement was weakened; B-B2 is explicitly **not** waived.

| Item | What changed (every place touched) |
|---|---|
| **B-MAJ-01 — real message ids neutralized** | The two real Claude message ids (five occurrences) are replaced by the neutral labels **message A** (the id shared by the three `assistant` events) and **message B** (the later distinct message) in FR-B5, B-B9, §14 Q3 and §21's Q3 row — the 3+1 grouping and the expected counts (**2, not 4**; a cap of 1 not tripped by the 3-event group) are unchanged. No real id appears anywhere in the spec; the values remain only in the private recordings/fixtures (their fixture disposition is the lead's earlier exception, unchanged here) |
| **B-MAJ-02 — capture-gate claim qualified** | FR-A1's "no dependent FR stays capture-gated on the Claude side" is replaced by the qualified rule: dependent rows stay capture-gated wherever their own required shape is absent — explicitly **FR-B1 / B-B2** (a successful result that is the only answer; none of the six Claude recordings has it). B-B2 stays OPEN and is not waived; FR-A1's named recordings stay captured/DONE |
| **B-MAJ-03 — FR-E1 bounded wording** | "accepted — not silently ignored —" is replaced by the bounded statement: accepted in the recorded invocations; the file-write and shell samples completed with and without it; the **internal permission effect is Unknown**. Q1 stays ANSWERED for its bounded HO-1 check; the move to the documented `--auto` posture proceeds as decided |
| **B-MIN-01 — scenario total corrected** | The declared total was **72** at the round-6 head (71 numbered scenarios plus B-DOC) and is **76** after this round (75 numbered plus B-DOC). Round 6's claim that round 5's stated "70" was wrong is **withdrawn** — 70 was correct; round 6's count of 71 excluded B-DOC. Corrected in §12's totals and §21's Counts row |
| **Q2 CLOSED (CA ruling, 14:29Z)** | §14 Q2 row OPEN → CLOSED; §14 preamble updated; **Q12 added (OPEN)** for `--ask-for-approval` (Unknown, left as is). FR-C3 rewritten on the ruling: the real finding (a bare resume gets no sandbox → read-only fallback, writes fail, run exits 0 with no error — Verified, runs 5–6), the fix (resume carries `-c 'sandbox_mode="workspace-write"'`; a user's extra `--sandbox read-only` translated to `sandbox_mode="read-only"`, never appended; our value wins over a widening extra argument; `danger-full-access` blocked; a resumed run never gets more rights than the first run), the tests (three red scenarios B-C6/B-C7/B-C8 — argv-oracle, no recordings — plus the one real proof run: the write halves met by runs 5–6, the network half OPEN). B-C3 rewritten on the decided mechanism. The ruling's WP-C notes are recorded in FR-C3: (d) one `turn.completed` per run is the usage-counting rule (a genuinely multi-turn conversation stays Unknown); (e) the badmodel warning item is dropped — acceptable if the error reaches the chat (B-C9); (f) `--ask-for-approval` left as is (Q12); (g) the resume recordings stay private. §11 row 1's gate decoupled from Q2; §11 row 4's gate and test window updated; §6's `driver_codex` resume row noted; §12's FR-C3 row relinked; HO-4 updated (write halves met, network half OPEN); FR-A2's and WP-A's Q2 pointers decoupled (their capture status untouched); §17 rows 22/24 and the gaps paragraph updated |
| **Counts** | FRs stay **57** (no FR added); declared BDD scenarios 72 → **76** (75 numbered plus B-DOC; B-C6, B-C7, B-C8, B-C9 added); traceability rows stay **57** (the links gained rows, not the table); OPEN items in §12's totals go **6 → 7** (B-C9 joins, capture-gated on FR-A2's Codex set; FR-C3's item reworded to its residual). All existing IDs stable — B-C6…B-C9 are new numbers in free slots |

Not done in this round (the lead routes it): FR-A2/HO-3's Codex-capture
status — wpa-report-v6 records the four captures as made, but marking them
DONE in this spec is the WP-A lane's brief, not this one; FR-A2's text stands
as written.

## 23. Changes in round 8 (23 Dec 2026)

This round applies the CA's fits after round 8 (comment on the epic, 23 Dec
2026) — including the capture-status update §22 explicitly left to the
lane's brief. The FR-B5 turn-counter contract is decided (no new contract),
Codex sandbox handling is pinned to ONE function that both builders call,
the Codex recordings are marked existent, and the header moves to
Approved. Every existing FR/scenario ID is unchanged; one scenario is added
(B-C10); no requirement was weakened. The round-7 resume-setting text is
kept byte-for-byte unchanged; this round adds no new spelling of it.

| Item | What changed (every place touched) |
|---|---|
| **FR-B5 contract decided** (CA: no new contract; today's comparison; each Claude assistant message id counted once; Claude's own `--max-turns` limit therefore always fires first; an event without an id counts as one) | FR-B5 rewritten — the round-6 "Explicit OPEN design point (not solved)" is closed: the backstop keeps today's greater-than comparison over the per-message-id count, and the stop ordering is pinned (the native cap fires first; the `num_turns`-vs-distinct-ids fact is the ordering test's oracle, not an open item); B-B9's ending rewritten the same way (no OPEN design point remains); §12's FR-B5 row updated; §12's totals lose one OPEN item; §14's Q3 row updated; §17 row 22 updated; the gaps paragraph updated. The round-6 §21 text is left as history |
| **One sandbox function (FR-C3)** | FR-C3 gains the decided function: ONE function decides the effective Codex sandbox value; the first-run builder and the resume builder BOTH call it, so they cannot drift; input = the person's wish (their extra `--sandbox` / `-s` value if present, else none); output = exactly one of `read-only` or `workspace-write`, never `danger-full-access`; default workspace-write; the command carries exactly one sandbox setting — on a first run via `--sandbox <value>`, on resume via the resume config form already ruled in round 7 (kept below unchanged); a person's extra sandbox argument is REMOVED from the extra arguments and read by this function — translated, not appended. FR-C3's tests list gains B-C10. B-C6 pinned to the function's default; B-C8 pinned to the output space; B-C7's Given corrected to the recorded first-run fact. §11 row 4 (WP-C) updated (four red tests before the sandbox-function change); §12's FR-C3 row relinked |
| **New fact + new scenario B-C10** | Verified 23 Dec by running the installed Codex parser (no model): two sandbox settings in one first-run command make Codex refuse to start (exit 2, "cannot be used multiple times"; `-s` counts as `--sandbox`), and `exec resume` rejects both spellings — so today a person's extra `--sandbox read-only` breaks every first run. Recorded in FR-C3 and in B-C7's Given; new scenario **B-C10** (a person's extra `--sandbox read-only`, and separately `-s read-only`, yields exactly one sandbox setting on the first run; the same wish on resume gives exactly one setting) with its red-test row in §11 row 4 and §12's FR-C3 row |
| **Codex recordings exist** | FR-A2's status rewritten (OPEN/blocked-on-re-auth → the four captures exist at `testdata/codex-0.179.0/` at commit `0a671b525` on branch `work/1969-wpa-public-1`); WP-A's closing status paragraph updated (the same stale restatement); HO-3 marked met at that commit; §11 row 4's test window no longer waits for the set; B-C9's "(it lands with FR-A2's Codex set)" replaced — the test can start now; §12's totals reword B-C9 (no longer capture-gated). Still Unknown, untouched: the tool-only answer shape (FR-B1/B-B2), the out-of-credit wording (FR-C4/FR-A4), `--ask-for-approval`'s effect (Q12), the proof-run network half (HO-4), the `turn.completed` frequency in a genuinely multi-turn conversation |
| **Status: Approved** | The header's `Status: Draft` → `Status: Approved` plus the line "Approved: CA fits 23 Dec 2026 (comment on the epic) after round 8"; the draft is renamed **v8** (title + Created line) |
| **Counts** | FRs stay **57** (no FR added); declared BDD scenarios 76 → **77** (76 numbered plus B-DOC; B-C10 added); traceability rows stay **57** (B-C10 rides FR-C3's existing row); OPEN items in §12's totals go **7 → 6** (FR-B5's design point decided; B-C9 stays OPEN only as an unimplemented test). All existing IDs stable — B-C10 is a new number in a free slot |

Out of this round's brief, left exactly as written: the `turn.completed`
frequency statements outside FR-A2/HO-3 (§1 item 4, §6, FR-C2, DS-3) — no
measured number was supplied to this round, and the brief named only FR-A2,
HO-3, the WP-C row and B-C9 for the recordings-exist change. The
§22 closing note ("marking them DONE … is the WP-A lane's brief, not this
one") is discharged by this section.
