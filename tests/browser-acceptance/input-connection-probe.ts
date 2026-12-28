import { readFileSync } from 'node:fs';
import { expect, type Page } from '@playwright/test';
import { decodeBrowserInput } from '../../src/lib/browserInputCodec';
import { browserLiveVideo } from '../e2e/fixtures/selectors';

// #2334 §3a: accept captured bytes, using the same v2 reader as the codec tests.
export function readV2InputPacket(bytes: readonly number[]) {
  return decodeBrowserInput(Uint8Array.from(bytes));
}

export type InputState = { nonce: number; clicks: number; downs: number; ups: number; held: number; scroll: number; drags: number; errors: number; text: string };
export type RouteEvent = { route: string; kind: string; at: number; encoding: 'json' | 'binary-v1' | 'binary-v2' | 'invalid-input'; bytes: number; validV2Layout?: boolean };

export function isV2InputRoute(row: RouteEvent) {
  return row.encoding === 'binary-v2' && row.validV2Layout === true;
}

// #2334 §3a: run the same codec in the viewer. Only the validation result
// leaves the viewer; key/text bytes never enter the evidence or reach Node.
export async function instrumentV2Routes(page: Page, audioInactive = false) {
  const { default: ts } = await import('typescript');
  const codec = new URL('../../src/lib/browserInputCodec.ts', import.meta.url);
  const compiled = ts.transpileModule(readFileSync(codec, 'utf8'), {
    fileName: 'browserInputCodec.ts',
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    reportDiagnostics: true,
  });
  if (compiled.diagnostics?.length) throw Error('Could not transpile the shared v2 input codec');
  await page.addInitScript({ content: `(() => {
    const exports = {};
    ${compiled.outputText}
    Object.defineProperty(window, '__inputSmokeReadV2', { value: exports.decodeBrowserInput });
  })();` });
  await instrumentRoutes(page, audioInactive);
}
type WheelPacket = { route: string; ordered: boolean; bytes: number[] };
type Geometry = { left: number; top: number; width: number; height: number; canvasWidth: number; canvasHeight: number };
type Observation = { state: InputState; geometry: Geometry };
type RuntimeProbe = {
  sample(): Observation | null;
  sameMedia(): boolean;
  routes: RouteEvent[];
  wheelPackets: WheelPacket[];
  browserSocketSends(): number;
  closeInput(): void;
  closeSocket(): void;
  openedSockets(): number;
  peers(): Array<{ labels: string[]; transceivers: number; state: string }>;
  mediaStats(): Promise<Array<Record<string, unknown>>>;
  frameTiming(): Array<Record<string, number>>;
};
type ProbeWindow = Window & { __inputSmoke: RuntimeProbe; __inputSmokeReadV2?: typeof decodeBrowserInput };

