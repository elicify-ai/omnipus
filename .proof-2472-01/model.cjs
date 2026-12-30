'use strict';
const http = require('node:http');
const fixtureModel = 'deepseek/deepseek-v4.1-flash'; // Local endpoint only; this name satisfies the product's catalog.
const lastToken = 'BENCH-STREAM-FINISHED';
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
function listen(server) {
  return new Promise((ok, no) => {
    server.once('error', no);
    server.listen(0, '127.0.0.1', () => ok(`http://127.0.0.1:${server.address().port}`));
  });
}
async function model() {
  const events = [];
  const server = http.createServer(async (req, res) => {
    const path = new URL(req.url, 'http://localhost').pathname;
    function json(status, data) { res.writeHead(status, {'content-type':'application/json'}); res.end(JSON.stringify(data)); }
    if (req.method === 'GET' && /\/(v1\/)?models$/.test(path)) return json(200, {object:'list',data:[{id:fixtureModel,object:'model'}]});
    if (req.method !== 'POST' || !/\/(v1\/)?chat\/completions$/.test(path)) return json(404, {error:{message:'Unexpected local fixture route'}});
    const parts = [];
    for await (const part of req) parts.push(part);
    let body;
    try { body = JSON.parse(Buffer.concat(parts)); } catch { return json(400, {error:{message:'Invalid local fixture request'}}); }
    const id = 'fixture-answer';
    const usage = {prompt_tokens:1100,completion_tokens:400,total_tokens:1500};
    if (!body.stream) return json(200,{id,object:'chat.completion',model:fixtureModel,choices:[{index:0,message:{role:'assistant',content:'Fixture ready'},finish_reason:'stop'}],usage});
    const input=Array.isArray(body.messages)?body.messages:[];
    const user=input.findLastIndex(m=>m.role==='user' && /BENCH-TURN-\d{3}(?!\d)/.test(JSON.stringify(m.content)));
    const match=JSON.stringify(input[user]?.content??'').match(/(?:BENCH-WORK-(PLAIN|TOOLS|OVERLAP) )?BENCH-TURN-(\d{3})(?!\d)/);
    if (!match) return json(400,{error:{message:'No fixture turn marker in model input'}});
    const [,mode,tag]=match;
    const results=input.slice(user+1).filter(m=>m.role==='tool'&&m.tool_call_id?.startsWith(`call_bench_${tag}_`));
    const expected=results.map((m,i)=>m.tool_call_id===`call_bench_${tag}_${i+1}`).every(Boolean);
    const requestedTool=body.tools?.some(t=>t.function?.name==='list_directory');
    if(mode==='TOOLS'&&(!expected||results.length>10||!requestedTool))return json(400,{error:{message:'Fixture tool step or catalog unavailable'}});
    const event = {started:Date.now(),chunks:[],finished:0,tag,mode:mode??'STREAM',step:results.length,bodyBytes:parts.reduce((n,p)=>n+p.length,0),lastToolResult:results.length?JSON.stringify(results.at(-1).content).slice(0,800):null}; events.push(event);
    res.writeHead(200, {'content-type':'text/event-stream','cache-control':'no-cache'});
    const packet = (delta, finish_reason) => 'data: '+JSON.stringify({id,object:'chat.completion.chunk',model:fixtureModel,choices:[{index:0,delta,finish_reason}]})+'\n\n';
    res.flushHeaders();
    if(mode==='TOOLS'&&results.length<10) {
      const step=results.length+1;
      if(step===1){res.write(packet({role:'assistant',content:`BENCH-STREAM-STARTED-${tag}\n\n`},null));event.chunks.push(Date.now());}
      res.write(packet({tool_calls:[{index:0,id:`call_bench_${tag}_${step}`,type:'function',function:{name:'list_directory',arguments:JSON.stringify({path:'bench-docs',limit:1,offset:step-1})}}]},null));
      event.chunks.push(Date.now());res.end(packet({},'tool_calls')+'data: [DONE]\n\n');event.finished=Date.now();return;
    }
    const chunks=mode==='OVERLAP'?180:60;
    for (let i=0;i<chunks && !res.destroyed;i++) {
      const content = i === 0 ? (mode==='TOOLS'?`BENCH-FINAL-STARTED-${tag}\n\n`:`BENCH-STREAM-STARTED-${tag}\n\n`) : i === chunks-1 ? `\n\n${lastToken}-${tag}` : i%14===1 ? '\n\n| Product | Status |\n|--|--|\n| inventory | ready |\n\n' : i%14===7 ? '\n\n```text\nInventory status ready\n```\n\n' : `Field checkpoint ${i}: status reviewed. `;
      res.write(packet({...(i===0?{role:'assistant'}:{}),content}, null)); event.chunks.push(Date.now());
      if (i<chunks-1) await delay(65);
    }
    if (!res.destroyed) { res.end(packet({},'stop')+'data: [DONE]\n\n'); event.finished=Date.now(); }
  });
  return { url:await listen(server), events, close:()=>new Promise(resolve=>{server.close(resolve);server.closeAllConnections();}) };
}
module.exports = {model, fixtureModel, lastToken, listen, delay};
