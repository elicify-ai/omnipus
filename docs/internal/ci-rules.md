# CI eligibility and the issue-tracked failure quarantine

Last reviewed: 2027-01-02 — small run for drafts

Process version: 2026-10-29.1

This implements rules 4 and 7 of the founder-approved process rollout. The chief
clarified that a standalone feature need not have an `integration/` branch name.
The required **CI** check is the landing verdict; raw leaf checks stay red when
they fail. A green CI aggregate does not turn a failed test into a passed test.

## When the full workflows run

The PR, build, Cross-Platform, CodeQL and Shellcheck workflows select pull requests
by their **base** (destination), never by source-branch naming.
Both draft and ready pull requests into `release/v0.1.1` or `main` start them.
How much then runs depends on the draft status: see "Small run for drafts" below.
The existing path/language filters still apply.

| Event | Source / branch | Base | Eligible? |
|---|---|---|---|
| Pull request opened/updated/reopened | `integration/l1-bundle3` | `release/v0.1.1` | Yes, draft or ready |
| Pull request opened/updated/reopened | `feature/1266-chat-history-paging` | `release/v0.1.1` or `main` | Yes, draft or ready |
| Pull request opened/updated/reopened | Any work branch | `integration/l1-bundle3` | No |
| Pull request opened/updated | `landing/t6` (a train's landing branch, or a standalone feature's such as `landing/effort`) | `release/v0.1.1` | Yes, draft or ready (this is the cut; it needs the full run) |
| Pull request | any branch | `landing/*` | No; direct pushes are the rule, no PR into a landing branch |
| Push | `main` or `release/v0.1.1` | — | Yes |
| Push | `landing/*` (trunk-based landing branches) | — | No (by design: no full CI until the cut) |
| Push | `integration/*`, `feature/*`, `work/*`, another release branch | — | No |
| Manual full-workflow dispatch | Any branch | — | Removed from the four workflows that had it |
| Weekly scheduled CodeQL scan | Default `main` | — | Retained |

One small workflow outside that table runs on a merge: `close-linked-issues.yml`
(see "Closing linked issues" below).

PR events include `opened`, `synchronize`, `reopened`, `ready_for_review`, and
`converted_to_draft`. Unrestricted manual
full-workflow dispatch was removed from PR, build, Cross-Platform and Shellcheck;
PR's now-dead `llm_e2e` input was removed with it. Release/main pushes retain the
full shard plan, with the paid LLM shards, and are the only runs with browser tests
(see "Small run for drafts"). Unrelated scheduled/manual workflows are unchanged.

Trunk-based landing (founder, 2026-10-29): teams push directly to the train's
`landing/<train>` branch, and those pushes start no full CI. Before each push the
author runs only the own-tests rule (root `CLAUDE.md`, "Landing trains"): the code
builds, the linter is clean on the touched packages, and the change's targeted
tests pass, locally or on Fly with founder permission; nobody runs a whole suite.
`scripts/affected-tests.sh` finds and runs those targeted tests (`-h` explains it):
Go tests that name what changed in their package, and screen tests that changed or
import a changed file directly. Tests further away only run in the full run. It names
the changes that have no test in this run. Exit 2 means no result (run it again), and
exit 3 means nothing was tested or a screen test was skipped; neither is a pass.
A local typecheck and compile must pass before a Fly window; use the required slot
runner for heavy local commands (on a pod, `/usr/local/bin/heavy`). The cut, when
the team leads say the train is ready, is the chief's draft PR from the landing
branch to `release/v0.1.1`: it starts the single full CI run, on exactly the cut
commit, and regressions are found there. That run starts when the PR is marked
ready, not while it is a draft. The browser tests, with and without a paid model,
run after merging, with the push to the release branch.

## Small run for drafts

Founder, 2027-01-02: use GitHub's machines better. A draft gets a small run, the
full run comes before landing.

