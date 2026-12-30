'use strict';
const fs=require('node:fs');
const cp=require('node:child_process');
const path=require('node:path');
const http=require('node:http');
const {once}=require('node:events');
const {createInterface}=require('node:readline');
const {model,fixtureModel,listen,delay}=require('./model.cjs');
const {install,trace,blocks,LIST,BOX}=require('./instrument.cjs');
const {overlay,configure,calibrate}=require('./network.cjs');
const {cacheControl}=require('./cache-control.cjs');
const [job,mode,rawRate,pin]=process.argv.slice(2);
const timeout=15000;
const password='Only-for-local-bench-19296';
const prefixes=['BENCH-SHORT-ROW','BENCH-LONG-ROW','BENCH-SECOND-ROW','BENCH-THIRD-ROW','BENCH-FOURTH-ROW'];
const line=(kind,data)=>console.log(`${kind} ${JSON.stringify(data)}`);
function opening(kind,{requests,ws,...data}){
  const key=[data.pin,data.profile,data.rate,data.chat,data.how,data.rep,data.cacheState].join(':');
  line(kind,{key,...data,requestCount:requests.length,socketEventCount:ws.length});
  // Keep the GitHub opening row small without losing any independent trace event.
  for(let i=0;i<requests.length;i+=16)line('HTTP2472',{key,offset:i,items:requests.slice(i,i+16)});
  for(let i=0;i<ws.length;i+=32)line('WS2472',{key,offset:i,items:ws.slice(i,i+32)});
}
const must=(value,message)=>{if(!value)throw new Error(message);};
async function click(locator,step){
  try {await locator.click({timeout});}
  catch(e){throw new Error(`${step}: ${String(e.message).split('\n').slice(0,9).join(' | ')}`,{cause:e});}
}
function version(pin){
  const work=path.join(job,pin), home=path.join(work,'home');
  fs.mkdirSync(home);
  return {pin,work,home,env:{PATH:process.env.PATH,HOME:home,OMNIPUS_HOME:home,XDG_CACHE_HOME:path.join(home,'bench-cache'),TMPDIR:process.env.TMPDIR,OMNIPUS_SKIP_BROWSER_PREPROVISION:'1',OMNIPUS_LOG_LEVEL:'warn',LANG:'C.UTF-8'}};
}
const urlFor=(gw,chat)=>`${gw.url}/#/sessions/${encodeURIComponent(chat.ID)}`;
const api='/api/v1';

async function gateway({pin,work,home,env},label,timed) {
  const socket=http.createServer(), address=await listen(socket);
  await new Promise(resolve=>socket.close(resolve));
  const url=`http://127.0.0.1:${new URL(address).port}`, config=path.join(home,'config.json');
  const cfg=fs.existsSync(config)?JSON.parse(fs.readFileSync(config,'utf8')):{version:1,sandbox:{ssrf:{allow_internal:['127.0.0.1','localhost','::1']}},gateway:{}};
  Object.assign(cfg.gateway,{port:Number(new URL(url).port),host:'127.0.0.1',hot_reload:true});
  fs.writeFileSync(config,JSON.stringify(cfg,null,2),{mode:0o600});
  const out=fs.createWriteStream(path.join(work,`gateway-${label}.log`),{flags:'wx',mode:0o600});
  const proc=cp.spawn(path.join(work,'omnipus'),['start'],{env:{...env,PROOF_2472_HTTP:timed?'1':'0'},stdio:['ignore','pipe','pipe']});
  const exited=once(proc,'exit');
  const server=new Map();
  proc.stderr.pipe(out,{end:false});
  proc.stdout.pipe(out,{end:false});
  const reader=createInterface({input:proc.stdout});
  reader.on('line',s=>{
    const m=/^PROOF2472_HTTP\t(\d+)\t(\d+)\t(-?\d+)\t(\d+)\t(\d+)$/.exec(s);
    if(m){const [,id,a,b,c,n]=m;server.set(id,{start:+a/1000,first:+b>0?+b/1000:null,end:+c/1000,bodyBytes:+n});}
  });
  async function stop(){
    if(proc.exitCode===null&&proc.signalCode===null){
      proc.kill('SIGTERM');
      if(!await Promise.race([exited.then(()=>true),delay(3500).then(()=>false)])){proc.kill('SIGKILL');await exited;}
    }
    reader.close();out.end();
  }
  try{
    for(let i=0;i<160;i++){
      must(proc.exitCode===null&&proc.signalCode===null,`gateway ${label} exited: ${proc.exitCode??proc.signalCode}`);
      const health=await fetch(url+'/health',{signal:AbortSignal.timeout(700)}).catch(()=>null);
      if(health?.ok){must(!timed||health.headers.has('x-proof-2472'),'timing overlay absent on the shared HTTP listener');return {pin,url,stop,server};}
      await delay(250);
    }
    throw new Error(`gateway ${label} did not become healthy`);
  }catch(e){await stop();throw e;}
}

