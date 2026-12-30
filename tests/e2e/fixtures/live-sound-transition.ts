import { existsSync, globSync } from 'node:fs';
import { expect, type Locator } from '@playwright/test';
import { sampleMachineLoad, soundDiagnostics } from './live-sound-stats';

// Test observations, not gateway wire types.
type PcmWindow = { start: number; samples: Float32Array; empty: number };
type ReceiverRow = { epochMs: number; at: number; track: string | null; state: string | null;
  reportId?: string; counters?: Record<string, number>; error?: string };
type Observation = { sampleRate: number; clickAt: number; pictureAt: number; clickEpochMs: number;
  pictureEpochMs: number; sourceAt?: number; sourceEpochMs?: number; windows: PcmWindow[]; stats: ReceiverRow[] };
type Observer = { ready(): boolean; controlStart(): void; silentAfterSwitch(): boolean;
  sourceOnset(): number | undefined; complete(seconds: number): boolean; finish(): Observation };
type AudioProbeElement = HTMLVideoElement & { liveSoundObserver?: Observer };
const observationSeconds = 3;
// The tab identity/skew rule is independent of the new-sound recovery limits.
// No extra packet is added to the allowed skew.
export const TAB_AUDIO_PICTURE_SKEW_MS = 70;
const NEW_SOUND_AFTER_PICTURE_LIMIT_MS = 500;
const NEW_SOUND_AFTER_COMMAND_LIMIT_MS = 1_500;
export const pcmWorkletName = 'live-sound-pcm-worklet.js';

const minReturnPitch = 0.99;
const maxReturnPitch = 1.12;
export type SoundCardlessPitch = { releaseNote: string };

export function hasSoundCard() {
  return process.platform !== 'linux' || globSync('/dev/snd/controlC*').some(path => existsSync(path));
}

export function logReturnPitch(label: string, { releaseNote }: SoundCardlessPitch, frequencies: (number | null)[]) {
  const sorted = frequencies.filter(hz => hz !== null).sort((a, b) => a - b);
  const median = sorted.length ? (sorted[Math.floor((sorted.length - 1) / 2)] + sorted[Math.floor(sorted.length / 2)]) / 2 : null;
  console.log(`AUDIO_PITCH ${label}: known limit on machines without a sound card; ${releaseNote}; measured median pitch: ${median === null ? 'not measurable' : `${median.toFixed(2)} Hz`}`);
}

// Resolve how much of the signal a single sine at the measured pitch explains.
// Fit both phases; a second tone or broadband noise remains in the residual.
function fitTone(samples: Float32Array, sampleRate: number, hz: number) {
  let cc = 0, ss = 0, cs = 0, yc = 0, ys = 0, energy = 0;
  for (let i = 0; i < samples.length; ++i) {
    const angle = 2 * Math.PI * hz * i / sampleRate;
    const c = Math.cos(angle), s = Math.sin(angle), y = samples[i];
    cc += c * c; ss += s * s; cs += c * s;
    yc += y * c; ys += y * s; energy += y * y;
  }
  const determinant = cc * ss - cs * cs;
  const c = (yc * ss - ys * cs) / determinant;
  const s = (ys * cc - yc * cs) / determinant;
  return {
    peak: Math.hypot(c, s),
    residualRms: Math.sqrt(Math.max(0, energy - c * yc - s * ys) / samples.length),
  };
}

