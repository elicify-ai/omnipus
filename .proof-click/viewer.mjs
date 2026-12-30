// Installed by Playwright in the viewer only. Forward application traffic unchanged.
export function tapClickTransport(){
  if(window.firstClickWire) return;
  const wire={current:null};
  window.firstClickWire=wire;
  const now=()=>performance.timeOrigin+performance.now();
  const seen=new WeakSet();
  const integer=(n)=>Number.isSafeInteger(n)&&n>=0?n:null;
  function decode(value){
    const b=ArrayBuffer.isView(value)?new Uint8Array(value.buffer,value.byteOffset,value.byteLength):
      value instanceof ArrayBuffer?new Uint8Array(value):null;
    if(!b||b.length<9||b[0]!==79||b[1]!==66||b[2]!==73||b[3]!==2) return null;
    const kind=b[4], v=new DataView(b.buffer,b.byteOffset,b.byteLength);
    if(kind===8||kind===9){
      if(b.length!==(kind===8?33:34)) return null;
      return {kind:kind===8?'finished':'dropped',input:integer(v.getFloat64(9,true)),
        control:integer(v.getFloat64(17,true)),through:integer(v.getFloat64(25,true)),lost:kind===9?b[33]===1:null};
    }
    if(kind!==2&&kind!==3) return null;
    const mask=v.getUint32(5,true);
    let at=9;
    const counters={};
    for(let i=0;i<32;i++){
      if(!(mask&(1<<i))) continue;
      if([4,7,8,10,12,20].includes(i)){
        if(at+2>b.length) return null;
        at+=2+v.getUint16(at,true);
      } else {
        if(at+8>b.length||i===13||i===14||i>20) return null;
        if(i>=15&&i<=17) counters[['input','control','seq'][i-15]]=integer(v.getFloat64(at,true));
        at+=8;
      }
      if(at>b.length) return null;
    }
    return at===b.length?{kind:kind===2?'mouse_down':'mouse_up',...counters}:null;
  }
  function append(record){
    if(record&&wire.current&&wire.current.length<70) wire.current.push(record);
  }
  function watch(dc){
    if(dc?.label!=='input-reliable'||seen.has(dc)) return dc;
    seen.add(dc);
    dc.addEventListener('message',e=>{
      const at=now(), collection=wire.current;
      if(!collection) return;
      const report=data=>{
        if(wire.current!==collection) return;
        const info=decode(data);
        if(info&&(info.kind==='finished'||info.kind==='dropped')) append({dir:'in',at,...info});
      };
      if(e.data instanceof Blob) e.data.arrayBuffer().then(report,()=>{}); else report(e.data);
    });
    return dc;
  }
  const create=RTCPeerConnection.prototype.createDataChannel;
  RTCPeerConnection.prototype.createDataChannel=function(...args){return watch(Reflect.apply(create,this,args));};
  const send=RTCDataChannel.prototype.send;
  RTCDataChannel.prototype.send=function(data){
    let info=null;
    if(wire.current&&this.label==='input-reliable') { watch(this);info=decode(data); }
    const at=info?now():0;
    try{
      const result=Reflect.apply(send,this,arguments);
      if(info) append({dir:'out',at,admitted:true,...info});
      return result;
    } catch(error){
      if(info) append({dir:'out',at,admitted:false,...info});
      throw error;
    }
  };
  const warn=console.warn;
  console.warn=function(...args){
    const pattern=args[0], kind=args[1];
    if(wire.current&&typeof pattern==='string'&&pattern.startsWith('[browser-live] input not sent')&&
        (kind==='mouse_down'||kind==='mouse_up')) append({dir:'panel',kind,at:now(),detail:pattern.includes('no tab')?'no_tab':'not_sent'});
    return Reflect.apply(warn,this,args);
  };
}