async function seed(browser,provider,v){
  const {pin,work,home,env}=v;
  const g=await gateway(v,'seed',false);
  try{
    const p=await browser.newPage();
    try{must((await p.goto(g.url+'/health',{waitUntil:'domcontentloaded',timeout}))?.ok(),'headed Chrome cannot reach loopback /health');}finally{await p.close();}
    const r=await fetch(g.url+api+'/onboarding/complete',{method:'POST',headers:{'content-type':'application/json'},body:JSON.stringify({provider:{id:'openrouter',auth_method:'api_key',api_key:'sk-or-v1-local-fixture-not-a-real-key',model:fixtureModel,endpoint:provider.url},admin:{username:'bench',password}}),signal:AbortSignal.timeout(timeout)});
    must(r.ok,`fixture onboarding HTTP ${r.status}`);
  }finally{await g.stop();}
  const fixtureLog=fs.openSync(path.join(work,'fixture.log'),'wx',0o600);
  const r=cp.spawnSync(path.join(work,'fixture'),['-test.run','^TestChatOpenSpeedFixture$','-test.v','-test.timeout=12m'],{env:{...env,BENCH_HOME:home,BENCH_DATA:'L',BENCH_TURN_FIXTURE:'0',BENCH_SKILL_AUDIT:'0'},stdio:['ignore',fixtureLog,fixtureLog],timeout:13*60*1000});
  fs.closeSync(fixtureLog);
  must(r.status===0,`fixture failed (exit ${r.status}, signal ${r.signal??'none'}); see fixture.log`);
  const d=JSON.parse(fs.readFileSync(path.join(home,'bench-fixture.json'),'utf8'));
  must(d.Data==='L'&&d.Chats.length===5&&d.Chats.every((c,i)=>c.Prefix===prefixes[i]&&c.End===`${prefixes[i]}-LAST-READABLE`),'wrong quiet fixture chat set or newest markers');
  line('FIXTURE2472',{pin,data:d.Data,chats:d.Chats.map(({Prefix,Lines,Bytes,Steps,Helpers,IndexBytes})=>({Prefix,Lines,Bytes,Steps,Helpers,IndexBytes})),storedChats:d.StoredChats,agents:d.Agents,skills:d.InstalledSkills,files:d.WorkspaceFiles,tasks:d.Tasks,auditBytes:d.AuditBytes,notifications:d.Notifications});
  return d;
}

function witnesses({box,list}){
  const now=()=>performance.timeOrigin+performance.now();
  window.__proofClicks=[];
  window.addEventListener('click',e=>{
    if(!e.isTrusted||!e.target.matches(box))return;
    const el=e.target;
    if(el!==document.activeElement||el.disabled||el.readOnly)return;
    window.__proofClicks.push({at:now(),eventAt:performance.timeOrigin+e.timeStamp});
  },true);
  window.__proofView=()=>{
    const el=document.querySelector(list);if(!el)return null;
    const b=el.getBoundingClientRect();const rows=[...el.querySelectorAll('[data-message-role]')];
    return {top:el.scrollTop,fromBottom:Math.max(0,el.scrollHeight-el.scrollTop-el.clientHeight),height:el.clientHeight,mounted:rows.length,inViewport:rows.filter(n=>{const r=n.getBoundingClientRect();return r.top<b.bottom&&r.bottom>b.top;}).length};
  };
}

