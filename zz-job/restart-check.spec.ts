import { chromium, expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test'
import { GatewayProcess } from '../tests/e2e/fixtures/gateway-process'
import { startHeldStreamProvider } from '../tests/e2e/fixtures/held-stream-provider'
import { startScriptedReplyProvider } from '../tests/e2e/fixtures/scripted-reply-provider'
import { E2E_FALLBACK } from '../tests/e2e/fixtures/e2e-model'
import { assistantMessages, chatInput, waitForConnected } from '../tests/e2e/fixtures/selectors'
import { freshChat } from '../tests/e2e/fixtures/session-setup'

const STOP = '[data-testid="stop-btn"]'
const PROMPT_RUN = 'Write a long paragraph about a lighthouse at dawn.'
const PROMPT_IDLE = 'Answer this short question before the pause.'
const CHUNK_TEXT = 'The lighthouse beam turns slowly across the water.'
const IDLE_ANSWER = 'The short answer was saved before the pause.'

type Sample = {
  n: number
  src: string
  t: number
  stop: boolean
  stopExact: boolean
  wait: boolean
  note: boolean
  active: boolean
  ph: string
  noteText: string
}
type ProbeEvent = Sample & { key: string }
type ProbeResult = {
  t0: number
  wall0: number
  samples: Sample[]
  events: ProbeEvent[]
  paints: Array<{ name: string; startTime: number }>
  errors: string[]
}
type FinalSnapshot = {
  href: string
  placeholder: string
  stop: boolean
  noteText: string
  active: boolean
  assistantText: string
}

const LAUNCH_ARGS = [
  '--disable-background-timer-throttling',
  '--disable-renderer-backgrounding',
  '--disable-backgrounding-occluded-windows',
]

function probeInitScript(sessionId: string): string {
  return `(() => {
  const SESSION = ${JSON.stringify(sessionId)};
  const probe = { t0: performance.now(), wall0: Date.now(), samples: [], events: [], paints: [], errors: [] };
  window.__restartProbe = probe;
  let lastKey = null;
  let seq = 0;
  function read(src) {
    const t = Math.round((performance.now() - probe.t0) * 10) / 10;
    const stopExact = !!document.querySelector('[data-testid="stop-btn"]');
    let stopAlt = false;
    for (const el of document.querySelectorAll('button')) {
      const label = ((el.getAttribute('aria-label') || '') + ' ' + (el.textContent || '')).trim();
      if (/^(stop|stopping)\\b/i.test(label)) stopAlt = true;
    }
    let ph = '';
    for (const el of document.querySelectorAll('textarea, input, [contenteditable="true"], [role="textbox"]')) {
      const p = el.getAttribute('placeholder') || el.getAttribute('aria-placeholder') || '';
      if (p) ph += (ph ? ' | ' : '') + p;
    }
    const bodyText = document.body ? (document.body.innerText || '') : '';
    const wait = /Waiting for response/i.test(ph) || /Waiting for response/i.test(bodyText);
    const noteEl = document.querySelector('[data-testid="restart-interrupted-notice"]');
    let noteText = '';
    if (noteEl) noteText = (noteEl.innerText || '').trim().slice(0, 220);
    else if (/Interrupted/.test(bodyText)) {
      const m = bodyText.match(/[^\\n]*Interrupted[^\\n]*/);
      if (m) noteText = m[0].trim().slice(0, 220);
    }
    const note = !!noteEl || /Interrupted/.test(bodyText);
    const active = !!document.querySelector('[data-active-session-id="' + SESSION + '"]');
    return { n: seq++, src, t, stop: stopExact || stopAlt, stopExact, wait, note, active, ph: ph.slice(0, 200), noteText };
  }
  function sample(src) {
    try {
      const rec = read(src);
      probe.samples.push(rec);
      const key = (rec.stop ? 'S' : '-') + (rec.wait ? 'W' : '-') + (rec.note ? 'N' : '-') + (rec.active ? 'A' : '-') + (rec.stopExact ? 'E' : '-');
      if (key !== lastKey) {
        probe.events.push(Object.assign({ key }, rec));
        lastKey = key;
      }
    } catch (e) {
      probe.errors.push(String(e));
    }
  }
  sample('init');
  setInterval(() => sample('tick'), 50);
  let observed = false;
  function startObserver() {
    if (observed || !document.documentElement) return;
    observed = true;
    try {
      new MutationObserver(() => sample('mut')).observe(document.documentElement, {
        subtree: true, childList: true, characterData: true, attributes: true,
        attributeFilter: ['placeholder', 'aria-placeholder', 'data-testid', 'data-active-session-id'],
      });
    } catch (e) {
      probe.errors.push('observer: ' + String(e));
    }
  }
  startObserver();
  if (!observed) document.addEventListener('DOMContentLoaded', startObserver, { once: true });
  window.addEventListener('load', () => {
    sample('load');
    try {
      probe.paints = performance.getEntriesByType('paint').map(p => ({ name: p.name, startTime: Math.round(p.startTime * 10) / 10 }));
    } catch (e) {
      probe.errors.push('paint: ' + String(e));
    }
  });
})();`
}

async function uiLogin(page: Page, baseURL: string, username: string, password: string): Promise<void> {
  await page.goto(baseURL)
  await expect(page.locator('#login-username')).toBeVisible({ timeout: 20_000 })
  await page.locator('#login-username').pressSequentially(username)
  await page.locator('#login-password').pressSequentially(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).not.toHaveURL(/\/#\/login/, { timeout: 20_000 })
  await expect(chatInput(page)).toBeVisible({ timeout: 20_000 })
  await waitForConnected(page)
}

async function openFreshChat(page: Page, baseURL: string, username: string, password: string): Promise<string> {
  await uiLogin(page, baseURL, username, password)
  const chat = await freshChat(page)
  await expect(page.locator(`[data-active-session-id="${chat.sessionId}"]`)).toBeVisible({ timeout: 15_000 })
  return chat.sessionId
}

function fmtTimes(times: number[]): string {
  if (times.length === 0) return 'none'
  if (times.length <= 20) return times.join(',')
  return `${times.slice(0, 10).join(',')},...(${times.length})...${times[times.length - 1]}`
}

function summarise(
  label: string,
  probe: ProbeResult,
  final: FinalSnapshot,
  extra: Record<string, unknown>,
): { stopWithin10: boolean; waitWithin10: boolean; noteWithin10: boolean; activeSeen: boolean } {
  const ticks = probe.samples.filter(s => s.src === 'tick').map(s => s.t)
  const gaps: number[] = []
  for (let i = 1; i < ticks.length; i++) gaps.push(Math.round((ticks[i] - ticks[i - 1]) * 10) / 10)
  const gapMin = gaps.length ? Math.min(...gaps) : -1
  const gapMax = gaps.length ? Math.max(...gaps) : -1
  const gapAvg = gaps.length ? Math.round((gaps.reduce((a, b) => a + b, 0) / gaps.length) * 10) / 10 : -1
  const within = (s: Sample) => s.t <= 10000
  const stopTimes = probe.samples.filter(s => s.stop && within(s)).map(s => s.t)
  const waitTimes = probe.samples.filter(s => s.wait && within(s)).map(s => s.t)
  const noteTimes = probe.samples.filter(s => s.note && within(s)).map(s => s.t)
  const activeTimes = probe.samples.filter(s => s.active).map(s => s.t)
  const firstNoteText = probe.samples.find(s => s.note && s.noteText)?.noteText ?? ''
  const summary = {
    label,
    firstSampleT: probe.samples[0]?.t ?? -1,
    lastSampleT: probe.samples[probe.samples.length - 1]?.t ?? -1,
    samples: probe.samples.length,
    ticks: ticks.length,
    tickGapMs: { min: gapMin, max: gapMax, avg: gapAvg },
    paints: probe.paints,
    activeSeen: activeTimes.length > 0,
    firstActiveT: activeTimes[0] ?? -1,
    stopWithin10s: stopTimes.length > 0,
    stopBasis: probe.samples.some(s => s.stop && !s.stopExact && within(s)) ? 'alt-or-exact' : stopTimes.length ? 'exact' : 'none',
    stopCount: stopTimes.length,
    stopTimes: fmtTimes(stopTimes),
    waitWithin10s: waitTimes.length > 0,
    waitCount: waitTimes.length,
    waitTimes: fmtTimes(waitTimes),
    noteWithin10s: noteTimes.length > 0,
    noteCount: noteTimes.length,
    noteTimes: fmtTimes(noteTimes),
    firstNoteText,
    errors: probe.errors,
    final,
    extra,
  }
  console.log(`TRY_${label}_SUMMARY ${JSON.stringify(summary)}`)
  for (const ev of probe.events) {
    console.log(
      `TRY_${label}_EVENT t=${ev.t} key=${ev.key} stop=${ev.stop} stopExact=${ev.stopExact} wait=${ev.wait} note=${ev.note} active=${ev.active} ph=${JSON.stringify(ev.ph)} noteText=${JSON.stringify(ev.noteText)}`,
    )
  }
  return {
    stopWithin10: stopTimes.length > 0,
    waitWithin10: waitTimes.length > 0,
    noteWithin10: noteTimes.length > 0,
    activeSeen: activeTimes.length > 0,
  }
}

async function openProbedFreshTab(
  browser: Browser,
  cookies: Array<{ name: string; value: string; domain: string; path: string; expires: number; httpOnly: boolean; secure: boolean; sameSite: 'Strict' | 'Lax' | 'None' }>,
  url: string,
  sessionId: string,
): Promise<{ page: Page; context: BrowserContext; probe: ProbeResult; final: FinalSnapshot }> {
  const context = await browser.newContext({ viewport: { width: 1280, height: 1000 } })
  await context.addCookies(cookies)
  await context.addInitScript({ content: probeInitScript(sessionId) })
  const page = await context.newPage()
  await page.bringToFront()
  await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 60_000 })
  await page.bringToFront()
  await page.evaluate(() => new Promise<void>((resolve) => {
    const probe = (window as unknown as { __restartProbe?: { t0: number } }).__restartProbe
    const elapsed = probe ? performance.now() - probe.t0 : 0
    setTimeout(resolve, Math.max(0, 10500 - elapsed))
  }))
  const probe = (await page.evaluate(() => (window as unknown as { __restartProbe: ProbeResult }).__restartProbe)) as ProbeResult
  const final = (await page.evaluate((sel: string) => {
    const input = document.querySelector('textarea[aria-label="Message input"]') as HTMLTextAreaElement | null
    const note = document.querySelector('[data-testid="restart-interrupted-notice"]')
    const tail = document.querySelector(sel) as HTMLElement | null
    return {
      href: location.href,
      placeholder: (input?.getAttribute('placeholder') ?? '').slice(0, 200),
      stop: !!document.querySelector('[data-testid="stop-btn"]'),
      noteText: note ? (note as HTMLElement).innerText.trim().slice(0, 220) : '',
      active: !!document.querySelector('[data-active-session-id]') && (document.querySelector('[data-active-session-id]') as HTMLElement).dataset.activeSessionId !== '__pending',
      assistantText: (tail?.innerText ?? '').trim().slice(0, 300),
    }
  }, '[data-message-id]:not(.flex-row-reverse):not([data-message-role="system"])')) as FinalSnapshot
  return { page, context, probe, final }
}

