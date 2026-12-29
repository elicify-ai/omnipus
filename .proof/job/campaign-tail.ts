
// Synthetic diagnostic characterization, not a shipping feature or an acceptance test.
const dirPitch = process.env.LV_RUN!;
const labelPitch = {version:process.env.LV_VARIANT!,block:process.env.LV_BLOCK!,trace_control:process.env.LV_TRACE_CONTROL==='1'};
const savePitch = (row:object) => fs.appendFileSync(path.join(dirPitch,'observations.jsonl'),JSON.stringify({...row,...labelPitch})+'\n');
const sleepPitch = (ms:number) => new Promise(resolve=>setTimeout(resolve,ms));

async function listenerOutputTrace(page:Page) {
  const traceFile=path.join(dirPitch,'listener-output.jsonl');
  const emit=(row:object)=>fs.appendFileSync(traceFile,JSON.stringify(row)+'\n');
  const session=await page.context().browser()?.newBrowserCDPSession();
  if(!session){emit({event:'browser-session-unavailable'});return async()=>{};}
  const names=new Set(['OutputController::RecreateStream_FakeAllocation','OutputController::RecreateStream_ManagedAllocation',
    'OutputController::RecreateStream_ProxyAllocation','Worker::DoRead']);
  session.on('Tracing.dataCollected', ({value}) => {
    const selected=value.filter(r=>names.has(r.name)).map(r=>({event:r.name,ts_us:r.ts,pid:r.pid,tid:r.tid}));
    if(selected.length) fs.appendFileSync(traceFile,selected.map(r=>JSON.stringify(r)+'\n').join(''));
  });
  let done=()=>{};
  const complete=new Promise<void>(resolve=>{done=resolve;});
  session.once('Tracing.tracingComplete',row=>{emit({event:'complete',data_loss:row.dataLossOccurred});done();});
  try{
    await session.send('Tracing.start',{transferMode:'ReportEvents',traceConfig:{includedCategories:['audio','disabled-by-default-audio'],traceBufferSizeInKb:32768}});
    emit({event:'started',wall_ms:Date.now(),mono_us:Number(process.hrtime.bigint()/1000n)});
  }catch{emit({event:'start-error'});await session.detach();return async()=>{};}
  return async()=>{
    try {
      emit({event:'ending',wall_ms:Date.now(),mono_us:Number(process.hrtime.bigint()/1000n)});
      await session.send('Tracing.end');
      const finished=await Promise.race([complete.then(()=>true),new Promise<false>(resolve=>{setTimeout(()=>resolve(false),12_000).unref();})]);
      if(!finished)emit({event:'flush-timeout'});
    } catch {emit({event:'end-error'});}
    await session.detach();
  };
}
type PicturePitch = 'A'|'B'|'Q';
type PitchWindow = {epochMs:number;frame:number;length:number;hz:number|null;rms:number;empty:number;ref:{hz:number|null};quietFraction:number};
type PitchBatch = {station:string;epochMs:number;picture:PicturePitch|null;windows?:PitchWindow[];play?:boolean;analyser?:{hz:number|null;rms:number};native?:Record<string,number|null>;sampleRate?:number};