async function expectPaint(page,key){
  await page.waitForFunction(k=>window.__chatBench?.marks[k]?.seen!=null,key,{timeout});
  return page.evaluate(k=>window.__chatBench.marks[k].seen,key);
}
async function setupReady(page,chat){
  await page.evaluate(text=>window.__chatBench.observe('setup',text),chat.End);
  await expectPaint(page,'setup');
}
const round=x=>Number(x.toFixed(3));
function sliced(t,end,spans){
  const limits=[t,end,...spans.flatMap(a=>a.slice(0,2)).filter(k=>k>t&&k<end)].sort((a,b)=>a-b);
  const ms={};
  for(let i=1;i<limits.length;i++){
    const a=limits[i-1],b=limits[i];if(b<=a)continue;
    const kind=spans.find(([s,e])=>s<=a&&e>=b)?.[2]??'notAttributed';
    ms[kind]=(ms[kind]??0)+b-a;
  }
  must(Math.abs(Object.values(ms).reduce((a,b)=>a+b,0)-(end-t))<.01,'nonconserving wall-clock split');
  return Object.fromEntries(Object.entries(ms).map(([k,v])=>[k,round(v)]));
}
function account(traceData,server,t,read,done,firstInView){
  const phases=[],spans=[];
  const add=(a,b,k)=>{if(Number.isFinite(a)&&Number.isFinite(b)&&a<b)spans.push([a,b,k]);};
  add(firstInView,read,'paintOpportunity');
  for(const s of traceData.sockets.filter(s=>s.kind==='handshake-send')){
    const r=traceData.sockets.find(r=>r.key===s.key&&r.kind==='handshake-reply');
    add(s.at,r?.at??done,'connection');
  }
  const requests=traceData.requests.map(r=>{
    const k=r.timing??{}, previous=server.get(r.proofId);
    const s=previous&&previous.start>=r.wall-10?previous:null;
    const endpoint=r.url.split('?')[0];
    const auth=['/state','/auth/session','/auth/validate'].some(part=>endpoint===api+part);
    const kind=r.rtype==='Document'||r.rtype==='Script'||r.rtype==='Stylesheet'?'pageAndScripts':auth?'sessionCheck':'requests';
    add(k.dnsStart,k.dnsEnd,'connection');add(k.connectStart,k.connectEnd,'connection');
    add(k.sendStart,k.sendEnd,'sendingRequest');
    add(s?.start,s?.first??s?.end,'serverToFirstWrite');
    add(k.receiveHeadersStart??r.headers,r.end,'receivingResponse');
    phases.push([r.wall,r.end??r.headers,kind]);
    const off=x=>Number.isFinite(x)?round(x-t):null;
    const safeCacheDetail=endpoint.startsWith('/assets/')||r.rtype==='Document';
    const cache=safeCacheDetail?{wireStatus:r.wireStatus??null,cachePolicy:r.cachePolicy??null,wireCachePolicy:r.wireCachePolicy??null,
      servedFromCache:!!(r.cache||r.servedFromCache),fromDiskCache:!!r.fromDiskCache}:{};
    return {key:r.key,path:r.url,method:r.method,type:r.rtype,initiator:r.initiator,status:r.status,start:off(r.wall),headers:off(k.receiveHeadersStart??r.headers),end:off(r.end),wireBytes:r.bytes,cache:r.cache,error:r.error,timing:Object.fromEntries(Object.entries(k).map(([name,value])=>[name,off(value)])),browserWaitMs:r.wait==null?null:round(r.wait),server:s?{start:off(s.start),first:off(s.first),end:off(s.end),bodyBytes:s.bodyBytes}:null,...cache};
  });
  // Chronology only: the last observed target data is not necessarily a rendering dependency.
  const lastEnd=Math.max(t,...traceData.requests.filter(r=>r.isTarget&&r.end!=null&&r.end<=read).map(r=>r.end));
  if(lastEnd>t)add(lastEnd,read,'afterTargetResponseBeforeReadable');
  const priority=['paintOpportunity','connection','sendingRequest','serverToFirstWrite','receivingResponse','pageAndScripts','sessionCheck','requests','afterTargetResponseBeforeReadable'];
  spans.push(...phases);
  spans.sort((a,b)=>priority.indexOf(a[2])-priority.indexOf(b[2]));
  return {requests,untilReadable:sliced(t,read,spans),afterReadable:sliced(read,done,spans),ws:traceData.sockets.map(({mono,at,...s})=>({...s,at:round(at-t)})),warmSockets:traceData.preOpenSocketKeys};
}