async function sessionEntry(context: BrowserContext, baseURL: string, sessionId: string): Promise<unknown> {
  try {
    const res = await context.request.get(`${baseURL}/api/v1/sessions`)
    if (!res.ok()) return { error: `HTTP ${res.status()}` }
    const body = (await res.json()) as unknown
    const list = Array.isArray(body) ? (body as Array<Record<string, unknown>>) : ((body as { sessions?: unknown }).sessions as Array<Record<string, unknown>> | undefined) ?? []
    const row = Array.isArray(list) ? list.find((s) => s.id === sessionId) : undefined
    return row ? { lifecycle_state: row.lifecycle_state, stop_note: row.stop_note ?? null, status: row.status ?? null } : { error: 'session not in list', keys: body && typeof body === 'object' ? Object.keys(body as object) : typeof body }
  } catch (err) {
    return { error: String(err) }
  }
}

test.describe.configure({ retries: 0 })

for (const n of [1, 2, 3, 4, 5]) {
  test(`restart-running-${n}: cut mid-answer, hard restart, first open in a fresh tab`, async () => {
    test.setTimeout(360_000)
    const provider = await startHeldStreamProvider({ promptIncludes: PROMPT_RUN, chunkText: CHUNK_TEXT, chunkIntervalMs: 150 })
    let gw: GatewayProcess | undefined
    let browser: Browser | undefined
    let ctxA: BrowserContext | undefined
    let ctxB: BrowserContext | undefined
    try {
      gw = await GatewayProcess.start({ apiBase: provider.url, model: E2E_FALLBACK.model })
      browser = await chromium.launch({ headless: true, args: LAUNCH_ARGS })
      ctxA = await browser.newContext({ viewport: { width: 1280, height: 1000 } })
      const pageA = await ctxA.newPage()
      const sessionId = await openFreshChat(pageA, gw.baseURL, gw.adminUsername, gw.adminPassword)
      await chatInput(pageA).fill(PROMPT_RUN)
      await chatInput(pageA).press('Enter')
      await expect(pageA.locator(STOP)).toBeVisible({ timeout: 30_000 })
      const running = pageA.locator('[data-message-id][data-status="running"]')
      await expect(running.first().locator('.prose-sm')).toContainText(/\S/, { timeout: 30_000 })
      await expect.poll(() => provider.evidence.chunksSent, { timeout: 15_000 }).toBeGreaterThan(1)
      expect(provider.evidence.streamRequests).toBe(1)
      expect(provider.evidence.streamsClosed, 'the answer stream is still open at the stop').toBe(0)
      expect(provider.evidence.released, 'the stand-in did not finish the answer').toBe(0)
      const cookies = await ctxA.cookies()
      const before = {
        chunksSent: provider.evidence.chunksSent,
        streamRequests: provider.evidence.streamRequests,
        streamsClosed: provider.evidence.streamsClosed,
        stopVisible: await pageA.locator(STOP).isVisible(),
      }
      await gw.kill9()
      await ctxA.close()
      ctxA = undefined
      await gw.restart({ relogin: false })
      const opened = await openProbedFreshTab(browser, cookies, `${gw.baseURL}/#/sessions/${sessionId}`, sessionId)
      ctxB = opened.context
      const saved = await sessionEntry(opened.context, gw.baseURL, sessionId)
      summarise(`run${n}`, opened.probe, opened.final, {
        sessionId,
        beforeKill: before,
        afterRestartProvider: provider.evidence,
        savedSession: saved,
      })
      expect(opened.final.href, 'fresh tab stayed on the chat page').toContain(sessionId)
      expect(opened.probe.samples.some(s => s.active), 'the chat session became active in the fresh tab').toBe(true)
    } finally {
      try { await ctxB?.close() } catch { /* best effort */ }
      try { await ctxA?.close() } catch { /* best effort */ }
      try { await browser?.close() } catch { /* best effort */ }
      try { await gw?.stop() } catch { /* best effort */ }
      try { await provider.close() } catch { /* best effort */ }
    }
  })
}

