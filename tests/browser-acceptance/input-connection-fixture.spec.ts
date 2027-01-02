import fs from 'node:fs';
import { fileURLToPath } from 'node:url';
import { expect, test as base, type Page } from '@playwright/test';
import { inputSocketWindows, installPixels, instrumentRoutes, readV2InputPacket, routeEvidence, stateIs, type InputState } from './input-connection-probe';

// Local Playwright harness tests: native page events and canvas→video decode are real;
// no gateway, encoder or remote transport claim is made by this suite.
const html = fs.readFileSync(fileURLToPath(new URL('./input-connection-fixture.html', import.meta.url)), 'utf8');
const initial: InputState = { nonce: 12345, clicks: 0, downs: 0, ups: 0, held: 0, scroll: 0, drags: 0, errors: 0, text: '' };
const test = base.extend<{ browserSocketMessages: Array<string | Buffer> }>({
  // Install at the network boundary before the fixture navigates and its probe runs.
  browserSocketMessages: [async ({ page }, use) => {
    const received: Array<string | Buffer> = [];
    await page.routeWebSocket('ws://fixture.test/api/v1/browser/ws', socket => {
      socket.onMessage(message => { received.push(message); socket.send('received'); });
    });
    await use(received);
  }, { auto: true }],
});
test.beforeEach(async ({ page }) => {
  await instrumentRoutes(page);
  await page.route('http://fixture.test/**', route => route.fulfill({ contentType: 'text/html', body: html }));
  await page.goto('http://fixture.test/?nonce=12345');
  await page.evaluate(async () => {
    const canvas = document.querySelector('canvas')!;
    const video = document.createElement('video');
    video.dataset.testid = 'browser-live-video'; video.muted = true;
    video.style.cssText = 'position:fixed;top:0;left:0;width:320px;height:320px;pointer-events:none';
    const stream = canvas.captureStream(0);
    video.srcObject = stream; document.body.append(video);
    const track = stream.getVideoTracks()[0] as CanvasCaptureMediaStreamTrack;
    setInterval(() => { canvas.getContext('2d')!.drawImage(canvas, 0, 0); track.requestFrame(); }, 33); // Local source pump; target state is unchanged.
    const playing = video.play();
    window.dispatchEvent(new Event('resize')); // Produce a frame after captureStream subscribes.
    await playing;
  });
  await installPixels(page); await stateIs(page, initial);
});
test('fixture preserves full Unicode text, click, native scrolling and held-key state', async ({ page }) => {
  await page.getByRole('button', { name: 'Count click' }).click();
  await page.getByRole('textbox').fill('Zażółć 世界');
  const expected = { ...initial, clicks: 1, downs: 1, ups: 1, text: 'Zażółć 世界' };
  await stateIs(page, expected);
  await page.locator('#scroll').hover(); await page.mouse.wheel(0, 300);
  await stateIs(page, { ...expected, scroll: 300 });
  await page.keyboard.down('ArrowLeft'); await stateIs(page, { ...expected, scroll: 300, held: 2 });
  await page.keyboard.up('ArrowLeft'); await stateIs(page, { ...expected, scroll: 300 });
});
test('sees v2 binary input on the native ordered channel', async ({ page }) => {
  // #2334 §3a: use Team C's hand-authored M3 bytes, not the product encoder.
  const golden = JSON.parse(fs.readFileSync(new URL('../../contracts/testdata/browser-input-v2-packets.json', import.meta.url), 'utf8'));
  const packet = golden.packets.find((p: { name: string }) => p.name === 'mouse_down');
  expect(packet.length).toBe(79);
  const bytes = Array.from(Buffer.from(packet.hex, 'hex'));
  // #2334 §3a: wheel kind 4; mask 0x000b806f, then coordinates, dimensions,
  // deltas, connection/round/sequence and gesture barrier as little-endian doubles.
  const wheel = new Uint8Array(89);
  wheel.set([79, 66, 73, 2, 4, 0x6f, 0x80, 0x0b, 0]);
  const payload = new DataView(wheel.buffer);
  [412, 96, 1280, 720, 0, 900, 1, 4, 19, 3].forEach((value, i) => payload.setFloat64(9 + 8 * i, value, true));
  const sent = [bytes, Array.from(wheel)];
  const received = await page.evaluate(async data => {
    const sender = new RTCPeerConnection(), receiver = new RTCPeerConnection();
    const channel = sender.createDataChannel('input-reliable', { ordered: true });
    const opened = new Promise<void>(resolve => channel.addEventListener('open', () => resolve(), { once: true }));
    const messages = new Promise<number[][]>(resolve => receiver.addEventListener('datachannel', ({ channel: incoming }) => {
      incoming.binaryType = 'arraybuffer';
      const received: number[][] = [];
      incoming.addEventListener('message', event => {
        received.push(Array.from(new Uint8Array(event.data)));
        if (received.length === data.length) resolve(received);
      });
    }, { once: true }));
    const gather = async (peer: RTCPeerConnection, description: RTCSessionDescriptionInit) => {
      await peer.setLocalDescription(description);
      if (peer.iceGatheringState !== 'complete') await new Promise<void>(resolve => {
        const check = () => {
          if (peer.iceGatheringState !== 'complete') return;
          peer.removeEventListener('icegatheringstatechange', check);
          resolve();
        };
        peer.addEventListener('icegatheringstatechange', check);
      });
      return peer.localDescription!;
    };
    try {
      await receiver.setRemoteDescription(await gather(sender, await sender.createOffer()));
      await sender.setRemoteDescription(await gather(receiver, await receiver.createAnswer()));
      await opened;
      for (const packet of data) channel.send(Uint8Array.from(packet));
      return await messages;
    } finally { sender.close(); receiver.close(); }
  }, sent);
  expect(received, 'the native receiver got the exact v2 packets in order').toEqual(sent);
  const evidence = await routeEvidence(page);
  expect(evidence.routes.map(({ route, kind, encoding, bytes }) => ({ route, kind, encoding, bytes })), 'no input seen by the probe on the ordered v2 channel')
    .toEqual([
      { route: 'input-reliable', kind: 'mouse_down', encoding: 'binary-v2', bytes: 79 },
      { route: 'input-reliable', kind: 'wheel', encoding: 'binary-v2', bytes: 89 },
    ]);
  expect(evidence, 'no ordered v2 wheel bytes seen by the probe').toMatchObject({
    wheelPackets: [{ route: 'input-reliable', ordered: true, bytes: sent[1] }], browserSocketSends: 0,
  });
  expect(readV2InputPacket(evidence.wheelPackets[0].bytes)).toMatchObject({ kind: 'wheel', delta_x: 0, delta_y: 900 });
});

