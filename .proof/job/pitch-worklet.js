// Round-9-style contiguous PCM, measured by zero crossings. No PCM goes to disk.
function pitchPCM(samples, rate) {
  let energy = 0, first = null, last = null, shortest = Infinity, longest = 0, crossings = 0, quiet = 0;
  for (let i = 0; i < samples.length; i++) {
    const v = samples[i];
    energy += v*v;
    if (Math.abs(v) <= 0.0001) quiet++;
    if (!i || v <= 0 || samples[i-1] > 0) continue;
    const x = i-1-samples[i-1]/(v-samples[i-1]);
    first ??= x;
    if (last !== null) { shortest = Math.min(shortest,x-last); longest = Math.max(longest,x-last); }
    last = x;
    crossings++;
  }
  const rms = Math.sqrt(energy/samples.length);
  return {rms, hz:rms>=.01 && crossings>=4 && longest<=1.09*shortest ? rate*(crossings-1)/(last-first) : null,
    quietFraction:quiet/samples.length};
}

class LVPitchWorklet extends AudioWorkletProcessor {
  constructor() {
    super();
    this.wave = new Float32Array(Math.round(sampleRate / 50));
    this.cal = new Float32Array(this.wave.length);
    this.count = 0;
    this.empty = 0;
  }
  process(inputs, outputs) {
    const remote = inputs[0]?.[0], ref = inputs[1]?.[0];
    const size = outputs[0][0].length;
    for (let i = 0; i < size; i++) {
      if (!this.count) this.frame = currentFrame+i;
      if (!remote) this.empty++;
      this.wave[this.count] = remote?.[i] ?? 0;
      this.cal[this.count] = ref?.[i] ?? 0;
      if (++this.count === this.wave.length) {
        this.port.postMessage({frame:this.frame, length:this.count, empty:this.empty, ...pitchPCM(this.wave,sampleRate),
          ref:pitchPCM(this.cal,sampleRate)});
        this.count = this.empty = 0;
      }
    }
    return true; // Output remains the browser-provided zero buffer, never the input.
  }
}
registerProcessor('lv-pitch-worklet', LVPitchWorklet);