test('restart-idle: chat idle at the restart, first open in a fresh tab', async () => {
  test.setTimeout(360_000)
  const provider = await startScriptedReplyProvider(() => IDLE_ANSWER)
  let gw: GatewayProcess | undefined
  let browser: Browser | undefined
  let ctxA: BrowserContext | undefined
  let ctxB: BrowserContext | undefined
  try {
    gw = await GatewayProcess.start({ apiBase: provider.url, model: E2E_FALLBACK.model })
    browser = await chromium.launch({ headless: true, args: LAUNCH_ARGS })
    ctxA = await browser.newContext({ viewport: { width: 1280, height: 1000 } })
    const pageA = await ctxA.newPage()
    const sessionId = await openFreshChat(pageA, gw.baseURL, gw.adminUsername, gw.adminPassword)
    await chatInput(pageA).fill(PROMPT_IDLE)
    await chatInput(pageA).press('Enter')
    await expect(assistantMessages(pageA)).toHaveCount(1, { timeout: 30_000 })
    await expect(assistantMessages(pageA)).toContainText(IDLE_ANSWER, { timeout: 30_000 })
    await expect(pageA.locator(STOP)).toHaveCount(0)
    await expect(assistantMessages(pageA)).toHaveAttribute('data-status', 'complete', { timeout: 30_000 })
    expect(provider.state().calls, 'the completed turn reached the stand-in exactly once').toBe(1)
    const cookies = await ctxA.cookies()
    await gw.kill9()
    await ctxA.close()
    ctxA = undefined
    await gw.restart({ relogin: false })
    const opened = await openProbedFreshTab(browser, cookies, `${gw.baseURL}/#/sessions/${sessionId}`, sessionId)
    ctxB = opened.context
    const saved = await sessionEntry(opened.context, gw.baseURL, sessionId)
    summarise('idle', opened.probe, opened.final, {
      sessionId,
      providerCalls: provider.state().calls,
      savedSession: saved,
    })
    expect(opened.final.href, 'fresh tab stayed on the chat page').toContain(sessionId)
    expect(opened.probe.samples.some(s => s.active), 'the chat session became active in the fresh tab').toBe(true)
    expect(opened.final.assistantText, 'the completed answer is shown in the fresh tab').toContain(IDLE_ANSWER.slice(0, 20))
  } finally {
    try { await ctxB?.close() } catch { /* best effort */ }
    try { await ctxA?.close() } catch { /* best effort */ }
    try { await browser?.close() } catch { /* best effort */ }
    try { await gw?.stop() } catch { /* best effort */ }
    try { await provider.close() } catch { /* best effort */ }
  }
})

