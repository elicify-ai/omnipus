# #2051 follow-up — evidence map and replay boundaries

This pack is test-author evidence, **not an independent CHECK verdict or release acceptance**. The preserved failed runs are intentional evidence; do not turn a failed row into PASS because its typecheck or evidence-completeness checker exits0.

## Source commits / identities

| Scope | Commit / observed identity | Meaning |
|---|---|---|
| New C overlap test | bac363a91e01b2641fc7f44608b0c90bbe3aed85 | One added case; every old byte and shared hit-target helper preserved. |
| Actual rebuilt native application used by C and diagnostics | HTTP/VCS bac363a91e01b2641fc7f44608b0c90bbe3aed85; executable SHA2561266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266 | Genuine Go VCS revision, not a linker stamp; vcs.modified=true disclosed. |
| B locked-system-agent regression | 8c6f21fb94af0b37ebffc62de241a5b539e47087 | One new Go test file. |
| SC-101 restoration after B | 35e934e791295239c6095ad899e677d1ffe169f0 | One extra >41 assertion and oracle comment only; no prior check replaced. This source head is pinned for the combined B remote job. |

Only those two test files differ between the native application's source commit and the combined B source head. The old native binary is not relabelled as a newer test-only commit. Exact-cut CI/UAT remains a later, separate claim.

## Artifact map

| Question | Artifact |
|---|---|
| Every retired Go name and deleted path? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/RETIRED-TESTS-2051.md` and `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/dispositions.json` |
| Which apparent losses are accepted, retained or restored? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/A-LOSS-ADJUDICATION.md` |
| Did the static historical inventory really cover the whole requested range? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/check-dispositions.py` and its saved raw0 log, exact102/29 rows,108 snapshot hashes and63 named successors |
| What actually failed in C? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/REPORT.md`, two raw browser failures and actual screenshots: both fail in unchanged openPage before geometry |
| Is the old typecheck0 being misused? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck/results/summary.log`: a NEW post-relocation actual tsc-b run passed; old C TYPECHECK0 explicitly does not count |
| What did the approved root-heading diagnostic show? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/REPORT.md`: preserved original failure, later h1/ARIA at default/12/14/restored; precise cause Unknown |
| Where is the new combined B job? | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/`: source pins, exact commands, raw logs/exits/censuses, two timed observations and the separate selected UXH-1 run |

## Do not replay old collection/build scripts casually

The historical source snapshots are **not inert inside the TypeScript compiler tree**. All108 were moved without deletion to `/workspace/scratch/2051-ta-retirement-evidence-20261205`; their exact historical Git-object hashes remain in the manifests. They must stay outside the tree. The archived construction scripts describe how the original inventory was built; rerunning the old collector would recreate compiler-visible historical sources. Use the independent read-only checker, the cited Git objects and relocated snapshots instead. Never add a tsconfig exclusion or weaken an assertion to hide that problem.

The executable itself, dependency folders, temporary app homes, credentials, cookies and key material are deliberately **not** committed as evidence. A native replay requires an authorized exact-version build and private fixture state; a setup script alone is never a product PASS. Historical giant raw diff/name dumps are left local; the exact base/head Git objects and checked inventory are enough to reconstruct them.

No author production mutant, paid call, independent self-CHECK, full suite, live/shared user session or author push is claimed. Independent CHECK owns mutation/failability; C still needs its actual overlap assertions reached.

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| Historical source inventory complete | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/disposition-self-check-after-1203-ruling.log`: raw0,102Go names/29paths/108hashes/63successors | Verified static inventory |
| C is not an overlap PASS | `/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C/results/summary.log`: browser1/1; both exact heading preconditions fail, no geometry attachments | Verified failure |
| Source identities remain distinct and B actually executed | C native HTTP/VCS receipts; B pod-receipt.json pins35e934… and separatelybac363… binary; B/final-self-check.json at12:51:26Z verifies Go0/0, two diagnostic passes, one UXH-1/raw0 and typecheck0 | Verified identity/narrow execution records; failability deferred to CHECK |
| **Self-check** | Reconciled source versus native identities, original failures versus setup/static0, relocated historical snapshots versus compiler inputs, static mappings versus actual execution, and author work versus independent CHECK. B's actual raw0 narrow executions are now recorded without inventing RED/mutation evidence; C's earlier raw1/1 is not relabelled | Verified map and actual B receipts; C remote follow-up not yet executed |
