import {collectGateway,nearestEpoch,readLines,size} from './first-late-base.mjs';
export {readLines,size};

const ms=x=>Number.isFinite(x)?Math.round(x*10)/10:null;
const kinds=new Set(['navigate','commit','attach','detach','target_created','target_changed','target_destroyed','target_crashed',
  'targetCrashed','targetReloadedAfterCrash','targetUnresponsive','targetResponsive','unresponsive','responsive','chrome_paint',
  'mouse','mouse_reply','observer_decode_gap','observer_closed']);
const number=x=>Number.isSafeInteger(x)?x:null;

export function lateResult(d,trial,gw,cdp,begin){
  const press=d?.clickAt??null, end=press===null?Date.now():press+15000;
  const fresh=d?.first?.trial===trial&&d.first.persist, last=d?.last, hit=d?.hit??last, peak=d?.peak??last;
  const msFrom=(stamp,known)=>known&&press!==null?ms(nearestEpoch(stamp,press)-press):null;
  const aliases=new Set(cdp.rows.filter(e=>e.trial===trial&&e.target!=null&&['commit','target_changed'].includes(e.kind)).map(e=>e.target));
  const events=cdp.rows.filter(e=>kinds.has(e.kind)&&e.at>=begin-5&&e.at<=end+10&&
    (e.trial===trial||aliases.has(e.target)||e.trial===null||(['mouse','mouse_reply'].includes(e.kind)&&e.at>=press-8)))
    .map(e=>[e.kind,e.at,number(e.session),number(e.target),number(e.command),e.action==='mousePressed'?'down':e.action==='mouseReleased'?'up':null,
      e.trial===trial?'B':e.trial==null?'unknown':'other',number(e.error_code),typeof e.fixture==='boolean'?e.fixture:null]);
  const dispatched=events.filter(e=>e[0]==='mouse'&&e[1]>=press-8);
  const replies=events.filter(e=>e[0]==='mouse_reply'&&dispatched.some(k=>k[4]===e[4]&&k[2]===e[2]&&k[3]===e[3]));
  const paired=dispatched.map(e=>{const reply=replies.find(r=>r[4]===e[4]);return {
    type:e[5],command_at:e[1],answer_at:reply?.[1]??null,answer_ms:reply?reply[1]-e[1]:null,
    session:e[2],target:e[3],source:e[6],error_code:reply?.[7]??null};});
  const reloaded=!!d?.changedAt;
  const replacement=dispatched.some(x=>events.some(e=>['commit','detach','target_destroyed','target_crashed','targetCrashed','targetReloadedAfterCrash'].includes(e[0])&&
    (e[2]!==null&&e[2]===x[2]||e[3]!==null&&e[3]===x[3])&&e[1]>=Math.floor(d?.first?.at??press)&&e[1]<=end));
  const snaps=[...(d?.samples??[]),...(d?.changes??[])];
  const notices=[...new Set(snaps.flatMap(([,s])=>s?.lines??[]))];
  const explicit=notices.filter(s=>/not carried out|check whether it worked/i.test(s));
  const local=(d?.local??[]).filter(e=>e.picture);
  const validGesture=press!==null&&fresh&&d.first.down===0&&d.first.up===0&&d.first.click===0&&local.filter(e=>e.type==='pointerdown').length===1&&local.filter(e=>e.type==='pointerup').length===1;
  const full=last?.at>=end-400&&last?.persist&&last?.trial===trial&&d?.frames>=4&&d?.done>=end-20&&
    (d?.samples??[]).length===181;
  const click=msFrom(hit?.firstClick,hit?.click>0),down=msFrom(hit?.firstDown,hit?.down>0);
  const paint=msFrom(last?.paint,last?.paintKnown===1);
  const within=x=>x!==null&&x>=-3&&x<=15000;
  let outcome='unjudged',reason=null;
  if(!validGesture)reason='single_trusted_picture_gesture_not_proved';
  else if(hit?.click>=2&&within(click))outcome='arrived_twice';
  else if(hit?.click===1&&within(click))outcome=click<=3000?'arrived_in_time':'arrived_late';
  else if(hit?.click)reason='timestamp_outside_observation';
  else if(!full||reloaded||replacement||d?.otherPicture||d?.regressed)reason='page_replaced_or_observation_incomplete';
  else outcome='not_observed_in_15s';
  const gate=collectGateway(gw,d?.wire??[],press??begin,end);
  const stage=within(click)?'page_click':within(down)?'page_press':replies.length?'chrome_answer':dispatched.length?'chrome_command':
    gate.timing.length?'gateway':d?.wire?.some(e=>e.dir==='out'&&e.admitted)?'transport':d?.baseline?.blocked?'possible_panel_gate':'unproved';
  return {outcome,reason,stage,first_picture_to_press_ms:ms(press!==null&&d?.first?press-d.first.at:NaN),
    press_at:press,page_down_ms:down,page_click_ms:click,clicks:hit?.click??null,downs:hit?.down??null,
    first_paint_to_click_ms:within(click)&&paint!==null?ms(click-paint):null,first_load:d?.first?.load??null,last_load:last?.load??null,
    replaced_pixels:reloaded,replacement_signal_near_mouse:replacement,picture_observed_to_ms:ms(last?.at-press),panel_complete:!!full,
    max_timer_gap_ms:peak?.maxGap??null,max_timer_gap_ended_ms:msFrom(peak?.gapEnd,peak?.maxGap>0),
    timer_ticks:last?.ticks??null,audio_state:['not_started','starting','constructed_not_running','running'][last?.audio]??null,
    audio_start_entered_ms:msFrom(last?.entered,last?.audio>0),audio_start_returned_ms:msFrom(last?.returned,last?.audio>1),
    visible_lines:notices,explicit_loss_lines:explicit, first_loss_line_ms:snaps.filter(([,s])=>s?.lines?.some(l=>explicit.includes(l))).map(([t])=>t).sort((a,b)=>a-b)[0]??null,
    chrome_pipe_available:cdp.available,pairs:paired,refusals:gate.refusals,
    ...(outcome!=='arrived_in_time'?{evidence:{events:events.slice(0,40),gate:gate.timing,wire:d?.wire?.slice(0,30)??[],panel_before:d?.baseline??null}}:{})};
}