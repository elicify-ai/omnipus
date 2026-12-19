// officePreviewDependencies.test.ts — the dependency/licence policy pins for
// Office preview #2054 stage 1, lane A (spec parts W, P, X; chief's rulings).
//
// Oracles (never the implementation):
//   - W-2 (Word test-plan row 2): docx-preview is "pinned to one exact
//     version (no range)"; jszip is taken under its MIT option and the
//     licence note records Apache-2.0 (docx-preview) + the MIT choice.
//   - P-13 / chief ruling 12: @aiden0z/pptx-renderer is pinned to 1.4.0
//     EXACTLY ("Pin 1.4.0 exactly. Re-measure the PowerPoint chunk size at
//     the gate"); echarts Apache-2.0; jszip counted only via MIT; pdfjs-dist
//     is NOT re-pinned (already 6.2.108, satisfies the renderer's peer range).
//   - X-4: react-xlsx-viewer 1.0.0, javascript-excel 2.6.0 pinned EXPLICITLY
//     (not via the viewer's ^2.0.0 range), fast-formula-parser 1.0.19 — the
//     exact-pin precedent in this repo is pdfjs-dist "6.2.108".
//   - brief-dev-common.md: licence notices go into NOTICE (root).
//
// The versions read from package.json/package-lock.json on disk are the REAL
// artefacts the policy applies to — no mock anywhere in this file.
//
// RED reason (baseline f5fa94e1d): none of the five packages is in
// package.json yet, so every pin assertion fails on the missing key until
// A1's first commit lands the pins.

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

// vitest runs from the repo root (npm scripts do; CI does), and jsdom's
// import.meta.url is not a file: URL — so the repo root is process.cwd().
const REPO_ROOT = `${resolve(process.cwd())}/`
const pkg = JSON.parse(readFileSync(`${REPO_ROOT}package.json`, 'utf8')) as {
  dependencies?: Record<string, string>
  devDependencies?: Record<string, string>
}
const lock = JSON.parse(readFileSync(`${REPO_ROOT}package-lock.json`, 'utf8')) as {
  packages?: Record<string, { dev?: boolean; optional?: boolean }>
}
const notice = readFileSync(`${REPO_ROOT}NOTICE`, 'utf8')

// Runtime dependencies, never devDependencies: these ship in the SPA bundle.
const deps = pkg.dependencies ?? {}

function assertExactPin(name: string, expected?: string): void {
  const version = deps[name]
  expect(version, `${name} must be a RUNTIME dependency (dependencies), got nothing`).toBeTruthy()
  expect(
    pkg.devDependencies?.[name],
    `${name} must not also sit in devDependencies — it ships in the bundle`,
  ).toBeUndefined()
  expect(version, `${name} must be a concrete semver`).toMatch(/^\d+\.\d+\.\d+$/)
  expect(
    /^[~^><*]/.test(version) || version.includes('x'),
    `${name} must be pinned exactly (no range): got "${version}" — spec requires one exact version, no range`,
  ).toBe(false)
  if (expected !== undefined) {
    expect(version, `${name} must be pinned to exactly ${expected}`).toBe(expected)
  }
}

describe('Office preview #2054 — the five new packages are exact-pinned runtime dependencies', () => {
  it('docx-preview is pinned to one exact version, no range (W-2)', () => {
    // The spec fixes exactness, not the number ("current npm release 0.4.1"
    // was a point-in-time observation; the pin is A1's implementation choice).
    assertExactPin('docx-preview')
  })

  it('@aiden0z/pptx-renderer is pinned to exactly 1.4.0 (P-13, chief ruling 12)', () => {
    assertExactPin('@aiden0z/pptx-renderer', '1.4.0')
  })

  it('react-xlsx-viewer is pinned to exactly 1.0.0 (X-4)', () => {
    assertExactPin('react-xlsx-viewer', '1.0.0')
  })

  it('javascript-excel is pinned EXPLICITLY to exactly 2.6.0, not via the viewer range (X-4)', () => {
    // X-4's point: the viewer declares javascript-excel ^2.0.0; the repo must
    // carry its OWN exact pin so the tree cannot drift under a caret.
    assertExactPin('javascript-excel', '2.6.0')
  })

  it('fast-formula-parser is pinned to exactly 1.0.19 (X-4)', () => {
    assertExactPin('fast-formula-parser', '1.0.19')
  })

  it('pdfjs-dist stays at the existing exact pin 6.2.108 (P-13: nothing new to install for it)', () => {
    // Regression guard: the pptx renderer's peer (pdfjs-dist >=5 <7) is
    // satisfied by the existing dependency; a bump here would be an
    // undeclared change riding the Office landing.
    expect(deps['pdfjs-dist'], 'pdfjs-dist is a runtime dependency today').toBe('6.2.108')
  })

  it('jszip is installed as a real runtime package (W-2: taken under the MIT option)', () => {
    // jszip arrives transitively (docx-preview, @aiden0z/pptx-renderer); the
    // lock file is the proof it is in the installed tree, as a runtime
    // package (not dev/optional).
    const entry = lock.packages?.['node_modules/jszip']
    expect(entry, 'package-lock.json must contain node_modules/jszip (npm i has run with the new pins)').toBeTruthy()
    // npm omits falsy lock fields: `dev`/`optional` read undefined for a
    // runtime install, which is the expected shape — assert "not set truthy".
    expect(entry?.dev ?? false, 'jszip must be a runtime install, not a devDependency').toBe(false)
    expect(entry?.optional ?? false, 'jszip must not be an optional skip').toBe(false)
  })
})

describe('Office preview #2054 — the licence note records the permissive choices (W-2, P-13, X-16)', () => {
  // The permissive options the spec takes, verbatim from the spec parts:
  //   jszip is dual "(MIT OR GPL-3.0-or-later)" — we take MIT (W-2, P-13).
  //   docx-preview and echarts are Apache-2.0; @aiden0z/pptx-renderer
  //   Apache-2.0; the three Excel packages MIT (X-16 table).
  it('NOTICE records docx-preview under Apache-2.0', () => {
    expect(notice, 'NOTICE must name docx-preview').toMatch(/docx-preview/i)
    expect(notice, 'NOTICE must record the Apache-2.0 licence choice for docx-preview (W-2)').toMatch(/apache/i)
  })

  it('NOTICE records jszip taken under the MIT option, not GPL (W-2: "we take MIT and record that choice")', () => {
    expect(notice, 'NOTICE must name jszip').toMatch(/jszip/i)
    expect(notice, 'NOTICE must record the MIT choice for jszip').toMatch(/\bMIT\b/)
  })

  it('NOTICE records the pptx renderer and echarts (P-13)', () => {
    expect(notice, 'NOTICE must name @aiden0z/pptx-renderer').toMatch(/pptx-renderer/i)
    expect(notice, 'NOTICE must name echarts (Apache-2.0)').toMatch(/echarts/i)
  })

  it('NOTICE records the three Excel packages (X-16, including the jstat npm-field quirk)', () => {
    expect(notice, 'NOTICE must name react-xlsx-viewer').toMatch(/react-xlsx-viewer/i)
    expect(notice, 'NOTICE must name javascript-excel').toMatch(/javascript-excel/i)
    expect(notice, 'NOTICE must name fast-formula-parser').toMatch(/fast-formula-parser/i)
    // X-16: jstat's npm manifest omits the licence field; the check reads the
    // repo licence (MIT). The note must carry it so the audit can close.
    expect(notice, 'NOTICE must name jstat with its repo licence (MIT)').toMatch(/jstat/i)
  })
})
