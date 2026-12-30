// Only the explicit numeric lane evidence leaves runner scratch.
class LateReporter {
  fragment='';
  printsToStdio(){return true;}
  onStdOut(chunk,test){
    if(!test)return;
    const lines=(this.fragment+chunk.toString()).split('\n');this.fragment=lines.pop();
    for(const line of lines) if(/^LATE_ROW \{/.test(line)) console.log(line);
  }
  onTestEnd(test,r){
    this.fragment='';
    const errors=(r.errors??[]).map(e=>e.message??'').join('\n');
    const code=errors.match(/LATE_ROUND_FAILED ([a-z0-9_]+)/i)?.[1]??null;
    console.log('LATE_PLAYWRIGHT '+JSON.stringify({version:process.env.LATE_VERSION,status:r.status,
      trial:Number(process.env.LATE_BEGIN)+test.repeatEachIndex+1,checkpoint:code}));
  }
  onError(){console.log('LATE_PLAYWRIGHT_ERROR raw_error_retained_privately');}
}
module.exports=LateReporter;
