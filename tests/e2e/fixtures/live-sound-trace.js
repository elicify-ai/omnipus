// Browser-side test instrument shared by the Chrome and Playwright cases.
// A video frame and each *complete* audio window use the same AudioContext
// clock. A window that straddles a presentation boundary cannot prove ordering.
/* global AudioContext, MediaStream, document, setInterval, clearInterval */
// Evaluating this file as an expression returns the browser probe factory.
(() => async (video, classify, oldHz, newHz, existingContext) => {
  const ac = existingContext ?? new AudioContext();
  await ac.resume();
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 1;
  const pixel = canvas.getContext('2d', { willReadFrequently: true });
  const fft = ac.createAnalyser(), silent = ac.createGain();
  fft.fftSize = 2048;
  const buffer = new Float32Array(fft.fftSize);
  silent.gain.value = 0;
  fft.connect(silent).connect(ac.destination);
  const span = buffer.length / ac.sampleRate;
  const frames = [], windows = [];
  let frameID, input, previousTrack;
  const probe = classify === 'probe' || classify === 'probe-start';
  const samplePosition = probe ? [0.2, 0.75] : [0.5, 0.5];
  const startPage = classify === 'probe-start' ? document.createElement('canvas') : null;
  if (startPage) { startPage.width = 160; startPage.height = 96; }
  const startPixels = startPage?.getContext('2d', { willReadFrequently: true });
  const showsStartPage = (r, g, b) => {
    if (!startPixels || Math.max(r, g, b) > 19) return false;
    // The gateway's new-tab page has a #0a0a0b background and a #d4af37
    // mark/button. Require the foreground too: a black decoder frame is not B.
    startPixels.drawImage(video, 0, 0, startPage.width, startPage.height);
    const { data } = startPixels.getImageData(0, 0, startPage.width, startPage.height);
    let gold = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (Math.abs(data[i] - 212) <= 24 && Math.abs(data[i + 1] - 175) <= 24 && Math.abs(data[i + 2] - 55) <= 24) ++gold;
    }
    return gold >= 4; // multiple thumbnail pixels, not one compression artifact
  };
  const recordPicture = () => {
    const [x, y] = samplePosition;
    pixel.drawImage(video, video.videoWidth * x, video.videoHeight * y, 1, 1, 0, 0, 1, 1);
    const [r, g, b] = pixel.getImageData(0, 0, 1, 1).data;
    const picture = Math.min(r, g, b) > 220 ? 'blank' : showsStartPage(r, g, b) ? 'start' : probe
      ? b > r + 80 && b > g + 80 ? 880 : g > r + 80 && g > b + 80 || Math.max(...[r,g,b].map(c => Math.abs(c-34))) < 14 ? 440 : 0
      : r > b + 80 ? 440 : b > r + 80 ? 880 : 0;
    frames.push({ at: ac.currentTime, picture });
  };
  // The old page can be static. Record the already-decoded picture for the
  // positive control, then record new presentation only via frame callbacks.
  if (video.readyState >= 2 && video.videoWidth > 0) recordPicture();
  const present = () => {
    recordPicture();
    frameID = video.requestVideoFrameCallback(present);
  };
  frameID = video.requestVideoFrameCallback(present);
  function level(hz) {
    let c = 0, s = 0;
    for (let i = 0; i < buffer.length; ++i) {
      const a = 2 * Math.PI * hz * i / ac.sampleRate;
      c += buffer[i] * Math.cos(a); s += buffer[i] * Math.sin(a);
    }
    return 2 * Math.hypot(c,s) / buffer.length;
  }
  const sample = setInterval(() => {
    const track = video.srcObject?.getAudioTracks()[0];
    if (track !== previousTrack) {
      input?.disconnect();
      input = track ? ac.createMediaStreamSource(new MediaStream([track])) : undefined;
      input?.connect(fft); previousTrack = track;
    }
    const end = ac.currentTime;
    fft.getFloatTimeDomainData(buffer);
    const old = level(oldHz), next = level(newHz);
    let energy = 0;
    for (const sample of buffer) energy += sample * sample;
    const rms = Math.sqrt(energy / buffer.length);
    windows.push({ start:end-span, end, old, next, rms, hasTrack: Boolean(track) });
  }, 16);
  let marker, newBeforeMarker = false;
  const tone = n => n >= 0.02; // 8–10% of the generated steady-state peak
  const isDeparture = picture => picture === 'start' || picture === 'blank' || picture === newHz;
  const ms = seconds => Math.round(seconds * 1e9) / 1e6;
  // A 42.7 ms window counts tone at about a tenth of full level, so allow 5 ms at a clean edge.
  const newToneLeadMs = (complete, first, pictureAt) => {
    if (first < 0) return 0;
    const clean = complete.slice(0, first).findLast(w => !tone(w.next));
    return clean ? ms(pictureAt - clean.end + 0.005) : ms(pictureAt - complete[first].start);
  };
  const summarize = () => {
    const after = frames.filter(f => f.at >= marker);
    const classifiedDeparture = after.findIndex(f => isDeparture(f.picture));
    const departed = after[classifiedDeparture]?.at;
    const replacement = after.find(f => f.picture === newHz)?.at;
    const marked = windows.filter(w => w.start >= marker);
    const next = marked.filter(w => tone(w.next));
    // Count from the frame after the last old picture, including unknown frames before a classified departure.
    const lastOldFrame = after.findLastIndex((f, i) => (classifiedDeparture < 0 || i < classifiedDeparture) && f.picture === oldHz);
    const tailAt = after[lastOldFrame + 1]?.at;
    const afterTailStart = tailAt === undefined ? [] : marked.filter(w => w.start >= tailAt);
    const beforeReplacement = replacement === undefined ? [] : marked.filter(w => w.end <= replacement);
    const lastOld = afterTailStart.findLastIndex(w => tone(w.old));
    const firstNew = beforeReplacement.findIndex(w => tone(w.next));
    const followingClean = lastOld < 0 ? undefined : afterTailStart.slice(lastOld + 1).find(w => !tone(w.old));
    const oldLastWindowEndMs = lastOld < 0 ? 0 : ms(afterTailStart[lastOld].end - tailAt);
    const oldUntilMs = followingClean ? ms(followingClean.start - tailAt + 0.005) : oldLastWindowEndMs;
    // An onset already heard at the mark is outside the measurement.
    const newFirstWindowStartMs = newBeforeMarker ? -1 : firstNew < 0 ? 0 : ms(replacement - beforeReplacement[firstNew].start);
    const newFromMs = newBeforeMarker ? -1 : newToneLeadMs(beforeReplacement, firstNew, replacement);
    // Use only the uninterrupted old picture at the mark. An unclassified
    // frame before white/blue cannot tell us when the old picture left.
    const oldAtMark = frames.findLast(f => f.at <= marker)?.picture === oldHz;
    const firstNonOld = after.find(f => f.picture !== oldHz);
    const oldLeaves = oldAtMark && firstNonOld && isDeparture(firstNonOld.picture) ? firstNonOld.at : undefined;
    const overOld = oldLeaves === undefined ? [] : marked.filter(w => w.end <= oldLeaves);
    const newLeadOverOldPictureMs = newBeforeMarker ? -1 : newToneLeadMs(overOld, overOld.findIndex(w => tone(w.next)), oldLeaves);
    const onNew = replacement === undefined ? [] : windows.filter(w => w.start >= replacement);
    const peakRms = samples => samples.reduce((peak, w) => Math.max(peak, w.rms), 0);
    const spanMs = samples => samples.length ? 1_000 * (samples.at(-1).end - samples[0].start) : 0;
    // Only a *change of picture* ends a run. Repeated presentations of the
    // same flat color must not split an audio window or hide early sound.
    const runs = frames.filter((frame, i) => i === 0 || frames[i - 1].picture !== frame.picture);
    let run = -1;
    let newOnOld = 0, newOnBlank = 0, newOnPainted = 0, newOnUnknown = 0, newAcrossPictureChange = 0;
    for (const w of next) {
      while (run + 1 < runs.length && runs[run + 1].at <= w.start) ++run;
      if (runs[run + 1]?.at < w.end) {
        ++newAcrossPictureChange;
        continue;
      }
      const picture = runs[run]?.picture;
      if (picture === oldHz) ++newOnOld;
      else if (picture === 'blank' || picture === 'start') ++newOnBlank;
      else if (picture === newHz) ++newOnPainted;
      else ++newOnUnknown;
    }
    return {
      newOnOld, newOnBlank, newOnPainted, newOnUnknown, newAcrossPictureChange,
      oldControl: windows.filter(w => w.end <= (marker ?? Infinity) && tone(w.old)).length,
      oldPicture: frames.some(f => f.at <= (marker ?? Infinity) && f.picture === oldHz),
      newPicture: replacement !== undefined,
      blankPicture: after.some(f => f.picture === 'blank'),
      startPicture: after.some(f => f.picture === 'start'),
      oldAfterNew: marked.filter(w => w.start >= departed && tone(w.old)).length,
      newBeforeMarker,
      newBeforePicture: next.filter(w => replacement === undefined || w.end <= replacement).length,
      oldLastWindowEndMs, oldUntilMs, newFirstWindowStartMs, newFromMs, newLeadOverOldPictureMs,
      newAfterPicture: next.filter(w => replacement !== undefined && w.start >= replacement).length,
      newWindows: windows.filter(w => tone(w.next)).length,
      quietWindows: windows.filter(w => !tone(w.old) && !tone(w.next)).length,
      markedOld: marked.filter(w => tone(w.old)).length,
      markedNew: next.length,
      markedQuiet: marked.filter(w => !tone(w.old) && !tone(w.next)).length,
      markedWindows: marked.length,
      markedTrackWindows: marked.filter(w => w.hasTrack).length,
      markedPeakRms: peakRms(marked),
      markedSpanMs: spanMs(marked),
      onNewPeakRms: peakRms(onNew),
      onNewLoud: onNew.filter(w => w.rms >= 0.001).slice(0, 20).map(w => [ms(w.start - replacement), ms(w.end - replacement), w.rms, w.old, w.next].map(n => Math.round(n * 1e5) / 1e5)),
      aroundNew: windows.filter(w => replacement !== undefined && w.end >= replacement - 0.1 && w.start <= replacement + 0.05).map(w => [ms(w.start - replacement), w.rms].map(n => Math.round(n * 1e4) / 1e4)),
      framesAround: frames.filter(f => replacement !== undefined && Math.abs(f.at - replacement) < 0.3).map(f => [ms(f.at - replacement), f.picture]),
      onNewSpanMs: spanMs(onNew),
      onNewWindows: onNew.length,
      onNewTrackWindows: onNew.filter(w => w.hasTrack).length,
      onNewQuietWindows: onNew.filter(w => !tone(w.old) && !tone(w.next)).length,
    };
  };
  return {
    mark: () => {
      marker = ac.currentTime;
      // A complete earlier window or a sample taken now cannot contain post-action audio.
      newBeforeMarker = windows.some(w => w.end <= marker && tone(w.next));
      fft.getFloatTimeDomainData(buffer);
      newBeforeMarker ||= tone(level(newHz));
    },
    summary: summarize,
    finish: async () => {
      clearInterval(sample); video.cancelVideoFrameCallback(frameID);
      input?.disconnect(); fft.disconnect(); silent.disconnect();
      if (!existingContext) await ac.close();
      return summarize();
    },
  };
})()
