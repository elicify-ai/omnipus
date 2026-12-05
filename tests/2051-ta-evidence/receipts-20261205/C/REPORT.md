# C — S-68 overlap test and actual failed native receipts

**C is blocked: both commissioned serial runs fail at the existing accessible-page-heading precondition, before any new overlap or physical hit-owner assertion executes.** This is a repeated failure, not a flake and not a green product result. The exact-HEAD native job ended with raw client/job exit **1** at 11:30:30Z on 5 Dec 2026.

## Committed scope

- Local test-only commit `bac363a91e01b2641fc7f44608b0c90bbe3aed85`, parent `003f12f0c49dcc910b50abf2369b2c2b8842f5da`.
- `/workspace/scratch/2051-ta-next/tests/e2e/skills-tools.spec.ts::S-68 overlap: service-header tap regions stay separate and the switch owns its 44x44 square at roots 12 and 14` is the only tracked change: **107 additions, zero deletions**.
- Removing exactly that added block reproduces the complete parent file byte-for-byte; the old S-68 and every other old test remain unchanged.
- The imported `/workspace/scratch/2051-ta-next/tests/e2e/helpers/fr070-touch-targets.ts::measureFr070TouchTargets` is unchanged: blob `814348186af5ab2ea3658a4fb5c4b0255964fefa`, SHA256 `33b95474c96a3a92ae2240ba0b7e23fcc3bb0b1e84fafbdb7986052120b70fec`.
- Daniel is both author and committer, parsed trailers empty. No push, production edit or production mutant by this author.

Oracle: `/workspace/omnipus-coordination/decisions/2026-12-04-ca-2051-s03-s68-readings.md::Addendum 17:31Z: S-68 overlap` and `/workspace/scratch/2051-ta-next/docs/internal/specs/skills-tools-redesign-spec.md::FR-051`. The added test preserves the 44×44 expanded-hit-region measurement, requires six actual service-header controls, checks pairwise nonintersection at roots 12/14, and uses real `document.elementFromPoint` ownership with centre/background controls and a finite interior/near-edge grid. Those are source assertions, **not executed product evidence in this run**.

## What actually ran

One genuine native rebuild in the authorized pod-local heavy slot (Git VCS metadata required), followed by two serial exact-one Playwright invocations. Each performed a positive collection control first and used the same private fixture-owned native gateway/authentication design; external model/MCP edges were scripted loopback services, not paid calls.

```text
node node_modules/@playwright/test/cli.js test tests/e2e/skills-tools.spec.ts \
  --config=tests/2051-ta-evidence/receipts-20261205/C/playwright.config.mjs \
  --grep 'S-68 overlap:' --workers=1 --retries=0
```

| Run | Raw exit | Collected | Executed | Passed | Failed | Skipped | Retry | Geometry attachments |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| S68_1 | 1 | 1 | 1 | 0 | 1 | 0 | 0 | 0 |
| S68_2 | 1 | 1 | 1 | 0 | 1 | 0 | 0 | 0 |

Both fail in `/workspace/scratch/2051-ta-next/tests/e2e/fixtures/skills-tools-native.ts::openPage`:

```text
BLOCKED: native page required by F24 External tools flows
getByRole('heading', { name: 'Skills & Tools', exact: true })
Expected: visible
Timeout: 15000ms
Error: element(s) not found
```

Both actual failure screenshots were inspected. They show the Skills & Tools title and the Skills tab on a 390×844 page, not a login page or blank SPA. Visible text does **not** establish its accessible role at the time of the failed assertion. `/workspace/scratch/2051-ta-next/src/components/skills/SkillsToolsPage.tsx::SkillsToolsPage` supplies that title to `/workspace/scratch/2051-ta-next/src/components/ui/page-header.tsx::PageHeader`, which renders an `h1`. The precise runtime reason the heading locator misses it is **Unknown**. No shared fixture, selector, timeout or product code has been changed to bypass this failure.

Recommended dispatcher follow-up: a narrowly scoped accessibility/DOM diagnostic of this precondition on the same rebuilt native version, retaining the current assertion and timeout. This report does not authorize or claim that extra run.

## Version, build and preservation

