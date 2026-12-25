/**
 * skip-tracking.ts — Runtime skip governance for the Playwright E2E suite.
 *
 * ## Skip manifest
 *
 * After every test run, this module writes a JSON manifest to
 * `test-results/skip-manifest.json` (configurable via `OMNIPUS_SKIP_MANIFEST_PATH`).
 * The manifest captures every `softSkip()` call made during the run, whether
 * authorized (in SKIP_ALLOWLIST) or unauthorized. Direct `test.skip(...)` /
 * `test.fixme(...)` calls bypass this gate today — capture of those is
 * tracked as follow-up work (no release scheduled) and is
 * the reason the SKIP_ALLOWLIST should also
 * cover any test that uses them.
 *
 * ## Baseline comparison gate
 *
 * The baseline is stored in `tests/e2e/fixtures/skip-baseline.json`. The
 * global teardown compares `manifest.unauthorized_skips.length` against
 * `baseline.baseline_unauthorized_skips`. If the manifest count is higher,
 * the run fails.
 *
 * To update the baseline (when a long-term skip is intentionally absorbed):
 *   1. Ensure the skip has a valid SKIP_ALLOWLIST entry with issue + until.
 *   2. Manually edit `skip-baseline.json` to increment `baseline_unauthorized_skips`.
 *   3. Commit the change with a comment explaining the rationale.
 *
 * ## SKIP_ALLOWLIST entry requirements
 *
 * Each entry MUST include:
 *   - `test`  — exact test title (first argument to `test(...)`)
 *   - `issue` — GitHub issue or PR URL matching `https://github.com/.+/issues/\d+`
 *               or `https://github.com/.+/pull/\d+`
 *   - `until` — target resolution date in `YYYY-MM-DD` format
 *
 * Validation runs at module load time. Any entry that fails validation causes
 * an immediate throw before any test runs. This prevents silently-invalid
 * entries from slipping through.
 *
 * An entry with an expired `until` date causes the corresponding test to FAIL
 * at runtime regardless of the allow-list — the entry is treated as if it does
 * not exist.
 *
 * === How to add a skip to the allow-list ===
 *
 * Add an entry to SKIP_ALLOWLIST below:
 *   { test: "<exact test title>", issue: "<GitHub issue URL>", until: "YYYY-MM-DD" }
 *
 * Rules:
 *   - `test` must be the exact string passed as the first argument to test().
 *   - `issue` must be a GitHub issue or PR URL.
 *   - `until` is the target date by which the skip should be resolved and removed.
 *     After this date, CI will treat the entry as expired and fail the run.
 *
 * Deletion criterion: once the underlying issue is resolved and the test passes
 * reliably, remove the entry from SKIP_ALLOWLIST and delete the test.skip() call
 * (or replace it with a real assertion).
 *
 * === What does NOT belong in the allow-list ===
 *
 * - Tests skipped because of a missing env var (use a preflight that fails fast).
 * - Tests skipped because of "LLM non-determinism" — non-determinism is a design
 *   flaw; deterministic scenario providers (T4.1) are the fix.
 * - Tests skipped because an implementation is missing — use expect(false).toBe(true)
 *   with a BLOCKED message so CI shows red, not skipped.
 *
 * === Deprecated softSkip pattern ===
 *
 * Do NOT call softSkip() for permanent/intentional skips. Those must either:
 *   (a) Be added to SKIP_ALLOWLIST with an issue + target date, or
 *   (b) Be promoted to a failing test with expect(false).toBe(true).
 *
 * === Skip-baseline.json anchor ===
 *
 * This is the "previous green main" anchor. CI fails if the manifest's
 * unauthorized_skip count is greater than this baseline. To absorb a new
 * long-term skip: (1) add it to SKIP_ALLOWLIST, (2) update the baseline.
 * Never auto-increment the baseline from code — it must be a deliberate
 * human commit.
 */

import * as fs from 'fs';
import * as path from 'path';
import { execSync } from 'child_process';

