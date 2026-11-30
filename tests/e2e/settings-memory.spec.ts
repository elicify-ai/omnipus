/**
 * settings-memory.spec.ts — real persistence across Memory and Data & retention.
 *
 * Settings redesign FR-045/FR-052 splits the original 47-minute / 222-day
 * regression across two sections and two owning endpoints. Component mocks
 * cannot prove that either write survives a cold SPA reload and real GET.
 * Recap toggles, exact values, server readback and UI readback stay covered.
 * Both endpoint snapshots are restored inline and by an exception-safe hook;
 * a failed restore is a test failure, never an ignored teardown error.
 *
 * Oracle: settings-redesign-spec.md C-3, FR-010, FR-015, FR-041/043/045/052;
 * generated MemorySettings / RetentionSettings / RetentionSettingsUpdate.
 * Real shared provider setup is unchanged; CI alone executes this journey.
 * The retired runtime-recap browser coverage gap is documented below.
 */

import { test, expect, type Page, type Locator } from '@playwright/test';
import type { MemorySettings, RetentionSettings, RetentionSettingsUpdate } from '../../src/lib/api/generated/openapi-types';
import * as fs from 'fs';
import * as path from 'path';
import { fileURLToPath } from 'url';

// ── Constants ─────────────────────────────────────────────────────────────────

const BASE_URL = process.env.OMNIPUS_URL || 'http://localhost:6060';

// Auth file location mirrors retention.spec.ts and global-setup.ts.
const AUTH_FILE = process.env.OMNIPUS_AUTH_FILE
  ? path.resolve(process.env.OMNIPUS_AUTH_FILE)
  : path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      'fixtures/.auth/admin.json',
    );

// ── Auth helpers ──────────────────────────────────────────────────────────────

/**
 * Read the admin Bearer token from the global-setup storageState file.
 * Mirrors the implementation in retention.spec.ts.
 */
function getStoredAuthToken(): string | null {
  if (!fs.existsSync(AUTH_FILE)) return null;
  try {
    const raw = fs.readFileSync(AUTH_FILE, 'utf-8');
    const state = JSON.parse(raw) as {
      origins?: Array<{
        origin: string;
        localStorage?: Array<{ name: string; value: string }>;
      }>;
    };
    for (const origin of state.origins ?? []) {
      for (const item of origin.localStorage ?? []) {
        if (item.name === 'omnipus_auth_token') return item.value;
      }
    }
  } catch {
    // Auth file not yet written (first run); test will handle missing token.
  }
  return null;
}

/**
 * Build Authorization + CSRF headers for direct REST calls.
 * Mirrors the implementation in retention.spec.ts.
 */
async function authHeaders(
  page: import('@playwright/test').Page,
): Promise<Record<string, string>> {
  const token = getStoredAuthToken();
  const cookies = await page.context().cookies();
  const csrf = cookies.find((c) => c.name === '__Host-csrf' || c.name === 'csrf')?.value ?? null;
  return {
    'Content-Type': 'application/json',
    ...(token ? { Authorization: `Bearer ${token}` } : {}),
    ...(csrf ? { 'X-CSRF-Token': csrf } : {}),
  };
}

// ── Helpers ───────────────────────────────────────────────────────────────────

const MEMORY_URL = `${BASE_URL}/api/v1/settings/memory`;
const RETENTION_URL = `${BASE_URL}/api/v1/settings/retention`;

/** A fresh navigation reloads the SPA; only the selected section is queried. */
async function openMemoryTab(page: Page): Promise<Locator> {
  await page.goto('/#/settings');

  // FR-001: Memory & recaps is a link in the grouped Settings navigation.
  const sections = page.getByRole('navigation', { name: 'Settings sections' });
  await expect(sections).toBeVisible({ timeout: 15_000 });
  const memoryTab = sections.getByRole('link', { name: 'Memory & recaps', exact: true });
  await expect(memoryTab).toBeVisible({ timeout: 10_000 });
  await memoryTab.click();
  await expect(memoryTab).toHaveAttribute('aria-current', 'page');

  const activePanel = page.locator('#settings-content');
  await expect(activePanel).toBeVisible({ timeout: 10_000 });
  await expect(activePanel.getByRole('heading', { name: 'Memory & recaps', exact: true, level: 2 })).toBeVisible();
  await expect(
    activePanel.getByText(/Memory.*Recap|Auto recap/i).first(),
  ).toBeVisible({ timeout: 15_000 });

  return activePanel;
}

