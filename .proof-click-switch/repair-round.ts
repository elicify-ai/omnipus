// Runner-only proof. All input is through the real panel and actual viewer pointer.
import { tapClickTransport, bindClickVideo } from './fixtures/first-late-viewer.mjs';
import { judgeRepair, readLines, size } from './fixtures/first-repair-result.mjs';

const REPAIR_PROOF='Repair proof: trusted first gesture and wrong-tab guard';
const proofEnv=(key:string)=>{const v=process.env[key];if(!v)throw Error('missing diagnostic environment: '+key);return v;};
type ProofPic={at:number;trial:number;load:number;down:number;up:number;click:number;persist:boolean;n:number;pattern:number;audio:number};
type ProofVideo=HTMLVideoElement & {firstClick:{startAt():number;begin(n:number,tabKey:string):number;latest():ProofPic|null;
  waitPicture(n:number,t:number):Promise<ProofPic|null>;result():{first:ProofPic|null;done:number|null}|null;stop():void}};
function emitProof(row:Record<string,unknown>){
  const body=JSON.stringify({version:proofEnv('LATE_VERSION'),audio:proofEnv('PROOF_AUDIO'),mode:proofEnv('PROOF_MODE'),...row});
  fs.appendFileSync(proofEnv('LATE_ROWS'),body+'\n');console.log('LATE_ROW '+body);
}
function proofReplace(original:string,before:string,after:string){
  if(original.split(before).length!==2)throw Error('fixture instrumentation anchor does not match exact source');
  return original.replace(before,after);
}
function rewriteProof(source:string,probe:string,trial:number|null,sound:boolean){
  const marker='<canvas id="click-reading" width="360" height="400" aria-hidden="true" style="position:fixed;top:0;left:0;width:60%;height:92%;pointer-events:none"></canvas>';
  const controlled=trial===null?'':`window.clickProofTrial=${trial};`;
  source=proofReplace(source,'<div id="clickLayer">clicks:0</div>',`<div id="clickLayer">clicks:0</div>${marker}<script>${controlled}${probe}</script>`);
  source=proofReplace(source,'        ensureAudio();',sound?'        window.clickProofAudio?.before();\n        ensureAudio();\n        window.clickProofAudio?.after(audioCtx);':'        // This arm makes no sound in B.');
  if(!sound)source=proofReplace(source,"        if (audioCtx.state === 'suspended') { audioCtx.resume(); }",'        // B has no AudioContext.');
  return source;
}