// ── Allow-list ─────────────────────────────────────────────────────────────────
//
// Each entry exempts one test from the record-and-fail rule.
// Format: { test: "<exact title>", issue: "<GitHub URL>", until: "YYYY-MM-DD" }
//
// Empty by default. Add entries only for genuinely tracked issues with a deadline.

// ── Formally tracked skips ──────────────────────────────────────────────────────
//
// As of 2026-09-16 the suite contained NO raw test.skip() / test.fixme() calls;
// as of 2026-09-28, browser-live-video.spec.ts's one test is a raw test.fixme()
// again (issue #1015, entry below) — an intermittent CI hang the founder ruled
// to disable rather than continue investigating. A raw fixme/skip bypasses the
// manifest capture this file otherwise relies on (see the module doc comment
// above), which is exactly why it still needs an entry here: the allow-list is
// the only place tracking it. Every OTHER former raw skip was converted to one
// of the three treatments the policy below defines: a preflight that fails fast
// (missing env var), a BLOCKED failure that goes red (missing implementation /
// broken environment), or — for genuine configuration preconditions only — a
// softSkip() call with an entry here. Each entry references the GitHub issue
// that tracks the underlying condition. Update the `until` date when the issue
// is resolved or the deadline is formally extended.
export const SKIP_ALLOWLIST: { test: string; issue: string; until: string; note?: string }[] = [
  // chat.spec.ts (f) — #105 RESOLVED: investigation found the outbound-queue
  // store mechanics (useChatStore's outboundQueue/pendingDrainQueue/
  // enqueueOutboundMessage/drainOutboundQueue) were already fully
  // implemented and unit-tested; the only gap was ChatScreen.tsx's
  // `inputEnabled` gate requiring strict `isConnected`, which silently
  // blocked the only real-UI path into the queue during the
  // 'reconnecting'/'slow' retry window. Fixed — the composer now stays
  // usable while reconnecting, messages queue and drain for real. Test
  // promoted to a real, passing assertion; entry removed.
  //
  // contract-counters.spec.ts — #155 RESOLVED: the note on this entry assumed
  // window.__omnipus_test_hooks was dev-only, but src/lib/ws.ts and
  // src/lib/api.ts already gate the hooks on `navigator.webdriver === true`
  // in addition to DEV/test mode. Playwright's Chromium always sets
  // navigator.webdriver=true, so the hooks ARE present when this spec runs
  // against the embedded production binary — confirmed directly in the built
  // bundle (the minified production JS still carries the navigator.webdriver
  // branch; the DEV/MODE==='test' literals fold away under Terser). The
  // test's soft-skip fallback was replaced with a hard assertion that the
  // hooks are available, and a deliberately-injected schema violation
  // (page.route intercepting GET /api/v1/agents with a malformed body) was
  // used to confirm the zero-count assertions actually fail on a real
  // violation, before the injection was reverted. Entry removed; the
  // underlying assumption was stale, not a real product gap.

  // browser-live-video.spec.ts — #613 RESOLVED by deletion of the raw skip
  // (2026-09-16). The spec contained no skip at all for a time: its test body
  // was a complete unconditional assertion sequence whose honesty gate THROWS
  // on a JPEG fallback or a dead capture (see the sink-detection block and the
  // first-frame readiness bar), so every run of the suite produced exactly
  // the evidence issue #613 asked for ("confirm browser-live-video e2e passes
  // post-96419349"). That entry had become stale by the file's own deletion
  // criterion — its note described a raw test.skip that no longer existed
  // anywhere in the spec — and was removed. #613 itself is still OPEN and may
  // be closable; closing it is a human decision, not one made from the
  // cleanup lane that removed the old entry.
  //
  // UPDATE 2026-09-28 (#1015, entry below): the same test regained a raw
  // test.fixme() — a different, unrelated cause (an intermittent CI hang, not
  // the JPEG-fallback/dead-capture condition #613 covered). This is a NEW
  // skip, not a reopening of #613: the test body and its honesty gate are
  // unchanged, and #613's own resolution above still stands. Tracked
  // separately via SKIP_ALLOWLIST so the manifest gate is not blind to it.

  {
    test: '(D) real backend: pairing WS frame delivered after channel enable',
    issue: 'https://github.com/elicify-ai/omnipus/issues/299',
    until: '2027-01-16',
    note: 'Genuine configuration precondition, not a defect: a -tags lite build deliberately omits whatsmeow (WhatsApp native unavailable by design — issue #299, the lite-build capability-gating issue this spec\'s own header already traces to), so this backend can never emit the pairing QR the test waits on. Converted 2026-09-16 from a raw test.skip() to softSkip() so the skip is counted in every skip-manifest.json instead of bypassing governance. The until date is a forced re-look, not a resolution promise — lite builds will not gain whatsmeow; if no better mechanism exists by then (e.g. a shard-level lite profile), extend the date with justification rather than silently. Extended 2026-12-31 -> 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager).',
  },

  // browser-live-video.spec.ts's one test is a raw test.fixme() (added
  // 2026-09-28), not a softSkip() — it is listed here so the module doc
  // comment's claim ("bypass this gate today... is the reason the
  // SKIP_ALLOWLIST should also cover any test that uses them") holds in
  // practice, even though this entry does not change what the manifest
  // gate itself counts (raw fixme/skip calls are still invisible to
  // manifest.unauthorized_skips — see the header comment above).
  {
    test: 'live browser view streams genuinely playing video with real audio and realtime input',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1015',
    until: '2027-01-16',
    note: 'Intermittent CI hang, root cause not found: a real Playwright failure captured on a related run was "locator.click: Test timeout of 720000ms exceeded" (the test\'s own 720s test.setTimeout firing while stuck inside a click call). Founder-ruled 2026-09-28 to stop investigating and disable instead, rather than leave the suite red/flaky. Unrelated to #613 (see the note above this array). The until date is a forced re-look, not a resolution promise, matching this file\'s convention for the other entry above — extend with justification if #1015 is still open by then. Extended 2026-12-31 -> 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager).',
  },
  {
    test: 'W7 — a manually opened Library tab is not duplicated; the switch affordance shows',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1180',
    until: '2027-01-16',
    note: 'Temporary quarantine: current CI attempt failed before passing on retry. W4 and W5 remain enabled; this is not restored coverage. Extended 2026-10-10 -> 2026-10-17 by founder decision (2026-10-10): the fix is queued behind session-core; the extension is a forced re-look, not a resolution. Extended on 2026-11-15 by founder decision A. Underlying issues #1142, #1180, #1181 are still open. New target 2026-12-05. Extended once more to 2026-12-12 by founder decision Q12 A (5 Dec 2026, https://discord.com/channels/1562043866010959883/1573596177264541766/1578615972569415691). Extended again to 2026-12-26 by founder decision (10 Dec 2026, relayed by the Project Manager). Extended again to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager). Do not extend again without a founder decision.',
  },
  {
    test: 'UAT-13 — video is smooth, and it is really video',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1142',
    until: '2027-01-16',
    note: 'Temporary quarantine: current CI live-browser video failure; all other browser-panel tests remain enabled. Extended 2026-10-10 -> 2026-10-17 by founder decision (2026-10-10): the fix is queued behind session-core; the extension is a forced re-look, not a resolution. Extended on 2026-11-15 by founder decision A. Underlying issues #1142, #1180, #1181 are still open. New target 2026-12-05. Extended once more to 2026-12-12 by founder decision Q12 A (5 Dec 2026, https://discord.com/channels/1562043866010959883/1573596177264541766/1578615972569415691). Extended again to 2026-12-26 by founder decision (10 Dec 2026, relayed by the Project Manager). Extended again to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager). Do not extend again without a founder decision.',
  },
  {
    test: 'UAT-14 — a click lands where you clicked, and the page responds',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1142',
    until: '2027-01-16',
    note: 'Temporary quarantine: current CI live-browser click failure; all other browser-panel tests remain enabled. Extended 2026-10-10 -> 2026-10-17 by founder decision (2026-10-10): the fix is queued behind session-core; the extension is a forced re-look, not a resolution. Extended on 2026-11-15 by founder decision A. Underlying issues #1142, #1180, #1181 are still open. New target 2026-12-05. Extended once more to 2026-12-12 by founder decision Q12 A (5 Dec 2026, https://discord.com/channels/1562043866010959883/1573596177264541766/1578615972569415691). Extended again to 2026-12-26 by founder decision (10 Dec 2026, relayed by the Project Manager). Extended again to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager). Do not extend again without a founder decision.',
  },
  {
    test: 'UAT-15 (human half) — taking the wheel and handing it back is visible and matches reality',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1142',
    until: '2027-01-16',
    note: 'Temporary quarantine: current CI live-browser human-control handover failure; ownership tests remain enabled. Extended 2026-10-10 -> 2026-10-17 by founder decision (2026-10-10): the fix is queued behind session-core; the extension is a forced re-look, not a resolution. Extended on 2026-11-15 by founder decision A. Underlying issues #1142, #1180, #1181 are still open. New target 2026-12-05. Extended once more to 2026-12-12 by founder decision Q12 A (5 Dec 2026, https://discord.com/channels/1562043866010959883/1573596177264541766/1578615972569415691). Extended again to 2026-12-26 by founder decision (10 Dec 2026, relayed by the Project Manager). Extended again to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager). Do not extend again without a founder decision.',
  },
  {
    test: 'UAT-15 (agent half) — after you release, the agent acts with no take-over step and no prompt',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1142',
    until: '2027-01-16',
    note: 'Temporary quarantine: current CI live-browser agent handback failure; ownership tests remain enabled. Extended 2026-10-10 -> 2026-10-17 by founder decision (2026-10-10): the fix is queued behind session-core; the extension is a forced re-look, not a resolution. Extended on 2026-11-15 by founder decision A. Underlying issues #1142, #1180, #1181 are still open. New target 2026-12-05. Extended once more to 2026-12-12 by founder decision Q12 A (5 Dec 2026, https://discord.com/channels/1562043866010959883/1573596177264541766/1578615972569415691). Extended again to 2026-12-26 by founder decision (10 Dec 2026, relayed by the Project Manager). Extended again to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager). Do not extend again without a founder decision.',
  },
  {
    test: 'S-2.1: Mode 1 (Chromium/Firefox) — the label URL opens the agent-built app with working storage',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1719',
    until: '2027-01-16',
    note: 'Per-engine split by design, skipped on WebKit only: holdout H-2 (Linux WebKit resolves *.localhost through the system resolver, so a pass would say nothing about Safari). Chromium and Firefox run this row. Not a defect: the row runs on the other engine(s); the entry keeps the split visible and is a forced re-look date, not a resolution. Re-look date moved from 2026-12-26 to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager).',
  },
  {
    test: 'S-2.2: Mode 1 (Chromium/Firefox) — the three real controls hold in a real browser',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1719',
    until: '2027-01-16',
    note: 'Per-engine split by design, skipped on WebKit only: holdout H-2 (see the S-2.1 entry). Chromium and Firefox run this row. Not a defect: the row runs on the other engine(s); the entry keeps the split visible and is a forced re-look date, not a resolution. Re-look date moved from 2026-12-26 to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager).',
  },
  {
    test: 'S-8.1 (Chromium/Firefox): a saved serve_web result carrying isolated_url renders the Mode 1 link',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1719',
    until: '2027-01-16',
    note: 'Per-engine split by design, skipped on WebKit only: FR-024 gives WebKit the Mode 2 fallback link, which the next row pins. Chromium and Firefox run this row. Not a defect: the row runs on the other engine(s); the entry keeps the split visible and is a forced re-look date, not a resolution. Re-look date moved from 2026-12-26 to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager).',
  },
  {
    test: 'S-8.1 (WebKit pin): the same saved serve_web result renders the Mode 2 fallback link',
    issue: 'https://github.com/elicify-ai/omnipus/issues/1719',
    until: '2027-01-16',
    note: 'Per-engine split by design, skipped on Chromium and Firefox: the Mode 2 fallback link is the WebKit-specific expectation (FR-024). WebKit runs this row. Not a defect: the row runs on the other engine(s); the entry keeps the split visible and is a forced re-look date, not a resolution. Re-look date moved from 2026-12-26 to 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager).',
  },
];


