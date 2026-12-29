// Runs before the SPA constructs data channels. Observe only, never replace a
// transport or send any application input. Preserve native send return/errors.
(() => {
  const now = () => performance.timeOrigin + performance.now();
  const frameSelector = '[data-testid="browser-live-frame"]';
  const noticeSelector = '[role="alert"],[role="status"],[data-testid="browser-live-input-refused"],[data-testid="browser-live-inputs-dropped"]';
  const viewSelector = `${frameSelector} video`;
  const seen = new Set();
  let trace = [], active, video, currentColor = null;
  const emit = (station, fields) => trace.push({station,epochMs:now(), ...fields});
  function readPanel() {
    const frame = document.querySelector(frameSelector);
    const panel = frame?.closest('[data-input-mode="dedicated"]');
    const image=frame?.querySelector('video');
    const panelBounds=panel?.getBoundingClientRect();
    const frameBounds=frame?.getBoundingClientRect();
    const messages = [...document.querySelectorAll(noticeSelector)].filter(e => e.checkVisibility({opacityProperty:true,visibilityProperty:true}) && e.getClientRects().length)
      .map(e => (e.innerText ?? '').replace(/\s+/g,' ').trim()).filter(Boolean);
    return {state:panel?.getAttribute('data-input-state')??null,blockedBy:panel?.getAttribute('data-input-blocked-by')??null,
      notice:panel?.getAttribute('data-live-notice')??null, panelPresent:Boolean(panel), messages:[...new Set(messages)],
      panelSize:panelBounds?[panelBounds.width,panelBounds.height]:null,frameSize:frameBounds?[frameBounds.width,frameBounds.height]:null,
      pictureSize:image?[image.videoWidth,image.videoHeight]:null};
  }
  function sample(trigger, fields = {}) {
    if (!active && trigger !== 'interval') return;
    if (!active && trace.length > 50) trace.splice(0, trace.length - 50);
    emit('click-panel',{trigger,...readPanel(),...fields});
  }
  let prior = '';
  const mutation = new MutationObserver(() => {
    if (!active) return;
    const next = readPanel(), signature = JSON.stringify(next);
    if (signature !== prior) { prior = signature; emit('click-panel',{trigger:'mutation',...next}); }
  });
  setInterval(() => sample('interval'),50);
  document.addEventListener('DOMContentLoaded',()=>mutation.observe(document.body,{subtree:true,childList:true,characterData:true,attributes:true}),{once:true});
  // App wire v2 layout, pkg/tools/browser/webrtc/input_binary.go. Only log
  // pointer-down/up and acknowledgements; do not capture keys or text.
  const kinds = {2:'mouse_down',3:'mouse_up',8:'browser_input_finished',9:'browser_input_dropped'};
  const currentWire = globalThis.lvClickHasTab !== false;
  const stringBits = new Set([4,7,8,10,12,currentWire?20:14]);
  const decoder = new TextDecoder('utf-8',{fatal:true});
  function decode(data) {
    if (typeof data === 'string') {
      let j;
      try { j=JSON.parse(data); } catch { return null; }
      if (!['mouse_down','mouse_up'].includes(j?.kind) && !['browser_input_finished','browser_input_dropped','browser_input_control_ack','browser_input_state'].includes(j?.type)) return null;
      return {format:'text',kind:j.kind??j.type,tabId:j.tab_id??null,seq:j.reliable_seq??j.through_seq??j.finished_through_seq??null,
        inputEpoch:j.input_epoch??null,controlEpoch:j.control_epoch??null,reason:j.reason??null,state:j.state??null};
    }
    let v;
    if (data instanceof ArrayBuffer) v=new DataView(data);
    else if (ArrayBuffer.isView(data)) v=new DataView(data.buffer,data.byteOffset,data.byteLength);
    else return null;
    if (v.byteLength<9 || v.getUint8(0)!==79 || v.getUint8(1)!==66 || v.getUint8(2)!==73 || v.getUint8(3)!==2) return null;
    const kind = kinds[v.getUint8(4)];
    if (!kind) return null;
    const mask=v.getUint32(5,true);
    let p=9, fields={};
    try {
      if (v.getUint8(4)>=8) {
        const drop=v.getUint8(4)===9;
        if (v.byteLength!==(drop?34:33)) return null;
        return {format:'binary',kind,inputEpoch:v.getFloat64(9,true),controlEpoch:v.getFloat64(17,true),seq:v.getFloat64(25,true),lostUnstarted:drop?Boolean(v.getUint8(33)):null};
      }
      if ((currentWire?(mask>>>21)||(mask&((1<<13)|(1<<14))):mask>>>20)) return null;
      for (let bit=0;bit<=20;bit++) {
        if (!(mask & (1<<bit))) continue;
        if (stringBits.has(bit)) {
          const bytes=v.getUint16(p,true); p+=2;
          if (p+bytes>v.byteLength) return null;
          if (currentWire && bit===20) fields.tabId=decoder.decode(new Uint8Array(v.buffer,v.byteOffset+p,bytes));
          if (!currentWire && bit===14) fields.captureId=decoder.decode(new Uint8Array(v.buffer,v.byteOffset+p,bytes));
          p+=bytes;
        } else {
          const n=v.getFloat64(p,true); p+=8;
          if (bit===15) fields.inputEpoch=n;
          if (bit===16) fields.controlEpoch=n;
          if (bit===17) fields.seq=n;
        }
      }
      if (p!==v.byteLength || (currentWire&&!/^[A-Za-z0-9_-]{1,64}$/.test(fields.tabId??''))) return null;
      return {format:'binary',kind,tabId:null,...fields};
    } catch { return null; }
  }
  function record(data,direction,label) {
    if (!active) return;
    try {
      if (data instanceof Blob) { const at=now(); void data.arrayBuffer().then(raw=>{
        const decoded=decode(raw); if (decoded) emit('click-wire',{...decoded,epochMs:at,direction,label});
      }).catch(()=>{}); return; }
      const decoded=decode(data); if (decoded) emit('click-wire',{...decoded,direction,label});
    } catch { /* a probe failure must not change native send */ }
  }
  const proto = RTCDataChannel.prototype, realSend=proto.send;
  proto.send=function(data) {
    const answer=realSend.call(this,data);
    if (this.label==='input-reliable' || this.label==='input-hover') {
      if (!seen.has(this)) { seen.add(this); this.addEventListener('message',e=>record(e.data,'in',this.label)); }
      record(data,'out',this.label);
    }
    return answer;
  };
  document.addEventListener('pointerdown', e => sample('pointerdown',{trusted:e.isTrusted,insideFrame:Boolean(e.target?.closest?.(frameSelector)),domTestId:e.target?.closest?.('[data-testid]')?.getAttribute('data-testid')??null}),true);
  document.addEventListener('pointerup', e => sample('pointerup',{trusted:e.isTrusted,insideFrame:Boolean(e.target?.closest?.(frameSelector)),domTestId:e.target?.closest?.('[data-testid]')?.getAttribute('data-testid')??null}),true);
  const pixel=document.createElement('canvas').getContext('2d',{willReadFrequently:true});
  pixel.canvas.width=pixel.canvas.height=1;
  function listen(input) {
    if (video===input) return;
    video=input;
    let last=null;
    const check=(_, meta) => {
      if (video!==input) return;
      if (input.videoWidth && input.videoHeight && input.readyState>=2) {
        pixel.drawImage(input,input.videoWidth*.2,input.videoHeight*.75,1,1,0,0,1,1);
        const [r,g,b]=pixel.getImageData(0,0,1,1).data;
        const color=nextColor(r,g,b);
        if (last!==color) { last=color; currentColor=color; emit('click-picture',{color,presentedFrames:meta.presentedFrames}); }
        if (active && !active.first && color===active.color && now()>=active.armAt && last!==active.priorColor) {
          active.first=now();
          const bounds=document.querySelector(frameSelector)?.getBoundingClientRect();
          const point=bounds && {x:Math.round(bounds.x+bounds.width/2),retryX:Math.round(bounds.x+bounds.width*.64),y:Math.round(bounds.y+bounds.height/2)};
          if (!point) { emit('click-instrument-error',{reason:'no frame bounds'}); }
          else {
            sample('first-picture',{id:active.id});
            void window.lvClickFirst({id:active.id,epochMs:active.first,rtpTimestamp:meta?.rtpTimestamp??null,...point});
          }
        }
      }
      input.requestVideoFrameCallback(check);
    };
    input.requestVideoFrameCallback(check);
  }
  setInterval(()=>{const shown=document.querySelector(viewSelector); if (video&&shown&&shown!==video) listen(shown);},50);
  window.lvClickProbe={listen, readPanel, arm(id,color,priorColor) {
    const armAt=now();
    trace=trace.filter(r=>r.epochMs>=armAt-500);
    active={id,color,priorColor,armAt,first:null};
    sample('armed'); return armAt;
  }, current:()=>currentColor, sample, drain() { active=null; const out=trace; trace=[]; return out; }};
  if (globalThis.lvClickDecoderControl) globalThis.lvClickDecoderControl(decode);
})();
