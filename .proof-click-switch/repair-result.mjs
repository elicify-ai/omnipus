import {collectGateway,nearestEpoch,readLines,size} from './first-late-base.mjs';
export {readLines,size};

const seq=p=>{const out=[];let n=p??0;while(n){out.unshift(n&7);n>>>=3;}return out;};
const fixed=n=>Number.isFinite(n)?Math.round(n*10)/10:null;
const compact=s=>s?{state:s.state??null,blocked:s.blocked??null,notice:s.notice??null,lines:s.lines??[],visible_drop:s.visibleDrop??null}:null;
const pattern=p=>p?[p.down,p.up,p.click,p.n,p.pattern]:null;
const same=(a,b)=>a!==null&&b!==null&&JSON.stringify(a)===JSON.stringify(b);
const newTabDrop="The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again.";

export function judgeRepair({mode,sound,d,aBefore,aAfter,bBefore,trial,gateway,chrome,flag}){
  const press=d?.clickAt??null,end=press===null?0:press+4000;
  const stable=mode==='stable_double', count=mode==='double'||stable?2:1, hit=d?.hit??d?.last, last=d?.last;
  const delta=d?.first&&press!==null?press-d.first.at:null;
  const toPress=fixed(delta);
  const wantedLocal=Array.from({length:count},()=>['pointerdown','pointerup']).flat();
  const local=(d?.local??[]).filter(e=>e.picture).map(e=>e.type);
  const full=last?.at>=end-350&&last?.persist&&last?.trial===trial&&d?.frames>=4&&d?.done>=end-20&&
    (d?.samples??[]).length===81&&!d?.regressed&&!d?.changedAt;
  const correctWindow=delta!==null&&(mode==='before'?delta<0:delta>=0&&(stable||delta<=125));
  const snapshots=[...(d?.samples??[]),...(d?.changes??[])].filter(([ms])=>ms>0).map(([,s])=>s);
  const notices=[...new Set(snapshots.flatMap(s=>[...(s?.lines??[]),s?.visibleDrop].filter(Boolean)))];
  const flags=[...new Set(snapshots.map(s=>s?.notice??null))];
  const withLine=snapshots.some(s=>!!s?.visibleDrop)||notices.some(s=>/not carried out|didn.t respond|check whether it worked|not sent|lost|not delivered|wasn.t sent|try again/i.test(s));
  const soundProved=bBefore?.audio===(sound?3:0)&&d?.first?.audio===(sound?3:0)&&(sound||last?.audio===0);
  const gw=collectGateway(gateway,d?.wire??[],press??0,end);
  const packets=(d?.wire??[]).filter(p=>p.dir==='out'&&p.at>=press-8&&p.at<=end);
  const added=hit&&bBefore?[hit.down-bBefore.down,hit.up-bBefore.up,hit.click-bBefore.click,hit.n-bBefore.n]:null;
  const ordered=added?.[3]>0?seq(hit?.pattern).slice(-added[3]):[];
  const expected=mode==='before'?[]:count===2?[1,2,3,1,2,3,4]:[1,2,3];
  const totals=[...[1,2,3].map(event=>expected.filter(e=>e===event).length),expected.length];
  const warmed=bBefore?.trial===trial&&bBefore?.persist&&same(pattern(bBefore),[1,1,1,3,0o123]);
  const aStable=!!(aBefore?.persist&&aAfter?.persist&&aBefore.load===aAfter.load&&aBefore.down===1&&aBefore.up===1&&aBefore.click===1&&same(pattern(aBefore),pattern(aAfter)));
  let outcome='unjudged',reason=null;
  if(!same(local,wantedLocal))reason='wrong_viewer_pulse';
  else if(!correctWindow)reason='gesture_not_in_requested_picture_window';
  else if(!stable&&!(d?.selectedAt>=d?.prepAt&&d.selectedAt<press))reason='measured_tab_switch_unproved';
  else if(mode==='before'&&(d?.pressPicture?.trial!==aBefore?.trial||d?.baseline?.blocked!=='new-tab-not-shown'))reason='old_A_picture_at_early_press_unproved';
  else if(stable&&(d?.baseline?.state!=='ready'||d?.baseline?.blocked))reason='stable_tab_not_ready';
  else if(!full)reason='no_complete_B_observation';
  else if(!warmed||d?.first?.load!==bBefore.load||last.load!==bBefore.load)reason='original_B_page_unproved';
  else if(!soundProved)reason='B_sound_condition_unproved';
  else if(!aBefore||!aAfter)reason='no_A_return_proof';
  else if(!aStable){outcome='failed';reason='wrong_tab_or_A_replaced';}
  else if(!same(added,totals)||!same(ordered,expected)){
    outcome='failed';reason=mode==='before'?'early_gesture_reached_B':added?.[3]===0?'gesture_never_reached_B_within_window':'missing_extra_or_misordered_B_events';
  } else if(mode==='before'&&!notices.includes(newTabDrop)){outcome='failed';reason='early_drop_without_notice';}
  else outcome='passed';
  const clickAt=added?.[2]>0&&press!==null?nearestEpoch(hit.firstClick,press):null;
  const downAt=added?.[0]>0&&press!==null?nearestEpoch(hit.firstDown,press):null;
  const pressedSent=packets.some(p=>p.kind==='mouse_down'&&p.admitted);
  const command=chrome.rows.some(e=>e.kind==='mouse'&&e.action==='mousePressed'&&e.at>=press-10&&e.at<=end);
  const pageProgress=added?.[0]>0;
  const gateLoss=outcome==='failed'&&reason==='gesture_never_reached_B_within_window'&&withLine&&!pressedSent&&d?.baseline?.blocked==='new-tab-not-shown';
  return {outcome,reason,prior_panel_gate_reproduced:gateLoss,first_B_picture_to_press_ms:toPress,
    picture_to_accept_input_ms:d?.gateReadyAt&&d?.first?fixed(d.gateReadyAt-d.first.at):null,
    panel_first_picture:compact(d?.firstPanel),panel_at_click:compact(d?.baseline),notice_values:flags,notice_text:notices,explicit_loss_notice:withLine,
    panel_left_press:pressedSent,gateway_press_seen:gw.timing.some(s=>s.kind==='mouse_down'),chrome_press_seen:command,page_press_seen:pageProgress,
    B_order:ordered,B_downs:added?.[0]??null,B_ups:added?.[1]??null,B_clicks:added?.[2]??null,B_double_clicks:ordered.filter(k=>k===4).length,
    B_first_press_ms:downAt===null?null:fixed(downAt-press),B_first_click_ms:clickAt===null?null:fixed(clickAt-press),
    B_preparation:pattern(bBefore),A_before:pattern(aBefore),A_after:pattern(aAfter),A_unchanged:aStable,audio_disable_output_on_real_chrome:flag??null,
    tab_selection_to_press_ms:d?.selectedAt!=null&&press!==null?fixed(press-d.selectedAt):null,
    B_audio_at_first_picture:['not_started','starting','constructed_not_running','running'][d?.first?.audio]??null,
    B_audio_state:['not_started','starting','constructed_not_running','running'][last?.audio]??null,
    ...(outcome!=='passed'?{evidence:{wire:packets,refusals:gw.refusals,paired_timings:gw.timing}}:{})};
}
