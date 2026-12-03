/**
 * export-import-base.spec.ts — BASE-T26 e2e half (spec-base.md r3 BASE-17/
 * BASE-18, Part 3 "Steps, address and state" and "Backup and Restore").
 *
 * ONE flow over the base landing's reachable new surfaces: Settings →
 * Data & retention → "Back up everything" (the new navigating button, T19)
 * lands on the export wizard at /export-import?wizard=export&step=choose&
 * scope=everything; the Everything review shows this run's seeded agent;
 * a real download; the bundle imports back through file → checking →
 * preview → confirm → result as "(imported)"; the mode step's address
 * stays ABSENT when the preview has no target rows (its conditional rule).
 * axe serious/critical check on the scope-bearing landing and each reached
 * step (b1.spec.ts precedent).
 *
 * Not drivable here, by design: the mode step's CONTENT (a preview with
 * target_id/target_choices rows) needs a target-bearing import — B8's
 * replace/merge picker — and the outcome-unknown screen needs a lost
 * answer; both stay with the mode/outcome component tests
 * (base-states.test.tsx, base-outcome-unknown.test.tsx) and the hands-on
 * UAT rows (reported to the lead).
 *
 * RED: neither the backup buttons nor the scope/mode addresses exist yet —
 * the flow fails at the first missing surface, which is the right reason.
 *
 * Harness mirrors export-import-b1.spec.ts exactly: shared gateway with the
 * pre-authenticated storageState, seeding through the API, ownership
 * bookkeeping captured from the apply response, cleanup in a finally that
 * always runs, the wizard riding runWithBypassOffForPersonSession (the
 * packages routes 503 under dev_mode_bypass).
 */
import { test, expect, type Page } from '@playwright/test';
import { expectA11yClean } from './fixtures/a11y';
import { closeSidebar, openSidebar } from './fixtures/selectors';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { runWithBypassOffForPersonSession } from './fixtures/stub-external-cli';
import { existsSync, readFileSync, statSync, unlinkSync } from 'node:fs';
import path from 'node:path';

const baseURL = process.env.OMNIPUS_URL || 'http://localhost:6060';

const AUTH_FILE = process.env.OMNIPUS_AUTH_FILE
  ? path.resolve(process.env.OMNIPUS_AUTH_FILE)
  : path.join(path.dirname(new URL(import.meta.url).pathname), 'fixtures/.auth/admin.json');

function getStoredAuthToken(): string | null {
  if (!existsSync(AUTH_FILE)) return null;
  try {
    const raw = readFileSync(AUTH_FILE, 'utf-8');
    const state = JSON.parse(raw) as {
      origins?: Array<{ origin: string; localStorage?: Array<{ name: string; value: string }> }>;
    };
    for (const origin of state.origins ?? []) {
      for (const item of origin.localStorage ?? []) {
        if (item.name === 'omnipus_auth_token') return item.value;
      }
    }
  } catch {
    // Auth file may not exist on first run
  }
  return null;
}

async function apiHeaders(page: Page): Promise<Record<string, string>> {
  const token = getStoredAuthToken();
  const cookies = await page.context().cookies();
  const csrf = cookies.find((c) => c.name === '__Host-csrf' || c.name === 'csrf')?.value ?? null;
  return {
    'Content-Type': 'application/json',
    ...(token ? { Authorization: `Bearer ${token}` } : {}),
    ...(csrf ? { 'X-CSRF-Token': csrf } : {}),
  };
}

test.describe.configure({ retries: 0 });
test.setTimeout(180_000);

