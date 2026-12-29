/**
 * uat-browser-panel.spec.ts — UAT Group C, "The live browser panel"
 * (docs/internal/specs/browser-rework-uat-plan.md §4, UAT-13 … UAT-18).
 *
 * These cases drive the panel through the real UI, not direct tool calls.
 * UAT-13 through UAT-15 start a private gateway and loopback fixture; the
 * shared-control rows drive native browser tools through a scripted chat turn.
 *
 * Why this file uses the panel launcher, not an agent tool-call row.
 * browser-live-video.spec.ts (the pre-existing WebRTC spec) asks Jim to
 * serve_web + navigate + click and then clicks "Watch live" on the resulting
 * tool-call row. That is a fine way to prove the agent path, but it makes every
 * panel assertion depend on a live LLM emitting three specific tool calls. The
 * panel has its OWN, agent-independent entry point — ChatControls.tsx's
 * "Open browser" launcher (ADR-039 D-A1) — which creates a session and attaches
 * the live view against a lazily-created blank tab. Group C is about the PANEL,
 * so the panel's own launcher is the honest door to come in through, and a
 * failure here can never be blamed on the model.
 *
 * The honesty bar these cases are written against (plan §1.2, §4 Group C
 * preamble, ADR-061):
 *   - The JPEG screencast fallback was DELETED on purpose. An <img> whose src is
 *     swapped 30x/second is visually indistinguishable from video, so whenever
 *     the fast path failed the panel silently degraded and looked completely
 *     normal. Every case below therefore asserts on the WebRTC <video> sink
 *     specifically, and treats the appearance of data-testid="browser-live-img"
 *     as a hard failure rather than a pass.
 *   - "No error appeared" is never a pass. Each test asserts a positive,
 *     measured observation (decoded frame counts, changed pixels, a landing URL,
 *     a specific chip label, a specific error string).
 */

import * as fs from 'fs';
import * as path from 'path';
import { expect, type Page, type Locator, type TestInfo } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { WsFrame, type WsFrame as GatewayFrame } from '../../src/lib/api/generated/ws-schemas';
import type { operations } from '../../src/lib/api/generated/openapi-types';
import {
  browserLivePanel,
  browserLiveFrame,
  browserLiveVideo,
  assistantMessages,
  browserLiveImgFallback,
  chatInput,
  selectAgent,
  userMessages,
  waitForConnected,
} from './fixtures/selectors';
import { restoreAdminSession } from './fixtures/admin-api';
import { fixtureMarker, PANEL_CHAT_BOUND, withOldLivePanel, type FixturePage, type OldLivePanel } from './fixtures/old-live-panel';
import {
  installWebrtcDebug,
  logWebrtcDebug,
} from './fixtures/webrtc-debug';

/**
 * Record an observation. Attached to the Playwright report AND printed to
 * stdout — a UAT run is reported by a human from what was actually observed,
 * so the observations must survive outside the HTML report.
 */
async function note(testInfo: TestInfo, name: string, body: string): Promise<void> {
  console.log(`[UAT ${testInfo.title.split(' ')[0]}] ${name}: ${body.replace(/\n/g, ' | ')}`);
  await testInfo.attach(name, { body, contentType: 'text/plain' });
}

/**
 * Open a chat that BELONGS TO A WORKSPACE, and return that workspace's id.
 *
 * This is not incidental setup — it is a real finding from the first run of this
 * file, recorded here so the next reader does not rediscover it. Opening the
 * panel from the plain `/` chat (a session with no workspace) is REFUSED, with:
 *
 *   agent "jim" is on more than one workspace's team, so which workspace's
 *   browser — and whose live logins — this panel would show is ambiguous; it is
 *   refused rather than guessed. Open this panel from a chat that belongs to
 *   the workspace you mean
 *
 * That is D1 FR-033's ambiguity refusal doing exactly what it should (and it is
 * a good message — it names the agent, the reason, and the fix). Under the
 * rework a browser belongs to a WORKSPACE, so a workspace-less chat has no
 * browser to show. Every case below therefore enters through a workspace chat.
 *
 * The DEFAULT workspace is used deliberately in preference to the plan's
 * Alpha/Bravo fixture: panel-opened tabs are workspace-scoped and visible to
 * every agent on that workspace, so driving the panel inside Alpha would inject
 * tabs into the very workspace the ownership cases (UAT-01…UAT-12) are counting.
 */
async function openWorkspaceChat(page: Page): Promise<string> {
  await refreshSession(page);
  const res = await page.request.get('/api/v1/workspaces');
  if (!res.ok()) throw new Error(`BLOCKED: GET /api/v1/workspaces returned ${res.status()}`);
  const list = (await res.json()) as Array<{ id: string; name: string; is_default?: boolean }>;
  if (list.length === 0) throw new Error('BLOCKED: no workspaces exist — the panel has no browser to show');
  const ws = list.find((w) => w.is_default) ?? list[0];
  await page.goto(`/#/workspaces/${ws.id}/chat`);
  return ws.id;
}

/**
 * Bind the current chat to its workspace by sending one message, then stop the
 * turn immediately.
 *
 * Why this is necessary, and why it is itself a finding (see the report):
 * pkg/gateway/browser_ws.go's `sessionWorkspaceID` resolves the panel's
 * workspace from the CHAT SESSION'S OWN meta on disk (ADR-075 FR-017) — the
 * client never gets to name a workspace, because a workspace's browser holds
 * that workspace's live logins. But a session only acquires a workspace when a
 * message is sent through it (src/store/chat.ts forwards
 * `metadata.workspace_id`), and ChatControls' "Open browser" launcher creates
 * its session with `POST /sessions {agent_id}` alone (src/lib/api.ts's
 * `createSession`) — no workspace. So on a BRAND-NEW workspace chat the
 * launcher produces a workspace-less session and the panel refuses as
 * ambiguous, telling the operator to "open this panel from a chat that belongs
 * to the workspace you mean" — which is exactly where they already are.
 *
 * Sending a message first is the user-visible workaround, so that is what a
 * human tester would end up doing, and so it is what this fixture does.
 */
