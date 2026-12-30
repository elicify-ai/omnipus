'use strict';
const http=require('node:http');
const {listen}=require('./model.cjs');
const {trace}=require('./instrument.cjs');

const kinds=['immutable','etag','no-store'];
const pathFor=k=>`/assets/${k}.js`;
const policy={'immutable':'public, max-age=31536000, immutable',etag:'no-cache','no-store':'no-store'};
const must=(v,m)=>{if(!v)throw Error(m);};

async function cacheControl(browser,line){
  const origin={}, tag='"cache-witness-2472"';
  const server=http.createServer((req,res)=>{
    const kind=kinds.find(k=>pathFor(k)===req.url);
    if(!kind){
      res.writeHead(200,{'content-type':'text/html','cache-control':'no-store'});
      res.end(`<!doctype html>${kinds.map(k=>`<script src="${pathFor(k)}"></script>`).join('')}`);return;
    }
    const status=kind==='etag'&&req.headers['if-none-match']===tag?304:200;
    (origin[kind]??=[]).push(status);
    const extra=kind==='etag'?{etag:tag}:{};
    res.writeHead(status,{'content-type':'text/javascript','cache-control':policy[kind],...extra});
    res.end(status===304?undefined:`window.__cacheControl??=[];window.__cacheControl.push(${JSON.stringify(kind)});`);
  });
  const url=await listen(server), page=await browser.newPage({serviceWorkers:'block'});
  try{
    const observer=await trace(page,1,true);
    const docs=[];
    for(const n of [1,2]){
      if(n===2)await page.goto('about:blank',{waitUntil:'load'});
      await page.goto(`${url}/document-${n}`,{waitUntil:'load',timeout:15000});
      const seen=await page.evaluate(()=>({epoch:performance.timeOrigin,assets:window.__cacheControl}));
      must(JSON.stringify(seen.assets)===JSON.stringify(kinds),'control scripts did not execute on each fresh document');
      const packed=observer.pack(seen.epoch,Date.now()+10,Date.now()+10,true).requests;
      docs.push(Object.fromEntries(kinds.map(kind=>{
        const r=packed.find(r=>r.url===pathFor(kind));
        const witness=r&&{status:r.status,wireStatus:r.wireStatus,cachePolicy:r.cachePolicy,wireCachePolicy:r.wireCachePolicy,bytes:r.bytes,cache:r.cache,servedFromCache:r.servedFromCache};
        // Chromium has shown both the cached entity's 200 and the network's
        // 304 as the logical status. Preserve both fields; the origin and
        // ExtraInfo status below establish whether revalidation happened.
        const validStatus=r?.status===200||(n===2&&kind==='etag'&&r?.status===304);
        const header=r?.wireCachePolicy?.['cache-control']??r?.cachePolicy?.['cache-control'];
        must(r&&validStatus&&header===policy[kind],`control document ${n}, ${kind}: ${JSON.stringify(witness??null)}`);
        return [kind,{wireStatus:r.wireStatus??null,cache:!!(r.cache||r.servedFromCache),bytes:r.bytes??null}];
      })));
    }
    const [cold,warm]=docs;
    const expected={immutable:[200],etag:[200,304],'no-store':[200,200]};
    must(kinds.every(k=>JSON.stringify(origin[k])===JSON.stringify(expected[k])),'control origin failed immutable/304/no-store expectations');
    must(kinds.every(k=>cold[k].wireStatus===200&&!cold[k].cache&&cold[k].bytes>0),'cold cache witness did not record actual HTTP 200');
    must(warm.immutable.cache&&warm.immutable.wireStatus===null&&warm.immutable.bytes===0,'immutable control was not identified as served from cache');
    must(warm.etag.wireStatus===304&&warm['no-store'].wireStatus===200,'control confused upstream 304 and rendered HTTP 200');
    line('CACHE_CONTROL2472',{origin,cold,warm});
  }finally{
    await page.close();
    await new Promise(resolve=>{server.close(resolve);server.closeAllConnections();});
  }
}
module.exports={cacheControl};
