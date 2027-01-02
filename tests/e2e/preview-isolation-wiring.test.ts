/**
 * preview-isolation-wiring.test.ts — RED test, ADR-094 TDD Plan order 29
 * (TestPreviewIsolationWiring, round-2 MAJ-007).
 *
 * Traces to: docs/internal/specs/adr-094-preview-isolation-spec.md, order 29
 * and the regression table's browser-matrix row: the new spec file
 * tests/e2e/preview-isolation-webserve.spec.ts is a member of BOTH
 * playwright.config.ts::ISOLATION_SPEC_FILES and the preview-isolation
 * shard's specs in tests/e2e/shards.json; fails CI when dropped from either
 * list.
 *
 * RED (current failure mode): the file is in NEITHER list — both membership
 * rows fail today.
 *
 * Runs under plain node (fs) — no browser, no gateway. Vitest picks it up
 * via the tests-glob include in vite.config.ts (see vite.config.ts).
 */

import { describe, expect, it } from 'vitest'
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const ROOT = resolve(__dirname, '..', '..')
const SPEC = 'tests/e2e/preview-isolation-webserve.spec.ts'

const configText = readFileSync(resolve(ROOT, 'playwright.config.ts'), 'utf-8')
const shardsText = readFileSync(resolve(ROOT, 'tests/e2e/shards.json'), 'utf-8')

