# B — C-21 seeds and FR-026 locked skill-permission writes

## Independent oracle, before inspecting this commission's implementation

Sources read:

- `/workspace/scratch/2051-ta-next/docs/internal/specs/skills-tools-redesign-spec.md::C-21 / per-agent Skill tool value`: Skill has no per-agent permission of its own; no writer stores a Skill entry; core-agent seeds no longer write it. A complete GET may report Allow, but that is not a stored override.
- Same spec, **Agent Tools tab / FR-026**, **US-3 acceptance scenario 6**, **S-23**, and **C-4 / AgentToolsUpdateRequest**: Judge and Plan Supervisor remain read-only for skills as for tools; locked system-agent writes remain HTTP 403. This does NOT mean that the agents cannot invoke any allowed skill.
- Same spec, **C-4** and **FR-021**: a skills-only agent-tools request carries the current revision, `override_names: []`, and `skills.policies`; an ordinary editable native agent can store the named per-skill override. Omitted skills preserve overrides; an empty policies object clears them.

## Observable behaviour

A freshly seeded Judge and Plan Supervisor contain no stored builtin `Skill` policy; a real skills-only update for either locked agent is refused with 403 and changes neither its stored skill overrides nor its other settings. The same well-formed update succeeds for an ordinary editable native agent, establishing that the negative cases did not merely use an invalid request or inert writer.

## Unit boundary and implementation discovery

Go `testing` in the gateway package, following the checked-out gateway test harness. Real seed function, real REST agent-tools handler and the actual entity/config persistence paths used by that harness. No replacement of lock logic, policy resolvers, request validator or seed implementation. Temp home/store only; no model, paid provider, shared gateway, real user home or browser session.

Before the first assertion is written, inspect the existing agent-tools/seed test helpers and their real production entry points to select the smallest honest fixture. If the required entry point does not exist, leave a loud `t.Fatal("BLOCKED: ... — required by C-21 / FR-026")` rather than skip or invent a mock.

## Case table

| Case | Input | Exact expected outcome | Oracle |
|---|---|---|---|
| Fresh seeds (both named agents) | Real fresh core-agent seed, no legacy persisted override | Named role exists; builtin policies have **no Skill member**, even Allow | C-21 core-agent seed clause |
| Locked Judge | Current revision, skills-only request with one valid installed-skill Deny override | HTTP 403; stored agent record/settings unchanged | C-4; FR-026; US-3 AS6 |
| Locked Plan Supervisor | Same valid request shape for this role | HTTP 403; stored agent record/settings unchanged | C-4; FR-026; US-3 AS6 |
| Editable native control | Same installed-skill Deny update on an editable native agent | HTTP 200; exactly that skill override is persisted and readable | C-4; FR-021 |

Use a spec-named installed skill (plan if the existing real fixture supports it). The existing request helper obtains the current revision from the real entity store's `ReadState`, not an arbitrary constant or a claimed HTTP read. Verify that the locked fixture's current plan override is not already Deny, so the attempted request is not a no-op; this is an instrument prerequisite, not a new product seed-policy requirement. Require the exact 403 code; no any-error assertion. The spec leaves the locked-role message unchanged rather than specifying literal new prose, so do not learn a new oracle by running the handler. An error-body shape/type assertion may come from the already published contract, but the spec-derived 403 is the behavioural decision.

The two negative role cases are 2/4 logical cases (50%). No numeric boundary is introduced: revision is a resource concurrency token, not a bounded number chosen by this commission. Do not expand into unrelated stale-token/unknown-skill/role-lock suites.

## Failability and ownership

- Designated independent-CHECK mutant: restore stored `Skill: allow` in the Judge/Plan Supervisor seeds. The literal absence assertions must kill it.
- Other critical independent-CHECK probe: bypass the locked-role guard; either role's 403/no-write assertions must kill it. The editable positive control proves that the write path can make a change.
- This author never applies a production mutant, does not independently CHECK its own suite, and does not claim pre-change RED from two green runs. Per the dispatch correction, saved failing-mutant proof and the skill's Proof-of-failability checklist are **deferred to independent CHECK**. RED-before-GREEN is not marked satisfied.
- No production edits or test weakening. One new test file and one test-only commit. Daniel as both author and committer, no trailers, no push.

## Execution plan

Wait until C's exact-HEAD native job has ended before changing tracked source or HEAD. Then author the one new top-level named test (role subcases if helpful), commit only that test file, record the exact commit/test blob/source hashes on the pod, and submit one plain `heavy-capped` remote job. The runner has no `.git`: check recorded file hashes only there. Required `CGO_ENABLED=0`, tags `goolm,stdjson`, `-p 1`, and anchored exact new top-level name; run twice serially with `-count=1 -json`, record raw exit and a census of all started/passed/failed/skipped names. Refuse pod fallback; retain the allowed runner-only dependency-cleanup last line. No full Go suite, no parallel test process.

## Same-job additions commissioned at 11:55Z and 12:03Z

The dispatcher requested two **diagnostic**, not C-product-PASS, cold-heading probes in this same job: fresh native fixture/private browser context at390×844 with touch, External first; then another fresh fixture/context with the old Skills → Omnipus tools → External order. For every navigation log the actual sample timestamp every requested500ms until the exact h1 exists or60s passes; record elapsed time and the first visible exact-title-text carrier before h1 (tag, role and outerHTML), or explicitly none observed. Record browser/navigation timings separately; take DOM/ARIA/screenshot evidence and use the unchanged tab locators. Do not edit C, its openPage selector or either timeout. A completed diagnostic is not an overlap result; the dispatcher rules on >15s cold heading observations.

These probes intentionally run the preserved real C native binary at bac363a91e01b2641fc7f44608b0c90bbe3aed85, SHA2561266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266, whose true HTTP receipt remains checked by the unchanged fixture. It is not relabelled as the later test-only source head. B's Go test commit is8c6f21fb94af0b37ebffc62de241a5b539e47087; the separate SC-101 assertion commit is35e934e791295239c6095ad899e677d1ffe169f0. Only those two test files differ from the C binary's committed source. The remote Go test uses the latter exact source manifest, twice serially.

A-Q1 was ruled at12:03Z: restore SC-101 >41 as a separate test-only commit after B and execute the existing named UXH-1 once in this same still-unsubmitted job. Its old non-empty/count/equality checks stay; see `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/A-SC101-RESTORE-PLAN.md`. Run `npm run typecheck` after install on the new source; then the two probes and UXH-1 as separate selected test-file processes, all serial. No full suite, extra job, mutant or native-binary rebuild claim.

## Known gaps

This one backend test does not render the read-only Tools tab, perform a native skill invocation, prove every C-21 writer, supply independent mutation evidence, run full CI or replace hands-on UAT. Those claims must not be inferred from its targeted green receipt. Existing UI tests remain separate.

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| Expected seed and locked-write values are independent | Spec path above::C-21, C-4, FR-026, US-3 AS6 read before implementation discovery | Verified source readings; execution pending |
| Intended test boundary/cases are fixed | This plan's case table and known gaps | Planned, not a result |
| Self-check | Reconciled C-21 stored absence versus complete-GET Allow and FR-026 read-only versus skill invocation; no observed implementation output supplied an expected value | Verified derivation; RED/mutation proof deferred to CHECK |
