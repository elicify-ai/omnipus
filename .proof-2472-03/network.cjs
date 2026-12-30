'use strict';
const http=require('node:http');
const net=require('node:net');
const {performance}=require('node:perf_hooks');
const {listen}=require('./model.cjs');

const latencyMs=80, bytesPerSecond=2_500_000, probeBytes=1024**2;
const limits={rtt:[65,115],mbit:[16,24]}; // 80 ms with timer slack; 20 Mbit/s ±20% for short browser transfers.
const median=a=>[...a].sort((a,b)=>a-b)[Math.floor(a.length/2)];
const round=x=>Number(x.toFixed(2));
const within=(n,[lo,hi])=>n>=lo&&n<=hi;

// A scratch-only full-duplex link. Bytes (including HTTP and upgraded WS) share
// one serialization clock per direction; propagation delay does not serialize packets.
async function overlay(target){
  const port=Number(new URL(target).port), sockets=new Set();
  const [up,down]=[{next:0},{next:0}];
  const server=net.createServer({allowHalfOpen:true},client=>{
    const upstream=net.createConnection({host:'127.0.0.1',port,allowHalfOpen:true});
    for(const socket of [client,upstream]){
      sockets.add(socket);socket.setNoDelay(true);
      socket.on('close',()=>sockets.delete(socket));
    }
    function direction(from,to,link){
      const queue=[];
      let timer=null, buffered=0, blocked=false, ended=false, stopped=false;
      const stop=()=>{stopped=true;if(timer!==null)clearTimeout(timer);};
      const abort=()=>{stop();from.destroy();to.destroy();};
      from.on('error',abort);to.on('error',abort);
      from.on('close',()=>{if(!ended)abort();});
      to.on('close',()=>{if(!to.writableFinished)abort();else stop();});
      function pump(){
        timer=null;
        if(stopped||blocked)return;
        while(queue.length){
          const wait=queue[0].at-performance.now();
          if(wait>0){timer=setTimeout(pump,Math.ceil(wait));return;}
          const {buf}=queue.shift();buffered-=buf.length;
          if(buffered<128*1024&&!ended)from.resume();
          if(!to.write(buf)){blocked=true;return;}
        }
        if(ended)to.end();
      }
      const kick=()=>{if(timer===null&&!stopped&&!blocked)pump();};
      to.on('drain',()=>{blocked=false;kick();});
      from.on('data',data=>{
        for(let i=0;i<data.length;i+=8192){
          const buf=data.subarray(i,i+8192);
          link.next=Math.max(link.next,performance.now())+1000*buf.length/bytesPerSecond;
          queue.push({buf,at:link.next+latencyMs/2});buffered+=buf.length;
        }
        if(buffered>=256*1024)from.pause();
        kick();
      });
      from.on('end',()=>{ended=true;kick();});
    }
    direction(client,upstream,up);direction(upstream,client,down);
  });
  const url=await listen(server);
  return {url,close:()=>new Promise(resolve=>{server.close(resolve);for(const socket of sockets)socket.destroy();})};
}

async function probeServer(Ws){
  const blob=Buffer.alloc(probeBytes,0x71);
  const service=http.createServer(async(req,res)=>{
    res.setHeader('cache-control','no-store');
    if(req.url==='/download')return res.end(blob);
    if(req.url==='/echo'&&req.method==='POST'){
      let count=0;
      for await(const part of req)count+=part.length;
      return res.end(String(count));
    }
    res.setHeader('content-type','text/html');res.end('<!doctype html><title>Local link probe</title>');
  });
  const sockets=new Ws.WebSocketServer({server:service,path:'/ws'});
  sockets.on('connection',ws=>ws.on('message',(data,binary)=>ws.send(data,{binary})));
  return {url:await listen(service),close:()=>new Promise(resolve=>{
    for(const ws of sockets.clients)ws.terminate();
    sockets.close();service.close(resolve);service.closeAllConnections();
  })};
}

async function configure(cdp){
  await cdp.send('Network.emulateNetworkConditions',{offline:false,latency:latencyMs,
    downloadThroughput:bytesPerSecond,uploadThroughput:bytesPerSecond});
}