/** Follow the real FR-052 cross-link, not a fixture or a second Memory form. */
async function openRetentionFromMemory(page: Page, memoryPanel: Locator): Promise<Locator> {
  await expect(memoryPanel.getByText('How long memory is kept', { exact: true })).toBeVisible();
  await expect(memoryPanel.getByLabel('Keep memory for', { exact: true })).toHaveCount(0);
  await expect(memoryPanel.locator('#memory-retros-days')).toHaveCount(0);
  await memoryPanel.getByRole('link', { name: 'Open Data & retention', exact: true }).click();
  const dataLink = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Data & retention', exact: true });
  await expect(dataLink).toHaveAttribute('aria-current', 'page');
  const panel = page.locator('#settings-content');
  await expect(panel.getByRole('heading', { name: 'Data & retention', exact: true, level: 2 })).toBeVisible();
  return panel;
}

async function readMemory(page: Page): Promise<MemorySettings> {
  const response = await page.request.get(MEMORY_URL, { headers: await authHeaders(page) });
  expect(response.ok(), `GET memory failed: ${response.status()} — ${await response.text()}`).toBe(true);
  return await response.json() as MemorySettings;
}

async function readRetention(page: Page): Promise<RetentionSettings> {
  const response = await page.request.get(RETENTION_URL, { headers: await authHeaders(page) });
  expect(response.ok(), `GET retention failed: ${response.status()} — ${await response.text()}`).toBe(true);
  return await response.json() as RetentionSettings;
}

/** Wait for the real write and saved signal, never a not-yet-busy button. */
async function saveSection(page: Page, panel: Locator, endpoint: string, body: MemorySettings | RetentionSettingsUpdate) {
  const responsePending = page.waitForResponse((response) => response.url() === endpoint && response.request().method() === 'PUT');
  await panel.getByRole('button', { name: 'Save changes', exact: true }).click();
  const response = await responsePending;
  expect(response.request().postDataJSON(), 'FR-015: only this section’s changed fields').toEqual(body);
  expect(response.status(), `Save failed: ${await response.text()}`).toBe(200);
  await expect(panel.getByTestId('settings-save-bar')).toHaveText(/^Saved at \d{2}:\d{2}$/);
}

// Snapshot both owners before any mutation. Restore both even if the first
// restoration fails, then report every failure; no swallowed teardown error.
let memoryBaseline: MemorySettings | null = null;
let retentionBaseline: RetentionSettingsUpdate | null = null;

async function restoreBaselines(page: Page) {
  const payloads: Array<[string, MemorySettings | RetentionSettingsUpdate]> = [];
  if (memoryBaseline) payloads.push([MEMORY_URL, memoryBaseline]);
  if (retentionBaseline) payloads.push([RETENTION_URL, retentionBaseline]);
  const failures: unknown[] = [];
  for (const [endpoint, body] of payloads) {
    try {
      const response = await page.request.put(endpoint, { headers: await authHeaders(page), data: body });
      expect(response.ok(), `Restore ${endpoint} failed: ${response.status()} — ${await response.text()}`).toBe(true);
      const readBack = await page.request.get(endpoint, { headers: await authHeaders(page) });
      expect(readBack.ok(), `Restore readback ${endpoint} failed`).toBe(true);
      expect(await readBack.json(), `Restore must persist every touched field at ${endpoint}`).toMatchObject(body);
    } catch (error) {
      failures.push(error);
    }
  }
  if (failures.length) throw new AggregateError(failures, 'Memory/retention safety restore failed');
}

