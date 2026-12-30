// Characterization only; appended in the hosted test copy, not product code.
import { bindClickVideo, tapClickTransport } from './fixtures/first-click-viewer.mjs';
import { clickStage, collectChrome, collectGateway, makeClickRow, readLines, size } from './fixtures/first-click-evidence.mjs';

const FIRST_CLICK_TITLE = 'First trusted click after a real tab and decoded picture';
type FirstPicture = {at:number;trial:number;load:number;down:number;up:number;click:number;persist:boolean};
type FirstView = HTMLVideoElement & {firstClick:{startAt():number;begin(trial:number):number;
  waitPicture(trial:number,since:number):Promise<FirstPicture|null>;finished():boolean;
  result():{first:FirstPicture|null;clickAt:number|null;done:number|null;wire:unknown[]}|null;stop():void}};
const clickEnv=(key:string)=>{const value=process.env[key];if(!value)throw Error('missing diagnostic environment');return value;};

function clickEmit(kind:string,fields:Record<string,unknown>) {
  const row=JSON.stringify({kind,version:clickEnv('CLICK_VERSION'),delay_ms:Number(clickEnv('CLICK_DELAY')),...fields});
  fs.appendFileSync(clickEnv('CLICK_ROWS'),row+'\n');
  console.log(`CLICK_${kind} ${row}`);
}

async function tryFirstClick(page:Page,panel:Locator,video:Locator,addressBar:Locator,trial:number,delay:number,
                             base:string,neutral:Awaited<ReturnType<typeof activeTab>>) {
  const gatewayLog=clickEnv('CLICK_GATEWAY_LOG'), chromeLog=clickEnv('CLICK_CHROME_LOG');
  let phase='neutral_tab_not_ready', closeProof='not_opened', fault:string|null=null, datum=null;
  let own:Awaited<ReturnType<typeof activeTab>>|null=null;
  let tried=false, canContinue=true, pressCallAt:number|null=null;
  const gatewayOffset=size(gatewayLog), chromeOffset=size(chromeLog);
  try {
    await expect(neutral.button).toHaveAttribute('aria-pressed','true',{timeout:4500});
    const born=Date.now();
    phase='open_new_tab_not_proved';
    own=await openAnotherTab(panel,neutral.button);
    if(own.key===neutral.key||!/^browser-tab-(?!close-).+/.test(own.key)){own=null;throw Error('unowned tab');}
    phase='real_start_picture_not_proved';
    await expect.poll(()=>video.evaluate(el=>(el as FirstView).firstClick.startAt()),
      {timeout:8500,intervals:[50,75,125,200]}).toBeGreaterThanOrEqual(born);
    const href=new URL(base);href.searchParams.set('clickTrial',String(trial));
    // Locate the actual viewer surface before navigation, never after the first picture.
    phase='picture_surface_unavailable';
    const box=await video.boundingBox({timeout:2500});
    if(!box||box.width<10||box.height<10) throw Error('no visible video geometry');
    phase='address_bar_not_driven';
    await addressBar.fill(href.href,{timeout:3500});
    const prep=await video.evaluate((el,n)=>(el as FirstView).firstClick.begin(n),trial,{timeout:2500});
    await addressBar.press('Enter',{timeout:3500});
    phase='fixture_picture_not_decoded';
    const first=await video.evaluate((el,[n,t])=>(el as FirstView).firstClick.waitPicture(n,t),[trial,prep],{timeout:2500});
    if(!first||first.trial!==trial||first.at<prep) throw Error('no fresh named fixture picture');
    if(delay) await new Promise(resolve=>setTimeout(resolve,Math.max(0,first.at+delay-Date.now())));
    phase='single_viewer_click_failed';
    // Exactly one real trusted gesture via the viewer browser. No retry, force, or gate wait.
    tried=true;pressCallAt=Date.now();
    await page.mouse.click(box.x+box.width/2,box.y+box.height/2,{button:'left',clickCount:1});
    phase='three_second_observation_incomplete';
    // Don't query the locator on every sample; sampling runs in the viewer on absolute deadlines.
    await new Promise(resolve=>setTimeout(resolve,3070));
    datum=await video.evaluate(el=>(el as FirstView).firstClick.result(),null,{timeout:2500});
    if(!datum?.done) throw Error('window did not complete');
  } catch {
    fault=phase;
    if(tried&&!datum) {
      try {datum=await video.evaluate(el=>(el as FirstView).firstClick.result(),null,{timeout:1500});}
      catch {canContinue=false;}
    }
    if(!own) canContinue=false; // Never guess which tab to close.
  }
  const through=datum?.done??Date.now(), press=datum?.clickAt??pressCallAt??through;
  const chrome=collectChrome(readLines(chromeLog,chromeOffset),trial,datum?.first?.at??press,press,through);
  const gateway=collectGateway(readLines(gatewayLog,gatewayOffset),datum?.wire??[],press,through);
  const evidence=makeClickRow(datum,gateway,chrome);
  if(fault&&evidence.classification==='unjudged'&&evidence.reason==='no_trusted_viewer_press') evidence.reason=fault;
  const stage=clickStage(evidence), missing=evidence.classification.startsWith('not_arrived');
  // Emit the stage hint immediately; a matched gateway/Chrome record is evidence, an absent log is not.
  if(missing) clickEmit('MISS',{trial,classification:evidence.classification,first_picture_to_press_ms:evidence.first_picture_to_press_ms,
    last_stage:stage,visible_lines:evidence.relevant_lines,explicit_loss_notice:evidence.explicit_loss_notice});
  if(own){
    closeProof='not_verified';
    try {
      const id=own.key.slice('browser-tab-'.length), count=await tabButtons(panel).count();
      await panel.getByTestId(`browser-tab-close-${id}`).click({timeout:3500});
      await expect(own.button).toHaveCount(0,{timeout:4500});
      await expect(tabButtons(panel)).toHaveCount(count-1,{timeout:4500});
      closeProof='verified';
    } catch {canContinue=false;}
  }
  const {wire,chrome:chromeFlow,gateway:gatewayFlow,viewer_events,...result}=evidence;
  clickEmit('ROW',{trial,attempted:tried,close:closeProof,setup_fault:fault,pulse_requested_at:pressCallAt,...result,
    gateway:gatewayFlow.refusals,last_stage:stage,
    ...((missing||evidence.classification==='unjudged')?{click_path:{wire,chrome:chromeFlow,gateway:gatewayFlow,viewer_events}}:{})});
  return canContinue;
}

