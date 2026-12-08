/**
 * export-import-b2-visual.spec.ts — visual-QA round 1, finding F1
 * (epic #1094, slice B2 gate).
 *
 * The export pages must be scrollable when the content is taller than the
 * window. Visual-QA evidence (measured, wheel-tested, /workspace/logs/b2-build/
 * evidence-visual-qa.md F1): the Review with 5 agents is 1453 px tall (1942 px
 * at 375 px width) in a ~900 px window; the Download button sits at y=1397 and
 * the mouse wheel does nothing — the export cannot be finished by mouse or
 * touch with more than a few agents.
 *
 * THE ROW (CA ruling 177): at 375x700 the Chosen screen with 5 seeded
 * agents overflows the fold; real wheel steps bring Export into view. The
 * original below-fold instrument, bounds and real wheel oracle remain. Long
 * but valid names ensure this simpler screen still genuinely overflows; a
 * page that never overflowed cannot pass. Review is cut from the click path
 * by wireframe B / ruling 172, not from the reachability requirement.
 *
 * Style: export-import-b1.spec.ts (shared gateway, pre-authenticated
 * storageState; API seeding with run-unique names; ownership and cleanup by
 * id with the current revision in a finally that always runs; the flow inside
 * runWithBypassOffForPersonSession — /api/v1/packages/* 503s while
 * dev_mode_bypass is on). Auth helpers are copied, not shared, per the B1
 * header ("no shared export").
 *
 * Not runnable on the pod (no gateway/CI browser): runs in CI's e2e shard
 * ui-4 on the cut commit — registered in tests/e2e/shards.json.
 */
import { test, expect, type Page } from '@playwright/test';
import { closeSidebar, openSidebar } from './fixtures/selectors';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { runWithBypassOffForPersonSession } from './fixtures/stub-external-cli';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';

const baseURL = process.env.OMNIPUS_URL || 'http://localhost:6060';

// ── Auth helpers (same pattern as export-import-b1.spec.ts, no shared export) ─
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

const VIEWPORT = { width: 375, height: 700 };