async function bindChatToWorkspace(page: Page): Promise<void> {
  const input = chatInput(page);
  await expect(input).toBeVisible({ timeout: 15_000 });
  await input.fill('hi');
  await input.press('Enter');
  await expect(userMessages(page).last()).toBeVisible({ timeout: 60_000 });
  // Stop the turn straight away — a running turn puts the panel's drive chip
  // into "{agent} is browsing…" and would contaminate the control-state case.
  const stop = page.locator('[data-testid="stop-btn"]');
  if (await stop.isVisible().catch(() => false)) {
    await stop.click({ timeout: 5_000 }).catch(() => undefined);
  }
  await expect(stop).toBeHidden({ timeout: 120_000 });
}

/**
 * The gateway keeps ONE session per user (`UserConfig.SessionTokenHash` is a
 * single slot — pkg/gateway/rest_auth.go calls it "the single-slot
 * session_token_hash"), and the harness's globalSetup logs in as `admin` on
 * every invocation. During a UAT with several testers driving the same gateway,
 * any other run starting invalidates this run's cookie mid-test, and the panel
 * then reports, correctly, "Your session expired — reload the page to
 * reconnect."
 *
 * That is an environment collision, not a product defect and not a panel
 * defect, so it must never be reported as either.
 *
 * The repair must not itself be a login. `POST /api/v1/auth/login` re-mints the
 * single slot, so a spec that logs in to save itself evicts the NEXT tester —
 * the exact crosstalk `scripts/check-e2e-login-crosstalk.sh` forbids, and the
 * cause of the 2026-08-28 create-agent incident. `restoreAdminSession` instead
 * copies the shared storageState file forward into this context, minting
 * nothing: it recovers the case a spec legitimately can (this context is stale,
 * the shared session on disk is current) and leaves the case it must not
 * "recover" — the shared session is genuinely gone — to be reported as BLOCKED
 * by the eviction handling at each call site.
 */
async function refreshSession(page: Page): Promise<void> {
  await restoreAdminSession(page);
}

/** Did this failure come from another tester's login evicting ours? */
function isSessionEviction(message: string | null): boolean {
  return message !== null && /session expired/i.test(message);
}

/**
 * Did the product REFUSE to open a browser because the machine is short of
 * memory? That is the admission control working as designed, not a defect, and
 * it must never be reported as one — but it also means the case did not run.
 *
 * It is distinguishable from every other failure by more than its wording: it
 * arrives in well under two seconds, because no browser was ever started.
 */
function isMemoryRefusal(message: string | null): boolean {
  return message !== null && /low on memory|no further browser tab can be opened/i.test(message);
}

/** ChatControls.tsx's agent-independent launcher (ADR-039 D-A1). */
const openBrowserButton = (page: Page) => page.getByRole('button', { name: 'Open browser' });

/** BrowserLiveView.tsx Row B — the omnibox. Reflects the ACTIVE TAB's real url. */
const addressBar = (page: Page) => page.getByLabel('Address bar');

/** Either Retry affordance — both only render when displayError is non-null. */
const retryControl = (page: Page) =>
  page.locator('[data-testid="browser-live-retry"], [data-testid="browser-live-retry-overlay"]');

/** Drive the live browser from the panel's own omnibox, as a human would. */
async function navigateLiveBrowser(page: Page, url: string): Promise<void> {
  const bar = addressBar(page);
  await bar.click();
  await bar.fill(url);
  await bar.press('Enter');
}

/** Total frames the <video> element has EVER decoded — the honest FPS source. */
async function decodedFrames(video: Locator): Promise<number> {
  return video.evaluate((el) => {
    const v = el as HTMLVideoElement & {
      getVideoPlaybackQuality?: () => { totalVideoFrames: number };
      webkitDecodedFrameCount?: number;
    };
    if (typeof v.getVideoPlaybackQuality === 'function') {
      return v.getVideoPlaybackQuality().totalVideoFrames;
    }
    return v.webkitDecodedFrameCount ?? 0;
  });
}

interface Frame {
  /** Mean RGB of a grid of sample cells, in row-major order. */
  cells: number[];
  width: number;
  height: number;
  png: string;
}

/**
 * Draw the CURRENT decoded frame to an offscreen canvas and reduce it to a
 * coarse grid of per-cell mean luminance. Comparing grids (rather than one
 * average) is what makes "the page scrolled" distinguishable from "the whole
 * picture got slightly brighter".
 */
async function sampleFrame(video: Locator): Promise<Frame> {
  return video.evaluate((el) => {
    const v = el as HTMLVideoElement;
    const canvas = document.createElement('canvas');
    canvas.width = v.videoWidth || 1;
    canvas.height = v.videoHeight || 1;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('2D canvas context unavailable');
    ctx.drawImage(v, 0, 0, canvas.width, canvas.height);
    const COLS = 8;
    const ROWS = 8;
    const cw = Math.max(1, Math.floor(canvas.width / COLS));
    const ch = Math.max(1, Math.floor(canvas.height / ROWS));
    const cells: number[] = [];
    for (let r = 0; r < ROWS; r += 1) {
      for (let c = 0; c < COLS; c += 1) {
        const d = ctx.getImageData(c * cw, r * ch, cw, ch).data;
        let sum = 0;
        let n = 0;
        for (let i = 0; i < d.length; i += 4) {
          sum += 0.299 * d[i] + 0.587 * d[i + 1] + 0.114 * d[i + 2];
          n += 1;
        }
        cells.push(sum / n);
      }
    }
    return { cells, width: canvas.width, height: canvas.height, png: canvas.toDataURL('image/png') };
  });
}

/**
 * Save a captured frame as a PNG. Attached to the report, and ALSO written to
 * UAT_ARTIFACT_DIR when set — `test-results/` is wiped at the start of every
 * Playwright run, and during a UAT several testers drive the same checkout, so
 * an artifact that only lives there can be gone before it is read.
 */
async function saveFrame(testInfo: TestInfo, name: string, frame: Frame): Promise<void> {
  const png = Buffer.from(frame.png.split(',')[1] ?? '', 'base64');
  await testInfo.attach(name, { body: png, contentType: 'image/png' });
  const dir = process.env.UAT_ARTIFACT_DIR;
  if (dir) {
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, name), png);
  }
}