test('BASE end to end: Back up everything → the Everything export → import it back', async ({ page }) => {
  const AGENT_NAME = `Writer Base ${Date.now().toString(36)}`;
  const IMPORTED_NAME = new RegExp(`${AGENT_NAME} \\(imported( \\d+)?\\)`);
  let savedPath: string | null = null;
  const createdIds = new Set<string>();
  const problems: string[] = [];
  let flowError: unknown = null;

  // Ownership capture (b1 CHECK 3 W03/N05): every agent id an apply response
  // creates is taken from the apply RESPONSE at the request/response
  // boundary — before any later UI assertion can fail — so the finally
  // block always owns and deletes exactly what this run created.
  page.on('response', async (response) => {
    if (!/\/api\/v1\/packages\/import\/[^/]+\/apply/.test(response.url())) return;
    if (response.request().method() !== 'POST') return;
    try {
      const body = (await response.json()) as {
        items?: Array<{ new_id?: string; id?: string }>;
      };
      for (const item of body.items ?? []) {
        const id = item.new_id ?? item.id;
        if (typeof id === 'string' && id) createdIds.add(id);
      }
    } catch {
      // a non-JSON apply answer (a refusal) creates nothing
    }
  });

  await runWithBypassOffForPersonSession(page, async () => {
    try {
      // ── Seed one exportable custom agent through the API. ──
      const soulText =
        'You are the base-lane bundle writer. You turn short outlines into polished text and nothing else. '.repeat(40);
      const created = await page.request.post(`${baseURL}/api/v1/agents`, {
        headers: await apiHeaders(page),
        data: {
          type: 'Main',
          name: AGENT_NAME,
          soul: soulText,
          description: 'Seeded for the export/import base end-to-end row',
          ...e2eAgentModelFields('live'),
        },
      });
      expect(created.status(), await created.text()).toBe(201);
      const seededAgentId = ((await created.json()) as { id: string }).id;
      expect(seededAgentId, 'the seeded agent id is retained for the cleanup').toBeTruthy();
      createdIds.add(seededAgentId);

      // ── The backup button (T19/BASE-18) opens the Everything export. ──
      await page.goto('/');
      await expect(page.getByTestId('workspace-top-bar')).toBeVisible({ timeout: 20_000 });
      await page.goto(`${baseURL}/settings`);
      await expect(page.getByRole('heading', { name: /settings/i })).toBeVisible({ timeout: 20_000 });
      // The Data & retention section (Settings redesign): open its row.
      await page.getByRole('button', { name: /data.*retention/i }).first().click();
      const backupButton = page.getByRole('button', { name: 'Back up everything' });
      await expect(backupButton, 'BLOCKED RED (BASE-18): the backup button in DataSection').toBeVisible();
      await backupButton.click();
      // The spec's exact address: choose step with the everything scope.
      await expect(page).toHaveURL(/wizard=export&step=choose&scope=everything/);

      // ── The Everything review names this run's seeded agent. ──
      await page.getByRole('button', { name: /review/i }).click();
      await expect(page.getByText('Left out')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByText(AGENT_NAME), 'the Everything review carries the seeded agent').toBeVisible();
      await expectA11yClean(page);

      // ── A real download. ──
      const downloadPromise = page.waitForEvent('download', { timeout: 30_000 });
      await page.getByRole('button', { name: 'Download' }).click();
      const download = await downloadPromise;
      savedPath = await download.path();
      // The Everything bundle's file name is the server's choice; the flow
      // pins only that a real non-empty .omnpkg arrived.
      expect(download.suggestedFilename()).toMatch(/\.omnpkg$/);
      expect(statSync(savedPath!).size, 'the downloaded bundle is not empty').toBeGreaterThan(0);
      await expectA11yClean(page);

      // ── Import the bundle back (a name clash is expected). ──
      await page.getByRole('button', { name: 'Done' }).click();
      await page.getByRole('button', { name: 'Start import' }).click();
      await expect(page.getByText('Bundle files end in .omnpkg')).toBeVisible();
      await page.setInputFiles('input[type="file"]', savedPath!);
      await expect(page.getByText(IMPORTED_NAME)).toBeVisible({ timeout: 30_000 });
      // The mode step is conditional: no target rows in this preview, so
      // its address never appears (GB-15).
      expect(page.url()).not.toContain('step=mode');
      await expectA11yClean(page);

      await page.getByRole('button', { name: 'Continue' }).click();
      await expect(page.getByText('Added as new. Existing agents are never changed.')).toBeVisible();
      await expectA11yClean(page);
      await page.getByRole('button', { name: /import/i }).click();
      await expect(page.getByText(IMPORTED_NAME, { exact: false }).first()).toBeVisible({
        timeout: 30_000,
      });
      // The import record's address carries the result step.
      expect(page.url()).toContain('step=result');
      await expectA11yClean(page);
    } catch (err) {
      flowError = err;
      throw err;
    } finally {
      // Ownership cleanup: only ids this run provably created (the seeded
      // agent and every id an apply response returned), by id.
      const headers = await apiHeaders(page);
      for (const id of createdIds) {
        try {
          const del = await page.request.delete(`${baseURL}/api/v1/agents/${id}`, { headers });
          if (!del.ok()) problems.push(`delete ${id}: ${del.status()}`);
        } catch (err) {
          problems.push(`delete ${id}: ${String(err)}`);
        }
      }
      if (savedPath) {
        try {
          unlinkSync(savedPath);
        } catch {
          problems.push(`remove ${savedPath}: file stayed`);
        }
      }
      if (flowError === null && problems.length > 0) {
        throw new Error(`cleanup problems (the flow itself passed): ${problems.join('; ')}`);
      }
      if (problems.length > 0) {
        console.warn(`[export-import-base] cleanup problems (masked by the flow error): ${problems.join('; ')}`);
      }
    }
  });
});