// Standalone function serialized into the real video element by Playwright.
export function bindClickVideo(el){
  const clock=()=>performance.timeOrigin+performance.now();
  const video=el;
  const canvas=document.createElement('canvas');canvas.width=180;canvas.height=100;
  const ctx=canvas.getContext('2d',{willReadFrequently:true});
  if(!ctx||!window.firstClickWire||!video.requestVideoFrameCallback) throw Error('required diagnostic hooks unavailable');
  const noticeSelector='[role="status"],[role="alert"],[aria-live="polite"],[aria-live="assertive"],[data-testid="browser-live-waiting-overlay"]';
  const disclose=(value)=>value.trim().replace(/\s+/g,' ')
    .replace(/(?:https?|wss?):\/\/[^\s<>"']+/gi,'[address]').replace(/\/[\w./%-]*(?:\?|\/)[^\s<>"']*/g,'[path]')
    .replace(/\b(?:token|secret|password|authorization|cookie|api[_ -]?key)\s*[:=]\s*[^\s,;]+/gi,'[credential]')
    .replace(/[A-Za-z0-9_%=-]{24,}/g,'[id]').slice(0,320);
  const inView=(node)=>{
    const rect=node.getBoundingClientRect();
    if(rect.width<=1||rect.height<=1||rect.bottom<=0||rect.right<=0||rect.left>=innerWidth||rect.top>=innerHeight) return false;
    for(let elem=node;elem&&elem!==document.documentElement;elem=elem.parentElement){
      const style=getComputedStyle(elem);
      if(elem.hidden||style.display==='none'||style.visibility!=='visible'||style.opacity==='0') return false;
    }
    return true;
  };
  const snapshot=()=>{
    const frame=document.querySelector('[data-testid="browser-live-frame"]');
    const panel=(frame?.closest('[data-input-mode]')??document.querySelector('[data-testid="browser-live-panel-docked"]'));
    if(!panel) return {present:false,state:null,blocked:null,notice:null,lines:[],badge:null};
    const notices=[...panel.querySelectorAll(noticeSelector)];
    const toastNodes=[...document.querySelectorAll('[data-placement][aria-live="off"] [role="alert"],[data-placement][aria-live="off"] [role="status"]')];
    const nodes=[...new Set([...notices,...toastNodes])].filter(inView);
    const leaves=nodes.filter(n=>!nodes.some(other=>other!==n&&n.contains(other)));
    const lines=[];
    for(const node of leaves){
      const paragraphs=[...node.querySelectorAll('p')].filter(inView);
      for(const text of paragraphs.length?paragraphs.map(p=>p.innerText):[node.innerText]){
        if(!text) continue;
        const line=disclose(text);
        if(line&&!lines.includes(line)) lines.push(line);
      }
    }
    const badge=panel.querySelector('[data-testid="browser-live-status-chip"]');
    const handback=panel.querySelector('[data-testid="browser-live-handback-hint"]');
    const actions=[...panel.querySelectorAll('button')].filter(n=>inView(n)&&
      (/^Take over$/.test(n.innerText.trim())||n.getAttribute('data-testid')?.startsWith('browser-live-retry'))).map(n=>disclose(n.innerText));
    return {present:true,state:panel.getAttribute('data-input-state'),blocked:panel.getAttribute('data-input-blocked-by'),
      notice:panel.getAttribute('data-live-notice'),lines,badge:badge&&inView(badge)?disclose(badge.innerText):null,
      handback:handback&&inView(handback)?disclose(handback.innerText):null,actions};
  };
  let armed=null, latest=null, latestStart=0, frameHandle, waiter=null;
  const rows=[10,8,8,8,8,16,16,1];
  function decode(meta){
    if(!video.videoWidth||!video.videoHeight||video.readyState<2) return null;
    ctx.drawImage(video,0,0,180,100);
    const pixels=ctx.getImageData(0,0,180,100).data;
    const cell=(x,y)=>{const a=(180*y+x)*4;return [pixels[a],pixels[a+1],pixels[a+2]];};
    const code=[];
    for(let row=0;row<rows.length;row++){
      const bits=rows[row], y=Math.floor((row*97+48)/8);
      const left=cell(Math.floor(90/(bits+2)),y), right=cell(Math.floor(180*(bits+1.5)/(bits+2)),y);
      if(!(left[2]>left[0]+65&&right[0]>right[1]+75&&right[2]>right[1]+50)){
        if(row===0){
          const bg=cell(36,75);
          if(Math.max(...bg)<=19){
            let gold=0;
            for(let i=0;i<pixels.length;i+=4) if(Math.abs(pixels[i]-212)<=24&&Math.abs(pixels[i+1]-175)<=24&&Math.abs(pixels[i+2]-55)<=24) if(++gold>=4)break;
            if(gold>=4) latestStart=clock();
          }
        }
        return null;
      }
      let val=0;
      for(let bit=0;bit<bits;bit++){
        const color=cell(Math.floor(180*(bit+1.5)/(bits+2)),y);
        if(color.every(c=>c>=145)) val|=1<<bit;
        else if(!color.every(c=>c<=80)) return null;
      }
      code.push(val);
    }
    const [trial,load,down,up,click,firstDown,firstClick,persist]=code;
    if(persist>1||load<1||trial>1023) return null;
    return {trial,load,down,up,click,firstDown,firstClick,persist:persist===1,frame:meta.presentedFrames,at:clock()};
  }
  function loop(_now,meta){
    frameHandle=video.requestVideoFrameCallback(loop);
    const pic=decode(meta);
    latest=pic;
    if(waiter&&pic?.trial===waiter.trial&&pic.at>=waiter.freshSince){
      const complete=waiter;
      waiter=null;
      complete.resolve(pic);
    }
    if(!armed||armed.done) return;
    if(!pic||pic.trial!==armed.trial){
      const recognizedOther=!!pic||latestStart>=clock()-12;
      if(armed.clickAt&&recognizedOther) armed.otherPicture=true;
      if(!armed.clickAt&&armed.first&&recognizedOther&&!armed.prePictureChange) armed.prePictureChange=clock();
      return;
    }
    if(!armed.clickAt&&armed.first&&pic.load!==armed.first.load&&!armed.prePictureChange) armed.prePictureChange=pic.at;
    if(!armed.first) armed.first=pic;
    if(!armed.clickAt) return;
    if(pic.load!==armed.first.load&&armed.changedAt===null) armed.changedAt=pic.at;
    if(armed.last){
      armed.maxFrameGap=Math.max(armed.maxFrameGap,pic.at-armed.last.at);
      if(pic.click<armed.last.click||pic.down<armed.last.down||pic.load<armed.last.load) armed.regressed=true;
    }
    if(!armed.pointerSeen&&pic.down>0) armed.pointerSeen=pic.at;
    if(!armed.clickSeen&&pic.click>0) armed.clickSeen=pic.at;
    armed.last=pic;
    armed.frames++;
  }
  frameHandle=video.requestVideoFrameCallback(loop);
  function begin(trial){
    const prepAt=clock();
    armed={trial,prepAt,first:null,last:null,clickAt:null,pointerSeen:null,clickSeen:null,changedAt:null,
      maxFrameGap:0,frames:0,regressed:false,otherPicture:false,prePictureChange:null,pressPicture:null,
      local:[],samples:[],changes:[],baseline:null,wire:[],done:null};
    window.firstClickWire.current=armed.wire;
    return prepAt;
  }
  function waitPicture(trial,freshSince){
    if(armed?.trial===trial&&armed.first?.at>=freshSince) return Promise.resolve(armed.first);
    if(latest?.trial===trial&&latest.at>=freshSince) return Promise.resolve(latest);
    return new Promise(resolve=>{
      const what={trial,freshSince,resolve};
      waiter=what;
      setTimeout(()=>{if(waiter===what){waiter=null;resolve(null);}},8500);
    });
  }
  function recordBefore(){if(armed&&!armed.clickAt) armed.baseline=snapshot();}
  const noticeObserver=new MutationObserver(()=>{
    if(!armed?.clickAt||armed.done||clock()>armed.clickAt+3030) return;
    const s=snapshot(), previous=armed.changes.at(-1)?.[1]??armed.baseline;
    if(JSON.stringify(s)!==JSON.stringify(previous)&&armed.changes.length<100) armed.changes.push([Math.round(clock()-armed.clickAt),s]);
  });
  noticeObserver.observe(document.querySelector('[data-testid="browser-live-panel-docked"]')??document.body,
    {subtree:true,childList:true,characterData:true,attributes:true,attributeFilter:['data-input-state','data-input-blocked-by','data-live-notice','hidden','aria-hidden','style','class']});
  function localEvent(e){
    if(!armed||!armed.first||armed.done||!e.isTrusted||e.button!==0) return;
    const at=clock();
    const frame=document.querySelector('[data-testid="browser-live-frame"]');
    const hit=frame?.contains(e.target)&&!e.target.closest?.('button,[role="button"]');
    armed.local.push({type:e.type,at,picture:!!hit});
    if(e.type==='pointerdown'&&!armed.clickAt){
      armed.clickAt=at;
      armed.pressPicture=latest?{trial:latest.trial,load:latest.load,at:latest.at}:null;
      recordAtPointer(armed);
    }
  }
  function recordAtPointer(current){
    current.baseline=snapshot();
    current.samples.push([0,current.baseline]);
    const sample=(index)=>{
      if(armed!==current) return;
      const elapsed=clock()-current.clickAt;
      current.samples.push([Math.round(elapsed),snapshot()]);
      if(index===60){current.done=clock();return;}
      setTimeout(()=>sample(index+1),Math.max(0,current.clickAt+(index+1)*50-clock()));
    };
    setTimeout(()=>sample(1),50);
  }
  window.addEventListener('pointerdown',localEvent,{capture:true});
  window.addEventListener('pointerup',localEvent,{capture:true});
  video.firstClick={begin,waitPicture,recordBefore,startAt:()=>latestStart,latest:()=>latest,
    result:()=>armed,finished:()=>!!armed?.done,stop:()=>{
      window.firstClickWire.current=null;noticeObserver.disconnect();video.cancelVideoFrameCallback(frameHandle);
      window.removeEventListener('pointerdown',localEvent,true);window.removeEventListener('pointerup',localEvent,true);
    }};
}
