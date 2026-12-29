/* global AudioWorkletProcessor, currentFrame, sampleRate, registerProcessor */
// Test observer: exact consecutive 20 ms windows on the receiver's audio
// render clock. A frame belongs to exactly one window, even at 44.1 kHz.
class LiveSoundPcmObserver extends AudioWorkletProcessor {
  constructor() {
    super();
    this.samples = new Float32Array(Math.round(sampleRate * 0.020));
    this.offset = 0;
    this.empty = 0;
  }

  process(inputs, outputs) {
    const input = inputs[0][0];
    const output = outputs[0][0]; // Left silent: only the app plays the audio.
    for (let i = 0; i < output.length; ++i) {
      if (this.offset === 0) this.start = currentFrame + i;
      if (!input) ++this.empty;
      this.samples[this.offset++] = input?.[i] ?? 0;
      if (this.offset === this.samples.length) {
        this.port.postMessage({ start: this.start, samples: this.samples, empty: this.empty });
        this.offset = this.empty = 0;
      }
    }
    return true;
  }
}

registerProcessor('live-sound-pcm-observer', LiveSoundPcmObserver);
