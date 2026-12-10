/**
 * calendar.spec.ts — E2E tests for the workspace Calendar (FullCalendar v6).
 *
 * Spec: docs/internal/specs/workspace-calendar-fullcalendar-spec.md (v2)
 * TDD plan #22: grid renders (incl. empty), switch all views, New-task button.
 * Traces to: spec §9 #22 / US-1..US-4 / SC-001 / SC-003 / FR-001 / FR-006
 *
 * LLM-independent: no agent turns, no model calls required.
 * A temporary workspace is created via API and deleted in afterAll.
 *
 * jsdom limitation (spec F-03): real FullCalendar grid rendering, view-class
 * toggling, and pointer-event geometry are NOT testable in unit/integration
 * tests. This E2E file is the authoritative test for those behaviors.
 *
 * Convention mirrors existing tests/e2e/*.spec.ts files:
 *   - Uses `test` from './fixtures/console-errors' (console-error guard fixture)
 *   - Uses pre-authenticated global storageState (playwright.config.ts)
 *   - HashRouter: navigate via `page.goto('/#/workspaces/{id}/calendar')`
 *   - Workspace created via REST in beforeAll and deleted in afterAll
 */

import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { newAdminApiContext } from './fixtures/admin-api';

// ── Workspace lifecycle helpers ────────────────────────────────────────────────

// REST setup/teardown authenticates with the SHARED admin session
// (fixtures/admin-api.ts). Do NOT add a POST /api/v1/auth/login here to get a
// bearer token: login re-mints the single-slot session_token_hash and silently
// invalidates the storageState cookie for every spec that runs later.
// scripts/check-e2e-login-crosstalk.sh enforces this.

/**
 * Create a throwaway workspace and return its ID.
 * The workspace name includes a timestamp to avoid collisions across retries.
 */
async function createTestWorkspace(): Promise<string> {
  const ctx = await newAdminApiContext();
  try {
    const name = `E2E Calendar Workspace ${Date.now()}`;
    const res = await ctx.post('/api/v1/workspaces', {
      data: { name },
    });
    if (!res.ok()) {
      const body = await res.text();
      throw new Error(`calendar.spec.ts: createWorkspace failed ${res.status()}: ${body}`);
    }
    const ws = (await res.json()) as { id: string };
    return ws.id;
  } finally {
    await ctx.dispose();
  }
}

/**
 * Delete a workspace by ID (best-effort — ignore failures in cleanup).
 */
async function deleteTestWorkspace(workspaceId: string): Promise<void> {
  const ctx = await newAdminApiContext();
  try {
    await ctx.delete(`/api/v1/workspaces/${encodeURIComponent(workspaceId)}`);
  } catch {
    // Best-effort cleanup; do not fail the test.
  } finally {
    await ctx.dispose();
  }
}

// ── Test state ────────────────────────────────────────────────────────────────

let workspaceId: string;

// ── Setup / teardown ──────────────────────────────────────────────────────────

test.beforeAll(async () => {
  workspaceId = await createTestWorkspace();
});

test.afterAll(async () => {
  if (workspaceId) {
    await deleteTestWorkspace(workspaceId);
  }
});

// ── Helper: navigate to the calendar tab ────────────────────────────────────

/**
 * Navigate to the workspace Calendar tab and wait for it to mount.
 *
 * FullCalendar v6 renders a `.fc` wrapper element on mount. We wait for it
 * before asserting on any calendar-specific content. The lazy `CalendarScreen`
 * chunk is loaded on first visit, which may take 2–5 s on first load.
 *
 * Resilient to an empty workspace (no tasks / no milestones): the grid always
 * renders per spec FR-001 / SC-001.
 */
async function navigateToCalendar(page: import('@playwright/test').Page): Promise<void> {
  const fc = page.locator('.fc');
  const loadError = page.getByText('Failed to load workspace');
  // The workspace is created in beforeAll, so a "Failed to load workspace" banner
  // is a transient workspace-GET failure (observed under CI load), not a missing
  // workspace. Reload and retry instead of timing out 30s on a missing .fc. Up to
  // 3 attempts; a persistent failure still fails clearly on the final assertion.
  for (let attempt = 0; attempt < 3; attempt++) {
    await page.goto(`/#/workspaces/${workspaceId}/calendar`);
    // Resolve as soon as EITHER the calendar mounts OR the error banner appears.
    await Promise.race([
      expect(fc).toBeVisible({ timeout: 15_000 }).catch(() => {}),
      expect(loadError).toBeVisible({ timeout: 15_000 }).catch(() => {}),
    ]);
    if (await fc.isVisible()) return;
    // Brief backoff so a transient gateway/SPA hiccup can clear before retrying.
    await page.waitForTimeout(1_500);
  }
  // Persistent failure — surface a clear, final assertion.
  await expect(fc).toBeVisible({ timeout: 30_000 });
}

/**
 * Select Month through the real toolbar control. SP-39 (side-panel-shell-spec.md
 * §10 Wave 3): the Calendar docks on WEEK by default, so every Month assertion
 * must select Month first. Month renders the compact in-place grid
 * (CalendarMonthGrid, `calendar-month-grid`); FullCalendar's own DOM stays
 * mounted but hidden while Month is active, so Month assertions target the
 * grid's test ids, never `.fc-*` selectors.
 */
async function selectMonthView(page: import('@playwright/test').Page): Promise<void> {
  const monthBtn = page.getByTestId('calendar-view-dayGridMonth');
  await expect(monthBtn).toBeVisible({ timeout: 10_000 });
  await monthBtn.click();
  await expect(page.getByTestId('calendar-month-grid')).toBeVisible({ timeout: 10_000 });
}

/** Local YYYY-MM-DD for the day `offset` days after this week's Monday (the grid is Monday-first, firstDay=1). */
function dayOfCurrentWeek(offset: number): string {
  const d = new Date();
  d.setDate(d.getDate() - ((d.getDay() + 6) % 7) + offset);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

// ── Tests ─────────────────────────────────────────────────────────────────────

test(
  '(a) calendar grid renders even with no tasks or milestones',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / SC-001 / FR-001 / US-1/AS-1
    // BDD: Given a workspace with no tasks and no milestones,
    // When I open the Calendar tab,
    // Then the month grid renders with weekday headers and day cells — always.

    await navigateToCalendar(page);

    // The toolbar we built (CalendarToolbar.tsx) should also be visible
    await expect(page.getByTestId('calendar-toolbar')).toBeVisible({ timeout: 10_000 });

    // SP-39: Week is the DEFAULT view (the grid still renders with no events).
    await expect(page.locator('.fc-timeGridWeek-view')).toBeVisible({ timeout: 10_000 });

    // Selecting Month through the toolbar renders the month grid and its day
    // cells with no tasks or milestones (SC-001) — always.
    await selectMonthView(page);
    await expect(
      page.locator('[data-testid^="calendar-month-day-"]').first(),
    ).toBeVisible({ timeout: 10_000 });
  },
);