| Event | Run | Name of the check |
|---|---|---|
| Push to `main` or `release/v0.1.1` | Full | `CI` |
| Ready pull request | Full, without the browser tests | `CI` |
| Draft, with or without the label `run-e2e` | Small | `CI small run, not enough for landing` |

- **A landing needs the full run on the final commit.** A commit that had only a
  small run has no check called `CI`. GitHub counts a skipped check as passed, so
  the small run has another name instead of a skipped `CI`.
- **Start the full run:** mark the pull request as ready. Running an old run again
  keeps its size, because GitHub reuses the old event.
- **Nobody sets `run-e2e` on a pull request.** It has no effect: no pull request runs
  an E2E shard. The paid LLM tests run after merging, with the push to the release
  branch.
- **Left out of a small run:** all Go tests (with and without race, and the chat
  history tests), Vitest, all E2E shards, the real-Chrome tests, the design system
  browser, appearance and enforcement checks, the 100k-prefix measurement, the
  hermetic build, the real office programs, the performance smoke test, and every
  job of the build and Cross-Platform workflows. So a small run makes no candidate
  binaries.
- **Still in it:** types, linters, contracts, guards, the design system lock
  audit, the security checks and the CGO gate. CodeQL and Shellcheck do not change.
- **A new push to a pull request stops the older run of the same kind only.**
  Marking a draft as ready lets its small run finish. Turning a ready pull request
  back into a draft lets its full run finish too.

The job `changes` in `.github/workflows/pr.yml` decides this once (output `full`);
in doubt everything runs. The job behind `CI` fails if a full run was due but the
big jobs were left out, or if one big job was due and did not run. It then writes no
table of the gates, because that table counts a skipped job as passed.

## Browser tests run after merging

Founder, 2027-01-02, 10:49Z: the browser tests without a paid model (the E2E shards
and the real-Chrome jobs) also run only after merging. One line in the job `changes`
decides this: `BROWSER_TESTS_BEFORE_LANDING: 'false'` (output `browser`).

- **On a pull request, draft or ready, they are left out.** A ready one gets a green
  `CI` without them, so a green `CI` there says nothing about the browser tests.
- **On a push to `main` or `release/v0.1.1` they run.** A red one turns `CI` red
  there, and so does one that was left out.
- **A new landing does not stop the release run before it.** The running one
  finishes and the next one waits. If a third landing arrives meanwhile, GitHub keeps
  only the newest waiting run, so one run can cover several landings. The commit
  whose waiting run was dropped has no result of its own.
- **If the release turns red in a browser test,** all pieces since the last green
  release run count. The team of the newest piece starts looking the same day and
  brings in the others if it points to their files.
- **Who changes the browser itself runs its browser tests by name before landing**
  and keeps the log. "The browser itself" is `pkg/tools/browser`, the browser parts
  of `pkg/gateway` and `pkg/agent`, and the screens of the live browser.
  - Go: `OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0 go test -v -tags goolm,stdjson,s1seams
    -count=1 -p 1 -run '^TestName$' ./pkg/tools/browser`. Look for `--- PASS` with
    that name: `go test` also ends with 0 when the test skipped or no name matched.
  - Screens: `npx playwright test <file>.spec.ts` (setup: `tests/e2e/README.md`).
- **Only six jobs may be left out this way:** `e2e-plan`, `history-e2e-fixtures`,
  `playwright`, `browser-e2e-parts`, `browser-e2e` and `browser-e2e-outside`. `CI`
  counts most skipped jobs as passed, so no other job may be skipped by the output
  `browser` or by needing one of the six. `Tests` and `CI` need them, but always run.
- **The ordinary Go jobs are unchanged.** Some of their tests start a Chrome too,
  and those still run on a ready pull request.

## Closing linked issues

GitHub closes `Closes #N` issues only on a merge into `main`. For a merge into a
`release/**` branch, `.github/workflows/close-linked-issues.yml` comments on them
with the pull request number and closes them. This section is the exact rule.