// Extended 2026-10-17 by founder ruling (land-now batch): the six expiries lapsed at 2026-10-17T00:00Z and reddened all CI; renewal continues the existing quarantines unchanged under their issues.
// Extended 2026-10-24 -> 2026-11-14 by founder ruling (Q80, 'extend 3 weeks'): the same six entries reached their 2026-10-24 re-look date and reddened every CI run (seen on #1266 CI run 40066452208); #1142, #1180 and #1181 remain open and are the tracked issues. This is a forced re-look, not a resolution.
// Extended 2026-11-14 -> 2026-12-05 by founder decision A (2026-11-15): the same six entries reached their 2026-11-14 re-look date and reddened every E2E shard that runs those specs (#1828 run 43529667058); #1142, #1180 and #1181 remain open and are the tracked issues. This is a forced re-look, not a resolution.
// Extended 2026-12-12 -> 2026-12-26 by founder decision (10 Dec 2026, relayed by the Project Manager): the same six entries; #1142, #1180 and #1181 remain open and are the tracked issues. This is a forced re-look, not a resolution.
// Extended 2026-12-26 -> 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager): the five #1142 and #1180 entries and the four #1719 per-engine entries. This is a forced re-look, not a resolution.
// Extended 2026-12-31 -> 2027-01-16 by founder decision (25 Dec 2026, relayed by the Project Manager): the #299 and #1015 entries. This is a forced re-look, not a resolution.
// ── Validation ──────────────────────────────────────────────────────────────────
//
// Runs at module load time. Any malformed SKIP_ALLOWLIST entry causes an
// immediate throw, ensuring CI cannot silently pass with invalid entries.

