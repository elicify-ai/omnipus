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
const minWantedPowerShare = 0.80;
const maxOffBandToneDb = -20;
// Fifteen 20 ms pieces form one complete, centered 300 ms context.
const qualityPieces = 15;
const peakCandidateCount = 24;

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

// Fit the wanted sine in each piece, allowing phase and pitch to change.
// Subtract that fit before looking for other frequencies so a wanted-tone
// pitch change or ordinary spectral leakage does not look like a second tab.
function wantedProjection(pcm: Float64Array, rate: number, hz: number) {
  const step = 2 * Math.PI * hz / rate;
  let cc = 0, ss = 0, cs = 0, yc = 0, ys = 0;
  for (let i = 0; i < pcm.length; i++) {
    const c = Math.cos(step * i), s = Math.sin(step * i), y = pcm[i];
    cc += c * c; ss += s * s; cs += c * s; yc += y * c; ys += y * s;
  }
  const determinant = cc * ss - cs * cs;
  const re = (yc * ss - ys * cs) / determinant, im = (ys * cc - yc * cs) / determinant;
  return { hz, re, im, energy: Math.max(0, re * yc + im * ys) };
}

function subtractWanted(pcm: Float64Array, rate: number, wanted: number) {
  const low = wanted * minTabPitch, high = wanted * maxTabPitch;
  const bins = Math.ceil((high - low) / 10), step = (high - low) / bins;
  let best = wantedProjection(pcm, rate, low);
  for (let i = 1; i <= bins; i++) {
    const fit = wantedProjection(pcm, rate, low + i * step);
    if (fit.energy > best.energy) best = fit;
  }
  // Refine the best pitch between the coarse grid points.
  let left = Math.max(low, best.hz - step), right = Math.min(high, best.hz + step);
  for (let i = 0; i < 12; i++) {
    const a = left + (right - left) / 3, b = right - (right - left) / 3;
    if (wantedProjection(pcm, rate, a).energy >= wantedProjection(pcm, rate, b).energy) right = b;
    else left = a;
  }
  const refined = wantedProjection(pcm, rate, (left + right) / 2);
  if (refined.energy > best.energy) best = refined;
  let total = 0;
  for (let i = 0; i < pcm.length; i++) {
    total += pcm[i] ** 2;
    const phase = 2 * Math.PI * best.hz * i / rate;
    pcm[i] -= best.re * Math.cos(phase) + best.im * Math.sin(phase);
  }
  return { share: total > 0 ? best.energy / total : 0, wantedPower: best.energy / pcm.length };
}

function residualSpectrum(pcm: Float64Array) {
  // Zero-padded, Hann-tapered FFT; the padding gives a finer pitch grid.
  const size = 2 ** Math.ceil(Math.log2(pcm.length * 2));
  const re = new Float64Array(size), im = new Float64Array(size);
  for (let i = 0, j = 0; i < size; i++) {
    if (i < pcm.length) re[j] = pcm[i] * (1 - Math.cos(2 * Math.PI * i / (pcm.length - 1))) / 2;
    let bit = size >> 1;
    for (; j & bit; bit >>= 1) j ^= bit;
    j ^= bit;
  }
  for (let len = 2; len <= size; len *= 2) {
    const half = len / 2, angle = -2 * Math.PI / len;
    const dc = Math.cos(angle), ds = Math.sin(angle);
    for (let base = 0; base < size; base += len) {
      let c = 1, s = 0;
      for (let i = base; i < base + half; i++) {
        const j = i + half;
        const x = c * re[j] - s * im[j], y = c * im[j] + s * re[j];
        re[j] = re[i] - x; im[j] = im[i] - y;
        re[i] += x; im[i] += y;
        const nextC = c * dc - s * ds;
        s = c * ds + s * dc; c = nextC;
      }
    }
  }
  return { size, power: Float64Array.from(re.subarray(0, size / 2 + 1), (v, i) => v * v + im[i] * im[i]) };
}

function residualAmplitude(pcm: Float64Array, rate: number, hz: number) {
  const angle = 2 * Math.PI * hz / rate, taper = 2 * Math.PI / (pcm.length - 1);
  let re = 0, im = 0;
  for (let i = 0; i < pcm.length; i++) {
    const y = pcm[i] * (1 - Math.cos(taper * i)) / 2;
    re += y * Math.cos(angle * i); im += y * Math.sin(angle * i);
  }
  return 4 * Math.hypot(re, im) / (pcm.length - 1);
}