/** Number of grid cells whose luminance moved by more than `threshold`. */
function changedCells(a: Frame, b: Frame, threshold = 6): number {
  let n = 0;
  for (let i = 0; i < Math.min(a.cells.length, b.cells.length); i += 1) {
    if (Math.abs(a.cells[i] - b.cells[i]) > threshold) n += 1;
  }
  return n;
}

/** Mean luminance across the whole grid — guards "changed, but it's all black". */
function meanLuminance(f: Frame): number {
  return f.cells.reduce((s, v) => s + v, 0) / f.cells.length;
}

/**
 * Where a given element sits on a page, measured by rendering that SAME page in
 * THIS Playwright browser at the SAME viewport as the remote capture.
 *
 * This is the oracle for "the click landed where I clicked". Without an
 * independent source for the target's coordinates the only alternative is to
 * click somewhere and accept whatever happens, which is precisely the silent
 * failure UAT-14 names: the picture is behind the real page, the click hits
 * whatever is now under that coordinate, and the result gets blamed on the site.
 */
async function coordsOnPage(
  page: Page,
  url: string,
  viewport: { width: number; height: number },
  selector: string,
): Promise<{ x: number; y: number }> {
  const probe = await page.context().newPage();
  try {
    await probe.setViewportSize(viewport);
    await probe.goto(url, { waitUntil: 'domcontentloaded', timeout: 30_000 });
    const box = await probe.locator(selector).first().boundingBox();
    if (!box) throw new Error(`coordsOnPage: ${selector} has no bounding box on ${url}`);
    return { x: Math.round(box.x + box.width / 2), y: Math.round(box.y + box.height / 2) };
  } finally {
    await probe.close();
  }
}

/**
 * Mean luminance of ONE rectangle of the current decoded frame, in the REMOTE
 * page's own pixel coordinates.
 *
 * The 8x8 whole-frame grid is too coarse for a small, local repaint — a few
 * characters appearing in a text field move a full-frame cell by well under a
 * unit. Measuring only the rectangle that is supposed to change makes
 * "the page responded" observable without lowering the threshold to the point
 * where encoder noise would satisfy it.
 */
async function sampleRegion(
  video: Locator,
  rect: { x: number; y: number; width: number; height: number },
): Promise<number> {
  return video.evaluate((el, r) => {
    const v = el as HTMLVideoElement;
    const canvas = document.createElement('canvas');
    canvas.width = v.videoWidth || 1;
    canvas.height = v.videoHeight || 1;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('2D canvas context unavailable');
    ctx.drawImage(v, 0, 0, canvas.width, canvas.height);
    const x = Math.max(0, Math.min(canvas.width - 1, Math.round(r.x)));
    const y = Math.max(0, Math.min(canvas.height - 1, Math.round(r.y)));
    const w = Math.max(1, Math.min(canvas.width - x, Math.round(r.width)));
    const h = Math.max(1, Math.min(canvas.height - y, Math.round(r.height)));
    const d = ctx.getImageData(x, y, w, h).data;
    let sum = 0;
    let n = 0;
    for (let i = 0; i < d.length; i += 4) {
      sum += 0.299 * d[i] + 0.587 * d[i + 1] + 0.114 * d[i + 2];
      n += 1;
    }
    return sum / n;
  }, rect);
}

/** An element's full rectangle on a page rendered at the capture's viewport. */
async function rectOnPage(
  page: Page,
  url: string,
  viewport: { width: number; height: number },
  selector: string,
): Promise<{ x: number; y: number; width: number; height: number }> {
  const probe = await page.context().newPage();
  try {
    await probe.setViewportSize(viewport);
    await probe.goto(url, { waitUntil: 'domcontentloaded', timeout: 30_000 });
    const box = await probe.locator(selector).first().boundingBox();
    if (!box) throw new Error(`rectOnPage: ${selector} has no bounding box on ${url}`);
    return box;
  } finally {
    await probe.close();
  }
}

/**
 * Click a point in the REMOTE page's coordinate space by mapping it onto the
 * live view's capture surface. The surface letterboxes the capture
 * (object-contain), so the mapping is scale + offset, mirroring
 * computeObjectContainRect in BrowserLiveView.tsx.
 */
async function clickRemotePoint(page: Page, remote: { x: number; y: number }): Promise<void> {
  const frame = browserLiveFrame(page);
  const video = browserLiveVideo(page);
  const box = await frame.boundingBox();
  if (!box) throw new Error('clickRemotePoint: the live frame has no bounding box');
  const media = await video.evaluate((el) => {
    const v = el as HTMLVideoElement;
    return { w: v.videoWidth, h: v.videoHeight };
  });
  const scale = Math.min(box.width / media.w, box.height / media.h);
  const drawnW = media.w * scale;
  const drawnH = media.h * scale;
  const offX = box.x + (box.width - drawnW) / 2;
  const offY = box.y + (box.height - drawnH) / 2;
  await page.mouse.click(offX + remote.x * scale, offY + remote.y * scale);
}

/** Check input admission independently of picture or resize state (#2334 B1/Q5). */
async function waitForLiveInput(page: Page): Promise<void> {
  await expect(
    page.getByText('Resizing browser. Input will resume when the new picture is ready.'),
    'the old resize banner must not come back: input no longer waits for a new picture',
  ).toBeHidden({ timeout: 45_000 });
  const readyFrame = browserLivePanel(page)
    .locator('[data-input-mode="dedicated"][data-input-state="ready"]:not([data-input-blocked-by])')
    .getByTestId('browser-live-frame');
  await expect(readyFrame, 'the live panel must admit input before measuring remote actions').toBeVisible({ timeout: 45_000 });
}

// ─────────────────────────────────────────────────────────────────────────────

// Squad J instrumentation — patch RTCPeerConnection so the first oracle
// failure in any UAT case can dump pc/track/stats state. Idempotent.
test.beforeEach(async ({ page }) => {
  await installWebrtcDebug(page);
});

