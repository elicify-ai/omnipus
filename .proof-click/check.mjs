// Synthetic controls from the written outcome definitions; no Playwright or product launch.
import assert from 'node:assert/strict';
const {makeClickRow,collectGateway,collectChrome,clickStage,nearestEpoch}=await import(process.argv[2]??'./evidence.mjs');
const at=2*65536-2;
const cold={present:true,state:null,blocked:null,notice:null,lines:[],badge:null};
const warn={...cold,state:'connecting',blocked:'input-state:connecting',notice:'inputs-dropped',lines:["The browser didn't respond. Your last clicks and keys were not carried out."]};
const packet={at:at+0.1,dir:'out',kind:'mouse_down',input:7,control:8,seq:27,admitted:true};
const first={trial:1,load:1,down:0,up:0,click:0,persist:true,at:at-12};
const stable={first,last:{...first,at:at+2975},done:at+3000,clickAt:at,frames:40,maxFrameGap:120,
  local:[{type:'pointerdown',at,picture:true},{type:'pointerup',at:at+1,picture:true}],
  baseline:cold,samples:Array.from({length:61},(_,i)=>[i*50,cold]),changes:[],wire:[]};
const emptyChrome={available:false,events:[]};
const emptyGw={available:false,timing:[],refusals:[]};
const classify=(fields={},tail={},g=emptyGw,c=emptyChrome)=>makeClickRow({...stable,...fields,last:{...stable.last,...tail}},g,c);
assert.equal(classify().classification,'not_arrived_without_line','fresh stable negative must be classified as silent');
const half=classify({changes:[[55,warn]]},{down:1,firstDown:0});
assert.equal(half.classification,'not_arrived_with_line','capture even a short line between samples');
assert.equal(half.half_click,true,'trusted pointerdown without trusted click is a half click');
assert.deepEqual(half.visible_lines,warn.lines);
assert.equal(half.source_first_pointerdown_ms,2,'valid stamp at modulo zero, signed age');
assert.equal(half.panel.by_50ms.length,61,'before plus sixty 50-ms snapshots');
assert.equal(half.panel.states[0].state,null,'missing release attribute stays null');
assert.equal(classify({},{click:1,down:1,up:1,firstClick:6,firstDown:2}).classification,'arrived');
const double=classify({},{click:2,down:2,up:2,firstClick:6,firstDown:2});
assert.equal(double.classification,'arrived_twice','positive duplication cannot collapse into arrived');
assert.equal(double.source_first_click_ms,8);
assert.equal(nearestEpoch(65535,at),at+1);
assert.equal(nearestEpoch(65536,at),null);
assert.equal(classify({},{at:at+2400}).classification,'unjudged','stale receiver cannot prove a miss');
assert.equal(classify({},{persist:false}).reason,'receiver_picture_missing_stale_or_replaced');
assert.equal(classify({samples:stable.samples.slice(0,60)}).reason,'notice_window_incomplete');
assert.equal(classify({local:[stable.local[0]]}).reason,'viewer_did_not_deliver_one_picture_gesture');
assert.equal(classify({prePictureChange:at-5}).reason,'document_or_picture_changed_between_first_picture_and_click');
const chrome=collectChrome({available:true,rows:[{kind:'commit',at:at-4,trial:1,fixture:true},
  {kind:'commit',at:at+7,trial:2,fixture:true},{kind:'mouse',at:at+8,trial:null,action:'mousePressed',secret:'test-secret'}]},1,at-12,at,at+3000);
assert.deepEqual(chrome.events,[{kind:'commit',at:at-4,target:'fixture',fixture:true},{kind:'mouse',at:at+8,target:'unidentified',action:'mousePressed'}]);
assert.equal(classify({}, {}, emptyGw,chrome).pre_click_commit_at,at-4);
const common={message:'browser input timing',kind:'mouse_down',received_unix_ms:at,input_epoch:7,control_epoch:8,
  reliable_seq:27,stage_offsets_ms:{live_entry:1,admission_done:4,unrelated:'https://redaction.invalid/?token=test'},outcome:'benign_rejection',benign_reason:'page_pending'};
const gateway=collectGateway({available:true,rows:[common,{...common,reliable_seq:28},
  {message:'browser-webrtc: input frame DROPPED before dispatch',time:new Date(at).toISOString(),reason:'attachment-done',detail:'https://redaction.invalid/?token=test'}]},[packet],at,at+3000);
assert.deepEqual(gateway,{available:true,timing:[{kind:'mouse_down',at,seq:27,outcome:'benign_rejection',reason:'page_pending',stage:{live_entry:1,admission_done:4}}],
  refusals:[{at,precision:'milliseconds',reason:'attachment-done'}]});
assert.equal(clickStage(classify({wire:[packet]}, {}, gateway)),'gateway_stopped_before_cdp');
assert.equal(clickStage(classify({wire:[packet]}, {}, emptyGw)),'local_send_admitted_next_stage_unproved');
assert.equal(makeClickRow(null,emptyGw,emptyChrome).trusted_clicks,null);
console.log('CLICK_ORACLE exact_single_double_half_notice_silent_stale_reload_clock_refusal_redaction=ok');