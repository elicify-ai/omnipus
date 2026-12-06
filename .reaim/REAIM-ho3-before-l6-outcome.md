# HO-3 ending re-aim — author plan and evidence ledger

Lane: Feature. Author models: glm-5.1 then gpt-6.1-sol (same test-author session; provider-limit handoff directed by Team B). Checker must use neither author model and must be a separate instance. Base: 904581b6b13afdf347085065c530fcff4d92656d. Process 2026-12-05.4; Rules-version 2026-12-05.2.

## Oracle frozen before edits

Fully read `/workspace/omnipus-coordination/decisions/2026-12-06-ca-l4-redirect-ends-task-goal.md`. Ruling Q1 A, line 11: the task is held only for the one answering turn; then it ends exactly as a Stop (same status/reason, no try, no Judge, no restart). Line 12 retains the unstartable-turn rule. The original Done-through-Judge ending steps contradict line 11. No product file will change.

Committed test-only reconciliation: **099995d80561a659a8a3aa4a4d2aba4a144523b1**. RED log: `/workspace/scratch/l4-redirect-end/.reaim/out-1/old-red-count1.log` (old product d161f5626966615a64442a36b88e6a5ce3b6f7e1, exit 1). GREEN log: `/workspace/scratch/l4-redirect-end/.reaim/out-1/green-count3.log` (committed head, exit 0). The runner executed RED before GREEN, using a byte-identical re-aimed test file in both trees.

| Test in `/workspace/scratch/l4-redirect-end/pkg/agent/ho3_task_redirect_red_test.go` | Old line on 904581b6b | New line on 099995d80 | Ruling line | RED before / GREEN after log lines |
|---|---|---|---|---|
| `TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt` | 245–248: Eventually `StatusDone`, "the continuation claims met and the Judge confirms" | 245: real plain-Stop control; 278: `ho3RequirePlainStopEnding`; helper 220–236 compares control status/result/attempts and zero Judge calls | 11 | RED 750–768: helper :230, expected "failed" / actual "done", `--- FAIL` (0.45s), after original prompt assertions. GREEN 646 / 2584 / 4522: `--- PASS` (0.44s / 0.34s / 0.34s) |
| `TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble` | 297–300: same Done-through-Judge check | 289: real control; 329: same ending helper; saved/live bubble assertions byte-identical | 11 | RED 1518–1536: helper :230, expected "failed" / actual "done", `--- FAIL` (0.34s), after saved/live bubble assertions. GREEN 1292 / 3230 / 5168: `--- PASS` (0.34s / 0.34s / 0.35s) |
| `TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive` | 343–346: same Done-through-Judge check | 343: real control; 344–345: hold answering call via existing barrier; 373: release after all original in-progress/goal/count assertions; 376: same ending helper | 11 | RED 2286–2304: helper :230, expected "failed" / actual "done", `--- FAIL` (0.35s), after all original running-turn assertions. GREEN 1938 / 3876 / 5814: `--- PASS` (0.35s each) |

## Boundary and scope