export async function instrumentRoutes(page: Page, audioInactive = false) {
  await page.addInitScript(({ audioInactive }) => {
    const routes: RouteEvent[] = [], wheelPackets: WheelPacket[] = [];
    const peers: Array<{ pc: RTCPeerConnection; labels: string[] }> = [], sockets: WebSocket[] = [];
    function record(route: string, data: unknown, ordered?: boolean) {
      const kinds = ['mouse_move', 'mouse_down', 'mouse_up', 'wheel', 'key_down', 'key_up', 'text'];
      const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : null;
      const readV2 = (window as unknown as ProbeWindow).__inputSmokeReadV2;
      const recordInvalidInput = () => {
        if (readV2 && (route === 'input-reliable' || route === 'input-hover')) {
          routes.push({ route, kind: 'invalid', at: performance.now(), encoding: 'invalid-input', bytes: bytes?.length ?? 0 });
        }
      };
      // Input in the old text format must show up as evidence on every route.
      if (typeof data === 'string') {
        let frame: { type?: unknown; kind?: unknown } | null;
        try { frame = JSON.parse(data); } catch { return recordInvalidInput(); }
        if (frame?.type !== 'browser_input' || typeof frame.kind !== 'string' || !kinds.includes(frame.kind)) return recordInvalidInput();
        routes.push({ route, kind: frame.kind, at: performance.now(), encoding: 'json', bytes: new TextEncoder().encode(data).length });
        return;
      }
      if (!bytes || bytes.length < 9 || bytes.length > 65536 || bytes[0] !== 79 || bytes[1] !== 66 || bytes[2] !== 73) return recordInvalidInput();
      const kind = kinds[bytes[4] - 1];
      // #2334 §3a: keep v1 header-only evidence for older acceptance runs.
      const encoding = bytes[3] === 2 ? 'binary-v2' : bytes[3] === 1 ? 'binary-v1' : null;
      if (!kind || !encoding) return recordInvalidInput();
      const row: RouteEvent = { route, kind, at: performance.now(), encoding, bytes: bytes.length };
      if (encoding === 'binary-v2' && readV2) {
        try { row.validV2Layout = readV2(bytes).kind === kind; }
        catch { row.validV2Layout = false; }
      }
      routes.push(row);
      if (encoding !== 'binary-v2' || kind !== 'wheel' || ordered === undefined) return;
      // Keep only numeric wheel payloads. Do not retain text, keys or trailing bytes.
      const mask = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength).getUint32(5, true);
      if (mask & ~0x000f886f) return;
      let fields = 0;
      for (let bits = mask; bits; bits &= bits - 1) fields++;
      if (bytes.length === 9 + fields * 8) wheelPackets.push({ route, ordered, bytes: Array.from(bytes) });
    }
    let openedSockets = 0, browserSocketSends = 0;
    const NativePeer = window.RTCPeerConnection;
    window.RTCPeerConnection = class extends NativePeer {
      constructor(...args: ConstructorParameters<typeof NativePeer>) { super(...args); peers.push({ pc: this, labels: [] }); }
      addTransceiver(trackOrKind: MediaStreamTrack | string, init?: RTCRtpTransceiverInit) {
        // Explicit diagnostic only: native negotiation remains real and the
        // resulting currentDirection is independently checked by endurance.
        return super.addTransceiver(trackOrKind, audioInactive && trackOrKind === 'audio' ? { ...init, direction: 'inactive' } : init);
      }
      createDataChannel(label: string, options?: RTCDataChannelInit) {
        const channel = super.createDataChannel(label, options);
        peers.find(row => row.pc === this)!.labels.push(label);
        const send = channel.send.bind(channel);
        channel.send = ((data: Parameters<RTCDataChannel['send']>[0]) => { send(data); record(channel.label, data, channel.ordered); }) as typeof channel.send;
        return channel;
      }
    };
    const NativeSocket = window.WebSocket;
    window.WebSocket = class extends NativeSocket {
      constructor(...args: ConstructorParameters<typeof NativeSocket>) {
        super(...args);
        if (new URL(String(args[0]), location.href).pathname === '/api/v1/browser/ws') { sockets.push(this); this.addEventListener('open', () => { openedSockets++; }); }
      }
      send(data: Parameters<WebSocket['send']>[0]) {
        const browserSocket = sockets.includes(this);
        if (browserSocket) browserSocketSends++; // Independent of payload type or decoding.
        super.send(data);
        if (browserSocket) record('websocket', data);
      }
    };
    (window as unknown as ProbeWindow).__inputSmoke = {
      openedSockets: () => openedSockets, routes, wheelPackets, browserSocketSends: () => browserSocketSends,
      sample: () => null, sameMedia: () => false, frameTiming: () => [],
      closeInput() {
        const active = peers.filter(row => row.labels.includes('input-reliable') && row.pc.connectionState !== 'closed');
        if (active.length !== 1 || active[0].pc.getTransceivers().length !== 0) throw Error('Expected exactly one data-only input peer');
        active[0].pc.close();
      },
      closeSocket() {
        const active = sockets.filter(socket => socket.readyState === WebSocket.OPEN);
        if (active.length !== 1) throw Error('Expected exactly one live browser socket');
        active[0].close(4000, 'bounded input smoke');
      },
      async mediaStats() {
        const result: Array<Record<string, unknown>> = [];
        const fields = ['type', 'kind', 'timestamp', 'ssrc', 'totalSamplesReceived', 'concealedSamples', 'silentConcealedSamples', 'concealmentEvents', 'insertedSamplesForDeceleration', 'removedSamplesForAcceleration', 'totalSamplesDuration', 'framesReceived', 'framesDecoded', 'framesDropped', 'packetsReceived', 'packetsLost', 'bytesReceived', 'jitter', 'jitterBufferDelay', 'jitterBufferEmittedCount', 'jitterBufferTargetDelay', 'jitterBufferMinimumDelay', 'totalDecodeTime', 'totalProcessingDelay', 'freezeCount', 'totalFreezesDuration', 'pauseCount', 'totalPausesDuration', 'frameWidth', 'frameHeight', 'framesPerSecond', 'decoderImplementation', 'powerEfficientDecoder', 'estimatedPlayoutTimestamp', 'lastPacketReceivedTimestamp', 'currentRoundTripTime', 'availableIncomingBitrate', 'availableOutgoingBitrate'];
        for (const { pc } of peers) {
          if (pc.connectionState === 'closed' || pc.getTransceivers().length === 0) continue;
          for (const transceiver of pc.getTransceivers()) {
            const receiver = transceiver.receiver as RTCRtpReceiver & { jitterBufferTarget?: number | null; playoutDelayHint?: number };
            result.push({ type: 'receiver', peer: peers.findIndex(entry => entry.pc === pc), kind: receiver.track.kind,
              direction: transceiver.direction, currentDirection: transceiver.currentDirection,
              headerExtensions: receiver.getParameters().headerExtensions.map(({ uri, id }) => ({ uri, id })),
              ...(receiver.jitterBufferTarget !== undefined ? { jitterBufferTarget: receiver.jitterBufferTarget } : {}),
              ...(receiver.playoutDelayHint !== undefined ? { playoutDelayHint: receiver.playoutDelayHint } : {}) });
          }
          const stats = await pc.getStats();
          stats.forEach(row => {
            if ((row.type === 'inbound-rtp' && (row.kind === 'video' || row.kind === 'audio')) || (row.type === 'candidate-pair' && row.state === 'succeeded' && row.nominated)) {
              result.push({ peer: peers.findIndex(entry => entry.pc === pc), ...Object.fromEntries(fields.filter(key => row[key] !== undefined).map(key => [key, row[key]])) });
            }
          });
        }
        return result;
      },
      peers: () => peers.map(row => ({ labels: row.labels, transceivers: row.pc.getTransceivers().length, state: row.pc.connectionState })),
    };
  }, { audioInactive });
}