const legacyWheel = JSON.stringify({ type: 'browser_input', kind: 'wheel', delta_x: 0, delta_y: 900 });
async function sendBrowserFrames(page: Page, frames: string[]) {
  return page.evaluate(async frames => {
    const socket = new WebSocket('ws://fixture.test/api/v1/browser/ws');
    try {
      await new Promise<void>((resolve, reject) => {
        socket.addEventListener('open', () => resolve(), { once: true });
        socket.addEventListener('error', () => reject(new Error('fixture WebSocket could not open')), { once: true });
      });
      const replies: string[] = [];
      for (const frame of frames) {
        const receipt = new Promise<string>(resolve => socket.addEventListener('message', event => resolve(event.data), { once: true }));
        socket.send(frame);
        replies.push(await receipt);
      }
      return replies;
    } finally { socket.close(); }
  }, frames);
}

test('counts browser WebSocket sends and shows input in the old text format', async ({ page, browserSocketMessages }) => {
  const socketInput = inputSocketWindows(page);
  await socketInput.start('synthetic wheel');
  expect(await sendBrowserFrames(page, [legacyWheel])).toEqual(['received']);
  await socketInput.end();
  expect(browserSocketMessages, 'the socket really sent the legacy string').toEqual([legacyWheel]);
  const evidence = await routeEvidence(page);
  expect(evidence.routes, 'input in the old text format shows up as evidence').toEqual([
    { route: 'websocket', kind: 'wheel', encoding: 'json', bytes: legacyWheel.length, at: expect.any(Number) },
  ]);
  expect(evidence, 'the raw send remains visible to the no-WebSocket oracle').toMatchObject({ browserSocketSends: 1 });
  expect(socketInput.unexpectedSends(), 'the in-window send is not mistaken for signalling').toEqual([{ window: 'synthetic wheel', sends: 1 }]);
});

test('ignores browser controls outside the input-only WebSocket window', async ({ page, browserSocketMessages }) => {
  // #2334: URL navigation, tab actions and viewport configuration are not gestures.
  const before = [
    JSON.stringify({ type: 'browser_input', kind: 'navigate', url: 'http://fixture.test/' }),
    JSON.stringify({ type: 'browser_tab_action', action: 'open' }),
  ];
  const after = [JSON.stringify({ type: 'browser_viewport', width: 1440, height: 1000, device_scale_factor: 1 })];
  expect(await sendBrowserFrames(page, before)).toEqual(['received', 'received']);
  const socketInput = inputSocketWindows(page);
  await socketInput.start('fixture click');
  await page.getByRole('button', { name: 'Count click' }).click();
  await stateIs(page, { ...initial, clicks: 1, downs: 1, ups: 1 });
  await socketInput.end();
  expect(await sendBrowserFrames(page, after)).toEqual(['received']);
  const evidence = await routeEvidence(page);
  expect([...evidence.routes.filter(row => row.route === 'websocket'), ...socketInput.unexpectedSends()], 'no browser WebSocket sends in input windows').toEqual([]);
  expect(browserSocketMessages, 'all three out-of-window control frames reached the socket peer').toEqual([...before, ...after]);
  expect(evidence.browserSocketSends, 'the raw probe did count those control frames').toBe(3);
});

for (const fault of ['text', 'extra click', 'scroll'] as const) {
  test(`pixel oracle rejects ${fault} mismatch`, async ({ page }) => {
    if (fault === 'text') await page.getByRole('textbox').fill('wrong');
    if (fault === 'extra click') await page.getByRole('button', { name: 'Count click' }).click();
    if (fault === 'scroll') { await page.locator('#scroll').hover(); await page.mouse.wheel(0, 1); }
    const changed = fault === 'text' ? { ...initial, text: 'wrong' }
      : fault === 'extra click' ? { ...initial, clicks: 1, downs: 1, ups: 1 } : { ...initial, scroll: 1 };
    await stateIs(page, changed); // Wait for the changed video frame before testing rejection.
    await expect(stateIs(page, initial)).rejects.toThrow();
  });
}
