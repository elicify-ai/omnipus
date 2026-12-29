// Diagnostic only. Attach to the audio track actually fed to the live video;
// do not substitute a receiver, alter the track, or unmute it from the test.
async (video, emit) => {
  const ac = new AudioContext(), fft = ac.createAnalyser(), sink = ac.createGain();
  fft.fftSize = 1024;
  sink.gain.value = 0;
  fft.connect(sink).connect(ac.destination);
  await ac.resume();
  const td = new Float32Array(fft.fftSize);
  const pixel = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  const thumb = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  pixel.canvas.width = pixel.canvas.height = 1;
  thumb.canvas.width = 160;
  thumb.canvas.height = 96;
  const now = () => performance.timeOrigin + performance.now();
  let frameHandle, picture, input, lastTrack, pcm = [];
  let first = true;
  const paint = metadata => {
    if (!video.videoWidth || !video.videoHeight || video.readyState < 2) return;
    pixel.drawImage(video, video.videoWidth * 0.2, video.videoHeight * 0.75, 1, 1, 0, 0, 1, 1);
    const [r, g, b] = pixel.getImageData(0, 0, 1, 1).data;
    let next = b > r + 80 && b > g + 80 ? 880 : g > r + 80 && g > b + 80 ||
      Math.max(...[r, g, b].map(c => Math.abs(c - 34))) < 14 ? 440 : 0;
    if (Math.max(r, g, b) <= 19) {
      thumb.drawImage(video, 0, 0, thumb.canvas.width, thumb.canvas.height);
      const { data } = thumb.getImageData(0, 0, thumb.canvas.width, thumb.canvas.height);
      let gold = 0;
      for (let i = 0; i < data.length; i += 4) {
        if (Math.abs(data[i] - 212) <= 24 && Math.abs(data[i + 1] - 175) <= 24 && Math.abs(data[i + 2] - 55) <= 24) ++gold;
      }
      if (gold >= 4) next = 'start';
    }
    if (first || next !== picture) {
      first = false;
      picture = next;
      void emit({ station: 'picture', epochMs: now(), picture, presentedFrames: metadata?.presentedFrames??null,
        rtpTimestamp: metadata?.rtpTimestamp??null, pictureWidth:video.videoWidth,pictureHeight:video.videoHeight });
    }
  };
  const onFrame = (_,metadata) => {
    paint(metadata);
    frameHandle = video.requestVideoFrameCallback(onFrame);
  };
  onFrame();
  let previousClock = -1, clockOrigin = null, previousPcmAt = null, skippedStats = 0;
  const clockRead = () => {
    const mono = performance.now(), clock = ac.currentTime * 1000;
    clockOrigin ??= mono - clock;
    const output = ac.getOutputTimestamp?.();
    return { monoMs:mono, contextMs:clock, relativeClockLagMs:mono-clock-clockOrigin,
      deviceContextMs:Number.isFinite(output?.contextTime) ? output.contextTime*1000 : null,
      deviceMonoMs:Number.isFinite(output?.performanceTime) ? output.performanceTime : null };
  };
  const sampleSignal = setInterval(() => {
    const track = video.srcObject?.getAudioTracks()[0];
    if (track !== lastTrack) {
      input?.disconnect();
      input = track ? ac.createMediaStreamSource(new MediaStream([track])) : undefined;
      input?.connect(fft);
      lastTrack = track;
    }
    if (ac.currentTime === previousClock) return;
    previousClock = ac.currentTime;
    fft.getFloatTimeDomainData(td);
    let power = 0, firstCross = null, lastCross = null, crossings = 0;
    for (let i = 0; i < td.length; i++) {
      power += td[i] * td[i];
      if (i > 0 && td[i - 1] <= 0 && td[i] > 0) {
        const crossing = i - 1 - td[i - 1] / (td[i] - td[i - 1]);
        firstCross ??= crossing;
        lastCross = crossing;
        crossings++;
      }
    }
    const spanMs = 1000 * td.length / ac.sampleRate;
    const epochMs = now();
    pcm.push({ epochMs, spanMs, picture, play: !!track && !video.muted && !video.paused && track.readyState === 'live',
      clock: clockRead(), timerGapMs:previousPcmAt===null?null:epochMs-previousPcmAt,
      rms: Math.sqrt(power / td.length), hz: crossings >= 4 ? ac.sampleRate * (crossings - 1) / (lastCross - firstCross) : null });
    previousPcmAt = epochMs;
  }, 20);
  const keys = ['bytesReceived', 'audioLevel', 'totalAudioEnergy', 'packetsReceived', 'packetsLost',
    'concealedSamples', 'silentConcealedSamples', 'concealmentEvents', 'insertedSamplesForDeceleration',
    'removedSamplesForAcceleration', 'totalSamplesReceived', 'jitterBufferEmittedCount',
    'jitterBufferDelay', 'jitterBufferTargetDelay', 'jitterBufferMinimumDelay', 'jitter'];
  let busy = false;
  async function flush() {
    if (busy) { skippedStats++; return; }
    busy = true;
    const windows = pcm;
    pcm = [];
    const epochMs = now(), track = video.srcObject?.getAudioTracks()[0];
    const find = t => {
      if (!t) return null;
      const matches = (window.__omnipusWebrtcDebug?.captured ?? []).flatMap(({ pc, pcIndex }) =>
        pc.getReceivers().filter(r => r.track === t).map(r => ({ r, pcIndex })));
      return matches.length === 1 ? matches[0] : null;
    };
    const attached = find(track), picturePeer = find(video.srcObject?.getVideoTracks()[0]);
    const epoch = { station: 'listener', epochMs, windows,
      rms: windows.length ? Math.max(...windows.map(w => w.rms)) : null,
      state: ac.state, currentTime: ac.currentTime, track: track?.id ?? null,
      trackMuted: track?.muted ?? null, readyState: track?.readyState ?? null,
      enabled: track?.enabled ?? null, mediaMuted: video.muted, paused: video.paused,
      clock:clockRead(), skippedStats, oldestPcmAgeMs:windows.length ? epochMs-windows[0].epochMs : null,
      peer: attached?.pcIndex ?? null, videoPeer:picturePeer?.pcIndex ?? null };
    const statsOf = async (attached, kind) => {
      if (!attached) return null;
      const reports = await attached.r.getStats();
      const inbound = [...reports.values()].filter(r => r.type === 'inbound-rtp' && (r.kind || r.mediaType) === kind);
      const row = inbound.length === 1 ? inbound[0] : null;
      return row ? {reportId:row.id,ssrc:row.ssrc,timestamp:row.timestamp,
        ...Object.fromEntries([...keys,'framesDecoded','framesDropped'].map(key => [key, row[key] ?? null]))} : null;
    };
    try {
      const [audio,pictureStats] = await Promise.all([statsOf(attached,'audio'),statsOf(picturePeer,'video')]);
      await emit({ ...epoch, ...audio, pictureStats, browserEmitMs:now() });
    } catch (error) {
      await emit({ ...epoch, error: String(error) });
    } finally { busy = false; }
  }
  const stats = setInterval(() => { void flush(); }, 100);
  return async () => {
    clearInterval(sampleSignal);
    clearInterval(stats);
    video.cancelVideoFrameCallback(frameHandle);
    await flush();
    input?.disconnect();
    fft.disconnect();
    sink.disconnect();
    await ac.close();
  };
};
