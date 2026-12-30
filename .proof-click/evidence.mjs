import {closeSync,fstatSync,openSync,readSync,statSync} from 'node:fs';

export function size(path){try{return statSync(path).size;}catch(e){if(e.code==='ENOENT') return 0;throw e;}}
export function readLines(path,offset=0){
  let fd;
  try{fd=openSync(path,'r');}
  catch(e){if(e.code==='ENOENT') return {available:false,rows:[]};throw e;}
  try{
    const bytes=fstatSync(fd).size-offset;
    if(bytes<0||bytes>8*1024*1024) return {available:false,rows:[]};
    const b=Buffer.alloc(bytes);
    let read=0;
    while(read<b.length){ const n=readSync(fd,b,read,b.length-read,offset+read);if(!n)break;read+=n; }
    let damaged=false;
    const rows=b.subarray(0,read).toString('utf8').split('\n').slice(0,-1).flatMap(line=>{
      if(!line) return [];
      try{return [JSON.parse(line)];}catch{damaged=true;return [];}
    });
    return {available:!damaged,rows};
  }finally{closeSync(fd);}
}

const isCounter=n=>Number.isSafeInteger(n)&&n>=0;
const ended=['not_dispatched','completed','deadline_exceeded','canceled','benign_rejection','dispatch_error'];
const stageNames=['queue_started','live_entry','tab_gate_wait','tab_gate_acquired','input_gate_wait','input_gate_acquired',
  'admission_done','mapping_start','mapping_done','cdp_start','cdp_done','finished'];
function finite(n){return Number.isFinite(n)?Number(n.toFixed(3)):null;}
const groups=[
  ['source-context-done',/source-context-done/i], ['media-input-disabled',/media-input-disabled/i],
  ['missing-route',/no-route-on-context|route-without-attachment/i], ['attachment-done',/attachment-done|viewer is not attached/i],
  ['invalid-input',/schema-invalid|malformed input|no position or picture size|invalid browser input/i],
  ['stale-tab',/input target changed|displayed .* tab|no capture for this panel|stale tab/i], ['page-pending',/page change pending/i],
  ['viewport-unreadable',/could not read the tab.s CSS viewport/i], ['watch-only',/watch.only/i],
  ['rate-limit',/rate limit|too many.*input/i], ['queue-expired',/queue expired/i], ['queue-full',/queue full/i],
  ['peer-context-ended',/peer context already done/i], ['control-retired',/retir|control.*stale|control.*changed/i],
  ['context-canceled',/context cancel/i], ['deadline',/deadline|timed out/i], ['disconnected',/disconnect|not connected/i],
];
const classifyReason=text=>groups.find(([,p])=>p.test(text))?.[0]??null;

export function collectGateway(input, outgoing, start, end){
  const timing=[],refusals=[];
  const sent=outgoing.filter(w=>w.dir==='out'&&w.admitted);
  for(const record of input.rows){
    if(!record||typeof record!=='object') continue;
    const msg=record.message;
    if(msg==='browser input timing'&&['mouse_down','mouse_up'].includes(record.kind)){
      const rx=record.received_unix_ms;
      const offsets=record.stage_offsets_ms??{};
      if(!isCounter(rx)||rx<start-100||rx>end+30||!ended.includes(record.outcome)) continue;
      const match=sent.some(w=>w.kind===record.kind&&w.input===record.input_epoch&&w.control===record.control_epoch&&
        typeof w.seq==='number'&&w.seq>=(record.first_reliable_seq??record.reliable_seq)&&w.seq<=(record.last_reliable_seq??record.reliable_seq));
      if(!match) continue;
      const stage=Object.fromEntries(stageNames.filter(k=>Number.isFinite(offsets[k])).map(k=>[k,finite(offsets[k])]));
      const reason=['rate_limited','page_pending','frame_changed','other'].includes(record.benign_reason)?record.benign_reason:null;
      const entry={kind:record.kind,at:rx,seq:record.reliable_seq,outcome:record.outcome,reason,stage};
      if(!timing.some(t=>t.kind===entry.kind&&t.at===entry.at&&t.seq===entry.seq)) timing.push(entry);
      continue;
    }
    if(typeof msg!=='string'||!(/^(?:browser-webrtc: .*|browser-ws: .*|live view: input rescale .*|input .*|pointer input refused:.*)/i.test(msg))||
       !/drop|reject|refus|fail|NOT enqueued/i.test(msg)) continue;
    const at=typeof record.time==='string'?Date.parse(record.time):NaN;
    if(Number.isFinite(at)&&(at<Math.floor(start/1000)*1000||at>end+50)) continue;
    const reason=classifyReason([record.reason,record.detail,record.error,msg].filter(s=>typeof s==='string').join(' '))??'other_input_refusal';
    refusals.push({at:Number.isFinite(at)?at:null,precision:Number.isFinite(at)&&/\.\d+/.test(record.time)?'milliseconds':'seconds_or_unknown',reason});
  }
  return {available:input.available,timing,refusals};
}