export function measureToneWindow(samples: Float32Array, sampleRate: number, oldHz: number, newHz: number, allowShiftedPitch = false) {
  const power = [0, 0].map(() => ({ re: 0, im: 0 }));
  const crossings: number[] = [];
  let energy = 0, weightSum = 0;
  for (let i = 0; i < samples.length; ++i) {
    const value = samples[i];
    const weight = (1 - Math.cos(2 * Math.PI * i / (samples.length - 1))) / 2;
    weightSum += weight;
    energy += value * value;
    for (const [j, hz] of [oldHz, newHz].entries()) {
      const angle = 2 * Math.PI * hz * i / sampleRate;
      power[j].re += weight * value * Math.cos(angle);
      power[j].im += weight * value * Math.sin(angle);
    }
    if (i > 0 && value > 0 && samples[i - 1] <= 0) {
      crossings.push(i - 1 - samples[i - 1] / (value - samples[i - 1]));
    }
  }
  const [old, nominal] = power.map(({ re, im }) => 2 * Math.hypot(re, im) / weightSum);
  const rms = Math.sqrt(energy / samples.length);
  const frequency = crossings.length >= 3
    ? (crossings.length - 1) * sampleRate / (crossings.at(-1)! - crossings[0]) : null;
  const shifted = allowShiftedPitch && frequency !== null && frequency >= minReturnPitch * newHz && frequency <= maxReturnPitch * newHz
    ? fitTone(samples, sampleRate, frequency) : null;
  const next = shifted?.peak ?? nominal;
  const separationDb = 20 * Math.log10(Math.max(next, 1e-10) / Math.max(old, 1e-10));
  // Match the existing steady-state test's one-bin frequency accuracy,
  // broadband level floor, and 20 dB isolation; sample duration is independent.
  const oneBinHz = sampleRate / 16_384;
  let signal = 'noise';
  if (rms < 0.01) signal = 'silence';
  else if (old >= 0.02 && next >= 0.02 && Math.abs(separationDb) < 20) signal = 'mixed';
  else if (shifted && next >= 0.02 && separationDb >= 20 && shifted.residualRms <= next / (10 * Math.SQRT2)) signal = 'new';
  else if (!allowShiftedPitch && frequency !== null && next >= 0.02 && separationDb >= 20 && Math.abs(frequency - newHz) < 25) {
    signal = Math.abs(frequency - newHz) <= oneBinHz ? 'new' : 'new-stretched';
  } else if (frequency !== null && old >= 0.02 && separationDb <= -20 && Math.abs(frequency - oldHz) < 25) {
    signal = Math.abs(frequency - oldHz) <= oneBinHz ? 'old' : 'old-stretched';
  }
  return { signal, frequency, rms, old, next, separationDb };
}