const GITHUB_ISSUE_RE = /^https:\/\/github\.com\/.+\/(?:issues|pull)\/\d+$/;
const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

/**
 * validateAllowList — Check that every SKIP_ALLOWLIST entry has:
 *   - `issue` matching the GitHub issue/PR URL pattern
 *   - `until` matching YYYY-MM-DD and being a parseable date
 *
 * Throws on the first invalid entry. Warns (does not throw) for expired entries —
 * the expired-entry check at runtime already fails the individual test.
 *
 * This function is exported so the unit-style sanity checks below can call it
 * without going through the full softSkip() path.
 */
export function validateAllowList(
  list: { test: string; issue: string; until: string; note?: string }[],
): void {
  for (const entry of list) {
    if (!entry.test || typeof entry.test !== 'string' || entry.test.trim() === '') {
      throw new Error(
        `[skip-tracking] Invalid SKIP_ALLOWLIST entry: missing or empty 'test' field.\n` +
        `  Entry: ${JSON.stringify(entry)}\n` +
        `  Fix: set 'test' to the exact string passed as the first argument to test().`,
      );
    }

    if (!entry.issue || !GITHUB_ISSUE_RE.test(entry.issue)) {
      throw new Error(
        `[skip-tracking] Invalid SKIP_ALLOWLIST entry: 'issue' must be a GitHub issue or PR URL.\n` +
        `  Received: "${entry.issue}"\n` +
        `  Expected pattern: https://github.com/<owner>/<repo>/issues/<number>\n` +
        `               or:  https://github.com/<owner>/<repo>/pull/<number>\n` +
        `  Test: "${entry.test}"`,
      );
    }

    if (!entry.until || !DATE_RE.test(entry.until)) {
      throw new Error(
        `[skip-tracking] Invalid SKIP_ALLOWLIST entry: 'until' must match YYYY-MM-DD.\n` +
        `  Received: "${entry.until}"\n` +
        `  Test: "${entry.test}"`,
      );
    }

    const untilDate = new Date(entry.until + 'T00:00:00Z');
    if (isNaN(untilDate.getTime())) {
      throw new Error(
        `[skip-tracking] Invalid SKIP_ALLOWLIST entry: 'until' is not a valid date.\n` +
        `  Received: "${entry.until}"\n` +
        `  Test: "${entry.test}"`,
      );
    }

    // Warn for expired entries — they do not throw here because the individual
    // test will already fail loudly when softSkip() is called with an expired entry.
    if (untilDate < new Date()) {
      console.warn(
        `[skip-tracking] WARNING: SKIP_ALLOWLIST entry for "${entry.test}" has expired ` +
        `(until: ${entry.until}, issue: ${entry.issue}). ` +
        `The test will fail at runtime. Resolve the issue or update the deadline.`,
      );
    }
  }
}

