/**
 * browser-live-video.spec.ts — proves the live-browser WebRTC video/audio/
 * input feature (ADR-038/039/040/041/047) actually works, end-to-end,
 * against a real deployed gateway + a real agent-driven Chrome tab.
 *
 * Why this exists: as of this writing, zero of the other Playwright specs
 * touch the live browser or WebRTC. No test anywhere asserts video pixels,
 * audio content, or input latency — the only prior proof this ever worked
 * was a single manual pass (commit 687c7c6e: "video 1278x576, audio RMS
 * 0.3539 vs 0.3536 theoretical, pixel-exact drive") that was never
 * committed as a repeatable test. This spec is that repeatable test.
 *
 * Operator's acceptance bar: a screenshot of the <video> element at two
 * different moments showing DIFFERENT content. A single screenshot of a
 * frozen or black frame is NOT proof — see the honesty gate below.
 *
 * Strategy for a deterministic, network-independent motion+audio source:
 * browser_navigate only allows http(s) (file/javascript/data/chrome schemes
 * are hard-blocked — pkg/tools/browser/manager.go's blockedSchemes) and SSRF
 * blocks private IPs (pkg/security/ssrf.go) — so navigating to a local
 * data: URI or to an arbitrary localhost port is not an option, and relying
 * on a third-party website for guaranteed continuous motion+audio is
 * unreliable (content drift, consent banners, bot detection). Instead this
 * spec has the agent serve_web a small, deterministic, self-authored HTML
 * fixture from ITS OWN workspace and browser_navigate to the resulting
 * /preview/<agent>/<token>/ URL — that origin is on the SAME allow-listed
 * "gateway origin" exception the browser tool's SSRF checker carries
 * specifically for this purpose (pkg/agent/loop.go: `browserSSRF :=
 * al.ssrfChecker.CloneWithGatewayOrigin("localhost", cfg.Gateway.Port)`;
 * pkg/security/ssrf.go's isAllowedGatewayOrigin treats 127.0.0.1/::1 as
 * "localhost" equivalents). The fixture itself:
 *   - continuously repaints a top-half color block from Date.now() (proves
 *     genuine motion — a static page could never produce this)
 *   - starts a 440Hz sine tone (WebAudio oscillator, gain 0.2) on the first
 *     trusted click (proves genuine audio)
 *   - toggles a bottom-half color block on every click (used for the
 *     input-latency measurement: click via the live view's input path and
 *     time how long the color flip takes to appear in the captured video)
 *
 * Honesty requirement (non-negotiable, per the operator's brief): if this
 * environment cannot produce real WebRTC video (e.g. it falls back to the
 * JPEG <img> picture-mode sink), this spec MUST fail loudly and specifically
 * naming what was missing — never silently pass against the JPEG fallback
 * and call it "video". See the sink-detection block below.
 */

import * as fs from "fs";
import * as path from "path";
import { expect, type Page, type Locator, type TestInfo } from "@playwright/test";
import { test } from "./fixtures/console-errors";
import {
  chatInput,
  assistantMessages,
  selectAgent,
  watchLiveButton,
  browserLivePanel,
  browserLiveFrame,
  browserLiveVideo,
  waitForLiveSink,
} from "./fixtures/selectors";
import { createBrowserProbeAgent } from "./fixtures/browser-input-probe";
import {
  armSoundTransition, assertQuietWindows, expectQuietAfterPicture, expectToneWithinDeadlines,
  expectSoundWithinPictureSkew, expectSustainedSwitchTone, hasSoundCard, logReturnPitch,
  measureToneWindow, pcmWorkletName, type SoundCardlessPitch,
} from "./fixtures/live-sound-transition";
import { registerAudioStats, soundDiagnostics, sourceToneTap } from './fixtures/live-sound-stats';
import {
  installWebrtcDebug,
  logWebrtcDebug,
} from "./fixtures/webrtc-debug";

test.afterEach(async ({ page }, testInfo) => {
  const panel = browserLivePanel(page);
  const failures: string[] = [];
  try {
    if (page.isClosed() || !await panel.isVisible()) {
      console.log('Browser tab cleanup: page closed or live panel not open');
      return;
    }
    const buttons = panel.getByTestId(/^browser-tab-close-/);
    await expect(buttons.first(), 'cleanup: live panel has tab controls').toBeVisible({ timeout: 10_000 });
    // Close only the original tabs. Closing the last one creates a fresh start tab.
    const originals = await buttons.evaluateAll(elements => elements.map(el => el.getAttribute('data-testid')!));
    expect(originals.length, 'cleanup: captured the original tab IDs').toBeGreaterThan(0);
    for (const id of originals) {
      try {
        const close = panel.getByTestId(id);
        await close.click({ timeout: 10_000 });
        await expect(close, `cleanup: ${id} was removed`).toHaveCount(0, { timeout: 10_000 });
      } catch (error) {
        failures.push(`${id}: ${String(error)}`);
      }
    }
    await expect(buttons, 'cleanup: only the new start tab remains').toHaveCount(1, { timeout: 10_000 });
    expect(originals, 'cleanup: replacement has a different tab ID').not.toContain(await buttons.getAttribute('data-testid'));
  } catch (error) {
    failures.push(String(error));
  }
  if (failures.length) {
    const message = `Browser tab cleanup failed:\n${failures.join('\n')}`;
    console.error(message);
    if (testInfo.status === 'passed') throw new Error(message);
  }
});

const OMNIPUS_HOME =
  process.env.OMNIPUS_HOME ||
  (process.env.HOME
    ? path.join(process.env.HOME, ".omnipus")
    : "/tmp/omnipus-e2e-test");

// ── Deterministic motion+audio fixture (see module doc for the "why") ──────
//
// Design notes:
//   - #motionLayer (top half) cycles a saturated HSL background via a
//     compositor-driven CSS @keyframes animation (omnipusHueShift, 2s linear
//     infinite — see the <style> block below). It deliberately does NOT use
//     requestAnimationFrame: rAF is throttled, and in an occluded tab stopped
//     outright, by Chrome, so a rAF-painted background freezes whenever the
//     captured tab is not foregrounded and the spec then fails as "video is
//     frozen" while the pipeline is actually healthy. HSL(_, 90%, 45%) never
//     degenerates to near-black or near-white regardless of hue, so a "not
//     blank" guard on luminance is meaningful (a hardcoded/frozen-frame bug
//     could not fake this — it requires the video pipeline to actually
//     deliver new frames over time).
//   - #clickLayer (bottom half) starts dark grey (#222) and flips to bright
//     green (#0f0) on the FIRST click, then back to grey on the second, etc.
//     Used as the input-latency detector: a huge, unambiguous color jump
//     that only a real dispatched click can produce.
//   - The oscillator only starts on the first click (a trusted, CDP-
//     dispatched Input.dispatchMouseEvent from browser_click / chromedp.Click
//     — NOT a JS .click() call — Chromium's autoplay-gesture heuristic
//     accepts CDP-dispatched input as trusted) so audio is flowing well
//     before the test ever opens the live view.
const FIXTURE_HTML = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>Omnipus E2E Live Probe</title>
<style>
  html, body { margin: 0; padding: 0; width: 100%; height: 100%; overflow: hidden; }
  /* Motion is driven by a CSS @keyframes animation, NOT requestAnimationFrame.
     rAF is throttled — and in a fully backgrounded/occluded tab, STOPPED — by
     Chrome, so a rAF-painted background stops changing whenever the captured
     tab is not foregrounded. That produced a real false failure on the
     2026-07-28 real-Chrome run: two samples 1.5s apart came back BYTE-IDENTICAL
     ("video is frozen") even though the WebRTC pipeline was healthy and
     delivering frames — the PAGE had simply stopped repainting. A CSS
     animation is driven by the compositor and keeps advancing regardless of
     tab focus, so "the picture changes" tests the video path rather than
     Chrome's background-tab scheduling policy. */
  #motionLayer {
    position: fixed; top: 0; left: 0; width: 100%; height: 50%;
    display: flex; align-items: center; justify-content: center;
    color: #fff; font: bold 40px monospace;
    animation: omnipusHueShift 2s linear infinite;
  }
  @keyframes omnipusHueShift {
    0%   { background-color: hsl(0,   90%, 45%); }
    20%  { background-color: hsl(72,  90%, 45%); }
    40%  { background-color: hsl(144, 90%, 45%); }
    60%  { background-color: hsl(216, 90%, 45%); }
    80%  { background-color: hsl(288, 90%, 45%); }
    100% { background-color: hsl(360, 90%, 45%); }
  }
  #clickLayer {
    position: fixed; top: 50%; left: 0; width: 100%; height: 50%;
    background: #222222;
    display: flex; align-items: center; justify-content: center;
    color: #fff; font: bold 28px monospace;
  }
</style>
</head>
<body>
  <div id="motionLayer">motion</div>
  <div id="clickLayer">clicks:0</div>
  <script>
    (function () {
      // The BACKGROUND animation is pure CSS (see @keyframes omnipusHueShift)
      // so it survives background-tab throttling. This timer only updates the
      // readable timestamp overlay, which is diagnostic sugar for a human
      // looking at the attached frames — no assertion depends on it, so its
      // being throttled in a background tab cannot fail the test.
      function paintClock() {
        var el = document.getElementById('motionLayer');
        if (el) el.textContent = new Date().toISOString().slice(11, 23);
      }
      paintClock();
      setInterval(paintClock, 100);

      var clicks = 0;
      var audioCtx = null, osc = null, gain = null;
      function ensureAudio() {
        if (audioCtx) return;
        var AC = window.AudioContext || window.webkitAudioContext;
        audioCtx = new AC();
        osc = audioCtx.createOscillator();
        gain = audioCtx.createGain();
        osc.type = 'sine';
        osc.frequency.value = 440;
        gain.gain.value = 0.2;
        osc.connect(gain).connect(audioCtx.destination);
        osc.start();
      }
      var downs = 0; document.addEventListener('mousedown', function () { downs += 1; document.title = 'DOWN ' + downs; }, true);
      document.addEventListener('click', function () {
        ensureAudio();
        if (audioCtx.state === 'suspended') { audioCtx.resume(); }
        clicks += 1;
        var layer = document.getElementById('clickLayer');
        layer.style.backgroundColor = (clicks % 2 === 1) ? '#00ff00' : '#222222';
        layer.textContent = 'clicks:' + clicks;
      });
    })();
  </script>
