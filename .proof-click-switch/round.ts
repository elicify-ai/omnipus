// Runner-only appended characterization. The source fixture keeps its original click and oscillator.
import { tapClickTransport, bindClickVideo } from './fixtures/first-late-viewer.mjs';
import { lateResult, readLines, size } from './fixtures/first-late-result.mjs';

const LATE_TEST='One first-click round with passive late-receipt observation';
const lateEnv=(k:string)=>{const v=process.env[k];if(!v)throw Error('missing diagnostic environment: '+k);return v;};
type LateVideo=HTMLVideoElement & {firstClick:{startAt():number;begin(n:number):number;
  waitPicture(n:number,t:number):Promise<{at:number;trial:number}|null>;result():{done:number|null;clickAt:number|null}|null;stop():void}};
function lateEmit(kind:string,data:Record<string,unknown>){
  const row=JSON.stringify({kind,version:lateEnv('LATE_VERSION'),...data});
  fs.appendFileSync(lateEnv('LATE_ROWS'),row+'\n');
  console.log('LATE_'+kind+' '+row);
}
function oneReplace(source:string,before:string,after:string) {
  const first=source.indexOf(before);
  if(first<0||source.lastIndexOf(before)!==first)throw Error('fixture_not_exact');
  return source.slice(0,first)+after+source.slice(first+before.length);
}
async function closeLateRound(panel:Locator){
  const buttons=panel.getByTestId(/^browser-tab-close-/);
  const originals=await buttons.evaluateAll(els=>els.map(el=>el.getAttribute('data-testid')).filter(Boolean));
  if(originals.length<2)throw Error('round close cannot verify both original tabs');
  for(const name of originals){
    const close=panel.getByTestId(name!);
    await close.click({timeout:4000});
    await expect(close).toHaveCount(0,{timeout:4500});
  }
  await expect(buttons).toHaveCount(1,{timeout:4500});
  if(originals.includes(await buttons.getAttribute('data-testid')))throw Error('original tab remains');
}