// Run validation at module load time. Any malformed entry throws immediately.
validateAllowList(SKIP_ALLOWLIST);

// ── Internal types ─────────────────────────────────────────────────────────────

interface SkipEntry {
  test: string;
  reason: string;
  ts: number;
  allowed: boolean;
  issue?: string;
  until?: string;
}

export interface SkipManifest {
  timestamp: string;
  run_id: string;
  git_sha: string;
  branch: string;
  skips: Array<{
    test: string;
    reason: string;
    // Only `softSkip()` calls are captured today. `test.skip()` /
    // `test.fixme()` capture is a planned follow-up (no release scheduled).
    // When that lands, the corresponding entries must already be in SKIP_ALLOWLIST.
    // The union is intentionally narrow: 'softSkip' only. Do not widen it here
    // until the teardown suite-walk for raw skips is implemented.
    kind: 'softSkip';
  }>;
  allowlisted: Array<{
    test: string;
    issue: string;
    until: string;
    note?: string;
  }>;
  unauthorized_skips: Array<{
    test: string;
    reason: string;
  }>;
}

// ── Git helpers ────────────────────────────────────────────────────────────────

function getGitSha(): string {
  if (process.env.GITHUB_SHA) return process.env.GITHUB_SHA;
  try {
    return execSync('git rev-parse --short HEAD', { stdio: ['pipe', 'pipe', 'pipe'] })
      .toString()
      .trim();
  } catch {
    return 'unknown';
  }
}

