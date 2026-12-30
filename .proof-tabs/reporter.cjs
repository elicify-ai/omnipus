// Expose only diagnostic metrics and a finite checkpoint code. The JSON
// companion Playwright reporter retains every original error in runner scratch.
class TabsReporter {
  fragment = '';
  printsToStdio(){return true;}
  onStdOut(chunk,test){
    if(!test) return;
    const lines=(this.fragment+chunk.toString()).split('\n');
    this.fragment=lines.pop();
    for(const line of lines){
      if(!/^TABS_(READING|TRACE|ACTION|MEMORY|UNPROVED_PRIME) \{/.test(line)) continue;
      try {
        const body=JSON.parse(line.slice(line.indexOf(' ')+1));
        if(body.arm===process.env.TABS_ARM) console.log(line);
      } catch { console.log('TABS_REPORTER_EVENT_INVALID'); }
    }
  }
  onTestEnd(_test,result){
    this.fragment='';
    const errors=(result.errors??[]).map(e=>e.message??'').join('\n');
    const known=[['new tab start page decoded','start_page'],['fresh decoded fixture picture','fixture_picture'],
      ['exactly one page','tab_admission'],['exact played tab','tab_close'],['retained-source census','source_census'],
      ['all admitted O sources','control_sources'],['O positive control','control_still_audible'],
      ['every ordinal needs','receiver_unmeasurable'],['LIVE_PROBE_READY','fixture_model'],
      ['probe must have valid receiver','probe_unmeasurable'],['first source must be audibly received','initial_audio']];
    const checkpoint=known.find(([text])=>errors.includes(text))?.[1]??null;
    console.log('TABS_ASSERTION '+JSON.stringify({arm:process.env.TABS_ARM,status:result.status,checkpoint}));
  }
  onError(){ console.log('TABS_PLAYWRIGHT_ERROR raw_error_retained_in_private_report'); }
}
module.exports=TabsReporter;