describe('preview-isolation-webserve.spec.ts E2E wiring (order 29, MAJ-007)', () => {
  it('is a member of playwright.config.ts ISOLATION_SPEC_FILES', () => {
    // Parse the ISOLATION_SPEC_FILES literal out of the config source rather
    // than importing playwright.config.ts (importing would execute
    // defineConfig and drag the whole config surface into a unit test).
    const match = configText.match(
      /const ISOLATION_SPEC_FILES[^=]*=\s*\[([^\]]*)\]/,
    )
    expect(match, 'ISOLATION_SPEC_FILES literal must exist in playwright.config.ts').not.toBeNull()
    // The array literal carries line comments between its entries, so strip
    // `//`-comments BEFORE splitting on commas — otherwise comment fragments
    // masquerade as list members (found when the row was re-run after the
    // spec file landed; the naive parse produced 10 phantom entries).
    const listed = (match![1] ?? '')
      .split('\n')
      .map((line) => line.replace(/\/\/.*$/, ''))
      .join('\n')
      .split(',')
      .map((s) => s.trim().replace(/^['"]|['"]$/g, ''))
      .filter(Boolean)
    expect(listed).toContain(SPEC)
  })

  it('is a member of the preview-isolation shard specs in tests/e2e/shards.json', () => {
    const shards = JSON.parse(shardsText) as {
      shards: Array<{ group: string; specs: string[] }>
    }
    const shard = shards.shards.find((s) => s.group === 'preview-isolation')
    expect(shard, 'preview-isolation shard must exist').toBeDefined()
    expect(shard!.specs).toContain(SPEC)
  })

  it('guard: the spec file EXISTS on disk at the wired path', () => {
    // If someone deletes the spec while leaving the lists intact, the
    // shard checker's dead-reference error is the only tripwire — this row
    // makes the breakage loud in unit CI too.
    expect(() => readFileSync(resolve(ROOT, SPEC))).not.toThrow()
  })
})

/**
 * Order 24's engine-specific rows are selected by Playwright project settings
 * (a tag on each test plus grepInvert on the isolation projects in
 * playwright.config.ts), never by an inline test.skip. On Linux, WebKit
 * resolves *.localhost through the system resolver, so a Mode 1 pass there
 * says nothing about Safari; FR-024 gives WebKit the fallback link.
 *
 * This checks Playwright's own selection (--list), not a re-implementation of
 * the matching rules: it fails if any of the four rows loses its project, is
 * selected by the wrong browser, or if another row in the file stops being
 * selected by one of the three isolation projects.
 */
describe('order 24 engine-specific rows are selected only in their own browsers (#1719)', () => {
  const PLAYWRIGHT_BIN = resolve(ROOT, 'node_modules', '.bin', 'playwright')
  const CHROMIUM_FIREFOX_ROWS = [
    'S-2.1: Mode 1 (Chromium/Firefox) — the label URL opens the agent-built app with working storage',
    'S-2.2: Mode 1 (Chromium/Firefox) — the three real controls hold in a real browser',
    'S-8.1 (Chromium/Firefox): a saved serve_web result carrying isolated_url renders the Mode 1 link',
  ]
  const WEBKIT_ONLY_ROW =
    'S-8.1 (WebKit pin): the same saved serve_web result renders the Mode 2 fallback link'
  const ISOLATION_PROJECTS = ['isolation-chromium', 'isolation-firefox', 'isolation-webkit']

  function listedTitlesByProject(): Map<string, string[]> {
    const result = spawnSync(PLAYWRIGHT_BIN, ['test', '--list', SPEC], {
      cwd: ROOT,
      encoding: 'utf-8',
      timeout: 60_000,
    })
    expect(result.error, `failed to launch ${PLAYWRIGHT_BIN}: ${String(result.error)}`).toBeUndefined()
    expect(result.status, `playwright --list failed:\n${result.stderr}`).toBe(0)
    const byProject = new Map<string, string[]>()
    for (const line of (result.stdout ?? '').split('\n')) {
      const match = line.match(/^\s+\[([^\]]+)\] › [^›]+ › (.*)$/)
      if (!match) continue
      const project = match[1]
      const tail = match[2].split(' › ').at(-1)!
      // Tags are appended to the displayed title; they are not part of the test title.
      const title = tail.replace(/(\s+@[^\s]+)+$/, '').trim()
      const titles = byProject.get(project) ?? []
      titles.push(title)
      byProject.set(project, titles)
    }
    return byProject
  }

  const listed = listedTitlesByProject()

  it('lists the spec under the three isolation projects and no other project', () => {
    expect([...listed.keys()].sort()).toEqual([...ISOLATION_PROJECTS].sort())
  })

  it('selects these rows by project settings, never an inline test.skip', () => {
    const specText = readFileSync(resolve(ROOT, SPEC), 'utf-8')
    expect(specText, 'no inline test.skip(browserName ...) may remain in the spec').not.toMatch(
      /test\.skip\(\s*browserName/,
    )
  })

  it('Chromium and Firefox select all three Chromium/Firefox rows and never the WebKit pin', () => {
    for (const project of ['isolation-chromium', 'isolation-firefox']) {
      const titles = listed.get(project) ?? []
      for (const title of CHROMIUM_FIREFOX_ROWS) {
        expect(titles, `${project} must start "${title}"`).toContain(title)
      }
      expect(titles, `${project} must not start the WebKit-only row "${WEBKIT_ONLY_ROW}"`).not.toContain(
        WEBKIT_ONLY_ROW,
      )
    }
  })

  it('WebKit selects the WebKit pin and none of the Chromium/Firefox rows', () => {
    const titles = listed.get('isolation-webkit') ?? []
    expect(titles, `isolation-webkit must start "${WEBKIT_ONLY_ROW}"`).toContain(WEBKIT_ONLY_ROW)
    for (const title of CHROMIUM_FIREFOX_ROWS) {
      expect(titles, `isolation-webkit must not start "${title}"`).not.toContain(title)
    }
  })

  it('every other test in the spec still starts in all three isolation projects', () => {
    const engineSpecific = new Set([...CHROMIUM_FIREFOX_ROWS, WEBKIT_ONLY_ROW])
    const allTitles = new Set([...listed.values()].flat())
    const declaredTests = [...readFileSync(resolve(ROOT, SPEC), 'utf-8').matchAll(/^\s*test\(\s*/gm)].length
    expect(
      allTitles.size,
      'every declared test in the spec must still be selected by at least one isolation project',
    ).toBe(declaredTests)
    const otherTitles = [...allTitles].filter((title) => !engineSpecific.has(title)).sort()
    expect(otherTitles.length, 'the spec must still contain non-engine-specific tests').toBeGreaterThan(0)
    for (const project of ISOLATION_PROJECTS) {
      const titles = (listed.get(project) ?? []).filter((title) => !engineSpecific.has(title)).sort()
      expect(titles, `${project} must start every non-engine-specific test`).toEqual(otherTitles)
    }
  })
})
