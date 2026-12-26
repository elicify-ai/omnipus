import { expect, type Page } from '@playwright/test';

/** Read the zoom pill's percent (PREREQUISITE: it reads a percent at all). */
export async function readZoomPercent(page: Page): Promise<number> {
  const text = (await page.getByTestId('zoomable-view-percent').innerText()).trim();
  const match = text.match(/(\d+)/);
  expect(match, `PREREQUISITE: zoom control reads a percent, got ${JSON.stringify(text)}`).not.toBeNull();
  return Number(match![1]);
}

type Box = { x: number; y: number; width: number; height: number } | null;

function boxesStable(a: Box[], b: Box[]): boolean {
  if (a.length !== b.length) return false;
  return a.every((box, i) => {
    const other = b[i]!;
    if ((box === null) !== (other === null)) return false;
    if (box === null) return true;
    return (
      Math.abs(box.x - other.x) <= 0.5 &&
      Math.abs(box.y - other.y) <= 0.5 &&
      Math.abs(box.width - other.width) <= 0.5 &&
      Math.abs(box.height - other.height) <= 0.5
    );
  });
}

export interface GraphSettledOptions {
  /** The seeded delegation-line count the canvas must show (the US-9 seed has six). */
  lines: number;
  /** The team-card node ids whose boxes must hold still (each `team-node-<id>`). */
  nodeIds: string[];
}

/**
 * Wait until the team graph is safe to measure or drag. The delegation
 * lines and the opening frame arrive asynchronously: the graph lays out
 * once before the seeded lines load, and the rows are arranged again when
 * they land (the spec's resize contract speaks of the loaded model). A row
 * that measures or drags straight after opening would see a moving picture.
 *
 * Settled means ALL of:
 * - the seeded delegation lines are rendered (`lines` many `.react-flow__edge`);
 * - the zoom percent and every node box read the same on two consecutive
 *   samples (position stability, not zoom alone — a row measures and drags
 *   node boxes);
 *
 * Exhausting the sampling window without one agreeing pair THROWS — an
 * unsettled graph must fail the row loudly, never let it measure (checker
 * c8371047a5, finding 2: the old helper returned successfully after eight
 * unstable samples).
 */
export async function graphSettled(page: Page, opts: GraphSettledOptions): Promise<void> {
  await expect
    .poll(() => page.locator('.react-flow__edge').count(), { timeout: 30_000 })
    .toBe(opts.lines);
  let lastZoom = Number.NaN;
  let lastBoxes: Box[] = [];
  for (let sample = 0; sample < 8; sample++) {
    const zoom = await readZoomPercent(page);
    const boxes = await Promise.all(
      opts.nodeIds.map((id) => page.getByTestId(`team-node-${id}`).boundingBox()),
    );
    if (sample > 0 && zoom === lastZoom && boxesStable(boxes, lastBoxes)) return;
    lastZoom = zoom;
    lastBoxes = boxes;
    await page.waitForTimeout(200);
  }
  throw new Error(
    'graphSettled: the graph never settled — the zoom percent and the node positions ' +
      'did not hold steady across two consecutive samples within 8 reads',
  );
}
