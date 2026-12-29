async (video, emit) => {
  const now = () => performance.timeOrigin + performance.now();
  const ac = new AudioContext();
  await ac.audioWorklet.addModule('/_lv_pitch_worklet.js');
  const worklet = new AudioWorkletNode(ac, 'lv-pitch-worklet', {numberOfInputs:2, numberOfOutputs:1, outputChannelCount:[1]});
  worklet.connect(ac.destination);
  const meter = ac.createAnalyser(), reference = ac.createOscillator(), gain = ac.createGain();
  meter.fftSize = 2048;
  meter.connect(worklet, 0, 0);
  gain.gain.value = .2;
  reference.frequency.value = 997;
  reference.connect(gain).connect(worklet, 0, 1);
  reference.start();
  await ac.resume();
  const wave = new Float32Array(meter.fftSize);
  let track, source, windows = [], inFlight = false, picture, frameCallback;
  let frameCount=0, motionChanges=0, lastMotionColor=null;
  let audioOutputs=null;
  try {
    const devices=await navigator.mediaDevices.enumerateDevices();
    const out=devices.filter(x=>x.kind==='audiooutput');
    audioOutputs={count:out.length,defaultAdvertised:out.some(x=>x.deviceId==='default'),labelsAvailable:out.some(x=>!!x.label)};
  } catch { audioOutputs=null; }
  const cv = document.createElement('canvas');
  cv.width = cv.height = 1;
  const pixel = cv.getContext('2d', {willReadFrequently:true});
  const frame = () => {
    if (video.readyState >= 2 && video.videoWidth) {
      frameCount++;
      pixel.drawImage(video,video.videoWidth*.2,video.videoHeight*.22,1,1,0,0,1,1);
      const sample=[...pixel.getImageData(0,0,1,1).data].slice(0,3);
      if(lastMotionColor&&sample.some((v,i)=>Math.abs(v-lastMotionColor[i])>=12)){motionChanges++;lastMotionColor=sample;}
      lastMotionColor??=sample;
      pixel.drawImage(video,video.videoWidth*.2,video.videoHeight*.75,1,1,0,0,1,1);
      const [r,g,b] = pixel.getImageData(0,0,1,1).data;
      const next = b>r+80 && b>g+80 ? 'B' : r>g+80 && b>g+80 ? 'Q' :
        g>r+80 && g>b+80 || [r,g,b].every(v=>Math.abs(v-34)<14) ? 'A' : null;
      if (next !== picture) { picture = next; void emit({station:'picture',epochMs:now(),picture}); }
    }
    frameCallback = video.requestVideoFrameCallback(frame);
  };
  frame();
  const updateTrack = () => {
    const next = video.srcObject?.getAudioTracks()[0];
    if (next === track) return;
    source?.disconnect();
    track = next;
    source = track ? ac.createMediaStreamSource(new MediaStream([track])) : undefined;
    source?.connect(meter);
  };
  const trackTimer = setInterval(updateTrack, 8);
  updateTrack();
  worklet.port.onmessage = ({data}) => {
    const endCtxMs = (data.frame + data.length)*1000/ac.sampleRate;
    const emitMs = now(), contextMs = ac.currentTime*1000;
    windows.push({...data,epochMs:emitMs-contextMs+endCtxMs,emitMs,contextMs,endCtxMs});
    if (windows.length > 2000) windows.shift();
  };
  // Independent estimator: first high normalized autocorrelation peak, not crossings.
  const lagHz = () => {
    meter.getFloatTimeDomainData(wave);
    let power = 0;
    for (const x of wave) power += x*x;
    const rms = Math.sqrt(power/wave.length);
    if (rms < .01) return {rms,hz:null,correlation:null};
    const f = [], low = Math.floor(ac.sampleRate/1030), high = Math.ceil(ac.sampleRate/360);
    for (let lag=low-1; lag<=high+1; lag++) {
      let ab=0, aa=0, bb=0;
      for (let i=0; i<wave.length-high-1; i+=2) {
        const a=wave[i], b=wave[i+lag]; ab+=a*b; aa+=a*a; bb+=b*b;
      }
      f[lag] = aa*bb ? ab/Math.sqrt(aa*bb) : 0;
    }
    for (let j=low; j<=high; j++) if (f[j]>.95 && f[j]>f[j-1] && f[j]>=f[j+1]) {
      const d = .5*(f[j-1]-f[j+1])/(f[j-1]-2*f[j]+f[j+1]);
      return {rms,hz:ac.sampleRate/(j+d),correlation:f[j]};
    }
    return {rms,hz:null,correlation:null};
  };
  const keys=['packetsReceived','packetsLost','concealedSamples','silentConcealedSamples','concealmentEvents',
    'insertedSamplesForDeceleration','removedSamplesForAcceleration','totalSamplesReceived','totalSamplesDuration',
    'jitterBufferEmittedCount','jitterBufferDelay','jitterBufferTargetDelay','jitterBufferMinimumDelay','jitter',
    'estimatedPlayoutTimestamp','audioLevel','totalAudioEnergy'];
  async function flush() {
    if (inFlight) return;
    inFlight=true;
    const batch = windows;
    windows=[];
    const epochMs=now(), monoMs=performance.now(), contextMs=ac.currentTime*1000, output=ac.getOutputTimestamp?.(), trackAt=track;
    const base={station:'listener',epochMs,monoMs,contextMs,sampleRate:ac.sampleRate,baseLatency:ac.baseLatency,
      outputLatency:ac.outputLatency??null,outputMonoMs:output?.performanceTime??null,outputContextMs:output?.contextTime==null?null:output.contextTime*1000,
      sink:typeof ac.sinkId==='object'?ac.sinkId.type==='none'?'none':'other':ac.sinkId===''?'default':ac.sinkId===undefined?'unknown':'other',
      trackRate:track?.getSettings().sampleRate??null, windows:batch, analyser:lagHz(), picture, contextState:ac.state,
      audioOutputs,frameCount,motionChanges,mediaMuted:video.muted,play:!!track && !video.muted && !video.paused && track.readyState==='live'};
    async function statsFor(mediaTrack,kind) {
      if(!mediaTrack)return null;
      try {
        const pairs=(window.lvPitchPeers??[]).flatMap((pc,i)=>pc.getReceivers().filter(r=>r.track===mediaTrack).map(r=>[i,r]));
        if(pairs.length!==1)return null;
        const [peer,receiver]=pairs[0], stats=await receiver.getStats();
        const reports=[...stats.values()].filter(r=>r.type==='inbound-rtp'&&(r.kind??r.mediaType)===kind);
        if(reports.length!==1)return null;
        const r=reports[0];
        return {peer,reportId:r.id,ssrc:r.ssrc,timestamp:r.timestamp,
          ...Object.fromEntries([...keys,'framesDecoded','framesDropped','freezeCount'].map(k=>[k, Number.isFinite(r[k]) ? r[k] : null]))};
      } catch { return null; }
    }
    const [native,nativePicture]=await Promise.all([statsFor(trackAt,'audio'),statsFor(video.srcObject?.getVideoTracks()[0],'video')]);
    try { await emit({...base,native,nativePicture,emitMs:now()}); }
    finally { inFlight=false; }
  }
  const ticker=setInterval(()=>{void flush();},100);
  return async () => {
    clearInterval(ticker); clearInterval(trackTimer); video.cancelVideoFrameCallback(frameCallback);
    await flush(); source?.disconnect(); reference.stop(); await ac.close();
  };
}