test(
  '(b) Month view has day cells and weekday header row',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / SC-001 / US-1/AS-1
    // BDD: The grid must have weekday headers + day cells (28–31 per SC-001).

    await navigateToCalendar(page);
    await selectMonthView(page);

    // Weekday header row (Mon, Tue, ... Sun): the first child of the month grid
    // (CalendarMonthGrid's day-of-week row, one span per weekday).
    const dayHeaders = page
      .getByTestId('calendar-month-grid')
      .locator(':scope > div')
      .first()
      .locator('span');
    await expect(dayHeaders.first()).toBeVisible({ timeout: 10_000 });
    // There must be exactly 7 column headers (one per weekday)
    await expect(dayHeaders).toHaveCount(7, { timeout: 10_000 });

    // Day cells — the month grid renders between 28 and 42 day cells
    const dayCells = page.locator('[data-testid^="calendar-month-day-"]');
    const cellCount = await dayCells.count();
    expect(cellCount).toBeGreaterThanOrEqual(28);
    expect(cellCount).toBeLessThanOrEqual(42);
  },
);

test(
  '(c) switch to Week view renders the time-grid (timeGridWeek)',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / SC-003 / FR-006 / US-2/AS-1
    // BDD: When I select Week via the toolbar, timeGridWeek renders the week grid.

    await navigateToCalendar(page);

    // Click the Week tab button via testid
    const weekBtn = page.getByTestId('calendar-view-timeGridWeek');
    await expect(weekBtn).toBeVisible({ timeout: 10_000 });
    await weekBtn.click();

    // FullCalendar adds fc-timeGridWeek-view to the view container
    await expect(page.locator('.fc-timeGridWeek-view')).toBeVisible({ timeout: 10_000 });

    // Month view class must be gone
    await expect(page.locator('.fc-dayGridMonth-view')).not.toBeVisible({ timeout: 5_000 });
  },
);

test(
  '(d) switch to Day view renders the time-grid (timeGridDay)',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / SC-003 / FR-006 / US-2/AS-1
    // BDD: When I select Day via the toolbar, timeGridDay renders.

    await navigateToCalendar(page);

    const dayBtn = page.getByTestId('calendar-view-timeGridDay');
    await expect(dayBtn).toBeVisible({ timeout: 10_000 });
    await dayBtn.click();

    await expect(page.locator('.fc-timeGridDay-view')).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('.fc-dayGridMonth-view')).not.toBeVisible({ timeout: 5_000 });
  },
);

test(
  '(e) Agenda view is not offered — the toolbar switches only Day/Week/Month (SP-39)',
  async ({ page }) => {
    // Traces to: side-panel-shell-spec.md §10 Wave 3 Calendar row / SP-39
    // ("Day/Week/Month all user-selectable"). The workspace-calendar spec's
    // original four-view model (Agenda/listWeek) is superseded: SP-39 dropped
    // Agenda (commit 7e8fce1b3 deleted listWeek outright).
    // BDD: When I open the Calendar toolbar, Then Agenda is not offered and
    // the view switcher holds exactly Month, Week and Day.

    await navigateToCalendar(page);

    await expect(page.getByTestId('calendar-view-timeGridWeek')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('calendar-view-listWeek')).toHaveCount(0);
    await expect(page.locator('[data-testid^="calendar-view-"]')).toHaveCount(3);
    await expect(page.locator('.fc-listWeek-view')).toHaveCount(0);
  },
);

test(
  '(f) switch back to Month view after visiting other views',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / SC-003 / FR-006
    // BDD: Switching views and returning to Month restores the month daygrid.

    await navigateToCalendar(page);

    // Go to Week
    await page.getByTestId('calendar-view-timeGridWeek').click();
    await expect(page.locator('.fc-timeGridWeek-view')).toBeVisible({ timeout: 10_000 });

    // Return to Month through the toolbar: the month grid is back and the
    // week time-grid is gone (SP-39).
    await selectMonthView(page);
    await expect(page.locator('.fc-timeGridWeek-view')).not.toBeVisible({ timeout: 5_000 });
  },
);

test(
  '(g) toolbar prev / next / today buttons are present and clickable',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / FR-006 / US-2/AS-2
    // BDD: Clicking prev / next / today navigates the calendar period.

    await navigateToCalendar(page);

    const prevBtn = page.getByTestId('calendar-prev');
    const nextBtn = page.getByTestId('calendar-next');
    const todayBtn = page.getByTestId('calendar-today');

    await expect(prevBtn).toBeVisible({ timeout: 10_000 });
    await expect(nextBtn).toBeVisible({ timeout: 10_000 });
    await expect(todayBtn).toBeVisible({ timeout: 10_000 });

    // Click next — the view should re-render (title changes)
    const titleBefore = await page.getByTestId('calendar-title').textContent();
    await nextBtn.click();
    // Give FC a moment to update the title
    await page.waitForTimeout(500);
    const titleAfter = await page.getByTestId('calendar-title').textContent();
    // The period title must have changed
    expect(titleAfter).not.toBe(titleBefore);

    // Click today — should return to the current period
    await todayBtn.click();
    await page.waitForTimeout(500);
    const titleToday = await page.getByTestId('calendar-title').textContent();
    // After today, title should match what it was before we clicked next
    expect(titleToday).toBe(titleBefore);
  },
);

test(
  '(h) New-task button opens the create slide-over',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / FR-012 / US-4/AS-1
    // BDD: Clicking "New task" in the toolbar opens CreateTaskSlideOver.
    //
    // CreateTaskSlideOver renders a Sheet panel (src/components/ui/sheet.tsx).
    // When open, Radix Sheet renders a [data-state="open"] dialog element.

    await navigateToCalendar(page);

    const newTaskBtn = page.getByTestId('calendar-new-task');
    await expect(newTaskBtn).toBeVisible({ timeout: 10_000 });
    await newTaskBtn.click();

    // CreateTaskSlideOver uses Radix Sheet — look for a Sheet dialog in 'open' state.
    // The SheetContent renders as role="dialog" with data-state="open" when visible.
    const slideOver = page.locator('[role="dialog"][data-state="open"]');
    await expect(slideOver).toBeVisible({ timeout: 10_000 });

    // The Create Task form must have a Title field (CreateTaskSlideOver renders it)
    await expect(page.getByLabel(/title/i)).toBeVisible({ timeout: 5_000 });
  },
);