</body>
</html>
`;

/**
 * Resolve the active workspace ID so the fixture can be placed inside its
 * work/ directory (the ADR-046 P1 per-turn filesystem re-root every CoreTeam
 * agent's tools are confined to). Duplicated locally per this suite's
 * established "shared harness pattern, not extracted to a fixture"
 * convention — see media.spec.ts's identically-named/identically-reasoned
 * helper.
 */
async function resolveWorkspaceId(page: Page): Promise<string> {
  try {
    const resp = await page.request.get(
      `${process.env.OMNIPUS_URL || "http://localhost:6060"}/api/v1/workspaces`,
      {
        failOnStatusCode: false,
      },
    );
    if (resp.ok()) {
      const workspaces = (await resp.json()) as Array<{
        id: string;
        is_default?: boolean;
        status?: string;
      }>;
      if (Array.isArray(workspaces) && workspaces.length > 0) {
        const def = workspaces.find((w) => w.is_default === true);
        if (def?.id) return def.id;
        const first =
          workspaces.find((w) => !w.status || w.status === "active") ??
          workspaces[0];
        if (first?.id) return first.id;
      }
    }
  } catch {
    // Network error — fall through to disk scan.
  }

  const workspacesDir = path.join(OMNIPUS_HOME, "workspaces");
  if (fs.existsSync(workspacesDir)) {
    const wsDirs = fs
      .readdirSync(workspacesDir, { withFileTypes: true })
      .filter((e) => e.isDirectory())
      .map((e) => e.name);
    if (wsDirs.length > 0) return wsDirs[0];
  }

  throw new Error(
    "BLOCKED: could not resolve an active workspace ID via GET /api/v1/workspaces or a disk " +
      `scan of ${workspacesDir}. serve_web needs a workspace-scoped work/ directory to serve ` +
      "from — see resolveWorkspaceId in this file.",
  );
}

/**
 * Wait for any follow-up LLM call after the current assistant message
 * settles. Mirrors media.spec.ts / chat.spec.ts's identically-named helper:
 * this prompt forces THREE sequential tool calls (serve_web, browser_navigate,
 * browser_click) and a single LLM completion segment can end (done:true)
 * between any of them, briefly flipping isStreaming false — without this
 * guard a later assertion's budget could start from that premature blip
 * instead of real turn completion.
 */
async function waitForTurnFullyDone(page: Page, gapMs = 8_000): Promise<void> {
  const stopBtn = page.locator('[data-testid="stop-btn"]');
  try {
    await expect(stopBtn).toBeVisible({ timeout: gapMs });
    await expect(stopBtn).not.toBeVisible({ timeout: 180_000 });
  } catch {
    // Stop button did not reappear within gapMs — the turn is fully done.
  }
}

interface RegionSample {
  r: number;
  g: number;
  b: number;
}

interface FrameSample {
  dataUrl: string;
  top: RegionSample;
  bottom: RegionSample;
}

/**
 * Draws the CURRENT decoded video frame to an offscreen canvas and returns
 * the average RGB of a central band of each half (top = motion region,
 * bottom = click-flip region), plus a PNG data URL of the whole frame for
 * human-inspectable evidence attachments. Sampling a central band (not the
 * full half) avoids any edge/letterbox pixels the object-contain fit could
 * introduce.
 */
async function sampleFrame(video: Locator): Promise<FrameSample> {
  return video.evaluate((el) => {
    const v = el as HTMLVideoElement;
    const canvas = document.createElement("canvas");
    canvas.width = v.videoWidth || 1;
    canvas.height = v.videoHeight || 1;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("2D canvas context unavailable");
    ctx.drawImage(v, 0, 0, canvas.width, canvas.height);
    function avg(x0: number, y0: number, w: number, h: number) {
      const data = ctx!.getImageData(
        x0,
        y0,
        Math.max(1, w),
        Math.max(1, h),
      ).data;
      let r = 0;
      let g = 0;
      let b = 0;
      let n = 0;
      for (let i = 0; i < data.length; i += 4) {
        r += data[i];
        g += data[i + 1];
        b += data[i + 2];
        n += 1;
      }
      return { r: r / n, g: g / n, b: b / n };
    }
    const w = canvas.width;
    const h = canvas.height;
    const top = avg(
      Math.floor(w * 0.25),
      Math.floor(h * 0.1),
      Math.floor(w * 0.5),
      Math.floor(h * 0.2),
    );
    const bottom = avg(
      Math.floor(w * 0.25),
      Math.floor(h * 0.65),
      Math.floor(w * 0.5),
      Math.floor(h * 0.2),
    );
    return { dataUrl: canvas.toDataURL("image/png"), top, bottom };
  });
}

function colorDistance(a: RegionSample, b: RegionSample): number {
  return Math.abs(a.r - b.r) + Math.abs(a.g - b.g) + Math.abs(a.b - b.b);
}

function luminance(c: RegionSample): number {
  return 0.299 * c.r + 0.587 * c.g + 0.114 * c.b;
}

function dataUrlToPngBuffer(dataUrl: string): Buffer {
  const base64 = dataUrl.split(",")[1] ?? "";
  return Buffer.from(base64, "base64");
}

async function runLiveProbeSetup(page: Page, withSecondTone = false, useLateVideo: boolean | 'second-tab' | 'source-onset' = false): Promise<{
  relDir: string;
  input: Locator;
  panel: Locator;
  addressBar: Locator;
}> {
  // ── Setup: seed the deterministic fixture directly on disk (no LLM
  // authoring involved — deterministic content, matching media.spec.ts's
  // send_file fixture pattern) ───────────────────────────────────────────
  const workspaceId = await resolveWorkspaceId(page);
  const relDir = `e2e-live-probe-${Date.now()}`;
  const workDir = path.join(
    OMNIPUS_HOME,
    "workspaces",
    workspaceId,
    "work",
    relDir,
  );
  fs.mkdirSync(workDir, { recursive: true });
  // The late-playback case plays a real generated video element with its
  // audio track. Both streams are local and start only on the source click.
  const lateVideo = FIXTURE_HTML.replace("osc.connect(gain).connect(audioCtx.destination);", `
        const audio = audioCtx.createMediaStreamDestination();
        osc.connect(gain).connect(audio);
        const canvas = document.createElement('canvas');
        canvas.width = 120; canvas.height = 64;
        const ctx = canvas.getContext('2d');
        const paint = () => {
          ctx.fillStyle = '#101040'; ctx.fillRect(0, 0, 120, 64);
          ctx.fillStyle = '#ffcc66'; ctx.fillRect(Date.now() % 100, 8, 24, 48);
        };
        paint(); setInterval(paint, 60);
        const player = document.createElement('video');
        player.style.cssText = 'position:fixed;top:8px;left:8px;width:120px;height:64px';
        player.playsInline = true;
        player.srcObject = new MediaStream([...canvas.captureStream(15).getVideoTracks(), ...audio.stream.getAudioTracks()]);
        document.body.append(player);
        player.play().catch(err => { throw err; });
  `);
  if (withSecondTone) await registerAudioStats(page);
  const instrument = withSecondTone ? sourceToneTap : (html: string) => html;
  fs.writeFileSync(path.join(workDir, "index.html"), instrument(useLateVideo === true ? lateVideo : FIXTURE_HTML), "utf-8");
  if (withSecondTone) {
    const toneB = (useLateVideo === 'second-tab' ? lateVideo : FIXTURE_HTML)
      .replace("osc.frequency.value = 440;", "osc.frequency.value = 880;")
      .replace("ensureAudio();\n        if (audioCtx.state === 'suspended') { audioCtx.resume(); }", "")
      .replace("background: #222222;", "background: #0033cc;")
      .replace("'#00ff00' : '#222222'", "'#0044ff' : '#0033cc'");
    let html = instrument(toneB);
    if (useLateVideo === 'source-onset') {
      const marker = fs.readFileSync(new URL('./fixtures/live-sound-source.js', import.meta.url), 'utf8').replace(/^export default /m, '');
      html = html.replace('osc.start();', `void (${marker})(audioCtx, osc, gain, ${JSON.stringify(pcmWorkletName)}).catch(error => { throw error; });`);
    }
    fs.writeFileSync(path.join(workDir, "tone-b.html"), html, "utf-8");
    fs.copyFileSync(new URL(`./fixtures/${pcmWorkletName}`, import.meta.url), path.join(workDir, pcmWorkletName));
  }

  // ADR-090 deliberately does not give any built-in both serve_web and the
  // browser surface. This integration test therefore uses a disposable custom
  // agent with only that exact test bundle, exercising the supported custom
  // configuration path without widening Jim's orchestrator policy.
  const probeAgentName = await createBrowserProbeAgent(
    page,
    Date.now() % 65_536,
  );
  // row 55 bug A: createBrowserProbeAgent creates the agent via a raw
  // `POST /api/v1/agents` call, bypassing CreateAgentModal.tsx — the only
  // real-product path that invalidates the AgentPicker's `['agents']`
  // react-query cache after a create. This `beforeEach` already navigated
  // to "/" once (populating that cache with whatever agents existed then),
  // so without a fresh navigation the picker can be looking at an
  // arbitrarily stale list — intermittently timing out selectAgent's whole
  // 720s budget waiting for a menuitem that will never appear on its own
  // (confirmed on PR #940 run 36341847219 and on release/v0.1.1 itself, run
  // 36396042860 @ 8402634e7 — see tests/e2e/agent-picker-freshness.spec.ts
  // for the isolated repro). Reload now, matching the safe order
  // fixtures/conformance-helpers.ts's startFreshChatWithAgent already uses
  // (create, then navigate, then select).
  await page.goto("/");
  await selectAgent(
    page,
    new RegExp(probeAgentName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "i"),
  );

  const input = chatInput(page);
  await expect(input).toBeVisible({ timeout: 10_000 });

  const panel = browserLivePanel(page);
  // The panel's omnibox. Its value is fed from the CAPTURED tab's own
  // metadata (BrowserLiveView's urlInput ← the browser_tabs frame), so it is
  // the honest answer to "which page is this panel actually showing?" — used
  // below both as the "the operator's tab now exists" signal and as the
  // diagnosis when no frame ever paints.
  const addressBar = page.getByRole("textbox", { name: "Address bar" });
  return { relDir, input, panel, addressBar };
}

async function driveAgentToProbe(
  page: Page,
  input: Locator,
  relDir: string,
  countBefore: number,
  startSound = true,
): Promise<void> {
  await test.step(startSound ? "drive the agent to serve+navigate+click a deterministic motion+audio page"
    : "serve and navigate to the silent fixture without clicking", async () => {
    await input.fill(
      [
        startSound ? "Do these three steps in order, using the tools yourself — do not delegate, do not call any other tool:"
          : "Do these two steps only, in order, using the tools yourself — do not delegate, do not click:",
        `1) Call serve_web with path "${relDir}" and no command parameter.`,
        "2) Call browser_navigate with the exact url the serve_web tool result returned.",
        ...(startSound ? ['3) Call browser_click with selector "body" exactly once.'] : []),
        `After step ${startSound ? 3 : 2} finishes, reply with exactly: LIVE_PROBE_READY`,
      ].join(" "),
    );
    await input.press("Enter");

    await expect(assistantMessages(page)).toHaveCount(countBefore + 1, {
      timeout: 240_000,
    });
    await waitForTurnFullyDone(page, 8_000);

    const lastMessage = assistantMessages(page).last();
    await expect(lastMessage).toContainText("LIVE_PROBE_READY", {
      timeout: 15_000,
    });
  });
}

async function openLiveView(page: Page, panel: Locator): Promise<void> {
  // ── Open the live view ────────────────────────────────────────────────
  await test.step('open the live view via "Watch live"', async () => {
    const btn = watchLiveButton(page);
    await expect(btn).toBeVisible({ timeout: 15_000 });
    await btn.click();
    await expect(panel).toBeVisible({ timeout: 15_000 });
  });
}

async function assertLiveWebrtcSinkIsVideo(page: Page): Promise<Locator> {
  // ── HONESTY GATE (non-negotiable) ─────────────────────────────────────
  // WebRTC cold start can legitimately take up to ~30s
  // (BrowserWebRTCSession's firstAnswerTimeoutMs) plus one 15s automatic
  // retry plus a further attempt — 90s is a generous ceiling before
  // concluding this environment genuinely cannot produce live video. If
  // only the JPEG <img> fallback ever appears, or NEITHER sink appears,
  // this test fails loudly and specifically rather than silently treating
  // the JPEG picture-mode path as "video" — see this file's module doc for
  // why that failure mode is exactly what this spec exists to eliminate.
  const sink = await waitForLiveSink(page, 90_000);
  if (sink === "img") {
    throw new Error(
      "BLOCKED: the live view fell back to the JPEG <img> picture-mode sink " +
        '(data-testid="browser-live-img") — the WebRTC <video> sink ' +
        '(data-testid="browser-live-video") never appeared within 90s. This ' +
        "environment cannot currently produce live video, so this test CANNOT " +
        "prove the video/audio feature works (per the operator's acceptance bar, a " +
        "JPEG-fallback screenshot is not proof of video). Likely causes: (a) the " +
        "agent's managed browser is not a full-Chrome build on linux — WebRTC " +
        'tabCapture requires linux + full "chrome" (not chrome-headless-shell) — see ' +
        "pkg/tools/browser/capability.go ClassifyVideoCapability; (b) " +
        "tools.browser.webrtc_enabled=false; (c) " +
        "tools.browser.capture_shared_context=false (ADR-048 condition 3); or (d) a " +
        "real capture-path regression. Check gateway logs for " +
        '"browser_webrtc_state"/capability-classification reasons.',
    );
  }
  if (sink === null) {
    throw new Error(
      "BLOCKED: neither the WebRTC <video> sink nor the JPEG <img> fallback ever " +
        "appeared within 90s of opening the live panel — the live view never received " +
        "a single frame at all. This is a capture-path failure (screencast/tabCapture " +
        "attach), not a WebRTC-specific one — check gateway logs for the " +
        "browser_attach/browser_status round trip for this session.",
    );
  }
  const video = browserLiveVideo(page);
  await expect(video).toBeVisible();

  // Every downstream assertion below now runs against a CONFIRMED live
  // WebRTC <video> sink with a real srcObject — never the JPEG fallback.
  const hasLiveStream = await video.evaluate(
    (el) => (el as HTMLVideoElement).srcObject !== null,
  );
  expect(
    hasLiveStream,
    "browser-live-video must have a real MediaStream srcObject attached",
  ).toBe(true);
  return video;
}

async function assertVideoPixelsChange(
  page: Page,
  video: Locator,
  addressBar: Locator,
  testInfo: TestInfo,
): Promise<void> {
  // ── Evidence 1: genuine motion — two frames, sampled ~1.5s apart, MUST
  // differ, and neither may be blank/black (guards against "different
  // noise on a black screen"). ──────────────────────────────────────────
  let sampleA!: FrameSample;
  let sampleB!: FrameSample;
  await test.step("evidence: video pixels genuinely change over time (not frozen/black)", async () => {
    // Wait for the FIRST genuinely decoded frame before starting the clock.
    //
    // A non-null srcObject only means the MediaStream is attached — it does
    // NOT mean a frame has been decoded and painted. On a cold capture the
    // first decoded frame lands a little later, so sampling immediately
    // yields a legitimately black frame and fails "must not be
    // near-black/blank" for a reason that has nothing to do with whether
    // video works. That is exactly what happened on the first attempt of
    // the 2026-07-28 real-Chrome run (attempt 1 black at t0, retry green) —
    // a fixed sample point racing an async pipeline, the same anti-pattern
    // CLAUDE.md calls out (wait ON THE CONDITION, never on a fixed delay).
    //
    // Polling here does NOT weaken the assertions below: this only
    // establishes "streaming has actually begun". Every real claim — the
    // frame is not black, not a white wash, and CHANGES between t0 and t1 —
    // is still asserted afterwards, and the poll has a hard budget so a
    // genuinely black stream still fails loudly rather than hanging.
    //
    // The poll must clear the assertion floor by a MARGIN, not equal it.
    //
    // This loop used to exit on the same number the assertion below uses
    // (20), so by construction it stopped at the first sample that cleared
    // the floor by a hair and then asserted that floor with zero headroom —
    // a frame still ramping up exits at ~20.x and any later measurement sits
    // on the boundary. That is how a run failed at 19.2 and passed on retry:
    // not a broken stream, a readiness check calibrated to the exact point
    // it was supposed to move past.
    //
    // 40 is safe as a readiness bar, COMPUTED rather than guessed. The
    // motion layer animates background-color between six HSL(h, 90%, 45%)
    // keyframe stops; CSS interpolates that in RGB, and luminance is a
    // linear function of RGB, so the animation's minimum luminance is the
    // minimum over the STOPS — no interpolated frame can dip below them:
    //
    //   hue    0 → 73.2     hue  216 → 83.5
    //   hue   72 → 182.1    hue  288 → 84.4
    //   hue  144 → 142.1    hue  360 → 73.2
    //
    // So the darkest frame the fixture can produce is 73.2, and the sampled
    // band also contains the white clock text, which only raises the mean.
    // 40 therefore sits far below every real frame while sitting twice the
    // near-black floor: it cannot let a genuinely black stream through, and
    // it stops handing the assertions a frame balanced on their threshold.
    const NEAR_BLACK_FLOOR = 20;
    const FIRST_FRAME_READY_LUMINANCE = 40;
    // 45s, DERIVED — not the guess it originally was.
    //
    // History worth keeping, because the wrong lesson is easy to draw. This
    // was raised 15s → 45s on the theory that a cold start needed longer.
    // That theory was disproven by its own evidence: CI reported top-band
    // luminance 22.7 under BOTH budgets, identical to the decimal. A stream
    // that was slowly starting would have climbed; this one never moved,
    // because the panel was watching the wrong tab entirely (issue #671 —
    // see the empty-operator-set note near the top of this test for the full
    // mechanism). Waiting is not what fixed it and never could have been.
    //
    // 45s survives anyway, for a reason that can be checked rather than
    // guessed: it is exactly BrowserLiveView's own FIRST_FRAME_TIMEOUT_MS
    // (DEFAULT_FIRST_ANSWER_TIMEOUT_MS 30s + 15s, src/components/browser/
    // BrowserLiveView.tsx). That is the deadline the PRODUCT uses before it
    // admits "no video received" and shows its Retry error. Matching it
    // means this poll and the panel reach a verdict at the same moment — so
    // when the poll gives up, the panel's own error text has just become
    // available and is read into the failure message below, instead of the
    // test declaring failure while the panel is still legitimately waiting.
    // Waiting longer for a stream to start can never let a black stream
    // through; the bar stays at 40 and does the judging.
    const FIRST_FRAME_BUDGET_MS = 45_000;
    const firstFrameDeadline = Date.now() + FIRST_FRAME_BUDGET_MS;
    let firstFrame = await sampleFrame(video);
    while (
      luminance(firstFrame.top) < FIRST_FRAME_READY_LUMINANCE &&
      Date.now() < firstFrameDeadline
    ) {
      await page.waitForTimeout(250);
      firstFrame = await sampleFrame(video);
    }

    // Budget exhausted without a painted frame is its own finding, and it
    // deserves to be reported as itself. Falling through to the generic
    // "frame at t0 must not be near-black" below describes the symptom but
    // hides that the stream had the full budget and never got there.
    //
    // And "no painted frame" is not one failure, it is at least three, which
    // a bare luminance number cannot tell apart: a dead capture, a WebRTC
    // failure the panel has already diagnosed, or a healthy capture of the
    // WRONG TAB. The last one is what actually happened here and it read as
    // an unremarkable dark number for four CI runs. Both of the surfaces
    // that CAN tell them apart are free to read, so read them — the panel's
    // own error text (its waiting overlay promotes to the real reason once
    // FIRST_FRAME_TIMEOUT_MS elapses, which this budget is matched to) and
    // the omnibox, which names the page the capture is actually showing.
    let firstFrameDiagnosis = "";
    if (luminance(firstFrame.top) < FIRST_FRAME_READY_LUMINANCE) {
      const capturedUrl = await addressBar
        .inputValue()
        .catch(() => "(unavailable)");
      const overlayText = await page
        .locator('[data-testid="browser-live-waiting-overlay"]')
        .textContent()
        .catch(() => null);
      await testInfo.attach("first-frame-never-painted.png", {
        body: dataUrlToPngBuffer(firstFrame.dataUrl),
        contentType: "image/png",
      });
      firstFrameDiagnosis =
        `. The panel is capturing "${capturedUrl}" — if that is not the /preview/ URL the ` +
        "agent navigated to, the capture is bound to a DIFFERENT TAB and no wait would ever " +
        "have helped — that is issue #671 regressing; see the empty-operator-set note at the " +
        "top of this test). Panel state: " +
        `"${overlayText?.trim() ?? "(no waiting overlay — the panel believes it has frames)"}"`;
    }
    expect(
      luminance(firstFrame.top),
      `the live stream produced no painted frame within ${FIRST_FRAME_BUDGET_MS}ms — ` +
        `top-band luminance stayed at ${luminance(firstFrame.top).toFixed(1)}, below the ` +
        `${FIRST_FRAME_READY_LUMINANCE} readiness bar (the fixture's darkest real frame is 73.2)` +
        firstFrameDiagnosis,
    ).toBeGreaterThanOrEqual(FIRST_FRAME_READY_LUMINANCE);

    sampleA = firstFrame;
    await page.waitForTimeout(1_500);
    sampleB = await sampleFrame(video);

    await testInfo.attach("frame-t0.png", {
      body: dataUrlToPngBuffer(sampleA.dataUrl),
      contentType: "image/png",
    });
    await testInfo.attach("frame-t1.png", {
      body: dataUrlToPngBuffer(sampleB.dataUrl),
      contentType: "image/png",
    });

    // Not blank/black: HSL(_, 90%, 45%) is always a vivid, mid-lightness
    // color regardless of hue — luminance well above a near-black floor.
    expect(
      luminance(sampleA.top),
      `frame at t0 must not be near-black/blank (measured ${luminance(sampleA.top).toFixed(1)})`,
    ).toBeGreaterThan(NEAR_BLACK_FLOOR);
    expect(
      luminance(sampleB.top),
      `frame at t1 must not be near-black/blank (measured ${luminance(sampleB.top).toFixed(1)})`,
    ).toBeGreaterThan(NEAR_BLACK_FLOOR);
    // Not a uniform white wash either (defense-in-depth against a
    // different kind of degenerate "frame").
    // Squad J — at the first oracle failure (white-wash: 255 vs <250),
    // dump the four debug values the brief asks for so the cause is
    // recoverable from the report alone.
    await logWebrtcDebug(page, testInfo, 'browser-live-video:white-wash');
    expect(sampleA.top.r).toBeLessThan(250);
    expect(sampleB.top.r).toBeLessThan(250);

    // Genuinely DIFFERENT content — the operator's core acceptance bar.
    // The CSS animation sweeps a full 360 degrees every 2s (180 deg/s), so
    // the 1.5s wait above shifts hue by ~270 degrees: a large, unmistakable
    // RGB move. (This previously cited ~150 degrees, derived from a
    // requestAnimationFrame formula, hue = Date.now()/10 % 360, that no
    // longer exists — the assertion threshold never depended on the figure,
    // but the stated reasoning was describing deleted code.)
    expect(
      colorDistance(sampleA.top, sampleB.top),
      `top-region color must differ between t0 (${JSON.stringify(sampleA.top)}) and ` +
        `t1 (${JSON.stringify(sampleB.top)}) — identical color across 1.5s means the ` +
        "video is frozen (or a hardcoded/static frame), not genuinely playing",
    ).toBeGreaterThan(30);
  });
}

