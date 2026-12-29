
// Test-only appended driver, kept outside every production archive.
type Px = {epochMs:number; spanMs:number; play:boolean; hz:number|null; rms:number};
type SourceSample = {fixture:string; epochMs:number; state:string; currentTime:number|null; hz:number; actualHz:number|null; rms:number|null};
type Stats = {reportId?:string; [key:string]:unknown};
type ListenerSample = Stats & {station:string; epochMs:number; picture?:number|string; windows?:Px[]; pictureStats?:Stats; browserEmitMs?:number};
type Kind = 'switch'|'open';
const lvRun = process.env.LV_RUN!;
const label = {version:process.env.LV_VARIANT!,block:process.env.LV_BLOCK!};
const sourcePath = path.join(lvRun,'source.jsonl');
const saveLV = (row:object) => fs.appendFileSync(path.join(lvRun,'observations.jsonl'),JSON.stringify({...row,...label})+'\n');
const rmsFloor = .01;
const cleanLV = (w:Px,hz:number) => w.play && w.hz!==null && w.rms>=rmsFloor && Math.abs(w.hz-hz)<=3;
const waitLV = (ms:number) => new Promise(resolve=>setTimeout(resolve,ms));
const toneOn = (s:SourceSample,hz:number) => s.state==='running' && s.hz===hz && s.actualHz!==null &&
  Math.abs(s.actualHz-hz)<=3 && (s.rms??0)>=rmsFloor;
const sampleOrder = (rows:Px[]) => rows.sort((a,b)=>a.epochMs-b.epochMs);

function probeFixture(html:string,id:string,hz:number) {
  const marker='var audioCtx = null, osc = null, gain = null;';
  const wiring='osc.connect(gain).connect(audioCtx.destination);';
  if (!html.includes(marker)||!html.includes(wiring)||!html.match(/osc\.frequency\.value = (440|880);/)) throw Error('fixture anchors changed');
  return html.replace(/osc\.frequency\.value = (440|880);/,`osc.frequency.value = probeHz;`)
    .replace(marker,`${marker}
      var meter = null, wave = null, sequence = 0, applied = 0, pending = false, probeHz = ${hz};
      setInterval(async function() {
        if (pending) return;
        pending = true;
        try {
          var rms = null, actualHz = null;
          if (meter) {
            meter.getFloatTimeDomainData(wave);
            var power = 0, first = null, last = null, count = 0;
            for (var i=0; i<wave.length; ++i) {
              power += wave[i]*wave[i];
              if (i && wave[i-1]<=0 && wave[i]>0) {
                var crossing = i-1-wave[i-1]/(wave[i]-wave[i-1]);
                if (first===null) first=crossing;
                last=crossing; count++;
              }
            }
            rms=Math.sqrt(power/wave.length);
            if (count>=4) actualHz=audioCtx.sampleRate*(count-1)/(last-first);
          }
          var row = { fixture:${JSON.stringify(id)}, sequence:++sequence, epochMs:Date.now(),
            hz:probeHz, actualHz:actualHz, rms:rms, state:audioCtx ? audioCtx.state : 'none', currentTime:audioCtx ? audioCtx.currentTime : null,
            visibility:document.visibilityState, gain:gain ? gain.gain.value : null };
          var res = await fetch(new URL('lv-sample.json', location.href),{method:'POST',body:JSON.stringify(row),cache:'no-store'});
          if (!res.ok) throw Error('source sample rejected');
          var tune = await res.json();
          if (tune.hz !== null && tune.serial > applied && osc) {
            probeHz = tune.hz;
            osc.frequency.value = probeHz;
            applied = tune.serial;
          }
        } finally { pending = false; }
      },100);`)
    .replace(wiring,`${wiring}
      meter=audioCtx.createAnalyser(); meter.fftSize=1024; wave=new Float32Array(1024); gain.connect(meter);`);
}

class PairedSources {
  private at=0;
  private carry='';
  private readonly cache=new Map<string,SourceSample[]>();
  read(id:string) {
    const fd=fs.openSync(sourcePath,'r');
    try {
      const remaining=fs.fstatSync(fd).size-this.at;
      if (remaining<0) throw Error('source trace truncated');
      if (remaining) {
        const bytes=Buffer.alloc(remaining);
        this.at+=fs.readSync(fd,bytes,0,bytes.length,this.at);
        const lines=(this.carry+bytes).split('\n');
        this.carry=lines.pop()!;
        for (const line of lines) {
          const row=JSON.parse(line);
          if (row.station!=='source') continue;
          if (!this.cache.has(row.fixture)) this.cache.set(row.fixture,[]);
          this.cache.get(row.fixture)!.push(row);
        }
      }
    } finally { fs.closeSync(fd); }
    return this.cache.get(id)??[];
  }
}