export function collectChrome(input,trial,firstAt,clickAt,end){
  const rows=[];
  for(const event of input.rows){
    if(!event||!['mouse','mouse_reply','commit','navigate','observer_decode_gap','observer_closed'].includes(event.kind)||
       !isCounter(event.at)||event.at<firstAt-1000||event.at>end+40) continue;
    if(event.trial!==trial&&event.trial!==null) continue;
    if((event.kind==='mouse'||event.kind==='mouse_reply')&&event.at<clickAt-10) continue;
    const item={kind:event.kind,at:event.at,target:event.trial===trial?'fixture':'unidentified'};
    if(['mousePressed','mouseReleased'].includes(event.action)) item.action=event.action;
    if(event.kind==='mouse_reply') item.error_code=Number.isInteger(event.error_code)?event.error_code:null;
    if(typeof event.fixture==='boolean') item.fixture=event.fixture;
    rows.push(item);
  }
  return {available:input.available,events:rows};
}

export function nearestEpoch(value,reference){
  if(!Number.isInteger(value)||value<0||value>=65536||!Number.isFinite(reference))return null;
  const delta=((value-(Math.floor(reference)%65536)+32768+65536)%65536)-32768;
  return Math.floor(reference)+delta;
}

function relevant(text){return /browser|\binput|\bclick|connect|relo|control|retry|page|busy|lost|respond|watch only/i.test(text);}
function changesAsRows(samples,changes){
  const states=[],indexes=new Map();
  const add=([at,state])=>{
    if(!state||!Number.isFinite(at)) return [null,null];
    const key=JSON.stringify(state);
    if(!indexes.has(key)){indexes.set(key,states.length);states.push(state);}
    return [at,indexes.get(key)];
  };
  return {states,by_50ms:samples.map(add),between_samples:changes.map(add)};
}

export const classes=['arrived','not_arrived_with_line','not_arrived_without_line','arrived_twice','unjudged'];