export async function armSoundTransition(video: Locator, tab: Locator, workletPath: string, oldHz: number, newHz: number, mode: 'switch' | 'control' | 'open' | 'quiet' = 'switch') {
  const control = mode === 'control';
  const open = mode === 'open';
  const quiet = mode === 'quiet';
  const attribute = open ? 'aria-label' : 'data-testid';
  const key = await tab.getAttribute(attribute);
  if (!key) throw new Error(`test fixture: tab command has no ${attribute}`);
  // Use the fixture already served to the captured tab by the real preview
  // server. Chrome's worklet fetch is not a normal page route interception.
  const stopLoad = soundDiagnostics ? sampleMachineLoad() : () => [];
  await video.evaluate(async (element, { attribute, key, oldHz, newHz, workletPath, wantStats, control, open }) => {
    const video = element as AudioProbeElement;
    const button = Array.from(document.querySelectorAll('button')).find(el => el.getAttribute(attribute) === key);
    if (!button) throw new Error('test fixture: tab command disappeared before observer was armed');
    const context = new AudioContext();
    // The app page and the previewed tab share one server under two host
    // names (localhost vs 127.0.0.1); loading the module from the full
    // address is a cross-origin script and the page's `script-src 'self'`
    // refuses it. Load the same path from the page's own origin.
    const moduleAddress = new URL(workletPath);
    await context.audioWorklet.addModule(
      new URL(moduleAddress.pathname + moduleAddress.search, location.origin).href,
    );
    const node = new AudioWorkletNode(context, 'live-sound-pcm-observer');
    node.connect(context.destination);
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const pixel = canvas.getContext('2d', { willReadFrequently: true });
    if (!pixel) throw new Error('test fixture: cannot inspect the presented frames');
    const samplePicture = () => {
      pixel.drawImage(video, video.videoWidth * 0.2, video.videoHeight * 0.75, 1, 1, 0, 0, 1, 1);
      const [r, g, b] = pixel.getImageData(0, 0, 1, 1).data;
      if (b > r + 80 && b > g + 80) return 880;
      if (g > r + 80 && g > b + 80 || [r, g, b].every(c => Math.abs(c - 34) < 14)) return 440;
      return null;
    };
    const windows: PcmWindow[] = [];
    const stats: ReceiverRow[] = [];
    const keys = ['packetsReceived', 'packetsLost', 'concealedSamples', 'silentConcealedSamples',
      'insertedSamplesForDeceleration', 'removedSamplesForAcceleration', 'jitterBufferDelay',
      'jitterBufferEmittedCount', 'totalSamplesReceived'];
    const peers = (window as Window & { liveAudioPeers?: RTCPeerConnection[] }).liveAudioPeers;
    let clickAt: number | undefined, pictureAt: number | undefined;
    let clickEpochMs = 0, pictureEpochMs = 0;
    let statsPending = false;
    const statsTimer = wantStats ? window.setInterval(async () => {
      if (statsPending) return;
      statsPending = true;
      const track = (video.srcObject as MediaStream | null)?.getAudioTracks()[0];
      const receiver = track && peers?.flatMap(pc => pc.getReceivers()).find(r => r.track === track);
      const base = { epochMs: Date.now(), at: context.currentTime, track: track?.id ?? null, state: track?.readyState ?? null };
      try {
        const report = await receiver?.getStats();
        const row = report && [...report.values()].find(r => r.type === 'inbound-rtp' && r.kind === 'audio');
        stats.push(row ? { ...base, reportId: row.id, counters: Object.fromEntries(keys.flatMap(k =>
          Number.isFinite(row[k]) ? [[k, row[k]]] : [])) } : base);
      } catch (error) { stats.push({ ...base, error: String(error) }); }
      finally { statsPending = false; }
    }, 100) : undefined;
    let frameId = 0, input: MediaStreamAudioSourceNode | undefined, previous: MediaStreamTrack | undefined;
    const updateTrack = () => {
      const track = (video.srcObject as MediaStream | null)?.getAudioTracks()[0];
      if (track === previous) return;
      previous = track;
      input?.disconnect();
      input = track ? context.createMediaStreamSource(new MediaStream([track])) : undefined;
      input?.connect(node);
    };
    const trackTimer = window.setInterval(updateTrack, 8);
    updateTrack();
    let sourceAt: number | undefined, sourceEpochMs: number | undefined;
    const readSourceMarker = () => {
      let low = 0;
      for (let i = 0; i < 32; ++i) {
        const bit = (j: number) => {
          const x = 0.72 + (j % 8 + 0.5) * 0.03;
          const y = 0.72 + (Math.floor(j / 8) + 0.5) * 0.03;
          pixel.drawImage(video, video.videoWidth * x, video.videoHeight * y, 1, 1, 0, 0, 1, 1);
          const [r, g, b] = pixel.getImageData(0, 0, 1, 1).data;
          return Math.min(r, g, b) > 210 ? 1 : Math.max(r, g, b) < 45 ? 0 : -1;
        };
        const value = bit(i);
        if (value < 0 || bit(i + 32) !== 1 - value) return;
        low += value * 2 ** i;
      }
      const now = performance.timeOrigin + performance.now();
      const elapsedMs = (Math.floor(now) - low) >>> 0;
      // Reject timestamps older than the blue picture (or corrupted bits).
      if (Math.floor(now) - elapsedMs < pictureEpochMs) return;
      sourceEpochMs = Math.floor(now) - elapsedMs;
      sourceAt = context.currentTime - (now - sourceEpochMs) / 1_000;
    };
    const present = () => {
      if (clickAt !== undefined && (pictureAt === undefined || (open && sourceAt === undefined)) && samplePicture() === newHz) {
        if (pictureAt === undefined) {
          pictureAt = context.currentTime;
          pictureEpochMs = Math.floor(performance.timeOrigin + performance.now());
        }
        if (open) readSourceMarker();
      }
      frameId = video.requestVideoFrameCallback(present);
    };
    frameId = video.requestVideoFrameCallback(present);
    const recordClick = () => { clickAt = context.currentTime; clickEpochMs = Date.now(); };
    if (!control) button.addEventListener('click', recordClick, { capture: true, once: true });
    node.port.onmessage = ({ data }: MessageEvent<PcmWindow>) => { windows.push(data); };
    await context.resume();
    video.liveSoundObserver = {
      ready: () => windows.slice(-3).length === 3 && windows.slice(-3).every(w => !w.empty) && samplePicture() === oldHz
        && (!wantStats || (stats.length > 0 && context.currentTime - stats[0].at >= 1.05)),
      controlStart: () => { recordClick(); pictureAt = clickAt; pictureEpochMs = clickEpochMs; },
      sourceOnset: () => sourceEpochMs,
      complete: seconds => pictureAt !== undefined && (!open || sourceAt !== undefined)
        && (windows.at(-1)?.start ?? 0) / context.sampleRate >= Math.max(clickAt ?? 0, pictureAt, sourceAt ?? 0) + seconds,
      silentAfterSwitch: () => {
        if (pictureAt === undefined) return false;
        const at = pictureAt;
        const before = windows.filter(w => w.start / context.sampleRate >= at + 1);
        return before.length > 100 && before.every(w => w.samples.every(sample => Math.abs(sample) < 0.01));
      },
      finish: () => {
        if (clickAt === undefined || pictureAt === undefined) throw new Error('test fixture: click or new picture was not recorded');
        window.clearInterval(trackTimer);
        window.clearInterval(statsTimer);
        button.removeEventListener('click', recordClick, true);
        video.cancelVideoFrameCallback(frameId);
        node.disconnect(); input?.disconnect();
        void context.close();
        return { clickAt, pictureAt, clickEpochMs, pictureEpochMs, sourceAt, sourceEpochMs, sampleRate: context.sampleRate, windows, stats };
      },
    };
  }, { attribute, key, oldHz, newHz, workletPath, wantStats: soundDiagnostics, control, open });
  await expect.poll(() => video.evaluate(el => (el as AudioProbeElement).liveSoundObserver?.ready()), {
    message: 'observer has real PCM and the outgoing tab picture', timeout: 10_000,
  }).toBe(true);
  if (control) await video.evaluate(el => (el as AudioProbeElement).liveSoundObserver?.controlStart());
  return async (label: string) => {
    if (open) await expect.poll(() => video.evaluate(el => (el as AudioProbeElement).liveSoundObserver?.sourceOnset()), {
      message: `${label}: captured B's source PCM onset marker independently of received sound`, timeout: 10_000,
    }).toBeGreaterThan(0);
    const waitFor = async (seconds: number) => expect.poll(
      () => video.evaluate((el, s) => (el as AudioProbeElement).liveSoundObserver?.complete(s), seconds),
      { message: `${label}: received ${seconds} seconds of PCM after both the picture and source onset`, timeout: (seconds + 7) * 1_000 },
    ).toBe(true);
    let seconds = control ? 10 : quiet || soundDiagnostics ? 5 : observationSeconds;
    await waitFor(seconds);
    const extendedSilence = soundDiagnostics && !control && !quiet && await video.evaluate(el => (el as AudioProbeElement).liveSoundObserver?.silentAfterSwitch());
    if (extendedSilence) { seconds = 15; await waitFor(seconds); }
    const data = await video.evaluate(el => {
      const trace = (el as AudioProbeElement).liveSoundObserver?.finish();
      if (!trace) throw new Error('test fixture: no receiver trace');
      // Playwright's wire serialization is explicit for PCM.
      return { ...trace, windows: trace.windows.map(w => ({ ...w, samples: Array.from(w.samples) })) };
    });
    const ms = (seconds: number) => 1_000 * seconds;
    const endAt = Math.max(data.clickAt, data.pictureAt, data.sourceAt ?? 0) + seconds;
    const windows = data.windows.filter(w => (w.start + w.samples.length) / data.sampleRate >= data.clickAt - (soundDiagnostics ? 1 : 0.06)
        && w.start / data.sampleRate < endAt).map(w => ({
      frame: w.start, startMs: ms(w.start / data.sampleRate - data.pictureAt),
      endMs: ms((w.start + w.samples.length) / data.sampleRate - data.pictureAt),
      length: w.samples.length, empty: w.empty,
      ...measureToneWindow(Float32Array.from(w.samples), data.sampleRate, oldHz, newHz),
    }));
    console.log(`AUDIO_COURSE ${JSON.stringify({ label, oldHz, newHz, clickMs: ms(data.clickAt - data.pictureAt),
      sourceMs: data.sourceAt === undefined ? undefined : ms(data.sourceAt - data.pictureAt),
      sourceEpochMs: data.sourceEpochMs, windows })}`);
    if (soundDiagnostics) {
      const load = stopLoad();
      const stats = data.stats.filter(row => row.at >= data.clickAt - 1 && row.at <= data.pictureAt + seconds);
      console.log(`AUDIO_DIAGNOSTICS ${JSON.stringify({ label, control, seconds, extendedSilence,
        clickEpochMs: data.clickEpochMs, pictureEpochMs: data.pictureEpochMs, stats, load })}`);
      expect(stats.some(row => row.counters !== undefined), `${label}: stats captured for the displayed audio track`).toBe(true);
    }
    expect(windows[0]?.startMs, `${label}: observer captured the switch before the new picture`).toBeLessThanOrEqual(0);
    expect(windows.at(-1)?.endMs, `${label}: complete observation`).toBeGreaterThanOrEqual(ms(endAt - data.pictureAt));
    for (let i = 1; i < windows.length; ++i) {
      expect(windows[i].frame, `${label}: PCM windows must be consecutive`).toBe(windows[i - 1].frame + windows[i - 1].length);
    }
    return { data, windows, oldHz, newHz };
  };
}

