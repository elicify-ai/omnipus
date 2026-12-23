/**
 * RED e2e for the Library search filters (epic #2205, T-E-01..04).
 * Spec: docs/internal/specs/library-search-2205-spec.md — test-plan rows
 * T-E-01..T-E-04; datasets DS-1 (16.3); decisions D-1..D-7, D-12, D-15.
 *
 * NOT RUN by the test author (RED phase): a run needs a built omnipus binary
 * and, per the hands-on pipeline, the real-browser lane runs on the exact cut
 * commit. Following the library-active-workspace.spec.ts precedent, every
 * assertion here is UNVERIFIED until CI (or the hands-on lane) runs this spec.
 *
 * Oracles (all spec rows, none derived from code):
 *   T-E-01 / BS-1+BS-2 — DS-1 folder: "report" + Spreadsheets lists exactly
 *     report-q3.xlsx and report.csv, and the summary line names Spreadsheets;
 *     with an empty box, PDFs lists exactly B.PDF and a.pdf regardless of
 *     letter case. (DS-1 names carry the dataset's k- prefix on disk.)
 *   T-E-02 / BS-8+BS-16 — a size preset and a past modified range each list
 *     exactly the files within the bounds (inclusive binary units; modified
 *     from = on-or-after the From day, before = strictly before the day
 *     after To).
 *   T-E-03 / BS-11+BS-12 — Created: Today lists the three new files WITH
 *     their creation dates, but ONLY on a disk that keeps birth times:
 *     before any product assertion the harness takes an INDEPENDENT
 *     birth-time receipt from the runner's own stat tool (never through the
 *     product), checks its "unknown" output, and the receipt alone selects
 *     the expected branch.
 *   T-E-04 / BS-27+BS-47 — filters alone (empty box, PDFs) list B.PDF, a.pdf
 *     in path order with folders never listed; a filter combination with no
 *     matches shows the exact empty sentence and Clear filters, which
 *     restores the folder listing.
 *
 * Test notes: the workspace is created with a team so the setup offer
 * (FR-047) does not run and no provider call is made (the library-active-
 * workspace precedent); DS-1 files are seeded directly into the workspace's
 * work tree on the gateway's own disk.
 */
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { expect } from '@playwright/test';
import type { Page } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { GatewayProcess } from './fixtures/gateway-process';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { AgentCreateRequestMain, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types';
import { Agent, Workspace } from '../../src/lib/api/generated/schemas';

test.use({ storageState: { cookies: [], origins: [] } });
test.setTimeout(240_000);

/** DS-1 (16.3): every name prefixed k- on disk; the `pdfs.pdf/inner.txt`
 *  row is a DIRECTORY named pdfs.pdf containing inner.txt (BS-2 Documents). */
const DS1_FILES: Record<string, string> = {
  'k-a.pdf': 'pdf a',
  'k-B.PDF': 'pdf B',
  'k-photo.JPG': 'jpeg',
  'k-shot.png': 'png',
  'k-report-q3.xlsx': 'sheet q3',
  'k-report.csv': 'sheet csv',
  'k-deck.Pptx': 'slides',
  'k-report.md': 'md report',
  'k-letter.docx': 'docx',
  'k-main.go': 'package main',
  'k-conf.YAML': 'key: value',
  'k-clip.mp4': 'video',
  'k-README': 'readme',
  'k-archive.tar.gz': 'tar',
  'k-pdfs.pdf/inner.txt': 'inner',
};

async function createWorkspaceWithTeam(gw: GatewayProcess, name: string) {
  const memberResult = await gw.apiFetch('POST', '/api/v1/agents', {
    type: 'Main', name: `${name} team`, soul: 'Team member of this workspace.',
    ...e2eAgentModelFields('mock'),
  } satisfies AgentCreateRequestMain);
  expect(memberResult.ok, memberResult.raw).toBe(true);
  const member = Agent.parse(memberResult.body);
  const result = await gw.apiFetch('POST', '/api/v1/workspaces', { name, core_team: [member.id] } satisfies WorkspaceCreateRequest);
  expect(result.ok, result.raw).toBe(true);
  return Workspace.parse(result.body);
}

function seedFiles(gw: GatewayProcess, wsId: string, files: Record<string, string>): string {
  const work = path.join(gw.homeDir, 'workspaces', wsId, 'work');
  for (const [rel, body] of Object.entries(files)) {
    const filePath = path.join(work, rel);
    fs.mkdirSync(path.dirname(filePath), { recursive: true });
    fs.writeFileSync(filePath, body);
  }
  return work;
}

async function login(page: Page, gw: GatewayProcess, wsId: string) {
  await page.goto(`${gw.baseURL}/#/library?${new URLSearchParams({ workspace: wsId }).toString()}`);
  await expect(page.locator('#login-username')).toBeVisible();
  await page.locator('#login-username').pressSequentially(gw.adminUsername);
  await page.locator('#login-password').pressSequentially(gw.adminPassword);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.locator('#login-username')).toBeHidden();
}

