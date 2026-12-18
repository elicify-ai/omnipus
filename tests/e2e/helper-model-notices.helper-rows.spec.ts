// #1537 order 7. Approved spec BDD/FR oracle. Only the model HTTP edge is
// scripted; real delegate, turn engine, tools, hub, schemas, store and SPA.
// #1124 F3: split from the original helper-model-notices.spec.ts by describe block
// (3 files, one per E2E shard); every test and assertion is unchanged.
import { setTimeout as delay } from 'node:timers/promises';
import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { chatInput, waitForConnected } from './fixtures/selectors';
import { openSessionByDeepLink } from './fixtures/session-setup';
import { createNoticeScene, expectNamed, visibleNamed, recordScene, type NoticeScene } from './fixtures/helper-notices-harness';
import type { HelperScript } from './fixtures/helper-notices-provider';
import { SessionDetail } from '../../src/lib/api/generated/schemas';
import { recoverHelper } from './fixtures/helper-notices-recovery';
import { expectPainted, paintedText, visibleNamedRows } from './fixtures/helper-notices-visible';
import { expectRestartedWriter } from './fixtures/helper-notices-restart';
import { reloadCountdownPair } from './fixtures/helper-notices-reload';
import { expectNoStaleRestartRows } from './fixtures/helper-notices-catchup';
import { countdownReloadCases } from './fixtures/helper-notices-native';
import { expectOrderedTrio } from './fixtures/helper-notices-order';

// T14: trace/video are worker-scoped in Playwright, so disable them at file scope.
// Page-side paint JSON, passive frame receipts and explicit screenshots remain.
test.use({ storageState: { cookies: [], origins: [] }, trace: 'off', video: 'off' });
test.describe.configure({ retries: 0 });
test.setTimeout(150_000);

async function afterRealWait(scene: NoticeScene, seconds: number) {
  const initial = scene.traffic.frames.find(f => f.type === 'provider_retry' && f.session_id === scene.root.id &&
    f.child_session_id === scene.children[0].id);
  expect(initial?.sent_at, 'positive timing instrument: real server retry frame').toEqual(expect.any(String));
  await delay(Math.max(0, Date.parse(String(initial!.sent_at)) + seconds * 1000 - Date.now()));
}
async function ended(scene: NoticeScene, index = 0) {
  const result = await scene.gateway.apiFetch('GET', `/api/v1/sessions/${scene.children[index].id}`);
  expect(result.status).toBe(200);
  return SessionDetail.parse(result.body).session.lifecycle_state;
}

for (const finish of ['failed', 'stopped'] as const) {
  test(`named row leaves when helper ${finish}`, async ({ page }, info) => {
    const script: HelperScript = finish === 'failed' ? 'failure' : 'retry';
    const scene = await createNoticeScene(page, info, { script, wait: finish === 'failed' ? 1 : 60 });
    try {
      await scene.releaseFailures(); await expectNamed(scene);
      if (finish === 'stopped') {
        await afterRealWait(scene, 5);
        await scene.own.getByTestId('stop-btn').click();
      }
      await expect.poll(() => ended(scene), { timeout: 95_000 }).toBe(finish);
      await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toEqual([]);
      const clears = scene.traffic.frames.filter(f => f.type === 'provider_status' && f.state === 'ended' && f.child_session_id === scene.children[0].id);
      expect(clears).toHaveLength(1);
    } finally { await scene.close(); }
  });
}

