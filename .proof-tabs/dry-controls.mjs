import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';
const require=createRequire(import.meta.url);
const {classify,sourceHz}=await import(process.env.TABS_DRY_RECEIVER || './receiver.mjs');
const good={fresh_picture:true,viewer_unmuted:true,expected_windows:60,valid_windows:60,
  rms:0.14,peak_rms:0.15,frequency_hz:660,voiced_windows:58};
assert.equal(classify(good,660),'audible','valid, matching strong 660 Hz must be audible');
assert.equal(classify({...good,rms:0,peak_rms:0,voiced_windows:0,frequency_hz:null},660),'silent','real contiguous zero must be silence');
assert.equal(classify({...good,rms:0.00001,peak_rms:0.00001,voiced_windows:0,frequency_hz:null},660),'faint','threshold equality is not digital silence');
assert.equal(classify({...good,rms:0.002,peak_rms:0.004,frequency_hz:null,voiced_windows:0},660),'faint');
assert.equal(classify({...good,rms:0.01,peak_rms:0.1,frequency_hz:660,voiced_windows:12},660),'audible');
assert.equal(classify({...good,voiced_windows:11},660),'other_audio','too few voiced windows do not prove sustained tone');
assert.equal(classify({...good,frequency_hz:330},660),'other_audio','the adjacent tab tone is not proof');
assert.equal(classify({...good,frequency_hz:1320},660),'other_audio','unrelated loud tone is not our target');
assert.equal(classify({...good,frequency_hz:760},660),'audible','pitch drift does not equal silence');
assert.equal(classify({...good,valid_windows:59,rms:0,peak_rms:0},660),'unmeasurable','missing PCM cannot become zero');
assert.equal(classify({...good,valid_windows:61},660),'unmeasurable');
assert.equal(classify({...good,viewer_unmuted:false},660),'unmeasurable','muted viewer is not silence evidence');
assert.equal(classify({...good,fresh_picture:false},660),'unmeasurable','old picture is not evidence');
assert.equal(classify({...good,rms:null},660),'unmeasurable');
assert.equal(classify(null,660),'unmeasurable');
assert.deepEqual([0,1,2,3,20,21].map(sourceHz),[330,660,1320,330,1320,330]);
console.log('DRY_METER exact audio, digital zero, faint, wrong source, muted, stale picture and missing PCM distinguished');

const source=readFileSync(new URL('./tabs-source.js',import.meta.url),'utf8');
async function sourceCase(mode,expected,finalProbe=false,trusted=true){
  let click,render,packet=[], simulatedAudio=null, engine=null, stops=0;
  class BrowserAudio {
    currentTime=0; readyState=4; paused=true; ended=false; error=null;
    constructor(){simulatedAudio=this;}
    async play(){this.paused=false; this.currentTime=.30;}
    pause(){this.paused=true; stops++;}
  }
  class BrowserContext {
    currentTime=0; state='suspended'; destination={};
    constructor(){engine=this;}
    createOscillator(){return {frequency:{},connect:x=>x,start(){},stop(){stops++;}};}
    createGain(){return {gain:{},connect:x=>x};}
    async resume(){this.state='running'; this.currentTime=.31;}
    async suspend(){this.state='suspended';}
  }
  const canvas={width:600,height:700,getContext:()=>({fillStyle:'',fillRect(){}})};
  let channel;
  const context={location:{search:`?ordinal=6&mode=${mode}${finalProbe?'&probe=1':''}`,pathname:'/fixture/index.html'},URLSearchParams,
    Audio:BrowserAudio,AudioContext:BrowserContext,BroadcastChannel:class {constructor(){channel=this;} postMessage(x){packet.push(x);}},
    document:{querySelector:()=>canvas,body:{addEventListener:(_event,fn)=>{click=fn;}}},
    setInterval:fn=>{render=fn;},setTimeout:fn=>{fn();},Date};
  vm.runInNewContext(source,context);
  await click({isTrusted:trusted}); render();
  if(trusted && mode.startsWith('Q')) assert.equal(engine.state,'running');
  if(trusted && !mode.startsWith('Q')) assert.equal(simulatedAudio.paused,false);
  if(!trusted) assert.equal(simulatedAudio.paused,true);
  if(finalProbe){ assert(packet.some(p=>p.kind==='query')); return; }
  await click({isTrusted:trusted});
  channel.onmessage({data:{kind:'query',id:1}});
  assert.equal(packet.at(-1)?.state,expected,`${mode} must certify the actual browser API state`);
  if(mode==='P') assert.equal(stops,1);
  if(mode==='O') assert.equal(stops,0);
}
await sourceCase('P',3);
await sourceCase('O',1); // a playing flag without advancing clock is explicitly pending, not playing.
await sourceCase('Q-run',4);
await sourceCase('Q-suspend',5);
await sourceCase('K',0,false,false);
await sourceCase('O',null,true);
console.log('DRY_SOURCE trusted media play/pause, Q stop/suspend, audit and stalled playback discriminated');

const TabsReporter=require('./reporter.cjs');
const outputs=[]; const original=console.log;
try {
  console.log=(msg)=>outputs.push(msg);
  process.env.TABS_ARM='O';
  const reporter=new TabsReporter();
  reporter.onStdOut('TABS_REA',{});
  reporter.onStdOut('DING {"arm":"O","ordinal":5}\nraw secret text\n',{});
  reporter.onStdOut('TABS_READING {"arm":"P","ordinal":6}\n',{});
  reporter.onTestEnd({}, {status:'failed',errors:[{message:'all admitted O sources error containing unrelated text'}]});
} finally { console.log=original; }
assert.deepEqual(outputs,['TABS_READING {"arm":"O","ordinal":5}',
  'TABS_ASSERTION {"arm":"O","status":"failed","checkpoint":"control_sources"}']);
console.log('DRY_REPORTER keeps raw errors private and a failed O red');