test.describe('UAT Group C — the live browser panel', () => {
  test('UAT-C0 — with no browser open yet, the panel says so rather than sitting blank', async ({
    page,
  }, testInfo) => {
    test.setTimeout(180_000);

    await openWorkspaceChat(page);
    await waitForConnected(page);
    await selectAgent(page, /Jim/i);
    await bindChatToWorkspace(page);
    await openBrowserButton(page).click();

    const panel = browserLivePanel(page);
    await expect(panel).toBeVisible({ timeout: 15_000 });

    // The moment the panel opens — before any frame can possibly have arrived —
    // it must SAY something. "Blank because nothing is open" and "blank because
    // it broke" must not look the same. The pre-attach branch renders either a
    // spinner with "Connecting to the live browser…" / "Starting live video…"
    // or an error with a Retry; a panel body with neither is the defect.
    const firstText = (await panel.innerText()).trim();
    await note(testInfo, 'panel-text-at-open', firstText);
    expect(
      firstText.length,
      'the live panel rendered NO text at all on open — a user cannot tell "nothing is open yet" from "it broke"',
    ).toBeGreaterThan(0);
    expect(
      /Connecting to the live browser|Starting live video|Waiting for the first frame|Retry|video/i.test(firstText),
      `the panel opened with text that explains nothing about its state: ${JSON.stringify(firstText.slice(0, 300))}`,
    ).toBe(true);

    // And it must not STAY in that state silently: within the first-frame
    // deadline it either shows live video or shows an error with a Retry.
    const video = browserLiveVideo(page);
    const settled = await Promise.race([
      video.waitFor({ state: 'attached', timeout: 120_000 }).then(() => 'video' as const).catch(() => null),
      retryControl(page).first().waitFor({ state: 'visible', timeout: 120_000 }).then(() => 'error' as const).catch(() => null),
    ]);
    const finalText = (await panel.innerText()).trim();
    await note(testInfo, 'panel-text-settled', `verdict=${settled}\n\n${finalText}`);
    expect(
      settled,
      'the panel neither attached live video nor surfaced an error with a Retry — it sat in an ' +
        'indeterminate state, which is the exact silent failure ADR-061 exists to prevent. ' +
        `Panel text was: ${JSON.stringify(finalText.slice(0, 400))}`,
    ).not.toBeNull();

    // Whatever it settled on, the deleted JPEG sink must never be what carried it.
    expect(
      await browserLiveImgFallback(page).count(),
      'the deleted JPEG <img> screencast sink (ADR-061) reappeared',
    ).toBe(0);
  });

});

async function openIsolatedLivePanel(page: Page, fixture: OldLivePanel): Promise<Locator> {
  const res = await page.request.get(`${fixture.gateway}/api/v1/workspaces`);
  expect(res.ok(), 'the isolated person session can list its own workspaces').toBe(true);
  const workspaces = await res.json() as operations['listWorkspaces']['responses'][200]['content']['application/json'];
  const workspace = workspaces.find((item) => item.is_default) ?? workspaces[0];
  if (!workspace) throw new Error('BLOCKED: no workspace for the isolated browser panel');
  await page.goto(`${fixture.gateway}/#/workspaces/${workspace.id}/chat`);
  await waitForConnected(page);
  await selectAgent(page, /Jim/i);
  const input = chatInput(page);
  await input.fill(fixture.bindPrompt);
  await input.press('Enter');
  await expect(assistantMessages(page).last()).toContainText(PANEL_CHAT_BOUND, { timeout: 30_000 });
  await expect(page.getByTestId('stop-btn')).toBeHidden();
  await openBrowserButton(page).click({ timeout: 15_000 });
  const video = browserLiveVideo(page);
  await expect(video, 'the real panel mounts the WebRTC video sink').toBeVisible({ timeout: 90_000 });
  await expect(browserLiveImgFallback(page), 'the deleted JPEG fallback must not appear').toHaveCount(0);
  await expect.poll(() => video.evaluate((el) => {
    const stream = (el as HTMLVideoElement).srcObject;
    return stream instanceof MediaStream ? stream.getVideoTracks().length : 0;
  }), { message: 'the sink receives one real WebRTC video track' }).toBe(1);
  return video;
}

async function waitForFixturePicture(video: Locator, route: FixturePage): Promise<void> {
  await expectVideoColor(video, 42, 42, fixtureMarker(route),
    `the decoded video shows the local /${route} page, not an earlier frame or an error page`);
}

async function expectVideoColor(video: Locator, x: number, y: number, color: string, message: string): Promise<void> {
  await expect.poll(() => video.evaluate((el, probe) => {
    const v = el as HTMLVideoElement;
    if (v.readyState < 2 || !v.videoWidth) return 255;
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('2D canvas unavailable');
    ctx.drawImage(v, probe.x, probe.y, 1, 1, 0, 0, 1, 1);
    const rgb = ctx.getImageData(0, 0, 1, 1).data;
    return Math.max(...[1, 3, 5].map((offset, channel) => Math.abs(rgb[channel] - parseInt(probe.color.slice(offset, offset + 2), 16))));
  }, { x, y, color }), { message, timeout: 15_000 }).toBeLessThanOrEqual(28); // Allows chroma subsampling and compression, not the other fixtures' colors.
}

async function showFixturePage(page: Page, video: Locator, fixture: OldLivePanel, route: FixturePage): Promise<void> {
  const url = `${fixture.site}/${route}`;
  await navigateLiveBrowser(page, url);
  await expect(addressBar(page)).toHaveValue(url, { timeout: 45_000 });
  await waitForFixturePicture(video, route);
  await waitForLiveInput(page);
}

type ScrollPresentation = { wheelTimes: number[]; frameTimes: number[] };
type ScrollRecorderWindow = Window & { stopScrollPresentation?: () => ScrollPresentation };

async function recordScrollPresentation(video: Locator) {
  await video.evaluate((v: HTMLVideoElement) => {
    const viewer = window as ScrollRecorderWindow;
    const wheelTimes: number[] = [];
    const frameTimes: number[] = [];
    const onWheel = () => wheelTimes.push(performance.now());
    let callback = v.requestVideoFrameCallback(function record(now) {
      frameTimes.push(now);
      callback = v.requestVideoFrameCallback(record);
    });
    window.addEventListener('wheel', onWheel, { capture: true, passive: true });
    viewer.stopScrollPresentation = () => {
      window.removeEventListener('wheel', onWheel, true);
      v.cancelVideoFrameCallback(callback);
      delete viewer.stopScrollPresentation;
      return { wheelTimes, frameTimes };
    };
  });
  return async () => video.evaluate(() => {
    const stop = (window as ScrollRecorderWindow).stopScrollPresentation;
    if (!stop) throw new Error('the viewer has no active scroll presentation recorder');
    return stop();
  });
}

