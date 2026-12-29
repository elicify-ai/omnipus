/* global AudioWorkletNode, document, performance */
// Installed only in the S9 opening fixture. The audible oscillator remains
// connected directly to the destination; this tap plays no additional audio.
export default async (audioCtx, osc, gain, workletPath) => {
  await audioCtx.audioWorklet.addModule(workletPath);
  const tap = new AudioWorkletNode(audioCtx, 'live-sound-source-onset');
  gain.connect(tap).connect(audioCtx.destination);
  tap.port.onmessage = ({ data: sampleAt }) => {
    // Translate the measured source render sample (not message delivery) to
    // the same machine's epoch clock, at audio render-quantum precision.
    const epochMs = Math.round(performance.timeOrigin + performance.now() + 1_000 * (sampleAt - audioCtx.currentTime));
    const low = epochMs >>> 0;
    const marker = document.createElement('canvas');
    marker.width = marker.height = 8;
    marker.style.cssText = 'position:fixed;right:4%;bottom:4%;width:24%;height:24%;image-rendering:pixelated;pointer-events:none';
    const ctx = marker.getContext('2d');
    // Two copies with opposite polarity; a decoder must recover both.
    for (let i = 0; i < 64; ++i) {
      ctx.fillStyle = Boolean((low >>> (i % 32)) & 1) !== (i >= 32) ? '#fff' : '#000';
      ctx.fillRect(i % 8, i >> 3, 1, 1);
    }
    document.body.append(marker);
    gain.disconnect(tap);
    tap.disconnect();
  };
  osc.start();
}
