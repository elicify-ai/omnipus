# C heading diagnostic — precise cause Unknown; no root-size exclusion established

**The unchanged openPage assertion failed again, and that failure was preserved (raw exit1).** The requested snapshots do **not** show a persistent missing accessible heading at root12 or root14: both later captures contain the actual visible h1 and the exact accessible heading. A first default-root DOM read saw no heading, but the subsequent ARIA snapshot at the same default size already contained it, before any root change. Delayed first rendering is **Inferred**; the exact product/load mechanism remains **Unknown**. No selector, assertion, timeout or product code was changed.

## One approved diagnostic, after the new clean typecheck

- Exact served native commit: `bac363a91e01b2641fc7f44608b0c90bbe3aed85`.
- Same previously rebuilt binary SHA256: `1266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266`, unchanged before/after.
- New post-relocation `npm run typecheck` / `tsc -b --noEmit`: raw0, 11:35:46Z–11:38:38Z, runner-b, client/job0, all15,675 source hashes match. Diagnostic began11:44:05Z, after that completion.
- Exactly one collected/executed diagnostic; retry0, skip0, original openPage failure rethrown, diagnostic raw1, client/job1. Its receipt/capture completeness check exits0, **not** a product PASS.
- Test timeout240000 matches the actual file-level override in `/workspace/scratch/2051-ta-next/tests/e2e/skills-tools.spec.ts`; expectation timeout15000 unchanged. The earlier preparation-plan claim of a90-second effective C test timeout was corrected visibly in that plan.
- `/workspace/scratch/2051-ta-next/tests/e2e/fixtures/skills-tools-native.ts::openPage` was imported unchanged and called normally, with C's same inventory, native github service and private authenticated390×844 mobile/touch context. Captures followed the actual failure; they did not substitute for it.

## Actual ordered observations

All captures use390×844, coarse pointer, maxTouchPoints1, actual route `http://localhost:33691/#/skills`. The local port belongs only to the fixture.

| Capture order | Computed root | h1 / explicit-heading DOM count | Exact accessible role count | Later body ARIA snapshot |
|---|---:|---:|---:|---|
| Default before changing style | 14px | 0 | 0 (including-hidden also0) | Contains `heading "Skills & Tools" [level=1]` |
| Explicit root12 | 12px | 1 | 1 | Contains the exact heading |
| Explicit root14 | 14px | 1 | 1 | Contains the exact heading |
| Original style restored | 14px | 1 | 1 | Contains the exact heading |

**The DOM/role/ARIA reads are sequential, not atomic.** The default-root row must not be misreported as contradictory simultaneous browser state or as proof that changing root size repaired the heading: the ARIA snapshot already sees it before that change. Every later outerHTML is the actual `h1` with text `Skills & Tools`; the recorded ancestors are visible, not hidden/inert/aria-hidden. Actual screenshots at default/12/14/restored were inspected and show the page, not a login screen.

Current root12/root14 heading accessibility is therefore observed. It does **not** prove timely first render, complete the failed openPage call, or reach any overlap/hit-owner assertion. No root-specific accessibility product defect is proven by this diagnostic; the three repeated first-entry precondition failures remain real failures requiring diagnosis, not a flake or accepted pass.

## Comparison with b7afa5e9e, not a new baseline run

The two saved earlier b7afa5e9e169140a7dc23849ed3e9d47ed187fc2 runs genuinely had raw0, one pass each, no retry and exact native HTTP identity. No old binary was run again.

| Input | Old passing S-68 re-aim | New C / diagnostic |
|---|---|---|
| Viewport/input |390×844, hasTouch/isMobile, coarse-pointer checks |Same390×844 touch phone |
| Route |Existing openPage on `/#/skills` |Same route/helper |
| Requested tab order |Skills, Omnipus tools, External tools |External tools first (page initially renders Skills before its helper's tab click) |
| Root before first openPage |Not numerically recorded; source did not set it |Default observed14px; later12/14/restored14 |
| Native source |b7afa5e9e169140a7dc23849ed3e9d47ed187fc2 |bac363a91e01b2641fc7f44608b0c90bbe3aed85 |

The fixture, page component, PageHeader and route have identical Git blobs between those commits, independently compared in final-self-check.json. `/workspace/scratch/2051-ta-next/src/components/skills/SkillsToolsPage.tsx::SkillsToolsPage` unconditionally supplies the title; `/workspace/scratch/2051-ta-next/src/components/ui/page-header.tsx::PageHeader` renders h1. The full commits are **not otherwise identical**: product/dependency/build changes elsewhere exist. No network/render timeline was captured that attributes the delay to one of them. A workload, lazy-loading or dependency explanation is not promoted to Verified.

Cause: **Unknown** after checking exact native identity, repeated same precondition, viewport, route, default/12/14/restored computed roots, actual h1 DOM/ancestor attributes, ordered accessibility snapshots, genuine screenshots, old two-pass receipts and source equality at the fixture/page/header/route boundaries.

## Boundaries

Original C browser exits remain1/1; zero geometry attachments and no overlap GREEN or correct-reason overlap RED proof. Author product_mutants=0. Independent CHECK owns spacing-mutation/failability evidence. No production edit, new ordinary C rerun, paid call, second login, shared/live user session, deletion, push, full CI or UAT.

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| Approved diagnostic preserves real precondition failure | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/results/summary.log`: DIAGNOSTIC_exit1, census0, job1; execution-census.json: executed1/retry0 and actual original openPage error | Verified |
| Heading eventually exists and is accessible at both supported roots | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/results/root-12.dom.json`, root-14.dom.json and corresponding aria.yml files: actual roots12/14, h1/role counts1, exact heading in ARIA; actual PNGs inspected | Verified observations |
| Initial default observation differs over time, not proven root repair | Same evidence directory::default-root.dom.json has count0 at14px; subsequent default-root.aria.yml contains heading before any root change; heading.spec.mjs::capture records sequential reads | Verified sequence; delayed rendering Inferred; precise cause Unknown |
| Comparison with old passing version is bounded and first-hand | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/reaim/results/S68_1/census.json` and S68_2 census read; final-self-check.json records identical fixture/page/header/route blobs, same viewport/route and different requested-tab sequence | Verified records/source comparison; old numeric default root Unknown |
| Clean typecheck and exact binary/source identity are separate from product failure | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck/results/TYPECHECK.log`: raw0 after move; diagnostic version attachment/summary and source checks0/0, binary checks0/0 | Verified setup/static checks, not product PASS |
| **Self-check** | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/final-self-check.json`,11:51:17Z, exit0: verified one actual failed run, all four ordered DOM/ARIA/PNG artifacts and hashes, computed roots/input/route, no hidden/inert ancestors at later roots, source/binary identity, old two-pass receipts and identical boundary blobs; retained Unknown cause and no geometry result | Verified |
