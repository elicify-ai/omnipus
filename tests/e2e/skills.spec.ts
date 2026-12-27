import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { expectA11yClean } from './fixtures/a11y';
import { stubAppStateWithoutDevModeBypass } from './fixtures/app-state';

// Global storageState provides pre-authenticated session (see playwright.config.ts + global-setup.ts).

test('(a) Browse Skills modal opens', async ({ page }) => {
  // HashRouter: routes live in the fragment, not the pathname.
  await page.goto('/#/skills');
  await expect(page).toHaveURL(/skills/, { timeout: 10_000 });

  // Skills & Tools #1963 re-aim: the header button "Browse Skills" is gone.
  // The catalog now opens from the "New skill" menu → "Browse the catalog"
  // (NewSkillMenu.tsx); the dialog itself keeps its "Browse Skills" title
  // (SkillBrowser.tsx DialogTitle).
  const newSkillBtn = page.getByRole('button', { name: /New skill/i });
  await expect(newSkillBtn).toBeVisible({ timeout: 10_000 });
  await newSkillBtn.click();
  const browseItem = page.getByRole('menuitem', { name: 'Browse the catalog' });
  await expect(browseItem).toBeVisible({ timeout: 10_000 });
  await browseItem.click();

  // SkillBrowser renders inside a Radix Dialog ([role="dialog"])
  const modal = page.locator('[role="dialog"]').first();
  await expect(modal).toBeVisible({ timeout: 10_000 });

  await expectA11yClean(page);
});

test('(b) skill install from file: review dialog opens, and a rejected install is surfaced', async ({ page }) => {
  await page.goto('/#/skills');
  await expect(page).toHaveURL(/skills/, { timeout: 10_000 });

  // Contract: installs are file-upload + revision-checked — the SPA uploads
  // the file, then POSTs /skills/install (SkillInstallRequest.yaml). A 409
  // surfaces as the stale-review toast; a rejected install must be loudly
  // surfaced, never silently swallowed.
  await page.route('**/api/v1/skills/install**', async (route) => {
    await route.fulfill({
      status: 409,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'conflict: the installed skill changed since it was reviewed' }),
    });
  });

  // Open the Browse Skills modal — "New skill" menu → "Browse the catalog"
  // (Skills & Tools #1963 re-aim; the dialog keeps the "Browse Skills" title).
  const newSkillBtn = page.getByRole('button', { name: /New skill/i });
  await expect(newSkillBtn).toBeVisible({ timeout: 10_000 });
  await newSkillBtn.click();
  const browseItem = page.getByRole('menuitem', { name: 'Browse the catalog' });
  await expect(browseItem).toBeVisible({ timeout: 10_000 });
  await browseItem.click();

  // SkillBrowser dialog opens and renders a DialogTitle "Browse Skills".
  const modal = page.locator('[role="dialog"]').filter({ hasText: /Browse Skills/i }).first();
  await expect(modal).toBeVisible({ timeout: 10_000 });

  // Step 1: set the file input — this triggers handleFileSelected, which
  // accepts only .md / .zip skill packages. The payload carries valid
  // SKILL.md frontmatter (name + non-empty description, pkg/skills/
  // authoring.go) so the mocked-install rejection tests the rejection
  // surface against a well-formed input, not a malformed one.
  const fileInput = modal.locator('input[type="file"]');
  await fileInput.setInputFiles({
    name: 'test-skill.md',
    mimeType: 'text/markdown',
    buffer: Buffer.from(
      '---\n' +
        'name: test-skill\n' +
        'description: Runs the install review flow against a mock install endpoint.\n' +
        '---\n' +
        '# test-skill\n\nMinimal skill body for the install-dialog e2e.\n',
    ),
  });

  // Step 2: the review dialog must now be visible
  // (data-testid="skill-install-confirm-dialog" on DialogContent — SkillBrowser.tsx)
  const confirmDialog = page.locator('[data-testid="skill-install-confirm-dialog"]');
  await expect(confirmDialog).toBeVisible({ timeout: 10_000 });

  // Step 3: click "Install skill" to proceed — triggers handleConfirmInstall
  // which calls installSkillFromFile and receives the mocked 409.
  const confirmInstallBtn = confirmDialog.getByRole('button', { name: /install skill/i });
  await expect(confirmInstallBtn).toBeVisible({ timeout: 5_000 });
  await confirmInstallBtn.click();

  // Step 4: the rejection must be surfaced. handleConfirmInstall's 409 branch
  // toasts the stale-review message verbatim (SkillBrowser.tsx
  // handleConfirmInstall); assert THAT exact string — a generic
  // "something appeared" assertion would not prove the guard ran.
  const conflictToast = page.getByText(
    'This installed skill changed after you reviewed it. Close and reopen the browser before replacing it.',
  );
  await expect(conflictToast).toBeVisible({ timeout: 10_000 });
});