function confirmedOffBandTone(pcm: Float64Array, rate: number, wanted: number, wantedA: number, wantedB: number) {
  const none = { ratio: 0, hz: 0 };
  // With no audible wanted tone in a half, there is no second tone alongside
  // it to measure. The wanted-power and original silence checks still apply.
  if (Math.min(wantedA, wantedB) < quietFloor) return none;
  const a = pcm.subarray(0, pcm.length / 2), b = pcm.subarray(pcm.length / 2);
  // Bound the amplitude at any frequency by the sum of absolute samples.
  // If either half cannot breach the ceiling, no FFT is needed.
  const bound = (half: Float64Array) => 4 * half.reduce((sum, v) => sum + Math.abs(v), 0) / (half.length - 1);
  if (Math.min(bound(a) / wantedA, bound(b) / wantedB) <= 10 ** (maxOffBandToneDb / 20)) return none;
  const low = wanted * minTabPitch, high = wanted * maxTabPitch;
  const { size, power } = residualSpectrum(pcm), bin = rate / size;
  const peaks: { hz: number; power: number }[] = [];
  for (let i = 1; i < power.length; i++) {
    if (i * bin < rate / pcm.length || (i * bin >= low && i * bin <= high)) continue;
    const l = power[i - 1], p = power[i], r = power[i + 1] ?? 0;
    if (p < l || p < r) continue;
    const shift = l + r < 2 * p ? Math.max(-0.5, Math.min(0.5, (l - r) / (2 * (l + r - 2 * p)))) : 0;
    const hz = (i + shift) * bin;
    if (hz < low || hz > high) peaks.push({ hz, power: p });
  }
  // Nominate peaks in the full context, then confirm the same frequency in
  // both halves. The weaker half sets the level, not a one-off burst.
  peaks.sort((x, y) => y.power - x.power);
  let strongest = none;
  for (const { hz } of peaks.slice(0, peakCandidateCount)) {
    const ratio = Math.min(residualAmplitude(a, rate, hz) / wantedA, residualAmplitude(b, rate, hz) / wantedB);
    if (ratio > strongest.ratio) strongest = { ratio, hz };
  }
  return strongest;
}

function qualityOfWindow(residual: Float64Array, group: ReturnType<typeof subtractWanted>[], rate: number, wanted: number) {
  const half = Math.floor(qualityPieces / 2);
  const share = group.map(x => x.share).sort((a, b) => a - b)[half];
  const halfPeak = (parts: typeof group) => Math.sqrt(2 *
    (parts.reduce((sum, x) => sum + x.wantedPower, 0) + group[half].wantedPower / 2) / (group.length / 2));
  const peak = confirmedOffBandTone(residual, rate, wanted, halfPeak(group.slice(0, half)), halfPeak(group.slice(half + 1)));
  return { share, offBandDb: 20 * Math.log10(peak.ratio), hz: peak.hz };
}

// Preserve WRONG and existing UNCLEAR classifications. Only otherwise-GOOD
// pieces can spend more of the existing allowance after the quality check.
// Can be missed: a second tone that sounds in only one half of the 300 ms or has another
// pitch in each half; single weak pieces hidden by the middle value. A tone right below
// the allowed band reads about 2 dB too quiet.
function applyCenteredQuality(pcm: Float32Array, pieces: Piece[], rate: number, wanted: number, width: number) {
  const first = pieces[0]?.start ?? 0;
  const residual = Float64Array.from(pcm.subarray(first));
  const fit = Array.from({ length: Math.floor(residual.length / width) }, (_, i) =>
    subtractWanted(residual.subarray(i * width, (i + 1) * width), rate, wanted));
  const last = fit.length - qualityPieces, half = Math.floor(qualityPieces / 2);
  const cache = new Map<number, ReturnType<typeof qualityOfWindow>>();
  let greatestMiss = 0, detail = '';
  const scored = pieces.map((piece, i) => {
    if (piece.state !== 'GOOD') return piece;
    if (last < 0) {
      detail = '; not enough sound for a complete 300 ms quality window';
      return { ...piece, state: 'UNCLEAR' as const };
    }
    const start = Math.max(0, Math.min(last, i - half));
    let quality = cache.get(start);
    if (!quality) {
      quality = qualityOfWindow(residual.subarray(start * width, (start + qualityPieces) * width),
        fit.slice(start, start + qualityPieces), rate, wanted);
      cache.set(start, quality);
    }
    const { share, offBandDb, hz } = quality;
    const lowPower = share < minWantedPowerShare;
    const loudOffBand = offBandDb > maxOffBandToneDb;
    if (!lowPower && !loudOffBand) return piece;
    const when = ` over 300 ms from +${Math.round((first + start * width) * 1_000 / rate)} ms`;
    // Compare the misses on the same scale: power decibels below the floor
    // versus decibels above the second-tone ceiling.
    const powerMiss = lowPower ? 10 * Math.log10(minWantedPowerShare / share) : 0;
    const offBandMiss = loudOffBand ? offBandDb - maxOffBandToneDb : 0;
    if (Math.max(powerMiss, offBandMiss) > greatestMiss) {
      greatestMiss = Math.max(powerMiss, offBandMiss);
      detail = powerMiss >= offBandMiss
        ? `; wanted tone supplied ${(100 * share).toFixed(2)}% of the power${when}; at least ${100 * minWantedPowerShare}% is required`
        : `; second tone outside the allowed pitch range at ${hz.toFixed(2)} Hz was ${offBandDb.toFixed(2)} dB ` +
          `relative to the wanted tone${when}; ${maxOffBandToneDb} dB or lower is required`;
    }
    return { ...piece, state: 'UNCLEAR' as const };
  });
  return { scored, detail };
}

