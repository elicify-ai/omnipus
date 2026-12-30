"""Append one observed browser round and derive the viewer sampler without changing earlier kits."""
from pathlib import Path
import hashlib
import shutil
import sys


def change(text,old,new):
    if text.count(old)!=1: raise ValueError('prior sampler anchor absent or ambiguous: '+old[:60])
    return text.replace(old,new)


def prepare(kit,tree,assets,mode='late'):
    prior=kit.parent/'.proof-click'
    spec=tree/'tests/e2e/browser-live-video.spec.ts'
    original=spec.read_bytes(); extra=(kit/('repair-round.ts' if mode=='repair' else 'round.ts')).read_bytes()
    title=b'Repair proof: trusted first gesture and wrong-tab guard' if mode=='repair' else b'One first-click round with passive late-receipt observation'
    assert title not in original and extra.count(title)==1
    for name in ('runLiveProbeSetup','openAnotherTab','assertAudioSignal','driveAgentToProbe','activeTab'):
        assert original.count(f'async function {name}('.encode())==1,name
    fixtures=spec.parent/'fixtures'
    js=(prior/'viewer.mjs').read_text()
    js=change(js,'const rows=[10,8,8,8,8,16,16,1];','const rows=[10,8,8,8,8,16,16,1,16,1,12,10,3,16,16,16,8,24];')
    js=change(js,'Math.floor((row*97+48)/8)','Math.floor((row*44+22)*.92/8)')
    js=change(js,'Math.floor(90/(bits+2))','Math.floor(54/(bits+2))')
    js=change(js,'Math.floor(180*(bits+1.5)/(bits+2))','Math.floor(108*(bits+1.5)/(bits+2))')
    js=change(js,'Math.floor(180*(bit+1.5)/(bits+2))','Math.floor(108*(bit+1.5)/(bits+2))')
    js=change(js,'const [trial,load,down,up,click,firstDown,firstClick,persist]=code;',
        'const [trial,load,down,up,click,firstDown,firstClick,persist,paint,paintKnown,maxGap,ticks,audio,entered,returned,gapEnd,n,pattern]=code;')
    js=change(js,'persist:persist===1,frame:meta.presentedFrames',
        'persist:persist===1,paint,paintKnown,maxGap,ticks,audio,entered,returned,gapEnd,n,pattern,frame:meta.presentedFrames')
    js=change(js,'if(!armed.first) armed.first=pic;', '''if(!armed.first){armed.first=pic;armed.firstPanel=snapshot();}
    if(!armed.gateReadyAt){const panel=video.closest('[data-input-mode]');
      if(panel?.getAttribute('data-input-state')==='ready'&&!panel.getAttribute('data-input-blocked-by'))armed.gateReadyAt=clock();}''')
    if mode=='repair':
        js=change(js,'!armed||!armed.first||armed.done||!e.isTrusted','!armed||armed.done||!e.isTrusted')
        js=change(js,"if(e.type==='pointerdown'&&!armed.clickAt)","if(hit&&e.type==='pointerdown'&&!armed.clickAt)")
        js=change(js,'function begin(trial){','function begin(trial,tabKey){')
        js=change(js,'armed={trial,prepAt,','armed={trial,prepAt,tabKey,selectedAt:null,')
        js=change(js,'const hit=frame?.contains(e.target)', '''if(e.type==='pointerup'&&e.target.closest?.('[data-testid^="browser-tab-"]')?.getAttribute('data-testid')===armed.tabKey)armed.selectedAt=at;
    const hit=frame?.contains(e.target)''')
        js=change(js,'return {present:true,state:', '''const dropped=panel.querySelector('[data-testid="browser-live-inputs-dropped"]');
    return {visibleDrop:dropped&&inView(dropped)?disclose(dropped.innerText):null,present:true,state:''')
    js=change(js,'if(armed.last){','if(!armed.peak||pic.maxGap>armed.peak.maxGap)armed.peak=pic;\n    if(!armed.hit||pic.n>armed.hit.n)armed.hit=pic;\n    if(armed.last){')
    if mode=='repair':
        js=change(js,'clickAt+3030','clickAt+4030')
        js=change(js,'if(index===60){current.done=clock();return;}','if(index===80){current.done=clock();return;}')
    else:
        js=change(js,'clickAt+3030','clickAt+15030')
        # Keep the original three seconds exact; after it, continue notices at 100 ms.
        js=change(js,'if(index===60){current.done=clock();return;}','if(index===180){current.done=clock();return;}')
        js=change(js,'current.clickAt+(index+1)*50-clock()',
            'current.clickAt+(index<60?(index+1)*50:3000+(index+1-60)*100)-clock()')
    with (fixtures/'first-late-viewer.mjs').open('x') as out:out.write(js)
    result=('repair-result.mjs','first-repair-result.mjs') if mode=='repair' else ('result.mjs','first-late-result.mjs')
    for src,dst in ((prior/'evidence.mjs','first-late-base.mjs'),(kit/result[0],result[1])):
        with (fixtures/dst).open('xb') as out:out.write(src.read_bytes())
    with spec.open('ab') as out:out.write(b'\n'+extra)
    assert spec.read_bytes()==original+b'\n'+extra
    assets.mkdir()
    shutil.copyfile(kit/'fixture.js',assets/'click-reading.js')
    print('LATE_PREPARE exact_spec_prefix_sha256='+hashlib.sha256(original).hexdigest())


if __name__=='__main__':
    prepare(*map(Path,sys.argv[1:4]),*(sys.argv[4:] or ['late']))
