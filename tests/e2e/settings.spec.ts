import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { expectA11yClean } from './fixtures/a11y';

// Global storageState provides pre-authenticated session (see playwright.config.ts + global-setup.ts).

test.beforeEach(async ({ page }) => {
  // HashRouter: routes live in the fragment, not the pathname.
  await page.goto('/#/settings');
});

test('(a) Providers section shows a "Connected" badge next to configured provider', async ({
  page,
}) => {
  // Settings redesign: the old shadcn Tabs are gone. The section list is a
  // list of links with aria-current on the open one (Settings spec line 545);
  // `providers` is a section id (D-3 row 2, line 1724) and the open section
  // is named in the address as tab=<id> (FR-002, line 1917).
  const providersLink = page.getByTestId('settings-nav-providers');
  await expect(providersLink).toBeVisible({ timeout: 10_000 });
  await providersLink.click();
  await expect(page).toHaveURL(/tab=providers/, { timeout: 10_000 });

  // ProvidersSection renders a Badge with text "Connected" when connected=true (ProvidersSection.tsx:98-100)
  // Badge has no testid — match by text content
  const connectedBadge = page.locator('body').getByText('Connected').first();
  await expect(connectedBadge).toBeVisible({ timeout: 15_000 });

  await expectA11yClean(page);
});

test('(b) Protection section (the old Security tab) loads without console errors', async ({ page }) => {
  // The legacy `security` tab opens Protection (Settings spec D-3 row 6,
  // line 1728); the section list marks the open section with aria-current
  // (spec line 545) and FR-002 (line 1917) names it in the address.
  const protectionLink = page.getByTestId('settings-nav-protection');
  await expect(protectionLink).toBeVisible({ timeout: 10_000 });
  await protectionLink.click();
  await expect(protectionLink).toHaveAttribute('aria-current', 'page', { timeout: 10_000 });
  await expect(page).toHaveURL(/tab=protection/, { timeout: 10_000 });
});

test('(c) About section shows build info (version)', async ({ page }) => {
  // The old About tab is the About section (D-3 row 2 id `about`); the
  // section list is the nav (Settings spec line 545) and FR-002 names the
  // open section in the address.
  const aboutLink = page.getByTestId('settings-nav-about');
  await expect(aboutLink).toBeVisible({ timeout: 10_000 });
  await aboutLink.click();
  await expect(page).toHaveURL(/tab=about/, { timeout: 10_000 });

  // AboutSection (AboutSection.tsx:86) renders InfoRow with label "Version" and mono value.
  // Assert the word "Version" is present and the section renders system info
  await expect(page.locator('body')).toContainText(/version/i, { timeout: 10_000 });

  // The version value comes from /api/v1/about — wait for it to load
  // It renders as a <dd> or span in InfoRow — match a semver-ish pattern on the page
  await expect(page.locator('body')).toContainText(/\d+\.\d+/, { timeout: 15_000 });
});

test('(d) keyboard-only: the first Tab lands on "Skip to settings content"', async ({ page }) => {
  // The old shadcn tablist walk is retired with the tabs. The Settings
  // spec's own keyboard-only oracle (BDD 4, line 443): "Given keyboard only,
  // When the person presses Tab once on Settings, Then 'Skip to settings
  // content' is focused" — SettingsScreen.tsx renders that link as the first
  // Tab stop (positive index 1, AppShell steps its own link aside here).
  const skipLink = page.getByRole('link', { name: 'Skip to settings content' });
  await expect(skipLink).toBeAttached({ timeout: 10_000 });
  await page.keyboard.press('Tab');
  await expect(skipLink).toBeFocused({ timeout: 5_000 });
});

// (e) retired: 'tool-policy "Always Allow" toggle persists across page reload'.
// Skills & Tools redesign, C-26 point 1 / S-119 / R2-Q1: no approval card offers
// Always Allow any more, and its replacement, a timed allowance, is not a
// setting (C-26 point 3: it is held in memory, ends at its time or when the
// gateway restarts, and has no storage object), so Settings has nothing for a
// page reload to keep. There is no C-26 equivalent of this test, so it is
// deleted (spec b27c64109, Regression Test Requirements, row "Always Allow on
// approval cards": "A case with no C-26 equivalent is deleted, citing R2-Q1").
//
// The old test could not fail on its subject: the debug hook it called,
// window.__omnipus_set_pending_approval, is defined nowhere in the repository,
// so the toggle branch never ran, and the else branch only checked that the
// Security tab was visible. It also never reloaded the page.
//
// Where its subject lives now: a stored permission surviving a reload is
// tests/e2e/skills-tools.spec.ts (S-03 "survives reload"); a timed allowance's
// scope and lifetime are the Go tests pkg/agent TestTimedAllowance_* and
// pkg/gateway TestTimedAllowance_ReachesScheduledRun.