for (const duplicateNames of [false, true]) {
  test(`two helpers, one ends; independent rows and own countdown; duplicate names=${duplicateNames}`, async ({ page }, info) => {
    const scene = await createNoticeScene(page, info, { script: 'retry', wait: 5, count: 2, duplicateNames, parentRetry: true });
    try {
      await scene.releaseFailures();
      if (duplicateNames) await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toHaveLength(2);
      else { await expectNamed(scene); await expectNamed(scene, 'Writer'); }
      const ownBefore = scene.traffic.frames.find(f => f.type === 'provider_retry' && !f.child_session_id && f.session_id === scene.root.id);
      expect(ownBefore?.retry_after_seconds).toBe(20);
      await recoverHelper(scene);
      const ownIndicator = page.getByTestId('provider-retry-indicator').first();
      await expectPainted(ownIndicator, /^openrouter is rate-limiting.*attempt/);
      expect(scene.traffic.frames.filter(f => f.type === 'provider_retry' && !f.child_session_id && f.session_id === scene.root.id), 'helper recovery cannot restart the root retry time').toEqual([ownBefore]);
      scene.provider.finish[0].resolve();
      await expect.poll(() => ended(scene), { timeout: 40_000 }).toBe('done');
      // Writer's second HTTP call has now been silent through Researcher's
      // real30s tool. FR-006 requires the next notice, not the obsolete5s retry.
      const writerCall = scene.provider.evidence.requests.find(r => r.role === 'helper-1' && r.call === 2);
      expect(writerCall, 'positive control: Writer actually made its second model request').toBeDefined();
      const writerRetry = scene.traffic.frames.find(f => f.type === 'provider_retry' && f.child_session_id === scene.children[1].id);
      expect(writerRetry?.turn_id, 'positive control: second helper has its own real retry turn').toEqual(expect.any(String));
      const waitingIndex = () => scene.traffic.frames.findIndex(f => f.type === 'provider_status' && f.state === 'waiting' &&
        f.child_session_id === scene.children[1].id && f.turn_id === writerRetry!.turn_id);
      // Actual second request→silence threshold30s plus the spec's2s show budget.
      await expect.poll(waitingIndex, { message: 'FR-006: actual Writer silence notice after its unanswered retry',
        timeout: Math.max(1, writerCall!.at + 32_000 - Date.now()) }).toBeGreaterThanOrEqual(0);
      await expectNamed(scene, duplicateNames ? 'Researcher' : 'Writer', "hasn't responded", scene.traffic.receivedAt[waitingIndex()]);
      await expect.poll(() => visibleNamed(page, duplicateNames ? 'Researcher' : 'Writer', '.*'),
        { message: 'FR-007: exactly the still-active helper remains, in its current state' }).toHaveLength(1);
      if (!duplicateNames) expect(await visibleNamed(page, 'Researcher', '.*'), 'FR-006: ended Researcher has no row').toEqual([]);
    } finally { await scene.close(); }
  });
}

test('four helpers: first-three order, truthful summary and promotion; 320px composer and Stop remain usable', async ({ page }, info) => {
  // Spec long-name edge; 100 is the public Agent display-name maximum.
  const longName = 'Researcher with a deliberately long display name '.repeat(3).slice(0, 100);
  const scene = await createNoticeScene(page, info, { script: 'retry', wait: 60, count: 4, parentWriting: true, helperNames: [longName] });
  try {
    await scene.releaseFailures(); await expectNamed(scene, longName);
    await expectNamed(scene, 'Writer'); await expectNamed(scene, 'Helper 2');
    await expect.poll(() => visibleNamed(page, 'Helper 3', 'Retrying')).toEqual([]);
    await expectPainted(page.getByText('1 more helper has a model notice', { exact: true }), '1 more helper has a model notice');
    await page.setViewportSize({ width: 320, height: 800 });
    const measured = await visibleNamedRows(page, longName, 'Retrying automatically');
    expect(measured, 'FR-009: one painted long-name row before reflow measurement').toHaveLength(1);
    const lineCount = measured[0].lines;
    expect(lineCount, 'FR-009: the maximum-length helper name wraps onto multiple lines at 320px').toBeGreaterThan(1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'FR-009 narrow row wraps without horizontal scrolling').toBe(true);
    await expect(chatInput(page)).toBeEnabled(); await expect(page.getByTestId('stop-btn')).toBeEnabled();
    await chatInput(page).fill('composer remains usable');
    await openSessionByDeepLink(scene.own, scene.children[0].id, scene.gateway.baseURL);
    await scene.own.getByTestId('stop-btn').click();
    await expect.poll(() => ended(scene, 0), { message: 'positive control: Stop targeted the oldest helper, not the previous route' }).toBe('stopped');
    expect(await ended(scene, 3), 'the overflow helper genuinely remains active to promote').toBe('working');
    await expectNamed(scene, 'Helper 3');
    await expect(page.getByText('1 more helper has a model notice', { exact: true })).toHaveCount(0);
    await recordScene(scene, info, 'narrow-promotion');
  } finally { await scene.close(); }
});

