# #1125 hosted proof 02 — the Node static Storybook server

Run only from `/workspace/scratch/1125-design-system-github-20261230`:

```bash
heavy --github --timeout 10800s bash .proof-1125-design-system-02/run.sh
```

The first Docker steps run `command -v python3` and `python3 --version` (or print that it is unavailable) in both unmodified Noble images as UID 1001. They also print the paths of the system commands found in the four CI image jobs and their scripts. The new job then checks the exact candidate and input hashes, runs the normal typecheck on hosted Ubuntu, and runs the focused static-server/wiring tests and the normal browser and screenshot commands in `v1.66.1-noble` with the CI major version of Node. It builds static Storybook once. No test tolerance or retry configuration changes. The screenshot baselines are mounted read-only and hashed on both sides of the run.

The proof only returns logs, numeric verdicts and generated `*-diff.png` files for red screenshot comparisons. No raw browser reports, browser traces, actual/reference captures or baseline changes return. The proof logs include all command availability and execution counts. If copy-back fails, use the `heavy-result-*` artifact from that run in a fresh directory. If there are screenshot differences, report which images, the changed-pixel counts and diff paths, then stop; do not renew or accept any baseline.