async function openOne(page,net,g,chat,how,rate,rep,visit,scope,controls){
    const cold=visit==='cold';
    if(cold){
      scope.address=urlFor(g,chat);
      if(how==='app'){
        // Discover the actual restored-route URL through the UI, not a fabricated workspace.
        await page.goto(scope.address,{waitUntil:'domcontentloaded',timeout});await setupReady(page,chat);
        await page.waitForFunction(id=>{const h=new URL(location.hash.slice(1),location.origin);return h.pathname.startsWith('/workspaces/')&&h.searchParams.get('open')===id;},chat.ID,{timeout});
        scope.address=page.url();
      }
      await page.addInitScript(text=>{const arm=()=>{if(window.__chatBench)window.__chatBench.observe('open',text);else requestAnimationFrame(arm);};arm();},chat.End);
    }else{
      // Same tab, HTTP cache and authentication; force document navigation without a reload.
      await page.goto('about:blank',{waitUntil:'load',timeout});
      must(page.url()==='about:blank','return visit never left the original document');
    }
    let cacheCleared=false;
    if(cold&&how==='app'){
      await net.cdp.send('Network.clearBrowserCache');cacheCleared=true;
      await page.reload({waitUntil:'commit',timeout});
    }else await page.goto(scope.address,{waitUntil:'commit',timeout});
    const t=await page.evaluate(()=>performance.timeOrigin);
    must(cold||t>scope.coldOrigin,'warm visit did not create a fresh document');
    if(cold)scope.coldOrigin=t;
    must(Number.isFinite(t)&&t>0,'missing trusted opening boundary');
    const read=await expectPaint(page,'open');
    // Do not count a click on the previous chat's composer during a sidebar switch.
    await click(page.locator(BOX),'selected chat text field');
    const clicked=await page.evaluate(()=>window.__proofClicks.at(-1));
    must(read>=t&&clicked?.at>=t,'missing trusted click/focus or newest text measured before opening');
    await page.waitForFunction(([list,box])=>!!document.querySelector(list)&&document.activeElement?.matches(box),[LIST,BOX],{timeout});
    const view=await page.evaluate(()=>({view:window.__chatBench.marks.open.visible,afterClick:window.__proofView(),firstInView:window.__chatBench.marks.open.firstInView,long:window.__chatBench.long,err:window.__chatBench.longError,nav:performance.getEntriesByType('navigation')[0]?.toJSON(),hash:location.hash}));
    const entered=new URL(view.hash.slice(1),g.url);
    must(entered.searchParams.get('open')===chat.ID||decodeURIComponent(entered.pathname).endsWith('/'+chat.ID),'marker seen on an unexpected chat route');
    must(view.view&&!view.err,'visible viewport or long-task instrumentation missing');
    const done=Math.max(read,clicked.at), td=net.pack(t,done,read,true);
    const targetPath=`${api}/sessions/${encodeURIComponent(chat.ID)}`;
    for(const r of td.requests)r.isTarget=r.url.split('?')[0]===targetPath||r.url.split('?')[0].startsWith(`${targetPath}/`);
    const timing=account(td,g.server,t,read,done,view.firstInView);
    if(g.network!=='direct'){
      const traffic=timing.ws.filter(e=>e.path===api+'/chat/ws');
      const active=traffic.some(e=>e.status===101)||timing.warmSockets.length>0;
      must(active&&traffic.some(e=>e.direction==='out')&&traffic.some(e=>e.direction==='in'),'slow opening lacks a bidirectional product WebSocket witness');
    }
    if(controls){
      must(timing.requests.some(r=>r.server&&r.server.first!=null&&r.server.start<=r.server.first&&r.server.first<=r.server.end),'HTTP timing failed to join a completed request');
      await page.evaluate(()=>window.__chatBench.observe('absent','BENCH-ABSENT-2472'));
      let rejected=false;
      try{await page.waitForFunction(()=>window.__chatBench.marks.absent.seen!=null,null,{timeout:350});}catch(e){if(e.name!=='TimeoutError')throw e;rejected=true;}
      must(rejected,'negative control: phantom newest text counted as readable');
      const before=await page.evaluate(({box})=>{
        const el=document.querySelector(box), n=window.__proofClicks.length;
        el.blur();el.dispatchEvent(new MouseEvent('click',{bubbles:true}));return [n,window.__proofClicks.length];
      },{box:BOX});
      must(before[0]===before[1],'negative control: synthetic unfocused click counted as usable');
      const parts=sliced(0,10,[[0,6,'first'],[4,9,'second']]);
      must(parts.first===6&&parts.second===3&&parts.notAttributed===1,'overlapping interval control was double counted');
      line('CONTROL2472',{pin:g.pin,profile:g.profile,serverJoin:true,phantomTextRejected:true,untrustedClickRejected:true,intervalUnion:parts});
    }
    const navigation=Object.fromEntries(['type','fetchStart','requestStart','responseStart','responseEnd','domInteractive','domContentLoadedEventEnd','loadEventEnd','transferSize'].map(k=>[k,view.nav?.[k]??null]));
    return {pin:g.pin,profile:g.profile,network:g.network,rate,rep,how,chat:chat.Prefix,archiveBytes:chat.Bytes,
      cacheState:visit,cacheCleared,documentOrigin:t,contextSerial:scope.serial,
      readableMs:round(read-t),trustedClickMs:round(clicked.at-t),bothMs:round(done-t),inputQueueMs:round(clicked.at-clicked.eventAt),navigation,
      viewportAtReadable:view.view,viewportAfterClick:view.afterClick,firstTextHitTestMs:round(view.firstInView-t),longTasks:blocks(view.long,t,done),...timing};
}

