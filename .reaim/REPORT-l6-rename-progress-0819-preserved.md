Lane: Feature  Author model: glm-5.1 then gpt-6.1-sol  Checker model: (lead fills)  Commit: 6818766383499bc3b3704df3daaf8c95ad9d3b50
Correction: the /tmp-synced clone was unavailable on runner-d; the first attempt exited 1 in binding before any Go command or mutation (all receipts preserved). Cause of missing sync is Unknown, not a product failure.
08:19:01Z progress: full-batch retry launched in tmux l6-rename-681876638-r2, heavy-capped PID 15137; workspace-based clone, new /workspace/scratch/l4-redirect-end/.reaim/out-2/attempt-2/. Follow-up f-3116e6e4 remains active; staying in-turn. Runtime proof OPEN.
Rename (not delete/add): TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive → TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped; body unchanged.
L-6 oracle is table L row L-6, /workspace/logs/chat-effort-lane/uat-2043/spec-1931-00a3b7086.md:808: "Stopped. Your instruction was not run." FR-036 line 790 requires the accepted second Stop to drop the waiting instruction before any write/turn.
Replace only the stale BLOCKED subtest with existing R3T1 production-entry arrangement; assert exact line/routing/single notice via stopRedirectTableLNotice, no later provider turn, no transcript entry for the dropped instruction.
One proof batch remains planned together: M-L6 only in /workspace/scratch/l6-mutant-681876638-r2, restore proof, renamed case/table-L ×3, wider ×1, vet. Both payloads hash-bound to this commit; no local Go/vitest process. First runner attempt ran no tests; second attempt pending.
Independent CHECK on neither author model remains separate; no AUDIT verdict or mutation score claimed by this author session.
skills: omnipus-shared-rules, elicify-test-writing, test-integrity-audit (earlier author guidance); GitNexus impact skill/file fallback.
| Claim | Evidence | Certainty |
|---|---|---|
| Exact independent oracle | Spec copy at /workspace/logs/chat-effort-lane/uat-2043/spec-1931-00a3b7086.md, table L row L-6 and FR-036, fully read before selecting implementation mutation | Verified |
| Existing wait arrangement is real | /workspace/scratch/l4-redirect-end/pkg/agent/stop_redirect_window_r3t1_test.go::r3StartFirstRedirect/r3StartSecondRedirect call redirectOrdinarySession; prior /workspace/scratch/l4-redirect-end/.reaim/out-1/wider-count1.log:73560 emits L-6, :73564 PASS | Verified |
| Impact scoped to tests | ToolSearch returned no GitNexus tools; reference sweep shows original test and table-L helper definitions/usages | Inferred — direct-reference fallback |
| **Self-check** | Read both complete test files, pending-redirect registration path, exact spec row/FR-036, prior R3T1 evidence; plan is two test files only and preserves original helper/other subtests | Verified |