test('grandchild copies go top and own only, then clear while middle helper is still running', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'retry', wait: 10, nested: true, count: 2 });
  try {
    await scene.releaseFailures(); await expectNamed(scene);
    const middle = await page.context().newPage();
    try {
      await openSessionByDeepLink(middle, scene.children[0].id, scene.gateway.baseURL); await waitForConnected(middle);
      await expect.poll(() => visibleNamed(middle, 'Researcher', 'Retrying')).toEqual([]);
      await recoverHelper(scene, 1);
      scene.provider.finish[1].resolve();
      await expect.poll(() => ended(scene, 1), { timeout: 40_000 }).toBe('done');
      await expect.poll(() => visibleNamed(page, 'Researcher', 'retry')).toEqual([]);
      expect(await ended(scene, 0)).not.toBe('done');
    } finally { await middle.close(); }
  } finally { await scene.close(); }
});

for (const roster of ['missing', 'loading', 'failed'] as const) {
  test(`unknown helper roster ${roster}: Helper prefix without any raw id`, async ({ page }, info) => {
    const scene = await createNoticeScene(page, info, { script: 'retry', wait: 60 });
    try {
      let heldRosterRequests = 0;
      await page.route('**/api/v1/agents', async route => {
        if (roster === 'loading') {
          // Hold the shared roster query, not the separate REST lookup that
          // workspace entry also needs before it can mount the chat at all.
          if (heldRosterRequests === 0) {
            heldRosterRequests++;
            await new Promise<void>(resolve => page.once('close', () => resolve()));
          } else await route.continue();
        } else await route.fulfill({ status: roster === 'missing' ? 200 : 503, contentType: 'application/json', body: roster === 'missing' ? '[]' : '{"error":"roster unavailable"}' });
      });
      await page.reload(); await waitForConnected(page);
      await expect(chatInput(page), 'positive control: roster loading must not stall chat restoration').toBeVisible();
      if (roster === 'loading') expect(heldRosterRequests, 'one real roster query remains pending').toBe(1);
      await scene.releaseFailures();
      await expectNamed(scene, 'Helper');
      const rows = await visibleNamed(page, 'Helper', 'Retrying automatically');
      expect(rows, 'FR-005: exact fallback prefix belongs to one visible notice').toHaveLength(1);
      for (const id of [scene.agents[0].id, scene.children[0].id]) expect(rows[0], 'FR-005: named notice never exposes an identity').not.toContain(id);
    } finally { await scene.close(); }
  });
}

// FR-006/014: fault only transport, never notice production/reducer state.
for (const catchup of ['incremental', 'snapshot', 'restart', 'live_only'] as const) {
  test(`missed helper end reconnects through ${catchup}; ${catchup === 'restart' ? 'old rows clear before Writer resumes its notice' : 'Writer survives and Researcher leaves'}`, async ({ page }, info) => {
    const scene = await createNoticeScene(page, info, { script: 'retry', helperScripts: ['retry', 'silence'], wait: 10, count: 2, unavailableHistory: catchup === 'live_only' });
    try {
      await scene.releaseFailures(); await expectNamed(scene);
      await expect.poll(() => scene.link.frames.some(f => f.type === 'provider_status' && f.state === 'waiting' && f.child_session_id === scene.children[1].id),
        { message: 'positive control: real Writer reaches the 30 s silence threshold', timeout: 35_000 }).toBe(true);
      await expectNamed(scene, 'Writer', "hasn't responded");
      scene.link.disconnect();
      scene.provider.answer[0].resolve(); scene.provider.finish[0].resolve();
      await expect.poll(() => ended(scene, 0), { message: 'positive control: actual helper ends while top is disconnected', timeout: 45_000 }).toBe('done');
      expect(await ended(scene, 1), 'Writer genuinely remains active before catch-up').toBe('working');
      const before = scene.link.frames.length;
      const oldWriter = scene.traffic.frames.find(f => f.type === 'provider_status' && f.state === 'waiting' && f.child_session_id === scene.children[1].id);
      const writerCalls = scene.provider.evidence.requests.filter(r => r.role === 'helper-1').length;
      const restartAt = Date.now();
      if (catchup === 'restart') {
        // Corrected spec f900e29a72: interrupted notices are not persisted;
        // an actual resumed turn must earn a new notice, not replay the old one.
        await scene.gateway.kill9(); await scene.gateway.restart({ relogin: false });
      }
      await scene.catchupReceipt.arm(scene.root.id);
      await scene.link.reconnect(catchup === 'snapshot' || catchup === 'live_only');
      await waitForConnected(page, { timeout: 15_000 });
      // Upstream frames/forwarded sends are not page delivery. This immutable
      // FIRST page-side observation never retries a stale DOM until it clears.
      const first = await scene.catchupReceipt.first(info);
      const completion = first.frame;
      expect(completion?.mode, 'real server selected the specified catch-up path').toBe(catchup === 'incremental' ? 'incremental' : catchup === 'live_only' ? 'live_only' : 'snapshot');
      if (catchup === 'snapshot') expect(scene.link.frames.slice(before).find(f => f.type === 'session_snapshot')?.reason).toBe('retention_exceeded');
      if (catchup === 'restart') expect(scene.link.frames.slice(before).find(f => f.type === 'session_snapshot')?.reason).toBe('boot_mismatch');
      if (catchup === 'restart') expectNoStaleRestartRows(first);
      // FR-006: the ended turn has no row of ANY notice state. A lowercase
      // "retry" alternative would also miss a stale "Retrying now…" row.
      await expect.poll(() => visibleNamed(page, 'Researcher', '.*')).toEqual([]);
      if (catchup === 'restart') await expectRestartedWriter(scene, restartAt, writerCalls, oldWriter?.turn_id);
      else await expectNamed(scene, 'Writer', "hasn't responded");
      await recordScene(scene, info, `missed-end-${catchup}`);
    } finally { await scene.close(); }
  });
}

