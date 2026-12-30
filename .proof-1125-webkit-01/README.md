# #1125: WebKit comparison on pinned Omnipus release

The operator starts this trial. It is not a PR, a release workflow, or a proposed dependency bump. Leave the existing `.proof-2472-*` directories alone. The trial never uses live model keys.

## Start on GitHub

On local branch `fix/1125-playwright-20261230`, review this kit and copy `proof-1125-webkit.yml` from this folder to `.github/workflows/proof-1125-webkit.yml`. Commit that workflow and the six kit inputs below, using your own Git identity. Do not add the other proof folders or bytecode caches. Run these setup commands from `/workspace/wt-2334-s6-tests-20261228`:

```bash
cp .proof-1125-webkit-01/proof-1125-webkit.yml .github/workflows/proof-1125-webkit.yml
git add -- .github/workflows/proof-1125-webkit.yml .proof-1125-webkit-01/{README.md,run.sh,report.py,shared-provider.cjs,pinned.sha256,source-paths.nul}
git diff --cached --name-status
```

After reviewing the staged files and committing, the start command is:

```bash
git push origin refs/heads/fix/1125-playwright-20261230:refs/heads/fix/1125-playwright-20261230
```

The push to that exact branch triggers `Proof 1125 - WebKit A/B` without a default-branch workflow or PR. Return the run URL or the `summary` log and any failed part receipts. The summary uses only a single run attempt; if a sample must be replaced, rerun the whole trial, not only its red parts (which would selectively resample failures). `gh run list -R elicify-ai/omnipus -b fix/1125-playwright-20261230 --limit 5` locates it once GitHub registers the run.

## What the kit measures

- `build` checks out `dbec1bfaf00899cda2df5d41e3399e7003d2d88f`, uses Node 24, installs the release lockfile as CI's setup job does, builds the SPA, embeds it, and compiles the gateway once (`CGO_ENABLED=0`, `goolm,stdjson`). That job also invokes CI's existing history-fixture builder for the Mode 2 fallback test. Each test job verifies the gateway and both fixture binary checksums.
- `measure` runs ten numbered parts. Part 1 has repeats 1–4, part 2 has 5–8, and part 10 has 37–40. Each repeat number runs 1.61.1 then 1.66.1, with no simultaneous test workers on that machine. Jobs use hosted Linux and have a 38-minute limit.
- Both versions get separate Node module graphs, separate WebKit downloads, and a call to their own `install --with-deps webkit`. System packages installed by `apt` are shared on the same host; the WebKit bundles and their embedded libsoup are separate. The kit prints both build revisions and the version from each downloaded libsoup library. It does not install Chromium or Firefox for the Playwright comparison.
- The release's Playwright configuration, global setup/teardown, tests and fixture code are unchanged. The shared gateway is seeded/onboarded locally against a loopback model-probe stand-in so setup needs no paid calls. The spec itself owns a real private gateway per test and already scripts its model responses. Traces are retained even on success so request failures that do not fail a test remain observable; only classified results and the receipt are uploaded. Retry count is zero. The three pre-existing non-WebKit tests are reported as skipped, not passed or replaced.
- `CASE` gives the version, repeat, test title, outcome and exact-message hit. `OTHER-FAIL` gives the error separately. `SUMMARY` counts crash-bearing repeats (not individual cases or requests), other reds, and missing repeats. A job may be red because the old version reproduced. No `SUMMARY` or a missing denominator is not a pass. Raw traces and cookies stay on the test runner.

## Smoke on a build runner

From the worktree, use `/usr/local/bin/heavy --runner a bash .proof-1125-webkit-01/run.sh smoke`. The runner must use `/cache`, and the script refuses any pod fallback before installing, building or testing. With no passwordless sudo it leaves host packages alone and checks whether both WebKits can launch against the existing system libraries. This smoke uses repeat numbers 1 and 2, not the hosted denominator.