test(
  '(i) all three view tabs (Month/Week/Day) are present in the toolbar',
  async ({ page }) => {
    // Traces to: side-panel-shell-spec.md SP-39 (Day/Week/Month user-selectable;
    // Agenda dropped) / workspace-calendar-fullcalendar-spec.md FR-006 / US-2/AS-1
    // BDD: Month, Week and Day are reachable via the toolbar; Agenda is not.

    await navigateToCalendar(page);

    await expect(page.getByTestId('calendar-view-dayGridMonth')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('calendar-view-timeGridWeek')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('calendar-view-timeGridDay')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('calendar-view-listWeek')).toHaveCount(0);
  },
);

// ── Task REST API helper (LLM-independent) ────────────────────────────────────

/**
 * Create a task with a due date via the REST API.
 * Returns the created task object `{ id, due, ... }`.
 * Uses the shared admin session (fixtures/admin-api.ts).
 */
async function createTaskWithDue(
  wsId: string,
  title: string,
  dueDate: string, // YYYY-MM-DD
): Promise<{ id: string; due: string }> {
  const ctx = await newAdminApiContext();
  try {
    // `due` is a date-time string (contract: format date-time). Send local midnight UTC.
    const dueIso = new Date(`${dueDate}T00:00:00Z`).toISOString();
    const res = await ctx.post('/api/v1/tasks', {
      data: {
        title,
        workspace_id: wsId,
        due: dueIso,
        surface: 'user',
        // Operator decision D-C (2026-09-11): criteria AND a definition of
        // done are mandatory at creation, and the DoD must be DISTINCT from
        // the criteria (GOAL-FR-021/FR-047/FR-048). Without both, POST /tasks
        // answers 400. This task is a calendar CHIP fixture — never
        // dispatched, never judged — so both lists are the smallest honest
        // pair that satisfies the gate.
        criteria: [
          {
            kind: 'prose',
            text: 'the task is due on the day it was created for',
            author: { kind: 'user', id: 'admin' },
            status: 'pending',
          },
        ],
        dod: [
          {
            kind: 'prose',
            text: 'the due date is recorded on the task',
            author: { kind: 'user', id: 'admin' },
            status: 'pending',
          },
        ],
      },
    });
    if (!res.ok()) {
      const body = await res.text();
      throw new Error(`createTaskWithDue failed ${res.status()}: ${body}`);
    }
    return (await res.json()) as { id: string; due: string };
  } finally {
    await ctx.dispose();
  }
}

/**
 * Delete a task by ID (cleanup with retries).
 *
 * NOT silently best-effort: a swallowed DELETE failure would leak the task
 * into this file's shared workspace and turn every LATER test's empty-state
 * precondition (`calendar-empty-note` visible) into a spurious failure that
 * points at the wrong test. Cleanup therefore retries once, treats 404 as
 * already-deleted success, and on persistent failure makes the leak VISIBLE
 * (annotation on the current test + the failing response attached to the
 * report) instead of throwing from a finally block — a cleanup throw would
 * mask an original in-test failure and make triage harder.
 */
async function deleteTask(taskId: string): Promise<void> {
  const ctx = await newAdminApiContext();
  try {
    let lastFailure = '';
    for (let attempt = 0; attempt < 2; attempt++) {
      if (attempt > 0) {
        await new Promise((resolve) => setTimeout(resolve, 2_000));
      }
      try {
        const res = await ctx.delete(`/api/v1/tasks/${encodeURIComponent(taskId)}`);
        if (res.ok() || res.status() === 404) return;
        lastFailure = `DELETE /tasks/${taskId} answered ${res.status()}: ${(await res.text()).slice(0, 300)}`;
      } catch (err) {
        lastFailure = `DELETE /tasks/${taskId} threw: ${err instanceof Error ? err.message : String(err)}`;
      }
    }
    test.info().annotations.push({
      type: 'cleanup-failure',
      description:
        `deleteTask failed after 2 attempts — task ${taskId} LEAKS into later tests' ` +
        `empty-state preconditions in this file's shared workspace: ${lastFailure}`,
    });
    test.info().attach('deleteTask-failure.txt', {
      body: lastFailure,
      contentType: 'text/plain',
    });
  } finally {
    await ctx.dispose();
  }
}

/**
 * Fetch a task by ID and return its `due` field.
 */
async function fetchTaskDue(taskId: string): Promise<string | null> {
  const ctx = await newAdminApiContext();
  try {
    const res = await ctx.get(`/api/v1/tasks/${encodeURIComponent(taskId)}`);
    if (!res.ok()) return null;
    const t = (await res.json()) as { due?: string };
    return t.due ?? null;
  } finally {
    await ctx.dispose();
  }
}

// ── (j) Drag reschedule — seeds task via REST, drags chip, asserts persistence ─

