import { expect } from '@playwright/test';

export const minTabPitch = 0.9;
export const maxTabPitch = 1.5;
const quietFloor = 0.010;
const pitchRecoveryTolerance = 0.03;
const recoveryHoldMs = 500;
const minimumTonePowerShare = 0.50;

function spectralPeak(input: Float32Array, rate: number, hz: number) {
  // Goertzel with a Hann taper: keep the wanted tab's leakage out of the
  // other tab's band, including when both signals are resampled together.
  const step = 2 * Math.PI * hz / rate;
  const coefficient = 2 * Math.cos(step);
  let prev = 0, prev2 = 0;
  for (const sample of input) {
    const next = sample + coefficient * prev - prev2;
    prev2 = prev;
    prev = next;
  }
  return 4 * Math.sqrt(Math.max(0, prev * prev + prev2 * prev2 - coefficient * prev * prev2)) / (input.length - 1);
}

function bandPeak(input: Float32Array, rate: number, low: number, high: number) {
  const step = rate / input.length / 4;
  let hz = low, amplitude = 0;
  for (let f = low; f <= high + step / 2; f += step) {
    const candidate = spectralPeak(input, rate, f);
    if (candidate > amplitude) { hz = f; amplitude = candidate; }
  }
  const left = spectralPeak(input, rate, hz - step), right = spectralPeak(input, rate, hz + step);
  const curvature = left + right - 2 * amplitude;
  const offset = curvature < 0 ? Math.max(-1, Math.min(1, (left - right) / (2 * curvature))) : 0;
  hz += step * offset;
  return { hz, peak: spectralPeak(input, rate, hz) };
}

export function measureTabIdentity(pcm: Float32Array, rate: number, wanted: number, other: number) {
  const rms = Math.sqrt(pcm.reduce((sum, v) => sum + v * v, 0) / pcm.length);
  if (rms < quietFloor) return { hz: null, wrong: false, tone: false };
  const tapered = pcm.map((v, i) => v * (1 - Math.cos(2 * Math.PI * i / (pcm.length - 1))) / 2);
  // Search a little beyond both allowed bands so an out-of-range tone is
  // reported as such, rather than estimated at a clamped boundary.
  const target = bandPeak(tapered, rate, wanted * 0.85, wanted * 1.55);
  const rival = bandPeak(tapered, rate, other * minTabPitch, other * maxTabPitch);
  const otherPeak = Math.max(rival.peak, spectralPeak(tapered, rate, target.hz * other / wanted));
  const power = 2 * rms ** 2;
  const tone = target.peak ** 2 / power >= minimumTonePowerShare;
  // A noisy pitch-change boundary is not evidence of a second tab. If the
  // wanted tone cannot be tracked here, require evidence of the rival tone.
  const wrong = tone ? otherPeak > target.peak / 10 : otherPeak ** 2 / power >= minimumTonePowerShare / 2;
  return { hz: tone ? target.hz : null, wrong, tone };
}

function observeIdentity(pcm: Float32Array, rate: number, wanted: number, other: number, width: number) {
  const pieces: Array<{ start: number; end: number; hz: number | null; wrong: boolean; tone: boolean }> = [];
  const gaps: Array<{ start: number; end: number }> = [];
  const complete = (start: number, end: number) => {
    if (end - start < width) return;
    const measure = (at: number) => pieces.push({ start: at, end: at + width,
      ...measureTabIdentity(pcm.subarray(at, at + width), rate, wanted, other) });
    for (let i = start; i + width <= end; i += width) measure(i);
    if ((end - start) % width) measure(end - width);
  };
  let start = 0, i = 0;
  while (i < pcm.length) {
    if (!(Math.abs(pcm[i]) < quietFloor)) { ++i; continue; }
    const gapStart = i;
    while (i < pcm.length && Math.abs(pcm[i]) < quietFloor) ++i;
    if (i - gapStart < Math.ceil(rate / wanted)) continue;
    complete(start, gapStart);
    gaps.push({ start: gapStart, end: i });
    start = i;
  }
  complete(start, pcm.length);
  return { pieces, gaps };
}

type AudioIdentity = ReturnType<typeof observeIdentity>;

function logIdentity(label: string, measured: AudioIdentity, rate: number, length: number) {
  const pitches = measured.pieces.flatMap(p => p.hz === null ? [] : [Number(p.hz.toFixed(2))]);
  const gaps = measured.gaps.map(({ start, end }) => ({ ms: (end - start) * 1_000 / rate,
    ...(start === 0 || end === length ? { atLeast: true, cut: start === 0 ? (end === length ? 'both' : 'start') : 'end' } : {}),
  }));
  console.log(`AUDIO_IDENTITY ${JSON.stringify({ label, count: gaps.length, gaps,
    pitchHz: pitches.length ? { min: Math.min(...pitches), max: Math.max(...pitches), last: pitches.at(-1) } : null,
  })}`);
}

function rightTab(piece: AudioIdentity['pieces'][number], wanted: number) {
  return piece.hz !== null && piece.hz >= wanted * minTabPitch && piece.hz <= wanted * maxTabPitch && !piece.wrong;
}