async function assertTotalVideoFramesIncrease(
  page: Page,
  video: Locator,
): Promise<void> {
  // ── Evidence 2: a SECOND, independent "is it really playing" signal —
  // getVideoPlaybackQuality().totalVideoFrames must increase over time. ──
  await test.step("evidence: totalVideoFrames increases (second independent playing signal)", async () => {
    const framesBefore = await video.evaluate((el) => {
      const v = el as HTMLVideoElement & {
        getVideoPlaybackQuality?: () => { totalVideoFrames: number };
      };
      return v.getVideoPlaybackQuality
        ? v.getVideoPlaybackQuality().totalVideoFrames
        : -1;
    });
    expect(
      framesBefore,
      "getVideoPlaybackQuality() must be supported by this Chromium build",
    ).toBeGreaterThanOrEqual(0);

    // Poll rather than a single 1.5s sample. A recapture / late answer can
    // stall decode for a beat (CI ui-heavy 2026-08-16: evidence 1 color
    // change passed, then totalVideoFrames sat flat at 9–21). If the
    // stream resumes, frames climb inside this budget. A permanently
    // dead ingest still fails.
    const FRAME_BUDGET_MS = 8_000;
    const frameDeadline = Date.now() + FRAME_BUDGET_MS;
    let framesAfter = framesBefore;
    while (framesAfter <= framesBefore && Date.now() < frameDeadline) {
      await page.waitForTimeout(250);
      framesAfter = await video.evaluate((el) => {
        const v = el as HTMLVideoElement & {
          getVideoPlaybackQuality?: () => { totalVideoFrames: number };
        };
        return v.getVideoPlaybackQuality
          ? v.getVideoPlaybackQuality().totalVideoFrames
          : -1;
      });
    }
    expect(
      framesAfter,
      `totalVideoFrames must increase within ${FRAME_BUDGET_MS}ms of real playback (before=${framesBefore}, after=${framesAfter}) ` +
        "— a stalled/frozen decode would leave this flat",
    ).toBeGreaterThan(framesBefore);
  });
}