**Only the top of the description counts.** Put the references on the first
lines, then an empty line, then the text:

```text
Closes #12, closes #13
Part of #7

What this change does ...
```

- A line holds only closing references (`Closes #1`, or `Closes #1, closes #2`),
  or only `Refs #1` or `Part of #1, #2`, which never close. Every GitHub keyword
  works (`close`, `closes`, `closed`, `fix`, `fixes`, `fixed`, `resolve`,
  `resolves`, `resolved`), in upper or lower case. One full stop may end the line.
- No colon, no remark, no list mark, no spaces in front. Empty lines are fine.
- The first other line ends the reading. If it follows a reference without an
  empty line between them, nothing closes at all, because it may continue the
  sentence.

Three wrong examples. Each closes nothing:

```text
What this change does ...

Closes #12
```

```text
This change closes #12 for good.
```

```text
Closes #12
only after #13 has landed.
```

If a closing keyword with a number did not count, the run shows a warning with
the numbers.

- **More than 50 issues:** none is closed and the job fails.
- **Already closed, missing, moved, or a pull request:** left alone, without a
  comment.
- **A comment or a close fails:** the job fails, and the other issues are still
  handled. The comment comes first, so it can stay on an open issue.
- **Known limits:** if you rerun the job by hand, it closes an issue again that
  somebody reopened after the merge, and it may repeat the comment after a failed
  close.
- **Forks:** skipped, because their token is read-only. Close those issues by hand.

The test, `scripts/close-linked-issues.test.py`, runs in the Shellcheck workflow.

## Default CI model

E2E shards use `tests/e2e/e2e-model.json`: primary MiniMax
`MiniMax-M3.1-Flash-Preview`, fallback `deepseek/deepseek-v4.1-flash` on
OpenRouter; the secrets are listed in `.github/SECRETS.md`. This is separate from
the UAT provider rule in root `CLAUDE.md`, which governs the model the app under
test uses in a hands-on run.

## One list, no skipped tests

The single aggregate-exception list is
`.github/ci-quarantine.json`.
Each record carries its test/infrastructure ID, exact check scope, open issue
number, added date and reason. The list may shrink without approval. Adding an
entry or broadening an existing entry requires the founder's explicit approval;
an open issue alone does not authorize an addition.

The approved initial list has exactly three records:

| Record | Exact check / scope | Issue | Observed integration evidence |
|---|---|---|---|
| `Conformance_t0_ChatGoalE2E` | `E2E — llm-conformance-chat`, that test only, default project | #1431 | Run 39832315507 |
| `Conformance_t1_StandaloneTaskE2E` | `E2E — llm-conformance-exec`, that test only, default project | #1431 | Run 39832315507 |
| `design-system-browser-install` | `Design system contracts and browser evidence` / `Run npx playwright install --with-deps chromium firefox webkit`; `Design system browser checks — webkit` / `Run npx playwright install --with-deps webkit` | #1426 | Run 39779260869, attempts 1 and 2 |

Issue #1427 is a Playwright upgrade task, not a separate browser-download check in
these runs, so it is not seeded. Other E2E flakes and design-system artifact
network failures are not covered by these entries.

The existing test commands, strict skipped/flaky checks, matrices and dependencies
are unchanged. Every selected test still runs; raw failures remain visible and
blocking at the leaf-job level. Every E2E shard uploads its raw JSON report using
a run-attempt-specific artifact name. Only the final CI aggregate interprets
quarantine evidence. It never retries a failure or changes a test assertion.

## How the aggregate decides

`scripts/ci-quarantine.py::aggregate`
uses the direct dependency results, current-run job metadata and exact evidence.
It first validates **every** list entry through the live GitHub issue API, even
when all jobs passed. A closed issue, missing issue, pull request masquerading as
an issue, malformed record or API error fails CI. Remove a resolved entry as part
of its fix; closing its issue while leaving the entry blocks the next aggregate.