async function measure(browser,url,native){
  const page=await browser.newPage({serviceWorkers:'block'});
  try{
    await page.goto(url,{waitUntil:'domcontentloaded',timeout:15000});
    if(native){const cdp=await page.context().newCDPSession(page);await cdp.send('Network.enable');await configure(cdp);}
    return await page.evaluate(async({bytes})=>{
      const http=[], ws=[], download=[], upload=[];
      const socket=new WebSocket(`${location.origin.replace(/^http/,'ws')}/ws`);
      const limited=(work,label)=>{
        let timer;
        return Promise.race([work,new Promise((_,no)=>{timer=setTimeout(()=>no(new Error(`link probe timeout: ${label}`)),5000);})]).finally(()=>clearTimeout(timer));
      };
      const next=(event)=>new Promise((resolve,reject)=>{
        socket.addEventListener(event,resolve,{once:true});
        socket.addEventListener('error',reject,{once:true});
      });
      async function post(data){
        const r=await fetch('/echo',{method:'POST',body:data,cache:'no-store',signal:AbortSignal.timeout(6000)});
        if(!r.ok||Number(await r.text())!==data.length)throw Error('wrong HTTP link probe echo length');
      }
      try{
        await limited(next('open'),'socket handshake');
        for(let i=0;i<8;i++){
          let start=performance.now();await post(String(i));
          if(i)http.push(performance.now()-start);
          const echo=next('message');start=performance.now();socket.send(`echo-${i}`);
          if((await limited(echo,'active socket echo')).data!==`echo-${i}`)throw Error('wrong WebSocket link probe payload');
          if(i)ws.push(performance.now()-start);
        }
        const data=new Uint8Array(bytes).fill(0x71);
        for(let i=0;i<3;i++){
          let start=performance.now();
          const r=await fetch('/download',{cache:'no-store',signal:AbortSignal.timeout(6000)});
          const buf=new Uint8Array(await r.arrayBuffer());
          if(!r.ok||buf.length!==bytes||buf.some(v=>v!==0x71))throw Error('wrong download link probe payload');
          download.push(performance.now()-start);
          start=performance.now();await post(data);upload.push(performance.now()-start);
        }
      }finally{socket.close();}
      return {http,ws,download,upload};
    },{bytes:probeBytes});
  }finally{await page.close();}
}

function comparison(base,slowed){
  const addedHttpMs=median(slowed.http)-median(base.http), addedWsMs=median(slowed.ws)-median(base.ws);
  const rate=arr=>8*probeBytes/(Math.max(1,median(arr)-median(slowed.http))*1000);
  const downloadMbit=rate(slowed.download),uploadMbit=rate(slowed.upload);
  return {addedHttpMs:round(addedHttpMs),addedWsMs:round(addedWsMs),downloadMbit:round(downloadMbit),uploadMbit:round(uploadMbit),
    rttOK:within(addedHttpMs,limits.rtt)&&within(addedWsMs,limits.rtt),
    speedOK:within(downloadMbit,limits.mbit)&&within(uploadMbit,limits.mbit)};
}

async function calibrate(browser,Ws,line){
  const server=await probeServer(Ws);
  const record=(method,data,extra={})=>line('NETWORK2472',{method,targetRttMs:latencyMs,targetMbit:20,probeBytes,limits,...extra,
    samples:Object.fromEntries(Object.entries(data).map(([k,arr])=>[k,arr.map(round)]))});
  try{
    const base=await measure(browser,server.url,false);
    record('direct',base);
    let native;
    try{native=await measure(browser,server.url,true);}
    catch(e){line('NETWORK2472_UNAVAILABLE',{method:'browser',reason:String(e.message).split('\n')[0]});}
    if(native){
      const result=comparison(base,native);record('browser',native,result);
      if(result.rttOK&&result.speedOK){line('NETWORK2472_SELECTED',{method:'browser'});return 'browser';}
    }
    const proxy=await overlay(server.url);
    try{
      const shaped=await measure(browser,proxy.url,false),result=comparison(base,shaped);
      record('tcp-overlay',shaped,result);
      if(!result.rttOK||!result.speedOK)throw Error('slow link did not prove both HTTP/WebSocket RTT and bidirectional throughput');
      line('NETWORK2472_SELECTED',{method:'tcp-overlay'});return 'tcp-overlay';
    }finally{await proxy.close();}
  }finally{await server.close();}
}
module.exports={configure,overlay,calibrate};
