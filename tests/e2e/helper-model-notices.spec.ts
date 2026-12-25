// #1537 order 7. Approved spec BDD/FR oracle. Only the model HTTP edge is
// scripted; real delegate, turn engine, tools, hub, schemas, store and SPA.
// #1124 F3: split from the original helper-model-notices.spec.ts by describe block
// (3 files, one per E2E shard); every test and assertion is unchanged.
import { setTimeout as delay } from 'node:timers/promises';
import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { waitForConnected } from './fixtures/selectors';
import { chooseLevel } from './fixtures/detail-level';
import { createNoticeScene, expectNamed, visibleNamed, recordScene, type NoticeScene } from './fixtures/helper-notices-harness';
import { SessionDetail } from '../../src/lib/api/generated/schemas';
import { recoverHelper } from './fixtures/helper-notices-recovery';
import { expectPainted, paintedText } from './fixtures/helper-notices-visible';
import { checkNoticeVisibilityInstrument } from './fixtures/helper-notices-instrument';
import { reloadCountdownPair } from './fixtures/helper-notices-reload';
import { countdownReloadCases } from './fixtures/helper-notices-native';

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
async function workingTool(scene: NoticeScene, index = 0) {
  await expect.poll(() => scene.ownTraffic.frames.filter(f => f.type === 'tool_call_start' &&
    (f.call_id === `hm-hold-${index}` || f.tool_call_id === `hm-hold-${index}`)).length,
  { message: 'positive control: real 30 s tool started', timeout: 15_000 }).toBeGreaterThan(0);
}
async function ended(scene: NoticeScene, index = 0) {
  const result = await scene.gateway.apiFetch('GET', `/api/v1/sessions/${scene.children[index].id}`);
  expect(result.status).toBe(200);
  return SessionDetail.parse(result.body).session.lifecycle_state;
}

for (const writing of [false, true]) {
  test(`429 then success: helper before first byte, named main row while writing=${writing}, recovered then ended`, async ({ page }, info) => {
    if (!writing) await checkNoticeVisibilityInstrument(page, info);
    const scene = await createNoticeScene(page, info, { script: 'retry', wait: 10, parentWriting: writing });
    try {
      await scene.releaseFailures();
      await expectNamed(scene);
      await expect(scene.own.getByTestId('provider-retry-indicator'), 'FR-001/004: helper own retry before any answer').toBeVisible();
      await expectPainted(scene.own.getByTestId('provider-retry-indicator'), /OpenRouter answered with an error: "scripted helper unavailable"\. Retrying in \d+:\d{2}/);
      expect((await paintedText(scene.own.getByTestId('provider-retry-indicator')))[0]).not.toContain('Researcher:');
      expect(scene.ownTraffic.frames.filter(f => f.type === 'token' && f.session_id === scene.children[0].id)).toEqual([]);
      await recordScene(scene, info, '429-before-byte');
      await recoverHelper(scene);
      // Notifications spec §11.3: on recovery the browser clears its own
      // notices and adds no note; the server saves the record line.
      await expect(scene.own.getByTestId('provider-retry-indicator')).toHaveCount(0);
      await expect(scene.own.getByTestId('provider-waiting-indicator')).toHaveCount(0);
      await expect(scene.own.getByText('Connection came back', { exact: false })).toHaveCount(0);
      await workingTool(scene);
      expect(await ended(scene)).toBe('working');
      scene.provider.finish[0].resolve();
      await expect.poll(() => ended(scene), { timeout: 40_000 }).toBe('done');
      await expect.poll(() => visibleNamed(page, 'Researcher', 'retry')).toEqual([]);
      const tombstones = scene.traffic.frames.filter(f => f.type === 'provider_status' && f.state === 'ended' && f.child_session_id === scene.children[0].id);
      expect(tombstones).toHaveLength(1);
      expect(scene.provider.evidence.errors).toEqual([]);
      scene.provider.parentFinish.resolve();
      await expect.poll(() => scene.provider.evidence.parentDone).toBe(true);
      await page.reload(); await waitForConnected(page);
      await scene.own.reload(); await waitForConnected(scene.own);
      // FR-011 preserves ordinary saved answers; it does not forbid a second
      // real parent turn after handback. Each accepted answer must be painted.
      await expect.poll(() => paintedText(page.getByText('HM_ROOT_OK', { exact: false })), {
        message: 'FR-011: a genuine saved root answer remains painted after reload', timeout: 2_000,
      }).toEqual(expect.arrayContaining([expect.stringMatching(/HM_ROOT_OK/)]));
      await expectPainted(scene.own.getByText('HM_CHILD_0_OK', { exact: true }), 'HM_CHILD_0_OK');
      await expect(page.getByTestId('provider-retry-indicator')).toHaveCount(0);
      await expect(scene.own.getByTestId('provider-waiting-indicator')).toHaveCount(0);
    } finally { await scene.close(); }
  });
}