/** The DS-1 hit basenames currently listed, in rendered order. The path is
 *  read from the row's TITLE span only — the first child span of the row
 *  button (icon renders no text, path follows it). The row also carries a
 *  metadata block (size/dates) below that span; whole-row text would glue
 *  metadata onto every name and the exact seeded-path checks below would
 *  reject correct results. */
async function listedHitNames(page: Page): Promise<string[]> {
  const rows = page.locator('[data-testid="library-search-results"] [data-testid="file-search-name-hit"]');
  const titles = await rows.locator('> span:first-child').allTextContents();
  return titles.map((t) => t.trim());
}

/** Drives the kit DatePicker the way a person does (the labelled element is
 *  a button that opens the calendar; section 12): step the calendar to the
 *  date's month, click the day cell. */
async function pickDay(page: Page, label: string, isoDate: string) {
  await page.getByLabel(label).click();
  const [y, m] = isoDate.split('-').map(Number);
  const now = new Date();
  const diff = (y - now.getFullYear()) * 12 + (m - 1 - now.getMonth());
  const nav = diff >= 0 ? /go to the next month/i : /go to the previous month/i;
  for (let i = 0; i < Math.abs(diff); i++) await page.getByRole('button', { name: nav }).click();
  await page.locator(`[data-day="${isoDate}"] button`).click();
}

test('T-E-01: type filter with words and per-type sets, letter case ignored (BS-1, BS-2)', async ({ page }) => {
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ adminUsername: 'filters-te01' });
    const ws = await createWorkspaceWithTeam(gw, 'Filters TE01');
    seedFiles(gw, ws.id, DS1_FILES);
    await login(page, gw, ws.id);

    // BS-1: words "report" + Spreadsheets → exactly the two spreadsheets.
    await page.getByTestId('library-search-input').fill('report');
    await page.getByRole('button', { name: 'Type filter: any type' }).click();
    await page.getByRole('menuitemcheckbox', { name: 'Spreadsheets' }).click();
    await page.keyboard.press('Escape');
    // The summary names the types and describes the DISPLAYED response's
    // request (BS-5's composition, D-18) — asserting it before sampling the
    // names proves the rows come from THIS search, not a stale one.
    await expect(page.getByTestId('library-search-mode')).toHaveText(
      /Searching “report” under .*— Spreadsheets\. Only files are shown\./,
    );
    const rows = page.locator('[data-testid="library-search-results"] [data-testid="file-search-name-hit"]');
    await expect(rows).toHaveCount(2);
    const withWords = await listedHitNames(page);
    expect(new Set(withWords)).toEqual(new Set(['k-report-q3.xlsx', 'k-report.csv']));

    // BS-2 (PDFs): empty box + PDFs → B.PDF, a.pdf — letter case ignored.
    await page.getByTestId('library-search-input').fill('');
    await page.getByRole('button', { name: 'Type filter: Spreadsheets' }).click();
    await page.getByRole('menuitemcheckbox', { name: 'Spreadsheets' }).click();
    await page.getByRole('menuitemcheckbox', { name: 'PDFs' }).click();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('library-search-mode')).toHaveText(/PDFs/);
    // CR-03's family: the summary can render before the replacement
    // response lands, and the previous leg ALSO rendered exactly 2 rows — a
    // count alone cannot tell stale from fresh. Wait for a row only the new
    // response can contain before sampling names.
    await expect(rows.filter({ hasText: 'k-B.PDF' })).toHaveCount(1);
    await expect(rows).toHaveCount(2);
    const pdfsOnly = await listedHitNames(page);
    expect(new Set(pdfsOnly)).toEqual(new Set(['k-B.PDF', 'k-a.pdf']));
  } finally {
    await gw?.stop();
  }
});