countdownReloadCases(() => {
test('ordered real held end removes only its helper; two rows become one and replay stays current', async ({ page }, info) => {
  // T8 approved split B: browser covers legal ordered transport/replay for two
  // real helper turns; the same-chat late-publication race is the sequenced
  // reducer case (old retry1, newer retry2, old ended3), not transport reordering.
  const scene = await createNoticeScene(page, info, { script: 'retry', helperWaits: [60, 120], count: 2, duplicateNames: true });
  try {
    await scene.releaseFailures();
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying automatically'), {
      message: 'FR-005/007: two real same-name helper turns are separately visible', timeout: 2_000,
    }).toHaveLength(2);
    await afterRealWait(scene, 2);
    const oldClause = 'Retrying automatically in 0:[0-5][0-9] ';
    const survivorClause = 'Retrying automatically in (?:1:[0-5][0-9]|2:00) ';
    await expectNamed(scene, 'Researcher', oldClause);
    await expectNamed(scene, 'Researcher', survivorClause);
    const old = scene.traffic.frames.find(f => f.type === 'provider_retry' && f.child_session_id === scene.children[0].id);
    expect(old?.turn_id).toEqual(expect.any(String));
    scene.link.holdEnded();
    await openSessionByDeepLink(scene.own, scene.children[0].id, scene.gateway.baseURL);
    await scene.own.getByTestId('stop-btn').click();
    await expect.poll(() => ended(scene, 0)).toBe('stopped');
    await expect.poll(() => scene.link.heldEnded().filter(f => f.turn_id === old!.turn_id).length,
      { message: 'positive control: the actual stopped-turn end is held before its ordered suffix' }).toBe(1);
    expect(scene.link.forwarded.filter(f => f.type === 'provider_retry').map(f => f.child_session_id),
      'positive delivery instrument: both real retries were forwarded to the page').toEqual(scene.children.map(c => c.id));
    expect(scene.link.forwarded.filter(f => f.type === 'provider_status' && f.state === 'ended' && f.turn_id === old!.turn_id),
      'FR-006 delivery control: no old end is forwarded on ANY owned socket before release').toEqual([]);
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying automatically'),
      { message: 'FR-005/006: both rows remain until ordered ended delivery', timeout: 2_000 }).toHaveLength(2);
    const suffix = scene.link.deliverHeldEnd();
    const end = suffix.find(f => f.type === 'provider_status' && f.state === 'ended' && f.turn_id === old!.turn_id);
    expect(end?.seq, 'positive control: the real held end retains its original server sequence').toEqual(expect.any(Number));
    expect(scene.link.forwarded.filter(f => f.type === 'provider_status' && f.state === 'ended' && f.turn_id === old!.turn_id),
      'FR-006 delivery control: the exact original end is forwarded once, only on release').toEqual([end]);
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying automatically'),
      { message: 'FR-006/007: ordered end leaves exactly the other helper turn', timeout: 2_000 }).toHaveLength(1);
    expect(await visibleNamed(page, 'Researcher', oldClause)).toEqual([]);
    await expectNamed(scene, 'Researcher', survivorClause);
    expect(await ended(scene, 1), 'positive control: the surviving helper is still working').toBe('working');
    // T14: the held-end controls above keep their real proxy; only the later
    // measured reload is native. Exclude its warm-up from the reload fence.
    await scene.nativeCountdownPage();
    const before = scene.traffic.frames.length;
    await reloadCountdownPair(scene, info, 'ordered-survivor', [1], 1);
    await expect.poll(() => scene.traffic.frames.slice(before).filter(f => f.type === 'catch_up_complete').length,
      { message: 'positive control: actual server replay completed after reload' }).toBeGreaterThan(0);
    await expect.poll(() => visibleNamed(scene.page, 'Researcher', 'Retrying automatically'),
      { message: 'FR-008: replay retains exactly the still-active turn', timeout: 2_000 }).toHaveLength(1);
    expect(await visibleNamed(scene.page, 'Researcher', oldClause)).toEqual([]);
    await expectNamed(scene, 'Researcher', survivorClause);
  } finally { await scene.close(); }
});

