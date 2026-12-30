// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { expectTabIdentityCheckpoints, observeTabReturn } from './live-sound-identity';

// Live-view fixture: 20 ms receiver pieces, eight 16,384-frame checkpoint
// snapshots, and a three-second return with the existing picture/command clocks.
const rate = 48_000;
const piece = rate / 50;
const checkpointFrames = 16_384;
const returnFrames = rate * 3;
const wanted = 440;
const other = 880;
const amplitude = 0.18;

const whiteNoise = () => {
  let seed = 0x2334;
  return () => {
    seed ^= seed << 13;
    seed ^= seed >>> 17;
    seed ^= seed << 5;
    return (seed >>> 0) / 2 ** 31 - 1;
  };
};

const sine = (hz: number, frame: number) => Math.sin(2 * Math.PI * hz * frame / rate);
const peakRatio = (db: number) => 10 ** (db / 20);

type Wave = (frame: number) => number;
function tone(hz: number, secondHz = hz / 2, secondDb = -Infinity): Wave {
  return frame => amplitude * (sine(hz, frame) + peakRatio(secondDb) * sine(secondHz, frame));
}

// Deterministic broadband noise. Uniform noise in [-1, 1] has power 1/3;
// the sine has power A²/2. Set their powers from the requested mix, not
// from the classifier's estimate. Never reuse generator state across cases.
function toneWithNoise(tonePowerShare: number): Wave {
  const noise = whiteNoise();
  const noiseGain = amplitude * Math.sqrt(3 * (1 - tonePowerShare) / (2 * tonePowerShare));
  return frame => amplitude * sine(wanted, frame) + noiseGain * noise();
}

function pcm(wave: Wave, length: number, start = 0) {
  return Float32Array.from({ length }, (_, frame) => wave(start + frame));
}

function checkReturn(samples: Float32Array, sampleRate: number, hz: number) {
  observeTabReturn(samples, sampleRate, hz, hz === wanted ? other : wanted, sampleRate / 50, {
    firstFrame: 0, pictureAt: 0, commandAt: -0.25, endAt: 3,
    pictureLimitMs: 500, commandLimitMs: 1_500, skewMs: 70,
  });
}

const checks = [
  ['return', (wave: Wave, hz: number) => checkReturn(pcm(wave, returnFrames), rate, hz)],
  ['checkpoint', (wave: Wave, hz: number) => {
    const samples = Array.from({ length: 8 }, (_, i) => pcm(wave, checkpointFrames, i * rate / 10));
    expectTabIdentityCheckpoints(samples, rate, hz, hz === wanted ? other : wanted, piece);
  }],
] as const;

describe.each(checks)('%s audio quality', (_surface, check) => {
  // Audit H1/H2 supply the fault inputs, not the checker’s base verdict.
  // Require rejection without prescribing error text for an unapproved guard.
  it('rejects sustained 440 Hz with a 60/40 wanted-tone to white-noise power mix (H1)', () => {
    expect(() => check(toneWithNoise(0.60), wanted)).toThrow(Error);
  });

  it('rejects sustained 440 Hz with a 220 Hz tone only 0.9 dB lower (H2)', () => {
    expect(() => check(tone(wanted, 220, -0.9), wanted)).toThrow(Error);
  });

  it('rejects a sustained out-of-band tone even when the wanted tone carries about 96% of the power (H2 only)', () => {
    // A -14 dB sine has about 4% of the wanted tone's power, leaving H1
    // satisfied while exceeding the proposed off-band ceiling of -20 dB.
    expect(() => check(tone(wanted, 220, -14), wanted)).toThrow(Error);
  });

  it.each([wanted, other])('accepts a clean %i Hz tab tone', hz => {
    expect(() => check(tone(hz), hz)).not.toThrow();
  });

  it('accepts a weak out-of-band component with brief low-purity PCM, within the observed good envelope', () => {
    // Synthetic, not a recording. The original receiver data had brief
    // low-purity pieces and much cleaner sustained audio. Exercise both in
    // one signal: a -25 dB residual plus one 20 ms contaminated piece.
    const good = tone(wanted, 220, -25);
    const burst = toneWithNoise(0.60);
    const start = rate / 5;
    expect(() => check(frame => frame >= start && frame < start + piece ? burst(frame) : good(frame), wanted)).not.toThrow();
  });
});

it.each([
  [44_100, 440], [44_100, 880], [48_000, 440], [48_000, 880],
])('accepts one 200 ms disturbance at ten times the tone RMS (%i samples/s, %i Hz)', (sampleRate, hz) => {
  const noise = whiteNoise();
  const tonePeak = 0.06; // Keep the tenfold noise within the receiver PCM range.
  const noisePeak = 10 * tonePeak * Math.sqrt(3 / 2); // Uniform noise vs sine RMS.
  // Use the same +270 to +470 ms interval as the earlier disturbance probe,
  // after onset and before the command deadline.
  const samples = Float32Array.from({ length: sampleRate * 3 }, (_, frame) =>
    frame >= 0.270 * sampleRate && frame < 0.470 * sampleRate
      ? noisePeak * noise() : tonePeak * Math.sin(2 * Math.PI * hz * frame / sampleRate));
  expect(() => checkReturn(samples, sampleRate, hz)).not.toThrow();
});