type SoundCourse = Awaited<ReturnType<Awaited<ReturnType<typeof armSoundTransition>>>>;
const quietRmsLimit = 0.010;

// Equal close-frequency tones can look like one tone over 20 ms, but the
// envelope rises and falls as they beat. A 10% envelope depth corresponds
// to the same 20 dB limit on a second tone's amplitude.
function expectNoToneBeating(levels: number[], label: string) {
  if (levels.length < 2) return;
  const peak = Math.max(...levels), trough = Math.min(...levels);
  expect.soft((peak - trough) / (peak + trough), `${label}: clean tone levels must not beat`)
    .toBeLessThanOrEqual(0.10);
}

export type SoundCardlessCheckpoint = SoundCardlessPitch & { width: number; sampleRate: number };

// Follow the actual silence, not the observer's window boundaries. A wanted
// tone crossing zero does not stay below the quiet floor for a whole cycle.
function checkpointToneStretches(pcm: Float32Array, minQuiet: number, minTone: number) {
  const stretches: { start: number; end: number }[] = [];
  const quietRuns: typeof stretches = [];
  let start = 0, cursor = 0;
  while (cursor < pcm.length) {
    if (!(Math.abs(pcm[cursor]) < quietRmsLimit)) { ++cursor; continue; }
    const quietAt = cursor;
    while (cursor < pcm.length && Math.abs(pcm[cursor]) < quietRmsLimit) ++cursor;
    if (cursor - quietAt < minQuiet) continue;
    quietRuns.push({ start: quietAt, end: cursor });
    if (quietAt - start >= minTone) stretches.push({ start, end: quietAt });
    start = cursor;
  }
  if (pcm.length - start >= minTone) stretches.push({ start, end: pcm.length });
  return { stretches, quietRuns };
}