Real AgentLoop, TaskExecutor, task/goal/session stores and Stop/redirect paths. Only existing fake provider edges. Reuse `rePlainStopControl` with ExecuteTask (the original three tests' entry, nil occurrence); do not infer expected endings from product output constants. One new ending helper used only by the three named tests. In the scheduled test only, use the existing `holdContinuationFrom(2)`/`letContinueRun` barrier so its original assertions actually observe a running answering turn. All other tests and helpers unchanged. Same 20-second terminal wait as the old ending; no widened timeouts.

Name/purpose note: base lines 303–308 and function name at 313 can imply the task remains active after the answer, contrary to ruling line 11. Proposed new name: `TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped`. Retain the existing name for this ending-only patch and stable discovery; clarify the description's temporal scope to the running answering turn. Test retained, not dropped.

## Proof plan

One runner job, serial processes, CGO_ENABLED=0, tags goolm,stdjson, -p 1: the re-aimed file copied into a separate worktree at d161f5626966615a64442a36b88e6a5ce3b6f7e1 (old product) -count=1 must fail at the new ending assertion, not setup; the final-head three tests -count=3 must pass; requested wider pattern -count=1 must retain the two known failures, never report an overall pass; vet pkg/agent. Keep scripts and outputs under `/workspace/scratch/l4-redirect-end/.reaim/`, output `.reaim/out-1`, old tree via --sync, runner refusal line 2 and allowed cleanup EXIT trap line 3. No pod-side tests, no deletion, no push. GREEN-after-fix and mutation audit remain the independent CHECK instance's responsibility, not a self-audit claim.

## Completed runner proof — 07:51:59Z

One runner job only, tmux `ho3-reaim-099995d80`, heavy-capped PID 8565; `/workspace/scratch/l4-redirect-end/.reaim/out-1/start.txt` starts `start 2026-12-06T07:45:27Z heavy_capped_pid=8565`. Waited in the same turn with an until-loop until `/workspace/scratch/l4-redirect-end/.reaim/out-1/heavy.exit` arrived. The first progress report was written at 07:45Z, before 08:30Z. Pre-commit and progress reports are preserved under `/workspace/scratch/l4-redirect-end/.reaim/report-before-commit.md` and `/workspace/scratch/l4-redirect-end/.reaim/report-progress-0745.md`; the original plan is preserved at `/workspace/scratch/l4-redirect-end/.reaim/reaim-plan-before-proof.md`.

Exact commands are saved in `/workspace/scratch/l4-redirect-end/.reaim/out-1/commands.txt`. All Go commands ran on runner-b, serially, with CGO_ENABLED=0, tags goolm,stdjson and -p 1. Toolchain: Go 1.27.4 linux/amd64. Raw exit codes are in the separate stage `.exit` files and `/workspace/scratch/l4-redirect-end/.reaim/out-1/summary.txt`:

| Stage | Raw exit | Evidence |
|---|---:|---|
| Re-aimed tests on old product, count 1 (RED, run first) | 1 | All 3 named tests fail at the new ending status assertion, never at setup; raw assertion blocks detailed above |
| Same re-aimed tests on commit 099995d80, count 3 (GREEN) | 0 | All 9 named executions pass, no skips; each case's three PASS lines detailed above |
| Requested wider pattern, count 1 | 1 | 318 top-level PASS / 2 FAIL; **still RED**. `/workspace/scratch/l4-redirect-end/.reaim/out-1/wider-count1.log`:35910 `TestRedirect1931_MainChatTypedInConnectorIsAnsweredThroughItsCapturedRequest`; :73426 `TestStopRedirect2043_NoticeLinesMatchSpecTableL`. All six HO-3 tests pass in this run. These two named items remain OPEN for the lead, not dismissed or fixed here. |
| Vet, pkg/agent | 0 | `/workspace/scratch/l4-redirect-end/.reaim/out-1/vet.exit`, no vet diagnostics |
| Tracked-file binding, before and after commands | 0 / 0 | `/workspace/scratch/l4-redirect-end/.reaim/out-1/binding-before.log` and `/workspace/scratch/l4-redirect-end/.reaim/out-1/binding-after.log`: all 15,280 tracked hashes match in each tree; old tree is d161f5626 plus only the identical re-aimed test file |

`devpods: runner-b (home) · waited 0s · start 1.9s · sent 30585 files/391.5 MB in 29.6s · ran 358.7s · copied back 18 files in 4.3s · exit 0`. The wrapper's 0 verifies the receipt shape only; the wider Go result remains 1. `/workspace/scratch/l4-redirect-end/.reaim/out-1/proof-validation.log` checks exact per-case collection counts, named RED assertion messages and the wider failure set. Raw blocks were also read manually, independently of that summary.

No product code changed; no new local Go or vitest process. Only the single test file is committed. Both author and committer are Daniel Piatkowski <10800669+daniel-piatkowski-ai@users.noreply.github.com>; `git interpret-trailers --parse` printed nothing. No push. Independent AUDIT/mutation CHECK is **deferred to CHECK**, never self-certified by this author session; no audit PASS or score is claimed.

## Pre-edit impact and evidence

| Claim | Evidence | Certainty |
|---|---|---|
| Base and clean tracked tree | `git status --short; git log -3; git branch --show-current` exit 0: 904581b6b on work/l4-redirect-end; only pre-existing untracked .fix/.red/.heavyignore/redirect-end-red.sh | Verified |
| Original ending-only failures | `/workspace/scratch/l4-redirect-end/.fix/out-904581b6-r2/wider.log` Error Trace 245 / 297 / 343, "arrange: the continuation claims met and the Judge confirms"; summary exit=1 | Verified |
| Impact limited to test definitions | GitNexus ToolSearch returned unavailable; `rg` sweep across pkg/agent, .github, scripts found no callers of the three tests beyond their definitions | Inferred — graph unavailable; direct-reference fallback only |
| **Self-check** | Re-read all three complete bodies, shared provider/control helpers, ruling lines 11–12, and prior failure blocks before planning; no product edits or test executions yet | Verified |

skills: omnipus-shared-rules, elicify-test-writing, test-integrity-audit (loaded earlier; author guidance only, no self-CHECK), gitnexus-impact-analysis (file-path fallback).

## Authorized rename and real L-6 pin — 2026-12-06 08:05Z brief

The lead reports CA approval at 08:00Z (cross-team message 1579044485143330887) and explicitly authorizes replacing the stale L-6 BLOCKED placeholder under R2. This is the same author session, glm-5.1 then gpt-6.1-sol; no access to the separate Sonnet CHECK worktree. Parent for this one tests-only commit: 099995d80561a659a8a3aa4a4d2aba4a144523b1.

| Old name | New name | Disposition |
|---|---|---|
| `TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive` | `TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped` | **Rename**, not delete/add; same body, assertions and function location (line 342 on parent). The earlier proposal is now approved. |

### Independent L-6 oracle (read before editing)

Quoted verbatim from `/workspace/logs/chat-effort-lane/uat-2043/spec-1931-00a3b7086.md`, table L row L-6, line 808:

```text
| L-6 | 6, Stop before the start | `Stopped. Your instruction was not run.` | n/a (nothing was captured or written) |
```

FR-036, line 790, says an accepted Stop after the redirect's own stop and before the new turn starts drops the instruction before any write: "no transcript entry (web path), no capture (FR-028 path), no turn. It MUST send L-6 to the chat that typed the redirect (web chat or connector chat), and nothing else." The expected `lineL6` in the test remains unchanged and independent of `redirectStoppedBeforeRunLine` in production.

### Bounded test-only plan

Replace just the L-6 subtest body of `/workspace/scratch/l4-redirect-end/pkg/agent/stop_redirect_table_l_lines_test.go`: R3T1's existing fake-provider edge and real `redirectOrdinarySession` front door register the wait; the second person's Stop settles while that call lingers. Use the existing, unchanged `stopRedirectTableLNotice` helper for exact notice bytes, route and one-message check. Also require no new provider call and no transcript entry containing the dropped instruction (FR-036). Keep all other table-L subtests, constants and helper assertions byte-identical. Update the stale no-seam comment only.

One remote runner job, `/workspace/scratch/l4-redirect-end/.reaim/out-2`: M-L6 changes only the production L-6 message in a separate clone, saves the applied diff, runs only the L-6 subtest to require an exact-message failure, restores immediately and proves restored L-6 green; the committed renamed test and full table-L test run count 3 with all L-6 RUN markers present; the requested wider pattern runs count 1 (only the known 1931 failure expected); vet. Serial processes, CGO_ENABLED=0, tags goolm,stdjson, -p 1. No product mutation in the author tree, no committed mutant, no pod test run, no push. Runtime evidence pending; independent AUDIT remains separate.

## Final evidence / self-check

| Claim | Evidence | Certainty |
|---|---|---|
| Re-aim detects old behavior before green | `/workspace/scratch/l4-redirect-end/.reaim/out-1/commands.txt` and per-stage exits: old-product command first, exit 1; each raw failure is at helper :230 with expected "failed" / actual "done"; final-head command next, exit 0 with each named test passing three times | Verified |
| Wider result still OPEN, not a feature PASS | `/workspace/scratch/l4-redirect-end/.reaim/out-1/wider-count1.exit` = 1; raw FAIL lines :35910 and :73426; 318 top-level PASS, 2 FAIL | Verified |
| No unrelated test edits or product changes | `python3 -I /workspace/scratch/l4-redirect-end/.reaim/check-scope.py`, exit 0, `/workspace/scratch/l4-redirect-end/.reaim/scope-final.log`; all pre-ending statement bodies and assertions compare byte-identically, six names retained; commit diff only the one test file | Verified |
| Tree receipts cover actual runner inputs | Before/after runner hashes and final pod binding check exit 0: 15,280 tracked files per tree; same re-aimed test SHA256 in both. Old product tree preserved at `/workspace/scratch/l4-ho3-reaim-old-d161f562` | Verified |
| Vet, identity and no push | `/workspace/scratch/l4-redirect-end/.reaim/out-1/vet.exit` = 0; `git show --format=fuller --stat HEAD` re-read after execution, Daniel Piatkowski author+committer; `git interpret-trailers --parse` printed nothing; no push command issued | Verified |
| Follow-up completed with evidence | `/workspace/scratch/l4-redirect-end/.reaim/followup-completed.log`, `agent-followup done f-14f34fcf` exit 0, receipt and report paths named in completion note | Verified |
| **Self-check** | Re-read committed diff and ruling; re-ran scope preservation and payload-binding checks (both exit 0), read all three raw RED assertion blocks and all nine raw GREEN markers, verified only the two expected wider failures, no product edits after the run. Mapping/report checked against those receipts; independent CHECK/mutation remains deferred. No tests re-run on the pod. | Verified |