test('minimum Retry-After 1 is announced and recovers without an invented extra retry', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'retry', wait: 1 });
  try {
    await scene.releaseFailures(); await expectNamed(scene);
    const namedRetry = scene.traffic.frames.find(f => f.type === 'provider_retry' && f.child_session_id === scene.children[0].id);
    expect(namedRetry?.retry_after_seconds).toBe(1);
    await recoverHelper(scene);
  } finally { await scene.close(); }
});

for (const script of ['empty', 'timeout'] as const) {
  test(`${script}: both retry sentences and responding clear while real 30 s tool still runs, including reload`, async ({ page }, info) => {
    const scene = await createNoticeScene(page, info, { script });
    try {
      await scene.releaseFailures();
      // Notifications spec §13.2 and §14.1: an empty reply names no cause; a
      // request with no response headers is a network failure, timed out.
      const cause = script === 'empty' ? "I can't get a reply from OpenRouter yet\\."
        : "I can't reach OpenRouter: it did not answer in time\\.";
      await expectNamed(scene, 'Researcher', `${cause} Retrying in`);
      await expectPainted(scene.own.getByTestId('provider-retry-indicator'), new RegExp(`${cause} Retrying in \\d+:\\d{2}`));
      scene.provider.answer[0].resolve(); await workingTool(scene);
      await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toEqual([]);
      expect(await ended(scene)).toBe('working');
      await page.reload(); await waitForConnected(page);
      await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toEqual([]);
      expect(scene.traffic.frames.filter(f => f.type === 'provider_status' && f.child_session_id === scene.children[0].id && f.state === 'recovered')).toEqual([]);
    } finally { await scene.close(); }
  });
}

test('fallback first-call tool answer: primary 429 x3 + fallback x1 clears named row, no top fallback note', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'fallback', wait: 2 });
  try {
    await scene.releaseFailures(); await expectNamed(scene);
    scene.provider.answer[0].resolve();
    await expect.poll(() => scene.provider.evidence.requests.filter(r => r.role === 'helper-0' && r.model === 'hm-fallback').length, { timeout: 15_000 }).toBeGreaterThanOrEqual(1);
    const requests = scene.provider.evidence.requests.filter(r => r.role === 'helper-0').slice(0, 4);
    expect(requests.map(r => r.model)).toEqual([requests[0].model, requests[0].model, requests[0].model, 'hm-fallback']);
    expect(requests.slice(0, 3).map(r => r.status)).toEqual([429, 429, 429]);
    await workingTool(scene);
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toEqual([]);
    expect(await ended(scene)).toBe('working');
    await expect(page.getByText(/Answered by the Fallback model/)).toHaveCount(0);
    await page.reload(); await waitForConnected(page);
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toEqual([]);
    scene.provider.finish[0].resolve();
    await expect.poll(() => ended(scene), { timeout: 40_000 }).toBe('done');
    // Notifications spec §12.2 row L8: once the reply has ended, the backup
    // note is hidden at Normal and shows at Verbose.
    await scene.own.reload(); await waitForConnected(scene.own);
    await expectPainted(scene.own.getByText('HM_CHILD_0_OK', { exact: true }), 'HM_CHILD_0_OK');
    await expect(scene.own.getByText(/Answered by the Fallback model/)).toHaveCount(0);
    await chooseLevel(scene.own, scene.gateway, 'Verbose');
    await scene.own.reload(); await waitForConnected(scene.own);
    await expectPainted(scene.own.getByText(/Answered by the Fallback model/), /Answered by the Fallback model/);
    await expectPainted(scene.own.getByText('HM_CHILD_0_OK', { exact: true }), 'HM_CHILD_0_OK');
  } finally { await scene.close(); }
});

