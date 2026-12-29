
// Test-only appended driver, kept outside every production archive.
type Px = {epochMs:number; spanMs:number; play:boolean; hz:number|null; rms:number};
type SourceSample = {fixture:string; epochMs:number; state:string; currentTime:number|null; hz:number; actualHz:number|null; rms:number|null};
type Stats = {reportId?:string; [key:string]:unknown};
type ListenerSample = Stats & {station:string; epochMs:number; picture?:number|string; windows?:Px[]; pictureStats?:Stats; browserEmitMs?:number};
type Kind = 'switch'|'open';
const lvRun = process.env.LV_RUN!;
const label = {version:process.env.LV_VARIANT!,block:process.env.LV_BLOCK!};
const sourcePath = path.join(lvRun,'source.jsonl');
const saveLV = (row:object) => fs.appendFileSync(path.join(lvRun,'observations.jsonl'),JSON.stringify({...row,...label})+'\n');
const rmsFloor = .01;
const cleanLV = (w:Px,hz:number) => w.play && w.hz!==null && w.rms>=rmsFloor && Math.abs(w.hz-hz)<=3;
const waitLV = (ms:number) => new Promise(resolve=>setTimeout(resolve,ms));
const toneOn = (s:SourceSample,hz:number) => s.state==='running' && s.hz===hz && s.actualHz!==null &&
  Math.abs(s.actualHz-hz)<=3 && (s.rms??0)>=rmsFloor;
const sampleOrder = (rows:Px[]) => rows.sort((a,b)=>a.epochMs-b.epochMs);

function probeFixture(html:string,id:string,hz:number) {
  const marker='var audioCtx = null, osc = null, gain = null;';
  const wiring='osc.connect(gain).connect(audioCtx.destination);';
  if (!html.includes(marker)||!html.includes(wiring)||!html.match(/osc\.frequency\.value = (440|880);/)) throw Error('fixture anchors changed');
  return html.replace(/osc\.frequency\.value = (440|880);/,`osc.frequency.value = probeHz;`)
    .replace(marker,`${marker}
      var meter = null, wave = null, sequence = 0, applied = 0, pending = false, probeHz = ${hz};
      setInterval(async function() {
        if (pending) return;
        pending = true;
        try {
          var rms = null, actualHz = null;
          if (meter) {
            meter.getFloatTimeDomainData(wave);
            var power = 0, first = null, last = null, count = 0;
            for (var i=0; i<wave.length; ++i) {
              power += wave[i]*wave[i];
              if (i && wave[i-1]<=0 && wave[i]>0) {
                var crossing = i-1-wave[i-1]/(wave[i]-wave[i-1]);
                if (first===null) first=crossing;
                last=crossing; count++;
              }
            }
            rms=Math.sqrt(power/wave.length);
            if (count>=4) actualHz=audioCtx.sampleRate*(count-1)/(last-first);
          }
          var row = { fixture:${JSON.stringify(id)}, sequence:++sequence, epochMs:Date.now(),
            hz:probeHz, actualHz:actualHz, rms:rms, state:audioCtx ? audioCtx.state : 'none', currentTime:audioCtx ? audioCtx.currentTime : null,
            visibility:document.visibilityState, gain:gain ? gain.gain.value : null };
          var res = await fetch(new URL('lv-sample.json', location.href),{method:'POST',body:JSON.stringify(row),cache:'no-store'});
          if (!res.ok) throw Error('source sample rejected');
          var tune = await res.json();
          if (tune.hz !== null && tune.serial > applied && osc) {
            probeHz = tune.hz;
            osc.frequency.value = probeHz;
            applied = tune.serial;
          }
        } finally { pending = false; }
      },100);`)
    .replace(wiring,`${wiring}
      meter=audioCtx.createAnalyser(); meter.fftSize=1024; wave=new Float32Array(1024); gain.connect(meter);`);
}