test(
  '(j) drag a task chip to another day and assert it persists after reload',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / US-3/AS-1 / DS-2 row 1 / FR-008
    // BDD: Given a task seeded via REST with a due date this week,
    // When its chip is dragged to another day in Week view,
    // Then after reload the chip is on the new day (persisted).
    //
    // SP-39 (side-panel-shell-spec.md §10 Wave 3): Month is now the compact
    // status-dot grid with no draggable chips, and Week is the default view, so
    // drag-to-reschedule is exercised in WEEK view — the due chip sits in the
    // all-day row and is dragged to another day's all-day cell. The persisted-
    // date assertion is unchanged.
    //
    // LLM-independent: no agent turns.

    test.setTimeout(90_000);

    // Seed a task due on Wednesday of the CURRENT week (Monday-first) so the
    // chip is in the default Week view; the drag target is that Friday.
    const dueDate = dayOfCurrentWeek(2);
    let taskId: string;
    try {
      const task = await createTaskWithDue(workspaceId, 'E2E drag reschedule', dueDate);
      taskId = task.id;
    } catch (err) {
      // Tasks endpoint not available — a missing/broken implementation is RED
      // by policy, not a skip ("use … a BLOCKED message so CI shows red, not
      // skipped" — fixtures/skip-tracking.ts). Converted 2026-09-16 from a raw
      // test.skip() that bypassed the skip gate entirely.
      throw new Error(
        `BLOCKED: createTaskWithDue failed — tasks endpoint unavailable: ${err}. ` +
        'The drag assertions are meaningless without a seeded task, and an unavailable ' +
        'tasks endpoint is an implementation or environment gap the skip policy requires ' +
        'to fail, not skip green.',
        { cause: err },
      );
    }

    try {
      await navigateToCalendar(page);

      // Wait for the task chip to appear (FullCalendar renders chips as .fc-event)
      const chipLocator = page.locator('.fc-event', { hasText: 'E2E drag reschedule' });
      await expect(chipLocator).toBeVisible({ timeout: 15_000 });

      // Find the Friday all-day cell of this week in Week view to drag onto.
      // FullCalendar all-day cells carry a data-date attribute "YYYY-MM-DD".
      const targetDate = dayOfCurrentWeek(4);
      const targetCell = page.locator(`.fc-daygrid-day[data-date="${targetDate}"]`);

      // If the target cell is not in view, the grid precondition is unmet —
      // see the BLOCKED throw below for why that is a defect, not a skip.
      const cellVisible = await targetCell.isVisible({ timeout: 5_000 }).catch(() => false);
      if (!cellVisible) {
        // Every day of the current week is rendered by the default Week view,
        // so an absent cell means the grid rendered the wrong week or did not
        // render at all. That is a defect: RED, not a skip. (Converted
        // 2026-09-16 from a raw test.skip() that bypassed the skip gate.)
        throw new Error(
          `BLOCKED: target ${targetDate} all-day cell not visible in the rendered Week view — grid precondition unmet. ` +
          'The default Week view always renders all seven days of the current week, so an absent ' +
          'cell means the calendar rendered the wrong week or the grid did not render — a ' +
          'defect, not a skip condition.',
        );
      }

      // Perform the drag — from chip bounding box centre to the target day cell centre
      const chipBox = await chipLocator.first().boundingBox();
      const cellBox = await targetCell.boundingBox();

      // Precondition: bounding boxes must be obtainable from a rendered grid
      expect(chipBox, 'chip bounding box must be obtainable from rendered grid').toBeTruthy();
      expect(cellBox, 'target cell bounding box must be obtainable from rendered grid').toBeTruthy();
      if (!chipBox || !cellBox) return; // type-narrowing only; test already failed above if null

      const fromX = chipBox.x + chipBox.width / 2;
      const fromY = chipBox.y + chipBox.height / 2;
      const toX = cellBox.x + cellBox.width / 2;
      const toY = cellBox.y + cellBox.height / 2;

      // Drag: mouse down on chip → move → mouse up on target cell
      await page.mouse.move(fromX, fromY);
      await page.mouse.down();
      // Intermediate steps help Playwright trigger FC's drag-to-reschedule
      await page.mouse.move(fromX + (toX - fromX) / 2, fromY + (toY - fromY) / 2, { steps: 5 });
      await page.mouse.move(toX, toY, { steps: 5 });
      await page.mouse.up();

      // Wait for the drag to settle and the PATCH to fire
      await page.waitForTimeout(2000);

      // Reload the page and verify the chip is on the new date
      await navigateToCalendar(page);
      await page.waitForTimeout(1000);

      // The chip should still be on the new day after reload
      // Verify via the API that the due date was updated
      const updatedDue = await fetchTaskDue(taskId);
      // updatedDue must be non-null — a null read means the endpoint didn't persist the drag
      expect(updatedDue, 'fetchTaskDue must return a non-null due after drag-persist').toBeTruthy();
      if (updatedDue) {
        const updatedDate = new Date(updatedDue);
        // Allow both the UTC date and local date (depending on how the server stores it)
        const updatedDateStr = `${updatedDate.getUTCFullYear()}-${String(updatedDate.getUTCMonth() + 1).padStart(2, '0')}-${String(updatedDate.getUTCDate()).padStart(2, '0')}`;
        expect(updatedDateStr).toBe(targetDate);
      }
      await expect(
        page.locator('.fc-event', { hasText: 'E2E drag reschedule' }),
      ).toBeVisible({ timeout: 10_000 });
    } finally {
      await deleteTask(taskId!);
    }
  },
);

// ── (k) Revert on failure — route-intercept 500 on PATCH ─────────────────────