test('control: a really running answer shows Stop in a fresh tab', async () => {
  test.setTimeout(360_000)
  const provider = await startHeldStreamProvider({ promptIncludes: PROMPT_RUN, chunkText: CHUNK_TEXT, chunkIntervalMs: 150 })
  let gw: GatewayProcess | undefined
  let browser: Browser | undefined
  let ctxA: BrowserContext | undefined
  let ctxB: BrowserContext | undefined
  try {
    gw = await GatewayProcess.start({ apiBase: provider.url, model: E2E_FALLBACK.model })
    browser = await chromium.launch({ headless: true, args: LAUNCH_ARGS })
    ctxA = await browser.newContext({ viewport: { width: 1280, height: 1000 } })
    const pageA = await ctxA.newPage()
    const sessionId = await openFreshChat(pageA, gw.baseURL, gw.adminUsername, gw.adminPassword)
    await chatInput(pageA).fill(PROMPT_RUN)
    await chatInput(pageA).press('Enter')
    await expect(pageA.locator(STOP)).toBeVisible({ timeout: 30_000 })
    const running = pageA.locator('[data-message-id][data-status="running"]')
    await expect(running.first().locator('.prose-sm')).toContainText(/\S/, { timeout: 30_000 })
    await expect.poll(() => provider.evidence.chunksSent, { timeout: 15_000 }).toBeGreaterThan(1)
    expect(provider.evidence.streamsClosed, 'the answer stream is still open for the control').toBe(0)
    const cookies = await ctxA.cookies()
    const opened = await openProbedFreshTab(browser, cookies, `${gw.baseURL}/#/sessions/${sessionId}`, sessionId)
    ctxB = opened.context
    const result = summarise('control', opened.probe, opened.final, {
      sessionId,
      provider: provider.evidence,
    })
    expect(result.activeSeen, 'the control fresh tab opened the running chat').toBe(true)
    expect(result.stopWithin10, 'a really running answer shows the Stop button within 10 s').toBe(true)
  } finally {
    try { await ctxB?.close() } catch { /* best effort */ }
    try { await ctxA?.close() } catch { /* best effort */ }
    try { await browser?.close() } catch { /* best effort */ }
    try { await gw?.stop() } catch { /* best effort */ }
    try { await provider.close() } catch { /* best effort */ }
  }
})