class PairedSources {
  private at=0;
  private carry='';
  private readonly cache=new Map<string,SourceSample[]>();
  read(id:string) {
    const fd=fs.openSync(sourcePath,'r');
    try {
      const remaining=fs.fstatSync(fd).size-this.at;
      if (remaining<0) throw Error('source trace truncated');
      if (remaining) {
        const bytes=Buffer.alloc(remaining);
        this.at+=fs.readSync(fd,bytes,0,bytes.length,this.at);
        const lines=(this.carry+bytes).split('\n');
        this.carry=lines.pop()!;
        for (const line of lines) {
          const row=JSON.parse(line);
          if (row.station!=='source') continue;
          if (!this.cache.has(row.fixture)) this.cache.set(row.fixture,[]);
          this.cache.get(row.fixture)!.push(row);
        }
      }
    } finally { fs.closeSync(fd); }
    return this.cache.get(id)??[];
  }
}

function settledTone(windows:Px[],hz:number,after:number,length:number) {
  let first:number|null=null, prev:number|null=null, count=0;
  for (const w of windows) {
    if (!cleanLV(w,hz)||w.epochMs-w.spanMs<after) { first=prev=null;count=0;continue; }
    if (first===null || prev===null || w.epochMs-prev>50) { first=w.epochMs;count=0; }
    prev=w.epochMs;
    if (++count>=4&&prev-first>=length) return first;
  }
  return null;
}

function bufferDelta(rows:Stats[]) {
  const b=rows.at(-1), a=b&&rows.find(r=>r.reportId&&r.reportId===b.reportId);
  if (!a||!b) return null;
  const delta=(key:string) => typeof a[key]==='number'&&typeof b[key]==='number' ? (b[key] as number)-(a[key] as number):null;
  const emitted=delta('jitterBufferEmittedCount');
  if (emitted===null||emitted<=0) return null;
  const scaled=(key:string) => {const seconds=delta(key); return seconds===null?null:1000*seconds/emitted;};
  const targetMs=scaled('jitterBufferTargetDelay'), minMs=scaled('jitterBufferMinimumDelay');
  return {reportId:b.reportId, emitted, delayMs:scaled('jitterBufferDelay'),targetMs,minMs,
    outsideHoldMs:targetMs===null||minMs===null?null:targetMs-minMs,samples:delta('totalSamplesReceived'),
    sampleSpanMs:delta('timestamp'),lost:delta('packetsLost'),concealed:delta('concealedSamples')};
}

function phaseStats(rows:ListenerSample[],from:number,to:number) {
  const selected=rows.filter(r=>r.station==='listener'&&from<=r.epochMs&&r.epochMs<=to);
  return {audio:bufferDelta(selected),video:bufferDelta(selected.flatMap(r=>r.pictureStats?[r.pictureStats]:[]))};
}

