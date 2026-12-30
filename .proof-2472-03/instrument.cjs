'use strict';
const LIST = '[data-testid="virtualized-message-list"]';
const BOX = 'textarea[aria-label="Message input"]';

// Runs in the measured browser, before application scripts. Nothing is mocked.
function install({list,box}) {
  const epoch = () => performance.timeOrigin+performance.now();
  const b = window.__chatBench = {frames:[],long:[],keys:[],marks:{},pointer:null,turn:null};
  try { new PerformanceObserver(e => { for (const x of e.getEntries()) b.long.push({at:performance.timeOrigin+x.startTime,ms:x.duration}); }).observe({type:'longtask',buffered:true}); }
  catch (e) { b.longError=String(e); }
  window.addEventListener('pointerdown', e => { if(e.isTrusted)b.pointer=performance.timeOrigin+e.timeStamp; }, {capture:true});
  window.addEventListener('keydown', e => {
    if (!document.activeElement?.matches(box) || !/^[a-z]$/.test(e.key)) return;
    const k={key:e.key,enqueued:performance.timeOrigin+e.timeStamp,handled:epoch(),drawn:null}; b.keys.push(k);
    function after() {
      const target=document.querySelector(box);
      if(target?.value.includes(e.key) && target.getBoundingClientRect().width) requestAnimationFrame(() => { k.drawn=epoch(); });
    }
    requestAnimationFrame(after);
  }, {capture:true});
  function rect(text, target, root=target) {
    if (!root || !target || !text) return null;
    if(Array.isArray(text)) {
      for(const token of text) {const r=rect(token,target,root);if(r)return r;}
      return null;
    }
    const tw=document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let n=tw.nextNode();n;n=tw.nextNode()) {
      const i=n.data.indexOf(text); if(i<0) continue;
      const range=document.createRange(); range.setStart(n,i); range.setEnd(n,i+text.length);
      const p=range.getBoundingClientRect(), l=target.getBoundingClientRect();
      const x=(p.left+p.right)/2,y=(p.top+p.bottom)/2;
      if(p.width>0 && p.height>0 && p.left>=l.left-1 && p.right<=l.right+1 && p.top>=Math.max(0,l.top)-1 && p.bottom<=Math.min(innerHeight,l.bottom)+1 && n.parentElement.contains(document.elementFromPoint(x,y))) return [p.top,p.left,p.width,p.height];
    }
    return null;
  }
  b.observe = (id, text) => {
    b.marks[id]={text,armed:epoch(),seen:null,steady:null,previous:null,stableSince:null,position:null};
  };
  b.scroll = (prefix,any=false) => {
    const target=document.querySelector(list);
    const min=(nodes) => {
      const ids=nodes.map(n=>Number(n.textContent.match(new RegExp(prefix+'-(\\d{5})'))?.[1])).filter(Number.isFinite);
      return ids.length ? Math.min(...ids) : null;
    };
    const rows=[...target.querySelectorAll('[data-message-role]')];
    const outer=target.getBoundingClientRect();
    const visible=rows.filter(n=>{const r=n.getBoundingClientRect();return r.top<outer.bottom&&r.bottom>outer.top;}).map(n=>n.getAttribute('data-message-id')).filter(Boolean);
    b.scrollWatch={prefix,min:min(rows),t:epoch(),trace:[],older:null,any,initialTop:target.scrollTop,initialKeys:visible};
  };
  const same = (a,v) => a && v && a.every((x,i)=>Math.abs(x-v[i])<=1);
  function frame() {
    const t=epoch(); b.frames.push(t);
    if (b.frames.length>6500) b.frames.shift();
    const target=document.querySelector(list);
    for (const m of Object.values(b.marks)) {
      if(m.steady) continue;
      const p=rect(m.text,target);
      if(p && m.firstInView==null) m.firstInView=t;
      if(p && m.previous && m.seen==null) {
        m.seen=t; // At least one paint opportunity followed the first hit-testable frame.
        if(window.__proofView)m.visible=window.__proofView();
      }
      if(p && same(p,m.anchor)) {
        if(t-m.stableSince>=300) { m.steady=t; m.position=p; }
      } else { m.anchor=p; m.stableSince=p?t:null; }
      m.previous=p;
    }
    if(b.turn) {
      const stop=document.querySelector('[data-testid="stop-btn"]');
      const send=document.querySelector('[data-testid="chat-send"]'), input=document.querySelector(box);
      if(stop?.getBoundingClientRect().width) b.turn.busy??=t;
      if(b.turn.busy&&send?.getBoundingClientRect().width&&input?.getBoundingClientRect().width&&!stop&&!input.disabled&&!input.readOnly){
        if(b.turn.freeCandidate) b.turn.free??=t;
        b.turn.freeCandidate=true;
      } else b.turn.freeCandidate=false;
    }
    if (target && b.scrollWatch) {
      const w=b.scrollWatch, outer=target.getBoundingClientRect();
      const rows=[...target.querySelectorAll('[data-message-role]')].map(n=>{
        const r=n.getBoundingClientRect(), item=n.textContent.match(new RegExp(w.prefix+'-(\\d{5})'));
        if(r.bottom<=outer.top||r.top>=outer.bottom)return null;
        const key=w.any?n.getAttribute('data-message-id'):item&&Number(item[1]);
        if(!key)return null;
        const moved=w.any ? target.scrollTop+1<w.initialTop&&!w.initialKeys.includes(key) : key<w.min;
        const token=item?.[0]??n.textContent.match(/BENCH-REPORT-\S+/)?.[0];
        return [key,r.top,w.older===null&&moved&&!!token&&rect(token,target,n)!==null];
      }).filter(Boolean);
      const last=w.trace.at(-1);
      if(last && w.older===null && (w.any||w.min!=null) && rows.some(([i,,visible])=>visible && last.rows.some(([j,,priorVisible])=>i===j&&priorVisible))) w.older=t;
      w.trace.push({t,top:target.scrollTop,h:target.scrollHeight,rows});
    }
    requestAnimationFrame(frame);
  }
  requestAnimationFrame(frame);
}

