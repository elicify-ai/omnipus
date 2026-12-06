Lane: Feature  Author model: glm-5.1 then gpt-6.1-sol  Checker model: (lead fills)  Commit: 6818766383499bc3b3704df3daaf8c95ad9d3b50

Status: PREPARING on the required parent; this is the report-before-commit plan, not a result or self-AUDIT. The final prepared head will replace the header after committing. No runner launch before Team B lead's explicit `GO l4-r7`.

## Authority and independent oracles

CA ruling 2026-12-06 10:20Z in #cross-team, message **1579078698722926593**, as relayed in the Team B lead's 10:25Z dispatch:

> exactly one L-1 notice plus exactly one L-6 notice, no extras.

The same dispatch directs:

> Add "goal round unchanged" to ho3RequirePlainStopEnding

These are the ruling lines supplied by the lead; no unprovided wording is attributed to the original Discord message. Source dispatch: /workspace/logs/chat-effort-lane/ho-tests/steer-1025-l6-mattempt.txt. Existing task-ending authority: /workspace/omnipus-coordination/decisions/2026-12-06-ca-l4-redirect-ends-task-goal.md, Q1 A:

> A redirect in a task or scheduled run chat keeps the L4 hold only for the one answering turn. After that turn the task ends exactly as a Stop ends it (same status, same stop reason, no try used, no judge round, no restart), reusing the existing end path (endTaskWithoutAttempt with the held reason). No new status, no new field, no frontend change.

Both notices are independently owed by /workspace/logs/chat-effort-lane/uat-2043/spec-1931-00a3b7086.md (read before edits):

**FR-033, line 780 (verbatim):**