| Failure | Required evidence / result |
|---|---|
| Listed conformance failure | Exact check, report file, stable test ID and project match; executed failing attempts; valid and consistent JSON statistics. Both final failures and failed-then-passed (flaky) results are reported. |
| Another failure in the same shard | Blocks CI. A listed test never exempts the whole shard. |
| Missing report, skipped tests, interrupted attempts or global report error | Blocks CI; no claim that tests passed or even completed. |
| Listed installation hang | Exact cancelled install step, Ubuntu apt-mirror log signature and GitHub's job-timeout annotation. A user cancellation or failure at another step does not qualify. |
| Missing webkit browser-report upload after that hang | Only its exact upload step and missing-file message qualify as a consequence of the same failed install. Other upload failures still block. |
| Dependent design-system audit not run | Reported as not run, under #1426; never called coverage. Requires an evidenced install timeout, a successful lock audit and a skipped enforcement audit. The exact audit-summary failure is accounted for as the same dependency chain. |
| Unlisted failure or cancellation anywhere else in the required dependency set | Blocks CI. |

The summary lists the raw result of each required gate and each used quarantine
exception with its exact test/step and issue. A mixed result is labelled FAIL,
not green. If no unlisted failures remain it says **green except quarantined**.
GitHub's overall workflow banner can still be red because the raw jobs were not
softened. The chief reads the required **CI** check for the landing decision.
A report/API/permission failure blocks rather than guessing that an exception
applies. Re-running failed jobs uses the latest attempt for each check while
preserving evidence from successful jobs that did not re-run.

## Required build coverage and evidence-download retry

The catalog-snapshot hermetic build is an explicit dependency of the required
CI aggregate. Its raw failure therefore blocks landing; it is not quarantined.

The `Design system enforcement audit` job retries `Download all evidence
artifacts` exactly once after a failed first download. The first attempt keeps
its raw failure outcome and permits that one retry. The retry is hard-failing;
an `always()` guard also fails unless at least one attempt succeeded. The same
destination and action version are used for both attempts. A first-attempt
success causes no retry. Merge/precondition validation and every audit remain
unchanged and blocking. This handles a transport reset, not a test failure, and
adds nothing to the quarantine list.

The local parsed-workflow proof at
`scripts/ci-gate-wiring.test.py`
feeds a failed hermetic gate through the actual declared dependency set and
exercises first-download success, retry recovery and two failures. It finds
every step named `Download all evidence artifacts` across the workflows, not
just a hand-picked job.

## Verification commands

Run the guard and its dependency-free fixture self-test with Python 3 and the
authenticated GitHub CLI (set `GH_TOKEN` in CI). No Go build or browser is needed.

```bash
GITHUB_REPOSITORY=elicify-ai/omnipus python3 -I scripts/ci-quarantine.py guard
python3 -I scripts/ci-quarantine.py --self-test
```

The self-test exercises the real CLI/classifier with only the GitHub process edge
replaced by fixtures. It includes failed quarantined and failed unlisted jobs,
closed/missing issues, missing reports, an extra failure in a listed shard, exact
installation timeout evidence and re-run attempts. It is run inside the required
CI job before the real aggregate. The separate trigger-table proof at
`scripts/ci-workflow-triggers.test.py`
uses PyYAML for a local, parsed-workflow eligibility check, not a claim that a
GitHub-hosted run was executed.

This is developer delivery infrastructure, not product behaviour; no user-facing
product documentation change is required. The Fly worker's raw verdict and log
parsing are unchanged; it does not apply GitHub's aggregate exceptions.

## Why a landing runs the full CI twice (founder, 2026-10-29)
The cut PR, once marked ready, runs the full CI once without the browser tests: no E2E shard, paid (llm-*) or not, and no real-Chrome job. The push to the release branch at landing always runs the full CI including all of those. That second run is intended and is the run that exercises the browser and live-model tests: do not suppress it. Both runs are on the same commit when the landing is a fast-forward.