async function expectSmoothScroll(presentation: ScrollPresentation, testInfo: TestInfo) {
  const { wheelTimes, frameTimes } = presentation;
  const start = wheelTimes[0] ?? 0;
  const end = wheelTimes.at(-1) ?? start;
  const shown = frameTimes.filter((now) => now >= start && now <= end);
  const edges = [start, ...shown, end];
  const longestPause = Math.max(...edges.slice(1).map((now, i) => now - edges[i]));
  const shownFps = end > start ? shown.length * 1000 / (end - start) : 0;
  await note(testInfo, 'scroll-presentation', `${shownFps.toFixed(2)} shown fps, longest pause ${longestPause.toFixed(2)} ms (${shown.length} pictures, ${wheelTimes.length} wheel steps)`);
  expect(wheelTimes, 'the presentation window spans all 50 viewer wheel steps').toHaveLength(50);
  // 500 ms is visibly disruptive at the 15 fps target (~67 ms/frame) but leaves room for runner jitter.
  expect(longestPause, 'scroll presentation longest pause must be at most 500 ms').toBeLessThanOrEqual(500);
  expect(shownFps, 'scroll presentation rate must be at least 13.5 shown fps').toBeGreaterThanOrEqual(13.5);
}

test.describe('UAT Group C — the live browser panel', () => {
  test('UAT-13 — video is smooth, and it is really video', async ({ page }, testInfo) => {
    test.setTimeout(300_000);
    await withOldLivePanel(page, testInfo, async (fixture) => {
      const video = await openIsolatedLivePanel(page, fixture);
      await showFixturePage(page, video, fixture, 'scroll');
      const loaded = await sampleFrame(video);
      await saveFrame(testInfo, 'frame-loaded.png', loaded);
      const lum = meanLuminance(loaded);
      expect(lum, 'the decoded page is not a black picture').toBeGreaterThan(8);

      const idleBefore = await decodedFrames(video);
      const idleT0 = Date.now();
      await page.waitForTimeout(5_000);
      await note(testInfo, 'idle-fps', `${(((await decodedFrames(video)) - idleBefore) * 1000 / (Date.now() - idleT0)).toFixed(2)} fps (diagnostic only)`);

      const box = await browserLiveFrame(page).boundingBox();
      if (!box) throw new Error('the live frame has no bounding box');
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      const before = await sampleFrame(video);
      const stopPresentation = await recordScrollPresentation(video);
      const decodedBefore = await decodedFrames(video);
      const started = Date.now();
      for (let i = 0; i < 50; i += 1) {
        await page.mouse.wheel(0, 120);
        await page.waitForTimeout(180);
      }
      const scrollSeconds = (Date.now() - started) / 1000;
      const fps = ((await decodedFrames(video)) - decodedBefore) / scrollSeconds;
      const presentation = await stopPresentation();
      const after = await sampleFrame(video);
      await saveFrame(testInfo, 'frame-before-scroll.png', before);
      await saveFrame(testInfo, 'frame-after-scroll.png', after);
      const moved = changedCells(before, after);
      await note(testInfo, 'scroll-response', `${moved}/64 cells changed, ${fps.toFixed(2)} fps over ${scrollSeconds.toFixed(1)}s`);
      await expectSmoothScroll(presentation, testInfo);
      if (moved <= 4 || fps < 13.5) await logWebrtcDebug(page, testInfo, 'uat-browser-panel:UAT-13:scroll');
      expect(moved, 'scrolling changes the decoded picture, not just the input or frame counters').toBeGreaterThan(4);
      expect(fps, 'scrolling must sustain 13.5 fps: the 15 fps pressure tier less 10% for window-end frame loss and runner jitter')
        .toBeGreaterThanOrEqual(13.5);
      await expect(browserLiveImgFallback(page)).toHaveCount(0);
    });
  });
});

async function captureViewport(video: Locator) {
  return video.evaluate((el: HTMLVideoElement) => ({ width: el.videoWidth, height: el.videoHeight }));
}

function rectCenter({ x, y, width, height }: { x: number; y: number; width: number; height: number }) {
  return { x: Math.round(x + width / 2), y: Math.round(y + height / 2) };
}

async function measureClickError(fixture: OldLivePanel, route: 'targets' | 'login', value: 'target' | 'username', aimed: { x: number; y: number }, testInfo: TestInfo) {
  const receipts = fixture.events.filter((event) => event.route === route && event.kind === 'human-click' && event.value === value);
  expect(receipts, `the page recorded exactly one ${value} click`).toHaveLength(1);
  const { clientX, clientY } = receipts[0];
  if (typeof clientX !== 'number' || typeof clientY !== 'number') {
    throw new Error(`the page did not report both client coordinates for the ${value} click`);
  }
  const dx = clientX - aimed.x;
  const dy = clientY - aimed.y;
  await note(testInfo, `${value}-click-position`, `aimed (${aimed.x},${aimed.y}), received (${clientX},${clientY}), dx=${dx}, dy=${dy} page pixels`);
  return { dx, dy };
}

function expectAccurateClick({ dx, dy }: { dx: number; dy: number }, target: string) {
  // Allow two page pixels per axis for rounding when scaling the panel to the remote viewport.
  expect(Math.abs(dx), `${target} click X error exceeds 2 page pixels`).toBeLessThanOrEqual(2);
  expect(Math.abs(dy), `${target} click Y error exceeds 2 page pixels`).toBeLessThanOrEqual(2);
}