export function expectSoundCardlessCheckpoint(samples: Float32Array[], wanted: number, unwanted: number, pitch: SoundCardlessCheckpoint) {
  const { width, sampleRate } = pitch;
  const toMs = (frames: number) => frames * 1_000 / sampleRate;
  const measured = samples.map(pcm => {
    const { stretches: spans, quietRuns } = checkpointToneStretches(pcm, Math.ceil(sampleRate / wanted), width);
    // The complement counts short unmeasurable pieces as gap time, including
    // when they join two quiet runs or sit at the ends of the snapshot. Keep
    // the actual quiet-run count too, so that joining cannot hide three gaps.
    const describeGap = ({ start, end }: { start: number; end: number }) => {
      const ms = toMs(end - start);
      // No sample beyond the boundary is attributed to this snapshot. The
      // visible length of a quiet run touching an edge is only a lower bound.
      if (start === 0 || end === pcm.length) {
        return { ms, atLeast: true, cut: start === 0 ? (end === pcm.length ? 'both' : 'start') : 'end' };
      }
      return { ms };
    };
    const gaps = [...spans.map(({ start }, i) => ({ start: spans[i - 1]?.end ?? 0, end: start })),
      { start: spans.at(-1)?.end ?? 0, end: pcm.length }]
      .filter(({ start, end }) => start < end).map(describeGap);
    const stretches = spans.map(({ start, end }) => ({ startMs: toMs(start), frames: end - start,
      ...measureToneWindow(pcm.subarray(start, end), sampleRate, unwanted, wanted, true),
    }));
    return { gaps, quiet: quietRuns.map(describeGap), stretches, length: pcm.length };
  });
  console.log(`AUDIO_QUIET steady return ${JSON.stringify(measured.map(({ gaps, quiet }) => ({ count: quiet.length, quiet, effective: gaps })))}`);
  logReturnPitch('steady return', pitch, measured.flatMap(({ stretches }) => stretches.filter(w => w.signal === 'new').map(w => w.frequency)));
  for (const [i, { gaps, quiet, stretches, length }] of measured.entries()) {
    expect(quiet.length, `sample ${i}: at most two gaps`).toBeLessThanOrEqual(2);
    expect(gaps.filter(({ ms }) => ms >= 40), `sample ${i}: every gap is shorter than 40 ms`).toEqual([]);
    const bad = stretches.filter(w => w.signal !== 'new');
    expect(bad, `sample ${i}: every measurable stretch is a clean ${wanted} Hz tab tone, at least 20 dB over the other tab`).toEqual([]);
    const clean = stretches.filter(w => w.signal === 'new');
    expect(clean.reduce((frames, w) => frames + w.frames, 0) / length, `sample ${i}: at least 70% clean tone`).toBeGreaterThanOrEqual(0.70);
    expectNoToneBeating(clean.map(w => w.rms), `sample ${i}`);
  }
}

