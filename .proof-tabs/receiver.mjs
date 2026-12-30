// Serialized by Playwright into the stock viewer. No dependency on Node/browser globals from the caller.
export async function installTabsReceiver(element, workletPath) {
  const video=element;
  const ac=new AudioContext();
  await ac.audioWorklet.addModule(new URL(workletPath, location.origin).href);
  const node=new AudioWorkletNode(ac,'live-sound-pcm-observer');
  node.connect(ac.destination); // output is left silent by the existing worklet
  const canvas=document.createElement('canvas'); canvas.width=210; canvas.height=175;
  const ctx=canvas.getContext('2d',{willReadFrequently:true});
  if (!ctx) throw Error('diagnostic canvas unavailable');
  let track=null, input=null;
  const attach=()=>{
    const next=video.srcObject?.getAudioTracks()[0] ?? null;
    if (next===track) return;
    input?.disconnect();
    track=next;
    input=track ? ac.createMediaStreamSource(new MediaStream([track])) : null;
    input?.connect(node);
  };
  attach();
  const bindTimer=setInterval(attach,80);
  let frame=0, frameAt=0;
  const receiveFrame=()=>{ frame++; frameAt=performance.now(); frameHandle=video.requestVideoFrameCallback(receiveFrame); };
  let frameHandle=video.requestVideoFrameCallback(receiveFrame);
  const bank=[];
  node.port.onmessage=({data})=>{
    if (bank.length>=200) bank.shift();
    bank.push({...data, live:track?.readyState==='live' && track.enabled && !track.muted});
  };
  const size=Math.round(ac.sampleRate*.020);
  const inspect=()=>{
    if (!video.videoWidth || !video.videoHeight || video.readyState<2) return null;
    ctx.drawImage(video,0,video.videoHeight*.08,video.videoWidth,video.videoHeight*.92,0,0,210,175);
    const rgb=ctx.getImageData(0,0,210,175).data;
    const word=(y,n)=>{
      const p=Array.from({length:n+2},(_,i)=>{
        const x=Math.floor(210*(i+.5)/(n+2));
        const j=(Math.floor(y/4)*210+x)*4;
        return [rgb[j],rgb[j+1],rgb[j+2]];
      });
      if (!(p[0][2]>p[0][0]+65 && p.at(-1)[0]>p.at(-1)[1]+75 && p.at(-1)[2]>p.at(-1)[1]+55)) return null;
      let out=0;
      for(let i=1;i<=n;i++) {
        if (p[i].every(v=>v>145)) out |= 1<<(i-1);
        else if (!p[i].every(v=>v<80)) return null;
      }
      return out;
    };
    const p=word(130,8);
    const audit=[243,313,383,453,523,593,663].map(y=>word(y,5));
    return p===null ? null : {ordinal:p&31, state:p>>5, frame, frameAgeMs:performance.now()-frameAt,
      audit:audit.every(n=>n!==null)?{responded:audit[0],playing:audit[1],paused:audit[2],running:audit[3],
        suspended:audit[4],pending:audit[5],error:audit[6]}:null};
  };
  const read=(mark)=>{
    const candidates=bank.filter(w=>w.start >= mark.sample);
    if(candidates.length<60) return null;
    const windows=candidates.slice(-60);
    let total=0, peak=0, voiced=0;
    const freqs=[];
    let valid=0, frames=0;
    for (let j=0;j<windows.length;j++) {
      const w=windows[j];
      if(w.empty || !w.live || w.samples.length!==size || (j && w.start!==windows[j-1].start+size)) continue;
      let power=0, crossings=0;
      for(let i=0;i<w.samples.length;i++) {
        const v=w.samples[i];
        power+=v*v;
        if(i && v>=0 && w.samples[i-1]<0) crossings++;
      }
      if(!Number.isFinite(power)) continue;
      const rms=Math.sqrt(power/size);
      if(rms>=0.01){ voiced++; freqs.push(crossings*ac.sampleRate/size); }
      total+=power; peak=Math.max(peak,rms); frames+=size; valid++;
    }
    freqs.sort((a,b)=>a-b);
    const picture=inspect();
    return {rms:frames ? Math.sqrt(total/frames) : null, peak_rms:frames ? peak : null,
      frequency_hz:freqs.length ? freqs[Math.floor(freqs.length/2)] : null,
      voiced_windows:voiced, valid_windows:valid, expected_windows:60, sample_rate:ac.sampleRate,
      fresh_picture:picture?.ordinal===mark.ordinal && picture.frame>mark.frame && picture.frameAgeMs<=1500,
      viewer_unmuted:!video.muted && video.volume>0, source_state:picture?.state ?? null};
  };
  video.limitTabs={inspect,read,mark:ordinal=>({sample:Math.ceil(ac.currentTime*ac.sampleRate),frame,ordinal}),
    close:async()=>{clearInterval(bindTimer); video.cancelVideoFrameCallback(frameHandle); input?.disconnect(); node.disconnect(); await ac.close();}};
  await ac.resume();
  if(ac.state!=='running') throw Error('viewer audio clock not running');
}

// A loud unrelated or stale tone is not evidence that the new tab is audible.
export function classify(sample, hz) {
  if (!sample || !sample.fresh_picture || !sample.viewer_unmuted ||
      sample.expected_windows!==60 || sample.valid_windows!==60 ||
      !Number.isFinite(sample.rms) || !Number.isFinite(sample.peak_rms)) return 'unmeasurable';
  if (sample.peak_rms < 0.00001) return 'silent';
  if (sample.rms >= 0.01 && sample.voiced_windows>=12 && Number.isFinite(sample.frequency_hz) &&
      Math.abs(sample.frequency_hz-hz)<=hz*.18) return 'audible';
  if (sample.rms < 0.01) return 'faint';
  return 'other_audio';
}

export const sourceHz = ordinal => [330,660,1320][ordinal%3];