- SPA build, embed copy, Go native build and binary/VCS receipt phases: actual raw exit 0.
- Actual HTTP `build_sha` in both runs: `bac363a91e01b2641fc7f44608b0c90bbe3aed85`.
- Actual binary SHA256 before/after: `1266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266`.
- Native Go build info: `vcs.revision=bac363a91e01b2641fc7f44608b0c90bbe3aed85`, `vcs.modified=true`. The source tree includes untracked diagnostics/evidence; this is disclosed, not represented as a clean native build. All **15,675 committed source file hashes** match the pod-pinned manifest before and after the entire job.
- Existing dependencies preserved by approved `mv`, no deletion, at `/workspace/scratch/2051-ta-next-node_modules-saved-20261205`.
- No overlap-specific RED proof: the failures precede that behaviour. Spacing mutation, independent GREEN verification and the skill's Proof-of-failability remain **deferred to CHECK**; product_mutants=0.
- Full CI, UAT, all three original S-68 tab assertions, root12/root14 geometry, and continuous-square coverage are not established by this receipt.

## Clean typecheck correction

**Correction: the earlier typecheck exit 0 does not count as C's clean gate.** Historical TypeScript snapshots had been under the compiler's included `/workspace/scratch/2051-ta-next/tests/` tree. On the dispatcher's approval, all 108 historical snapshots were moved, without deletion, to `/workspace/scratch/2051-ta-retirement-evidence-20261205`; manifests were updated and hashes checked again. No TypeScript config or assertion was changed.

The required new typecheck was submitted **after** the move in `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck/`, using the normal capped remote wrapper with no cap override. It completed on runner-b: `npm run typecheck` / `tsc -b --noEmit` started at **11:35:46Z**, raw exit **0**, source checks0/0 (15,675 files, no mismatches), job/client0, finished11:38:41Z. This is the clean post-move receipt; it cannot turn these two failed browser runs green. The dispatcher subsequently approved one diagnostic capturing actual heading DOM/ARIA evidence, separately under `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/`; no diagnostic result is claimed here.

Code correct and tested: **test-only diff verified; the overlap behaviour is unverified and the browser gate is red.**

Reachable by a user or agent: **native API version identity established and page visible in screenshots; the accessible-heading precondition and External tools overlap path did not complete.**

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| Only the new case was added; old cases and shared scanner unchanged | `bac363a91e01b2641fc7f44608b0c90bbe3aed85`; `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/failure-self-check.json`: +107/−0, removal of new block restores parent bytes, helper blob/hash equal | Verified |
| Two failures at the same precondition, not empty collection or retry | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/S68_1/census.json` and `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/S68_2/census.json`: raw 1/1, one execution each, same openPage error, zero skip/retry, zero geometry attachments | Verified |
| Actual screenshots show the page/title but do not explain accessibility failure | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/S68_1/browser/skills-tools-S-68-overlap--092a8-4-square-at-roots-12-and-14/test-failed-1.png` and corresponding `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/S68_2/browser/skills-tools-S-68-overlap--092a8-4-square-at-roots-12-and-14/test-failed-1.png`, inspected | Verified images; runtime cause Unknown |
| Genuine exact-commit native identity and unchanged binary | Both census files::version_receipts; `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/GO_BUILD_INFO.log`: actual revision bac363a91e…, modified=true; BINARY_AFTER exit 0 | Verified setup identity, not product PASS |
| Committed source content unchanged | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/before/files.json` and `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/after/files.json`: phases exit 0, checked=15675, mismatches=[] | Verified |
| New post-move typecheck completed, separate from the failed browser runs | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck/results/TYPECHECK.log` and summary.log: `tsc -b --noEmit`, started11:35:46Z after move, raw0; source phases0/0, client/job0 | Verified typecheck receipt, not product PASS |
| **Self-check** | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/failure-self-check.json`, 11:33:35Z, exit 0: exact diff/old bytes/helper/identity/trailers/clean tracked tree, both actual JSON reports/raw exits, absence of root attachments, screenshots, HTTP SHA, binary digest and source manifests rechecked; no rerun, no mutation, no premature green | Verified |