test('B2 visual F1: the export Chosen screen scrolls — the mouse wheel brings the Export button into a 375x700 viewport', async ({
  page,
}) => {
  // Run-unique, per-agent tokens (W03): a leftover of an earlier run can
  // never match this run's checkboxes, and no two seeded names share a token,
  // so no checkbox locator can match a second agent.
  const token = Date.now().toString(36);
  // Still five real agents. The create contract caps names at 100 characters
  // (AgentCreateRequestMain.yaml); use 99, with words that wrap on a phone,
  // without relying on fabricated memory/dependency rows. The below-fold
  // assertion remains the authority on whether the fixture really overflows.
  const agentNames = Array.from({ length: 5 }, (_, i) => `Scroll B2 ${i} ${token}${i} ${'export scroll reachability '.repeat(4)}`.slice(0, 99).trim());
  const createdIds = new Set<string>();
  const problems: string[] = [];
  let flowError: unknown = null;

  await page.setViewportSize(VIEWPORT);
  await runWithBypassOffForPersonSession(page, async () => {
    try {
      // ── Seed the five exportable agents through the API (storageState auth). ──
      const soulText =
        'You are the B2 scroll-check writer. You turn short outlines into polished text and nothing else. '.repeat(
          40,
        );
      for (const name of agentNames) {
        const created = await page.request.post(`${baseURL}/api/v1/agents`, {
          headers: await apiHeaders(page),
          data: {
            type: 'Main',
            name,
            soul: soulText,
            description: 'Seeded for the export/import B2 visual scroll row',
            ...e2eAgentModelFields('live'),
          },
        });
        expect(created.status(), await created.text()).toBe(201);
        const id = ((await created.json()) as { id: string }).id;
        expect(id, 'the seeded agent id is retained for the cleanup').toBeTruthy();
        createdIds.add(id);
      }

      // ── Open the wizard and review five agents. ──
      await page.goto('/');
      await expect(page.getByTestId('workspace-top-bar')).toBeVisible({ timeout: 20_000 });
      await openSidebar(page);
      await page.getByRole('link', { name: 'Export & Import' }).click();
      await expect(page.getByRole('heading', { name: 'Export & Import' })).toBeVisible();
      await closeSidebar(page);

      await page.getByRole('button', { name: 'Start export' }).click();
      await expect(page.getByRole('heading', { name: 'Chosen (0)' })).toBeVisible();
      await page.getByRole('button', { name: 'Add to export' }).click();
      const dialog = page.getByRole('dialog', { name: 'Add to export' });
      await dialog.getByLabel('Search', { exact: true }).fill(token);
      await expect(dialog.getByRole('checkbox')).toHaveCount(5);
      for (const name of agentNames) {
        await dialog.getByRole('checkbox', { name: new RegExp(name) }).check();
      }
      await expect(dialog.getByText('5 selected', { exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Add 5 items' }).click();
      await expect(page.getByRole('heading', { name: 'Chosen (5)' })).toBeVisible();
      const chosen = page.getByRole('list', { name: 'Chosen items' });
      for (const name of agentNames) await expect(chosen.getByText(name, { exact: true })).toBeVisible();

      // ── The same finding on Chosen, as a measured assertion. ──
      const primary = page.getByRole('button', { name: 'Export', exact: true });
      // Instrument: the setup really overflows — Export starts below 700 px.
      const before = await primary.boundingBox();
      expect(before, 'the Export button has a laid-out box on Chosen').not.toBeNull();
      expect(
        before!.y + before!.height,
        'the Export button starts below the 375x700 fold (the finding’s setup must hold before the wheel means anything)',
      ).toBeGreaterThan(VIEWPORT.height);

      // Same bounds as the original: real 400px wheel steps (at most 12),
      // never scrollIntoView or a locator click that auto-scrolls the target.
      // Place the pointer on the route so the wheel reaches its scroll area.
      await page.mouse.move(180, 300);
      for (let wheelStep = 0; wheelStep < 12; wheelStep++) {
        const box = await primary.boundingBox();
        if (box && box.y + box.height <= VIEWPORT.height) break;
        await page.mouse.wheel(0, 400);
        await page.waitForTimeout(150);
      }
      await expect
        .poll(
          async () => {
            const box = await primary.boundingBox();
            return box ? Math.round(box.y + box.height) : Number.POSITIVE_INFINITY;
          },
          {
            timeout: 10_000,
            message:
              'after a mouse wheel the Export button is still below the 375x700 fold — the export page does not scroll (visual-QA finding F1)',
          },
        )
        .toBeLessThanOrEqual(VIEWPORT.height);
      const after = await primary.boundingBox();
      expect(after, 'the Export button is still laid out after the scroll').not.toBeNull();
      expect(after!.y, 'the Export button is inside the viewport, not scrolled past').toBeGreaterThanOrEqual(0);
    } catch (e) {
      // The finally block below runs on this path too; keep the primary error
      // so cleanup can never mask or replace it (CHECK 3 W03).
      flowError = e;
    } finally {
      // Isolation: every agent THIS run created is deleted by id (B1 pattern).
      for (const id of createdIds) {
        try {
          const got = await page.request.get(`${baseURL}/api/v1/agents/${id}`, {
            headers: await apiHeaders(page),
          });
          if (!got.ok()) {
            if (got.status() !== 404) {
              problems.push(`fetch ${id} for revision failed: ${got.status()}`);
            }
            continue;
          }
          const { revision } = (await got.json()) as { revision?: string };
          const del = await page.request.delete(
            `${baseURL}/api/v1/agents/${id}?revision=${encodeURIComponent(String(revision))}`,
            { headers: await apiHeaders(page) },
          );
          if (!del.ok() && del.status() !== 404) {
            problems.push(`delete ${id} failed: ${del.status()}`);
          }
        } catch (e) {
          problems.push(`delete ${id} threw: ${String(e)}`);
        }
      }
    }
    if (flowError !== null) {
      if (problems.length > 0) {
        console.warn(`[export-import-b2-visual] cleanup problems on a failed run: ${problems.join('; ')}`);
      }
      throw flowError;
    }
    if (problems.length > 0) {
      throw new Error(`cleanup problems on a completed run: ${problems.join('; ')}`);
    }
  });
});
