'use strict';
(() => {
  const query = new URLSearchParams(location.search);
  const ordinal = Number(query.get('ordinal') ?? 0);
  const mode = query.get('mode') || 'K';
  const finalProbe = query.get('probe') === '1';
  if (!Number.isInteger(ordinal) || ordinal < 0 || ordinal > 21) throw Error('diagnostic ordinal outside 0–21');
  const hz = [330, 660, 1320][ordinal % 3];
  const webAudio = mode.startsWith('Q');
  const canvas = document.querySelector('canvas'), ctx = canvas.getContext('2d');
  const audio = new Audio();
  audio.preload = 'none';
  audio.src = `tone-${hz}.wav`;
  audio.loop = true;
  let engine, oscillator, gain, start, initiated = false, progressed = false, requestedStop = false, failed = false;
  let census = null, responders = new Map(), censusId = 0;
  const channel = new BroadcastChannel('limit-tabs:'+location.pathname.replace(/index\.html$/, ''));

  function state() {
    if (!initiated) return 0;
    if (failed || (!webAudio && audio.error)) return 6;
    if (webAudio) {
      if (!requestedStop && engine?.state==='running' && engine.currentTime-start >= 0.18) progressed = true;
      if (requestedStop && engine?.state==='suspended') return 5;
      if (requestedStop && engine?.state==='running') return 4;
      return progressed && engine?.state==='running' ? 2 : 1;
    }
    if (!audio.paused && audio.currentTime >= 0.18 && audio.readyState >= 2) progressed = true;
    if (requestedStop && audio.paused && progressed) return 3;
    return progressed && !audio.paused && !audio.ended ? 2 : 1;
  }

  function cells(values, y, h) {
    const w=canvas.width/values.length;
    for (let i=0; i<values.length; i++) {
      ctx.fillStyle = values[i] === 2 ? '#075dfa' : values[i] === 3 ? '#f30c8f' : values[i] ? '#e9e9e9' : '#171717';
      ctx.fillRect(Math.floor(i*w), y, Math.ceil(w), h);
    }
  }
  const bits = (v, n) => Array.from({length:n}, (_,i) => (v >> i) & 1);
  function draw() {
    ctx.fillStyle='#131313';
    ctx.fillRect(0,0,canvas.width,canvas.height);
    cells([2,...bits(ordinal,5),...bits(state(),3),3], 65, 130);
    if (census) {
      const tallies = [census.size, ...[2,3,4,5,1,6].map(code => [...census.values()].filter(s=>s===code).length)];
      tallies.forEach((value,i) => cells([2,...bits(value,5),3], 218+i*70, 50));
    }
  }
  draw();
  setInterval(draw, 80);

  channel.onmessage = ({data}) => {
    if (data?.kind==='query' && ordinal>=1 && ordinal<=20 && !finalProbe) {
      const before=state(), clock=webAudio ? engine?.currentTime : audio.currentTime;
      if (before!==2) {
        channel.postMessage({kind:'reply', id:data.id, ordinal, state:before});
      } else {
        setTimeout(() => {
          const after=state(), next=webAudio ? engine?.currentTime : audio.currentTime;
          channel.postMessage({kind:'reply',id:data.id,ordinal,state:after===2 && Math.abs(next-clock)<0.06 ? 1 : after});
        },220);
      }
    } else if (finalProbe && data?.kind==='reply' && data.id===censusId &&
               Number.isInteger(data.ordinal) && data.ordinal>=1 && data.ordinal<=20 &&
               Number.isInteger(data.state) && data.state>=0 && data.state<=6) {
      responders.set(data.ordinal,data.state);
    }
  };
  if (finalProbe) {
    const request = () => channel.postMessage({kind:'query',id:censusId});
    censusId=Date.now();
    request();
    setTimeout(request, 300);
    setTimeout(request, 950);
    setTimeout(() => { census=new Map(responders); draw(); }, 1800);
  }

  document.body.addEventListener('click', async event => {
    if (!ordinal || !event.isTrusted) return;
    try {
      if (!initiated) {
        initiated=true;
        if (webAudio) {
          engine=new AudioContext();
          oscillator=engine.createOscillator();
          gain=engine.createGain();
          oscillator.frequency.value=hz;
          gain.gain.value=0.2;
          oscillator.connect(gain).connect(engine.destination);
          start=engine.currentTime;
          oscillator.start();
          await engine.resume();
        } else {
          await audio.play();
        }
      } else if (!requestedStop && !finalProbe && (mode==='P' || webAudio)) {
        requestedStop=true;
        if (webAudio) {
          oscillator.stop();
          if (mode==='Q-suspend') await engine.suspend();
        } else {
          audio.pause();
        }
      }
    } catch { failed=true; }
    draw();
  });
})();