test(
  '(k) revert-on-failure: when PATCH returns 500 the chip reverts to its original day',
  async ({ page }) => {
    // Traces to: workspace-calendar-fullcalendar-spec.md §9 #22 / US-3/AS-5 / DS-2 row 4 / FR-010
    // BDD: Given a gateway that returns 500 on PATCH tasks/{id},
    // When I drag a due task chip to another day (Week view — SP-39: Month has
    // no draggable chips and Week is the default view),
    // Then the chip snaps back to its original day and an error toast appears.
    //
    // LLM-independent: no agent turns; route intercepted via Playwright's page.route.

    test.setTimeout(90_000);

    // Due on Wednesday of the CURRENT week (Monday-first), dragged to Friday.
    const dueDate = dayOfCurrentWeek(2);
    let taskId: string;
    try {
      const task = await createTaskWithDue(workspaceId, 'E2E revert test', dueDate);
      taskId = task.id;
    } catch (err) {
      // Tasks endpoint not available — a missing/broken implementation is RED
      // by policy, not a skip ("use … a BLOCKED message so CI shows red, not
      // skipped" — fixtures/skip-tracking.ts). Converted 2026-09-16 from a raw
      // test.skip() that bypassed the skip gate entirely.
      throw new Error(
        `BLOCKED: createTaskWithDue failed — tasks endpoint unavailable: ${err}. ` +
        'The revert-on-failure assertions are meaningless without a seeded task, and an ' +
        'unavailable tasks endpoint is an implementation or environment gap the skip policy ' +
        'requires to fail, not skip green.',
        { cause: err },
      );
    }

    try {
      await navigateToCalendar(page);

      const chipLocator = page.locator('.fc-event', { hasText: 'E2E revert test' });
      await expect(chipLocator).toBeVisible({ timeout: 15_000 });

      const targetDate = dayOfCurrentWeek(4);
      const targetCell = page.locator(`.fc-daygrid-day[data-date="${targetDate}"]`);

      const cellVisible = await targetCell.isVisible({ timeout: 5_000 }).catch(() => false);
      if (!cellVisible) {
        // Same reasoning as test (j)'s target-cell guard: every day of the
        // current week is rendered, so an absent cell is a rendering defect.
        // RED, not a skip. Converted 2026-09-16 from a raw test.skip() that
        // bypassed the gate.
        throw new Error(
          `BLOCKED: target ${targetDate} all-day cell not visible in the rendered Week view — grid precondition unmet. ` +
          'The default Week view always renders all seven days of the current week, so an absent ' +
          'cell means the calendar rendered the wrong week or the grid did not render — a ' +
          'defect, not a skip condition.',
        );
      }

      // Intercept all PATCH requests to /api/v1/tasks/* and return 500
      await page.route('**/api/v1/tasks/**', async (route) => {
        const method = route.request().method();
        if (method === 'PATCH') {
          await route.fulfill({
            status: 500,
            contentType: 'application/json',
            body: JSON.stringify({ error: 'simulated server error' }),
          });
        } else {
          // Pass through non-PATCH requests (GET etc.)
          await route.continue();
        }
      });

      const chipBox = await chipLocator.first().boundingBox();
      const cellBox = await targetCell.boundingBox();

      // Precondition: bounding boxes must be obtainable from a rendered grid
      expect(chipBox, 'chip bounding box must be obtainable from rendered grid').toBeTruthy();
      expect(cellBox, 'target cell bounding box must be obtainable from rendered grid').toBeTruthy();
      if (!chipBox || !cellBox) {
        await page.unrouteAll();
        return; // type-narrowing only; test already failed above if null
      }

      const fromX = chipBox.x + chipBox.width / 2;
      const fromY = chipBox.y + chipBox.height / 2;
      const toX = cellBox.x + cellBox.width / 2;
      const toY = cellBox.y + cellBox.height / 2;

      await page.mouse.move(fromX, fromY);
      await page.mouse.down();
      await page.mouse.move(fromX + (toX - fromX) / 2, fromY + (toY - fromY) / 2, { steps: 5 });
      await page.mouse.move(toX, toY, { steps: 5 });
      await page.mouse.up();

      // Wait for the revert + error toast to appear
      await page.waitForTimeout(2000);

      // The chip must have reverted to the original day (Wednesday)
      const sourceCell = page.locator(`.fc-daygrid-day[data-date="${dueDate}"]`);
      await expect(sourceCell.locator('.fc-event', { hasText: 'E2E revert test' })).toBeVisible({
        timeout: 10_000,
      });

      // An error toast with the specific "Couldn't reschedule" message must appear.
      // Asserting the text prevents stray success toasts from producing false positives (FR-010).
      await expect(page.getByText("Couldn't reschedule")).toBeVisible({ timeout: 10_000 });

      // Remove the route intercept
      await page.unrouteAll();
    } finally {
      await deleteTask(taskId!);
    }
  },
);

// ── Visual-audit regression checks (#2066 F73 / #2068 F79) ────────────────────
//
// Unit tests run in jsdom and cannot measure layout. These real-browser checks
// pin the two Mac visual-audit findings:
//   F73 — the empty "nothing scheduled" note is a normal-flow block ABOVE the
//         grid (never an overlay on it), and the grid reclaims the note's
//         space when a task appears without a window resize (FullCalendar must
//         re-measure — FullCalendarView's showEmptyHint → updateSize effect).
//   F79 — the "all-day" label and the hour labels share one computed font size.
//
// ORACLES are derived from the audit brief and the documented fix contracts,
// NOT from running the code:
//   - Header uniformity: all seven day headers must share one layout (all one
//     line, or all weekday-over-date) with no header taller than the others.
//     The theme's own contract (fullcalendar-theme.css: "min-content breaks at
//     every space, so EVERY label stacks the same way"; one line only inside
//     the 5.5em container query) makes BOTH modes legal — uniformity is the
//     requirement. Line counts come from Range line-box rects, not CSS math.
//   - Font parity: #2068's fix contract ("Hour labels and the 'all-day' label
//     share one rule") — exact equality of the computed font-size strings.
//   - Note above the grid: F73's fix contract ("A normal-flow block ABOVE the
//     grid, never an overlay on it" — the old overlay hid "1:00 PM" at 768px
//     and cut "10:00 AM" to "10:0" at 375px).
//   - Grid inside the panel: F73's overflow failure mode ("the grid keeps its
//     old height and runs past the bottom of the panel by the note's height").
//   - Reclaim (round-2 corrected mechanism): the measurable element is the
//     slots table — with expandRows, FullCalendar renders it with an inline
//     `height: minHeight` where minHeight is the scroll grid's OWN measured
//     clientHeight (@fullcalendar/timegrid internal.js TimeColsSlats render),
//     while the scroller around it is CSS-driven (.fc-scroller-liquid
//     { height: 100% }). FullCalendar's scroll grid DOES re-measure whenever
//     its own React tree updates (SimpleScrollGrid.componentDidUpdate →
//     handleSizing), e.g. when events arrive — it is NOT true that only
//     updateSize can re-measure. The audited F73 bug is the note (a SIBLING
//     of the <FullCalendar> element in fc-sovereign-wrapper) mounting or
//     unmounting WITHOUT such an update reaching the scroll grid, so the
//     table keeps the height measured before the DOM around it changed;
//     FullCalendarView's showEmptyHint → updateSize effect is the fix that
//     forces the re-measure. The reclaim is only OBSERVABLE when the grid
//     has SURPLUS height (the 24h grid is 48 slot rows × 2rem = 1536px plus
//     col headers and the all-day row), so the transition checks run at a
//     tall viewport (1900px) where the rows are stretched, and assert in
//     BOTH states that the slots table fills its scroller (within 1px), and
//     across the transition that the table GROWS by the note's height. At
//     overflow heights both states scroll and the re-measure is visually a
//     no-op — a short viewport would make check (5) unmeasurable.
//
// Mid-test task visibility (no resize, no remount, no reload): the app's own
// focus-refetch. TanStack focusManager listens for 'visibilitychange' on
// window (@tanstack/query-core focusManager.ts) and refetches ACTIVE queries
// that are STALE (shouldFetchOn → isStale → staleTime). The tasks query goes
// stale after 30s (CalendarScreen.tsx staleTime: 30_000), so the test waits
// 31s and dispatches window.dispatchEvent(new Event('visibilitychange')) —
// the same signal a user returning to the window produces. The note then
// disappears through the LIVE showEmptyHint effect, the exact code path the
// F73 fix added.

/** The three window widths of the Mac visual audit (#2066 F73 / #2068 F79). */
const AUDIT_WIDTHS = [375, 768, 1280] as const;

