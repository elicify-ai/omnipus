
// Only use the existing diagnostic wire observer. No page or input mutation.
const proofOpenTargetMs=300;
const proofLocatorLeadMs=40;
const proofBand=[225,425] as const;
function firstProofViewport(wire:TraceRow[],panelOpeningAt:number) {
  return wire.find(r=>r.station==='click-ws'&&r.direction==='out'&&r.kind==='browser_viewport'&&r.epochMs>=panelOpeningAt);
}
function proofAcks(wire:TraceRow[],sent?:TraceRow) {
  if (!sent||!Number.isInteger(sent.inputEpoch)||!Number.isInteger(sent.controlEpoch)) return [];
  return wire.filter(r=>r.station==='click-ws'&&r.direction==='in'&&r.kind==='browser_input_control_ack'&&
    r.wireSeq>sent.wireSeq&&r.inputEpoch===sent.inputEpoch&&r.controlEpoch===sent.controlEpoch);
}
function proofAckValue(acks:TraceRow[]) {
  if (!acks.length||acks.some(a=>typeof a.ok!=='boolean')) return 'OPEN';
  if (acks.some(a=>a.ok!==acks[0].ok)) return 'OPEN-conflicting';
  return acks[0].ok?'ok':'failed';
}
function proofTiming(wire:TraceRow[],panelOpeningAt:number,group:string) {
  const size=firstProofViewport(wire,panelOpeningAt);
  const opened=wire.find(r=>r.station==='click-ws'&&r.direction==='out'&&r.kind==='open'&&r.epochMs>=panelOpeningAt);
  const nav=opened&&wire.find(r=>r.station==='click-ws'&&r.direction==='out'&&r.kind==='navigate'&&r.wireSeq>opened.wireSeq);
  const sizeAcks=proofAcks(wire,size), openAcks=proofAcks(wire,opened), navAcks=proofAcks(wire,nav);
  const elapsed=size&&opened?opened.epochMs-size.epochMs:null;
  const alreadyAnswered=size&&opened?sizeAcks.some(a=>a.wireSeq<opened.wireSeq):null;
  const inBand=elapsed!==null&&elapsed>=proofBand[0]&&elapsed<=proofBand[1];
  return {size:size??null,opened:opened??null,nav:nav??null,sizeAcks,openAcks,navAcks,
    sizeAnswered:proofAckValue(sizeAcks),openAnswered:proofAckValue(openAcks),navAnswered:proofAckValue(navAcks),
    elapsed,alreadyAnswered,inBand,qualifies:group==='fixed-after'?alreadyAnswered===true:alreadyAnswered===false&&inBand};
}
