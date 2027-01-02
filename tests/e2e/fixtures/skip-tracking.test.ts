/**
 * skip-tracking.test.ts — the skip allow-list stays empty and an empty list
 * still works in every reader.
 *
 * Traces to: tests/e2e/fixtures/skip-tracking.ts (SKIP_ALLOWLIST, softSkip,
 * writeSkipManifest), scripts/check-e2e-skip-allowlist.sh and
 * tests/e2e/whatsapp-qr.spec.ts case (D).
 *
 * The five last entries were removed: the four per-engine preview-isolation
 * rows are now selected per Playwright project (tags + grepInvert in
 * playwright.config.ts, never an inline skip), and the WhatsApp lite-build row
 * keeps its softSkip() call so a build without native WhatsApp fails visibly
 * through the allow-list check instead of skipping.
 */

import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import {
  SKIP_ALLOWLIST,
  softSkip,
  validateAllowList,
  writeSkipManifest,
} from './skip-tracking'

const ROOT = resolve(__dirname, '..', '..', '..')
const ALLOWLIST_CHECK = resolve(ROOT, 'scripts/check-e2e-skip-allowlist.sh')

const REMOVED_TITLES = [
  '(D) real backend: pairing WS frame delivered after channel enable',
  'S-2.1: Mode 1 (Chromium/Firefox) — the label URL opens the agent-built app with working storage',
  'S-2.2: Mode 1 (Chromium/Firefox) — the three real controls hold in a real browser',
  'S-8.1 (Chromium/Firefox): a saved serve_web result carrying isolated_url renders the Mode 1 link',
  'S-8.1 (WebKit pin): the same saved serve_web result renders the Mode 2 fallback link',
]

const WHATSAPP_TITLE = REMOVED_TITLES[0]
const LITE_BUILD_REASON =
  'WhatsApp native_available=false (lite build without whatsmeow) — no QR to wait for.'

let dir: string
let previousManifestEnv: string | undefined

beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), 'skip-tracking-test-'))
  previousManifestEnv = process.env.OMNIPUS_SKIP_MANIFEST_PATH
  process.env.OMNIPUS_SKIP_MANIFEST_PATH = join(dir, 'skip-manifest.json')
})

afterEach(() => {
  if (previousManifestEnv === undefined) delete process.env.OMNIPUS_SKIP_MANIFEST_PATH
  else process.env.OMNIPUS_SKIP_MANIFEST_PATH = previousManifestEnv
  rmSync(dir, { recursive: true, force: true })
})

function writeJson(name: string, value: unknown): string {
  const file = join(dir, name)
  writeFileSync(file, JSON.stringify(value), 'utf-8')
  return file
}

function runAllowlistCheck(reportPath: string, manifestPath: string, expectedSkipped: number) {
  return spawnSync('bash', [ALLOWLIST_CHECK, reportPath, manifestPath, String(expectedSkipped)], {
    cwd: ROOT,
    encoding: 'utf-8',
  })
}

function reportWithSkipped(titles: string[]) {
  return {
    stats: { skipped: titles.length },
    suites: [
      {
        specs: titles.map((title) => ({
          title,
          tests: [{ status: 'skipped' }],
        })),
      },
    ],
  }
}

describe('empty skip allow-list (#299, #1719)', () => {
  it('accepts an empty allow-list', () => {
    expect(() => validateAllowList([])).not.toThrow()
  })

  it('no longer lists the four engine-specific preview rows or the WhatsApp lite-build row', () => {
    const listed = SKIP_ALLOWLIST.map((entry) => entry.test)
    for (const title of REMOVED_TITLES) {
      expect(listed, `SKIP_ALLOWLIST must not track "${title}"`).not.toContain(title)
    }
  })

  it('writes an empty allowlisted array in the skip manifest when the list is empty', () => {
    const manifest = writeSkipManifest()
    const listed = manifest.allowlisted.map((entry) => entry.test)
    for (const title of REMOVED_TITLES) {
      expect(listed, `manifest.allowlisted must not carry "${title}"`).not.toContain(title)
    }
    expect(manifest.unauthorized_skips).toEqual([])
  })

  it('softSkip for the WhatsApp lite-build precondition fails loudly as UNAUTHORIZED SKIP', () => {
    let skipCalled = false
    const fakeTest = {
      info: () => ({ title: WHATSAPP_TITLE }),
      skip: () => {
        skipCalled = true
      },
    }

    expect(() => softSkip(fakeTest, LITE_BUILD_REASON)).toThrow(
      /\[skip-tracking\] UNAUTHORIZED SKIP/,
    )
    expect(skipCalled, 'softSkip must not call test.skip() without an allow-list entry').toBe(false)

    const manifest = writeSkipManifest()
    expect(manifest.allowlisted.map((entry) => entry.test)).not.toContain(WHATSAPP_TITLE)
    expect(manifest.unauthorized_skips).toEqual([
      { test: WHATSAPP_TITLE, reason: LITE_BUILD_REASON },
    ])
  })

  it('rejects a skipped WhatsApp row against the manifest from the empty allow-list', () => {
    writeSkipManifest()
    const report = writeJson('report-whatsapp.json', reportWithSkipped([WHATSAPP_TITLE]))
    const result = runAllowlistCheck(
      report,
      process.env.OMNIPUS_SKIP_MANIFEST_PATH!,
      1,
    )
    expect(result.status, `stdout:\n${result.stdout}\nstderr:\n${result.stderr}`).toBe(1)
    expect(result.stderr).toContain(`UNAUTHORIZED — "${WHATSAPP_TITLE}"`)
  })

  it('accepts a Playwright report with no skipped tests when the allow-list is empty', () => {
    writeSkipManifest()
    const report = writeJson('report-clean.json', { stats: { skipped: 0 }, suites: [] })
    const result = runAllowlistCheck(
      report,
      process.env.OMNIPUS_SKIP_MANIFEST_PATH!,
      0,
    )
    expect(result.status, `stdout:\n${result.stdout}\nstderr:\n${result.stderr}`).toBe(0)
    expect(result.stdout).toContain('no skipped Playwright spec titles found')
  })
})