test('(c) MCP server add with duplicate name returns 409 and inline error', async ({ page }) => {
  await stubAppStateWithoutDevModeBypass(page);

  // Intercept before clicking — route must be set before the request fires.
  // The API endpoint is /api/v1/mcp-servers — use exact path pattern.
  await page.route('**/api/v1/mcp-servers', async (route) => {
    if (route.request().method() === 'POST') {
      await route.fulfill({
        status: 409,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'MCP server name already exists' }),
      });
    } else {
      await route.continue();
    }
  });

  await page.goto('/#/skills');

  // Navigate to the External tools (MCP) tab (Skills & Tools #1963 re-aim:
  // the tab was "MCP Servers"; the surface, its "Add MCP Server" modal and
  // its "Add server" submit are unchanged).
  const mcpTab = page.locator('button[role="tab"]', { hasText: /External tools \(MCP\)/i });
  await expect(mcpTab).toBeVisible({ timeout: 8_000 });
  await mcpTab.click();

  // "Add service" toolbar button (was "Add Server")
  const addServerBtn = page.getByRole('button', { name: /Add service/i });
  await expect(addServerBtn).toBeVisible({ timeout: 8_000 });
  await addServerBtn.click();

  // McpServerModal opens as a dialog with title "Add MCP Server"
  const modal = page.locator('[role="dialog"]').filter({ hasText: /Add MCP Server/i }).first();
  await expect(modal).toBeVisible({ timeout: 10_000 });

  // McpServerModal (#336) has a mode picker: "A network address" (default) / "A local program".
  // Default mode is 'network' — stay in network mode to avoid the stdio AlertDialog confirm.
  // In network mode the form has:
  //   - Name input (first <input> in the dialog, no testid)
  //   - Server URL input (data-testid="network-url")
  // canSubmit = name.trim().length > 0 && networkUrlValid (url must have https:// scheme)

  // Fill the Name field — pressSequentially() is required; fill() doesn't fire React onChange.
  const nameInput = modal.locator('input').first();
  await expect(nameInput).toBeVisible({ timeout: 10_000 });
  await nameInput.pressSequentially('existing-server');

  // Fill the Server URL field using its testid
  const urlInput = modal.locator('[data-testid="network-url"]');
  await expect(urlInput).toBeVisible({ timeout: 5_000 });
  await urlInput.pressSequentially('https://mcp.example.com/sse');

  // Submit — button text is "Add server" (data-testid="submit-add" — McpServerModal.tsx:405)
  const submitBtn = modal.getByRole('button', { name: /add server/i }).first();
  await expect(submitBtn).toBeEnabled({ timeout: 5_000 });
  await submitBtn.click();

  // On 409, McpServerModal calls addToast({ message: err.userMessage }) where
  // defaultUserMessage(409) = "This conflicts with the current state. Please refresh and try again."
  // (src/lib/api-error.ts:50, McpServerModal.tsx:174-182)
  const errorToast = page.locator('text=conflicts with the current state').first();
  await expect(errorToast).toBeVisible({ timeout: 10_000 });
});