function settledTone(windows:Px[],hz:number,after:number,length:number) {
  let first:number|null=null, prev:number|null=null, count=0;
  for (const w of windows) {
    if (!cleanLV(w,hz)||w.epochMs-w.spanMs<after) { first=prev=null;count=0;continue; }
    if (first===null || prev===null || w.epochMs-prev>50) { first=w.epochMs;count=0; }
    prev=w.epochMs;
    if (++count>=4&&prev-first>=length) return first;
  }
  return null;
}

function bufferDelta(rows:Stats[]) {
  const b=rows.at(-1), a=b&&rows.find(r=>r.reportId&&r.reportId===b.reportId);
  if (!a||!b) return null;
  const delta=(key:string) => typeof a[key]==='number'&&typeof b[key]==='number' ? (b[key] as number)-(a[key] as number):null;
  const emitted=delta('jitterBufferEmittedCount');
  if (emitted===null||emitted<=0) return null;
  const scaled=(key:string) => {const seconds=delta(key); return seconds===null?null:1000*seconds/emitted;};
  const targetMs=scaled('jitterBufferTargetDelay'), minMs=scaled('jitterBufferMinimumDelay');
  return {reportId:b.reportId, emitted, delayMs:scaled('jitterBufferDelay'),targetMs,minMs,
    outsideHoldMs:targetMs===null||minMs===null?null:targetMs-minMs,samples:delta('totalSamplesReceived'),
    sampleSpanMs:delta('timestamp'),lost:delta('packetsLost'),concealed:delta('concealedSamples')};
}

function phaseStats(rows:ListenerSample[],from:number,to:number) {
  const selected=rows.filter(r=>r.station==='listener'&&from<=r.epochMs&&r.epochMs<=to);
  return {audio:bufferDelta(selected),video:bufferDelta(selected.flatMap(r=>r.pictureStats?[r.pictureStats]:[]))};
}

type TraceRow={station:string;epochMs:number;[key:string]:any};
type FirstFrame={id:number;epochMs:number;rtpTimestamp:number|null;x:number;y:number;retryX:number};
const clickRun=process.env.LV_RUN!;
const clickSave=(r:object)=>fs.appendFileSync(path.join(clickRun,'observations.jsonl'),JSON.stringify(r)+'\n');
const clickWait=(ms:number)=>new Promise(resolve=>setTimeout(resolve, Math.max(0,ms)));
const address=(s:string)=>s.replace(/https?:\/\/[^\s"']+/g,'[URL]');
function clickPageFixture(html:string,fixture:string) {
  const marker="document.addEventListener('click', function () {";
  if (html.split(marker).length!==2) throw Error('pointer fixture anchor changed');
  return html.replace(marker,`var pointerSequence=0;
    function reportPointer(kind,e) {
      var row={pointerProbe:true,fixture:${JSON.stringify(fixture)},sequence:++pointerSequence,epochMs:Date.now(),kind:kind,
         trusted:!!(e&&e.isTrusted),xRatio:e?e.clientX/innerWidth:null};
      fetch(new URL('lv-sample.json',location.href),{method:'POST',body:JSON.stringify(row),cache:'no-store',keepalive:true}).catch(function(){});
    }
    document.addEventListener('pointerdown',function(e){reportPointer('pointerdown',e);},true);
    document.addEventListener('pointerup',function(e){reportPointer('pointerup',e);},true);
    reportPointer('ready');
    ${marker}`);
}
function sourceReceipts() {
  return fs.readFileSync(path.join(clickRun,'source.jsonl'),'utf8').trim().split('\n').filter(Boolean).map(line=>JSON.parse(line) as TraceRow);
}
function gatewayAround(epochMs:number) {
  return fs.readFileSync(path.join(clickRun,'gateway.log'),'utf8').split('\n').flatMap(line=>{
    const iso=line.match(/\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)/)?.[0];
    if (!iso || Math.abs(Date.parse(iso)-epochMs)>1000 || !/browser|webrtc|cdp|capture|input/i.test(line)) return [];
    const msg=address(line).replace(/(token|password|cookie|secret|authorization)[=:][^\s]+/gi,'$1=[REDACTED]');
    return [{epochMs:Date.parse(iso),line:msg.slice(0,440)}];
  });
}
function receiptIn(rows:TraceRow[],id:string,begin:number,end:number,minX:number,maxX:number) {
  return rows.find(r=>r.station==='click-source'&&r.fixture===id&&r.kind==='pointerdown'&&r.trusted===true&&
    r.epochMs>=begin-3&&r.epochMs<=end&&r.xRatio>=minX&&r.xRatio<=maxX);
}
function refusalTexts(rows:TraceRow[],before:TraceRow,from:number,end:number) {
  return rows.filter(r=>r.station==='click-panel'&&from<=r.epochMs&&r.epochMs<end).flatMap(r=>
    (r.messages as string[]).filter(text=>!before.messages.includes(text)&&/clicks?|keys?|input|try again|switch(?:ed|ing)|could not|not carried out|didn.t respond/i.test(text))
      .map(text=>({epochMs:r.epochMs,text}))).filter((r,i,a)=>i===a.findIndex(v=>v.text===r.text));
}