const cachePolicy=headers=>Object.fromEntries(Object.entries(headers)
  .map(([k,v])=>[k.toLowerCase(),v]).filter(([k])=>['cache-control','etag','last-modified','age','vary','content-encoding','content-length'].includes(k)));

async function trace(page, rate, cacheDetail=false) {
  const cdp=await page.context().newCDPSession(page);
  const requests=[], sockets=[], current=new Map(), live=new Map();
  const abs=({timestamp},i) => i.wall+(timestamp-i.mono)*1000;
  const scrub = raw => {try {return new URL(raw).pathname;} catch {return undefined;}};
  cdp.on('Network.requestWillBeSent', e=>{
    const p=current.get(e.requestId);
    if(p && e.redirectResponse) {p.end=abs(e,p);p.status=e.redirectResponse.status;}
    let url; try { const u=new URL(e.request.url); if (!['http:','https:'].includes(u.protocol)) return; url=u.pathname+u.search; } catch{return;}
    const initiator=e.initiator;
    const source=initiator.url??initiator.stack?.callFrames?.[0]?.url;
    const i={url,method:e.request.method,rtype:e.type,wall:e.wallTime*1000,mono:e.timestamp,initiator:{type:initiator.type,path:source&&scrub(source),request:initiator.requestId},key:e.requestId};
    current.set(e.requestId,i);requests.push(i);
  });
  if(cacheDetail){
    cdp.on('Network.requestServedFromCache',e=>{const i=current.get(e.requestId);if(i)i.servedFromCache=true;});
    cdp.on('Network.responseReceivedExtraInfo',e=>{
      const i=current.get(e.requestId);if(i){i.wireStatus=e.statusCode;i.wireCachePolicy=cachePolicy(e.headers);}
    });
  }
  cdp.on('Network.responseReceived',e=>{
    const i=current.get(e.requestId); if(!i)return;
    const timing=e.response.timing;
    i.headers=abs(e,i); i.status=e.response.status; i.cache=!!(e.response.fromDiskCache||e.response.fromServiceWorker);
    if(cacheDetail){i.cachePolicy=cachePolicy(e.response.headers);i.fromDiskCache=!!e.response.fromDiskCache;}
    i.proofId=Object.entries(e.response.headers).find(([k])=>k.toLowerCase()==='x-proof-2472')?.[1];
    if(timing) {
      const base=i.wall+(timing.requestTime-i.mono)*1000;
      i.timing=Object.fromEntries(['dnsStart','dnsEnd','connectStart','connectEnd','sslStart','sslEnd','sendStart','sendEnd','receiveHeadersStart','receiveHeadersEnd'].filter(k=>timing[k]>=0).map(k=>[k,base+timing[k]]));
      if(timing.sendEnd>=0 && timing.receiveHeadersStart>=0) i.wait=timing.receiveHeadersStart-timing.sendEnd;
    }
  });
  cdp.on('Network.loadingFinished',e=>{ const i=current.get(e.requestId); if(i){i.end=abs(e,i);i.bytes=e.encodedDataLength;} });
  cdp.on('Network.loadingFailed',e=>{ const i=current.get(e.requestId); if(i){i.end=abs(e,i);i.error=e.errorText;} });
  cdp.on('Network.webSocketCreated',e=>live.set(e.requestId,scrub(e.url)));
  for(const [event,kind] of [['Network.webSocketWillSendHandshakeRequest','handshake-send'],['Network.webSocketHandshakeResponseReceived','handshake-reply'],['Network.webSocketClosed','closed']]) cdp.on(event,e=>{
    sockets.push({path:live.get(e.requestId),key:e.requestId,kind,mono:e.timestamp,at:e.wallTime&&e.wallTime*1000,status:e.response?.status});
  });
  for(const [event,direction] of [['Network.webSocketFrameSent','out'],['Network.webSocketFrameReceived','in']]) cdp.on(event,e=>{
    const raw=e.response.payloadData;
    let frame; try{frame=JSON.parse(raw);}catch{}
    sockets.push({path:live.get(e.requestId),key:e.requestId,direction,mono:e.timestamp,type:frame?.type,bytes:Buffer.byteLength(raw)});
  });
  await cdp.send('Network.enable'); await cdp.send('Emulation.setCPUThrottlingRate',{rate});
  return {cdp,pack(from,to,first,newDocument=false) {
    const req=requests.filter(r=>r.wall<=to&&(!newDocument||r.wall>=from-3)&&(r.end==null||r.end>=from-3)).map(r=>({...r, startedMs:r.wall-from, waitMs:r.wait, transferMs:r.end!=null&&r.headers!=null?r.end-r.headers:null, endedByFirstPaint:r.end!=null&&r.end<=first}));
    const ref=requests.find(r=>r.wall>=from-30) || requests.at(-1);
    const stamped=sockets.map(s=>({...s,at:s.at??(ref?ref.wall+(s.mono-ref.mono)*1000:undefined)}));
    const ws=stamped.filter(s=>s.at>=from-3&&s.at<=to);
    const preOpenSocketKeys=stamped.filter(s=>s.kind==='handshake-reply'&&s.status===101&&s.at<from&&!stamped.some(c=>c.key===s.key&&c.kind==='closed'&&c.at<from)).map(s=>s.key);
    return {requests:req,sockets:ws,preOpenSocketKeys};
  }};
}

function blocks(events,start,end) {
  if(!Array.isArray(events)) throw new Error('Long-task instrument unavailable');
  const inside = events.filter(e=>e.ms>50 && e.at < end && e.at+e.ms > start);
  const clipped = inside.map(e=>Math.max(0,Math.min(end,e.at+e.ms)-Math.max(start,e.at)));
  return {longestMs:Math.max(0,...clipped),totalMs:clipped.reduce((a,b)=>a+b,0),count:inside.length};
}
module.exports={install,trace,blocks,LIST,BOX};