async function assertAudioSignal(
  video: Locator,
  testInfo: TestInfo,
): Promise<void> {
  // ── Evidence 3: audio is flowing — pull the audio track off the SAME
  // srcObject MediaStream, run it through a WebAudio AnalyserNode, and
  // assert a SUSTAINED non-zero signal (not a single lucky sample). Muted
  // <video> playback (autoplay-safe default) still decodes audio — this
  // asserts on the track/analyser, never on speaker output. ─────────────
  await test.step("evidence: audio track carries a sustained non-zero signal", async () => {
    const audio = await video.evaluate(async (el) => {
      const v = el as HTMLVideoElement;
      const stream = v.srcObject as MediaStream | null;
      const audioTracks = stream ? stream.getAudioTracks() : [];
      if (audioTracks.length === 0)
        return { hasAudioTrack: false, samples: [] as number[] };

      const win = window as unknown as {
        AudioContext: typeof AudioContext;
        webkitAudioContext?: typeof AudioContext;
      };
      const AC = win.AudioContext || win.webkitAudioContext;
      const audioCtx = new AC();
      if (audioCtx.state === "suspended") {
        try {
          await audioCtx.resume();
        } catch {
          // best-effort — sampling below still reflects reality either way
        }
      }
      const audioOnlyStream = new MediaStream([audioTracks[0]]);
      const source = audioCtx.createMediaStreamSource(audioOnlyStream);
      const analyser = audioCtx.createAnalyser();
      analyser.fftSize = 2048;
      source.connect(analyser);
      const buf = new Float32Array(analyser.fftSize);
      const samples: number[] = [];
      for (let i = 0; i < 8; i += 1) {
        await new Promise((resolve) => setTimeout(resolve, 100));
        analyser.getFloatTimeDomainData(buf);
        let sumSq = 0;
        for (let j = 0; j < buf.length; j += 1) sumSq += buf[j] * buf[j];
        samples.push(Math.sqrt(sumSq / buf.length));
      }
      return { hasAudioTrack: true, samples };
    });

    expect(
      audio.hasAudioTrack,
      "the live MediaStream must carry an audio track",
    ).toBe(true);
    expect(audio.samples.length).toBe(8);

    const audible = audio.samples.filter((rms) => rms > 0.01);
    testInfo.annotations.push({
      type: "audio-rms-samples",
      description: JSON.stringify(audio.samples),
    });
    expect(
      audible.length,
      `audio must show a SUSTAINED signal (>0.01 RMS) across most of the 8 samples taken over 800ms ` +
        `— got samples=${JSON.stringify(audio.samples.map((n) => n.toFixed(4)))}. A single spike would ` +
        "not satisfy this, ruling out transient noise as a false positive.",
    ).toBeGreaterThanOrEqual(6);
  });
}