test.beforeEach(async ({ page }) => {
  memoryBaseline = null;
  retentionBaseline = null;
  const memory = await readMemory(page);
  memoryBaseline = {
    auto_recap_enabled: memory.auto_recap_enabled ?? false,
    idle_timeout_minutes: memory.idle_timeout_minutes ?? 30,
    bootstrap_recap_enabled: memory.bootstrap_recap_enabled ?? false,
    bootstrap_recap_max_per_minute: memory.bootstrap_recap_max_per_minute ?? 5,
  };
  const retention = await readRetention(page);
  retentionBaseline = {
    session_days: retention.session_days,
    memory_retros_days: retention.memory_retros_days,
    memory_retros_forever: retention.memory_retros_forever,
  };
});

test.afterEach(async ({ page }) => {
  try {
    await restoreBaselines(page);
  } finally {
    memoryBaseline = null;
    retentionBaseline = null;
  }
});

// ── Exact persistence regression, split across the FR-045 owning endpoints ────
// 47 and 222 are the original distinctive non-default regression values. A
// hardcoded default GET (30/180) must fail both server and cold-UI readback.
test('persists memory settings across reload', async ({ page }) => {
  const IDLE_TIMEOUT_MINUTES = 47;
  const MEMORY_RETROS_DAYS = 222;

  await page.goto('/');
  await expect(page.getByRole('banner')).toBeVisible({ timeout: 15_000 });
  let originalSettings = await readMemory(page);
  let originalRetention = await readRetention(page);
  // If a previous run already stored our target, first seed the documented
  // default through its real owner. The hooks still restore the pre-test state.
  // This ensures each Save exercises persistence, never a no-op clean form.
  if (originalSettings.idle_timeout_minutes === IDLE_TIMEOUT_MINUTES) {
    const seed = await page.request.put(MEMORY_URL, { headers: await authHeaders(page), data: { idle_timeout_minutes: 30 } satisfies MemorySettings });
    expect(seed.status(), 'Seed the documented 30-minute baseline').toBe(200);
    originalSettings = await readMemory(page);
    expect(originalSettings.idle_timeout_minutes).toBe(30);
  }
  if (originalRetention.memory_retros_days === MEMORY_RETROS_DAYS) {
    const seed = await page.request.put(RETENTION_URL, { headers: await authHeaders(page), data: { memory_retros_days: 180 } satisfies RetentionSettingsUpdate });
    expect(seed.status(), 'Seed the documented 180-day baseline').toBe(200);
    originalRetention = await readRetention(page);
    expect(originalRetention.memory_retros_days).toBe(180);
  }
  const activePanel = await openMemoryTab(page);

  const bootstrapToggle = activePanel.locator('#bootstrap-recap-enabled');
  await expect(bootstrapToggle).toBeVisible({ timeout: 10_000 });
  if (await bootstrapToggle.getAttribute('aria-checked') !== 'true') await bootstrapToggle.click();
  await expect(bootstrapToggle).toHaveAttribute('aria-checked', 'true');
  await expect(activePanel.locator('#bootstrap-recap-max-per-minute')).toBeVisible({ timeout: 5_000 });

  const autoRecapToggle = activePanel.locator('#auto-recap-enabled');
  await expect(autoRecapToggle).toBeVisible({ timeout: 10_000 });
  if (await autoRecapToggle.getAttribute('aria-checked') !== 'true') await autoRecapToggle.click();
  await expect(activePanel.locator('#idle-timeout-minutes')).toBeVisible({ timeout: 5_000 });
  const idleInput = activePanel.locator('#idle-timeout-minutes');
  await expect(idleInput).toBeVisible({ timeout: 10_000 });
  await idleInput.fill(String(IDLE_TIMEOUT_MINUTES));

  const memoryChanges: MemorySettings = {
    ...(originalSettings.idle_timeout_minutes !== IDLE_TIMEOUT_MINUTES ? { idle_timeout_minutes: IDLE_TIMEOUT_MINUTES } : {}),
    ...(originalSettings.auto_recap_enabled !== true ? { auto_recap_enabled: true } : {}),
    ...(originalSettings.bootstrap_recap_enabled !== true ? { bootstrap_recap_enabled: true } : {}),
  };
  await saveSection(page, activePanel, MEMORY_URL, memoryChanges);
  const afterSave = await readMemory(page);
  expect(afterSave.idle_timeout_minutes, 'idle_timeout_minutes must persist 47 immediately after Save').toBe(IDLE_TIMEOUT_MINUTES);
  expect(afterSave.auto_recap_enabled, 'Auto recap must be stored ON').toBe(true);
  expect(afterSave.bootstrap_recap_enabled, 'Bootstrap recap must be stored ON').toBe(true);
  expect(afterSave, 'FR-045: MemorySettings has no retention members').not.toHaveProperty('session_days');
  expect(afterSave, 'FR-045: MemorySettings has no retention members').not.toHaveProperty('memory_retros_days');

  const retentionPanel = await openRetentionFromMemory(page, activePanel);
  const forever = retentionPanel.getByRole('switch', { name: 'Keep forever', exact: true });
  await expect(forever).toBeVisible();
  if (await forever.getAttribute('aria-checked') === 'true') await forever.click();
  const retroInput = retentionPanel.getByRole('spinbutton', { name: 'Keep memory for', exact: true });
  await expect(retroInput).toBeVisible({ timeout: 10_000 });
  await expect(retroInput).toBeEnabled();
  await retroInput.fill(String(MEMORY_RETROS_DAYS));
  const retentionChanges: RetentionSettingsUpdate = {
    ...(originalRetention.memory_retros_days !== MEMORY_RETROS_DAYS ? { memory_retros_days: MEMORY_RETROS_DAYS } : {}),
    ...(originalRetention.memory_retros_forever ? { memory_retros_forever: false } : {}),
  };
  await saveSection(page, retentionPanel, RETENTION_URL, retentionChanges);
  const afterRetentionSave = await readRetention(page);
  expect(afterRetentionSave.memory_retros_days, 'memory_retros_days must persist 222 immediately after Save').toBe(MEMORY_RETROS_DAYS);
  expect(afterRetentionSave.memory_retros_forever, '222 days must be active, not Keep forever').toBe(false);
  expect(afterRetentionSave.session_days, 'Changing memory retention must preserve chat history retention').toBe(originalRetention.session_days);

  // Cold reload Data & retention first, then freshly navigate to Memory.
  // Neither section may rehydrate its old default or share a stale form cache.
  await page.reload();
  await expect(page.locator('#settings-content').getByRole('heading', { name: 'Data & retention', exact: true, level: 2 })).toBeVisible();
  const reloadedRetroInput = page.getByRole('spinbutton', { name: 'Keep memory for', exact: true });
  await expect(reloadedRetroInput).toBeVisible({ timeout: 10_000 });
  await expect(reloadedRetroInput).toHaveValue(String(MEMORY_RETROS_DAYS));
  await expect(reloadedRetroInput).toBeEnabled();
  await expect(page.getByRole('switch', { name: 'Keep forever', exact: true })).toHaveAttribute('aria-checked', 'false');

  const reloadedMemoryPanel = await openMemoryTab(page);
  const reloadedIdleInput = reloadedMemoryPanel.locator('#idle-timeout-minutes');
  await expect(reloadedIdleInput).toBeVisible({ timeout: 10_000 });
  await expect(reloadedIdleInput).toHaveValue(String(IDLE_TIMEOUT_MINUTES));
  const reloadedBootstrapToggle = reloadedMemoryPanel.locator('#bootstrap-recap-enabled');
  await expect(reloadedBootstrapToggle).toBeVisible({ timeout: 10_000 });
  await expect(reloadedBootstrapToggle).toHaveAttribute('aria-checked', 'true');
  await expect(reloadedMemoryPanel.locator('#auto-recap-enabled')).toHaveAttribute('aria-checked', 'true');
  expect((await readMemory(page)).idle_timeout_minutes, 'Memory still persists after the retention Save and reload').toBe(IDLE_TIMEOUT_MINUTES);
  expect((await readRetention(page)).memory_retros_days, 'Retention still persists after returning to Memory').toBe(MEMORY_RETROS_DAYS);

  // Preserve the inline restore, with afterEach redundancy even on failure.
  await restoreBaselines(page);
});