test.describe('UAT Group C — the live browser panel', () => {
  test('UAT-14 — a click lands where you clicked, and the page responds', async ({ page }, testInfo) => {
    test.setTimeout(300_000);
    await withOldLivePanel(page, testInfo, async (fixture) => {
      const video = await openIsolatedLivePanel(page, fixture);
      await showFixturePage(page, video, fixture, 'targets');
      const media = await captureViewport(video);
      await note(testInfo, 'remote-viewport', JSON.stringify(media));
      // Independent geometry: render the fixture in another viewport of exactly
      // the decoded size. Its decoy is centred 40 CSS pixels to the right.
      const target = await coordsOnPage(page, `${fixture.site}/targets`, media, '#target');
      const started = Date.now();
      await clickRemotePoint(page, target);
      try {
        await expect(addressBar(page), 'the aimed click must reach /dropdown at this fixture’s exact port; /wrong is the decoy')
          .toHaveValue(`${fixture.site}/dropdown`, { timeout: 30_000 });
      } catch (error) {
        await logWebrtcDebug(page, testInfo, 'uat-browser-panel:UAT-14:click-miss');
        await saveFrame(testInfo, 'frame-after-missed-click.png', await sampleFrame(video));
        throw error;
      }
      await waitForFixturePicture(video, 'dropdown');
      expect(fixture.requests.filter((route) => route === '/dropdown' || route === '/wrong'),
        'the remote browser requested the right destination, once, and never its decoy').toEqual(['/dropdown']);
      await note(testInfo, 'click-to-navigation', `clicked (${target.x},${target.y}); local destination displayed in ${Date.now() - started}ms`);
      const targetError = await measureClickError(fixture, 'targets', 'target', target, testInfo);

      await showFixturePage(page, video, fixture, 'login');
      const field = await rectOnPage(page, `${fixture.site}/login`, await captureViewport(video), '#username');
      const fieldPoint = rectCenter(field);
      await clickRemotePoint(page, fieldPoint);
      await expect.poll(() => fixture.events.filter((event) => event.route === 'login'), {
        message: 'the remote username field actually received the focus click',
      }).toEqual([{ route: 'login', kind: 'human-click', value: 'username', clientX: expect.any(Number), clientY: expect.any(Number) }]);
      const fieldError = await measureClickError(fixture, 'login', 'username', fieldPoint, testInfo);
      const emptyField = await sampleRegion(video, field);
      const typedAt = Date.now();
      await page.keyboard.type('UATUATUAT');
      let respondedMs: number | null = null;
      for (let i = 0; i < 40; i += 1) {
        await page.waitForTimeout(100);
        if (Math.abs((await sampleRegion(video, field)) - emptyField) > 2) {
          respondedMs = Date.now() - typedAt;
          break;
        }
      }
      await saveFrame(testInfo, 'frame-after-typing.png', await sampleFrame(video));
      await note(testInfo, 'local-input-response', `visible username field response: ${respondedMs ?? 'none'} ms`);
      expect(respondedMs, 'the field must visibly repaint, not just receive keystrokes').not.toBeNull();
      expect(respondedMs ?? Number.POSITIVE_INFINITY, 'keystrokes must appear without the existing 1,500 ms lag failure')
        .toBeLessThan(1_500);
      await expect.poll(() => fixture.events.filter((event) => event.route === 'login' && event.kind === 'human-typed').at(-1)?.value,
        { message: 'the actual page received the exact text entered through the live panel' }).toBe('UATUATUAT');
      expectAccurateClick(targetError, 'target');
      expectAccurateClick(fieldError, 'username');
    });
  });
});

function observePanelChat(page: Page) {
  const received: GatewayFrame[] = [];
  page.on('websocket', (socket) => {
    if (new URL(socket.url()).pathname !== '/api/v1/chat/ws') return;
    socket.on('framereceived', ({ payload }) => {
      const frame = WsFrame.safeParse(JSON.parse(payload.toString()));
      if (frame.success) received.push(frame.data);
    });
  });
  return received;
}

async function startPanelExercise(page: Page, description: string) {
  const input = chatInput(page);
  await input.fill(`Live panel exercise: ${description}`);
  await input.press('Enter');
  await expect(page.getByTestId('stop-btn'), 'the independent agent turn is active').toBeVisible();
}

async function expectNoExclusiveControls(page: Page) {
  const panel = browserLivePanel(page);
  await expect(panel.getByRole('button', { name: /take (over|the wheel|control)|hand (it )?back|release control/i }),
    'the panel offers no takeover or hand-back button even while the agent is working').toHaveCount(0);
  await expect(panel.getByTestId('browser-live-handback-hint')).toHaveCount(0);
}

const HUMAN_TEXT = 'LIVEINPUT';
const WAIT_FOR_HUMAN = '[data-value="' + HUMAN_TEXT + '"]';