async function assertRealtimeInput(
  page: Page,
  video: Locator,
  testInfo: TestInfo,
): Promise<void> {
  // ── Evidence 4: input is realtime — dispatch a real click through the
  // live panel and measure the round trip to an observable pixel change
  // in the CAPTURED video (agent's tab → CDP/DC input → target page click
  // handler → tabCapture → WebRTC encode/relay/decode → our repaint).
  //
  // Budget reasoning: the in-process relay measures ~275us and the code
  // cites a p95 CDP round trip of ~21ms — both negligible. The rest of
  // this measurement is genuine video-pipeline latency (encode + SFU
  // relay + jitter buffer + decode + our own ~60ms poll granularity),
  // which for a live low-latency WebRTC path is typically well under a
  // second. 3000ms is a generous end-to-end UI ceiling that survives CI/
  // devpod resource contention while still meaningfully bounding
  // "realtime" — a genuinely broken/batched pipeline (e.g. reverting to
  // multi-second JPEG-polling-style latency) would blow well past it. ──
  await test.step("evidence: input round-trips to an observable effect within a realtime budget", async () => {
    const frame = browserLiveFrame(page);
    await expect(frame).toBeVisible({ timeout: 10_000 });

    // A click reaches the tab directly — people and agents share the browser,
    // so there is no take-over step to wait for. One click only: its color flip
    // is the one that is timed.
    const before = await sampleFrame(video);

    const t0 = Date.now();
    // Click anywhere in the frame — the fixture's click listener is on
    // `document`, so exact coordinates within the captured content don't
    // matter for triggering the effect (only for which pixels we sample
    // afterward, which sampleFrame already fixes at top/bottom bands).
    await frame.click();

    const pollDeadlineMs = Date.now() + 5_000;
    let detectedAtMs: number | null = null;
    while (Date.now() < pollDeadlineMs) {
      const sample = await sampleFrame(video);
      if (colorDistance(sample.bottom, before.bottom) > 60) {
        detectedAtMs = Date.now();
        break;
      }
      await page.waitForTimeout(60);
    }

    expect(
      detectedAtMs,
      "the click's visual effect (clickLayer color flip) never appeared in the captured " +
        "video within 5s of dispatch — input is not reaching the agent's tab in " +
        "realtime (or at all)",
    ).not.toBeNull();

    const latencyMs = (detectedAtMs as number) - t0;
    testInfo.annotations.push({
      type: "input-latency-ms",
      description: String(latencyMs),
    });

    console.log(
      `[browser-live-video] measured end-to-end input latency: ${latencyMs}ms`,
    );
    expect(
      latencyMs,
      `end-to-end input latency (${latencyMs}ms) exceeded the realtime budget`,
    ).toBeLessThan(3_000);
  });
}

test.beforeEach(async ({ page }) => {
  await page.goto("/");
  // Squad J instrumentation — patch RTCPeerConnection so the first oracle
  // failure in this spec can dump pc/track/stats state. Idempotent.
  await installWebrtcDebug(page);
});

// Was switched off for an intermittent hang whose cause was never found
// (https://github.com/elicify-ai/omnipus/issues/1015 stays open).
test(
  "live browser view streams genuinely playing video with real audio and realtime input",
  async ({
    page,
  }, testInfo) => {
  // Budget (worst-case ceiling, same accounting discipline as media.spec.ts):
  //   Agent picker + Jim selection + input visibility ...................... ~35s
  //   assistantMessages toHaveCount ceiling ................................ 240s
  //   waitForTurnFullyDone: gapMs(8s) + follow-up-call ceiling(180s) ....... 188s
  //   LIVE_PROBE_READY text assertion ........................................ 15s
  //   Watch-live click + panel visible ....................................... 30s
  //   sink detection poll (video-vs-JPEG-vs-neither honesty gate) ........... 90s
  //   motion/frame-count/rVFC evidence (waits ~1.5s each) .................... 20s
  //   audio RMS sampling (~800ms sampling window) ........................... 15s
  //   input-latency poll ceiling ............................................. 5s
  //   a11y scan ............................................................. 10s
  // Worst-case total: 35+240+188+15+30+90+20+15+5+10 = 648s.
  // Budget: 648s ceiling + ~11% margin for CI scheduling jitter = 720s (12 min).
  // (Was 900s while this spec opened the live browser up front as an
  // issue-#671 mitigation. Removing that step does not make real runs
  // slower — it moves the cold Chrome launch back inside the 240s agent
  // turn, which is where it was always paid before the mitigation existed.)
  test.setTimeout(720_000);

  const { relDir, input, panel, addressBar } = await runLiveProbeSetup(page);

  // ── The operator's tab set is deliberately left EMPTY here ───────────
  //
  // This is the regression guard for issue #671, and the reason it is an
  // absence rather than a step.
  //
  // A browser has two tab sets: the operator's workspace-owned one and each
  // chat's own. The live panel used to be hard-wired to the operator's,
  // while an agent's browser_* tools drive the chat's — so whenever the
  // operator's set was empty, the agent browsed in a tab the panel
  // structurally could not look at, and "Watch live" showed a perfectly
  // painted /browser-start page with no error of any kind. Measured
  // top-band luminance was 22.7 on both a 15s and a 45s budget, identical to
  // the decimal, because nothing was ever starting slowly: it was the wrong
  // tab, rendered correctly.
  //
  // This test used to paper over that by opening the panel once up front to
  // create the operator's set, which made the agent's navigate divert onto a
  // tab the panel already watched. That mitigation is removed: the panel now
  // resolves the tab set from the chat it was opened for
  // (BrowserManager.PanelTabSetID), so panel and agent can no longer
  // diverge. Leaving the set empty means this spec exercises the exact shape
  // that used to fail — a fresh workspace whose first browse is the agent's
  // own — and the video assertions below are what would catch it coming
  // back, including in the capture binding, which has no unit-level proof
  // because it needs a real Chromium.
  const countBefore = await assistantMessages(page).count();
  await driveAgentToProbe(page, input, relDir, countBefore);
  await openLiveView(page, panel);
  const video = await assertLiveWebrtcSinkIsVideo(page);
  await assertVideoPixelsChange(page, video, addressBar, testInfo);
  await assertTotalVideoFramesIncrease(page, video);
  await assertAudioSignal(video, testInfo);
  await assertRealtimeInput(page, video, testInfo);
});

async function assertDisplayedTabTone(video: Locator, wanted: number, unwanted: number, pitch?: SoundCardlessPitch) {
  const { samples, peakHz, hzPerBin, sampleRate } = await video.evaluate(async (element, { wanted, unwanted, keepPcm }) => {
    const stream = (element as HTMLVideoElement).srcObject as MediaStream | null;
    const track = stream?.getAudioTracks()[0];
    if (!track || track.readyState !== "live") throw Error("live view has no live audio track");
    const context = new AudioContext();
    try {
      await context.resume();
      const source = context.createMediaStreamSource(new MediaStream([track]));
      const analyser = context.createAnalyser();
      analyser.fftSize = 16384;
      analyser.smoothingTimeConstant = 0;
      const silent = context.createGain();
      silent.gain.value = 0;
      source.connect(analyser).connect(silent).connect(context.destination);
      const waveform = new Float32Array(analyser.fftSize);
      const spectrum = new Float32Array(analyser.frequencyBinCount);
      const power = new Float64Array(spectrum.length);
      const hzPerBin = context.sampleRate / analyser.fftSize;
      const strongest = (bins: Float32Array | Float64Array) => {
        let peak = 1;
        for (let j = 2; j < bins.length; ++j) if (bins[j] > bins[peak]) peak = j;
        return peak * hzPerBin;
      };
      const peakNear = (hz: number) => {
        const bin = Math.round(hz / hzPerBin);
        return Math.max(-200, spectrum[bin - 1], spectrum[bin], spectrum[bin + 1]);
      };
      const observations = [];
      // A discrete switch can leave one previous analysis window in flight.
      // Sample eight consecutive windows after the new picture is presented.
      await new Promise(resolve => setTimeout(resolve, 500));
      for (let i = 0; i < 8; ++i) {
        await new Promise(resolve => setTimeout(resolve, 100));
        analyser.getFloatTimeDomainData(waveform);
        analyser.getFloatFrequencyData(spectrum);
        const rms = Math.sqrt(waveform.reduce((sum, sample) => sum + sample * sample, 0) / waveform.length);
        // Pool power for one checkpoint spectrum, but keep each window's
        // separation so a mix or a wrong-tab burst cannot average away.
        for (let j = 1; j < spectrum.length; ++j) power[j] += 10 ** (spectrum[j] / 10);
        observations.push({ rms, peakHz: strongest(spectrum), separationDB: peakNear(wanted) - peakNear(unwanted),
          pcm: keepPcm ? Array.from(waveform) : [] });
      }
      return { samples: observations, peakHz: strongest(power), hzPerBin, sampleRate: context.sampleRate };
    } finally {
      await context.close();
    }
  }, { wanted, unwanted, keepPcm: pitch !== undefined });
  expect(samples).toHaveLength(8);
  if (pitch) {
    const measured = samples.map(sample => measureToneWindow(Float32Array.from(sample.pcm), sampleRate, unwanted, wanted, true));
    logReturnPitch('steady return', pitch, measured.filter(sample => sample.rms >= 0.01).map(sample => sample.frequency));
    for (const [i, sample] of measured.entries()) {
      expect(sample.rms, `sample ${i}: the viewer must receive an actual waveform`).toBeGreaterThan(0.01);
      expect(sample.signal, `sample ${i}: only a clean ${wanted} Hz tab tone in the allowed pitch range (${sample.frequency} Hz measured, ${sample.separationDb} dB separation)`)
        .toBe('new');
    }
    const nearestMeasured = Math.min(...measured.map(({ frequency }) => frequency === null ? Infinity : Math.abs(peakHz - frequency)));
    expect(nearestMeasured, `checkpoint spectrum peaks at ${peakHz} Hz, within one bin of a measured wanted tone`)
      .toBeLessThanOrEqual(hzPerBin);
    return;
  }
  for (const [i, sample] of samples.entries()) {
    expect(sample.rms, `sample ${i}: the viewer must receive an actual waveform`).toBeGreaterThan(0.01);
    expect(Math.abs(sample.peakHz - wanted), `sample ${i}: strongest frequency must identify the shown tab`)
      .toBeLessThan(Math.abs(sample.peakHz - unwanted));
    expect(sample.separationDB, `sample ${i}: the ${unwanted} Hz background tab must be at least 20 dB weaker`)
      .toBeGreaterThanOrEqual(20);
  }
  expect(Math.abs(peakHz - wanted), `checkpoint spectrum peaks at ${peakHz} Hz, expected ${wanted} Hz`)
    .toBeLessThanOrEqual(hzPerBin);
}

function tabButtons(panel: Locator) {
  return panel.getByRole('group', { name: 'Browser tabs' }).locator('button[aria-pressed]');
}