// ── Test 2: auto-recap toggle changes runtime behaviour ───────────────────────
//
// BDD:
//   Given the operator turns Auto recap OFF and saves
//   When a WS session_close frame is sent for an existing session
//   Then no last-session.md appears under agents/<id>/.omnipus/ within 10 s
//
//   Given the operator turns Auto recap ON and saves
//   When a WS session_close frame is sent for the same session
//   Then last-session.md appears under agents/<id>/.omnipus/ within 90 s
//
// Why this test exists (the "saved but ignored" gap):
//   The component test (MemorySection.test.tsx) only verifies that clicking
//   Save calls updateMemorySettings with the right payload. It cannot verify
//   that the agent loop (pkg/agent/session_end.go CloseSession()) reads
//   cfg.Agents.Defaults.AutoRecapEnabled from the config on each call and
//   skips the recap goroutine when it is false.  This test drives the full
//   path and observes the filesystem side effect.
//
// Notes on flakiness budget:
//   - The OFF case polls for 10 s and asserts ABSENT. False negatives
//     (a recap that arrives after 10 s would be a very slow recap, not a
//     gateway bug) are extremely unlikely in E2E environment timing.
//   - The ON case allows 90 s for the recap file to appear. This must
//     comfortably exceed the recap pipeline's own self-bounded overall
//     budget of 60 s (pkg/agent/session_end.go:252 `overallBudget`) — only
//     after that budget is exhausted does CloseSession's runRecap fall back
//     to a heuristic summary (session_end.go:515
//     writeHeuristicFallbackRetroWithCount) that still writes last-session.md.
//     A 30 s poll window raced that 60 s contract directly: any real recap
//     call that was merely slow (not failed) — legitimate under load, since
//     the pipeline is contractually allowed up to 60 s before ANY file
//     (real or fallback) exists — produced a deterministic false failure.
//     90 s gives ~30 s of margin past the pipeline's hard 60 s cap.
//   - This test overrides the suite's default 90 s Playwright test-level
//     timeout via test.setTimeout() below — a 90 s recap poll alone would
//     otherwise butt up against that harness deadline with near-zero margin
//     once setup/WS/teardown overhead is added, which would just relocate
//     the same budget-mismatch bug rather than fix it.
//   - The test retries up to 3× in CI (playwright.config.ts), absorbing
//     the occasional OpenRouter cold-start delay.
//
// Traces to: FR-019 (auto-recap toggle), FR-023 (session-end pipeline),
//   pkg/agent/session_end.go CloseSession(), pkg/memrooms/rooms.go

