# GitHub-hosted private-scratch long pitch runner

Entry point: `/workspace/scratch/lv-pitch-20261229/job-4-github/run-pitch-github.sh`. This is a staged script, not a workflow; no job was started or uploaded by its author. The shell checks GitHub Actions' hosted Linux environment before it reads inputs or creates output and refuses use on the pod. All builds and test scratch go under GitHub's `RUNNER_TEMP`; only the new receipt directory goes under `GITHUB_WORKSPACE`. Use a hosted Linux runner with Chrome on PATH and at least 11 GiB of free disk at each stage. The job reports the actual Chrome version, CPU count and load; a different Chrome version is explicitly identified. No production change, real model call, managed-Chrome flag experiment or native trace in this long-only mode.

## Required inputs

| Input | Exact source |
|---|---|
| `release-0f08c1b993.tar.gz` | commit `0f08c1b993f142c83073a7b780cd2bd06260c8eb` |
| `current-9d0f2ab32a.tar.gz` | commit `9d0f2ab32acbc626195f74133ef09bac0f37cde1`; the harness applies only the pinned `cap-1h.patch` to make L |
| Output directory argument | New directory under `GITHUB_WORKSPACE`, not a directory inside the harness or a private scratch path |

The full, pinned inputs are in `/workspace/scratch/lv-silent-20261229/archives-paired-01`. The wrapper checks the Git archive commit comment, exact SHA-256 and pathname safety. It needs no delta archive. If the hosted job can't access the exact source inputs, stop. Do not retry by changing the upload list or loosening digests. Share only cleared harness inputs; never publish the private local scratch folder wholesale.

After staging the harness in the authorized Git folder, set `job` and `inputs` to their actual absolute paths in that job. The exact invocation shape is:

```bash
bash "$job/run-pitch-github.sh" \
  "$inputs/release-0f08c1b993.tar.gz" "$inputs/current-9d0f2ab32a.tar.gz" \
  "$GITHUB_WORKSPACE/pitch-long-receipts"
```

This wrapper is long-only; it does not dispatch, upload, install Chrome, create commits, or publish artifacts. The owner of the GitHub step must test copy-back independently before depending on it. Use the host’s authorized GitHub transport and check its upload preview first.

## Required harness files

`run-pitch-github.sh`, `verify-archives.py`, `clean-receipt.py`, `long-receipt-01.py`, `base-config.mjs`, `base-setup.mjs`, `campaign-tail.ts`, `cap-1h.patch`, `driver-base.ts`, `encoder-meter.js`, `fixture-proxy.mjs`, `instrument.py`, `machine.py`, `pitch-listener.js`, `pitch-worklet.js`, `prepare-diagnostic.py`, `relay-meter.go.txt`, `trace-probe.go.txt` (compiled but off). `analyze.py` in this scratch staging folder is **not** needed by this wrapper.

## Outputs and limits

- `runner.txt` (runtime identity class, CPU count, startup load, Chrome); `long-results.jsonl` (allowlisted per-block numeric counts and times, sample-rate/pitch estimate, video frame progression and holds). The log includes `MEASURING`, block exit markers, and one `LONG_RESULT` per version once both blocks validate. The hosted version does not collect raw audio bytes at all. It does keep private test/sampler logs under `RUNNER_TEMP`; do not publish those directories, Playwright storage state, URLs or browser profiles. Only export the two explicitly named sanitized files.
- R and L run serially on one machine; 13 minutes of demonstrated quiet plus 30 seconds observing return for each = 27 minutes of observation alone, plus two builds and setup. The timer rounds up to protect the exact-dwell boundary; the original build-runner script and its stricter verdicts are unchanged. This harness reports successful writes as relay writes, not listener receipt. Without raw Opus it cannot measure pitch of the encoded packets; its pitch observations are the calibrated listener measurements.
- Static verification ran on the pod only. `/workspace/scratch/lv-pitch-20261229/github-static-01.CHzAZHKU/result.log` verifies shell and fixture parsing, pod rejection (78 before output), archive commits, clean receipt filter controls, and both exact source overlays without raw audio fields. Hosted build, measurement, and file copy-back are **not verified**.
