// Appended to the exact Mac spec in runner scratch; no original assertion or app code is edited.
import { installTabsReceiver, classify, sourceHz } from './fixtures/tab-limit-receiver.mjs';
import tabNative from './fixtures/tab-limit-native.cjs';

const TAB_LIMIT_TITLE = 'Tab output retention: real close, pause and retained-playing control';
const TAB_COUNT = 20;
const TAB_MEMORY = "The browser can't continue because this machine is low on memory; close a browser tab you don't need, then retry.";
const TAB_ASSETS = ['tabs-source.js','tone-330.wav','tone-660.wav','tone-1320.wav'] as const;

type TabAudit = {responded:number; playing:number; paused:number; running:number; suspended:number; pending:number; error:number};
type TabPicture = {ordinal:number;state:number;frame:number;frameAgeMs:number;audit:TabAudit|null};
type TabMark = {ordinal:number;frame:number;sample:number};
type TabSample = {rms:number|null;peak_rms:number|null;frequency_hz:number|null;voiced_windows:number;
  valid_windows:number;expected_windows:number;sample_rate:number;fresh_picture:boolean;viewer_unmuted:boolean;source_state:number|null};
type TabCaseVideo = HTMLVideoElement & {limitTabs:{inspect():TabPicture|null;mark(ordinal:number):TabMark;
  read(mark:TabMark):TabSample|null;close():Promise<void>}};
type TabRow = {ordinal:number; outcome:string; sourceProgress:boolean; verifiedAction:boolean; sourceState:number|null;
  checkpoint:number; receiver:TabSample|null; openStrip:number; action:'close'|'pause'|'none'|'leave_running'|'suspend'; phase:'prime'|'probe';
  retained:TabAudit|null};

function emitTab(kind:string, fields:Record<string,unknown>) {
  const body=JSON.stringify({arm:process.env.TABS_ARM, ...fields});
  fs.appendFileSync(process.env.TABS_ROWS as string,JSON.stringify({kind,...JSON.parse(body)})+'\n');
  console.log(`TABS_${kind} ${body}`);
}

function tabFixtureURL(base:string, ordinal:number, mode:string, probe=false) {
  const url = new URL(base);
  url.searchParams.set('ordinal',String(ordinal));
  url.searchParams.set('mode',mode);
  if (probe) url.searchParams.set('probe','1');
  return url.href;
}

async function tabPicture(video:Locator):Promise<TabPicture|null> {
  return video.evaluate(el=>(el as TabCaseVideo).limitTabs.inspect());
}

async function matchesTab(video:Locator, ordinal:number, state?:number) {
  let picture:TabPicture|null = null;
  await expect.poll(async()=>{
    picture=await tabPicture(video);
    return picture?.ordinal===ordinal && picture.frameAgeMs<=1500 && (state===undefined || picture.state===state);
  },{message:`tab ${ordinal}: fresh decoded fixture picture and requested source state`,timeout:10000,intervals:[100,200,300]}).toBe(true);
  return picture!;
}

async function openTabThroughStrip(page:Page,panel:Locator,previous:Locator) {
  const before=await tabButtons(panel).count();
  const open=panel.getByRole('button',{name:'Open new tab'});
  const memory=page.getByText(TAB_MEMORY,{exact:true});
  await open.click({timeout:5000});
  let admitted:string='waiting';
  await expect.poll(async()=>{
    const count=await tabButtons(panel).count();
    if(count===before+1) return 'opened';
    if(count!==before) return 'unexpected_count';
    return await memory.first().isVisible() ? 'memory_refused' : 'waiting';
  },{message:'tab strip must add exactly one page or display the real memory refusal',timeout:8500,intervals:[100,200,300]}).toMatch(/^(opened|memory_refused)$/);
  admitted = await tabButtons(panel).count()===before+1 ? 'opened' : 'memory_refused';
  if(admitted==='memory_refused') return null;
  await expect(previous).toHaveAttribute('aria-pressed','false');
  return activeTab(panel);
}

async function waitForRealStartPage(video:Locator) {
  // Same start-page evidence as the exact S9 trace (not just URL metadata or black pixels).
  await expect.poll(()=>video.evaluate(el=>{
    const v=el as HTMLVideoElement;
    if(!v.videoWidth || !v.videoHeight || v.readyState<2) return false;
    const c=document.createElement('canvas'); c.width=160; c.height=96;
    const ctx=c.getContext('2d',{willReadFrequently:true});
    if(!ctx) return false;
    ctx.drawImage(v,0,0,160,96);
    const bg=ctx.getImageData(32,72,1,1).data;
    if(Math.max(bg[0],bg[1],bg[2])>19) return false;
    const pixels=ctx.getImageData(0,0,160,96).data;
    let gold=0;
    for(let i=0;i<pixels.length;i+=4) if(Math.abs(pixels[i]-212)<=24 && Math.abs(pixels[i+1]-175)<=24 && Math.abs(pixels[i+2]-55)<=24) ++gold;
    return gold>=4;
  }),{message:'new tab start page decoded before navigating the real address bar',timeout:8500,intervals:[100,200,300]}).toBe(true);
}

