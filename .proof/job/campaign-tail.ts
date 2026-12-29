
// One app + listener per row, retaining the original campaign's first-gesture ordering.
test('LV timed viewport and first gesture proof',async({page})=>{
  test.setTimeout(0);
  const variant=process.env.LV_VARIANT!, id=Number(process.env.LV_FRESH_ID!), group=process.env.LV_PROOF_GROUP!;
  if (!['fixed-early','fixed-after','old-early'].includes(group)||!Number.isInteger(id)) throw Error('missing proof row identity');
  await page.addInitScript({content:fs.readFileSync(path.join(process.env.LV_JOB!,'click-observer.js'),'utf8')});
  const wire:TraceRow[]=[];
  let wireSeq=0;
  page.on('websocket',socket=>{
    if (!new URL(socket.url()).pathname.endsWith('/api/v1/browser/ws')) return;
    const note=(direction:string)=>({payload}:{payload:string|Buffer})=>{
      if (typeof payload!=='string') return;
      try {
        const j=JSON.parse(payload), epochMs=Date.now(), order=++wireSeq;
        if (j.type==='browser_tabs') wire.push({station:'click-server-tabs',epochMs,wireSeq:order,activeIndex:j.active_index??null,
          activeTabId:j.tabs?.[j.active_index]?.id??null});
        else if (j.type==='browser_video_health') wire.push({station:'click-video-health',epochMs,wireSeq:order,state:j.state,tabId:j.tab_id??null,
          generation:j.capture_generation??null,rtpTimestamp:j.rtp_timestamp??null,cssWidth:j.css_width??null,cssHeight:j.css_height??null});
        else if (['browser_tab_action','browser_input','browser_viewport','browser_input_state','browser_input_control_ack','browser_input_dropped','browser_input_finished'].includes(j.type))
          wire.push({station:'click-ws',epochMs,wireSeq:order,direction,type:j.type,kind:j.kind??j.action??j.type,tabId:j.tab_id??null,
            seq:j.reliable_seq??j.through_seq??j.finished_through_seq??null,reason:typeof j.reason==='string'?address(j.reason):null,state:j.state??null,
            ok:typeof j.ok==='boolean'?j.ok:null,
            inputEpoch:j.input_epoch??null,controlEpoch:j.control_epoch??null,captureWidth:j.capture_width??null,captureHeight:j.capture_height??null});
      } catch { /* diagnostics do not control the production socket. */ }
    };
    socket.on('framereceived',note('in')); socket.on('framesent',note('out'));
  });
  const {relDir,input,panel,addressBar}=await runLiveProbeSetup(page,true);
  const work=path.join(OMNIPUS_HOME,'workspaces',await resolveWorkspaceId(page),'work',relDir);
  const aID=`${relDir}/a`, bID=`${relDir}/b-1`, aPath=path.join(work,'index.html'), bTemplate=fs.readFileSync(path.join(work,'tone-b.html'),'utf8');
  fs.writeFileSync(aPath,clickPageFixture(probeFixture(fs.readFileSync(aPath,'utf8'),aID,440),aID));
  await driveAgentToProbe(page,input,relDir,await assistantMessages(page).count());
  const panelOpeningAt=Date.now();
  await openLiveView(page,panel);
  const video=await assertLiveWebrtcSinkIsVideo(page),a=await activeTab(panel), initialURL=await addressBar.inputValue();
  const takeOver=panel.getByRole('button',{name:/Take over/});
  const usedTakeOver=await takeOver.isVisible()&&await takeOver.isEnabled();
  if (usedTakeOver) await takeOver.click();
  const sound=panel.getByTestId('browser-live-mute-toggle');
  if (await sound.getAttribute('aria-pressed')!=='true') await sound.click();
  const live:ListenerSample[]=[];
  await page.exposeFunction('lvDiagEmit',(row:ListenerSample)=>{
    live.push(row);
    if (row.station==='picture') clickSave({...row,station:'click-audio-picture',id,panelOpeningAt});
  });
  let firstObserved:FirstFrame|undefined;
  await page.exposeFunction('lvClickFirst',(frame:FirstFrame)=>{firstObserved??=frame;});
  const probe=fs.readFileSync(path.join(process.env.LV_JOB!,'listener-probe.js'),'utf8');
  await page.evaluate(`window.lvDiagProbe=(${probe.trimEnd().replace(/;$/, '')})`);
  await video.evaluate(async element=>{
    const w=window as any;
    w.lvDiagStop=await w.lvDiagProbe(element,w.lvDiagEmit);
    w.lvClickProbe.listen(element);
  });
  clickSave({station:'click-block',epochMs:Date.now(),id,variant,usedTakeOver,panelOpeningAt,freshPanel:true,freshGateway:true,tabCount:await tabButtons(panel).count()});
  const sources=new PairedSources();
  const independentlyPlaying=(fixture:string,hz:number)=>{
    const recent=sources.read(fixture).slice(-3);
    return recent.length===3&&recent.every(s=>toneOn(s,hz))&&(recent[2].currentTime??0)>(recent[0].currentTime??Infinity);
  };
  let saved=false,openReturnedAt:number|null=null,stage='warm A';
  try {
    await expect.poll(()=>independentlyPlaying(aID,440),{timeout:10000,message:'campaign warm A source itself plays'}).toBe(true);
    await expect.poll(()=>settledTone(sampleOrder(live.slice(-22).flatMap(r=>r.windows??[])),440,0,180),
      {timeout:15000,message:'campaign warm A genuinely plays in the listener'}).not.toBeNull();
    const bHz=510;
    fs.writeFileSync(path.join(work,'b-1.html'),clickPageFixture(probeFixture(bTemplate,bID,bHz),bID));
    stage='wait for first real size send';
    await expect.poll(()=>Boolean(firstProofViewport(wire,panelOpeningAt)),{intervals:[10,20,40],timeout:10000,message:stage}).toBe(true);
    const resize=firstProofViewport(wire,panelOpeningAt)!;
    if (group==='fixed-after') {
      stage='wait for the first size acknowledgement';
      await expect.poll(()=>proofAcks(wire,resize).length,{timeout:10000,message:stage}).toBeGreaterThan(0);
    } else await clickWait(resize.epochMs+proofOpenTargetMs-proofLocatorLeadMs-Date.now());
    stage='open and confirm new tab in the strip';
    const b=await openAnotherTab(panel,a.button), url=new URL(initialURL);
    openReturnedAt=Date.now();
    url.pathname=url.pathname.replace(/(?:\/index\.html)?\/?$/,'/b-1.html');
    await addressBar.fill(url.href);
    // Arm observation, not dispatch; do not interpose a readiness wait before the first click.
    const armed:number=await page.evaluate(n=>(window as any).lvClickProbe.arm(n,'B','A'),id);
    const actionAt=Date.now();
    stage='send navigate through address bar';
    await addressBar.press('Enter');
    await expect(addressBar).toHaveValue(url.href);
    stage='wait for B document recorder';
    await expect.poll(()=>sources.read(bID).length,{timeout:10000,message:'new B document produces source samples'}).toBeGreaterThan(0);
    stage='wait for presented B pixels';
    await expect.poll(()=>live.findLast(r=>r.station==='picture')?.picture,{timeout:12000,message:'new B picture presented before trusted source gesture'}).toBe(880);
    stage='first locator click';
    const firstCall=Date.now();
    await browserLiveFrame(page).click(); // exact historical action and waits; not page.mouse.click
    const firstEnd=Date.now();
    await clickWait(firstEnd+1000-Date.now());
    const retryAt=Date.now();
    const bounds=await browserLiveFrame(page).boundingBox();
    if (!bounds) throw Error('test instrument: visible frame lost its bounds');
    await browserLiveFrame(page).click({position:{x:bounds.width*.64,y:bounds.height*.5}});
    await clickWait(Math.max(firstCall+2100,retryAt+1000)-Date.now());
    const end=Date.now();
    const picture=firstObserved?.epochMs??live.find(r=>r.station==='picture'&&r.picture===880&&r.epochMs>=armed)?.epochMs;
    const app:TraceRow[]=await page.evaluate(()=>(window as any).lvClickProbe.drain());
    const trace=app.filter(r=>r.epochMs>=(picture??armed)-220), telemetry=wire.filter(r=>r.epochMs>=panelOpeningAt-1000&&r.epochMs<=end);
    const local=trace.filter(r=>r.station==='click-panel'&&r.trigger==='pointerdown'&&r.trusted&&r.insideFrame&&r.epochMs>=firstCall-3);
    const first=local[0], second=local[1], source=sourceReceipts();
    const reached=receiptIn(source,bID,firstCall,end,.40,.60),retry=receiptIn(source,bID,retryAt,end,.60,.78);
    const wrong=receiptIn(source,aID,firstCall,end,.40,.60), sourceReady=source.find(r=>r.fixture===bID&&r.station==='click-source'&&r.kind==='ready');
    const states=trace.filter(r=>r.station==='click-panel'&&r.panelPresent&&r.epochMs>=(picture??armed)-.5);
    const coverage=Boolean(picture&&states.length>20&&states[0].epochMs-picture<80&&states.at(-1)!.epochMs-picture>=1900&&
      states.every((r,i)=>i===0||r.epochMs-states[i-1].epochMs<160));
    const before=trace.findLast(r=>r.station==='click-panel'&&r.epochMs<first?.epochMs&&r.panelPresent);
    const notices=first&&before?refusalTexts(trace,before,first.epochMs,second?.epochMs??end):[];
    const lateNotice=first&&before?refusalTexts(trace,before,first.epochMs,end).filter(r=>r.epochMs>=(second?.epochMs??end)):[];
    const ready=states.find(r=>r.state==='ready'&&r.blockedBy===null);
    const sent=first?[...trace,...telemetry].filter(r=>(r.station==='click-wire'||r.station==='click-ws')&&r.direction==='out'&&
      (r.kind==='mouse_down'||r.kind==='mouse_up')&&r.epochMs>=first.epochMs-3&&r.epochMs<(second?.epochMs??end)):[];
    const retrySent=second?[...trace,...telemetry].filter(r=>(r.station==='click-wire'||r.station==='click-ws')&&r.direction==='out'&&
      (r.kind==='mouse_down'||r.kind==='mouse_up')&&r.epochMs>=second.epochMs-3):[];
    const activeAtClick=wire.findLast(r=>r.station==='click-server-tabs'&&r.epochMs<=(first?.epochMs??firstCall));
    const outcome=reached?'arrived':!first||!coverage||!sourceReady||sourceReady.epochMs>first.epochMs?'OPEN':notices.length?'refused-visible':
      lateNotice.length?'OPEN-late-message':before?.notice==='inputs-dropped'?'OPEN-inherited-notice':
      retry||wrong?'lost-without-visible-message':'OPEN-unconfirmed-delivery';
    trace.forEach(r=>clickSave({...r,id,shape:'fresh-panel-first-new-tab'}));telemetry.forEach(r=>clickSave({...r,id,shape:'fresh-panel-first-new-tab'}));
    const sourceHistory=sources.read(bID);
    const proof=proofTiming(wire,panelOpeningAt,group);
    const confirmedTab=b.key.replace(/^browser-tab-/, '');
    const bPicture=live.find(r=>r.station==='picture'&&r.picture===880&&r.epochMs>=armed)??null;
    const afterNavigate=proof.nav?.epochMs??actionAt;
    const healthBeforeB=wire.filter(r=>r.station==='click-video-health'&&r.tabId===confirmedTab&&
      r.epochMs>=afterNavigate&&r.epochMs<=(picture??end));
    const entry={station:'click-result',epochMs:picture??firstCall,id,group,proof,shape:'fresh-panel-first-new-tab',requestedMs:0,pictureMs:picture??null,panelOpeningAt,actionAt,firstCall,firstEnd,
      timingSteps:{openSent:proof.opened?.epochMs??null,tabActive:openReturnedAt,navigateSent:proof.nav?.epochMs??null,
        sourceRecorder:sourceReady?.epochMs??null,captureHealth:healthBeforeB,bPicture},
      clickMs:first?.epochMs??null,clickFromPicture:first&&picture?first.epochMs-picture:null,readinessMs:ready&&picture?Math.max(0,ready.epochMs-picture):null,
      initialBlockedBy:states[0]?.blockedBy??null,firstGate:first?.blockedBy??null,saferFirstGate:before?.blockedBy??null,outcome,notices,lateNotice,sent,retrySent,
      expectedTab:b.key.replace(/^browser-tab-/,''),serverLastBroadcastActiveTab:activeAtClick?.activeTabId??null,serverLastBroadcastActiveIndex:activeAtClick?.activeIndex??null,
      targetReceipt:reached??null,wrongTargetReceipt:wrong??null,retryAt,retryReceipt:retry??null,coverage,sourceReady:sourceReady??null,local,
      sourceAudibleBeforeRetry:sourceHistory.find(r=>r.epochMs>=firstCall&&r.epochMs<retryAt&&toneOn(r,bHz))??null,
      sourceAudibleAfterRetry:sourceHistory.find(r=>r.epochMs>=retryAt&&toneOn(r,bHz))??null,
      healthAroundClick:telemetry.filter(r=>r.station==='click-video-health'&&r.epochMs>=firstCall-1000&&r.epochMs<=firstCall+1000),
      gatewayAroundFailure:reached?[]:gatewayAround(first?.epochMs??firstCall)};
    clickSave(entry);
    saved=true;
    clickSave({station:'click-summary',epochMs:Date.now(),measured:1,expected:1,counts:{[outcome]:1}});
    if (outcome!=='arrived') console.log('CLICK_UNEXPLAINED '+JSON.stringify(entry));
    if (group!=='old-early') {
      expect(outcome,'a fresh panel must deliver the actual campaign first pointer').toBe('arrived');
      expect(proof.openAnswered,'a carried-out tab action must be acknowledged as successful').toBe('ok');
    } else {
      expect(outcome,'old baseline must expose a silently lost first pointer').not.toBe('lost-without-visible-message');
    }
  } finally {
    if (!saved) {
      wire.filter(r=>r.epochMs>=panelOpeningAt-1000).forEach(r=>clickSave({...r,id,group,shape:'fresh-panel-first-new-tab'}));
      clickSave({station:'click-proof-open',epochMs:Date.now(),id,group,stage,outcome:'OPEN',openReturnedAt,proof:proofTiming(wire,panelOpeningAt,group)});
    }
    await page.evaluate(async()=>{await (window as any).lvDiagStop?.();});
  }
});