function assertTabIdentity(measured: AudioIdentity, wanted: number, label: string) {
  expect(measured.pieces.some(p => rightTab(p, wanted)), `${label}: audible ${wanted} Hz tab within the allowed pitch band`).toBe(true);
  expect(measured.pieces.filter(p => p.wrong || (p.tone && !rightTab(p, wanted))),
    `${label}: no wrong tab or mixed tabs (other tab at least 20 dB down)`).toEqual([]);
}

export function expectTabIdentityCheckpoints(samples: Float32Array[], rate: number, wanted: number, other: number, width: number) {
  const observed = samples.map(snapshot => observeIdentity(snapshot, rate, wanted, other, width));
  observed.forEach((result, i) => logIdentity(`checkpoint ${i}`, result, rate, samples[i].length));
  observed.forEach((result, i) => assertTabIdentity(result, wanted, `checkpoint ${i}`));
}

type ReturnTiming = { firstFrame: number; pictureAt: number; commandAt: number; endAt: number;
  pictureLimitMs: number; commandLimitMs: number; skewMs: number };

export function observeTabReturn(pcm: Float32Array, rate: number, wanted: number, other: number, width: number,
  timing: ReturnTiming, diagnosticOnly = false) {
  const at = (seconds: number) => Math.ceil(seconds * rate) - timing.firstFrame;
  const start = at(timing.pictureAt);
  const end = at(timing.endAt);
  const returned = pcm.subarray(Math.max(0, start), end);
  const observed = observeIdentity(returned, rate, wanted, other, width);
  logIdentity('return course', observed, rate, returned.length);
  if (diagnosticOnly) return;
  expect(start, 'return PCM covers the picture').toBeGreaterThanOrEqual(0);
  expect(pcm.length, 'return PCM covers all three seconds').toBeGreaterThanOrEqual(end);
  const ms = (frames: number) => frames * 1_000 / rate;
  const settledEnd = returned.length;
  const allowedSkew = Math.ceil(timing.skewMs * rate / 1_000);
  const first = observed.pieces.find(p => rightTab(p, wanted));
  expect(ms(first?.start ?? Infinity), 'wanted tab audible within 500 ms of picture').toBeLessThanOrEqual(timing.pictureLimitMs);
  expect(ms((first?.start ?? Infinity) + start - at(timing.commandAt)), 'wanted tab audible within 1500 ms of command').toBeLessThanOrEqual(timing.commandLimitMs);
  expect(observed.gaps.filter(g => ms(g.end - g.start) >= timing.pictureLimitMs), 'no silence of 500 ms or more').toEqual([]);
  assertTabIdentity({ ...observed, pieces: observed.pieces.filter(p => p.start >= allowedSkew) }, wanted, 'return course after picture skew');

  const hold = Math.ceil(recoveryHoldMs * rate / 1_000);
  const final = observeIdentity(returned.subarray(settledEnd - hold), rate, wanted, other, width);
  const atNominal = (hz: number | null) => hz !== null && Math.abs(hz - wanted) <= wanted * pitchRecoveryTolerance;
  expect(final.pieces.some(p => atNominal(p.hz)), 'return pitch must recover within 3% of nominal by 3 seconds').toBe(true);
  expect(final.pieces.filter(p => !atNominal(p.hz)), 'return pitch stays within 3% for the last half second').toEqual([]);
}

// Diagnostic only: describe the capture end to end; no pitch or gap verdict.
export function summarizeRecovery(pcm: Float32Array, rate: number, wanted: number, other: number, width: number) {
  const { pieces, gaps } = observeIdentity(pcm, rate, wanted, other, width);
  const half = rate / 2;
  const ms = (frames: number) => Number((frames * 1_000 / rate).toFixed(3));
  return Array.from({ length: Math.floor(pcm.length / half) }, (_, i) => {
    const from = i * half, through = from + half;
    const within = pieces.filter(p => p.start >= from && p.start < through);
    const hz = within.flatMap(p => p.hz === null || p.wrong ? [] : [p.hz]).sort((a, b) => a - b);
    const round = (f: number) => Number(f.toFixed(3));
    const visible = gaps.filter(g => g.start < through && g.end > from);
    return {
      from: i / 2, through: (i + 1) / 2,
      measured: hz.length, unknown: within.length - hz.length,
      nominal: hz.filter(f => Math.abs(f - wanted) <= 0.03 * wanted).length,
      raised: hz.filter(f => f > 1.03 * wanted).length,
      minHz: hz.length ? round(hz[0]) : null,
      medianHz: hz.length ? round(hz[Math.floor(hz.length / 2)]) : null,
      maxHz: hz.length ? round(hz.at(-1)!) : null,
      gaps: visible.map(g => ({ startsHere: g.start >= from, durationMs: ms(g.end - g.start),
        overlapMs: ms(Math.min(g.end, through) - Math.max(g.start, from)), cut: g.start === 0 || g.end === pcm.length })),
    };
  });
}