export function assertQuietWindows(label: string, count: number, trackCount: number, quiet: number, rms: number, spanMs: number) {
  console.log(`AUDIO_OBSERVATION ${label} windows=${count} liveTrack=${trackCount} quiet=${quiet} peakRms=${rms} spanMs=${spanMs}`);
  // Require the observed span as well as the count; a frozen clock is not silence.
  expect(count, `${label}: receiver window count`).toBeGreaterThanOrEqual(100);
  expect(spanMs, `${label}: receiver audio clock span in milliseconds`).toBeGreaterThanOrEqual(4_800);
  expect(trackCount, `${label}: every window had a receiver audio track`).toBe(count);
  expect(quiet, `${label}: neither tab tone appeared in any complete window`).toBe(count);
  expect(rms, `${label}: even non-tone receiver output stayed below the audible floor`).toBeLessThan(quietRmsLimit);
}

export function expectQuietAfterPicture({ data, windows, oldHz, newHz }: SoundCourse, label: string) {
  const { sampleRate, pictureAt } = data;
  const first = data.windows[0].start;
  const pcm = Float32Array.from(data.windows.flatMap(w => w.samples));
  const width = windows[0].length;
  const end = Math.min(first + pcm.length, windows.at(-1)!.frame + width);
  const picture = Math.ceil(pictureAt * sampleRate);
  const cutoff = picture + Math.ceil(sampleRate * TAB_AUDIO_PICTURE_SKEW_MS / 1_000);
  const measure = (from: number, to: number) => measureToneWindow(pcm.subarray(from - first, to - first), sampleRate, oldHz, newHz);
  let lastLoudEnd = picture;
  // Observe the allowed tail too, but start the quiet check exactly at +70 ms.
  for (let frame = picture; frame < Math.min(cutoff, end); frame += width) {
    const next = Math.min(frame + width, cutoff, end);
    if (measure(frame, next).rms >= quietRmsLimit) lastLoudEnd = next;
  }
  let count = 0, trackCount = 0, quiet = 0, peakRms = 0;
  for (let frame = cutoff; frame + width <= end; frame += width) {
    const from = Math.floor((frame - first) / width);
    const through = Math.floor((frame + width - 1 - first) / width);
    const w = measure(frame, frame + width);
    ++count;
    if (data.windows.slice(from, through + 1).every(input => !input.empty)) ++trackCount;
    if (w.old < 0.02 && w.next < 0.02) ++quiet;
    peakRms = Math.max(peakRms, w.rms);
    if (w.rms >= quietRmsLimit) lastLoudEnd = frame + width;
  }
  console.log(`AUDIO_OBSERVATION ${label} last loud window after the picture ended at +${(1_000 * (lastLoudEnd - picture) / sampleRate).toFixed(2)} ms`);
  assertQuietWindows(label, count, trackCount, quiet, peakRms, 1_000 * count * width / sampleRate);
}