/**
 * Window height per audited width for the empty-state layout checks. The
 * brief pins the widths; these are realistic heights per device class
 * (phone / tablet portrait / laptop).
 */
const AUDIT_VIEWPORT_HEIGHTS: Record<(typeof AUDIT_WIDTHS)[number], number> = {
  375: 667,
  768: 1024,
  1280: 800,
};

/**
 * Tall viewport for the empty→non-empty transition checks. The 24h timegrid
 * renders 48 slot rows × 2rem = 1536px (theme rule `.fc-timegrid-slot`), plus
 * col headers and the all-day row (~1620px total): below that container height
 * the grid overflows and scrolls, and the reclaim is not measurable (see the
 * oracle note above). 1900px leaves ~250px of stretch surplus.
 */
const RECLAIM_VIEWPORT_HEIGHT = 1900;

/** Which calendar surface an audit check runs on. */
type AuditSurface = 'full' | 'docked';

/** URL of the calendar on one surface. Full view: the workspace Calendar tab. Docked: the Calendar side panel over Chat (wave 3, SP-40). */
function surfaceUrl(surface: AuditSurface): string {
  return surface === 'full'
    ? `/#/workspaces/${workspaceId}/calendar`
    : `/#/workspaces/${workspaceId}/chat?panel=calendar`;
}

/**
 * Open the calendar on one surface at one window size, with NOTHING scheduled.
 *
 * Always lands on a FRESH document (goto + reload): the SPA's tasks-query cache
 * is in-memory, and a hash-only navigation can arrive at a same-document state
 * whose cached list still shows a task a previous test deleted. The
 * empty-state precondition must come from the server, not from the cache.
 *
 * FullCalendar docks on Week by default (SP-39) on BOTH surfaces — the docked
 * panel renders the same CalendarScreen as the workspace tab (panel-shell
 * registry.tsx wires CalendarPanel → CalendarScreen).
 *
 * Returns the surface root: the docked panel's complementary landmark, or the
 * page body for the full workspace tab.
 */
async function openEmptyCalendar(
  page: import('@playwright/test').Page,
  surface: AuditSurface,
  width: (typeof AUDIT_WIDTHS)[number],
  height: number,
): Promise<import('@playwright/test').Locator> {
  await page.setViewportSize({ width, height });
  await page.goto(surfaceUrl(surface));
  await page.reload();

  const surfaceRoot =
    surface === 'docked'
      ? page.getByRole('complementary', { name: 'Calendar', exact: true })
      : page.locator('body');

  // Same transient-failure contract as navigateToCalendar: a "Failed to load
  // workspace" banner under CI load is transient — reload and retry instead of
  // timing out on a missing grid.
  const weekView = surfaceRoot.locator('.fc-timeGridWeek-view');
  const loadError = page.getByText('Failed to load workspace');
  for (let attempt = 0; attempt < 3; attempt++) {
    await Promise.race([
      expect(weekView).toBeVisible({ timeout: 15_000 }).catch(() => {}),
      expect(loadError).toBeVisible({ timeout: 15_000 }).catch(() => {}),
    ]);
    if (await weekView.isVisible()) break;
    await page.reload();
    await page.waitForTimeout(1_500);
  }
  await expect(weekView).toBeVisible({ timeout: 30_000 });

  // Measure after fonts have settled, as the visual-audit harness did
  // (document.fonts.ready + a short settle) — not mid font swap.
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(300);
  return surfaceRoot;
}

// ── Measurement plumbing (single evaluate, structured result) ────────────────

interface AuditRect {
  x: number;
  y: number;
  right: number;
  bottom: number;
}

interface CalendarAudit {
  headers: {
    count: number;
    heights: number[];
    /** Visual line count per header cushion (Range line-box rects — CSS-independent). */
    lines: number[];
    /**
     * Labels whose rendered text extends past their own column cell by more
     * than 1px. Scrollgrid cells have NO overflow:hidden (verified: the only
     * overflow:hidden rules in FC's injected CSS are on .fc-scroller-harness
     * and h-event chips), so a too-wide label is not clipped — it visibly
     * overflows into the neighbouring column. The measurement therefore
     * compares the text's line boxes against the cell box (1px sub-pixel
     * tolerance) instead of scrollWidth, which on a shrink-to-fit inline-block
     * cushion never reports the overflow.
     */
    overflowingCells: string[];
  };
  allDay: {
    text: string;
    fontSize: string | null;
  };
  hourLabels: {
    count: number;
    fontSize: string | null;
    boxes: Array<AuditRect & { text: string }>;
  };
  note: AuditRect | null;
  fc: AuditRect | null;
  panel: AuditRect | null;
  scroller: (AuditRect & { clientHeight: number; slotsTableHeight: number }) | null;
}

/**
 * Measure the rendered Week grid for the audit checks. One synchronous
 * evaluate so a React re-render between reads cannot mix two layout states.
 *
 * Hour labels are filtered to those visible inside their scroller's vertical
 * band — the same filter the visual-audit harness used (labels scrolled out of
 * view cannot overlap anything the user sees).
 */