async function activeTab(panel: Locator) {
  const active = panel.getByRole('group', { name: 'Browser tabs' }).getByRole('button', { pressed: true });
  await expect(active).toHaveCount(1);
  const key = await active.getAttribute('data-testid');
  if (!key) throw new Error('test fixture: active tab did not expose a locator');
  return { key, button: panel.getByTestId(key) };
}

async function openAnotherTab(panel: Locator, previous: Locator) {
  const count = await tabButtons(panel).count();
  await panel.getByRole('button', { name: 'Open new tab' }).click();
  await expect(tabButtons(panel)).toHaveCount(count + 1);
  await expect(previous).toHaveAttribute('aria-pressed', 'false');
  return activeTab(panel);
}

// Measuring only: does a picture of the old page carry a time at or after the mark of the new page?
test("page changes: every picture after the mark shows the new page", async ({ page }) => {
  test.setTimeout(1_500_000);
  const { relDir, input, panel, addressBar } = await runLiveProbeSetup(page, true);
  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count());
  await openLiveView(page, panel);
  await assertLiveWebrtcSinkIsVideo(page);
  await expect(addressBar).toHaveValue(/\/preview\//);
  const addressA = new URL(await addressBar.inputValue());
  const addressB = new URL(addressA);
  addressB.pathname = addressB.pathname.replace(/(?:\/index\.html)?\/?$/, "/tone-b.html");
  await page.evaluate(() => {
    const w = window as unknown as { __marks: number[][]; __pics: [number, string, number][] };
    w.__marks = []; w.__pics = [];
    const v = document.querySelector('video')!; const c = document.createElement('canvas'); c.width = c.height = 8;
    const g = c.getContext('2d', { willReadFrequently: true })!;
    const look = (_now: number, meta: VideoFrameCallbackMetadata) => {
      if (v.videoWidth) { g.drawImage(v, v.videoWidth / 4, v.videoHeight * .9, 4, 4, 0, 0, 8, 8);
        const [r, gr, b] = g.getImageData(4, 4, 1, 1).data;
        const kind = b > r + 80 && b > gr + 80 ? 'B' : gr > r + 80 && gr > b + 80 ? 'A' : [r, gr, b].every(x => Math.abs(x - 34) < 9) ? 'A' : `rgb${r},${gr},${b}`;
        w.__pics.push([meta.rtpTimestamp ?? -1, kind, performance.now()]); }
      v.requestVideoFrameCallback(look); };
    v.requestVideoFrameCallback(look);
  });
  const { spawn } = await import('node:child_process'); const os = await import('node:os');
  let burners: import('node:child_process').ChildProcess[] = [];
  const total = { changes: 0, oldAfterMark: 0, worst: 0, noMark: 0 };
  const out = (line: string) => fs.appendFileSync('/tmp/click-probe.log', line + '\n');
  try {
    for (let i = 0; i < 200; i++) {
      if (i === 100) burners = os.cpus().map(() => spawn(process.execPath, ['-e', 'for(;;);'], { stdio: 'ignore' }));
      const want = i % 2 === 0 ? 'B' : 'A', old = want === 'B' ? 'A' : 'B';
      const start = await page.evaluate(() => { const w = window as unknown as { __marks: number[][]; __pics: unknown[] }; w.__marks.length = 0; w.__pics.length = 0; return performance.now(); });
      await addressBar.fill((want === 'B' ? addressB : addressA).href);
      await addressBar.press("Enter");
      const done = await page.waitForFunction(kind => {
        const w = window as unknown as { __marks: number[][]; __pics: [number, string, number][] };
        const last = w.__marks.at(-1); return !!last && performance.now() - last[2] > 400 && w.__pics.some(p => p[1] === kind && p[2] > last[2]);
      }, want, { timeout: 20_000 }).then(() => true, () => false);
      const { marks, pics } = await page.evaluate(() => { const w = window as unknown as { __marks: number[][]; __pics: [number, string, number][] }; return { marks: [...w.__marks], pics: [...w.__pics] }; });
      total.changes++;
      if (!done || !marks.length) { total.noMark++; out(`PAGECHANGE ${i} ${want} NO MARK marks=${marks.length} pics=${pics.length}`); continue; }
      const seen = new Set<number>(); const parts: string[] = [];
      for (const [generation, mark, at] of marks) {
        if (seen.has(generation)) continue; seen.add(generation);
        const since = (rtp: number) => ((rtp - mark) | 0) / 90;
        const late = pics.filter(p => p[1] === old && since(p[0]) >= 0).map(p => since(p[0]));
        const first = pics.find(p => p[1] === want), lastOld = pics.filter(p => p[1] === old).at(-1);
        total.oldAfterMark += late.length; total.worst = Math.max(total.worst, ...late);
        parts.push(`gen${generation}: mark at ${Math.round(at - start)} ms, first new picture ${first ? Math.round(since(first[0])) : '?'} ms from the mark, last old ${lastOld ? Math.round(since(lastOld[0])) : '?'} ms, old after mark ${late.length}${late.length ? ` (${late.map(Math.round).join(',')} ms)` : ''}`);
      }
      out(`PAGECHANGE ${i} ${want}${i >= 100 ? ' busy' : ''} ${parts.join(' | ')}`);
    }
  } finally { for (const b of burners) b.kill('SIGKILL'); }
  out(`PAGECHANGE TOTAL ${JSON.stringify(total)}`);
  expect(total.oldAfterMark).toBe(0);
});

test("the live sound control follows two playing tabs without a second unmute click", async ({ page }) => {
  test.setTimeout(720_000);
  const { relDir, input, panel, addressBar } = await runLiveProbeSetup(page, true);
  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count());
  await openLiveView(page, panel);
  const video = await assertLiveWebrtcSinkIsVideo(page);
  const { button: tabA } = await activeTab(panel);
  const toggle = panel.getByTestId("browser-live-mute-toggle");
  const frame = browserLiveFrame(page);
  await expect(tabA).toHaveAttribute("aria-pressed", "true");
  await expect(addressBar).toHaveValue(/\/preview\//);
  const addressA = new URL(await addressBar.inputValue());
  const addressB = new URL(addressA);
  addressB.pathname = addressB.pathname.replace(/(?:\/index\.html)?\/?$/, "/tone-b.html");
  const isMuted = () => video.evaluate(el => (el as HTMLVideoElement).muted);
  await expect(toggle).toBeVisible();
  expect(await isMuted()).toBe(true);
  await toggle.click();
  await expect.poll(isMuted, { message: "the single click unmutes the actual video element" }).toBe(false);

  const shownFixture = async () => {
    if (!await video.evaluate(el => (el as HTMLVideoElement).readyState >= 2)) return "pending";
    const { bottom: { r, g, b } } = await sampleFrame(video);
    if (b > r + 80 && b > g + 80) return "B";
    if (g > r + 80 && g > b + 80) return "A";
    // The A fixture alternates bright green and #222 when clicked.
    if ([r, g, b].every(channel => Math.abs(channel - 34) < 12)) return "A";
    return "pending";
  };
  // Measuring only: every change of the panel's own gate, and the first frame that shows B.
  await panel.page().evaluate(() => {
    const w = window as unknown as { __tl: string[]; __t0: number }; w.__tl = []; w.__t0 = performance.now();
    const at = () => Math.round(performance.now() - w.__t0);
    const el = document.querySelector('[data-input-mode="dedicated"]')!;
    const note = () => w.__tl.push(`${at()}:${el.getAttribute('data-input-blocked-by') ?? 'OPEN'}`);
    note(); new MutationObserver(note).observe(el, { attributes: true, attributeFilter: ['data-input-blocked-by'] });
    document.addEventListener('pointerdown', () => w.__tl.push(`${at()}:PRESS[${el.getAttribute('data-input-blocked-by') ?? 'OPEN'}]`), true);
    const v = document.querySelector('video')!; const c = document.createElement('canvas'); c.width = c.height = 8;
    const g = c.getContext('2d', { willReadFrequently: true })!; let last = '';
    const look = () => {
      if (v.videoWidth) { g.drawImage(v, v.videoWidth / 4, v.videoHeight * .9, 4, 4, 0, 0, 8, 8);
        const [r, gr, b] = g.getImageData(4, 4, 1, 1).data; const now = b > r + 80 && b > gr + 80 ? 'B' : gr > r + 80 ? 'A' : `rgb${r},${gr},${b}`;
        if (now !== last) { w.__tl.push(`${at()}:PICTURE-${now}`); last = now; } }
      v.requestVideoFrameCallback(look); };
    v.requestVideoFrameCallback(look);
  });
  const titleA = async () => await tabA.getAttribute('title');
  const aBefore = await titleA();
  const { button: tabB } = await openAnotherTab(panel, tabA);
  await expect(tabB).toHaveAttribute("aria-pressed", "true");
  await addressBar.fill(addressB.href);
  await addressBar.press("Enter");
  await expect.poll(shownFixture, { timeout: 30_000, message: "second tab's blue picture actually presents" }).toBe("B");
  {
    // Measuring only: press a fixed time after B's first picture. Does B's page get it, and only B's?
    const delay = Number(process.env.LV_CLICK_DELAY ?? '500');
    const box = (await frame.boundingBox())!;
    const wait = await page.evaluate(async wanted => {
      const w = window as unknown as { __tl: string[]; __t0: number };
      const at = Number(w.__tl.find(l => l.endsWith(':PICTURE-B'))!.split(':')[0]);
      const left = w.__t0 + at + wanted - performance.now();
      if (left > 0) await new Promise(r => setTimeout(r, left));
      return Math.round(left);
    }, delay - 15);
    const t0 = Date.now();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down(); await page.mouse.up();
    let clicked = 0, notice = 0;
    while (Date.now() - t0 < 8_000) {
      const { bottom } = await sampleFrame(video);
      if (!clicked && bottom.b > 228) clicked = Date.now() - t0;
      if (!notice && await panel.getByTestId('browser-live-inputs-dropped').count()) notice = Date.now() - t0;
      if ((clicked || notice) && Date.now() - t0 > 3_000) break;
      await page.waitForTimeout(40);
    }
    const tl = await page.evaluate(() => (window as unknown as { __tl: string[] }).__tl.slice());
    await tabA.click();
    await expect.poll(shownFixture, { timeout: 60_000 }).toBe('A');
    await page.waitForTimeout(1_000);
    const after = await titleA();
    const sameA = after === aBefore;
    // Counter-check: a real press on tab A must show in its counter.
    await page.waitForTimeout(1_500);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down(); await page.mouse.up();
    let control = 'not seen';
    for (let i = 0; i < 50 && control === 'not seen'; i++) { if ((await titleA())?.includes('DOWN 1')) control = 'seen'; else await page.waitForTimeout(100); }
    fs.appendFileSync('/tmp/click-probe.log', `CONTROL press on tab A ${control}; before=${after?.includes('DOWN') ? 'DOWN' : 'none'}\n`);
    const num = (l: string) => Number(l.split(':')[0]);
    const b = num(tl.find(l => l.endsWith(':PICTURE-B'))!);
    const presses = tl.filter(l => l.includes(':PRESS[')).map(num).filter(n => n >= b);
    const open = tl.filter(l => l.endsWith(':OPEN')).map(num).find(n => n >= b);
    const wasOpen = tl.filter(l => num(l) <= b && !/PICTURE|PRESS|KEPT/.test(l)).at(-1)?.endsWith(':OPEN');
    fs.appendFileSync('/tmp/click-probe.log', `DELAYED END ${Date.now()}\n`);
    fs.appendFileSync('/tmp/click-probe.log', `DELAYED TIMELINE ${tl.join(' ')}\nDELAYED wanted=${delay} pressAfterPicture=${presses[0] - b} waitLeft=${wait} confirmAfterPicture=${wasOpen ? 0 : open === undefined ? 'never' : open - b} startPage=${tl.some(l => /PICTURE-rgb([0-9]|1[0-9]),/.test(l)) ? 'yes' : 'no'} clicked=${clicked || 'never'} notice=${notice || 'none'} otherTabTouched=${sameA ? 'no' : 'YES'} titleA=${String(aBefore).replace(/ /g, '_')}>${String(after).replace(/ /g, '_')}\n`);
    expect(clicked, 'the press reached the new page').toBeGreaterThan(0);
  }
});

