# #1125 hosted proof — operator start only

From the isolated candidate worktree `/workspace/scratch/1125-design-system-github-20261230`, run:

```bash
heavy --github --timeout 10800s bash .proof-1125-design-system-01/run.sh
```

This is the temporary `heavy` job, not the release CI or a push of the upgrade branch. It checks the candidate SHA and the inputs collected on the pod. It uses Node 24, runs the normal `npm ci` and `npm run typecheck` on the GitHub host, then uses `mcr.microsoft.com/playwright:v1.66.1-noble` with UID 1001 and the same Node build. It builds static Storybook once and runs the four CI browser-project commands and the CI screenshot command serially on that host. It does not change browser retries, assertions, tolerance, or screenshot update mode. The snapshot directory is mounted read-only and hashed before and after the tests. No model or secret is needed.

Use the run log and `heavy-result-*` artifact. The result archive returns `.proof-1125-design-system-01/evidence.<unique>/` on success or failure: step exits, per-project browser JSON, screenshot counts, and any actual/expected/diff PNGs under `test-results/design-system-browser-artifacts/`. If `heavy` cannot copy back, download `heavy-result-*` from the run (one-day retention) into a fresh directory; treat extracted files as untrusted data. For each reported mismatch, the summary counts pixels marked as changed by CI’s comparator. Passing pictures are not claimed to be bit-identical. If a mismatch is reported, stop at the case, count and artifact path; do not renew or accept a baseline.