async function measureCalendar(page: import('@playwright/test').Page): Promise<CalendarAudit> {
  return page.evaluate<CalendarAudit>(() => {
    const round = (n: number) => Math.round(n * 100) / 100;
    const boxOf = (el: Element): AuditRect => {
      const r = el.getBoundingClientRect();
      return { x: round(r.x), y: round(r.y), right: round(r.right), bottom: round(r.bottom) };
    };

    const cushions = Array.from(
      document.querySelectorAll<HTMLElement>('.fc .fc-col-header-cell-cushion'),
    );
    const lineRectsOf = (el: HTMLElement): DOMRect[] => {
      const range = document.createRange();
      range.selectNodeContents(el);
      return Array.from(range.getClientRects()).filter((r) => r.width > 0 && r.height > 0);
    };
    const lineCount = (el: HTMLElement): number =>
      new Set(lineRectsOf(el).map((r) => Math.round(r.top))).size;
    // Labels whose text extends past their own column cell (the <th>) by more
    // than 1px. There is no overflow:hidden on scrollgrid cells, so this is
    // VISIBLE overflow into the neighbouring column, not clipping — and it is
    // invisible to the cushion's own scrollWidth (a shrink-to-fit inline-block
    // grows with its content).
    const overflowingCells: string[] = [];
    for (const c of cushions) {
      const th = c.closest('th');
      if (!th) continue;
      const tb = th.getBoundingClientRect();
      for (const r of lineRectsOf(c)) {
        const pastRight = r.right - tb.right;
        const pastLeft = tb.left - r.left;
        if (pastRight > 1 || pastLeft > 1) {
          overflowingCells.push(
            `${(c.textContent ?? '').trim()} extends ${round(Math.max(pastRight, pastLeft))}px past its cell`,
          );
          break;
        }
      }
    }

    const visibleInScroller = (el: HTMLElement): boolean => {
      const s = el.closest('.fc-scroller');
      if (!s) return false;
      const b = el.getBoundingClientRect();
      const sb = s.getBoundingClientRect();
      return b.bottom > sb.top && b.top < sb.bottom;
    };
    const labelEls = Array.from(
      document.querySelectorAll<HTMLElement>('.fc .fc-timegrid-slot-label-cushion'),
    ).filter(visibleInScroller);

    const allDayEl = document.querySelector<HTMLElement>('.fc .fc-timegrid-axis-cushion');
    const noteEl = document.querySelector<HTMLElement>('[data-testid="calendar-empty-note"]');
    const fcEl = document.querySelector<HTMLElement>('.fc');
    const panelEl = document.querySelector<HTMLElement>('[data-testid="calendar-grid"]');
    const scrollerEl = labelEls.length > 0 ? labelEls[0].closest('.fc-scroller') : null;

    return {
      headers: {
        count: cushions.length,
        heights: cushions.map((c) => round(c.getBoundingClientRect().height)),
        lines: cushions.map(lineCount),
        overflowingCells,
      },
      allDay: {
        text: (allDayEl?.textContent ?? '').trim(),
        fontSize: allDayEl ? getComputedStyle(allDayEl).fontSize : null,
      },
      hourLabels: {
        count: labelEls.length,
        fontSize: labelEls.length > 0 ? getComputedStyle(labelEls[0]).fontSize : null,
        boxes: labelEls.map((el) => ({ text: (el.textContent ?? '').trim(), ...boxOf(el) })),
      },
      note: noteEl ? boxOf(noteEl) : null,
      fc: fcEl ? boxOf(fcEl) : null,
      panel: panelEl ? boxOf(panelEl) : null,
      scroller:
        scrollerEl !== null
          ? {
              ...boxOf(scrollerEl),
              clientHeight: scrollerEl.clientHeight,
              // The slots table inside THIS scroller — the element whose
              // inline height FullCalendar computes (expandRows →
              // `height: minHeight`, minHeight = its own measured clientHeight,
              // @fullcalendar/timegrid internal.js TimeColsSlats render).
              slotsTableHeight: (() => {
                const table = scrollerEl.querySelector<HTMLElement>('.fc-timegrid-slots table');
                return table ? round(table.getBoundingClientRect().height) : 0;
              })(),
            }
          : null,
    };
  });
}

/** Rectangle intersection test (shared edge = no overlap). */
function rectsOverlap(a: AuditRect, b: AuditRect): boolean {
  return !(a.right <= b.x || b.right <= a.x || a.bottom <= b.y || b.bottom <= a.y);
}

// ── (l) Empty-state layout contract — full view and docked panel ─────────────

for (const surface of ['full', 'docked'] as const) {
  const surfaceLabel = surface === 'full' ? 'full view' : 'docked panel';
  const letter = surface === 'full' ? 'l' : 'm';

  for (const width of AUDIT_WIDTHS) {
    test(
      `(${letter}) visual audit #2066/#2068 ${surfaceLabel} @ ${width}px: uniform day headers, ` +
        'matching all-day/hour font sizes, note above the grid, grid inside the panel',
      async ({ page }) => {
        // Traces to: #2066 F73 / #2068 F79 (Mac visual audit) — checks 1–4 on
        // the empty Week view at one audited width on one surface.
        const surfaceRoot = await openEmptyCalendar(
          page,
          surface,
          width,
          AUDIT_VIEWPORT_HEIGHTS[width],
        );

        // Precondition: the empty note is rendered (nothing scheduled) — it is
        // the subject of checks 3 and 4's geometry.
        const note = surfaceRoot.locator('[data-testid="calendar-empty-note"]');
        await expect(note).toBeVisible({ timeout: 10_000 });

        const m = await measureCalendar(page);

        // (1) All seven day headers share ONE layout; no header taller than
        // the others. Both uniform modes are legal per the theme contract.
        expect(m.headers.count, 'the Week grid renders exactly seven day headers').toBe(7);
        const tallest = Math.max(...m.headers.heights);
        const shortest = Math.min(...m.headers.heights);
        expect(
          tallest - shortest,
          `day-header heights [${m.headers.heights.join(', ')}] — no header taller than ` +
            'the others (1px sub-pixel rounding allowed)',
        ).toBeLessThanOrEqual(1);
        expect(
          new Set(m.headers.lines).size,
          `day-header line counts [${m.headers.lines.join(', ')}] — all seven share one ` +
            'layout (all one line, or all weekday-over-date)',
        ).toBe(1);
        expect(
          m.headers.lines.every((n) => n >= 1),
          `line counts must be measurable on every header (got [${m.headers.lines.join(', ')}])`,
        ).toBe(true);
        expect(
          m.headers.overflowingCells,
          `day-header text extending past its own column cell (1px tolerance): ` +
            `[${m.headers.overflowingCells.join(', ')}]`,
        ).toEqual([]);

        // (2) The "all-day" label and an hour label have the SAME computed
        // font size — exact equality (#2068 F79).
        expect(
          m.allDay.text,
          'selector guard: the timegrid axis cushion must carry the all-day text',
        ).toMatch(/all-day/i);
        expect(
          m.hourLabels.count,
          'the Week grid must render hour labels inside the scroller',
        ).toBeGreaterThan(0);
        expect(
          m.allDay.fontSize,
          `all-day label font size ${m.allDay.fontSize} must equal the hour-label font size ` +
            `${m.hourLabels.fontSize} (computed values, exact)`,
        ).toBe(m.hourLabels.fontSize);

        // (3) The empty note sits ABOVE the grid and intersects no hour label
        // visible inside the scroller (#2066 F73).
        expect(m.note, 'the empty note must be rendered').not.toBeNull();
        expect(m.fc, 'the calendar grid must be rendered').not.toBeNull();
        expect(
          m.note!.bottom,
          `note bottom ${m.note!.bottom} must sit at or above the grid top ${m.fc!.y}`,
        ).toBeLessThanOrEqual(m.fc!.y + 1);
        const overlappingLabels = m.hourLabels.boxes
          .filter((l) => rectsOverlap(l, m.note!))
          .map((l) => `${l.text} @ (${l.x},${l.y})`);
        expect(
          overlappingLabels,
          `hour labels visible in the scroller intersecting the note: ` +
            `[${overlappingLabels.join(', ')}]`,
        ).toEqual([]);

        // (4) The grid stays inside its panel (F73's overflow failure mode).
        expect(m.panel, 'the calendar panel container must be rendered').not.toBeNull();
        expect(
          m.fc!.bottom,
          `grid bottom ${m.fc!.bottom} must not run past the panel bottom ${m.panel!.bottom}`,
        ).toBeLessThanOrEqual(m.panel!.bottom + 1);
        expect(
          m.fc!.y,
          `grid top ${m.fc!.y} must not start above the panel top ${m.panel!.y}`,
        ).toBeGreaterThanOrEqual(m.panel!.y - 1);
      },
    );
  }
}