function pitchFixture(html:string,id:string,hz:number) {
  const marker='var audioCtx = null, osc = null, gain = null;';
  const wiring='osc.connect(gain).connect(audioCtx.destination);';
  if (!html.includes(marker)||!html.includes(wiring)) throw Error('pitch diagnostic fixture anchor missing');
  if (hz===0) {
    html=html.replace(/#0033cc|#0044ff/gi,'#ff00ff').replace('gain.gain.value = 0.2;', 'gain.gain.value = 0;');
    if (!html.includes('#ff00ff')||!html.includes('gain.gain.value = 0;')) throw Error('quiet marker or gain not installed');
  }
  return html.replace(marker,`${marker}
    var meter=null,wave=null,seq=0,pending=false;
    setInterval(async function() {
      if(pending) return;
      pending=true;
      try {
        var rms=null,hz=null;
        if(meter){
          meter.getFloatTimeDomainData(wave);
          var first=null,last=null,n=0,power=0;
          for(var i=0;i<wave.length;i++){
            power+=wave[i]*wave[i];
            if(i&&wave[i-1]<=0&&wave[i]>0){
              var x=i-1-wave[i-1]/(wave[i]-wave[i-1]); if(first===null) first=x; last=x;n++;
            }
          }
          rms=Math.sqrt(power/wave.length);
          if(n>=4&&rms>=.01) hz=audioCtx.sampleRate*(n-1)/(last-first);
        }
        var monoMs=performance.now(),out=audioCtx?.getOutputTimestamp?.();
        var row={fixture:${JSON.stringify(id)},epochMs:performance.timeOrigin+monoMs,monoMs,
          currentTime:audioCtx?.currentTime??null,contextMs:audioCtx?audioCtx.currentTime*1000:null,
          sampleRate:audioCtx?.sampleRate??null,baseLatency:audioCtx?.baseLatency??null,
          outputLatency:audioCtx?.outputLatency??null,outputMonoMs:out?.performanceTime??null,
          outputContextMs:out?out.contextTime*1000:null,observedTone:${hz},hz:${hz===0?440:hz},actualHz:hz,
          state:audioCtx?.state??'none',rms,visibility:document.visibilityState,gain:gain?.gain.value??null,sequence:++seq};
        await fetch(new URL('lv-sample.json',location.href),{method:'POST',body:JSON.stringify(row),cache:'no-store'});
      } finally {pending=false;}
    },100);`)
    .replace(wiring,`${wiring} meter=audioCtx.createAnalyser();meter.fftSize=2048;wave=new Float32Array(2048);gain.connect(meter);`);
}

function stablePitch(windows:PitchWindow[], hz:number, floor:number) {
  let first:PitchWindow|undefined, prev:PitchWindow|undefined;
  for(const w of windows) {
    const valid=w.epochMs>=floor && w.empty===0 && w.hz!==null && w.rms>=.01 && Math.abs(w.hz-hz)<=3 &&
      w.ref.hz!==null && Math.abs(w.ref.hz-997)<=2;
    if(!valid){first=prev=undefined;continue;}
    if(!first || !prev || w.frame!==prev.frame+prev.length) first=w;
    prev=w;
    if(w.epochMs-first.epochMs>=1000) return first.epochMs;
  }
  return null;
}

test('LV pitch diagnostic campaign',async({page})=>{
  const long=process.env.LV_LONG==='1';
  test.setTimeout(long?950_000:420_000);
  await page.addInitScript(()=>{
    const peers:RTCPeerConnection[]=[];
    Object.defineProperty(window,'lvPitchPeers',{value:peers});
    window.RTCPeerConnection=new Proxy(window.RTCPeerConnection,{construct(target,args){
      const peer=Reflect.construct(target,args) as RTCPeerConnection;peers.push(peer);return peer;
    }});
  });
  const {relDir,input,panel,addressBar}=await runLiveProbeSetup(page,true);
  const workspaceId=await resolveWorkspaceId(page);
  const work=path.join(OMNIPUS_HOME,'workspaces',workspaceId,'work',relDir);
  const aFile=path.join(work,'index.html'), bFile=path.join(work,'tone-b.html');
  const bTemplate=fs.readFileSync(bFile,'utf8');
  fs.writeFileSync(aFile,pitchFixture(fs.readFileSync(aFile,'utf8'),`${relDir}/a`,440));
  fs.writeFileSync(bFile,pitchFixture(bTemplate,`${relDir}/b-1`,880));
  fs.writeFileSync(path.join(work,'tone-q.html'),pitchFixture(bTemplate,`${relDir}/b-2`,0),{flag:'wx'});
  await driveAgentToProbe(page,input,relDir,await assistantMessages(page).count());
  const endListenerTrace=process.env.LV_TRACE_STOP ? await listenerOutputTrace(page) : async()=>{};
  await openLiveView(page,panel);
  const video=await assertLiveWebrtcSinkIsVideo(page), a=await activeTab(panel), initialURL=await addressBar.inputValue();
  const takeover=panel.getByRole('button',{name:/Take over/});
  if(await takeover.isVisible()&&await takeover.isEnabled()) await takeover.click();
  await browserLiveFrame(page).click();
  const sound=panel.getByTestId('browser-live-mute-toggle');
  if(await sound.getAttribute('aria-pressed')!=='true') await sound.click();
  const sampleNative=()=>video.evaluate(async el=>{
    const v=el as HTMLVideoElement;
    const peers=(window as unknown as {lvPitchPeers:RTCPeerConnection[]}).lvPitchPeers;
    const track=(v.srcObject as MediaStream|null)?.getAudioTracks()[0];
    const receiver=peers.flatMap(p=>p.getReceivers()).find(r=>r.track===track);
    const stats=await receiver?.getStats();
    const r=stats&&[...stats.values()].find(r=>r.type==='inbound-rtp'&&(r.kind??r.mediaType)==='audio');
    return {epochMs:performance.timeOrigin+performance.now(),id:r?.id??null,timestamp:r?.timestamp??null,
      totalSamplesReceived:r?.totalSamplesReceived??null,totalSamplesDuration:r?.totalSamplesDuration??null};
  });
  for(let n=0;n<16;n++){savePitch({station:'native-alone',...await sampleNative()});await sleepPitch(100);}
  const rows:PitchBatch[]=[];
  let began=false;
  await page.exposeFunction('lvPitchRecord',(row:PitchBatch)=>{
    rows.push(row);savePitch({...row,receivedMs:Date.now()});
    if(!began&&row.station==='listener'&&row.play&&row.windows?.some(w=>w.rms>=.01&&w.hz!==null)){
      fs.writeFileSync(path.join(dirPitch,'measurement.started'),`${Date.now()}\n`,{flag:'wx'});began=true;
    }
  });
  const probe=fs.readFileSync(path.join(process.env.LV_JOB!,'pitch-listener.js'),'utf8');
  await page.evaluate(`window.lvPitchListen = (${probe})`);
  await video.evaluate(async element=>{
    const w=window as unknown as {lvPitchListen:(e:Element,f:(r:PitchBatch)=>void)=>Promise<()=>Promise<void>>;
      lvPitchRecord:(r:PitchBatch)=>void;lvPitchStop?:()=>Promise<void>};
    w.lvPitchStop=await w.lvPitchListen(element,w.lvPitchRecord);
  });
  savePitch({station:'block',epochMs:Date.now(),freshListener:true});
  const latestPicture=()=>rows.findLast(r=>r.station==='picture')?.picture;
  const picture=async(id:PicturePitch)=>expect.poll(latestPicture,{timeout:15000,message:`displayed fixture treatment ${id}`}).toBe(id);
  type Tab=typeof a;
  const select=async(tab:Tab)=>{await tab.button.click(); await expect(tab.button).toHaveAttribute('aria-pressed','true');};
  const open=async(previous:Tab,slug:string,id:PicturePitch,fixture:string)=>{
    const t=await openAnotherTab(panel,previous.button), url=new URL(initialURL);
    url.pathname=url.pathname.replace(/(?:\/index\.html)?\/?$/,`/${slug}.html`);
    await addressBar.fill(url.href);await addressBar.press('Enter');
    await picture(id);
    await browserLiveFrame(page).click();
    await expect.poll(()=>{
      const samples=fs.readFileSync(path.join(dirPitch,'source.jsonl'),'utf8').trimEnd().split('\n').slice(-36).map(l=>JSON.parse(l));
      return samples.filter(r=>r.fixture===`${relDir}/${fixture}`&&r.state==='running'&&
        (id==='Q'?r.gain===0&&r.rms<.01:r.actualHz!==null&&Math.abs(r.actualHz-(id==='A'?440:880))<=3)).length;
    },{timeout:10000,message:`source fixture ${id} with actual independent PCM`}).toBeGreaterThanOrEqual(2);
    return t;
  };
  let trial=0;
  const measure=async(tab:Tab,id:PicturePitch,kind:string,requestedDwellMs:number|null,quietOn:number|null,dwellMs:number|null,extra=false)=>{
    const t=Date.now(),n=++trial,hz=id==='A'?440:880;
    savePitch({station:'command',epochMs:t,id:n,kind,picture:id,hz,requestedDwellMs,quietOn,dwellMs,extra});
    const before=rows.length;
    await select(tab);
    let shown:number|null=null,stable:number|null=null, end=Date.now();
    while((end=Date.now())<t+30_000){
      const fresh=rows.slice(before);
      shown=fresh.find(r=>r.station==='picture'&&r.picture===id&&r.epochMs>=t)?.epochMs??null;
      const windows=fresh.flatMap(r=>r.windows??[]).sort((a,b)=>a.frame-b.frame);
      stable=shown===null?null:stablePitch(windows,hz,Math.max(shown,end-2200));
      if(!long&&shown!==null&&end>=shown+4000&&stable!==null) break;
      await sleepPitch(100);
    }
    savePitch({station:'trial',epochMs:t,id:n,kind,picture:id,hz,requestedDwellMs,quietOn,dwellMs,extra,shown,stable,
      end,observationMs:end-t,censored:stable===null,shownAtEnd:latestPicture()??null});
  };
  try {
    await picture('A');
    await expect.poll(()=>rows.slice(-10).flatMap(r=>r.windows??[]).filter(w=>w.hz!==null&&Math.abs(w.hz-440)<=3&&
      w.ref.hz!==null&&Math.abs(w.ref.hz-997)<=2).length,{timeout:16000,message:'live 440 Hz and independent 997 Hz reference calibration'}).toBeGreaterThan(10);
    const b=await open(a,'tone-b','B','b-1');
    await expect.poll(()=>rows.slice(-10).flatMap(r=>r.windows??[]).filter(w=>w.hz!==null&&Math.abs(w.hz-880)<=3).length,
      {timeout:16000,message:'live 880 Hz established before the sound-to-sound control'}).toBeGreaterThan(10);
    if(!long){await measure(a,'A','control',null,null,null);await measure(b,'B','control',null,null,null);}
    const quiet=await open(b,'tone-q','Q','b-2');
    await select(b);await picture('B');
    const block=Number(labelPitch.block.split('-')[0]);
    const rounds=long?1:7;
    for(let i=0;i<rounds;i++) {
      const id:PicturePitch=long?'B':(i+block)%2?'A':'B', target=id==='A'?a:b;
      const blockIndex=Number(process.env.LV_REPEAT??1);
      const dwell=long?780_000:((Math.floor(i/2)+i+blockIndex)%2?1000:5000);
      if(latestPicture()!==id){await select(target);await picture(id);}
      // Do not count as a silent return until we have first had audible playback on that exact tab.
      const beforeSound=Date.now()-350;
      await expect.poll(()=>rows.slice(-12).flatMap(r=>r.windows??[]).filter(w=>w.epochMs>=beforeSound && w.hz!==null &&
        Math.abs(w.hz/(id==='A'?440:880)-1)<.09).length,{timeout:15000,message:`audible starting picture ${id}`}).toBeGreaterThan(9);
      const away=Date.now();
      await select(quiet);await picture('Q');
      const quietShown=rows.findLast(r=>r.station==='picture'&&r.picture==='Q')?.epochMs??Infinity;
      let quietOn:number|null=null;
      await expect.poll(()=>{
        const last=rows.slice(-8).flatMap(r=>r.windows??[]).filter(w=>w.epochMs>=Math.max(quietShown,away)).slice(-8);
        if(last.length===8&&last.every(w=>w.rms<.01&&w.ref.hz!==null&&Math.abs(w.ref.hz-997)<=2)) quietOn=last[0].epochMs;
        return quietOn!==null;
      },{timeout:12000,message:'Q picture plus an attached, sampled, truly quiet track'}).toBe(true);
      const start=quietOn!;
      const quietDeadline=Math.ceil(start+dwell);
      while (Date.now()<quietDeadline) await sleepPitch(Math.max(0,quietDeadline-Date.now()));
      const measured=Date.now();
      const quietWindows=rows.filter(r=>r.epochMs>=start-200).flatMap(r=>r.windows??[]).filter(w=>w.epochMs>=start&&w.epochMs<=measured);
      savePitch({station:'dwell',id:trial+1,epochMs:measured,quietOn:start,quietShown,requestedDwellMs:dwell,
        quietWindows:quietWindows.filter(w=>w.rms<.01).length,totalWindows:quietWindows.length,
        coverageMs:quietWindows.length?quietWindows.at(-1)!.epochMs-quietWindows[0].epochMs:0,expectedSource:'Q'});
      await measure(target,id,'return',dwell,start,measured-start,i>=6);
    }
    savePitch({station:'progress',epochMs:Date.now(),completed:trial,returns:rounds});
  } finally {
    try { await page.evaluate(async()=>await (window as unknown as {lvPitchStop?:()=>Promise<void>}).lvPitchStop?.()); }
    finally {
      const stop=process.env.LV_TRACE_STOP;
      if(stop){
        fs.writeFileSync(stop,'finish\n',{flag:'wx'});
        const deadline=Date.now()+17_000;
        await endListenerTrace();
        while(Date.now()<deadline&&!fs.existsSync(stop+'.done')) await sleepPitch(100);
        savePitch({station:'trace-status',epochMs:Date.now(),ended:fs.existsSync(stop+'.done')});
      }
    }
  }
});
