// Exercise the real painted encoding and viewer decoder with DOM/canvas at the process edge.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {bindClickVideo,tapClickTransport} from './viewer.mjs';
const pixels=new Uint8ClampedArray(720*800*4), store=new Map(), listeners={};
let now=65534;
const painter={fillStyle:'#000000',fillRect(x,y,w,h){
  const color=[1,3,5].map(a=>parseInt(this.fillStyle.slice(a,a+2),16));
  for(let j=y;j<Math.min(800,y+h);j++) for(let i=x;i<Math.min(720,x+w);i++){
    const offset=(j*720+i)*4;
    for(let k=0;k<3;k++)pixels[offset+k]=color[k];
  }
}};
const input={URLSearchParams,location:{search:'?clickTrial=91'},document:{querySelector:()=>({getContext:()=>painter})},
  sessionStorage:{getItem:k=>store.get(k),setItem:(k,v)=>store.set(k,v)},
  Date:{now:()=>now},addEventListener:(event,fn)=>{listeners[event]=fn;}};
const code=readFileSync(new URL('./first-click-source.js',import.meta.url),'utf8');
runInNewContext(code,input);
const dest=new Uint8ClampedArray(180*100*4), observer={disconnect(){},observe(){}};
let rvfc;
const video={videoWidth:720,videoHeight:800,readyState:2,requestVideoFrameCallback(fn){rvfc=fn;return 1;},cancelVideoFrameCallback(){}};
globalThis.window={firstClickWire:{current:null},addEventListener(){},removeEventListener(){}};
globalThis.MutationObserver=function(){return observer;};
globalThis.document={body:{},querySelector:()=>null,createElement:()=>({getContext:()=>({
  drawImage(){for(let y=0;y<100;y++)for(let x=0;x<180;x++){
    const i=((y*8+4)*720+(x*4+2))*4;
    dest.set(pixels.subarray(i,i+4),(y*180+x)*4);
  }},getImageData:()=>({data:dest})})})};
bindClickVideo(video);
const sample=()=>{rvfc(0,{presentedFrames:1});const {at,frame,...body}=video.firstClick.latest();return body;};
assert.deepEqual(sample(),{trial:91,load:1,down:0,up:0,click:0,firstDown:0,firstClick:0,persist:true});
listeners.click({isTrusted:false,button:0});
assert.equal(sample().click,0,'script-generated click must not count');
listeners.pointerdown({isTrusted:true,button:0});now=65540;
listeners.pointerup({isTrusted:true,button:0});listeners.click({isTrusted:true,button:0});
assert.deepEqual(sample(),{trial:91,load:1,down:1,up:1,click:1,firstDown:65534,firstClick:4,persist:true});
runInNewContext(code,input);
assert.equal(sample().load,2);assert.equal(sample().click,1);
video.firstClick.stop();
const delivered=[];
globalThis.RTCPeerConnection=class{createDataChannel(){return link;}};
globalThis.RTCDataChannel=class{
  label='input-reliable';
  send(data){delivered.push(data);}
  addEventListener(_name,fn){this.deliver=fn;}
};
const link=new RTCDataChannel();
delete window.firstClickWire;
tapClickTransport();
window.firstClickWire.current=[];
new RTCPeerConnection().createDataChannel('input-reliable');
const packet=new Uint8Array(33);packet.set([79,66,73,2,2]);
const out=new DataView(packet.buffer);out.setUint32(5,0x38000,true);
out.setFloat64(9,7,true);out.setFloat64(17,8,true);out.setFloat64(25,27,true);
link.send(packet);
const finished=packet.slice();finished[4]=8;
link.deliver({data:finished.buffer});
assert.equal(delivered[0],packet,'transport observer must forward the original object');
assert.deepEqual(window.firstClickWire.current.map(({at,...event})=>event),[
  {dir:'out',kind:'mouse_down',input:7,control:8,seq:27,admitted:true},
  {dir:'in',kind:'finished',input:7,control:8,through:27,lost:null}]);
console.log('CLICK_PIXELS fixture_to_decoder trusted_only persistent_reload modulo_stamp and passive_wire=ok');
