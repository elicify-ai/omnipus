// Test-only Playwright driver. All three groups use the same commands and observation path.
const relevantWire = ['browser_tab_action','browser_input','browser_viewport','browser_input_state','browser_input_control_ack','browser_input_dropped','browser_input_finished'];
function observeNextWire(page:Page, rows:TraceRow[]) {
  let seq=0;
  page.on('websocket',socket=>{
    if (!new URL(socket.url()).pathname.endsWith('/api/v1/browser/ws')) return;
    const note=(direction:string)=>({payload}:{payload:string|Buffer})=>{
      if (typeof payload!=='string') return;
      try {
        const j=JSON.parse(payload), epochMs=Date.now(), wireSeq=++seq;
        if (j.type==='browser_video_health') rows.push({station:'click-video-health',epochMs,wireSeq,state:j.state,tabId:j.tab_id??null,
          generation:j.capture_generation??null,rtpTimestamp:j.rtp_timestamp??null});
        if (relevantWire.includes(j.type)) rows.push({station:'click-ws',epochMs,wireSeq,direction,kind:j.kind??j.action??j.type,
          tabId:j.tab_id??null,seq:j.reliable_seq??null,ok:typeof j.ok==='boolean'?j.ok:null,
          inputEpoch:j.input_epoch??null,controlEpoch:j.control_epoch??null});
      } catch { /* passive observer; never control production socket */ }
    };
    socket.on('framereceived',note('in')); socket.on('framesent',note('out'));
  });
}
function nextAcks(rows:TraceRow[],sent?:TraceRow) {
  if (!sent||!Number.isInteger(sent.inputEpoch)||!Number.isInteger(sent.controlEpoch)) return [];
  return rows.filter(r=>r.kind==='browser_input_control_ack'&&r.direction==='in'&&r.wireSeq>sent.wireSeq&&
    r.inputEpoch===sent.inputEpoch&&r.controlEpoch===sent.controlEpoch);
}
function nextPointerPair(rows:TraceRow[],down:string,up:string) {
  const a=rows.find(r=>(r.kind??r.trigger)===down);
  const b=a&&rows.find(r=>(r.kind??r.trigger)===up&&r.epochMs>=a.epochMs&&
    (r.sequence==null||a.sequence==null||r.sequence>a.sequence));
  return a&&b?[a.epochMs,b.epochMs]:null;
}
function nextSyntheticTab(template:string, n:number) {
  if (n===1) return template;
  if (!template.includes('#0033cc')||!template.includes('#0044ff')) throw Error('fixture pixel anchors changed');
  return template.replaceAll('#0033cc',n===2?'#eada23':'#d329d3').replaceAll('#0044ff',n===2?'#ffee22':'#f829f8');
}
test('LV next candidate fresh and repeated gestures',async({page})=>{
  test.setTimeout(0);
  const group=process.env.LV_PROOF_GROUP!, id=Number(process.env.LV_FRESH_ID), more=process.env.LV_REPEAT==='1';
  if (!['fixed-early','fixed-late','release-late'].includes(group)||!Number.isInteger(id)) throw Error('invalid fresh panel argument');
  const observer=['next-colors.js','click-observer.js'].map(file=>fs.readFileSync(path.join(process.env.LV_JOB!,file),'utf8')).join('\n');
  await page.addInitScript({content:`globalThis.lvClickHasTab=${group!=='release-late'};\n`+observer});
  const wire:TraceRow[]=[];
  observeNextWire(page,wire);
  const {relDir,input,panel,addressBar}=await runLiveProbeSetup(page,true);
  const work=path.join(OMNIPUS_HOME,'workspaces',await resolveWorkspaceId(page),'work',relDir);
  const aID=`${relDir}/a`, aPath=path.join(work,'index.html'), template=fs.readFileSync(path.join(work,'tone-b.html'),'utf8');
  fs.writeFileSync(aPath,clickPageFixture(probeFixture(fs.readFileSync(aPath,'utf8'),aID,440),aID));
  for (let n=1;n<=(more?3:1);n++) {
    const slug=`b-${n}`;
    fs.writeFileSync(path.join(work,`${slug}.html`),clickPageFixture(probeFixture(nextSyntheticTab(template,n),`${relDir}/${slug}`,510+55*(n-1)),`${relDir}/${slug}`));
  }
  await driveAgentToProbe(page,input,relDir,await assistantMessages(page).count());
  const panelOpeningAt=Date.now();
  await openLiveView(page,panel);
  const video=await assertLiveWebrtcSinkIsVideo(page), initialURL=await addressBar.inputValue();
  let active=await activeTab(panel);
  const takeOver=panel.getByRole('button',{name:/Take over/});
  if (await takeOver.isVisible()&&await takeOver.isEnabled()) await takeOver.click();
  const sound=panel.getByTestId('browser-live-mute-toggle');
  if (await sound.getAttribute('aria-pressed')!=='true') await sound.click();
  const live:ListenerSample[]=[];
  let firstObserved:FirstFrame|undefined;
  const getFirst=():FirstFrame|undefined=>firstObserved;
  await page.exposeFunction('lvDiagEmit',(row:ListenerSample)=>live.push(row));
  await page.exposeFunction('lvClickFirst',(frame:FirstFrame)=>{firstObserved??=frame;});
  const probe=fs.readFileSync(path.join(process.env.LV_JOB!,'listener-probe.js'),'utf8');
  await page.evaluate(`window.lvDiagProbe=(${probe.trimEnd().replace(/;$/, '')})`);
  await video.evaluate(async element=>{
    const w=window as any;
    w.lvDiagStop=await w.lvDiagProbe(element,w.lvDiagEmit);
    w.lvClickProbe.listen(element);
  });
  const sources=new PairedSources();
  let previousOpen:number|null=null, ordinal=1, stage='warm A';
  const complete=new Set<number>();
  try {
    await expect.poll(()=>{
      const a=sources.read(aID).slice(-3);
      return a.length===3&&a.every(s=>toneOn(s,440))&&(a[2].currentTime??0)>(a[0].currentTime??Infinity);
    },{timeout:10000,message:stage}).toBe(true);
    await expect.poll(()=>settledTone(sampleOrder(live.slice(-22).flatMap(r=>r.windows??[])),440,0,180),
      {timeout:15000,message:'warm A listener genuinely plays'}).not.toBeNull();
    const firstSize=()=>wire.find(r=>r.kind==='browser_viewport'&&r.direction==='out'&&r.epochMs>=panelOpeningAt);
    stage='wait for first real size send';
    await expect.poll(()=>Boolean(firstSize()),{intervals:[10,20,40],timeout:10000,message:stage}).toBe(true);
    const size=firstSize()!;
    if (group==='fixed-early') await clickWait(size.epochMs+260-Date.now());
    else {
      stage='wait until exact first size ACK plus 200 ms';
      await expect.poll(()=>nextAcks(wire,size).length,{timeout:10000,message:stage}).toBeGreaterThan(0);
      await clickWait(nextAcks(wire,size)[0].epochMs+200-Date.now());
    }
    for (;ordinal<=(more?3:1);ordinal++) {
      const n=ordinal, colors=['A','B','C','D'], slug=`b-${n}`, fixture=`${relDir}/${slug}`;
      if (previousOpen!==null) await clickWait(previousOpen+1960-Date.now());
      const wireFloor=wire.at(-1)?.wireSeq??0;
      stage='open and confirm new tab in the strip';
      active=await openAnotherTab(panel,active.button);
      const tabActiveAt=Date.now(), url=new URL(initialURL);
      const opened=wire.find(r=>r.wireSeq>wireFloor&&r.kind==='open'&&r.direction==='out');
      if (!opened) throw Error('tab opened without observed outbound wire command');
      url.pathname=url.pathname.replace(/(?:\/index\.html)?\/?$/,`/${slug}.html`);
      firstObserved=undefined;
      await addressBar.fill(url.href);
      await page.evaluate(({n,color,prior})=>(window as any).lvClickProbe.arm(n,color,prior),{n,color:colors[n],prior:colors[n-1]});
      stage='navigate and observe intended pixels';
      await addressBar.press('Enter');
      await expect(addressBar).toHaveValue(url.href);
      const addressShown=Date.now();
      await expect.poll(()=>sources.read(fixture).length,{timeout:10000,message:'target recorder active'}).toBeGreaterThan(0);
      await expect.poll(()=>firstObserved?.id===n,{timeout:12000,message:`independently labeled ${colors[n]} pixels presented`}).toBe(true);
      const presented=getFirst();
      if (!presented||presented.id!==n) throw Error('instrument: first picture receipt changed after observation');
      const picture=presented.epochMs;
      stage='first trusted locator click';
      const firstCall=Date.now();
      await browserLiveFrame(page).click();
      const firstEnd=Date.now();
      let retryAt:number|null=null;
      const hasFirst=()=>nextPointerPair(sourceReceipts().filter(r=>r.station==='click-source'&&r.fixture===fixture&&r.trusted&&r.epochMs>=firstCall-3&&r.xRatio>=.40&&r.xRatio<=.60),'pointerdown','pointerup');
      const firstDeadline=firstEnd+950;
      while (Date.now()<firstDeadline&&!hasFirst()) await clickWait(40);
      if (!hasFirst()) {
        retryAt=Date.now();
        const bounds=await browserLiveFrame(page).boundingBox();
        if (!bounds) throw Error('test instrument: frame has no bounds for independent control gesture');
        await browserLiveFrame(page).click({position:{x:bounds.width*.64,y:bounds.height*.5}});
        await clickWait(retryAt+900-Date.now());
      }
      const end=Date.now(), firstUntil=retryAt??end;
      const trace:TraceRow[]=await page.evaluate(()=>(window as any).lvClickProbe.drain());
      const firstTrace=trace.filter(r=>r.epochMs>=firstCall-3&&r.epochMs<firstUntil);
      const local=firstTrace.filter(r=>r.station==='click-panel'&&r.trusted&&r.insideFrame);
      const outlet=[...firstTrace,...wire.filter(r=>r.epochMs>=firstCall-3&&r.epochMs<firstUntil)]
        .filter(r=>(r.station==='click-wire'||r.station==='click-ws')&&r.direction==='out').sort((a,b)=>a.epochMs-b.epochMs);
      const source=sourceReceipts().filter(r=>r.station==='click-source');
      const findTarget=(f:string,begin:number,until:number,minX:number,maxX:number)=>nextPointerPair(source.filter(r=>r.fixture===f&&r.trusted&&
        r.epochMs>=begin-3&&r.epochMs<until&&r.xRatio>=minX&&r.xRatio<=maxX),'pointerdown','pointerup');
      const targetPair=findTarget(fixture,firstCall,firstUntil,.40,.60);
      const retryPair=retryAt===null?null:findTarget(fixture,retryAt,end,.60,.78);
      const wrong=[aID,...Array.from({length:n-1},(_,i)=>`${relDir}/b-${i+1}`)].some(f=>Boolean(findTarget(f,firstCall,firstUntil,.40,.60)));
      const localPair=nextPointerPair(local,'pointerdown','pointerup'), outgoingPair=nextPointerPair(outlet,'mouse_down','mouse_up');
      const prior=trace.findLast(r=>r.station==='click-panel'&&r.epochMs<(localPair?.[0]??firstCall));
      const notices=localPair&&prior?refusalTexts(trace,prior,localPair[0],firstUntil).length:0;
      const lateNotices=localPair&&prior&&retryAt!==null?refusalTexts(trace,prior,retryAt,end).length:0;
      const timelyPanels=trace.filter(r=>r.station==='click-panel'&&r.trigger==='interval'&&r.epochMs>=picture&&r.epochMs<firstUntil);
      const covered=timelyPanels.length>10&&timelyPanels[0].epochMs-picture<125&&firstUntil-timelyPanels.at(-1)!.epochMs<150&&
        timelyPanels.every((r,i)=>!i||r.epochMs-timelyPanels[i-1].epochMs<150);
      const ready=source.find(r=>r.fixture===fixture&&r.kind==='ready');
      const outcome=wrong?'wrong-target':localPair&&outgoingPair&&targetPair?'arrived':!localPair||!ready||ready.epochMs>firstCall||!covered?'OPEN':
        notices?'refused-visible':lateNotices?'OPEN-late-message':prior?.notice==='inputs-dropped'?'OPEN-inherited-notice':retryPair&&!targetPair?'lost-without-visible-message':'OPEN';
      const nav=wire.find(r=>r.wireSeq>opened.wireSeq&&r.kind==='navigate'&&r.direction==='out');
      clickSave({station:'next-click',epochMs:picture,id,group,ordinal:n,firstCall,firstEnd,end,picture,fixtureOrdinal:n,tabActiveAt,panelOpeningAt,
        expectedTab:active.key.replace(/^browser-tab-/,''),size,opened,nav:nav??null,rtpTimestamp:presented.rtpTimestamp,
        sourceRecorder:ready?.epochMs??null,addressShown,previousOpen,localPair,outgoingPair,targetPair,retryPair,notices,lateNotices,outcome});
      complete.add(n);
      previousOpen=opened.epochMs;
    }
  } finally {
    if (!complete.has(ordinal)&&ordinal<=(more?3:1)) clickSave({station:'next-open',epochMs:Date.now(),id,group,ordinal,stage,panelOpeningAt});
    for (const r of wire) clickSave(r);
    await page.evaluate(async()=>{await (window as any).lvDiagStop?.();});
  }
});