test(FIRST_CLICK_TITLE, async ({page},testInfo)=>{
  const delay=Number(clickEnv('CLICK_DELAY')), begin=Number(clickEnv('CLICK_BEGIN')), count=Number(clickEnv('CLICK_COUNT'));
  const playing=clickEnv('CLICK_ARM')==='playing';
  expect([0,1000]).toContain(delay);
  expect(count).toBe(playing?10:25);
  expect(Number.isInteger(begin)&&begin<125&&begin>=0&&begin%count===0).toBe(true);
  test.setTimeout(300_000);
  await page.addInitScript(tapClickTransport);
  const {relDir,input,panel,addressBar}=await runLiveProbeSetup(page,false);
  const workDir=path.join(OMNIPUS_HOME,'workspaces',await resolveWorkspaceId(page),'work',relDir);
  const assets=clickEnv('CLICK_ASSETS');
  const filename=playing?'first-click.html':'index.html';
  fs.copyFileSync(path.join(assets,'source.html'),path.join(workDir,filename));
  fs.copyFileSync(path.join(assets,'first-click-source.js'),path.join(workDir,'first-click-source.js'));
  await driveAgentToProbe(page,input,relDir,await assistantMessages(page).count(),playing);
  await openLiveView(page,panel);
  const video=await assertLiveWebrtcSinkIsVideo(page);
  const neutral=await activeTab(panel), base=new URL(await addressBar.inputValue());
  expect(base.pathname).toContain('/preview/');
  if(playing){
    if(await video.evaluate(el=>(el as HTMLVideoElement).muted)) await panel.getByTestId('browser-live-mute-toggle').click();
    await expect.poll(()=>video.evaluate(el=>(el as HTMLVideoElement).muted),{timeout:5000}).toBe(false);
    await assertAudioSignal(video,testInfo);
    base.pathname=base.pathname.replace(/(?:\/index\.html)?\/?$/,`/${filename}`);
  }
  await video.evaluate(bindClickVideo);
  if(!playing){
    const control=await video.evaluate(el=>(el as FirstView).firstClick.waitPicture(0,0));
    expect(control&&[control.trial,control.load,control.down,control.up,control.click,control.persist],
      'neutral tab must show a fresh zero-count source picture').toEqual([0,1,0,0,0,true]);
  }
  clickEmit('CONTROL',{begin,arm:playing?'playing':'silent',neutral_decoded:true,old_sound_audible:playing?true:null});
  for(let trial=begin+1;trial<=begin+count;trial++) {
    const valid=await tryFirstClick(page,panel,video,addressBar,trial,delay,base.href,neutral);
    if(!valid) throw Error('remaining trials blocked: exact tab ownership/cleanup not verified');
  }
  await video.evaluate(el=>(el as FirstView).firstClick.stop());
});
