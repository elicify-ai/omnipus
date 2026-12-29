"""Use the independently compiled recovery fixture; move only its trigger."""
from pathlib import Path
import subprocess
import sys

kit, tree = map(Path, sys.argv[1:3])
subprocess.run([sys.executable,'-I',str(kit/'prepare-ways.py'),str(kit),str(tree)],check=True)


def change(text, old, new):
    if text.count(old)!=1: raise ValueError(f'not one anchor: {old}')
    return text.replace(old,new)


folder=tree/'pkg/tools/browser'
path=folder/'captureext/embedded/encoder.js'
s=path.read_text()
s=change(s,"  causeProbe(ticket, 'get_user_media_start');\n  if (typeof globalThis.waysAcquire === 'function') globalThis.waysAcquire(command.target_id);",'''  const probeDelay = globalThis.waysBeforeAcquire?.(tabId, command.target_id);
  if (probeDelay) await probeDelay;
  causeProbe(ticket, 'get_user_media_start');''')
path.write_text(s)

path=folder/'stall_campaign_linux_test.go'
s=path.read_text()
s=change(s,' ChromeEventTime float64 `json:"chromeEventTime,omitempty"`',' ChromeEventTime float64 `json:"chromeEventTime,omitempty"`\n HoldMS float64 `json:"holdMs,omitempty"`')
path.write_text(s)

path=folder/'stall_ways_linux_test.go'
s=path.read_text()
start=s.index(' window.waysAcquire = target =>'); end=s.index('\n return true;',start)
s=s[:start]+''' window.waysBeforeAcquire = (tab,target) => {
   if (!arm || arm.selected!==tab) return null;
   const plan=arm; arm=null;
   const before=performance.now();
   causeProbe({tabId:tab},'window_release_signal');
   window.waysSignal(JSON.stringify({seq:plan.seq,tab,target}));
   return new Promise(resolve=>setTimeout(resolve,plan.delay)).then(()=>{
     causeProbe({tabId:tab},'window_gum_delay_elapsed',{holdMs:performance.now()-before});
   });
 };'''+s[end:]
s=change(s,'if e.Stage=="main_navigation_commit" && !e.Blank && gum>0 && commit==0 {commit=e.T}', 'if e.Stage=="main_navigation_commit" && !e.Blank && commit==0 {commit=e.T}')
s=s[:s.index('func waysOffsets(')]+s[s.index('func waysStatus('):]
s=s[:s.index('func TestLiveViewChromeHeldTabWaysOut(')]+s[s.index('func waysTrial('):]
s=change(s,'redChrome,attempt,qualified int) (bool,bool) {','redChrome,attempt int,next *windowController) (bool,bool) {')
s=change(s,'h:=&waysHold{seq:attempt,offset:time.Duration(waysOffsets(attempt,qualified))*time.Millisecond,start:make(chan struct{}),abort:make(chan struct{})}', '''delay:=next.delay()
 h:=&waysHold{seq:attempt,start:make(chan struct{}),abort:make(chan struct{})}''')
s=change(s,'map[string]any{"seq":attempt,"exclude":redChrome,"url":url}', 'map[string]any{"seq":attempt,"exclude":redChrome,"url":url,"delay":delay}')
s=change(s,'err:=runTab(enc,evaluateScript("waysArm("+string(payload)+")",nil));end()', '''var armed bool
 err:=runTab(enc,evaluateScript("window.waysArm("+string(payload)+")",&armed));end()
 if err==nil && !armed {err=fmt.Errorf("encoder did not acknowledge the trigger")}''')
s=change(s,' return tab,runTab(lane,evaluateScript(waysEncoder,nil))',''' var installed bool
 if err:=runTab(lane,evaluateScript(waysEncoder,&installed));err!=nil {return nil,err}
 if !installed {return nil,fmt.Errorf("encoder did not install the trigger")}
 var callable bool
 err:=runTab(lane,evaluateScript(`typeof window.waysArm==='function' && typeof window.waysDisarm==='function' && typeof window.waysBeforeAcquire==='function' && typeof window.waysSignal==='function'`,&callable))
 if err==nil && !callable {err=fmt.Errorf("encoder trigger or signal binding is not callable")}
 return tab,err''')
s=change(s,''' action:=""
 if poisoned {action=waysActions[qualified%len(waysActions)]}
 causeNotice(t,"WAYS_ATTEMPT",map[string]any{"trial":attempt,"start":start.UnixMilli(),"offset_ms":h.offset.Milliseconds(),
  "poisoned":poisoned,"action":action,"commit_minus_gum_ms":delta,"gate":held,"error":waysStatus(t,"verify poisoned tab",err),
  "picture_ms":stallField(meter.Blue,start.UnixMilli()),"capture_page":observed})''',''' next.record(delay,delta,poisoned,held["release_target_matched"]==true)
 action:=""
 if poisoned && next.phase=="recover" {action=next.assign()}
 causeNotice(t,"WINDOW_ROW",map[string]any{"trial":attempt,"arm":next.arm,"phase":next.phase,"section":next.section,"start":start.UnixMilli(),"delay_ms":delay,
  "poisoned":poisoned,"action":action,"commit_minus_gum_ms":delta,"window_3_to_5":delta!=nil && *delta>=3 && *delta<=5,"gate":held,
  "valid":err==nil && observed.Found && held["release_target_matched"]==true && delta!=nil,"error":waysStatus(t,"verify poisoned tab",err),
  "picture_ms":stallField(meter.Blue,start.UnixMilli()),"capture_page":observed})''')
s=change(s,'if poisoned {cleanupID=waysRecover(t,f,panel,p,trace,red,opened.ID,target,identity,url,attempt,action)}', 'if action!="" {var ms *int64; cleanupID,ms=waysRecover(t,f,panel,p,trace,red,opened.ID,target,identity,url,attempt,action);next.recovery(action,ms)}')
s=change(s,'trial int,action string) string {','trial int,action string) (string,*int64) {')
s=change(s,' return tabID\n}', ' if picture!=0 {elapsed:=picture-start.UnixMilli();return tabID,&elapsed};return tabID,nil\n}')
s=change(s,'causeNotice(t,"WAYS_RECOVERY",','causeNotice(t,"WINDOW_RECOVERY",')
s=change(s,' "os"\n','')
path.write_text(s)
(folder/'stall_window_linux_test.go').write_text((kit/'window-trial.go.in').read_text())