function getGitBranch(): string {
  if (process.env.GITHUB_REF_NAME) return process.env.GITHUB_REF_NAME;
  if (process.env.GITHUB_HEAD_REF) return process.env.GITHUB_HEAD_REF;
  try {
    return execSync('git rev-parse --abbrev-ref HEAD', { stdio: ['pipe', 'pipe', 'pipe'] })
      .toString()
      .trim();
  } catch {
    return 'unknown';
  }
}

// ── Manifest writer ────────────────────────────────────────────────────────────

/**
 * manifestPath — Resolve the output path for the skip manifest.
 * Configurable via `OMNIPUS_SKIP_MANIFEST_PATH` env var.
 * Defaults to `test-results/skip-manifest.json`.
 */
function manifestPath(): string {
  return process.env.OMNIPUS_SKIP_MANIFEST_PATH
    ? path.resolve(process.env.OMNIPUS_SKIP_MANIFEST_PATH)
    : path.resolve('test-results', 'skip-manifest.json');
}

/**
 * softSkipsPath — Resolve the path of the in-run soft-skip accumulator.
 *
 * It lives in the SAME directory as the manifest, so it follows
 * `OMNIPUS_SKIP_MANIFEST_PATH`. This is what keeps concurrent e2e shards — which run
 * `npx playwright test` from one shared repo CWD but with a per-shard
 * OMNIPUS_SKIP_MANIFEST_PATH — from racing on a single `test-results/soft-skips.json`
 * (a non-atomic read-modify-write that would otherwise drop or cross-attribute skips
 * across shards). Defaults to `test-results/soft-skips.json` when the env var is unset,
 * so single-gateway and one-VM-per-shard (GitHub Actions) runs are unaffected.
 */
function softSkipsPath(): string {
  return path.join(path.dirname(manifestPath()), 'soft-skips.json');
}

/**
 * writeSkipManifest — Build and write the skip manifest from the in-process
 * soft-skips.json accumulated during the run.
 *
 * Called by global-teardown.ts at the end of every run.
 */
