# HO-3 ending re-aim — author plan and evidence ledger

Lane: Feature. Author models: glm-5.1 then gpt-6.1-sol (same test-author session; provider-limit handoff directed by Team B). Checker must use neither author model and must be a separate instance. Base: 904581b6b13afdf347085065c530fcff4d92656d. Process 2026-12-05.4; Rules-version 2026-12-05.2.

## Oracle frozen before edits

Fully read `/workspace/omnipus-coordination/decisions/2026-12-06-ca-l4-redirect-ends-task-goal.md`. Ruling Q1 A, line 11: the task is held only for the one answering turn; then it ends exactly as a Stop (same status/reason, no try, no Judge, no restart). Line 12 retains the unstartable-turn rule. The original Done-through-Judge ending steps contradict line 11. No product file will change.

| Test in `/workspace/scratch/l4-redirect-end/pkg/agent/ho3_task_redirect_red_test.go` | Old line on 904581b6b | New ending (planned) | Ruling line | RED before / GREEN after |
|---|---|---|---|---|
| `TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt` | 245–248: Eventually `StatusDone`, "the continuation claims met and the Judge confirms" | Run a plain-Stop control first; at the ending, require terminal, join executor, equal control status/result/attempts, zero Judge calls | 11 | Pending one-runner proof |
| `TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble` | 297–300: same Done-through-Judge check | Same control-derived ending; saved/live bubble assertions stay byte-identical | 11 | Pending one-runner proof |
| `TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive` | 343–346: same Done-through-Judge check | Same control-derived ending after releasing the answering call; every existing in-progress/goal/count assertion stays byte-identical | 11 | Pending one-runner proof |

## Boundary and scope

Real AgentLoop, TaskExecutor, task/goal/session stores and Stop/redirect paths. Only existing fake provider edges. Reuse `rePlainStopControl` with ExecuteTask (the original three tests' entry, nil occurrence); do not infer expected endings from product output constants. One new ending helper used only by the three named tests. In the scheduled test only, use the existing `holdContinuationFrom(2)`/`letContinueRun` barrier so its original assertions actually observe a running answering turn. All other tests and helpers unchanged. Same 20-second terminal wait as the old ending; no widened timeouts.

Name/purpose note: base lines 303–308 and function name at 313 can imply the task remains active after the answer, contrary to ruling line 11. Proposed new name: `TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped`. Retain the existing name for this ending-only patch and stable discovery; clarify the description's temporal scope to the running answering turn. Test retained, not dropped.

## Proof plan

One runner job, serial processes, CGO_ENABLED=0, tags goolm,stdjson, -p 1: the re-aimed file copied into a separate worktree at d161f5626966615a64442a36b88e6a5ce3b6f7e1 (old product) -count=1 must fail at the new ending assertion, not setup; the final-head three tests -count=3 must pass; requested wider pattern -count=1 must retain the two known failures, never report an overall pass; vet pkg/agent. Keep scripts and outputs under `/workspace/scratch/l4-redirect-end/.reaim/`, output `.reaim/out-1`, old tree via --sync, runner refusal line 2 and allowed cleanup EXIT trap line 3. No pod-side tests, no deletion, no push. GREEN-after-fix and mutation audit remain the independent CHECK instance's responsibility, not a self-audit claim.

## Pre-edit impact and evidence

| Claim | Evidence | Certainty |
|---|---|---|
| Base and clean tracked tree | `git status --short; git log -3; git branch --show-current` exit 0: 904581b6b on work/l4-redirect-end; only pre-existing untracked .fix/.red/.heavyignore/redirect-end-red.sh | Verified |
| Original ending-only failures | `/workspace/scratch/l4-redirect-end/.fix/out-904581b6-r2/wider.log` Error Trace 245 / 297 / 343, "arrange: the continuation claims met and the Judge confirms"; summary exit=1 | Verified |
| Impact limited to test definitions | GitNexus ToolSearch returned unavailable; `rg` sweep across pkg/agent, .github, scripts found no callers of the three tests beyond their definitions | Inferred — graph unavailable; direct-reference fallback only |
| **Self-check** | Re-read all three complete bodies, shared provider/control helpers, ruling lines 11–12, and prior failure blocks before planning; no product edits or test executions yet | Verified |

skills: omnipus-shared-rules, elicify-test-writing, test-integrity-audit (loaded earlier; author guidance only, no self-CHECK), gitnexus-impact-analysis (file-path fallback).
