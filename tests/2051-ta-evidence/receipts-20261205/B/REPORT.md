# B — actual targeted executions and two cold-heading observations

**The combined remote job completed with raw client/job0 on runner-a at12:49:11Z.** The new locked-agent Go test genuinely executed twice, the restored SC-101 native row executed once, and the two commissioned cold-heading observations were1.176s and1.052s. No new >15s heading delay was observed. This is **not a C overlap PASS** or a causal explanation for the earlier pod-local C failures; those remain red/unresolved. Fresh RED and mutation/failability are deferred to independent CHECK.

## Exact scope and source identity

| Scope | Commit / actual receipt |
|---|---|
| B test-only commit | 8c6f21fb94af0b37ebffc62de241a5b539e47087; only `/workspace/scratch/2051-ta-next/pkg/gateway/locked_system_agent_skill_policy_test.go`,102additions |
| B test blob / SHA256 | d7068579647d43bd3a0ea12f9a52423468067599 / b27ac9362d2b84da0211147929987d389e2629e605b424f1f81bf81f100837fd |
| Separate SC-101 restoration | 35e934e791295239c6095ad899e677d1ffe169f0; only one assertion plus its oracle comment, retaining every old check |
| Actual Go/test-source head in this job | 35e934e791295239c6095ad899e677d1ffe169f0,15,676committed file hashes checked before/after; manifest b44c566cf7576171e758e419c1bc6bf15c32d214fe56d6c838cef10d3ccdf8db |
| Actual browser application | Preserved C native binary, HTTP/VCS bac363a91e01b2641fc7f44608b0c90bbe3aed85, SHA2561266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266, unchanged before/after |

The native binary is **not** falsely stamped as the later test-only source head. Exactly the B Go file and the two added SC-101 lines differ from its source commit. All three native executions carry the unchanged fixture's actual HTTP/binary version receipt. Native VCS modified=true was disclosed in the original build receipt. Exact-new-cut CI/UAT is not claimed.

## B Go regression — actual raw results, failability still unproven

Independent oracle: `/workspace/scratch/2051-ta-next/docs/internal/specs/skills-tools-redesign-spec.md::C-21` (no stored per-agent Skill entry/core seeds stop writing it), C-4 (valid skills-only envelope/locked403), FR-026 and US-3 AS6 (Judge/PlanSupervisor read-only settings), FR-021 (editable native skill override persists/readbacks). This does **not** say either agent cannot invoke an allowed skill.

The real seed, REST handler, entity/config persistence and loop roster are tested. Only temp/private state and the existing mock external provider are used. The four subcases are a raw-record reader witness containing an explicit Skill Allow, an editable native control that really stores/returns plan Deny, and each actual fresh locked system role with no stored Skill and exact403 plus byte-identical complete record/config and equal live roster. The attempted Deny is checked not to be a no-op. No production function, helper or policy resolver is mocked or edited.

Actual command, twice serially inside the one heavy job:

```sh
env CGO_ENABLED=0 go test -p 1 -count=1 -tags goolm,stdjson \
  -run '^TestLockedSystemAgents_SkillOverridesReadOnlyAndNoSkillToolPolicy$' \
  -json /workspace/scratch/2051-ta-next/pkg/gateway/
```

| Repetition | Raw exit | Roots | Children | Actual run/pass events | Fail | Skip |
|---|---:|---:|---:|---:|---:|---:|
|1|0|1|4|5/5|0|0|
|2|0|1|4|5/5|0|0|

Actual toolchain: go1.27.4 linux/amd64. Both JSON streams were independently recounted, not trusted from a wrapper's ok. The receipt checker accepts a positive witness and rejects8false-green synthetic receipts; the browser checker rejects3more. **These are receipt-instrument probes, not product mutations.** Author production_mutants=0. No pre-change RED is supplied by these two raw0 runs; independent CHECK owns the seed/guard mutant proofs and the skill's Proof-of-failability checklist.

## Timed cold-heading probes — facts for the dispatcher's ruling

Both are separate diagnostics, not changes to C. Fresh native fixture/home/login and fresh browser context per case;390×844, touch/coarse, actual default root14px. Same inventory/github setup as C; no app pre-navigation/cache warming. External model/MCP edge only is scripted. Both diagnostics executed once with retry0 and actual tab-selection checks.

| Case / requested order | Cold first h1 completed observation | Last successful h1-absent sample | Navigation completed | Pre-h1 exact-title carrier |
|---|---:|---:|---:|---|
| External tools first |1176.084ms|521.806ms|181.360ms|None observed; tag/role/outerHTML are null in the successful pre-h1 sample |
| Skills → Omnipus tools → External tools |1051.758ms|527.283ms|118.811ms|None observed; tag/role/outerHTML are null in the successful pre-h1 sample |

