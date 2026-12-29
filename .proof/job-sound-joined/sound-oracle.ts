// Diagnostic metric, not a change to the original score or a new product threshold.
function correctedTone(windows:Px[],hz:number,after:number,length:number,wrongHz:number[]) {
  let first:number|null=null, prev:number|null=null, badStart:number|null=null, count=0;
  const reset=()=>{first=prev=badStart=null;count=0;};
  for (const w of windows) {
    const starts=w.epochMs-w.spanMs;
    if (!Number.isFinite(starts)||w.spanMs<=0||starts<after||!w.play||w.rms<rmsFloor||w.hz===null||
        !Number.isFinite(w.rms)||!Number.isFinite(w.hz)||wrongHz.some(f=>cleanLV(w,f))) { reset();continue; }
    if (prev!==null&&(w.epochMs-prev>50||w.epochMs<=prev)) reset();
    const exact=cleanLV(w,hz);
    if (!exact) {
      if (first===null||Math.abs(w.hz-hz)>=hz*.005) {reset();continue;}
      badStart??=starts;
      if (w.epochMs-badStart>50) {reset();continue;}
      prev=w.epochMs;
      continue; // wait for a clean closing sample; don't accept an open excursion
    }
    badStart=null;
    first??=w.epochMs;
    prev=w.epochMs;
    if (++count>=4&&prev-first>=length) return first;
  }
  return null;
}