export function makeClickRow(record, gateway,chrome, deadlineMs=3000){
  const obs=record??{};
  const local=obs.local??[], wire=obs.wire??[], first=obs.first, last=obs.last;
  const samples=obs.samples??[], changes=obs.changes??[];
  const panel=changesAsRows(samples,changes);
  const lines=[...new Set(panel.states.flatMap(s=>s.lines??[]))];
  const statusLines=panel.states.map(s=>s.badge).filter(text=>text&&/connect|watch only/i.test(text));
  const signals=[...new Set([...lines.filter(relevant),...statusLines])];
  const clickAt=obs.clickAt??null;
  const panelComplete=!!obs.done&&samples.length===61&&samples.every(([at,s],i)=>s?.present&&Math.abs(at-(i*50))<=120)&&samples.at(-1)[0]>=deadlineMs-20;
  const safeWire=wire.filter(r=>Number.isFinite(r.at)&&r.at>=clickAt-10&&r.at<=(obs.done??clickAt+deadlineMs)+30);
  const down=local.filter(e=>e.type==='pointerdown'&&e.picture),up=local.filter(e=>e.type==='pointerup'&&e.picture);
  const clickDelay=(value,present)=>{
    const time=present?nearestEpoch(value,clickAt):null;
    return time!==null&&time>=clickAt-3&&time<=clickAt+deadlineMs+15?finite(time-clickAt):null;
  };
  const sourceClick=last?.click??0;
  const sourceDown=last?.down??0;
  const sourceUp=last?.up??0;
  const firstClickMs=clickDelay(last?.firstClick,sourceClick>0), firstDownMs=clickDelay(last?.firstDown,sourceDown>0);
  const badPicture=(!first||!last||last.trial!==first.trial||!first.persist||!last.persist||obs.otherPicture||obs.regressed||
    obs.frames<3||last.at<clickAt+deadlineMs-500||obs.maxFrameGap>1000);
  const commits=chrome.events.filter(e=>e.kind==='commit'&&e.at>=Math.ceil(clickAt)&&e.target==='fixture');
  const second=clickAt===null?null:!!(obs.changedAt||commits.length);
  const beforeCommit=clickAt===null||!first?null:chrome.events.find(e=>e.kind==='commit'&&e.target==='fixture'&&
    e.at>Math.floor(first.at)&&e.at<Math.floor(clickAt))?.at??null;
  const beforeChanged=obs.prePictureChange??null;
  const coverageGap=clickAt===null?'no_trusted_viewer_press':down.length!==1||up.length!==1?'viewer_did_not_deliver_one_picture_gesture':
    !first||first.down||first.up||first.click?'no_clean_initial_document':null;
  let classification='unjudged',reason=coverageGap;
  if(!reason){
    if(sourceClick>=2&&firstClickMs!==null) classification='arrived_twice';
    else if(sourceClick===1&&firstClickMs!==null) classification='arrived';
    else if(sourceClick) reason='source_event_time_not_correlated';
    else if(beforeCommit||beforeChanged) reason='document_or_picture_changed_between_first_picture_and_click';
    else if(badPicture) reason='receiver_picture_missing_stale_or_replaced';
    else if(second) reason='document_changed_after_click_without_a_proven_receipt';
    else if(!panelComplete) reason='notice_window_incomplete';
    else classification=signals.length?'not_arrived_with_line':'not_arrived_without_line';
  }
  return {classification,reason,
    decoded_trial:first?.trial??null,first_picture_at:first?.at??null,viewer_press_at:clickAt,first_picture_to_press_ms:first&&clickAt?finite(clickAt-first.at):null,
    trusted_clicks:last?sourceClick:null,trusted_pointerdown:last?sourceDown:null,trusted_pointerup:last?sourceUp:null,
    source_first_click_ms:firstClickMs,source_first_pointerdown_ms:firstDownMs,
    pre_click_commit_at:beforeCommit,pre_click_decoded_source_changed_at:beforeChanged,picture_at_press:obs.pressPicture??null,
    chrome_commit_observer_available:chrome.available,
    first_click_picture_ms:obs.clickSeen&&clickAt?finite(obs.clickSeen-clickAt):null,half_click:sourceDown>0&&sourceClick===0,
    first_load:first?.load??null,last_load:last?.load??null,reloaded_or_navigated:second,load_changed_at:obs.changedAt??null,
    video_observed_through:last?.at??null,video_frames_after:obs.frames??0,max_frame_gap_ms:finite(obs.maxFrameGap),
    visible_lines:lines,relevant_lines:signals,
    explicit_loss_notice:panel.states.some(s=>s.notice==='inputs-dropped')||lines.some(s=>/not carried out|check whether it worked/i.test(s)),
    panel_complete:panelComplete,panel_before:obs.baseline??null,panel,
    viewer_events:local,wire:safeWire,gateway,chrome};
}

// A last proven stage is not, by itself, the next stage's cause.
export function clickStage(row){
  if(row.classification==='arrived'||row.classification==='arrived_twice') return 'fixture_click_confirmed';
  const wire=row.wire??[];
  const sent=wire.filter(w=>w.dir==='out'&&w.admitted);
  const matchingDrop=wire.some(w=>w.dir==='in'&&w.kind==='dropped'&&w.lost&&
    sent.some(s=>s.input===w.input&&s.control===w.control&&w.through>=s.seq));
  const chrome=row.chrome.events.filter(e=>e.target==='fixture');
  const matchedRefusal=row.gateway.timing.find(t=>t.outcome!=='completed'&&t.stage.cdp_start===undefined);
  if(row.reason?.startsWith('viewer_did_not')) return 'viewer_surface_not_verified';
  if(row.half_click&&row.reloaded_or_navigated) return 'source_press_proved_then_document_changed';
  if(chrome.some(e=>e.kind==='mouse_reply'&&Number.isInteger(e.error_code))) return 'chrome_dispatch_error_observed';
  if(matchedRefusal) return 'gateway_stopped_before_cdp';
  if(matchingDrop) return 'server_reported_input_dropped';
  if(wire.some(w=>w.dir==='out'&&!w.admitted)) return 'data_channel_send_threw';
  if(!sent.length&&row.panel_before?.blocked&&row.viewer_events.some(e=>e.picture)) return 'panel_gate_indicated_no_packet';
  if(row.half_click) return 'fixture_press_without_click';
  if(chrome.some(e=>e.kind==='mouse_reply')) return 'chrome_acknowledged_no_complete_fixture_click';
  if(chrome.some(e=>e.kind==='mouse')) return 'mouse_command_sent_to_chrome_reply_absent';
  if(row.gateway.timing.some(t=>t.stage.cdp_start!==undefined)) return 'gateway_started_chrome_dispatch';
  if(row.gateway.timing.length) return 'matching_mouse_packet_received_by_gateway';
  if(sent.length) return 'local_send_admitted_next_stage_unproved';
  return 'unlocalized';
}