for (const seconds of [29, 35]) {
  test(`silence ${seconds}s: real threshold, both chats, responding clear`, async ({ page }, info) => {
    const scene = await createNoticeScene(page, info, { script: 'silence' });
    try {
      await scene.releaseFailures();
      const start = scene.provider.helpers[0].firstAt;
      if (seconds === 29) {
        await delay(Math.max(0, start + 29_000 - Date.now()));
        expect(scene.traffic.frames.filter(f => f.type === 'provider_status' && f.state === 'waiting')).toEqual([]);
        await expect(scene.own.getByTestId('provider-waiting-indicator')).toHaveCount(0);
      } else {
        await expect.poll(() => scene.traffic.frames.filter(f => f.type === 'provider_status' && f.state === 'waiting').length,
          { message: 'real 30 second silence watcher must fire', timeout: 35_000 }).toBeGreaterThan(0);
        await expectNamed(scene, 'Researcher', "hasn't responded");
        await expect(scene.own.getByTestId('provider-waiting-indicator')).toBeVisible();
        await expectPainted(scene.own.getByTestId('provider-waiting-indicator'), /hasn't responded/);
        await delay(Math.max(0, start + 35_000 - Date.now()));
      }
      scene.provider.answer[0].resolve(); await workingTool(scene);
      await expect.poll(() => visibleNamed(page, 'Researcher', "hasn't responded")).toEqual([]);
      await expect(scene.own.getByTestId('provider-waiting-indicator')).toHaveCount(0);
    } finally { await scene.close(); }
  });
}

countdownReloadCases(() => {
test('silence then 429: clear-before-retry live and after reload in both chats', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'silence-retry', wait: 20, parentSilenceRetry: true, nativeNotices: true });
  try {
    await scene.releaseFailures();
    // Derive the opaque own turn id from an actual main-agent token, not a
    // helper copy or an assumed turn-id format. Legacy status has no agent_id.
    const ownStart = scene.link.forwarded.find(f => f.type === 'token' && f.session_id === scene.root.id &&
      f.agent_id === scene.parent.id && f.content === 'HM_PARENT_DELEGATING ');
    const ownTurn = ownStart?.turn_id;
    expect(ownTurn, 'FR-013 own positive control: real main-agent token identifies the OWN turn').toEqual(expect.any(String));
    const ownWaiting = () => scene.link.forwarded.find(f => f.type === 'provider_status' && f.state === 'waiting' &&
      f.session_id === scene.root.id && !f.child_session_id && f.turn_id === ownTurn);
    await expect.poll(ownWaiting, { message: 'FR-013 own positive control: real main-agent silence threshold', timeout: 35_000 }).toBeDefined();
    const ownRequest = scene.provider.evidence.requests.find(r => r.role === 'parent' && r.call === 2);
    expect(ownRequest, 'own continuation actually reached the scripted model edge').toBeDefined();
    expect(ownRequest!.status, 'own request is still silent before the external HTTP failure').toBeUndefined();
    await expectPainted(page.getByTestId('provider-waiting-indicator'), /hasn't responded/);
    scene.provider.parentFailure.resolve();
    const ownRetry = () => scene.link.forwarded.find(f => f.type === 'provider_retry' && f.session_id === scene.root.id &&
      !f.child_session_id && f.turn_id === ownTurn);
    await expect.poll(ownRetry, { message: 'FR-013 own positive control: real retry after own HTTP 429' }).toBeDefined();
    expect(ownRequest!.status, 'the actual own model request failed with 429').toBe(429);
    expect(ownRetry()!.retry_after_seconds, 'own backoff is the scripted 60 s, independent of the helper 20 s').toBe(60);
    const ownEvents = scene.link.forwarded.filter(f => f.session_id === scene.root.id && !f.child_session_id &&
      f.turn_id === ownTurn && (f.type === 'provider_status' || f.type === 'provider_retry'));
    expect(ownEvents.slice(0, 3).map(f => f.type === 'provider_retry' ? 'retry' : f.state),
      'FR-013 own live: silence clear is published BEFORE the new own retry').toEqual(['waiting', 'responding', 'retry']);
    const ownSentence = /^OpenRouter answered with an error: "main model is temporarily rate limited"\. Retrying in \d:\d{2} \(attempt 2 of 6\)…$/;
    await expectPainted(page.getByTestId('provider-retry-indicator'), ownSentence);
    await expect(page.getByTestId('provider-waiting-indicator'), 'FR-013 own live: old silence is gone').toHaveCount(0);
    const helperWaitingIndex = () => scene.traffic.frames.findIndex(f => f.type === 'provider_status' && f.state === 'waiting' &&
      f.session_id === scene.root.id && f.turn_id !== ownTurn);
    await expect.poll(helperWaitingIndex, { message: 'positive control: the helper silence copy actually arrived',
      timeout: Math.max(1, scene.provider.helpers[0].firstAt + 35_000 - Date.now()) }).toBeGreaterThanOrEqual(0);
    await expectNamed(scene, 'Researcher', "hasn't responded", scene.traffic.receivedAt[helperWaitingIndex()]);
    scene.provider.answer[0].resolve();
    await expectNamed(scene);
    for (const [sid, frames] of [[scene.root.id, scene.link.forwarded], [scene.children[0].id, scene.ownTraffic.frames]] as const) {
      const relevant = frames.filter(f => f.session_id === sid && f.turn_id !== ownTurn && (f.type === 'provider_status' || f.type === 'provider_retry'));
      expect(relevant.slice(0, 3).map(f => f.type === 'provider_retry' ? 'retry' : f.state)).toEqual(['waiting', 'responding', 'retry']);
    }
    await afterRealWait(scene, 5);
    const beforeReload = scene.link.forwarded.length;
    // Chief correction b57b0f8713: true remaining at FIRST page-side paint
    // ±1s; independent measured navigation→paint <=2s, never poll-return time.
    await reloadCountdownPair(scene, info, 'silence-429', [0], 0,
      [{ sessionId: scene.root.id, kind: 'own', retryAt: String(ownRetry()!.retry_at) }]);
    await expectPainted(page.getByTestId('provider-retry-indicator'), ownSentence);
    await expect(page.getByTestId('provider-waiting-indicator'), 'FR-013 own reload: old silence cannot erase the retry').toHaveCount(0);
    await expect.poll(() => scene.link.forwarded.slice(beforeReload).filter(f => f.type === 'provider_retry' &&
      f.session_id === scene.root.id && !f.child_session_id && f.turn_id === ownTurn).map(f => f.retry_at),
    { message: 'FR-013 own replay: the same real countdown survives actual reload', timeout: 2_000 }).toEqual([ownRetry()!.retry_at]);
    await afterRealWait(scene, 21); await workingTool(scene);
    await expectNamed(scene, 'Researcher', 'after 1 retry');
    await page.reload(); await waitForConnected(page);
    await expectNamed(scene, 'Researcher', 'after 1 retry');
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying')).toEqual([]);
  } finally { await scene.close(); }
});

test('reload at s5 after root done at s3 retains 0:24..0:26 in top and helper', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'retry', wait: 30, parentWriting: true, nativeNotices: true });
  try {
    await scene.releaseFailures(); await expectNamed(scene);
    await afterRealWait(scene, 3); scene.provider.parentFinish.resolve();
    await expect.poll(() => scene.provider.evidence.parentDone).toBe(true);
    await afterRealWait(scene, 5);
    // Historical case title/identity retained; b57b0f8713 replaces the old
    // fixed range with the page-measured ±1s oracle in BOTH chats.
    await reloadCountdownPair(scene, info, 'thirty-second-wait');
    await recordScene(scene, info, 'reattach-five-seconds');
  } finally { await scene.close(); }
});

test('same turn retry → recovery → real tool → retry: only current row replays', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'repeat', wait: 10, nativeNotices: true });
  try {
    await scene.releaseFailures(); await expectNamed(scene);
    await recoverHelper(scene);
    await page.reload(); await waitForConnected(page);
    await expectNamed(scene, 'Researcher', 'after 1 retry');
    await expect.poll(() => visibleNamed(page, 'Researcher', 'Retrying in')).toEqual([]);
    await expect.poll(() => scene.provider.evidence.requests.filter(r => r.role === 'helper-0' && r.status === 429).length, { timeout: 40_000 }).toBe(2);
    await expectNamed(scene);
    const retries = scene.traffic.frames.filter(f => f.type === 'provider_retry' && f.child_session_id === scene.children[0].id);
    expect(new Set(retries.map(f => f.turn_id)).size).toBe(1);
    await reloadCountdownPair(scene, info, 'same-turn-later-retry');
    await expectNamed(scene);
    await expect.poll(() => visibleNamed(page, 'Researcher', 'after 1 retry')).toEqual([]);
  } finally { await scene.close(); }
});

}); // T14: end anonymous trace/video-off countdown group.
