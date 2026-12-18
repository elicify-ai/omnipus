# BASE DONE item 4 — replan/replace digest trace ledger

Lane: OM test author, gpt-6.1-sol. Product author: Opus 5.5. Gateway replacement author model: Unknown from the supplied source. Independent CHECK instance/model and audit score: **OPEN**. Author base HEAD: `fb38aac13e68bd27e152e4f82e813000c2ffa4aa`. Process 2026-12-05.4. Date: 2026-12-08.

## Spec trace row

| Spec trace | Required behavior | Test carrying the replan row | Status |
|---|---|---|---|
| **spec-base line 811 — BASE DONE item 4, replan with a replace decision** | A changed row changes the consent digest; the new digest applies that replace; the old digest is refused as stale before writes | `/workspace/wt/a-1094-red-ta-gw-1/pkg/gateway/packages_b8_replan_replace_digest_test.go::TestB8Replan_ReplaceDecisionBindsApplyDigest` | Static assertion-shape mapping verified by reading; **atomic integration, execution and independent CHECK OPEN** |

Source: `/workspace/omnipus-coordination/export-import-1094/spec-base.md::BASE DONE item 4`. “Line 811” is the ruling's historical trace identifier; the stable requirement is that item's replan-with-replace row, not a new numbered requirement.

## R2 authority and atomic replacement rule

`/workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md::ruling 175 row 10`, its **11:26Z correction** and the immediately following **no-pointer-subtest correction** authorize the gateway replacement. Ruling **174** supplies the no-red-at-cut requirement; the detailed replacement authority is **175 row 10**, not an item 10 under 174.

The corrected rule is: remove only `TestBaseStubKindEndToEnd/replan_replace_bound_digest` **in the same integration commit that adds the real gateway test**. Do not add a pointer/always-pass subtest. This ledger names where the row lives; it does not replace execution with a pointer test or waive the requirement.

The removal remains the held D patch at `/workspace/logs/1094/red-build/ta-om-1/d-atomic-integration-only-1.patch`, SHA-256 `07fa552669cb0e54ed6877f1bef979d83b2778c5b39136ea24b14a06a3756655`. The lead owns the atomic D/gateway commit in its integration worktree. No removal or gateway addition is committed by this ledger-only author change.

## Pinned replacement and static three-clause reading

Gateway pin: `5c3a6284492386b27a86034aacde9cc53664e9c5`, remote `origin/backup/1094-red-ta-gw-1-4`. File blob: `cba65561273a3db59ea7c910d9a45d3b85744558`. File SHA-256: `e03a0700a24ef56272452cd18fce64a067065cc17c9f803d5f3bc1b93552b6ca`. The supplied gateway-worktree file and integrated trial tree `a2f5a8f31e5173fb610a2d2478131bbb9a64832b` have identical replacement-file bytes.

| Required clause | Assertions present in the pinned test | Static assessment |
|---|---|---|
| Replan returns a new digest that differs | Same bundle and replace mode; second plan changes only w1 to replace; both digests non-nil and `NotEqual`; w2 remains add; a literal canonical digest vector binds the row action | Required shape present |
| New digest succeeds and applies replace | `new_digest_applies_replace`: HTTP 200; exact write calls w1=replace and w2=add; both target files contain imported data; durable journal is Done, has two items, first action replace | Required shape present |
| Old digest refused as stale before any write | `old_digest_refused_before_any_write`: HTTP 409 with `plan_digest_mismatch`; empty kind write calls; unchanged agent/home/workspace store image; both stub target files retain before bytes | Required shape present |

The helper chain was read: `/workspace/wt/a-1094-red-ta-gw-1/pkg/gateway/packages_b8_harness_test.go::newB8GatewayFixture`, `b8Replan`, `b8Apply` and `b8SessionCall`; `/workspace/wt/a-1094-red-ta-gw-1/pkg/gateway/packages_t5_harness_test.go::packageRouteMux`. Requests go through the production endpoint registrar and middleware chain; only extension-kind planning/writes are fixture inputs. The stale branch observes target-store changes and stub Write calls; this static reading is not a claim about all possible filesystem I/O.

All three requested assertion shapes are present. This is **author trace reconciliation, not an independent CHECK verdict or a dynamic PASS**. No gateway test or mutant was executed by this author in this round.

## Independent metadata and OPEN execution

This ledger has **no dependency on the held removal being applied**: it records a pending mapping and atomic-integration condition, changes no test runner/configuration, and makes no passing or completed-delivery claim. The author worktree's committed base still contains the placeholder; its existing three-line D removal stays unstaged/uncommitted. No integrated head is merged into this worktree.

Under the lead's amended round-6 dispatch, the lead runs `TestBaseStubKindEndToEnd` and the one omnpkg package on the integrated head, one job at a time through the authorized heavy runner, with saved raw commands/exits. **Both new executions are OPEN here**, not run by the author. Fresh independent CHECK/AUDIT, its score and the required digest-action mutant proof are also OPEN. Existing recipes a/b/c remain unchanged and unapplied.

Author evidence and patch handoff: `/workspace/logs/1094/red-build/ta-om-1/report-7.md`; ledger addition patch `/workspace/logs/1094/red-build/ta-om-1/base-done-replan-trace-ledger-7.patch`. Scope clarification: `/workspace/logs/1094/red-build/ta-om-1/round6-lead-clarification-1.md`.

Skills: omnipus-shared-rules, elicify-test-writing; test-integrity-audit author preparation only, no self-audit.

| Claim | Evidence | Certainty |
|---|---|---|
| The replacement has all three specified assertion shapes | Pinned test and helper symbols above read directly; `/workspace/logs/1094/red-build/ta-om-1/preflight-round6-1.log`, exit 0, pinned/live/integrated replacement bytes match | Verified static mapping; execution OPEN |
| Detailed authority is ruling 175 row 10 plus both 11:26Z corrections, under ruling 174 | Ruling text read and preserved in the same preflight log; atomic replacement/no-pointer condition retained in this ledger | Verified authority |
| Metadata can stand alone without retiring the old committed test | This ledger explicitly records the pending atomic condition and OPEN execution/CHECK; no test/configuration or dependency changes | Verified metadata scope; integration OPEN |
| **Self-check** | Re-read the requirement, ruling corrections, replacement and actual route/probe helpers; ran `python3 /workspace/logs/1094/red-build/ta-om-1/preflight-round6-1.py`, exit 0. D is the exact held three-line patch, recipes unchanged, no run/removal/merge/commit performed before this ledger. | Verified author preflight; dynamic and independent CHECK OPEN |