const proofReady=(video:Locator)=>video.evaluate(v=>{
  const panel=v.closest('[data-input-mode]');
  return panel?.getAttribute('data-input-state')==='ready'&&!panel.getAttribute('data-input-blocked-by');
});
async function checkTrial(page:Page,panel:Locator,video:Locator,bar:Locator,base:URL,a:Awaited<ReturnType<typeof activeTab>>,aid:number,trial:number,mode:string){
  const gw=proofEnv('LATE_GATEWAY_LOG'),cdp=proofEnv('LATE_CHROME_LOG');
  const goff=size(gw),coff=size(cdp);let stage='A_picture_before', fault:string|null=null;
  let before=null,after=null,bBefore=null,data=null,opened:Awaited<ReturnType<typeof activeTab>>|null=null,closed=false;
  const sound=proofEnv('PROOF_AUDIO')==='sound';
  try {
    await expect(a.button).toHaveAttribute('aria-pressed','true',{timeout:4500});
    before=await video.evaluate((v,[n,t])=>(v as ProofVideo).firstClick.waitPicture(n,t),[aid,Date.now()-400]);
    if(!before||before.trial!==aid)throw Error('A picture not proved');
    stage='open_B';
    opened=await openAnotherTab(panel,a.button);
    if(opened.key===a.key||!/^browser-tab-(?!close-).+/.test(opened.key)){opened=null;throw Error('unowned B');}
    const target=new URL(base);target.searchParams.set('clickTrial',String(trial));
    await bar.fill(target.href,{timeout:3500});
    const navigated=Date.now();
    await bar.press('Enter',{timeout:3500});
    stage='warm_B_while_ready';
    const initial=await video.evaluate((v,[n,t])=>(v as ProofVideo).firstClick.waitPicture(n,t),[trial,navigated]);
    if(!initial||initial.n!==0)throw Error('clean B picture not proved');
    await expect.poll(()=>proofReady(video),{timeout:4500}).toBe(true);
    const box=await video.boundingBox({timeout:4000});
    if(!box||box.width<10||box.height<10)throw Error('viewer geometry unproved');
    const point=[box.x+box.width/2,box.y+box.height/2] as const;
    await page.mouse.click(...point,{button:'left',clickCount:1});
    await expect.poll(async()=>{
      const p=await video.evaluate(v=>(v as ProofVideo).firstClick.latest()); bBefore=p;
      return p?[p.trial,p.n,p.pattern,p.audio]:null;
    },{timeout:5000,intervals:[40,60,100]}).toEqual([trial,3,0o123,sound?3:0]);
    if(mode!=='stable_double'){
      stage='return_to_A_before_measured_switch';
      const returned=Date.now();
      await a.button.click({timeout:3500});
      await expect(a.button).toHaveAttribute('aria-pressed','true',{timeout:4500});
      const currentA=await video.evaluate((v,[n,t])=>(v as ProofVideo).firstClick.waitPicture(n,t),[aid,returned]);
      if(!currentA||currentA.load!==before.load||currentA.n!==before.n)throw Error('A changed during preparation');
      await expect.poll(()=>proofReady(video),{timeout:4500}).toBe(true);
    }
    stage='measured_switch';
    const tabBox=mode==='stable_double'?null:await opened.button.boundingBox({timeout:3500});
    if(mode!=='stable_double'&&!tabBox)throw Error('B tab geometry unproved');
    const prep=await video.evaluate((v,[n,key])=>(v as ProofVideo).firstClick.begin(n,key),[trial,opened.key]);
    if(tabBox)await page.mouse.click(tabBox.x+tabBox.width/2,tabBox.y+tabBox.height/2);
    if(mode!=='before'){
      stage='first_B_picture';
      const first=await video.evaluate((v,[n,t])=>(v as ProofVideo).firstClick.waitPicture(n,t),[trial,prep]);
      if(!first||first.at<prep||first.trial!==trial)throw Error('fresh B picture unproved');
    }
    stage='one_trusted_action';
    // No gate wait, no delay and no synthetic DOM event in the measured window.
    if(mode==='double'||mode==='stable_double')await page.mouse.dblclick(...point,{button:'left'});
    else await page.mouse.click(...point,{button:'left',clickCount:1});
    stage='four_second_observation';
    await new Promise(resolve=>setTimeout(resolve,4120));
    data=await video.evaluate(v=>(v as ProofVideo).firstClick.result());
    if(!data?.done)throw Error('observation incomplete');
  }catch{fault=stage;}
  if(opened){
    const ordinal=opened.key.slice('browser-tab-'.length), floor=Date.now();
    try{
      const initial=await tabButtons(panel).count();
      await panel.getByTestId(`browser-tab-close-${ordinal}`).click({timeout:3500});
      await expect(opened.button).toHaveCount(0,{timeout:4500});
      await expect(tabButtons(panel)).toHaveCount(initial-1,{timeout:4500});
      closed=true;
      await expect(a.button).toHaveAttribute('aria-pressed','true',{timeout:4000});
      after=await video.evaluate((v,[n,t])=>(v as ProofVideo).firstClick.waitPicture(n,t),[aid,floor]);
    }catch{fault??='close_B_or_return_A_unproved';}
  }
  const flags=readLines(cdp).rows.filter(e=>e.kind==='chrome_argv'&&typeof e.disable_audio_output==='boolean').map(e=>e.disable_audio_output);
  const verdict=judgeRepair({mode,sound,d:data,aBefore:before,aAfter:after,bBefore,trial,gateway:readLines(gw,goff),chrome:readLines(cdp,coff),
    flag:new Set(flags).size===1?flags.at(-1):null});
  emitProof({trial,closed,checkpoint:fault,...verdict});
  if(fault||!closed)throw Error('LATE_ROUND_FAILED '+(fault??'close_B_unproved'));
}

test(REPAIR_PROOF,async({page},testInfo)=>{
  const mode=proofEnv('PROOF_MODE'),sound=proofEnv('PROOF_AUDIO')==='sound';
  const begin=Number(proofEnv('LATE_BEGIN')),count=Number(proofEnv('PROOF_COUNT'));
  const aid=900+Math.floor(begin/2);
  expect(['core','before','double','stable_double']).toContain(mode);
  test.setTimeout(180_000);
  await page.addInitScript(tapClickTransport);
  const s=await runLiveProbeSetup(page,true);
  const dir=path.join(OMNIPUS_HOME,'workspaces',await resolveWorkspaceId(page),'work',s.relDir);
  const probe=fs.readFileSync(path.join(proofEnv('LATE_ASSETS'),'click-reading.js'),'utf8');
  for(const [name,id,audio] of [['index.html',aid,true],['tone-b.html',null,sound]] as const){
    const f=path.join(dir,name);
    fs.writeFileSync(f,rewriteProof(fs.readFileSync(f,'utf8'),probe,id,audio));
  }
  await driveAgentToProbe(page,s.input,s.relDir,await assistantMessages(page).count(),true);
  await openLiveView(page,s.panel);
  const video=await assertLiveWebrtcSinkIsVideo(page);
  if(await video.evaluate(v=>(v as HTMLVideoElement).muted))await s.panel.getByTestId('browser-live-mute-toggle').click({timeout:3500});
  await expect.poll(()=>video.evaluate(v=>(v as HTMLVideoElement).muted),{timeout:5000}).toBe(false);
  await assertAudioSignal(video,testInfo);
  await video.evaluate(bindClickVideo);
  const a=await activeTab(s.panel), base=new URL(await s.addressBar.inputValue());
  expect(base.pathname).toContain('/preview/');
  base.pathname=base.pathname.replace(/(?:\/index\.html)?\/?$/,'/tone-b.html');
  for(let trial=begin+1;trial<=begin+count;trial++)await checkTrial(page,s.panel,video,s.addressBar,base,a,aid,trial,mode);
  await video.evaluate(v=>(v as ProofVideo).firstClick.stop());
});