async function bind(browser,v,d,profile,network){
  const g=await gateway(v,profile,true);
  let proxy;
  async function stop(){if(proxy)await proxy.close();await g.stop();}
  try{
    if(network==='tcp-overlay'){proxy=await overlay(g.url);g.url=proxy.url;}
    Object.assign(g,{profile,network});
    const context=await browser.newContext();
    try{
      const started=Date.now();
      const login=await context.request.post(g.url+api+'/auth/login',{data:{username:'bench',password},timeout});
      const end=Date.now();
      must(login.ok(),`fixture login HTTP ${login.status()}`);
      const auth=await context.storageState();must(auth.cookies.length>0,'fixture login returned no browser session');
      const id=login.headers()['x-proof-2472'];
      const s=g.server.get(id);must(id,'login response lacks HTTP timing id');
      line('LOGIN2472',{pin:g.pin,profile,wallMs:end-started,status:login.status(),serverToFirstWriteMs:s?.first!=null?round(s.first-s.start):null,serverTotalMs:s?round(s.end-s.start):null});
      const response=await context.request.get(`${g.url}${api}/workspaces/${encodeURIComponent(d.Workspaces[0])}`,{timeout});
      must(response.ok(),`fixture workspace HTTP ${response.status()}`);
      const workspace=(await response.json()).name;
      must(typeof workspace==='string'&&workspace.length>0,'fixture workspace display name missing');
      return {g,d,auth,workspace,stop};
    }finally{await context.close();}
  }catch(e){await stop();throw e;}
}

async function runCells(browser,{g,d,auth},rate,reps){
  const rows=prefixes.slice(0,2).flatMap((_,i)=>['app','link'].map(h=>[i,h]));
  let completed=0,serial=0;
  for(let rep=1;rep<=reps;rep++)for(let j=0;j<rows.length;j++){
    const [i,how]=rows[(j+rep-1)%rows.length], chat=d.Chats[i],scope={serial:++serial};
    const ctx=await browser.newContext({storageState:auth,viewport:{width:1440,height:1000},serviceWorkers:'block'});
    let phase='setup';
    try{
      const page=await ctx.newPage();await page.bringToFront();
      const net=await trace(page,rate,true);
      if(g.network==='browser')await configure(net.cdp);
      await page.addInitScript(install,{list:LIST,box:BOX});
      await page.addInitScript(witnesses,{list:LIST,box:BOX});
      for(const visit of ['cold','warm']){
        phase=visit;
        opening('OPEN2472',await openOne(page,net,g,chat,how,rate,rep,visit,scope,completed===0));
        completed++;
      }
    }catch(e){line('ERROR2472',{pin:g.pin,phase,rep,how,chat:chat.Prefix,message:String(e.message).split('\n')[0]});throw e;}
    finally{await ctx.close();}
  }
  const expected=rows.length*reps*2;
  must(completed===expected,'one or more measured openings failed; do not treat as complete');
  line('COMPLETE2472',{pins:[g.pin],mode,profile:'cache',rate,completed,errors:0,expected});
}

async function main(){
  const rate=Number(rawRate), modules=path.join(job,pin,'src','node_modules');
  const {chromium}=require(path.join(modules,'playwright'));
  const provider=await model();
  let browser,bound;
  try{
    browser=await chromium.launch({executablePath:process.env.PROOF_CHROME,headless:false,args:['--disable-dev-shm-usage','--no-proxy-server','--no-first-run','--disable-background-networking']});
    line('BROWSER2472',{mode,rate,browser:browser.version(),machine:require('node:os').hostname(),pins:[pin]});
    await cacheControl(browser,line);
    const network=await calibrate(browser,require(path.join(modules,'ws')),line);
    const v=version(pin), d=await seed(browser,provider,v);
    bound=await bind(browser,v,d,'cache',network);
    await runCells(browser,bound,rate,mode==='cache-smoke'?1:5);
  }finally{
    if(bound)await bound.stop();
    if(browser)await browser.close();
    await provider.close();
  }
}
main().catch(e=>{console.error('PROOF2472_FAILED',String(e.message).split('\n')[0]);process.exitCode=1;});