test(LATE_TEST,async({page},testInfo)=>{
  const trial=Number(lateEnv('LATE_BEGIN'))+testInfo.repeatEachIndex+1;
  const version=lateEnv('LATE_VERSION');
  test.setTimeout(110_000);
  let phase='init', take='not_due', takeAt:number|null=null, closed=false, trouble:string|null=null;
  let view:Locator|null=null, panel:Locator|null=null, data=null;
  let start=Date.now(), plannedFirst:number|null=null, controlAck=0;
  page.on('websocket',ws=>ws.on('framereceived',evt=>{
    const raw=typeof evt.payload==='string'?evt.payload:'';
    if(!raw.includes('browser_status')||!raw.includes('controlling'))return;
    try{const item=JSON.parse(raw);if(item.type==='browser_status'&&item.state==='controlling')controlAck=Date.now();}catch{return;}
  }));
  const cdpLog=lateEnv('LATE_CHROME_LOG'),gatewayLog=lateEnv('LATE_GATEWAY_LOG');
  let cdpStart=size(cdpLog),gwStart=size(gatewayLog);
  try {
    await page.addInitScript(tapClickTransport);
    phase='prepare_tab_A_and_B';
    const setup=await runLiveProbeSetup(page,true);
    panel=setup.panel;
    const dir=path.join(OMNIPUS_HOME,'workspaces',await resolveWorkspaceId(page),'work',setup.relDir);
    const bfile=path.join(dir,'tone-b.html');
    let html=fs.readFileSync(bfile,'utf8');
    const probe=fs.readFileSync(path.join(lateEnv('LATE_ASSETS'),'click-reading.js'),'utf8');
    html=oneReplace(html,'<div id="clickLayer">clicks:0</div>',
      '<div id="clickLayer">clicks:0</div><canvas id="click-reading" width="360" height="400" aria-hidden="true" style="position:fixed;top:0;left:0;width:60%;height:92%;pointer-events:none"></canvas><script>'+probe+'</script>');
    html=oneReplace(html,'        ensureAudio();','        window.clickProofAudio?.before();\n        ensureAudio();\n        window.clickProofAudio?.after(audioCtx);');
    fs.writeFileSync(bfile,html);
    phase='play_A';
    await driveAgentToProbe(page,setup.input,setup.relDir,await assistantMessages(page).count(),true);
    await openLiveView(page,panel);
    view=await assertLiveWebrtcSinkIsVideo(page);
    if(await view.evaluate(v=>(v as HTMLVideoElement).muted)) await panel.getByTestId('browser-live-mute-toggle').click({timeout:3500});
    await expect.poll(()=>view!.evaluate(v=>(v as HTMLVideoElement).muted),{timeout:5000}).toBe(false);
    await assertAudioSignal(view,testInfo);
    const a=await activeTab(panel), address=new URL(await setup.addressBar.inputValue());
    expect(address.pathname).toContain('/preview/');
    address.pathname=address.pathname.replace(/(?:\/index\.html)?\/?$/,'/tone-b.html');
    address.searchParams.set('clickTrial',String(trial));
    await view.evaluate(bindClickVideo);
    phase='open_B';start=Date.now();cdpStart=size(cdpLog);gwStart=size(gatewayLog);
    await openAnotherTab(panel,a.button);
    if(version==='R'){
      phase='release_take_control';
      const button=panel.getByRole('button',{name:/^Take over|^Someone else is currently driving/});
      const glow=panel.getByTestId('browser-live-glow');
      if(await button.isVisible()&&await button.isEnabled()) {await button.click({timeout:3000});take='explicit_button';}
      else take='automatic_on_open';
      await expect(glow).toHaveAttribute('data-visual-state','you-driving',{timeout:4500});
      await expect.poll(()=>controlAck,{timeout:4500}).toBeGreaterThan(0);
      takeAt=controlAck;
    } else take='not_present_in_N';
    phase='view_geometry';
    const box=await view.boundingBox({timeout:3500});
    if(!box||box.width<10||box.height<10)throw Error('no visible video');
    phase='navigate_B';
    await setup.addressBar.fill(address.href,{timeout:3500});
    const prep=await view.evaluate((v,n)=>(v as LateVideo).firstClick.begin(n),trial);
    await setup.addressBar.press('Enter',{timeout:3500});
    phase='first_B_picture';
    const first=await view.evaluate((v,[n,t])=>(v as LateVideo).firstClick.waitPicture(n,t),[trial,prep]);
    if(!first||first.at<prep||first.trial!==trial)throw Error('no fresh named B picture');
    plannedFirst=first.at;
    phase='trusted_viewer_click';
    await new Promise(resolve=>setTimeout(resolve,Math.max(0,first.at+75-Date.now())));
    await page.mouse.click(box.x+box.width/2,box.y+box.height/2,{button:'left',clickCount:1});
    phase='observe_15_seconds';
    await new Promise(resolve=>setTimeout(resolve,15120));
    data=await view.evaluate(v=>(v as LateVideo).firstClick.result());
    if(!data?.done)throw Error('incomplete observation');
  } catch {trouble=phase;}
  const verdict=lateResult(data,trial,readLines(gatewayLog,gwStart),readLines(cdpLog,cdpStart),start);
  if(view){
    try{await view.evaluate(v=>(v as LateVideo).firstClick.stop(),null,{timeout:2500});}
    catch{trouble??='observer_cleanup_unproved';}
  }
  if(panel){
    try{await closeLateRound(panel);closed=true;}
    catch{trouble??='close_all_tabs_unproved';}
  }
  lateEmit('ROW',{trial,close_proved:closed,checkpoint:trouble,take_control:take,take_control_verified_at:takeAt,
    planned_picture_to_click_ms:75,first_B_picture_at:plannedFirst,...verdict});
  if(trouble)throw Error('LATE_ROUND_FAILED '+trouble);
});