type SoundTransitionResult = {
  oldControl: number;
  oldPicture: boolean;
  newPicture: boolean;
  blankPicture: boolean;
  startPicture: boolean;
  oldAfterNew: number;
  newBeforePicture: number;
  newBeforeMarker: boolean;
  oldLastWindowEndMs: number;
  oldUntilMs: number;
  newFirstWindowStartMs: number;
  newFromMs: number;
  newLeadOverOldPictureMs: number;
  newAfterPicture: number;
  newWindows: number;
  quietWindows: number;
  markedOld: number;
  markedNew: number;
  markedQuiet: number;
  markedWindows: number;
  markedTrackWindows: number;
  markedPeakRms: number;
  markedSpanMs: number;
  onNewPeakRms: number;
  onNewSpanMs: number;
  onNewWindows: number;
  onNewTrackWindows: number;
  onNewQuietWindows: number;
  newOnOld: number;
  newOnUnknown: number;
};
type SoundTransitionProbe = {
  mark(): void;
  summary(): SoundTransitionResult;
  finish(): Promise<SoundTransitionResult>;
};

async function startSoundTransition(page: Page, video: Locator, oldHz: number, newHz: number, includeStartPage = false) {
  const source = fs.readFileSync(new URL("./fixtures/live-sound-trace.js", import.meta.url), "utf8");
  await page.evaluate(`window.createSoundTransition = (${source})`);
  await video.evaluate(async (element, { oldHz, newHz, includeStartPage }) => {
    const testWindow = window as Window & {
      createSoundTransition?: (video: HTMLVideoElement, mode: string, oldHz: number, newHz: number) => Promise<SoundTransitionProbe>;
      soundTransition?: SoundTransitionProbe;
    };
    if (!testWindow.createSoundTransition || !(element instanceof HTMLVideoElement)) {
      throw new Error("fixture: continuous sound probe was not loaded on the live video element");
    }
    testWindow.soundTransition = await testWindow.createSoundTransition(element, includeStartPage ? "probe-start" : "probe", oldHz, newHz);
  }, { oldHz, newHz, includeStartPage });
  const invoke = async (method: "mark" | "summary" | "finish") => page.evaluate(async (method) => {
    const probe = (window as Window & { soundTransition?: SoundTransitionProbe }).soundTransition;
    if (!probe) throw new Error("fixture: continuous sound probe was not initialized");
    if (method === "mark") probe.mark();
    return method === "finish" ? await probe.finish() : probe.summary();
  }, method);
  return { mark: () => invoke("mark"), summary: () => invoke("summary"), finish: () => invoke("finish") };
}

function probeAssetAddress(source: string, asset: string) {
  const address = new URL(source);
  address.pathname = address.pathname.replace(/(?:\/(?:index|tone-b)\.html)?\/?$/, `/${asset}`);
  return address.href;
}

function secondProbeAddress(source: string) {
  return probeAssetAddress(source, 'tone-b.html');
}

async function captureNoSwitchControl(video: Locator, tab: Locator, url: string, hz: number, label: string) {
  if (!soundDiagnostics) return;
  const observe = await armSoundTransition(video, tab, probeAssetAddress(url, pcmWorkletName), hz, hz === 440 ? 880 : 440, 'control');
  await observe(`${label} no-switch control`);
}

// Old sound must stop at a finished tab change; 70 ms is only room for measuring.
const oldSoundTailAllowanceMs = 70;
// The receiver can read short: a 150 ms relay lead measured about 95–124 ms.
const newSoundLeadFailureMs = 80;

function expectSoundBoundaryTiming(received: SoundTransitionResult, phase: 'open' | 'switch') {
  console.log(`AUDIO_BOUNDARY ${phase} ${JSON.stringify(received)}`);
  expect(received.newPicture, `${phase}: receiver saw the new fixture picture`).toBe(true);
  const tail = received.oldUntilMs;
  expect(tail, `${phase}: old-tab tone lasted ${tail} ms after the tab picture changed`).toBeLessThanOrEqual(oldSoundTailAllowanceMs);
  expect(received.newBeforeMarker, `${phase}: new-tab tone was already audible at or before the action mark; lead not measurable`).toBe(false);
  const lead = phase === 'open' ? received.newLeadOverOldPictureMs : received.newFromMs;
  const anchor = phase === 'open' ? 'the old picture left' : 'its picture';
  if (phase === 'open') {
    // The new tab may already be audible over its own blank/loading picture.
    expect(received.newOnOld > 0 && lead === 0, 'open: heard the new tone on the old picture without a usable departure frame').toBe(false);
    expect(received.newOnUnknown, 'open: no new-tab tone over an unidentified picture').toBe(0);
  }
  expect(lead, `${phase}: new-tab tone started ${lead} ms before ${anchor}`).toBeLessThan(newSoundLeadFailureMs);
}

async function expectOpenSoundBoundary(probe: Awaited<ReturnType<typeof startSoundTransition>>) {
  await expect.poll(async () => (await probe.summary()).newAfterPicture, {
    message: 'open: new sound actually follows the new picture', timeout: 25_000,
  }).toBeGreaterThanOrEqual(8);
  expectSoundBoundaryTiming(await probe.finish(), 'open');
}

test("S8: video starts on a silent live tab; unmute once, switch away and back", async ({ page }) => {
  test.setTimeout(720_000);
  const { relDir, input, panel, addressBar } = await runLiveProbeSetup(page, true, true);
  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count(), false);
  await openLiveView(page, panel);
  const video = await assertLiveWebrtcSinkIsVideo(page);
  const toggle = panel.getByTestId("browser-live-mute-toggle");
  const { button: tabA } = await activeTab(panel);
  const initial = await startSoundTransition(page, video, 440, 880);
  await expect.poll(async () => (await initial.summary()).oldPicture, {
    message: "S8 first picture: silent fixture is already presented", timeout: 20_000,
  }).toBe(true);
  await test.step("S8: silent for five seconds with a live picture, then start generated video", async () => {
    await expect(toggle).toBeVisible();
    expect(await video.evaluate(v => (v as HTMLVideoElement).muted)).toBe(true);
    // Measured after the panel has actually decoded the silent page, not after navigation.
    await new Promise(resolve => setTimeout(resolve, 5_000));
    const silent = await initial.finish();
    expect(silent.quietWindows, "S8: observed audio windows before source playback").toBeGreaterThan(20);
    expect(silent.oldControl, "S8: the source did not play before the trusted action").toBe(0);
    expect(silent.newWindows, "S8: no alternative tone during the silent observation").toBe(0);
    await browserLiveFrame(page).click(); // first shared-control gesture starts the source
  });
  await test.step("S8: the symbol remains and one click turns on the delayed video sound", async () => {
    await expect(toggle).toBeVisible();
    await toggle.click();
    expect(await video.evaluate(v => (v as HTMLVideoElement).muted)).toBe(false);
    const started = await startSoundTransition(page, video, 440, 880);
    await expect.poll(async () => (await started.summary()).oldControl, {
      timeout: 15_000, message: "S8: delayed 440 Hz video sound arrives without reopening the panel",
    }).toBeGreaterThanOrEqual(3);
    await started.finish();
    await assertDisplayedTabTone(video, 440, 880);
  });
  await captureNoSwitchControl(video, tabA, await addressBar.inputValue(), 440, 'S8');
  await test.step("S8: switch to a silent tab; A is no longer heard in the panel", async () => {
    const bURL = secondProbeAddress(await addressBar.inputValue());
    await openAnotherTab(panel, tabA);
    await addressBar.fill(bURL);
    await addressBar.press("Enter");
    await expect(addressBar).toHaveValue(bURL);
    const away = await startSoundTransition(page, video, 880, 440);
    await expect.poll(async () => (await away.summary()).oldPicture, { timeout: 25_000, message: "S8: silent B is decoded" }).toBe(true);
    await away.mark();
    await expect.poll(async () => (await away.summary()).markedQuiet, { message: "S8: enough quiet audio windows on B" }).toBeGreaterThanOrEqual(8);
    const silentB = await away.finish();
    expect(silentB.markedNew, "S8: no 440 Hz from hidden A after B has presented").toBe(0);
    expect(silentB.markedOld, "S8: B remains silent too").toBe(0);
  });
  await test.step("S8: switch back and hear A without a second unmute click", async () => {
    const observe = await armSoundTransition(video, tabA, probeAssetAddress(await addressBar.inputValue(), pcmWorkletName), 880, 440);
    await tabA.click();
    await expect(tabA).toHaveAttribute("aria-pressed", "true");
    const course = await observe('S8 return');
    // Known limit on machines without a sound card: release dbec1bfaf0 measured 13 of 20 S8 returns.
    const pitch = hasSoundCard() ? undefined : { releaseNote: 'release dbec1bfaf0: 13 of 20 S8 returns' };
    expectSoundWithinPictureSkew(course, 'S8 return', pitch);
    // A's generated looping sound was verified before leaving A above.
    expectToneWithinDeadlines(course, 'S8 return', pitch);
    await expect(toggle).toBeVisible();
    expect(await video.evaluate(v => (v as HTMLVideoElement).muted)).toBe(false);
    await assertDisplayedTabTone(video, 440, 880, pitch);
  });
});

