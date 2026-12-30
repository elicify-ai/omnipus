import { expect } from '@playwright/test';

export const minTabPitch = 0.9;
export const maxTabPitch = 1.5;
const quietFloor = 0.010;
const minTonePower = 0.5;
const minRivalSeparationDb = 20;
const minReturnGoodShare = 0.80;
const minCheckpointGoodShare = 0.65;
const maxDeadlineWaitMs = 50;
// A 20 ms Hann window cannot resolve two close peaks. Use up to 300 ms of
// already captured audio to name candidates, not to score the duration.
const mixContextMs = 300;
const pitchRecoveryTolerance = 0.03;
const recoveryHoldMs = 500;

// Fit both phases; a second tone or broadband noise remains in the residual.
export function fitTone(samples: Float32Array, sampleRate: number, hz: number) {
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

function spectralPeak(input: Float32Array, rate: number, hz: number) {
  // Goertzel with a Hann taper: keep the wanted tab's leakage out of the
  // other tab's band, including when both signals are resampled together.
  const coefficient = 2 * Math.cos(2 * Math.PI * hz / rate);
  let prev = 0, prev2 = 0;
  for (let i = 0; i < input.length; ++i) {
    const next = input[i] + coefficient * prev - prev2;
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

type State = 'GOOD' | 'WRONG' | 'UNCLEAR';
type ToneIdentity = { state: State; hz?: number; powerShare?: number; separationDb?: number };
type TonePair = [number, number];

function hann(pcm: Float32Array) {
  return pcm.map((v, i) => v * (1 - Math.cos(2 * Math.PI * i / (pcm.length - 1))) / 2);
}

function closeToneCandidates(pcm: Float32Array, rate: number, wanted: number): TonePair | undefined {
  const tapered = hann(pcm);
  const low = wanted * minTabPitch, high = wanted * maxTabPitch;
  const primary = bandPeak(tapered, rate, low, high);
  // Exclude the central lobe; don't call the first tone's leakage a second tone.
  const exclusion = 2 * rate / pcm.length;
  const lower = primary.hz - exclusion > low ? bandPeak(tapered, rate, low, primary.hz - exclusion) : undefined;
  const upper = primary.hz + exclusion < high ? bandPeak(tapered, rate, primary.hz + exclusion, high) : undefined;
  const second = lower && (!upper || lower.peak > upper.peak) ? lower : upper;
  if (!second || Math.abs(second.hz - primary.hz) < exclusion) return undefined;
  const pair: TonePair = [primary.hz, second.hz];
  // Both tones must coexist in separate halves of the context. One pitch
  // before a switch and another after it are not a simultaneous mixture.
  const middle = Math.floor(pcm.length / 2);
  const coexist = [pcm.subarray(0, middle), pcm.subarray(middle)].every(half => {
    const power = half.reduce((sum, x) => sum + x * x, 0) / half.length;
    return power >= quietFloor ** 2 && hasTwoTones(half, rate, pair, power);
  });
  return coexist ? pair : undefined;
}

function hasTwoTones(pcm: Float32Array, rate: number, pair: TonePair, power: number, oneToneShare?: number) {
  // Fit both phases of both candidates at once. Projecting each separately
  // would count the same energy twice when the tones are close together.
  const matrix = Array.from({ length: 4 }, () => new Float64Array(5));
  const phaseSteps = pair.map(hz => 2 * Math.PI * hz / rate);
  for (let i = 0; i < pcm.length; ++i) {
    const a = phaseSteps[0] * i, b = phaseSteps[1] * i;
    const basis = [Math.cos(a), Math.sin(a), Math.cos(b), Math.sin(b)];
    for (let row = 0; row < 4; ++row) {
      for (let col = 0; col < 4; ++col) matrix[row][col] += basis[row] * basis[col];
      matrix[row][4] += basis[row] * pcm[i];
    }
  }
  const projected = matrix.map(row => row[4]);
  for (let k = 0; k < 4; ++k) {
    // The frequencies were resolved at distinct positive peaks; the basis
    // Gram matrix is positive definite. Guard against a degenerate fit.
    const pivot = matrix[k][k];
    if (!(pivot > Number.EPSILON)) return false;
    for (let col = k; col < 5; ++col) matrix[k][col] /= pivot;
    for (let row = 0; row < 4; ++row) {
      if (row === k) continue;
      const factor = matrix[row][k];
      for (let col = k; col < 5; ++col) matrix[row][col] -= factor * matrix[k][col];
    }
  }
  const coefficients = matrix.map(row => row[4]);
  const explained = coefficients.reduce((sum, c, i) => sum + c * projected[i], 0);
  const a = Math.hypot(coefficients[0], coefficients[1]);
  const b = Math.hypot(coefficients[2], coefficients[3]);
  const weaker = Math.min(a, b);
  const pairShare = explained / (power * pcm.length);
  if (oneToneShare === undefined) {
    // In the candidate search, each contributor to a dominant pair must
    // supply at least half of the half-power requirement on its own.
    return pairShare >= minTonePower && weaker ** 2 / 2 >= minTonePower * power / 2;
  }
  // Two nearby frequencies can imitate one tone between them on a short
  // window. A pair that explains less power than one tone isn't evidence of
  // a mixture, even if both fitted components are large.
  return pairShare > oneToneShare && weaker > Math.max(a, b) * 10 ** (-minRivalSeparationDb / 20);
}

function measureTabIdentity(pcm: Float32Array, rate: number, wanted: number, other: number, mix?: TonePair): ToneIdentity {
  const power = pcm.reduce((sum, v) => sum + v * v, 0) / pcm.length;
  if (power < quietFloor ** 2) return { state: 'UNCLEAR' };
  const tapered = hann(pcm);
  // Include the rival and sub-octaves, not just the wanted pitch band.
  const target = bandPeak(tapered, rate, Math.min(wanted, other) / 5, Math.max(wanted, other) * 3);
  const powerShare = 1 - fitTone(pcm, rate, target.hz).residualRms ** 2 / power;
  const result = { hz: target.hz, powerShare };
  if (!(powerShare >= minTonePower)) return { ...result, state: 'UNCLEAR' };
  if (target.hz < wanted * minTabPitch || target.hz > wanted * maxTabPitch) return { ...result, state: 'WRONG' };
  const rival = bandPeak(tapered, rate, other * minTabPitch, other * maxTabPitch);
  const otherPeak = Math.max(rival.peak, spectralPeak(tapered, rate, target.hz * other / wanted));
  const separationDb = 20 * Math.log10(target.peak / Math.max(otherPeak, 1e-10));
  const mixed = mix && hasTwoTones(pcm, rate, mix, power, powerShare);
  return { ...result, separationDb, state: separationDb >= minRivalSeparationDb && !mixed ? 'GOOD' : 'UNCLEAR' };
}

type Piece = ToneIdentity & { start: number; end: number };

function observeIdentity(pcm: Float32Array, rate: number, wanted: number, other: number, width: number, from = 0) {
  const pieces: Piece[] = [];
  const context = mixContextMs * width / 20;
  let mix: TonePair | undefined;
  for (let start = from; start < pcm.length; start += width) {
    if ((start - from) % context === 0 && pcm.length - from >= context) {
      const contextStart = Math.min(start, pcm.length - context);
      mix = closeToneCandidates(pcm.subarray(contextStart, contextStart + context), rate, wanted);
    }
    const end = Math.min(start + width, pcm.length);
    const identity = end - start === width
      ? measureTabIdentity(pcm.subarray(start, end), rate, wanted, other, mix) : { state: 'UNCLEAR' as const };
    pieces.push({ start, end, ...identity });
  }
  return pieces;
}

function identityShares(pieces: Piece[], rate: number, label: string) {
  const frames = { GOOD: 0, WRONG: 0, UNCLEAR: 0 };
  let current = 0, longest = 0;
  for (const p of pieces) {
    const width = p.end - p.start;
    frames[p.state] += width;
    current = p.state === 'GOOD' ? 0 : current + width;
    longest = Math.max(longest, current);
  }
  const total = frames.GOOD + frames.WRONG + frames.UNCLEAR;
  const shares = { GOOD: frames.GOOD / total, WRONG: frames.WRONG / total, UNCLEAR: frames.UNCLEAR / total };
  const longestWithoutGoodMs = longest * 1_000 / rate;
  console.log(`AUDIO_IDENTITY ${JSON.stringify({ label, shares, longestWithoutGoodMs })}`);
  return { shares, longestWithoutGoodMs };
}

function assertNoWrong(pieces: Piece[], rate: number, label: string) {
  const wrong = pieces.filter(p => p.state === 'WRONG');
  expect(wrong.slice(0, 5).map(p => ({ ms: p.start * 1_000 / rate, hz: p.hz, powerShare: p.powerShare })),
    `${label}: no WRONG pieces; found ${wrong.length}`).toEqual([]);
}

export function expectTabIdentityCheckpoints(samples: Float32Array[], rate: number, wanted: number, other: number, width: number) {
  samples.forEach((snapshot, i) => {
    const label = `checkpoint ${i}`;
    const pieces = observeIdentity(snapshot, rate, wanted, other, width);
    const { shares } = identityShares(pieces, rate, label);
    assertNoWrong(pieces, rate, label);
    expect(shares.GOOD, `${label}: GOOD share`).toBeGreaterThanOrEqual(minCheckpointGoodShare);
  });
}

type ReturnTiming = { firstFrame: number; pictureAt: number; commandAt: number; endAt: number;
  pictureLimitMs: number; commandLimitMs: number; skewMs: number };

function logPitchRecovery(pieces: Piece[], rate: number, wanted: number, duration: number) {
  const ms = (frames: number) => frames * 1_000 / rate;
  let stable: Piece | undefined, last: Piece | undefined;
  for (const p of pieces) {
    if (p.state === 'GOOD') last = p;
    if (p.hz === undefined) continue;
    if (p.state !== 'GOOD' || Math.abs(p.hz - wanted) > wanted * pitchRecoveryTolerance) stable = undefined;
    else stable ??= p;
  }
  const recovery = stable && last && ms(last.end - stable.start) >= recoveryHoldMs
    ? `back within 3% after ${ms(stable.start).toFixed(0)} ms` : 'not back within what was heard';
  console.log(`AUDIO_RECOVERY ${recovery} (observed ${ms(duration).toFixed(0)} ms after picture)`);
}

export function observeTabReturn(pcm: Float32Array, rate: number, wanted: number, other: number, width: number,
  timing: ReturnTiming, diagnosticOnly = false) {
  const at = (seconds: number) => Math.ceil(seconds * rate) - timing.firstFrame;
  const ms = (frames: number) => frames * 1_000 / rate;
  const start = at(timing.pictureAt);
  const end = at(timing.endAt);
  const returned = pcm.subarray(Math.max(0, start), end);
  const skew = Math.ceil(timing.skewMs * rate / 1_000);
  const settled = observeIdentity(returned, rate, wanted, other, width, skew);
  const label = 'return course after picture skew';
  const { shares, longestWithoutGoodMs } = identityShares(settled, rate, label);
  if (diagnosticOnly) return;
  logPitchRecovery(settled, rate, wanted, returned.length);
  expect(start, 'return PCM covers the picture').toBeGreaterThanOrEqual(0);
  expect(pcm.length, 'return PCM covers all three seconds').toBeGreaterThanOrEqual(end);
  // Look before the skew cutoff for inception, but never grant an extra 70 ms.
  const onset = observeIdentity(returned.subarray(0, Math.ceil(timing.pictureLimitMs * rate / 1_000) + width), rate, wanted, other, width);
  const first = onset.find(p => p.state === 'GOOD');
  expect(ms(first?.start ?? Infinity), 'wanted tab audible within 500 ms of picture').toBeLessThanOrEqual(timing.pictureLimitMs);
  expect(ms((first?.start ?? Infinity) + start - at(timing.commandAt)), 'wanted tab audible within 1500 ms of command').toBeLessThanOrEqual(timing.commandLimitMs);
  assertNoWrong(settled, rate, label);
  expect(longestWithoutGoodMs, `${label}: longest stretch without GOOD (ms)`).toBeLessThan(timing.pictureLimitMs);
  expect(shares.GOOD, `${label}: GOOD share`).toBeGreaterThanOrEqual(minReturnGoodShare);
  const deadline = at(timing.commandAt) + Math.ceil(timing.commandLimitMs * rate / 1_000) - start;
  const limit = deadline + Math.floor(maxDeadlineWaitMs * rate / 1_000);
  expect(deadline, 'return PCM covers the 1500 ms deadline').toBeGreaterThanOrEqual(0);
  expect(limit + width, 'return PCM covers the full 1500 ms state check').toBeLessThanOrEqual(returned.length);
  const atDeadline = settled.find(p => p.state === 'GOOD' && p.end > deadline);
  expect(atDeadline?.start ?? Infinity, `right tab tone at 1500 ms or within ${maxDeadlineWaitMs} ms after it`).toBeLessThanOrEqual(limit);
}