> **FR-033 (case 1: a person's Stop, wherever it was pressed).** When the record is **stopped by a person**, whatever the turn returned (an error, a normal end, a normal end with text), the system MUST withdraw the request (FR-035) and send line L-1 to the chat that typed the redirect. Never L-0, never a reminder, never a later answer, and the request is not delivered again when M runs again. The line goes to the typing chat even when the Stop was pressed there too (a person may then see "Stopped" twice); there is no "where was Stop pressed" logic.

**FR-036, line 790 (verbatim excerpt):**

> When a Stop for the redirected chat is accepted after the redirect's own stop and before the new turn starts, the redirect MUST drop the instruction when its wait ends, before any write: no transcript entry (web path), no capture (FR-028 path), no turn. It MUST send L-6 to the chat that typed the redirect (web chat or connector chat), and nothing else.

**Table L (verbatim rows):**

```text
| L-1 | 1, a person's Stop | `Your instruction was stopped.` | `Your instruction was stopped. It could not be withdrawn, so an answer may still arrive here.` |
| L-6 | 6, Stop before the start | `Stopped. Your instruction was not run.` | n/a (nothing was captured or written) |
```

The first started instruction owes L-1; the second, still waiting instruction owes L-6. The spec fixes each notice's bytes and route, not their relative order across independent instructions. The case must reject missing, duplicate, wrong-route, modified and extra notices; no output is silently discarded.

## Old/new/ruling lines and bounded plan

| Area | Old line/behavior on parent 6818766383499bc3b3704df3daaf8c95ad9d3b50 | New line/behavior planned | Ruling line |
|---|---|---|---|
| L-6 notice call | `stopRedirectTableLNotice(t, f, m.ID, lineL6)`; helper expects exactly one message globally | `stopRedirectTableLNotice(t, f, m.ID, lineL1, lineL6)`; variadic helper checks exact byte strings as a multiset, exact route on every notice, no extras; join continuation work before reading | CA 10:20Z, message 1579078698722926593: "exactly one L-1 notice plus exactly one L-6 notice, no extras." FR-033 plus FR-036 and table L above |
| HO-3 T1/T5/T6 ending | `control.AttemptCount == ended.AttemptCount`, zero Judge calls; no post-ending goal Round check | Capture `roundBefore := taskGoalRecordOf(t, tk.ID).Round` before starting the task; pass it to `ho3RequirePlainStopEnding`; add `require.Equal(t, roundBefore, taskGoalRecordOf(t, tk.ID).Round, ...)` after the executor joins | CA 10:20Z dispatch: "Add \"goal round unchanged\" to ho3RequirePlainStopEnding"; Q1 A: "no try used" |

Only two tracked test files will change: /workspace/scratch/l4-redirect-end/pkg/agent/stop_redirect_table_l_lines_test.go and /workspace/scratch/l4-redirect-end/pkg/agent/ho3_task_redirect_red_test.go. Preserve all test discovery names, all other table-L subtests, exact line constants, existing HO-3 assertions, controls and timeouts. The generalized helper's single-message calls remain exact; only L-6 expects two distinct notices. No production edit, new pod clone, test skip or push.

The strengthened Round oracle uses the same goal's pre-execution snapshot, not a post-redirect read that could already include the mutant's spent try. Keep all status/reason/AttemptCount/Judge checks; the new Round check closes the separate inner-try counter gap.

## RED and proof plan — results OPEN

Saved before-change RED: /workspace/scratch/l4-redirect-end/.reaim/out-2/attempt-2/green-count3.log, raw exit 1; L-6 runs at 1011/2153/3295 and fails at 1143/2285/3427 on the single-notice assertion with the valid extra L-1. This is the explicitly authorized notice-oracle reconciliation, not a product bug claim. Parent report: /workspace/logs/chat-effort-lane/ho-tests/REPORT-l6-rename.md.

Sonnet's separate CHECK report /workspace/omnipus-coordination/chat-effort-l4/redirect-end-0999/CHECK-099995d80.md names M-ATTEMPT surviving T1/T5/T6. That is a received finding; this author will not substitute it for the new requested mutation run or self-certify its own AUDIT.

Prepare ONE remote runner job for a new /workspace/scratch/l4-redirect-end/.reaim/out-3, but do not launch it in this turn. Required order: vet; four named parent tests (HO-3 T1/T5/renamed T6 plus table-L, including L-6) count 3; M1 drops L-6, M2 duplicates L-1, M-ATTEMPT spends an inner try before ending, each separately in an isolated runner-only payload copy with saved applied diff, raw red result and immediate cmp restoration; restore-green checks; same full named selection count 3 afterward. Serial Go processes only, CGO_ENABLED=0, tags goolm,stdjson, -p 1. No wider/full suite, race, paid call or pod test run.

Runner script starts with full prepared SHA, remote refusal and allowed remote EXIT cleanup trap. Probe /data/tmp first (record W when writable), use it for TMPDIR or explicitly record /tmp fallback; summary starts with that probe, hostname, nproc and free -m. Bind all tracked input hashes before/after. --output limits copyback to logs/diffs/receipts only; the isolated source copy is created only on the runner. .heavyignore retains existing entries and gains dist/. Launch recipe uses HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped --timeout 6h --output, detached tmux with -c /workspace/scratch/l4-redirect-end, PID/time-first start.txt; only after GO l4-r7.

## Preparation evidence

Process 2026-12-05.4; Rules-version 2026-12-05.2. Skills: omnipus-shared-rules and elicify-test-writing ongoing; test-integrity-audit freshly invoked and separate-context rule read. This is author-side repair/preparation, not an independent AUDIT; no score/PASS is issued.

| Claim | Evidence | Certainty |
|---|---|---|
| Required parent verified before work | `date -u; git rev-parse HEAD; git status --short`, exit 0: 2026-12-06T10:16:15Z, HEAD 6818766383499bc3b3704df3daaf8c95ad9d3b50; only pre-existing untracked scratch artifacts | Verified |
| Independent notice and no-try oracles read first | /workspace/logs/chat-effort-lane/uat-2043/spec-1931-00a3b7086.md, FR-033/FR-036/table L; /workspace/omnipus-coordination/decisions/2026-12-06-ca-l4-redirect-ends-task-goal.md::Q1 A; supplied CA ruling line above | Verified |
| Impact scoped to two test helpers and their local cases | ToolSearch returned no GitNexus tools; `rg` found four stopRedirectTableLNotice calls and three ho3RequirePlainStopEnding calls, all in their own test files; no production caller | Inferred — direct-reference fallback, no graph analysis claimed |
| Execution evidence pending GO | No runner, Go test or vet command launched for l4-r7; requested results remain OPEN | Unknown — not run yet |
| **Self-check** | Re-read both full target test files, exact spec/ruling, saved clean failure and checker finding; planned assertions are independent and stronger per authorized reconciliation; no product edit or test execution. Final diff/scripts/commit proof still pending preparation | Verified |
