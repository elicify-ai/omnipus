(() => {
  'use strict';
  const q=new URLSearchParams(location.search), id=Number(window.clickProofTrial??q.get('clickTrial'));
  if(!Number.isInteger(id)||id<1||id>1023)return;
  const storage=`first-click-proof:${id}`;
  let persistence=1, next;
  try {next=JSON.parse(sessionStorage.getItem(storage)??'null');} catch {persistence=0;}
  const v={load:0,down:0,up:0,click:0,dbl:0,pattern:0,n:0,downAt:0,clickAt:0,...next};
  v.load++;
  let fps=0,paintKnown=0,tickAt=performance.now(),maxGap=0,ticks=0,gapEnd=0;
  let audio=0,entered=0,returned=0,context;
  const bits=[10,8,8,8,8,16,16,1,16,1,12,10,3,16,16,16,8,24];
  const canvas=document.querySelector('#click-reading'), ctx=canvas.getContext('2d');
  ctx.scale(.5,.5);
  const stamp=()=>Date.now()%65536;
  const limited=(n,max)=>Math.max(0,Math.min(max,n));
  function draw(){
    const values=[id,limited(v.load,255),limited(v.down,255),limited(v.up,255),limited(v.click,255),v.downAt,v.clickAt,persistence,
      fps,paintKnown,limited(maxGap,4095),limited(ticks,1023),audio,entered,returned,gapEnd,limited(v.n,255),v.pattern];
    ctx.fillStyle='#171717';ctx.fillRect(0,0,720,800);
    bits.forEach((width,row)=>{
      const split=720/(width+2);
      for(let b=0;b<width+2;b++){
        ctx.fillStyle=b===0?'#0067fc':b===width+1?'#f20a86':(values[row]>>(b-1))&1?'#eeeeee':'#161616';
        ctx.fillRect(Math.floor(b*split),row*44+4,Math.ceil(split),36);
      }
    });
  }
  function save(){
    try{if(persistence)sessionStorage.setItem(storage,JSON.stringify(v));}catch{persistence=0;}
    draw();
  }
  // Tap the existing oscillator setup; never call AudioContext, resume, or play here.
  window.clickProofAudio={before(){if(audio===0){entered=stamp();audio=1;draw();}},
    after(ctx){if(!context&&ctx){context=ctx;returned=stamp();audio=ctx.state==='running'?3:2;draw();}}};
  // Observe only actual trusted page events. No synthesized event counts.
  for(const [order,[name,event]] of [['pointerdown','down'],['pointerup','up'],['click','click'],['dblclick','dbl']].entries()){
    addEventListener(name,e=>{
      if(!e.isTrusted||e.button!==0)return;
      // B has one measured preparation click; retain the timestamp of the next receipt.
      if(v[event]<2&&event==='down')v.downAt=stamp();
      if(v[event]<2&&event==='click')v.clickAt=stamp();
      v[event]++;
      v.pattern=((v.pattern<<3)|(order+1))&0xffffff;
      v.n++;save();
    },true);
  }
  try {
    const paints=new PerformanceObserver(list=>{
      const entry=list.getEntries().find(e=>e.name==='first-paint');
      if(entry){fps=Math.round(performance.timeOrigin+entry.startTime)%65536;paintKnown=1;draw();paints.disconnect();}
    });
    paints.observe({type:'paint',buffered:true});
  }catch{paintKnown=0;}
  setInterval(()=>{
    const now=performance.now(),gap=Math.round(now-tickAt);
    let changed=false;
    if(gap>maxGap){maxGap=gap;gapEnd=stamp();changed=true;}
    tickAt=now;ticks++;
    if(context){const a=context.state==='running'?3:2;if(a!==audio){audio=a;changed=true;}}
    if(changed||ticks%10===0)draw();
  },25);
  save();
})();
