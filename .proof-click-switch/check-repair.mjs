// Expectations come from the repair brief; synthetic capture records only (no browser).
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
const {judgeRepair}=await import(pathToFileURL(process.argv[2]));
const press=10_000, trial=23;
const encode=events=>events.reduce((a,e)=>((a<<3)|e)&0xffffff,0);
const counters=events=>({n:events.length,pattern:encode(events),down:events.filter(e=>e===1).length,
  up:events.filter(e=>e===2).length,click:events.filter(e=>e===3).length});
const single=[1,2,3], twice=[1,2,3,1,2,3,4]; // trusted page down, up, click, dblclick
const oldNotice="The browser didn't respond. Your last clicks and keys were not carried out.";
const newNotice="The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again.";
function make({mode='core',events=single,fromPicture=mode==='before'?-30:18,sound=false,visible=false}={}){
  const line=mode==='before'?newNotice:oldNotice;
  const state={notice:'inputs-dropped',lines:visible?[line]:[],visibleDrop:visible?line:null};
  const bBefore={trial,load:1,persist:true,audio:sound?3:0,...counters(single)};
  const hit={...bBefore,at:press+3950,...counters([...single,...events])};
  const aBefore={trial:903,persist:true,load:1,...counters(single)}, aAfter={...aBefore};
  const baseline=mode==='stable_double'?{state:'ready'}:{blocked:'new-tab-not-shown'};
  const d={clickAt:press,first:{at:press-fromPicture,load:1,audio:sound?3:0},done:press+4000,frames:24,hit,last:hit,
    prepAt:press-300,selectedAt:mode==='stable_double'?null:press-200,pressPicture:{trial:mode==='before'?aBefore.trial:trial},
    samples:Array.from({length:81},(_,i)=>[i*50,i?state:{}]),baseline,wire:[],
    local:(['double','stable_double'].includes(mode)?['pointerdown','pointerup','pointerdown','pointerup']:['pointerdown','pointerup']).map(type=>({type,picture:true}))};
  return {mode,sound,trial,d,aBefore,aAfter,bBefore,gateway:{rows:[]},chrome:{rows:[]}};
}
const cases=[];
function test(name,input,outcome,reason=null){cases.push([name,input,outcome,reason]);}
test('one ordered press with sounding B',make({sound:true}),'passed');
test('one ordered press with silent B',make(),'passed');
test('cross-tab receipt or A reload',x=>{x.aAfter={...x.aAfter,...counters([...single,...single])};},'failed','wrong_tab_or_A_replaced');
test('loss at B',make({events:[]}),'failed','gesture_never_reached_B_within_window');
test('duplicate press at B',make({events:[...single,...single]}),'failed','missing_extra_or_misordered_B_events');
test('wrong B order with identical totals',make({events:[2,1,3]}),'failed','missing_extra_or_misordered_B_events');
test('corrupt B totals with correct event code',x=>{x.d.hit={...x.d.hit,down:3};},'failed','missing_extra_or_misordered_B_events');
test('early press is discarded with visible notice',make({mode:'before',events:[],visible:true}),'passed');
test('early B receipt is rejected',make({mode:'before',events:single,visible:true}),'failed','early_gesture_reached_B');
test('early drop attribute, but no visible notice',make({mode:'before',events:[]}),'failed','early_drop_without_notice');
test('early press predates B tab selection',(()=>{const x=make({mode:'before',events:[],visible:true});x.d.selectedAt=press+6;return x;})(),'unjudged','measured_tab_switch_unproved');
test('stable already-confirmed native double',make({mode:'stable_double',events:twice}),'passed');
test('stable already-confirmed two clicks without native double',make({mode:'stable_double',events:twice.slice(0,-1)}),'failed','missing_extra_or_misordered_B_events');
test('exactly one native double',make({mode:'double',events:twice}),'passed');
test('two singles are not a native double',make({mode:'double',events:twice.slice(0,-1)}),'failed','missing_extra_or_misordered_B_events');
test('eight events are not one double',make({mode:'double',events:[...twice,4]}),'failed','missing_extra_or_misordered_B_events');
test('one missing sample is unjudged',x=>{x.d.samples.pop();},'unjudged','no_complete_B_observation');
test('first picture has wrong sound condition',x=>{x.d.first.audio=2;},'unjudged','B_sound_condition_unproved');
for(const [ms,outcome] of [[-1,'unjudged'],[0,'passed'],[1,'passed'],[124,'passed'],[125,'passed'],[126,'unjudged']]){
  test(`core picture boundary ${ms}ms`,make({fromPicture:ms}),outcome,outcome==='passed'?null:'gesture_not_in_requested_picture_window');
}
for(const [name,input,outcome,reason] of cases){
  const actual=typeof input==='function'?make():input;
  if(typeof input==='function')input(actual);
  const r=judgeRepair(actual);assert.deepEqual([r.outcome,r.reason],[outcome,reason],name);
}
const old=make({events:[],visible:true});
assert.equal(judgeRepair(old).prior_panel_gate_reproduced,true,'old control must visibly drop at blocked panel');
old.d.wire.push({at:press+5,dir:'out',kind:'mouse_down',admitted:true});
assert.equal(judgeRepair(old).prior_panel_gate_reproduced,false,'a sent press is not a panel-gate reproduction');
console.log(`REPAIR_ORACLE cases=${cases.length+2} right_tab_order_double_timing_and_visible_notice=yes`);