// ── DELETED: "auto-recap toggle changes runtime behaviour (saved != ignored)" ──
//
// That test triggered the recap pipeline by sending a WS `session_close` frame.
// `session_close` / `session_close_ack` were RETIRED by DEL-08 (handover,
// explicit close and SSE removed) — it exists in no contract and in no Go
// source today, so the frame is silently ignored by the decoder. With the
// trigger gone the test could only produce a FALSE GREEN on its "disabled ->
// file absent" half and a hard failure on its "enabled -> file present" half,
// neither of which measured what it claimed.
//
// The live trigger for a human chat's recap is now the idle ticker
// (pkg/agent/loop_idle.go::resetIdleTicker -> CloseSession(idle), driven by
// agents.defaults.idle_timeout_minutes). It has no browser-reachable test seam:
// loop_idle.go::fireIdleTimeout is a Go-only seam, and the real timer's minimum
// is one minute. Porting this test onto it would also mean lowering a GLOBAL
// setting (idle_timeout_minutes=1) for ~90 s in the shared e2e gateway, which
// can close other specs' sessions mid-test.
//
// The chain itself (CloseSession -> runRecap -> last-session.md -> next-session
// injection) stays covered by Go tests: pkg/agent/session_end_*_test.go,
// pkg/agent/idle_timeout_seam_test.go and pkg/agent/session_end_smoke_test.go.
// What is LOST is the end-to-end browser hop through the real gateway + WS +
// LLM + filesystem. Reported as a coverage gap; the port recipe is in the pack
// report. Do not re-add a `session_close` send here.
