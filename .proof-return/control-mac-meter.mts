export function measureToneWindow(samples: Float32Array, sampleRate: number, oldHz: number, newHz: number) {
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
  const [old, next] = power.map(({ re, im }) => 2 * Math.hypot(re, im) / weightSum);
  const rms = Math.sqrt(energy / samples.length);
  const frequency = crossings.length >= 3
    ? (crossings.length - 1) * sampleRate / (crossings.at(-1)! - crossings[0]) : null;
  const separationDb = 20 * Math.log10(Math.max(next, 1e-10) / Math.max(old, 1e-10));
  // Match the existing steady-state test's one-bin frequency accuracy,
  // broadband level floor, and 20 dB isolation; sample duration is independent.
  const oneBinHz = sampleRate / 16_384;
  let signal = 'noise';
  if (rms < 0.01) signal = 'silence';
  else if (old >= 0.02 && next >= 0.02 && Math.abs(separationDb) < 20) signal = 'mixed';
  else if (frequency !== null && next >= 0.02 && separationDb >= 20 && Math.abs(frequency - newHz) < 25) {
    signal = Math.abs(frequency - newHz) <= oneBinHz ? 'new' : 'new-stretched';
  } else if (frequency !== null && old >= 0.02 && separationDb <= -20 && Math.abs(frequency - oldHz) < 25) {
    signal = Math.abs(frequency - oldHz) <= oneBinHz ? 'old' : 'old-stretched';
  }
  return { signal, frequency, rms, old, next, separationDb };
}


