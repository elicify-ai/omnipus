// skills-builtin-copy.spec.ts — r15 S-6.4, §17.1 row 21, T-N3.
// Re-aimed for Skills & Tools (#1963): the row action moved from an inline
// "Make a copy of Plan" button to the row's "More actions" menu (FR-044,
// spec line 3187; S-58, spec lines 1819-1826; US-7 scenario 8, line 887).
// The copy dialog keeps its title, note, field and Create copy control
// (SkillCopyDialog.tsx; FR-064: a copy shows its own name). Rows live inside
// collapsible category groups (PermissionCatalog.tsx), so the spec expands
// every group instead of pinning one group name — the group a skill lands in
// follows its category (C-21), which the copy flow must not depend on.
// Requires a live gateway serving the candidate SPA and isolated OMNIPUS_HOME.
// Execution/setup receipts (not an assumed PASS) live in the RED traceability doc.

import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';

// Global storageState provides a pre-authenticated session
// (playwright.config.ts + global-setup.ts).

test.beforeEach(async ({ page }) => {
  // HashRouter: routes live in the fragment, not the pathname.
  await page.goto('/#/skills');
});

/** Expand every still-collapsed category group so its rows are reachable. */
async function expandAllGroups(page: import('@playwright/test').Page): Promise<void> {
  const headers = page.locator('[data-group-header]');
  // 30s: the skills list renders past 10s on a loaded pod ("Loading skills…"
  // was still up at 10s locally) — the suite's load-timeout convention.
  await expect(headers.first()).toBeVisible({ timeout: 30_000 });
  const groupCount = await headers.count();
  for (let i = 0; i < groupCount; i += 1) {
    const header = headers.nth(i);
    if ((await header.getAttribute('aria-expanded')) === 'false') await header.click();
  }
}

test('S-6.4: a built-in row offers Make a copy and the dialog commits plan-copy', async ({ page }) => {
  await expect(page).toHaveURL(/skills/, { timeout: 10_000 });

  await expandAllGroups(page);

  // The built-in Plan row's More actions control (data-testid
  // "skill-actions-<skill id>", SkillRowActions.tsx): opened, it must offer
  // Make a copy and must NOT offer Remove — the behavioural read-only proof
  // for a built-in (S-58), replacing the old row badge string.
  const planActions = page.getByTestId('skill-actions-plan');
  await expect(planActions).toBeVisible({ timeout: 30_000 });
  await planActions.click();
  const planMenu = page.getByRole('menu');
  await expect(planMenu.getByRole('menuitem', { name: 'Make a copy' })).toBeVisible();
  await expect(planMenu.getByRole('menuitem', { name: 'Remove' })).toHaveCount(0);
  await planMenu.getByRole('menuitem', { name: 'Make a copy' }).click();

  // The copy dialog: a name field and Create copy — unchanged by #1963
  // (SkillCopyDialog.tsx; the default name is "<source id>-copy").
  const dialog = page.getByTestId('skill-copy-dialog');
  await expect(dialog).toBeVisible();
  const copyName = dialog.getByLabel('Name of your copy', { exact: true });
  await expect(copyName).toHaveValue('plan-copy');
  await expect(dialog.getByText('Your copy will not update with Omnipus. Grant it to agents in their settings.', { exact: true })).toBeVisible();
  await copyName.fill('plan-copy');
  await dialog.getByRole('button', { name: /Create copy/i }).click();

  // 201 committed: the list now shows the copy (a user-owned row, which —
  // unlike the built-in — offers Remove in its More actions). The copy may
  // land in a category group of its own, so expand any group the refresh
  // left collapsed before looking for it.
  await expandAllGroups(page);
  const removeCopyActions = page.getByTestId('skill-actions-plan-copy');
  await expect(removeCopyActions).toBeVisible({ timeout: 30_000 });
  // FR-064 (#1576): the copy shows its own name, never the built-in's
  // display name.
  await expect(page.getByText('plan-copy', { exact: true })).toBeVisible();
  await expect(page.getByTestId('skill-actions-plan')).toBeVisible();
  await removeCopyActions.click();
  const copyMenu = page.getByRole('menu');
  await expect(copyMenu.getByRole('menuitem', { name: 'Remove' })).toBeVisible({ timeout: 5_000 });
});