// Same authored-border/object-contain mapping as the existing browser input probe.
// This smoke carries full UTF-16 text, not a hash, in addition to exact counters.
export async function installPixels(page: Page) {
  await page.evaluate(() => {
    const video = document.querySelector<HTMLVideoElement>('[data-testid="browser-live-video"]');
    if (!video || !(video.srcObject instanceof MediaStream)) throw Error('Real receiver video required');
    const stream = video.srcObject, track = stream.getVideoTracks()[0];
    const locator = document.createElement('canvas'), grid = document.createElement('canvas');
    const ctx = locator.getContext('2d', { willReadFrequently: true })!, cells = grid.getContext('2d', { willReadFrequently: true })!;
    grid.width = 32; grid.height = 24; cells.imageSmoothingEnabled = false;
    const probe = (window as unknown as ProbeWindow).__inputSmoke;
    const frames: Array<Record<string, number>> = [];
    probe.frameTiming = () => frames.slice(-600);
    if (video.requestVideoFrameCallback) {
      const recordFrame: VideoFrameRequestCallback = (_now, metadata) => {
        const row: Record<string, number> = { at: performance.now() };
        const values = metadata as unknown as Record<string, number>;
        for (const key of ['rtpTimestamp', 'receiveTime', 'captureTime', 'processingDuration', 'presentationTime', 'expectedDisplayTime', 'presentedFrames', 'width', 'height']) {
          if (typeof values[key] === 'number') row[key] = values[key];
        }
        frames.push(row);
        if (frames.length > 700) frames.splice(0, 100);
        if (video.isConnected) video.requestVideoFrameCallback(recordFrame);
      };
      video.requestVideoFrameCallback(recordFrame);
    }
    probe.sameMedia = () => document.contains(video) && video.srcObject === stream && stream.getVideoTracks()[0] === track && track.readyState === 'live' && !video.paused && video.readyState >= 2;
    probe.sample = () => {
      if (!probe.sameMedia() || !video.videoWidth || !video.videoHeight) return null;
      locator.width = 384; locator.height = Math.round(384 * video.videoHeight / video.videoWidth);
      ctx.drawImage(video, 0, 0, locator.width, locator.height);
      const pixels = ctx.getImageData(0, 0, locator.width, locator.height).data;
      let left = locator.width, right = -1, top = locator.height, bottom = -1;
      for (let y = 0; y < locator.height; y++) {
        let start = -1;
        for (let x = 0; x <= locator.width; x++) {
          const p = (y * locator.width + x) * 4;
          const pink = x < locator.width && pixels[p] > 175 && pixels[p + 1] < 85 && pixels[p + 2] > 175;
          if (pink && start < 0) start = x;
          if (!pink && start >= 0) {
            if (x - start >= locator.width * .2) { left = Math.min(left, start); right = Math.max(right, x - 1); top = Math.min(top, y); bottom = Math.max(bottom, y); }
            start = -1;
          }
        }
      }
      if (right <= left || bottom <= top) return null;
      const geometry = { left, top, width: right - left + 1, height: bottom - top + 1, canvasWidth: locator.width, canvasHeight: locator.height };
      const sx = video.videoWidth / locator.width, sy = video.videoHeight / locator.height;
      cells.drawImage(video, (left + geometry.width * .1) * sx, (top + geometry.height * .06) * sy, geometry.width * .8 * sx, geometry.height * .5 * sy, 0, 0, 32, 24);
      const data = cells.getImageData(0, 0, 32, 24).data, bits: number[] = [];
      for (let i = 0; i < 768; i++) {
        const light = (data[i * 4] + data[i * 4 + 1] + data[i * 4 + 2]) / 3;
        if (light > 70 && light < 185) return null;
        bits.push(light >= 185 ? 1 : 0);
      }
      let offset = 0;
      const read = (size: number) => { let n = 0; for (let i = 0; i < size; i++) n += bits[offset++] * 2 ** i; return n; };
      const values = Array.from({ length: 8 }, () => read(32));
      const units = Array.from({ length: 32 }, () => read(16));
      const end = units.indexOf(0);
      return { geometry, state: { nonce: values[0], clicks: values[1], downs: values[2], ups: values[3], held: values[4], scroll: values[5], drags: values[6], errors: values[7], text: String.fromCharCode(...units.slice(0, end < 0 ? units.length : end)) } };
    };
  });
}

