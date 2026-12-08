# O5 person recovery — expected-value ledger

Lane: OM test author, gpt-6.1-sol. Product author: Opus 5.5. Independent CHECK model: not assigned here / OPEN. Base HEAD: d45a259299a7e260f842692ae352d888faebd65c. Process 2026-12-05.4.

## Oracle independence

The expected lists come from the row's own call order, not from product output: **one mark per part changed by calls made so far**. O5's existing exact event assertion requires item processing first, then removal of r13-agent-two, then removal of r13-agent-one. The original fixture marks are the done and pending before-image hashes. Each agent fixture has one revision part, so each scheduled agent removal adds exactly its revision part's absent mark. Ruling 196 item 1 preserves these two removals. No live footprint, actual event, observed journal or observed error is used to calculate the expected prefixes.

CA ruling 202 answers Q-OM-O5-201: the product's per-call marking is correct; no backend change. The decide pass saves decisions, not marks. U2a/U2f write marks for the current destructive call after its own guard and before its change, in one hold.

## Exact prefixes, both persisted states

Let F be the two original fixture entries: fixture:done and fixture:pending, each at its original before-image hash. F is the starting expected map after item processing, not an additional agent-removal snapshot.

| Prefix / comparison | Exact expected map | Authority |
|---|---|---|
| Before any agent call | F | Existing O5 fixture / U2d/U2f |
| First removal snapshot, r13-agent-two | F plus agent:r13-agent-two/revision -> [omnpkg.UndoEndAbsent] | **199** and **202** |
| Second removal snapshot, r13-agent-one | F plus agent:r13-agent-two/revision absent plus agent:r13-agent-one/revision absent | **201** and **202**; last snapshot equals ruling 201's final list |

Both rolling_back and rollback_incomplete use the same fixed row-derived order. The expected-list block checks exactly two removal snapshots, adds each fixed planned part before that comparison, and keeps full-map equality. It does not accept a subset or derive parts/order from actual observations. All existing require lines, event/order expectations, fixture/hash values, fake callbacks and product code stay unchanged. The only new assertion is exact snapshot cardinality within this block.

## R2 authority and changed expected values

| Entry | Change / authorized scope | Ruling commit |
|---|---|---|
| OM-O5-199 | First planned agent removal contributes agent-two revision absent | Ruling **199**, coordination **6c1d19fe870fb9356e3d9e2653ff669ef03fd84b** |
| OM-O5-201 | Second planned agent removal contributes agent-one revision absent; final map has four entries | Ruling **201**, coordination **d3cc1f48c8d88315a85e67ed19f43e0ac22c8ff0** |
| OM-O5-202 | Replace the same complete-row map at every intermediate snapshot with the cumulative prefix matching calls made so far; full equality and exact two-snapshot coverage retained | Ruling **202**, coordination **940a21785c254edd63a1f115840a23eb26e8bb53** |

Source read: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md::rulings 196, 199, 201, 202; /workspace/omnipus-coordination/export-import-1094/spec-base.md::S8 U2a/U2d/U2f. Test: /workspace/wt/a-1094-red-ta-om-1/pkg/omnpkg/base_stub_recovery_r13_person_test.go::TestR13Recovery_O5PersonDecisionsApprovedAndMarksSurvive.

This ledger is recorded before the round-5 test run. Raw execution outcomes, saved pre-change RED logs, final source binding and independent-check gaps are reported separately at /workspace/logs/1094/red-build/ta-om-1/report-6.md. Previous reports/ledgers are retained. The test-plus-ledger local commit is conditional on the requested checks; no push is authorized. D remains outside that commit. Recipes a/b/c stay for fresh CHECK; no mutation or audit PASS is claimed by this author.

Skills: omnipus-shared-rules, elicify-test-writing; test-integrity-audit author preparation only.

| Claim | Evidence | Certainty |
|---|---|---|
| Per-snapshot prefixes follow the row's calls and explicit R2 authority | Exact ruling-202 commit 940a21785c254edd63a1f115840a23eb26e8bb53 read with git show, exit 0; O5's unchanged exact removal order and original fixture marks read before editing/running | Verified derivation/authorization; execution recorded separately |
| **Self-check** | Read the row, prior held expected-map block, rulings 199/201/202 and U2a/U2f; fixed prefixes preserve full equality and final ruling-201 map without consulting observed output. No run outcome or independent CHECK claim is made in this pre-run ledger. | Verified pre-run artifact; independent CHECK OPEN |