test('LV silent-tab diagnostic campaign',async({page})=>{
  test.setTimeout(0);
  const commands:{kind:Kind;epochMs:number}[]=[];
  page.on('websocket',socket=>{
    if (!new URL(socket.url()).pathname.endsWith('/api/v1/browser/ws')) return;
    socket.on('framesent',({payload})=>{
      if (typeof payload!=='string'||!payload.includes('browser_tab_action')) return;
      const row=JSON.parse(payload);
      if (row.type==='browser_tab_action'&&(row.action==='switch'||row.action==='open')) commands.push({kind:row.action,epochMs:Date.now()});
    });
    socket.on('framereceived',({payload})=>{
      if (typeof payload!=='string'||!payload.includes('browser_video_health')) return;
      const row=JSON.parse(payload);
      if (row.type==='browser_video_health') saveLV({station:'video-health',epochMs:Date.now(),state:row.state,tabId:row.tab_id??null,
        generation:row.capture_generation??null,rtpTimestamp:row.rtp_timestamp??null,cssWidth:row.css_width??null,cssHeight:row.css_height??null});
    });
  });
  const {relDir,input,panel,addressBar}=await runLiveProbeSetup(page,true);
  const workspaceId=await resolveWorkspaceId(page);
  const work=path.join(OMNIPUS_HOME,'workspaces',workspaceId,'work',relDir);
  const afile=path.join(work,'index.html'), btemplate=fs.readFileSync(path.join(work,'tone-b.html'),'utf8');
  const aID=`${relDir}/a`;
  fs.writeFileSync(afile,probeFixture(fs.readFileSync(afile,'utf8'),aID,440));
  await driveAgentToProbe(page,input,relDir,await assistantMessages(page).count());
  await openLiveView(page,panel);
  const video=await assertLiveWebrtcSinkIsVideo(page), a=await activeTab(panel), initialURL=await addressBar.inputValue();
  const takeOver=panel.getByRole('button',{name:/Take over/});
  const usedTakeOver=await takeOver.isVisible() && await takeOver.isEnabled();
  if (usedTakeOver) await takeOver.click();
  const sound=panel.getByTestId('browser-live-mute-toggle');
  if (await sound.getAttribute('aria-pressed')!=='true') await sound.click();
  const rows:ListenerSample[]=[];
  await page.exposeFunction('lvDiagEmit',(row:ListenerSample)=>{
    const hostReceivedMs=Date.now();
    rows.push(row);saveLV({...row,hostReceivedMs,emitToHostMs:row.browserEmitMs===undefined?null:hostReceivedMs-row.browserEmitMs});
  });
  const probe=fs.readFileSync(path.join(process.env.LV_JOB!,'listener-probe.js'),'utf8');
  await page.evaluate(`window.lvDiagProbe=(${probe.trimEnd().replace(/;$/, '')})`);
  await video.evaluate(async element=>{
    const w=window as unknown as {lvDiagProbe:(e:Element,f:(r:ListenerSample)=>void)=>Promise<()=>Promise<void>>; lvDiagEmit:(r:ListenerSample)=>void;lvDiagStop?:()=>Promise<void>};
    w.lvDiagStop=await w.lvDiagProbe(element,w.lvDiagEmit);
  });
  saveLV({station:'block',epochMs:Date.now(),freshListener:true,usedTakeOver});
  const source=new PairedSources();
  let hzSerial=0, bSerial=0, trial=0, lastCommand:number|null=null, aHz=440;
  const usedTones=new Set([aHz]);
  const allocate=()=>{
    const tone=479+11*(++hzSerial); // Nonoverlapping ±3 Hz windows across three full batches.
    if (usedTones.has(tone)||tone>2200) throw Error(`fixture tone out of range or reused: ${tone}`);
    usedTones.add(tone);
    return tone;
  };
  const isPlaying=(id:string,hz:number)=>{
    const recent=source.read(id).slice(-3);
    return recent.length===3&&recent.every(s=>toneOn(s,hz))&&(recent[2].currentTime??0)>(recent[0].currentTime??Infinity);
  };
  const playing=async(id:string,hz:number)=>{
    await expect.poll(()=>isPlaying(id,hz),{timeout:10000,message:`source ${id.split('/').at(-1)} itself audible at ${hz} Hz with advancing clock`}).toBe(true);
  };
  const tune=async(id:string,hz:number)=>{
    fs.appendFileSync(path.join(lvRun,'tune.jsonl'),JSON.stringify({fixture:id,hz,serial:hzSerial})+'\n');
    await playing(id,hz);
  };
  type Tab=Awaited<ReturnType<typeof activeTab>>;
  const select=async(tab:Tab)=>{await tab.button.click();await expect(tab.button).toHaveAttribute('aria-pressed','true');};
  const close=async(tab:Tab)=>{
    await panel.getByTestId(tab.key.replace(/^browser-tab-/,'browser-tab-close-')).click();
    await expect(tab.button).toHaveCount(0);
  };
  const open=async(slug:string,hz:number)=>{
    const id=`${relDir}/${slug}`;
    fs.writeFileSync(path.join(work,`${slug}.html`),probeFixture(btemplate,id,hz));
    const tab=await openAnotherTab(panel,a.button), url=new URL(initialURL);
    url.pathname=url.pathname.replace(/(?:\/index\.html)?\/?$/,`/${slug}.html`);
    await addressBar.fill(url.href);await addressBar.press('Enter');await expect(addressBar).toHaveValue(url.href);
    await expect.poll(()=>source.read(id).length,{timeout:10000,message:'new B document produces source samples'}).toBeGreaterThan(0);
    await expect.poll(()=>rows.findLast(r=>r.station==='picture')?.picture,{timeout:12000,message:'new B picture presented before trusted source gesture'}).toBe(880);
    for (let attempt=1; attempt<=6; ++attempt) {
      if (isPlaying(id,hz)) break;
      const gate=await browserLiveFrame(page).evaluate(frame=>{
        const p=frame.closest('[data-input-mode="dedicated"]');
        return {state:p?.getAttribute('data-input-state')??null,blockedBy:p?.getAttribute('data-input-blocked-by')??null};
      });
      saveLV({station:'source-start',epochMs:Date.now(),fixture:id,attempt,hz,...gate});
      await browserLiveFrame(page).click();
      const until=Date.now()+500;
      while (Date.now()<until&&!isPlaying(id,hz)) await waitLV(40);
    }
    await playing(id,hz);
    return tab;
  };
  const gaps=(process.env.LV_GAP_SCHEDULE??'').split(',').filter(Boolean).map(Number);
  async function measure(kind:Kind,id:string,oldHz:number,newHz:number,action:()=>Promise<unknown>) {
    const n=++trial;
    const pace=Number(process.env.LV_PACE_MS??0);
    if (lastCommand!==null && pace>0) await waitLV(Math.max(0,lastCommand+pace-Date.now()));
    const requestedGapMs=gaps[n-1]??null;
    if (requestedGapMs!==null) {
      if (kind!=='switch'||requestedGapMs<1||requestedGapMs>10000||!Number.isInteger(requestedGapMs)) throw Error('invalid planted gap row');
      await expect.poll(()=>settledTone(sampleOrder(rows.slice(-15).flatMap(r=>r.windows??[])),oldHz,Date.now()-1200,240),
        {timeout:8000,message:'plant only after the actual listener played the previous tab'}).not.toBeNull();
      const arm=process.env.LV_DIAG_HOLD_FILE!;
      // Each request inode remains accessible at its own immutable name.
      // The control pointer is switched atomically, never a partial write.
      fs.writeFileSync(`${arm}.${n}.receipt`,`${n} ${requestedGapMs}\n`,{flag:'wx',mode:0o600});
      fs.linkSync(`${arm}.${n}.receipt`,`${arm}.${n}.next`);
      fs.renameSync(`${arm}.${n}.next`,arm);
      saveLV({station:'command',epochMs:Date.now(),kind:'planted-arm',requestId:n,requestedGapMs});
    }
    const before=commands.length;
    try { await action(); } catch(error) {
      const sent=commands.slice(before).find(r=>r.kind===kind);
      if (sent) saveLV({station:'trial',epochMs:sent.epochMs,id:n,kind,fixture:id,control:null,notJudged:true,
        observationMs:Date.now()-sent.epochMs,reason:'fixture setup failed after real command'});
      throw error;
    }
    const sent=commands.slice(before).filter(r=>r.kind===kind);
    expect(sent.length,`trial ${n}: one real tab command`).toBe(1);
    const t=sent[0].epochMs;
    lastCommand=t;
    saveLV({station:'command',epochMs:t,trial:n,kind,fixture:id,control:null,oldHz,newHz});
    let end=Date.now(),firstPicture:number|null=null,firstSource:number|null=null,oldEnd:number|null=null,firstClean:number|null=null;
    let windows:Px[]=[];
    for (;;) {
      end=Date.now();
      const current=source.read(id);
      firstSource=current.find(s=>toneOn(s,newHz))?.epochMs??null;
      const targetPicture=id.endsWith('/a')?440:880;
      firstPicture=rows.find(r=>r.epochMs>=t&&r.station==='picture'&&(r.picture===targetPicture||(kind==='open'&&r.picture==='start')))?.epochMs??null;
      windows=sampleOrder(rows.filter(r=>r.epochMs>=t-500).flatMap(r=>r.windows??[]).filter(w=>w.epochMs>=t-400));
      oldEnd=windows.findLast(w=>cleanLV(w,oldHz))?.epochMs??null;
      firstClean=firstSource===null?null:settledTone(windows,newHz,Math.max(t,firstSource,oldEnd??t),700);
      const grace=Math.max(t,firstSource??t,firstPicture??t);
      if ((firstClean!==null && firstPicture!==null && end>=grace+1700)||end>=grace+15100||end>=t+28000) break;
      await waitLV(100);
    }
    const rel=(x:number|null)=>x===null?null:Math.round(x-t);
    const floor=firstSource===null||firstPicture===null?null:Math.max(t,firstSource,firstPicture);
    const post=windows.filter(w=>floor!==null&&w.epochMs-w.spanMs>=floor);
    const active=post.filter(w=>w.play);
    const coverage=floor!==null&&active.length>=8&&active[0].epochMs-floor<125&&end-active.at(-1)!.epochMs<260&&
      active.every((w,i)=>!i||w.epochMs-active[i-1].epochMs<125);
    const sourceTail=source.read(id).filter(s=>s.epochMs>=t&&s.epochMs<=end&&toneOn(s,newHz));
    const sourceClock=(sourceTail.at(-1)?.currentTime??0)>(sourceTail[0]?.currentTime??Infinity);
    const sourceThroughout=floor!==null&&sourceClock&&sourceTail[0].epochMs-floor<300&&end-sourceTail.at(-1)!.epochMs<300&&
      sourceTail.every((s,i)=>i===0||s.epochMs-sourceTail[i-1].epochMs<300);
    const knownWrong=[...usedTones].filter(hz=>hz!==newHz&&hz!==oldHz);
    let distortion=0,lastBad=0;
    for (const w of active) {
      if (w.rms<rmsFloor||cleanLV(w,oldHz)||cleanLV(w,newHz)||knownWrong.some(hz=>cleanLV(w,hz))) {lastBad=0;continue;}
      if (!lastBad||w.epochMs-lastBad>50) lastBad=w.epochMs;
      distortion=Math.max(distortion,w.epochMs-lastBad+w.spanMs);
    }
    const absentPictureLimit=coverage&&floor!==null&&(firstClean===null||firstClean>floor+500);
    const absentCommandLimit=coverage&&firstSource!==null&&(firstClean===null||firstClean>Math.max(t,firstSource)+1500);
    const silenceWindowComplete=Boolean(coverage&&sourceThroughout&&floor!==null&&end-floor>=15000);
    const silent=Boolean(silenceWindowComplete&&firstClean===null&&active.every(w=>w.rms<rmsFloor));
    const wrongWindows=active.filter(w=>floor!==null&&w.epochMs>=floor+500&&knownWrong.some(hz=>cleanLV(w,hz)));
    const oldStillPlaying=oldEnd!==null&&end-oldEnd<160;
    const oldPinned=oldStillPlaying&&firstClean===null&&end-t>=5000;
    const matchingAfterBoundary=firstSource===null?[]:windows.filter(w=>cleanLV(w,newHz)&&w.epochMs-w.spanMs>=Math.max(t,firstSource,oldEnd??t));
    const upper=firstClean??end;
    const earlyMatching=matchingAfterBoundary.filter(w=>w.epochMs<=upper);
    const earlyMaxGap=earlyMatching.length<2?null:Math.max(...earlyMatching.slice(1).map((w,i)=>w.epochMs-earlyMatching[i].epochMs));
    const row={station:'trial',epochMs:t,id:n,kind,fixture:id,control:null,oldHz,newHz,requestedGapMs,oldEndMs:rel(oldEnd),firstPictureMs:rel(firstPicture),
      sourceSoundMs:rel(firstSource),newCleanMs:rel(firstClean),newFirstMatchingMs:rel(matchingAfterBoundary[0]?.epochMs??null),earlyMaxGap,sourceThroughout,
      observationMs:end-t,silenceWindowComplete,oldStillPlaying,oldPinned,
      oldAfterPictureMs:firstPicture===null||oldEnd===null?null:Math.max(0,Math.round(oldEnd-firstPicture)),
      wrongToneWindows:wrongWindows.length, wrongAfterFloorMs:wrongWindows.length&&floor!==null?Math.round(wrongWindows.at(-1)!.epochMs-floor):null,
      silent,distorted:coverage&&distortion>500,late:sourceClock&&(absentCommandLimit||absentPictureLimit),notJudged:!coverage||!sourceClock,
      absentAtCommandLimit:absentCommandLimit,missingAtPictureLimit:absentPictureLimit,
      pre:phaseStats(rows,t-1000,t),post:phaseStats(rows,t,end),postSettled:phaseStats(rows,Math.max(t,end-900),end)};
    saveLV(row);
    return row;
  }
  async function recover(id:number,old:Tab,next:Tab,hz:number) {
    await select(old);
    const off=Date.now();
    await waitLV(750);
    const prior=commands.length;
    await select(next);
    const on=commands.slice(prior).find(r=>r.kind==='switch')?.epochMs;
    const end=(on??Date.now())+15000;
    let clean:number|null=null;
    while (on&&Date.now()<end) {
      clean=settledTone(sampleOrder(rows.filter(r=>r.epochMs>=on).flatMap(r=>r.windows??[])),hz,on,700);
      if (clean!==null) break;
      await waitLV(100);
    }
    saveLV({station:'recovery',epochMs:Date.now(),id,off,on:on??null,restored:clean!==null,cleanMs:clean!==null&&on?clean-on:null});
  }
  try {
    await playing(aID,aHz);
    await expect.poll(()=>settledTone(sampleOrder(rows.slice(-22).flatMap(r=>r.windows??[])),aHz,0,180),
       {timeout:15000,message:'reference A genuinely played by the real listener'}).not.toBeNull();
    const paced=Number(process.env.LV_PACE_MS??0)>0;
    const switches=Number(process.env.LV_SWITCHES??5);
    const opens=Number(process.env.LV_OPENS??5);
    const batches=switches===45&&opens===45?3:1;
    let sawSilence=false;
    for (let batch=0;batch<batches;batch++) {
      const bSlug=`b-${++bSerial}`, bID=`${relDir}/${bSlug}`;
      let bHz=allocate();
      const b=await open(bSlug,bHz);
      let displayed:'a'|'b'='b';
      if (paced) lastCommand=Date.now();
      for (let i=0;i<switches/batches;i++) {
        const goingA=displayed==='b', oldHz=goingA?bHz:aHz, nextHz=allocate(), id=goingA?aID:bID;
        const next=goingA?a:b,old=goingA?b:a;
        await tune(id,nextHz);
        const row=await measure('switch',id,oldHz,nextHz,()=>select(next));
        if (row.silent&&!sawSilence) {sawSilence=true;await recover(row.id,old,next,nextHz);}
        if (goingA) {aHz=nextHz;displayed='a';} else {bHz=nextHz;displayed='b';}
      }
      if (opens) {
        if (displayed!=='a') {aHz=allocate();await tune(aID,aHz);await select(a);}
        await close(b);
        for (let i=0;i<opens/batches;i++) {
          await playing(aID,aHz);
          await expect.poll(()=>rows.findLast(r=>r.station==='picture')?.picture,{timeout:12000}).toBe(440);
          const nextHz=allocate(),slug=`b-${++bSerial}`;
          let next:Tab|undefined;
          const row=await measure('open',`${relDir}/${slug}`,aHz,nextHz,async()=>{next=await open(slug,nextHz);});
          if (row.silent&&!sawSilence) {sawSilence=true;await recover(row.id,a,next!,nextHz);}
          aHz=allocate();await tune(aID,aHz);await select(a);await close(next!);
        }
      }
      saveLV({station:'progress',epochMs:Date.now(),completed:trial,switches,opens,batch:batch+1,batches,freshListener:true,usedTakeOver});
    }
  } finally {
    await page.evaluate(async()=>{await (window as unknown as {lvDiagStop?:()=>Promise<void>}).lvDiagStop?.();});
  }
});