export function writeSkipManifest(): SkipManifest {
  // Read the in-run skip accumulator (soft-skips.json), from the shard-scoped path.
  let rawSkips: SkipEntry[] = [];
  const softSkipsFile = softSkipsPath();
  if (fs.existsSync(softSkipsFile)) {
    try {
      const raw = fs.readFileSync(softSkipsFile, 'utf-8').trim();
      if (raw) rawSkips = JSON.parse(raw) as SkipEntry[];
    } catch {
      console.warn('[skip-tracking] Could not parse soft-skips.json; manifest will be empty');
    }
  }

  const authorizedEntries = SKIP_ALLOWLIST.map((e) => ({
    test: e.test,
    issue: e.issue,
    until: e.until,
    note: e.note,
  }));

  const allSkips = rawSkips.map((s) => ({
    test: s.test,
    reason: s.reason,
    kind: 'softSkip' as const,
  }));

  const unauthorizedSkips = rawSkips
    .filter((s) => !s.allowed)
    .map((s) => ({ test: s.test, reason: s.reason }));

  const manifest: SkipManifest = {
    timestamp: new Date().toISOString(),
    run_id: process.env.GITHUB_RUN_ID ?? process.env.CI_JOB_ID ?? 'local',
    git_sha: getGitSha(),
    branch: getGitBranch(),
    skips: allSkips,
    allowlisted: authorizedEntries,
    unauthorized_skips: unauthorizedSkips,
  };

  // Write to disk.
  const outPath = manifestPath();
  const outDir = path.dirname(outPath);
  try {
    if (!fs.existsSync(outDir)) {
      fs.mkdirSync(outDir, { recursive: true });
    }
    fs.writeFileSync(outPath, JSON.stringify(manifest, null, 2), 'utf-8');
  } catch (writeErr) {
    console.warn('[skip-tracking] Failed to write skip manifest:', writeErr);
  }

  return manifest;
}

// ── Implementation ─────────────────────────────────────────────────────────────

/**
 * Record a skip and either fail the test (if not allow-listed) or call test.skip().
 *
 * IMPORTANT: If the test's title does NOT appear in SKIP_ALLOWLIST, this function
 * throws an error with a clear message. The test will be marked FAILED, not SKIPPED.
 * This is intentional — it prevents silent drift back into soft-skip culture.
 *
 * @param t      - the Playwright `test` object
 * @param reason - human-readable reason for the skip attempt
 */
export function softSkip(
  t: { info: () => { title: string }; skip: () => void },
  reason: string,
): void {
  const title = t.info().title;

  // Find a matching allow-list entry.
  const entry = SKIP_ALLOWLIST.find((e) => e.test === title);

  // Check expiry: if the entry has a `until` date in the past, treat as expired.
  let expired = false;
  if (entry) {
    const until = new Date(entry.until + 'T00:00:00Z');
    if (!isNaN(until.getTime()) && until < new Date()) {
      expired = true;
    }
  }

  const allowed = Boolean(entry) && !expired;

  // Build the record.
  const record: SkipEntry = {
    test: title,
    reason,
    ts: Date.now(),
    allowed,
    ...(entry ? { issue: entry.issue, until: entry.until } : {}),
  };

  // Append to the shard-scoped soft-skip accumulator (best-effort — non-fatal write
  // failure). Path follows the manifest dir (OMNIPUS_SKIP_MANIFEST_PATH) so concurrent
  // e2e shards, which share one repo CWD, don't race on a single soft-skips.json.
  try {
    const filePath = softSkipsPath();
    const dir = path.dirname(filePath);
    if (!fs.existsSync(dir)) {
      fs.mkdirSync(dir, { recursive: true });
    }
    let existing: SkipEntry[] = [];
    if (fs.existsSync(filePath)) {
      try {
        const raw = fs.readFileSync(filePath, 'utf-8').trim();
        if (raw) existing = JSON.parse(raw) as SkipEntry[];
      } catch {
        existing = [];
      }
    }
    existing.push(record);
    fs.writeFileSync(filePath, JSON.stringify(existing, null, 2), 'utf-8');
  } catch (writeErr) {
    console.warn('[skip-tracking] Failed to write skip entry:', writeErr);
  }

  if (!allowed) {
    // Not in the allow-list (or allow-list entry expired) → fail loudly.
    const expiredMsg = expired && entry
      ? ` (allow-list entry expired ${entry.until} — issue ${entry.issue})`
      : '';
    throw new Error(
      `[skip-tracking] UNAUTHORIZED SKIP${expiredMsg}\n` +
      `  test:   "${title}"\n` +
      `  reason: "${reason}"\n\n` +
      `This test called softSkip() without a valid allow-list entry. ` +
      `Either fix the underlying issue or add an entry to SKIP_ALLOWLIST in ` +
      `tests/e2e/fixtures/skip-tracking.ts with a GitHub issue URL and target date.\n` +
      `Do NOT use test.skip() or softSkip() to suppress test failures without tracking them.`,
    );
  }

  if (expired && entry) {
    // Expired allow-list entry — also fail loudly.
    throw new Error(
      `[skip-tracking] EXPIRED ALLOW-LIST ENTRY\n` +
      `  test:   "${title}"\n` +
      `  issue:  "${entry.issue}"\n` +
      `  until:  "${entry.until}" (past)\n\n` +
      `The allow-list entry for this test has passed its target date. ` +
      `Either resolve the underlying issue (${entry.issue}) or update the 'until' date ` +
      `with justification. Do not silently extend deadlines.`,
    );
  }

  // Allow-listed and not expired → skip normally.
  t.skip();
}