export async function stateIs(page: Page, state: InputState) {
  await expect.poll(() => page.evaluate(() => (window as unknown as ProbeWindow).__inputSmoke.sample()?.state), { timeout: 5000, intervals: [25, 50, 100] }).toEqual(state);
}

export async function point(page: Page, x: number, y: number) {
  const observation = await page.evaluate(() => (window as unknown as ProbeWindow).__inputSmoke.sample());
  if (!observation) throw Error('Current fixture pixels unavailable for pointer mapping');
  return browserLiveVideo(page).evaluate((video, args) => {
    const v = video as HTMLVideoElement, box = v.getBoundingClientRect(), g = args.geometry;
    const scale = Math.min(box.width / v.videoWidth, box.height / v.videoHeight);
    return {
      x: box.left + (box.width - v.videoWidth * scale) / 2 + (g.left + g.width * args.x) / g.canvasWidth * v.videoWidth * scale,
      y: box.top + (box.height - v.videoHeight * scale) / 2 + (g.top + g.height * args.y) / g.canvasHeight * v.videoHeight * scale,
    };
  }, { geometry: observation.geometry, x, y });
}

export async function routeEvidence(page: Page) {
  return page.evaluate(() => {
    const p = (window as unknown as ProbeWindow).__inputSmoke;
    return { routes: p.routes, wheelPackets: p.wheelPackets, browserSocketSends: p.browserSocketSends(), peers: p.peers(), sameMedia: p.sameMedia(), openedSockets: p.openedSockets() };
  });
}
// #2334: count every raw browser-socket send between caller-supplied input marks.
// This neither identifies nor excludes frames by payload.
export function inputSocketWindows(page: Page) {
  const read = () => page.evaluate(() => ({
    documentStart: performance.timeOrigin,
    sends: (window as unknown as ProbeWindow).__inputSmoke.browserSocketSends(),
  }));
  let begin: { label: string; documentStart: number; sends: number } | undefined;
  let completed = 0;
  const unexpected: Array<{ window: string; sends: number }> = [];
  return {
    async start(label: string) {
      if (begin) throw Error(`Unclosed browser input window: ${begin.label}`);
      begin = { label, ...await read() };
    },
    async end() {
      if (!begin) throw Error('Cannot end an unopened browser input window');
      const after = await read();
      if (after.documentStart !== begin.documentStart || after.sends < begin.sends) {
        throw Error(`Browser socket count reset during input window: ${begin.label}`);
      }
      if (after.sends !== begin.sends) unexpected.push({ window: begin.label, sends: after.sends - begin.sends });
      begin = undefined;
      completed++;
    },
    unexpectedSends() {
      if (begin) throw Error(`Unclosed browser input window: ${begin.label}`);
      if (!completed) throw Error('No completed browser input window');
      return [...unexpected];
    },
  };
}

export async function disconnect(page: Page, mode: string) {
  await page.evaluate(dedicated => { const p = (window as unknown as ProbeWindow).__inputSmoke; if (dedicated) p.closeInput(); else p.closeSocket(); }, mode === 'dedicated');
}