test.describe('UAT Group C — the live browser panel', () => {
  test('UAT-15 (human half) — real clicks and typing reach the shared tab while the agent works', async ({ page }, testInfo) => {
    test.setTimeout(300_000);
    const received = observePanelChat(page);
    await withOldLivePanel(page, testInfo, async (fixture) => {
      const video = await openIsolatedLivePanel(page, fixture);
      await showFixturePage(page, video, fixture, 'shared-a');
      const field = await rectOnPage(page, `${fixture.site}/shared-a`, await captureViewport(video), '#username');
      await expectNoExclusiveControls(page);
      await startPanelExercise(page, 'Wait for the person to finish typing on the page already open.');
      await expect.poll(() => received.filter((frame) => frame.type === 'tool_call_start' && frame.tool === 'browser_wait').length, {
        message: 'the gateway began a real browser_wait in Jim’s still-running turn before the person touched the page',
      }).toBe(1);
      expect(received.filter((frame) => frame.type === 'tool_call_result' && frame.tool === 'browser_wait'),
        'the agent has not finished waiting before the person clicks').toEqual([]);
      await expectNoExclusiveControls(page);
      await expect(browserLivePanel(page), 'the panel has no retired ownership text').not.toContainText(/Click to drive|You're driving|Take over|Hand back/i);

      await clickRemotePoint(page, rectCenter(field));
      await expect.poll(() => fixture.events.filter((event) => event.route === 'shared-a' && event.kind === 'human-click'), {
        message: 'the person’s click must arrive in the live remote page while Jim is waiting',
      }).toEqual([{ route: 'shared-a', kind: 'human-click', value: 'username' }]);
      await expectVideoColor(video, 150, 308, '#e48e24', 'the live picture shows the remote page reacted to the person’s click');
      await expect(page.getByTestId('stop-btn')).toBeVisible();
      await page.keyboard.type(HUMAN_TEXT);
      await expect.poll(() => fixture.events.some((event) => event.route === 'shared-a' && event.kind === 'human-typed' && event.value === HUMAN_TEXT), {
        message: 'the same remote page received exactly the person’s text while Jim was waiting for it',
      }).toBe(true);
      await expectVideoColor(video, 150, 308, '#438d29', 'the live video shows the page reacting to the person’s typing');
      await expect.poll(() => received.flatMap((frame) => frame.type === 'tool_call_result' && frame.tool === 'browser_wait' ? [frame.status] : []), {
        message: 'Jim’s real wait observed what the person did in his own tab',
      }).toEqual(['success']);
      await expect(assistantMessages(page).last()).toContainText('Observed the shared input.');
      await expectNoExclusiveControls(page);
      await saveFrame(testInfo, 'frame-after-human-input.png', await sampleFrame(video));
    }, async (results) => {
      if (results.length === 0) return { name: 'browser_snapshot', args: {} };
      expect(results[0], 'the agent sees the person’s same page before waiting').toContain('Shared page A');
      if (results.length === 1) return { name: 'browser_wait', args: { selector: WAIT_FOR_HUMAN, timeout_ms: 20_000 } };
      return 'Observed the shared input.';
    });
  });
});

function panelCheckpoint() {
  let advance!: () => void;
  const reached = new Promise<void>((resolve) => { advance = resolve; });
  return { reached, advance };
}

async function activePanelTab(page: Page): Promise<string> {
  const active = browserLivePanel(page).getByTestId('browser-tab-strip').locator('button[aria-pressed="true"]');
  await expect(active, 'the tab strip has exactly one selected tab').toHaveCount(1);
  const testId = await active.getAttribute('data-testid');
  if (!testId) throw new Error('BLOCKED: the active tab is missing its stable identity');
  return testId;
}

async function selectFixtureTab(page: Page, video: Locator, fixture: OldLivePanel, tabId: string, route: 'shared-a' | 'shared-b') {
  // Tab titles can arrive later than the page; the record's ID survives both
  // navigation and selection. Check the URL and picture after selecting it.
  const tab = browserLivePanel(page).getByTestId('browser-tab-strip').getByTestId(tabId);
  await tab.click({ timeout: 15_000 });
  await expect(tab).toHaveAttribute('aria-pressed', 'true');
  await expect(addressBar(page)).toHaveValue(`${fixture.site}/${route}`, { timeout: 45_000 });
  await waitForFixturePicture(video, route);
}

test.describe('UAT Group C — the live browser panel', () => {
  test('UAT-15 (agent half) — the agent continues without a prompt and looks after a person switches tabs', async ({ page }, testInfo) => {
    test.setTimeout(420_000);
    const received = observePanelChat(page);
    const humanClicked = panelCheckpoint();
    const personSwitched = panelCheckpoint();
    const refusalChecked = panelCheckpoint();
    const snapshots = () => received.filter((frame) => frame.type === 'tool_call_result' && frame.tool === 'browser_snapshot');
    const mutations = () => received.flatMap((frame) => frame.type === 'tool_call_result' && frame.tool === 'browser_click' ? [frame] : []);
    const agentButton = { name: 'browser_click', args: { selector: 'button[data-agent-action]' } };
    await withOldLivePanel(page, testInfo, async (fixture) => {
      const video = await openIsolatedLivePanel(page, fixture);
      await showFixturePage(page, video, fixture, 'shared-a');
      const tabA = await activePanelTab(page);
      await browserLivePanel(page).getByRole('button', { name: 'Open new tab', exact: true }).click({ timeout: 15_000 });
      await expect(addressBar(page)).not.toHaveValue(`${fixture.site}/shared-a`, { timeout: 15_000 });
      await showFixturePage(page, video, fixture, 'shared-b');
      const tabB = await activePanelTab(page);
      expect(tabB, 'the second fixture is on a different tab, not a navigation within the first').not.toBe(tabA);
      await selectFixtureTab(page, video, fixture, tabA, 'shared-a');
      await expectNoExclusiveControls(page);
      await startPanelExercise(page, 'Continue on the shared page even when the person clicks and later changes tabs.');
      await expect.poll(() => snapshots().length, { message: 'the real agent observed the original tab' }).toBe(1);

      const field = await rectOnPage(page, `${fixture.site}/shared-a`, await captureViewport(video), '#username');
      await clickRemotePoint(page, rectCenter(field));
      await expect.poll(() => fixture.events.filter((event) => event.route === 'shared-a'), {
        message: 'the person’s click arrived first in A, while the same turn was still running',
      }).toEqual([{ route: 'shared-a', kind: 'human-click', value: 'username' }]);
      await expect(page.getByTestId('stop-btn')).toBeVisible();
      humanClicked.advance();
      const agentClicks = () => fixture.events.filter((event) => event.kind === 'agent-click');
      const actionA = { route: 'shared-a', kind: 'agent-click', value: 'agent-a' };
      const actionB = { route: 'shared-b', kind: 'agent-click', value: 'agent-b' };
      await expect.poll(agentClicks, { message: 'the agent acts in A after the person’s click, without any handback or new message' }).toEqual([actionA]);
      await expectVideoColor(video, 150, 308, '#8744a1', 'the real video shows the agent’s action on the same tab');
      await saveFrame(testInfo, 'frame-agent-same-tab.png', await sampleFrame(video));

      await selectFixtureTab(page, video, fixture, tabB, 'shared-b');
      personSwitched.advance();
      await expect.poll(() => mutations().map((frame) => frame.status), {
        message: 'an action based on the old tab is rejected rather than clicking either page',
      }).toEqual(['success', 'error']);
      expect(JSON.stringify(mutations()[1]), 'the refusal must say to look at the new page first')
        .toMatch(/switched to another tab.*nothing was done.*look at this page first/i);
      expect(agentClicks(), 'the blind action did not hit either tab').toEqual([actionA]);
      refusalChecked.advance();

      await expect.poll(agentClicks, { message: 'after looking, the same turn clicks B exactly once and never returns to A' }).toEqual([actionA, actionB]);
      await expectVideoColor(video, 150, 308, '#8744a1', 'the real video shows the agent’s action on the newly observed tab');
      await expect(assistantMessages(page).last()).toContainText('Acted in both shared tabs.');
      await expect(page.getByTestId('stop-btn')).toBeHidden();
      await expectNoExclusiveControls(page);
      expect(received.filter((frame) => frame.type === 'tool_approval_required' || frame.type === 'ask_user_question'),
        'the complete turn neither asked for permission nor parked for a question').toEqual([]);
      expect(await assistantMessages(page).allInnerTexts(), 'the transcript must not announce an ownership transfer')
        .not.toEqual(expect.arrayContaining([expect.stringMatching(/took control|taking control|take control of the tab|assumed control/i)]));
      await saveFrame(testInfo, 'frame-agent-after-tab-switch.png', await sampleFrame(video));
    }, async (results) => {
      switch (results.length) {
        case 0: return { name: 'browser_snapshot', args: {} };
        case 1:
          expect(results[0], 'agent’s initial snapshot shows A').toContain('Shared page A');
          await humanClicked.reached;
          return agentButton;
        case 2:
          await personSwitched.reached;
          return agentButton;
        case 3:
          await refusalChecked.reached;
          return { name: 'browser_snapshot', args: {} };
        case 4:
          expect(results[3], 'agent’s re-observation shows B, not its old tab').toContain('Shared page B');
          return agentButton;
        default: return 'Acted in both shared tabs.';
      }
    });
  });
});

test.describe('UAT Group C — the live browser panel', () => {
  test('UAT-16 — a video failure is visible, logs its real reason, and offers a Retry', async ({
    page,
  }, testInfo) => {
    test.setTimeout(240_000);

    // There is no sanctioned product control for forcing a video failure (the
    // plan says so in the case's step 3). The closest honest substitute is to
    // break the MEDIA CONNECTION ITSELF in the viewer — WebRTC is simply not
    // available to this page — and see what the panel does. This exercises the
    // real failure path (BrowserWebRTCSession's `pc-create-failed` fallback,
    // src/lib/browserWebRTC.ts), not a test-only branch: the identical thing
    // happens to a real operator whose browser or policy blocks WebRTC.
    await page.addInitScript(() => {
      const boom = function () {
        throw new Error('WebRTC blocked by UAT-16');
      } as unknown as typeof RTCPeerConnection;
      Object.defineProperty(window, 'RTCPeerConnection', { value: boom, configurable: true });
      Object.defineProperty(window, 'webkitRTCPeerConnection', { value: boom, configurable: true });
    });

    const logged: string[] = [];
    page.on('console', (message) => logged.push(message.text()));

    const panel = browserLivePanel(page);
    const retry = retryControl(page).first();
    let shown = '';

    // Up to three attempts, but ONLY to step past another tester's login
    // evicting ours (see refreshSession) — never to retry a real outcome.
    for (let attempt = 0; attempt < 3; attempt += 1) {
      await openWorkspaceChat(page);
      await waitForConnected(page);
      await selectAgent(page, /Jim/i);
      await bindChatToWorkspace(page);
      await openBrowserButton(page).click();

      await expect(panel).toBeVisible({ timeout: 15_000 });
      await expect(
        retry,
        'the media connection failed and the panel offered NO Retry. ADR-061 deleted the silent ' +
          'fallback specifically so a failure reaches the operator; a panel with no Retry has ' +
          're-hidden it.',
      ).toBeVisible({ timeout: 90_000 });

      shown = (await panel.innerText()).trim();
      if (!isSessionEviction(shown)) break;
      await note(testInfo, `attempt-${attempt + 1}-evicted`, shown);
      await refreshSession(page);
    }

    await note(testInfo, 'failure-panel-text', shown);
    expect(
      isMemoryRefusal(shown),
      'BLOCKED: the panel never got a browser at all — memory admission refused one before the ' +
        'video path was ever exercised, so this case did not run. That refusal is the feature ' +
        'working; it is not the WebRTC failure surface under test here.',
    ).toBe(false);
    expect(
      isSessionEviction(shown),
      'BLOCKED: every attempt was cut short by another tester\'s login evicting this session, so ' +
        'the WebRTC failure surface was never reached. This is an environment collision, not a result.',
    ).toBe(false);

    // live-browser-view-recovery-spec.md, P3: one plain sentence and one Retry.
    // Reasons go to the log only, and there the REAL one must be found.
    expect(
      shown,
      'the panel showed a Retry but not the sentence that says what is wrong',
    ).toContain("The live view isn't connected.");
    expect(
      await retryControl(page).count(),
      'one message has one Retry',
    ).toBe(1);
    expect(
      shown,
      'the technical reason belongs in the log, not on the screen',
    ).not.toMatch(/WebRTC|pc-create-failed/i);
    expect(
      logged.filter((line) => /WebRTC blocked by UAT-16|pc-create-failed/.test(line)),
      'the real reason of the failure must be in the browser log',
    ).not.toHaveLength(0);

    // And it must not be showing a picture that is not live.
    expect(
      await browserLiveVideo(page).count(),
      'the panel is reporting a video failure while still mounting a <video> sink',
    ).toBe(0);
    expect(
      await browserLiveImgFallback(page).count(),
      'the panel fell back to the deleted JPEG <img> sink instead of reporting the failure',
    ).toBe(0);

    // Retry must do something honest: recover, or fail again WITH a reason.
    // Retry starts both connections and the 15 s clock afresh, so the same
    // failure is reported again only after those 15 s.
    await retry.click();
    await expect
      .poll(
        async () =>
          (await browserLiveVideo(page).count()) > 0 ||
          (await panel.innerText()).includes('Connecting to the live browser…'),
        {
          message: 'Retry must really start again: the opening text or the picture has to appear',
          timeout: 5_000,
        },
      )
      .toBe(true);
    await note(testInfo, 'after-retry-panel-text', (await panel.innerText()).trim());
    await expect
      .poll(
        async () =>
          (await browserLiveVideo(page).count()) > 0 || (await retryControl(page).count()) > 0,
        {
          message:
            'after Retry the panel neither recovered video nor reported the failure again — it went ' +
            'quiet, which is the blank-panel outcome this case exists to rule out',
          timeout: 30_000,
        },
      )
      .toBe(true);
  });
});