// ── Unit-style sanity checks ────────────────────────────────────────────────────
//
// These run at module load time (not in a test framework) and verify that the
// validator itself works correctly. They do not require Playwright or Vitest.
// If they throw, the import of this module will fail — which surfaces the bug
// immediately in CI rather than hiding it until a test runs.

(function _selfTestValidator(): void {
  // The validator must accept a valid entry.
  const validEntry = {
    test: 'some test title',
    issue: 'https://github.com/elicify-ai/omnipus/issues/123',
    until: '2099-12-31',
  };
  try {
    validateAllowList([validEntry]);
  } catch (e) {
    throw new Error(
      `[skip-tracking] Self-test FAILED: validateAllowList rejected a valid entry.\n` +
      `Entry: ${JSON.stringify(validEntry)}\n` +
      `Error: ${e instanceof Error ? e.message : String(e)}`,
      { cause: e },
    );
  }

  // The validator must reject an entry missing 'issue'.
  let threw = false;
  try {
    validateAllowList([{ test: 'x', issue: '', until: '2099-01-01' }]);
  } catch {
    threw = true;
  }
  if (!threw) {
    throw new Error(
      `[skip-tracking] Self-test FAILED: validateAllowList did NOT throw for empty 'issue'.`,
    );
  }

  // The validator must reject a non-GitHub URL for 'issue'.
  threw = false;
  try {
    validateAllowList([{ test: 'x', issue: 'https://jira.example.com/browse/XYZ-123', until: '2099-01-01' }]);
  } catch {
    threw = true;
  }
  if (!threw) {
    throw new Error(
      `[skip-tracking] Self-test FAILED: validateAllowList did NOT throw for non-GitHub 'issue'.`,
    );
  }

  // The validator must reject a malformed 'until' date.
  threw = false;
  try {
    validateAllowList([{ test: 'x', issue: 'https://github.com/elicify-ai/omnipus/issues/1', until: '01/01/2099' }]);
  } catch {
    threw = true;
  }
  if (!threw) {
    throw new Error(
      `[skip-tracking] Self-test FAILED: validateAllowList did NOT throw for non-YYYY-MM-DD 'until'.`,
    );
  }

  // The validator must reject a missing 'until' field.
  threw = false;
  try {
    validateAllowList([{ test: 'x', issue: 'https://github.com/elicify-ai/omnipus/issues/1', until: '' }]);
  } catch {
    threw = true;
  }
  if (!threw) {
    throw new Error(
      `[skip-tracking] Self-test FAILED: validateAllowList did NOT throw for empty 'until'.`,
    );
  }
})();