async function measureTab(page:Page, video:Locator, ordinal:number) {
  await matchesTab(video,ordinal,0);
  await browserLiveFrame(page).click({timeout:5000});
  // A fast click acknowledgement is not proof of actual media clock movement.
  const started=Date.now();
  let picture:TabPicture|null=null;
  for (;;) {
    picture=await tabPicture(video);
    if(picture?.ordinal===ordinal && (picture.state===2 || picture.state===6)) break;
    if(Date.now()-started>=2200) break;
    await new Promise(resolve=>setTimeout(resolve,100));
  }
  const mark=await video.evaluate((el,n)=>(el as TabCaseVideo).limitTabs.mark(n),ordinal);
  let receiver:TabSample|null=null;
  const end=Date.now()+4200;
  do {
    await new Promise(resolve=>setTimeout(resolve,160));
    receiver=await video.evaluate((el,index)=>(el as TabCaseVideo).limitTabs.read(index),mark);
    if(receiver?.fresh_picture && receiver.valid_windows===60) break;
  } while(Date.now()<end);
  picture=await tabPicture(video);
  const sourceState=picture?.ordinal===ordinal ? picture.state : null;
  const outcome=classify(receiver,sourceHz(ordinal));
  return {outcome,receiver,sourceState,sourceProgress:sourceState===2,checkpoint:Date.now()};
}