for (const composition of ['3 waiting', '4 recovered', '2 waiting + 2 recovered'] as const) {
  test(`overflow composition ${composition}: exact first-three and summary survive reload`, async ({ page }, info) => {
    const count = composition === '3 waiting' ? 3 : 4;
    // T12: recoverHelper consumes the first two10s waits. Only the helpers
    // that must STILL be waiting at reload get60s; recovery timing is unchanged.
    const scene = await createNoticeScene(page, info, { script: 'retry', wait: 10, count, nativeNotices: true,
      helperWaits: composition === '2 waiting + 2 recovered' ? [10, 10, 60, 60] : undefined });
    try {
      await scene.releaseFailures(); await expectNamed(scene);
      const recover = composition === '4 recovered' ? count : composition === '2 waiting + 2 recovered' ? 2 : 0;
      await Promise.all(Array.from({ length: recover }, (_, i) =>
        recoverHelper(scene, i, scene.agents[i].name, i < 3)));
      for (let i = 0; i < 3; i++) await expectNamed(scene, scene.agents[i].name, i < recover ? 'after 1 retry' : 'Retrying');
      await expectOrderedTrio(scene, `overflow ${composition} LIVE`);
      const summary = page.getByText('1 more helper has a model notice', { exact: true });
      if (count === 4) {
        await expectPainted(summary, '1 more helper has a model notice');
        expect((await paintedText(summary))[0]).not.toContain('waiting');
        await expect.poll(() => visibleNamed(page, scene.agents[3].name, 'retry|Retrying')).toEqual([]);
      } else await expect(summary).toHaveCount(0);
      if (recover < count) {
        const waiting = Array.from({ length: Math.min(3, count) - recover }, (_, i) => i + recover);
        if (composition === '2 waiting + 2 recovered') {
          const checkedAt = Date.now();
          const margins = [2, 3].map(index => {
            const frame = scene.traffic.frames.filter(f => f.type === 'provider_retry' && f.child_session_id === scene.children[index].id).at(-1);
            return { index, retryAt: String(frame?.retry_at), remainingMs: Date.parse(String(frame?.retry_at)) - checkedAt };
          });
          await info.attach('helper-notice-overflow-retry-margin', { body: JSON.stringify({ checkedAt, margins }), contentType: 'application/json' });
          // Fixture headroom, not a product timeout or countdown tolerance.
          for (const margin of margins) expect(margin.remainingMs, `T12 fixture: helper ${margin.index} retry is still pending with real reload margin`).toBeGreaterThan(10_000);
        }
        await reloadCountdownPair(scene, info, `overflow-${composition}`, waiting, recover);
      } else {
        // All rows are recovered: no countdown is expected or fabricated.
        await page.reload(); await waitForConnected(page);
      }
      for (let i = 0; i < 3; i++) await expectNamed(scene, scene.agents[i].name, i < recover ? 'after 1 retry' : 'Retrying');
      await expectOrderedTrio(scene, `overflow ${composition} RELOAD`);
    } finally { await scene.close(); }
  });
}

}); // T14: end anonymous trace/video-off overflow/survivor group.
