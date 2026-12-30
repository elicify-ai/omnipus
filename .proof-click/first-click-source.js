'use strict';
(() => {
  const raw=new URLSearchParams(location.search).get('clickTrial');
  const trial=raw===null?0:Number(raw);
  if(!Number.isInteger(trial)||trial<0||trial>1023) return;
  const key=`first-click-proof:${trial}`;
  const blank={loads:0,downs:0,ups:0,clicks:0,firstDown:0,firstClick:0};
  let state,persist=true;
  try { state={...blank,...JSON.parse(sessionStorage.getItem(key)??'null')}; }
  catch { state={...blank};persist=false; }
  ++state.loads;
  const canvas=document.querySelector('canvas'), ctx=canvas.getContext('2d');
  function update(){
    if(persist) {
      try{sessionStorage.setItem(key,JSON.stringify(state));}catch{persist=false;}
    }
    const rows=[[trial,10],[Math.min(state.loads,255),8],[Math.min(state.downs,255),8],
      [Math.min(state.ups,255),8],[Math.min(state.clicks,255),8],[state.firstDown,16],
      [state.firstClick,16],[persist?1:0,1]];
    ctx.fillStyle='#171717';ctx.fillRect(0,0,720,800);
    rows.forEach(([val,bits],i)=>{
      const split=720/(bits+2);
      for(let b=0;b<bits+2;b++){
        ctx.fillStyle=b===0?'#0067fc':b===bits+1?'#f20a86':(val>>(b-1))&1?'#eeeeee':'#161616';
        ctx.fillRect(Math.floor(b*split),i*97+4,Math.ceil(split),88);
      }
    });
  }
  for(const [event,key,stamp] of [['pointerdown','downs','firstDown'],['pointerup','ups',null],['click','clicks','firstClick']]){
    addEventListener(event,e=>{
      if(!e.isTrusted||e.button!==0) return;
      if(!state[key]&&stamp) state[stamp]=Date.now()%65536;
      ++state[key]; update();
    },true);
  }
  update();
})();