export function expectTabIdentityCheckpoints(samples: Float32Array[], rate: number, wanted: number, other: number, width: number) {
  const original = samples.map((snapshot, i) => {
    const label = `checkpoint ${i}`;
    const pieces = observeIdentity(snapshot, rate, wanted, other, width);
    const { shares } = identityShares(pieces, rate, label);
    assertNoWrong(pieces, rate, label);
    expect(shares.GOOD, `${label}: GOOD share`).toBeGreaterThanOrEqual(minCheckpointGoodShare);
    return pieces;
  });
  original.forEach((pieces, i) => {
    const { scored, detail } = applyCenteredQuality(samples[i], pieces, rate, wanted, width);
    if (!detail) return;
    const label = `checkpoint ${i} with audio quality`;
    const { shares } = identityShares(scored, rate, label);
    expect(shares.GOOD, `${label}: GOOD share${detail}`).toBeGreaterThanOrEqual(minCheckpointGoodShare);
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
  const original = identityShares(settled, rate, label);
  if (diagnosticOnly) return;
  logPitchRecovery(settled, rate, wanted, returned.length);
  expect(start, 'return PCM covers the picture').toBeGreaterThanOrEqual(0);
  expect(pcm.length, 'return PCM covers all three seconds').toBeGreaterThanOrEqual(end);
  // Look before the skew cutoff for inception, but never grant an extra 70 ms.
  const onset = observeIdentity(returned.subarray(0, Math.ceil(timing.pictureLimitMs * rate / 1_000) + width), rate, wanted, other, width);
  const deadline = at(timing.commandAt) + Math.ceil(timing.commandLimitMs * rate / 1_000) - start;
  const limit = deadline + Math.floor(maxDeadlineWaitMs * rate / 1_000);
  const assertCourse = (before: Piece[], after: Piece[], summary: typeof original, onsetDetail = '', settledDetail = '') => {
    const first = before.find(p => p.state === 'GOOD');
    expect(ms(first?.start ?? Infinity), `wanted tab audible within 500 ms of picture${onsetDetail}`).toBeLessThanOrEqual(timing.pictureLimitMs);
    expect(ms((first?.start ?? Infinity) + start - at(timing.commandAt)), `wanted tab audible within 1500 ms of command${onsetDetail}`).toBeLessThanOrEqual(timing.commandLimitMs);
    assertNoWrong(after, rate, label);
    expect(summary.longestWithoutGoodMs, `${label}: longest stretch without GOOD (ms)${settledDetail}`).toBeLessThan(timing.pictureLimitMs);
    expect(summary.shares.GOOD, `${label}: GOOD share${settledDetail}`).toBeGreaterThanOrEqual(minReturnGoodShare);
    expect(deadline, 'return PCM covers the 1500 ms deadline').toBeGreaterThanOrEqual(0);
    expect(limit + width, 'return PCM covers the full 1500 ms state check').toBeLessThanOrEqual(returned.length);
    const atDeadline = after.find(p => p.state === 'GOOD' && p.end > deadline);
    expect(atDeadline?.start ?? Infinity, `right tab tone at 1500 ms or within ${maxDeadlineWaitMs} ms after it${settledDetail}`).toBeLessThanOrEqual(limit);
  };
  // Old failures keep their old reason. Repeat with quality downgrades only
  // if they actually changed a piece, never with a separate quality veto.
  assertCourse(onset, settled, original);
  const returnedQuality = applyCenteredQuality(returned, settled, rate, wanted, width);
  const onsetQuality = applyCenteredQuality(returned, onset, rate, wanted, width);
  if (returnedQuality.detail || onsetQuality.detail) {
    const scored = identityShares(returnedQuality.scored, rate, `${label} with audio quality`);
    assertCourse(onsetQuality.scored, returnedQuality.scored, scored, onsetQuality.detail, returnedQuality.detail);
  }
}