// Without a source marker, only use this for a continuous fixture already
// heard before leaving its tab. Receiver silence is never evidence of onset.
export function expectToneWithinDeadlines(course: SoundCourse, label: string, pitch?: SoundCardlessPitch) {
  const { data, oldHz, newHz } = course;
  const { sampleRate, clickAt, pictureAt, sourceAt = clickAt } = data;
  const firstFrame = data.windows[0].start;
  const pcm = Float32Array.from(data.windows.flatMap(w => w.samples));
  const windows = pitch ? course.windows.map(w => ({
    ...w,
    ...measureToneWindow(pcm.subarray(w.frame - firstFrame, w.frame - firstFrame + w.length), sampleRate, oldHz, newHz, true),
  })) : course.windows;
  const width = windows[0].length;
  const start = Math.ceil(Math.max(pictureAt, sourceAt) * sampleRate);
  if (pitch) logReturnPitch(label, pitch, windows.filter(w => w.frame >= start && !w.empty && w.rms >= 0.01).map(w => w.frequency));
  const afterPictureMs = (frame: number) => 1_000 * (frame / sampleRate - pictureAt);
  let badStart: number | undefined;
  const badSignals = new Set<string>();
  const faults: { startMs: number; durationMs: number; signals: string[] }[] = [];
  const endBadRun = (end: number) => {
    if (badStart !== undefined && (end - badStart) * 1_000 > NEW_SOUND_AFTER_PICTURE_LIMIT_MS * sampleRate) {
      faults.push({ startMs: afterPictureMs(badStart), durationMs: 1_000 * (end - badStart) / sampleRate, signals: [...badSignals] });
    }
    badStart = undefined;
    badSignals.clear();
  };
  expect(windows[0].frame, `${label}: PCM covers the start of the recovery observation`).toBeLessThanOrEqual(start);
  for (const w of windows) {
    if (w.frame + w.length <= start) continue;
    const from = Math.max(start, w.frame);
    if (w.empty || w.signal !== 'new') {
      badStart ??= from;
      badSignals.add(w.empty ? 'missing samples' : w.signal);
    } else endBadRun(from);
  }
  const last = windows.at(-1)!;
  endBadRun(last.frame + last.length);
  expect.soft(faults, `${label}: uninterrupted missing or distorted new sound for over ${NEW_SOUND_AFTER_PICTURE_LIMIT_MS} ms (times relative to first fixture picture)`).toEqual([]);

  // Count the command budget only once the fixture is actually producing sound.
  // Re-window at the cutoff itself rather than granting an extra 20 ms window.
  const at = Math.max(clickAt, sourceAt) + NEW_SOUND_AFTER_COMMAND_LIMIT_MS / 1_000;
  const offset = Math.ceil(at * sampleRate) - firstFrame;
  expect(offset, `${label}: received PCM covers the start of the deadline window`).toBeGreaterThanOrEqual(0);
  expect(offset + width, `${label}: received PCM covers the entire deadline window`).toBeLessThanOrEqual(pcm.length);
  const atDeadline = measureToneWindow(pcm.subarray(offset, offset + width), sampleRate, oldHz, newHz, pitch !== undefined).signal;
  expect.soft(atDeadline, `${label}: new sound at ${NEW_SOUND_AFTER_COMMAND_LIMIT_MS} ms from the command or source onset if later`).toBe('new');
  if (pitch) {
    // Check the settled course too: a beat can clear before the steady checkpoint.
    const settled = start + Math.ceil(sampleRate * NEW_SOUND_AFTER_PICTURE_LIMIT_MS / 1_000);
    expectNoToneBeating(windows.filter(w => w.frame >= settled && !w.empty && w.signal === 'new').map(w => w.rms), label);
  }
}