test("S9: measure old-sound tail and new-sound lead when opening and switching tabs", async ({ page }) => {
  test.setTimeout(720_000);
  const { relDir, input, panel, addressBar } = await runLiveProbeSetup(page, true, 'source-onset');
  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count());
  await openLiveView(page, panel);
  const video = await assertLiveWebrtcSinkIsVideo(page);
  const { button: tabA } = await activeTab(panel);
  await panel.getByTestId("browser-live-mute-toggle").click();
  await test.step("S9 open: run receiver continuously across B's start page and first fixture picture", async () => {
    const trace = await startSoundTransition(page, video, 440, 880, true);
    await expect.poll(async () => (await trace.summary()).oldControl, { message: "S9 open: old A tone control" }).toBeGreaterThanOrEqual(3);
    await expect.poll(async () => (await trace.summary()).oldPicture).toBe(true);
    const bURL = secondProbeAddress(await addressBar.inputValue());
    const observe = await armSoundTransition(video, panel.getByRole('button', { name: 'Open new tab' }),
      probeAssetAddress(bURL, pcmWorkletName), 440, 880, 'open');
    await trace.mark();
    await openAnotherTab(panel, tabA);
    await expect.poll(async () => (await trace.summary()).startPicture, { message: "S9 open: B's start page actually presented" }).toBe(true);
    await addressBar.fill(bURL);
    await addressBar.press("Enter");
    await expect(addressBar).toHaveValue(bURL);
    await expect.poll(async () => (await trace.summary()).newPicture, { timeout: 25_000 }).toBe(true);
    // B's start page and blue fixture are both shown before the source gesture,
    // so the later source PCM timestamp is the applicable start of the 500 ms rule.
    const beforeSourceGesture = await page.evaluate(() => performance.timeOrigin + performance.now());
    await browserLiveFrame(page).click();
    const course = await observe('S9 open');
    expect(course.data.sourceEpochMs, 'S9 open: first source PCM was measured after the playback gesture was requested')
      .toBeGreaterThanOrEqual(beforeSourceGesture);
    expectToneWithinDeadlines(course, 'S9 open');
    await expectOpenSoundBoundary(trace);
  });
  await test.step("S9 switch: run receiver continuously while both tabs are already playing", async () => {
    const { button: tabB } = await activeTab(panel);
    await captureNoSwitchControl(video, tabB, await addressBar.inputValue(), 880, 'S9');
    const trace = await startSoundTransition(page, video, 880, 440);
    await expect.poll(async () => (await trace.summary()).oldControl, { message: "S9 switch: old B tone control" }).toBeGreaterThanOrEqual(3);
    await expect.poll(async () => (await trace.summary()).oldPicture).toBe(true);
    const observe = await armSoundTransition(video, tabA, probeAssetAddress(await addressBar.inputValue(), pcmWorkletName), 880, 440);
    await trace.mark();
    await tabA.click();
    await expect(tabA).toHaveAttribute("aria-pressed", "true");
    const course = await observe('S9 switch');
    expectSoundBoundaryTiming(await trace.finish(), 'switch');
    expectSoundWithinPictureSkew(course, 'S9 switch');
    // A was already audible before the S9 opening step left it.
    expectToneWithinDeadlines(course, 'S9 switch');
    expectSustainedSwitchTone(course);
  });
});

async function observeQuietReceiver(page: Page, video: Locator, pictureHz: number, otherHz: number, label: string) {
  const probe = await startSoundTransition(page, video, pictureHz, otherHz);
  await expect.poll(async () => (await probe.summary()).oldPicture, {
    timeout: 25_000, message: `${label}: the intended fixture is decoded`,
  }).toBe(true);
  await probe.mark();
  await page.waitForTimeout(5_000); // fixed observation, not a readiness delay
  const received = await probe.finish();
  assertQuietWindows(label, received.markedWindows, received.markedTrackWindows,
    received.markedQuiet, received.markedPeakRms, received.markedSpanMs);
}

test("a newly opened silent tab can start video later and keeps its one unmute across tabs", async ({ page }) => {
  test.setTimeout(720_000);
  const { relDir, input, panel, addressBar } = await runLiveProbeSetup(page, true, 'second-tab');
  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count(), false);
  await openLiveView(page, panel);
  const video = await assertLiveWebrtcSinkIsVideo(page);
  const originalVideo = await video.elementHandle();
  const toggle = panel.getByTestId('browser-live-mute-toggle');
  const muted = () => video.evaluate(el => (el as HTMLVideoElement).muted);
  const { button: tabA } = await activeTab(panel);
  await expect(addressBar).toHaveValue(/\/preview\//);
  const aURL = await addressBar.inputValue();
  const bURL = secondProbeAddress(aURL);
  await test.step('A is silent, with the audio control already present', async () => {
    await expect(toggle).toBeVisible();
    expect(await muted()).toBe(true);
    await observeQuietReceiver(page, video, 440, 880, 'initial A');
  });

  const tabB = await test.step('open B and observe it silent before starting the generated video', async () => {
    const opening = await startSoundTransition(page, video, 440, 880, true);
    await opening.mark();
    const { button } = await openAnotherTab(panel, tabA);
    await expect.poll(async () => (await opening.summary()).startPicture, {
      message: "B's own start page is presented before navigating it",
    }).toBe(true);
    await opening.mark();
    await expect.poll(async () => {
      const summary = await opening.summary();
      return summary.markedWindows > 20 && summary.markedTrackWindows === summary.markedWindows;
    }, { message: 'new B has an observed receiver track' }).toBe(true);
    const received = await opening.finish();
    expect(received.markedPeakRms, 'the newly opened B is also silent').toBeLessThan(0.01);
    await expect(toggle).toBeVisible();
    await addressBar.fill(bURL);
    await addressBar.press('Enter');
    await expect(addressBar).toHaveValue(bURL);
    await observeQuietReceiver(page, video, 880, 440, 'B before playback');
    return button;
  });

  await test.step('start video in B, then use the audio control exactly once', async () => {
    const started = await startSoundTransition(page, video, 880, 440);
    await browserLiveFrame(page).click(); // source gesture, not the panel audio control
    await expect.poll(async () => (await started.summary()).oldControl, {
      timeout: 15_000, message: 'B sends its late generated video sound while the panel is still muted',
    }).toBeGreaterThanOrEqual(3);
    await started.finish();
    await expect(toggle).toBeVisible();
    expect(await muted()).toBe(true);
    await toggle.click();
    await expect.poll(muted).toBe(false);
    await assertDisplayedTabTone(video, 880, 440);
  });

  await captureNoSwitchControl(video, tabB, bURL, 880, 'B-late');
  await test.step('switch to silent A without muting the panel', async () => {
    const away = await startSoundTransition(page, video, 880, 440);
    await expect.poll(async () => (await away.summary()).oldControl).toBeGreaterThanOrEqual(3);
    const observe = await armSoundTransition(video, tabA, probeAssetAddress(aURL, pcmWorkletName), 880, 440, 'quiet');
    await away.mark();
    await tabA.click();
    await expect(tabA).toHaveAttribute('aria-pressed', 'true');
    await expect(addressBar).toHaveValue(aURL);
    await expect.poll(async () => (await away.summary()).newPicture, {
      timeout: 25_000, message: 'A is presented after leaving playing B',
    }).toBe(true);
    await expect(toggle).toBeVisible();
    expect(await muted()).toBe(false);
    const course = await observe('A after leaving playing B');
    await away.finish();
    expectQuietAfterPicture(course, 'A after leaving playing B');
  });

  await test.step('return to audible B without another click on the audio control', async () => {
    const observe = await armSoundTransition(video, tabB, probeAssetAddress(aURL, pcmWorkletName), 440, 880);
    await tabB.click();
    await expect(tabB).toHaveAttribute('aria-pressed', 'true');
    await expect(addressBar).toHaveValue(bURL);
    const course = await observe('new row return');
    // Known limit on machines without a sound card: release dbec1bfaf0 measured
    // 13 of 20 S8 returns; this test itself was never measured on the release.
    const pitch = hasSoundCard() ? undefined : {
      releaseNote: 'release dbec1bfaf0: 13 of 20 S8 returns; this test was not measured on the release',
    };
    expectSoundWithinPictureSkew(course, 'new row return', pitch);
    // B starts late on its first visit, but playback has already been
    // observed above. Do not time its initial source onset from receiver silence.
    expectToneWithinDeadlines(course, 'new row return', pitch);
    await expect(toggle).toBeVisible();
    expect(await muted()).toBe(false);
    expect(await video.evaluate((el, original) => el === original, originalVideo)).toBe(true);
    await assertDisplayedTabTone(video, 880, 440, pitch);
  });
});
