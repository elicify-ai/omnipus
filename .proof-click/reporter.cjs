// Raw errors stay in runner scratch; only explicitly generated, redacted observations go to stdout.
class ClickReporter {
  fragment='';
  printsToStdio(){return true;}
  onStdOut(chunk,test){
    if(!test) return;
    const lines=(this.fragment+chunk.toString()).split('\n');
    this.fragment=lines.pop();
    for(const line of lines){
      if(!/^CLICK_(CONTROL|ROW|MISS) \{/.test(line)) continue;
      try{if(JSON.parse(line.slice(line.indexOf(' ')+1)).version===process.env.CLICK_VERSION) console.log(line);}
      catch{console.log('CLICK_BAD_REPORTER_EVENT');}
    }
  }
  onTestEnd(_test,result){
    this.fragment='';
    const errors=(result.errors??[]).map(e=>e.message??'').join('\n');
    const known=[['neutral tab must show','neutral_picture'],['LIVE_PROBE_READY','scripted_model'],
      ['exact tab ownership','tab_close_or_ownership'],['sound control must be audible','sound_control']];
    console.log('CLICK_TEST '+JSON.stringify({version:process.env.CLICK_VERSION,status:result.status,
      checkpoint:known.find(([text])=>errors.includes(text))?.[1]??null}));
  }
  onError(){console.log('CLICK_PLAYWRIGHT_ERROR raw_error_retained_privately');}
}
module.exports=ClickReporter;