// Characterization test. O is the required positive control, not a bypass of the limit.
test(TAB_LIMIT_TITLE, async ({page})=>{
  const mode=process.env.TABS_ARM as string;
  expect(['K','P','O','Q-run','Q-suspend']).toContain(mode);
  test.setTimeout(520_000);
  const {relDir,input,panel,addressBar}=await runLiveProbeSetup(page,false);
  const assets=process.env.TABS_ASSETS as string;
  const workDir=path.join(OMNIPUS_HOME,'workspaces',await resolveWorkspaceId(page),'work',relDir);
  fs.copyFileSync(path.join(assets,'source.html'),path.join(workDir,'index.html'));
  for(const name of TAB_ASSETS) fs.copyFileSync(path.join(assets,name),path.join(workDir,name));
  fs.copyFileSync(new URL('./fixtures/live-sound-pcm-worklet.js',import.meta.url),path.join(workDir,pcmWorkletName));
  await driveAgentToProbe(page,input,relDir,await assistantMessages(page).count(),false);
  await openLiveView(page,panel);
  const video=await assertLiveWebrtcSinkIsVideo(page);
  const neutral=await activeTab(panel);
  const base=await addressBar.inputValue();
  expect(new URL(base).pathname).toContain('/preview/');
  const assetURL=new URL(base);
  assetURL.pathname=assetURL.pathname.replace(/(?:\/index\.html)?\/?$/,`/${pcmWorkletName}`);
  await panel.getByTestId('browser-live-mute-toggle').click();
  await expect.poll(()=>video.evaluate(el=>(el as HTMLVideoElement).muted)).toBe(false);
  await video.evaluate(installTabsReceiver,assetURL.pathname+assetURL.search);
  await matchesTab(video,0,0);
  const initialOpen=await tabButtons(panel).count();
  const armStart=Date.now();
  const rows:TabRow[]=[];
  let memoryRefusedAt:number|null=null, blockedPrimeAt:number|null=null, probeOnNeutral=false;
  const action = mode==='K'?'close':mode==='P'?'pause':mode==='Q-run'?'leave_running':mode==='Q-suspend'?'suspend':'none';
  try {
    for(let ordinal=1;ordinal<=TAB_COUNT+1;ordinal++) {
      const ordinalStart=Date.now();
      let finalProbe=ordinal===TAB_COUNT+1 || blockedPrimeAt!==null;
      const previous=await activeTab(panel);
      let opened=await openTabThroughStrip(page,panel,previous.button);
      if(!opened) {
        memoryRefusedAt=ordinal;
        emitTab('MEMORY',{ordinal,admitted_primers:rows.length,strip_open:await tabButtons(panel).count()});
        if(!rows.length) break;
        // Cannot open another tab. Use the already-present neutral tab for one
        // explicitly labelled probe without closing playing peers or raising the gate.
        await neutral.button.click({timeout:5000});
        await expect(neutral.button).toHaveAttribute('aria-pressed','true');
        opened=neutral;
        finalProbe=true;
        probeOnNeutral=true;
      } else {
        await waitForRealStartPage(video);
      }
      const href=tabFixtureURL(base,ordinal,mode,finalProbe);
      await addressBar.fill(href);
      await addressBar.press('Enter');
      const sample=await measureTab(page,video,ordinal);
      const measurement=tabNative.snapshot(tabNative.read(process.env.TABS_CHROME_LOG,Date.now()),sample.checkpoint,ordinalStart,Date.now());
      let retained:TabAudit|null=null;
      if(finalProbe) {
        const deadline=Date.now()+3000;
        while(Date.now()<deadline) {
          const picture=await tabPicture(video);
          if(picture?.ordinal===ordinal && picture.frameAgeMs<=1500 && picture.audit) {retained=picture.audit;break;}
          await new Promise(resolve=>setTimeout(resolve,150));
        }
      }
      const row:TabRow={ordinal,...sample,action:finalProbe?'none':action,openStrip:await tabButtons(panel).count(),
        phase:finalProbe?'probe':'prime',retained,verifiedAction:false};
      // Publish receiver evidence before asking the product to close/pause it.
      emitTab('READING',{...row,frequency_target_hz:sourceHz(ordinal),...measurement});
      rows.push(row);
      if(finalProbe) break;
      if(mode!=='O' && !(row.sourceProgress||row.outcome==='audible')) {
        blockedPrimeAt=ordinal;
        emitTab('UNPROVED_PRIME',{ordinal,action,outcome:row.outcome});
        continue; // measure one more fresh probe, but do not claim this arm was primed
      }
      if(mode==='K') {
        const expected=row.openStrip-1, key=opened.key;
        if(!key.startsWith('browser-tab-') || key.startsWith('browser-tab-close-')) throw Error('diagnostic tab has no real close control');
        await panel.getByTestId(`browser-tab-close-${key.slice('browser-tab-'.length)}`).click({timeout:5000});
        await expect(panel.getByTestId(key),`close must remove the exact played tab ${ordinal}`).toHaveCount(0,{timeout:8500});
        await expect(tabButtons(panel),`close must leave exactly ${expected} tabs`).toHaveCount(expected,{timeout:8500});
      } else if(mode!=='O') {
        await browserLiveFrame(page).click({timeout:5000});
        await matchesTab(video,ordinal,mode==='P'?3:mode==='Q-run'?4:5);
      }
      row.verifiedAction=true;
      emitTab('ACTION',{ordinal,action,verified:true,source_played:row.sourceProgress||row.outcome==='audible',strip_after:await tabButtons(panel).count()});
    }
  } finally {
    const primers=rows.filter(r=>r.phase==='prime');
    const final=rows.find(r=>r.phase==='probe');
    const checked=primers.filter(r=>r.verifiedAction).length;
    const played=primers.filter(r=>r.sourceProgress||r.outcome==='audible').length;
    const firstSilent=rows.find(r=>r.outcome==='silent')?.ordinal ?? null;
    const {retained}=final ?? {};
    const nativeData=tabNative.read(process.env.TABS_CHROME_LOG,Date.now());
    const last=tabNative.snapshot(nativeData,final?.checkpoint ?? null,armStart,Date.now());
    emitTab('TRACE',{primed:primers.length,checked,played,initial_open:initialOpen,initial_sound:rows[0]?.outcome??null,
      first_new_silent_ordinal:firstSilent,first_new_silent_verified_source:rows.find(r=>r.outcome==='silent' && r.sourceProgress)?.ordinal??null,
      memory_refused_at:memoryRefusedAt,unproved_prime_at:blockedPrimeAt,probe_on_neutral:probeOnNeutral,probe_ordinal:final?.ordinal??null,
      probe_outcome:final?.outcome??'unmeasurable',probe_rms:final?.receiver?.rms??null,probe_source_state:final?.sourceState??null,
      final_strip_open:final?.openStrip??null,retained:retained??null,...last});
  }
  const primers=rows.filter(r=>r.phase==='prime'), final=rows.find(r=>r.phase==='probe');
  expect(final?.outcome,'probe must have valid receiver evidence for its own decoded tab').toMatch(/^(audible|silent)$/);
  expect(rows[0]?.outcome,'first source must be audibly received as a clean microphone-free control').toBe('audible');
  expect(rows.every(r=>!/^(unmeasurable|other_audio|faint)$/.test(r.outcome)),'every ordinal needs a usable source-matched decision').toBe(true);
  if(memoryRefusedAt===null) expect(primers).toHaveLength(TAB_COUNT);
  else expect(primers.length,'real memory refusal preserves all admitted priming trials').toBe(memoryRefusedAt-1);
  expect(primers.filter(r=>r.verifiedAction)).toHaveLength(primers.length);
  if (mode!=='O') expect(primers.filter(r=>r.sourceProgress||r.outcome==='audible'),'each tab really played before close/pause').toHaveLength(primers.length);
  expect(final?.retained?.responded,'retained-source census').toBe(mode==='K'?0:primers.length);
  if(mode==='P') expect(final?.retained?.paused,'each retained media element actually paused').toBe(primers.length);
  if(mode==='Q-run') expect(final?.retained?.running,'each retained source context stays running without its oscillator').toBe(primers.length);
  if(mode==='Q-suspend') expect(final?.retained?.suspended,'each retained context actually suspended').toBe(primers.length);
  if(mode==='O') {
    expect(final?.retained?.playing,'all admitted O sources must still be advancing; native refusal alone is not full O coverage').toBe(primers.length);
    expect((final?.retained?.paused??-1)+(final?.retained?.running??-1)+(final?.retained?.suspended??-1),'O takes no pause or stop action').toBe(0);
    expect(final?.outcome,'O positive control must make the next receiver tab digitally silent').toBe('silent');
  }
});