// ── (n) Empty → non-empty WITHOUT a window resize — the F73 reclaim ──────────

for (const surface of ['full', 'docked'] as const) {
  const surfaceLabel = surface === 'full' ? 'full view' : 'docked panel';
  const letter = surface === 'full' ? 'n' : 'o';

  for (const width of AUDIT_WIDTHS) {
    test(
      `(${letter}) visual audit #2066 F73 ${surfaceLabel} @ ${width}px: a task created via the ` +
        'API removes the note and the grid reclaims its space — no window resize',
      async ({ page }) => {
        // Traces to: #2066 F73 — the updateSize contract: when the empty note
        // disappears on a LIVE grid (no resize, no remount, no reload),
        // FullCalendar must re-measure so the grid reclaims the note's space
        // instead of leaving a gap (or, in the reverse direction, running past
        // the panel bottom).
        test.setTimeout(150_000);

        const surfaceRoot = await openEmptyCalendar(
          page,
          surface,
          width,
          RECLAIM_VIEWPORT_HEIGHT,
        );

        // Empty precondition (from the server — openEmptyCalendar forces a
        // fresh document), then capture the BEFORE geometry.
        const note = surfaceRoot.locator('[data-testid="calendar-empty-note"]');
        await expect(note).toBeVisible({ timeout: 10_000 });
        const before = await measureCalendar(page);
        expect(
          before.scroller,
          'the timegrid scroller must be measurable in the empty state',
        ).not.toBeNull();
        // BEFORE state (note shown): the grid must already fill its
        // note-squeezed container. This is the half of the audited bug the
        // note-APPEARS direction would break — the grid keeping the taller
        // height it measured before the note existed. Without this, a stale
        // height on the BEFORE side would only show up as an inflated "growth".
        expect(
          Math.abs(before.scroller!.slotsTableHeight - before.scroller!.clientHeight),
          `BEFORE the transition the slots table must fill its scroller: table ` +
            `${before.scroller!.slotsTableHeight}px vs scroller clientHeight ` +
            `${before.scroller!.clientHeight}px (1px tolerance)`,
        ).toBeLessThanOrEqual(1);

        // Create the task through the API mid-test (the spec's existing REST
        // helpers) — due Wednesday of the current week so the chip lands in
        // the rendered Week view.
        const title = `E2E visual audit ${surface} ${width}px`;
        const dueDate = dayOfCurrentWeek(2);
        let taskId: string;
        try {
          const task = await createTaskWithDue(workspaceId, title, dueDate);
          taskId = task.id;
        } catch (err) {
          // Tasks endpoint not available — RED by policy, not a skip (same
          // contract as tests (j)/(k) above).
          throw new Error(
            `BLOCKED: createTaskWithDue failed — tasks endpoint unavailable: ${err}. ` +
              'The reclaim assertions are meaningless without a seeded task, and an ' +
              'unavailable tasks endpoint is an implementation or environment gap the ' +
              'skip policy requires to fail, not skip green.',
            { cause: err },
          );
        }

        try {
          // The tasks query goes stale 30s after its fetch (staleTime: 30_000,
          // CalendarScreen.tsx). Wait out the staleness window, then fire the
          // app's OWN focus-refetch signal. No viewport change happens from
          // here on — the note must disappear through the live showEmptyHint
          // effect, which is exactly the code path that must call updateSize.
          await page.waitForTimeout(31_000);
          await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));

          // Non-empty: the task's chip must arrive in the grid…
          await expect(
            surfaceRoot.locator('.fc-event', { hasText: title }).first(),
          ).toBeVisible({ timeout: 20_000 });
          // …and the note must go away.
          await expect(note).toBeHidden({ timeout: 15_000 });

          const after = await measureCalendar(page);
          expect(
            after.note,
            'the empty note must be gone from the DOM (unmounted, not merely invisible)',
          ).toBeNull();
          expect(after.headers.count, 'the Week grid must still render seven day headers').toBe(
            7,
          );
          expect(
            after.scroller,
            'the timegrid scroller must still be measurable with tasks present',
          ).not.toBeNull();

          // The grid reclaims the space (F73): the slots table — the element
          // whose height FullCalendar computes — must GROW by the note's
          // height…
          expect(
            after.scroller!.slotsTableHeight,
            `the slots table must grow when the note leaves (the reclaim): ` +
              `before=${before.scroller!.slotsTableHeight}px ` +
              `after=${after.scroller!.slotsTableHeight}px`,
          ).toBeGreaterThan(before.scroller!.slotsTableHeight + 1);
          // …and must exactly fill the scroller in the new state (within 1px):
          // a stale height would leave a gap where the note was, and this is
          // the assertion that fails if the updateSize effect is removed.
          // (No scrollHeight comparison: scrollHeight is defined as at least
          // clientHeight, so a "scrollHeight fills clientHeight" assertion can
          // never fail and proves nothing.)
          expect(
            Math.abs(after.scroller!.slotsTableHeight - after.scroller!.clientHeight),
            `AFTER the transition the slots table must fill its scroller: table ` +
              `${after.scroller!.slotsTableHeight}px vs scroller clientHeight ` +
              `${after.scroller!.clientHeight}px (1px tolerance)`,
          ).toBeLessThanOrEqual(1);
          // …and the grid stays inside the panel.
          expect(
            after.fc!.bottom,
            `grid bottom ${after.fc!.bottom} must not run past the panel bottom ` +
              `${after.panel!.bottom} after the transition`,
          ).toBeLessThanOrEqual(after.panel!.bottom + 1);
        } finally {
          await deleteTask(taskId);
        }
      },
    );
  }
}
