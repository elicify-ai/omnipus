// Diagnostic branch only: the exact stream is still passed on unchanged.
let lvPitchLocalTrack = 0;
function lvPitchCaptureEvent(event, command, tabId) {
  const emit = window.__lvPitchEmit;
  if (typeof emit !== "function") return;
  const monoMs=performance.now();
  emit(JSON.stringify({event,target:command.target_id,generation:Number(command.capture_generation),chromeTab:tabId,
    epochMs:performance.timeOrigin+monoMs,monoMs}));
}
function lvPitchObserveCapture(stream, command, tabId) {
  const emit = window.__lvPitchEmit;
  if (typeof emit !== "function") return;
  const track = stream.getAudioTracks()[0];
  if (!track) return;
  const ac = new AudioContext(), node = ac.createMediaStreamSource(new MediaStream([track]));
  const meter = ac.createAnalyser(), mute = ac.createGain();
  meter.fftSize = 2048;
  mute.gain.value = 0;
  node.connect(meter).connect(mute).connect(ac.destination);
  void ac.resume().catch(() => emit(JSON.stringify({event: "probe-error"})));
  const wave = new Float32Array(meter.fftSize), localTrack = ++lvPitchLocalTrack;
  const timer = setInterval(() => {
    // Calling stop() on a local track does not guarantee an ended event.
    if (track.readyState === "ended") {
      clearInterval(timer);
      void ac.close();
      return;
    }
    meter.getFloatTimeDomainData(wave);
    let power = 0, first = null, last = null, n = 0;
    for (let i = 0; i < wave.length; i++) {
      power += wave[i] ** 2;
      if (i && wave[i-1] <= 0 && wave[i] > 0) {
        const x = i - 1 - wave[i-1] / (wave[i] - wave[i-1]);
        first ??= x;
        last = x;
        n++;
      }
    }
    const monoMs = performance.now(), output = ac.getOutputTimestamp?.(), rms = Math.sqrt(power / wave.length);
    emit(JSON.stringify({event: "pcm", target: command.target_id, generation: Number(command.capture_generation), chromeTab: tabId, localTrack,
      epochMs: performance.timeOrigin + monoMs, monoMs, contextMs: ac.currentTime * 1000, sampleRate: ac.sampleRate,
      baseLatency: ac.baseLatency ?? null, outputLatency: ac.outputLatency ?? null,
      outputContextMs: output?.contextTime == null ? null : output.contextTime * 1000,
      outputMonoMs: output?.performanceTime ?? null, trackRate: track.getSettings().sampleRate ?? null,
      rms, hz: rms >= .01 && n >= 4 ? ac.sampleRate * (n-1) / (last-first) : null, state: ac.state, muted: track.muted}));
  }, 100);
}