These are **first completed observations**, not the exact insertion instant. Polls were scheduled at500ms; actual timestamps are saved, including execution latency. The first sample in each case records the normal navigation-destroyed about:blank context rather than inventing DOM absence. No claim excludes a short-lived element between samples. First observed h1 is the real visible h1 with implicit heading role; its exact outerHTML, DOM/ARIA snapshot and actual screenshot are saved. The two cold screenshots were inspected. Both later old-order warm opens also completed: Omnipus tools9.017ms, External tools9.125ms, with actual selected tabs.

Data:

- `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/probes/external-first/timing.json`
- `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/probes/external-first/samples.jsonl`
- `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/probes/skills-tools-external/timing.json`
- `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/probes/skills-tools-external/samples.jsonl`

The requested60s diagnostic observation budget is confined to this new instrument. C's accessible-heading selector,15s expectation and240s file timeout are unchanged, as are its test body and shared helper. There was no new C overlap execution. These remote observations do not reproduce the original pod-local heading failure; no order-cause or product-slowness mechanism is established. Earlier C failures are not relabelled flakes or PASS. Cause remains **Unknown** for the dispatcher to rule on.

## A-Q1 / SC-101 and typecheck

The dispatcher ruled at12:03Z to retain the spec-fixed >41, not lower it. `/workspace/scratch/2051-ta-next/docs/internal/specs/uxh-spec1-showstoppers-and-registry.md::SC-101`, line250, is cited next to the retained non-empty check in actual UXH-1. The selected native row executed **once, raw0, skip0, retry0**, retaining its tab-count/full-rendering-equality assertions. Thus the literal >41 assertion was reached without failing on this native version; no exact numeric GET total is logged on the successful assertion, so none is invented from the screenshot. No fresh count-mutant or pre-change RED proof is claimed.

New actual `npm run typecheck` / `tsc -b --noEmit`: raw0,12:45:22Z–12:48:42Z, after checking the historical snapshot roots remain absent. No tsconfig or assertion was changed to hide historical compiler inputs.

## Admission and job integrity

Attempt1 is preserved: raw75 after dispatcher /finish409,10min no-runner wait, then required pod-fallback refusal **before any product phase**. It is neither RED nor GREEN. Attempt2 reused the unchanged source-frozen combined job under the ordinary cap and remote guard; runner-a actually ran it, copied results back and returned0. No cap override, pod execution or separate probe job. All product test processes ran serially. Source/harness/binary checks exit0 before/after; no runner Git command, paid call, shared/live user session, deletion outside the allowed runner dependency cleanup, production edit or push.

Code correct and tested: **new test sources/pins and these narrow executions established; full implementation correctness, RED/failability, C geometry and CI are not established.**

Reachable by a user or agent: **the native Skills & Tools/tab/catalogue paths executed; B's locked-write behaviour is a real-handler/private-store regression, not a hands-on locked-settings UI or native skill-invocation claim.**

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| Exact B cases genuinely execute twice | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/GO_1.log` and GO_2.log with raw0/0; independent event recount in final-self-check.json:5run/5pass/fail0/skip0 each | Verified actual runs; failability unproven/deferred to CHECK |
| Both cold times and carrier observations | The two absolute timing/samples paths above, real DOM/ARIA files, two actual PNGs inspected; exact times1176.084/1051.758ms | Verified sampled observations; continuous absence/insertion time not claimed |
| Actual native identities are distinct from source head | Three actual F24 version attachments; binary hash checks0/0; pod-receipt.json pins source35e934… and nativebac363… separately | Verified setup/source identities, not C PASS |
| Restored SC-101 row and new typecheck execute | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/sc101/execution-census.json`:1pass/raw0; TYPECHECK.log actualtsc-b/raw0 | Verified narrow execution; no count-mutant proof |
| First75 was not tests, second0 was real remote execution | client.log/client.exit75 and absent first summary; client-attempt2.log runner-a/copy-back0; results/summary.log all phases0 and job0 | Verified |
| **Self-check** | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/final-self-check.json`,12:51:26Z, exit0: independent raw-event/report recount,15,676source hashes0/0, harness/binary hashes0/0, actual version receipts, timing/capture/input checks, old C/fixture/helper byte preservation, tracked-clean source head35e934…; preserved prior75 and C red, no mutation or premature failability claim | Verified |
