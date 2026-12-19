// New regression (re-aim: no). Oracle: settings-redesign-spec.md FR-070:
// every visible control on a 390px touch phone has at least a 44x44 tap area.
// This case pins ONLY Learn more in Add MCP Server; S-68 stays unchanged.
// The unchanged FR-070 helper from 6f38d25e5 recognizes only data-ds-action
// pseudo layers, so it cannot measure arbitrary inline-link hit regions.
// Team-lead's bounded ruling instead requires a marker-independent 0.5px
// elementFromPoint grid: measure where a finger lands, not a CSS mechanism.
import { expect } from '@playwright/test';
import { test, openPage } from './fixtures/skills-tools-native';

test('FR-070: Add MCP Server Learn more has a real 44x44 tap area on a 390px touch phone', async ({ browser, native }, info) => {
  const context = await browser.newContext({
    storageState: await native.gateway.browserStorageState(),
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
  });
  const page = await context.newPage();
  try {
    await openPage(page, native, 'External tools');
    expect(await page.evaluate(() => ({ width: innerWidth, coarse: matchMedia('(pointer: coarse)').matches })),
      'instrument: a real 390px coarse-pointer phone, not viewport-only').toEqual({ width: 390, coarse: true });
    await page.getByRole('button', { name: 'Add service', exact: true }).tap();
    const sheet = page.getByTestId('mcp-sheet');
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole('heading', { name: 'Add MCP Server', exact: true })).toBeVisible();
    const link = sheet.getByRole('link', { name: 'Learn more', exact: true });
    await expect(link, 'one real Learn more anchor in this sheet').toHaveCount(1);
    await expect(link).toBeVisible();
    // Trial waits for stable, tappable sheet geometry without following its URL.
    await link.tap({ trial: true });
    const geometry = await link.evaluate((anchor) => {
      const rect = anchor.getBoundingClientRect();
      const step = 0.5; // Dispatcher-prescribed physical hit-grid resolution.
      const margin = 44; // FR-070 floor, not an observed product measurement.
      const region = {
        left: Math.max(0, Math.floor((rect.left - margin) / step) * step),
        top: Math.max(0, Math.floor((rect.top - margin) / step) * step),
        right: Math.min(innerWidth - step, Math.ceil((rect.right + margin) / step) * step),
        bottom: Math.min(innerHeight - step, Math.ceil((rect.bottom + margin) / step) * step),
      };
      const controlSelector = 'a[href], button, input:not([type="hidden"]), select, textarea, summary, [role="button"], [role="switch"], [role="combobox"], [role="checkbox"], [role="radio"], [role="option"], [role="tab"], [role="slider"], [tabindex]:not([tabindex="-1"])';
      const isAnchor = (hit: Element | null) => hit !== null && (hit === anchor || anchor.contains(hit));
      let left = Infinity, top = Infinity, right = -Infinity, bottom = -Infinity;
      let hits = 0, searchBoundaryHits = 0;
      for (let y = region.top; y <= region.bottom; y += step) {
        for (let x = region.left; x <= region.right; x += step) {
          if (!isAnchor(document.elementFromPoint(x, y))) continue;
          hits++;
          left = Math.min(left, x); top = Math.min(top, y);
          right = Math.max(right, x); bottom = Math.max(bottom, y);
          if (x === region.left || x === region.right || y === region.top || y === region.bottom) searchBoundaryHits++;
        }
      }
      let stolenPoints = 0, uncoveredPoints = 0;
      const otherControls = new Set<string>();
      // Probe the whole measured box again, including holes between link hits.
      for (let y = top; y <= bottom; y += step) {
        for (let x = left; x <= right; x += step) {
          const hit = document.elementFromPoint(x, y);
          if (isAnchor(hit)) continue;
          uncoveredPoints++;
          const other = hit?.closest(controlSelector);
          if (other && other !== anchor && !anchor.contains(other)) {
            stolenPoints++;
            otherControls.add(other.getAttribute('aria-label') ?? other.textContent?.trim() ?? other.tagName);
          }
        }
      }
      return {
        text: anchor.textContent?.trim(), step, hits, searchBoundaryHits,
        drawn: { width: rect.width, height: rect.height },
        tap: { width: hits ? right - left : 0, height: hits ? bottom - top : 0 },
        box: hits ? { left, top, right, bottom } : null,
        stolenPoints, uncoveredPoints, otherControls: [...otherControls].sort(),
      };
    });
    await info.attach('learn-more-touch-geometry', { body: JSON.stringify(geometry), contentType: 'application/json' });
    await info.attach('learn-more-touch-phone', { body: await page.screenshot(), contentType: 'image/png' });
    expect(geometry.text, 'measured only the uniquely located link').toBe('Learn more');
    expect(geometry.hits, 'the hit-test instrument found the actual anchor').toBeGreaterThan(0);
    expect(geometry.searchBoundaryHits, 'search window must contain the complete measured hit area').toBe(0);
    expect([geometry.tap].filter(({ width, height }) => width < 44 || height < 44),
      `FR-070: Learn more tap area >=44x44; measured ${geometry.tap.width}x${geometry.tap.height}; no rounding up`).toEqual([]);
    expect({ stolenPoints: geometry.stolenPoints, otherControls: geometry.otherControls },
      'FR-070: no point inside the measured Learn more tap box belongs to a neighbouring control')
      .toEqual({ stolenPoints: 0, otherControls: [] });
    expect(geometry.uncoveredPoints, 'a solid tap box, not disconnected hits joined across an untappable gap').toBe(0);
  } finally {
    await context.close();
  }
});
