import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
const {lateResult}=await import(pathToFileURL(process.argv[2]));
const at=4*65536;
const first={trial:1,at:at-75,persist:true,down:0,up:0,click:0,load:1};
const notice="The browser didn't respond. Your last clicks and keys were not carried out.";
const stable={first,clickAt:at,done:at+15000,frames:40,
  last:{...first,at:at+14999,paint:65504,paintKnown:1,ticks:600,maxGap:31,gapEnd:120,audio:0},
  local:[{type:'pointerdown',picture:true},{type:'pointerup',picture:true}],wire:[],
  samples:Array.from({length:181},(_,i)=>[i<=60?i*50:3000+(i-60)*100,{lines:i===60?[notice]:[]}])};
const empty={available:true,rows:[]};
const cdp={available:true,rows:[{kind:'attach',trial:1,at:at-1000,session:1,target:3},
  {kind:'commit',trial:1,at:at-120,session:1,target:3,fixture:true},
  {kind:'mouse',trial:1,at:at+5,session:1,target:3,command:7,action:'mousePressed'},
  {kind:'mouse_reply',trial:1,at:at+3400,session:1,target:3,command:7,action:'mousePressed',secret:'must-not-print'}]};
const score=(f={},l={},c=cdp)=>lateResult({...stable,...f,last:{...stable.last,...l}},1,empty,c,at-1200);
const never=score();
assert.equal(never.outcome,'not_observed_in_15s','fresh target without a trusted event is a bounded negative');
assert.equal(never.replacement_signal_near_mouse,false,'initial B commit is not a replacement');
assert.deepEqual(never.explicit_loss_lines,[notice]);assert.equal(never.first_loss_line_ms,3000);
assert.equal(never.pairs[0].answer_ms,3395);assert(!JSON.stringify(never).includes('must-not-print'));
const late=score({},{click:1,down:1,firstClick:3300,firstDown:3200,audio:3,entered:3300,returned:3800,maxGap:601,gapEnd:3800});
assert.equal(late.outcome,'arrived_late','an arrival after the old cutoff is not a miss');
assert.equal(late.page_down_ms,3200);assert.equal(late.page_click_ms,3300);assert.equal(late.first_paint_to_click_ms,3332);
assert.equal(late.audio_state,'running'); assert.equal(late.audio_start_returned_ms,3800); assert.equal(late.max_timer_gap_ms,601);
assert.equal(score({},{click:2,down:2,firstClick:23,firstDown:20}).outcome,'arrived_twice','duplicate must not collapse to single');
assert.equal(score({},{click:1,down:1,firstClick:3000,firstDown:2940}).outcome,'arrived_in_time','boundary is inclusive');
assert.equal(score({},{at:at+14000}).outcome,'unjudged','a stalled receiver cannot prove a miss');
const second={...cdp,rows:[...cdp.rows,{kind:'commit',trial:1,at:at+6,session:1,target:3,fixture:false}]};
assert.equal(score({}, {},second).outcome,'unjudged','replacement cannot be treated as never reached original page');
assert.equal(score({}, {},second).replacement_signal_near_mouse,true);
assert.equal(score({samples:stable.samples.slice(0,61)}).outcome,'unjudged','the old 3-second observer is not sufficient');
console.log('LATE_ORACLE late_vs_never duplicate timing replacement and redaction=ok');