test('T-E-02: size preset and a past modified range (BS-8, BS-16)', async ({ page }) => {
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ adminUsername: 'filters-te02' });
    const ws = await createWorkspaceWithTeam(gw, 'Filters TE02');
    const work = seedFiles(gw, ws.id, DS1_FILES);
    // Size: DS-1 files are all tiny; add one over the preset's bound
    // (binary units: 100 KB = 102,400 bytes; this file is 200 KB).
    fs.writeFileSync(path.join(work, 'big.bin'), Buffer.alloc(200 * 1024, 0));
    // Modified: exactly one file modified in 2020; everything else now.
    // (December 2020 keeps the whole custom range inside one calendar month,
    // so both DatePicker picks step the same month.)
    const oldFile = path.join(work, 'k-report.csv');
    fs.utimesSync(oldFile, new Date('2020-12-15T12:00:00'), new Date('2020-12-15T12:00:00'));
    await login(page, gw, ws.id);

    // BS-16: "under 100 KB" keeps every DS-1 file and excludes big.bin.
    const rows = page.locator('[data-testid="library-search-results"] [data-testid="file-search-name-hit"]');
    await page.getByRole('button', { name: 'Size filter: any size' }).click();
    // Section 12: the kit FilterMenu renders single-choice items as menuitem.
    await page.getByRole('menuitem', { name: 'Under 100 KB' }).click();
    // The summary line describes the DISPLAYED response's request (D-18),
    // so it proves the rows below come from the size-filtered search. The
    // SUMMARY phrase is the lowercase wording SIZE_PHRASES supplies
    // (fileSearchFilters.ts); the MENU label above is title-case — both
    // spellings are asserted for what they are.
    await expect(page.getByTestId('library-search-mode')).toHaveText(/under 100 KB/);
    // CR-03: the summary can appear before the first response's rows do, so
    // sampling names right after the summary wait can read an empty (or
    // stale) list and reject correct behaviour. Wait for the expected rows —
    // every seeded DS-1 file, all tiny, big.bin excluded (the count derives
    // from the fixture itself) — BEFORE sampling names.
    await expect(rows).toHaveCount(Object.keys(DS1_FILES).length);
    const under100k = await listedHitNames(page);
    expect(under100k).not.toContain('big.bin');
    expect(under100k).toContain('k-a.pdf');

    // BS-8: a past modified range (custom) lists exactly the one 2020 file.
    await page.getByRole('button', { name: /Modified filter:/ }).click();
    await page.getByRole('menuitem', { name: /Custom range/ }).click();
    // The labelled elements are kit DatePicker trigger buttons; the range is
    // driven through the calendar the way a person does.
    await pickDay(page, 'Modified from', '2020-12-01');
    await pickDay(page, 'Modified to', '2020-12-31');
    await page.getByRole('button', { name: 'Apply' }).click();
    await expect(page.getByTestId('library-search-mode')).toHaveText(/modified from .*2020/);
    // CR-03 again, second leg: the prior leg rendered 15 rows, so the count
    // wait below can only be satisfied by the replacement response — then
    // the sample is safe.
    await expect(rows).toHaveCount(1);
    const pastOnly = await listedHitNames(page);
    expect(new Set(pastOnly)).toEqual(new Set(['k-report.csv']));
  } finally {
    await gw?.stop();
  }
});