export function expectSustainedSwitchTone(course: SoundCourse) {
  const clean = course.windows.filter(w => w.endMs > 0 && w.startMs < 1_000 * observationSeconds && !w.empty && w.signal === 'new');
  expect(clean.length, 'S9 switch: the new source must produce at least eight clean windows, not just a burst').toBeGreaterThanOrEqual(8);
}

export function expectSoundWithinPictureSkew({ data, windows, oldHz, newHz }: SoundCourse, label: string, pitch?: SoundCardlessPitch) {
  const width = windows[0].length;
  const firstFrame = data.windows[0].start;
  const samples = Float32Array.from(data.windows.flatMap(w => w.samples));
  const slice = (start: number) => samples.subarray(start - firstFrame, start - firstFrame + width);
  const measured = (start: number) => measureToneWindow(slice(start), data.sampleRate, oldHz, newHz);
  // Look for early shifted sound too, even if it is mixed with the old audio.
  // Half-bin sampling keeps the search sensitive even between frequencies.
  const low = minReturnPitch * newHz, high = maxReturnPitch * newHz;
  const bins = Math.ceil((high - low) / (data.sampleRate / width / 2));
  const earlyShifted = (frame: number) => {
    const pcm = slice(frame);
    for (let i = 0; i <= bins; ++i) {
      if (fitTone(pcm, data.sampleRate, low + (high - low) * i / bins).peak >= 0.02) return true;
    }
    return false;
  };
  const allowed = TAB_AUDIO_PICTURE_SKEW_MS / 1_000;
  // Re-window at the contractual cutoffs, rather than dropping the whole
  // recorded window crossing 70 ms (which permits one extra window by accident).
  const lateOld = [], earlyNew = [];
  const sinceClick = Math.ceil(data.clickAt * data.sampleRate);
  const observedUntil = Math.floor((data.pictureAt + observationSeconds) * data.sampleRate);
  for (let frame = Math.ceil((data.pictureAt + allowed) * data.sampleRate); frame + width <= observedUntil; frame += width) {
    if (measured(frame).old >= 0.02) lateOld.push(1_000 * (frame / data.sampleRate - data.pictureAt));
  }
  for (let frame = Math.floor((data.pictureAt - allowed) * data.sampleRate) - width; frame >= sinceClick; frame -= width) {
    if (measured(frame).next >= 0.02 || (pitch && earlyShifted(frame))) earlyNew.push(1_000 * (frame / data.sampleRate - data.pictureAt));
  }
  expect(lateOld, `${label}: old tone persists beyond +${TAB_AUDIO_PICTURE_SKEW_MS} ms after the new picture`).toEqual([]);
  expect(earlyNew, `${label}: new tone leads the new picture by more than ${TAB_AUDIO_PICTURE_SKEW_MS} ms`).toEqual([]);
}