test('T-E-03: Created Today with an independent birth-time receipt selecting the branch (BS-11, BS-12)', async ({ page }) => {
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ adminUsername: 'filters-te03' });
    const ws = await createWorkspaceWithTeam(gw, 'Filters TE03');
    // BS-11's given: three new files.
    const threeFiles: Record<string, string> = {
      'new-1.txt': 'one',
      'new-2.txt': 'two',
      'new-3.md': 'three',
    };
    const work = seedFiles(gw, ws.id, threeFiles);

    // The INDEPENDENT receipt: the runner's own stat tool, outside the
    // product, on a file just created here. "0" (Linux %W) and "0" (macOS
    // %B birth seconds) are the classic "this disk keeps no birth time"
    // answers — checked first, and the receipt ALONE decides which branch
    // the product assertion expects.
    const probeFile = path.join(work, 'new-1.txt');
    const statFlag = process.platform === 'darwin' ? '-f' : '-c';
    const birthFormat = process.platform === 'darwin' ? '%B' : '%W';
    // A probe FAILURE or malformed output is an INCONCLUSIVE harness result,
    // never "this disk keeps no birth times": if the product also reported
    // every creation date unknown, the unsupported branch would swallow both
    // the broken probe and a product regression. Fail the harness loudly.
    let receipt: string;
    try {
      receipt = execFileSync('stat', [statFlag, birthFormat, probeFile]).toString().trim();
    } catch (err) {
      throw new Error(
        `birth-time probe failed on this runner; the expected branch cannot be selected: ${String(err)}`,
        { cause: err },
      );
    }
    if (!/^\d+$/.test(receipt)) {
      throw new Error(`birth-time probe returned malformed output (${JSON.stringify(receipt)})`);
    }
    const diskKeepsBirthTimes = receipt !== '0';

    await login(page, gw, ws.id);
    await page.getByRole('button', { name: 'Created filter: any time' }).click();
    await page.getByRole('menuitem', { name: 'Today' }).click();

    if (diskKeepsBirthTimes) {
      // BS-11: the three files are listed, each WITH its creation date —
      // the "Created <day>" text on the row is part of the contract, not
      // optional decoration. en-US keeps the expected day string stable.
      const rows = page.locator('[data-testid="library-search-results"] [data-testid="file-search-name-hit"]');
      const createdDay = new Date().toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
      await expect(rows).toHaveCount(3);
      await expect(page.getByTestId('library-search-files-no-created-date')).toHaveCount(0);
      for (const name of ['new-1.txt', 'new-2.txt', 'new-3.md']) {
        const row = rows.filter({ hasText: name });
        await expect(row).toHaveText(new RegExp(`Created ${createdDay.replace(' ', '\\s')}`));
      }
    } else {
      // BS-12: this disk keeps no creation dates — nothing is listed and
      // the exact left-out line names every candidate (D-15: 3 candidates).
      await expect(page.getByTestId('library-search-files-no-created-date')).toHaveText(
        '3 files have no creation date and were left out.',
      );
      await expect(page.locator('[data-testid="library-search-results"]')).toHaveCount(0);
    }
  } finally {
    await gw?.stop();
  }
});

test('T-E-04: filters alone list PDFs in path order; empty state and Clear filters (BS-27, BS-47)', async ({ page }) => {
  let gw: GatewayProcess | undefined;
  try {
    gw = await GatewayProcess.start({ adminUsername: 'filters-te04' });
    const ws = await createWorkspaceWithTeam(gw, 'Filters TE04');
    seedFiles(gw, ws.id, DS1_FILES);
    await login(page, gw, ws.id);

    // BS-27: empty box + PDFs → B.PDF, a.pdf in path order; the directory
    // entry (k-pdfs.pdf) is never listed (D-5).
    await page.getByRole('button', { name: 'Type filter: any type' }).click();
    await page.getByRole('menuitemcheckbox', { name: 'PDFs' }).click();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('library-search-mode')).toHaveText(/PDFs/);
    const rows = page.locator('[data-testid="library-search-results"] [data-testid="file-search-name-hit"]');
    await expect(rows).toHaveCount(2);
    expect(await listedHitNames(page)).toEqual(['k-B.PDF', 'k-a.pdf']);

    // BS-47: adding a filter with no matches shows the exact sentence and
    // Clear filters; clearing restores the folder listing.
    await page.getByRole('button', { name: 'Size filter: any size' }).click();
    await page.getByRole('menuitem', { name: '100 MB and up' }).click();
    await expect(page.getByText('No files under “the workspace root” match these filters.')).toBeVisible();
    await page.getByRole('button', { name: 'Clear filters' }).click();
    await expect(page.getByTestId('library-search-input')).toHaveValue('');
    // BS-47's restored listing, asserted on the REAL explorer's own markers
    // (the old `file-tree` testid exists only in vitest stubs, never in the
    // app). The search panel (library-search-results,
    // LibrarySearchBar.tsx::file search results list) is gone, and the
    // folder's own rows are back (library-row-<path>,
    // LibraryEntryRow.tsx::LibraryEntryRow). The DIRECTORY row k-pdfs.pdf is
    // the sharpest proof of restoration: search never lists folders (D-5),
    // so only the folder listing can show it.
    await expect(page.locator('[data-testid="library-search-results"]')).toHaveCount(0);
    await expect(page.getByTestId('library-row-k-pdfs.pdf')).toBeVisible();
    await expect(page.getByTestId('library-row-k-a.pdf')).toBeVisible();
  } finally {
    await gw?.stop();
  }
});
