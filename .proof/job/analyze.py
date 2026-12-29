from collections import Counter
from pathlib import Path
from statistics import median
import json
import math
import sys

ROOT = Path(sys.argv[1])


def load(p):
    return [json.loads(l) for l in p.open()] if p.is_file() else []


def finite(x):
    return isinstance(x, (int, float)) and math.isfinite(x)


def med(values):
    vals = [v for v in values if finite(v)]
    return round(median(vals), 4) if vals else None


def slope(points, coverage=300):
    pts = [(x,y) for x,y in points if finite(x) and finite(y)]
    if len(pts) < 4 or max(x for x,_ in pts)-min(x for x,_ in pts) < coverage:
        return None
    u, v = sum(x for x,_ in pts)/len(pts), sum(y for _,y in pts)/len(pts)
    den = sum((x-u)**2 for x,_ in pts)
    return round(sum((x-u)*(y-v) for x,y in pts)/den,6) if den else None


def browser_clock(rows, frequency):
    rows = sorted(rows,key=lambda x:x['monoMs'])
    return {'n':len(rows),'pitch':med(x.get(frequency) for x in rows),
            'rates':dict(Counter(str(x.get('sampleRate')) for x in rows)),
            'clock_ratio':slope((x.get('monoMs'),x.get('contextMs')) for x in rows),
            'output_ratio':slope((x.get('outputMonoMs'),x.get('outputContextMs')) for x in rows
                                 if (x.get('outputMonoMs') or 0)>0 and (x.get('outputContextMs') or 0)>0),
            'base_latency_ms':med(1000*x['baseLatency'] for x in rows if finite(x.get('baseLatency'))),
            'output_latency_ms':med(1000*x['outputLatency'] for x in rows if finite(x.get('outputLatency'))),
            'max_poll_gap_ms':round(max((b['monoMs']-a['monoMs'] for a,b in zip(rows,rows[1:])),default=0),1)}


def native_delta(rows):
    rows = [r for r in rows if r.get('native')]
    if len(rows)<2: return None
    key=lambda r:(r['native']['peer'],r['native']['reportId'],r['native']['ssrc'])
    if len({key(r) for r in rows})!=1: return {'report_changed':True}
    a,b=rows[0],rows[-1]
    t0,t1=a['native'].get('timestamp'),b['native'].get('timestamp')
    dt=t1-t0 if finite(t0) and finite(t1) and t1>t0 else b['epochMs']-a['epochMs']
    if dt < 250: return None
    def delta(k):
        x,y=a['native'].get(k),b['native'].get(k)
        return y-x if finite(x) and finite(y) and y>=x else None
    def rate(k):
        value=delta(k)
        return round(value*1000/dt,4) if value is not None else None
    def delay(k):
        n=delta('jitterBufferEmittedCount'); value=delta(k)
        return round(1000*value/n,2) if n and value is not None else None
    out={'wall_ms':round(dt,1),'ssrc':b['native'].get('ssrc')}
    for k in ('packetsReceived','packetsLost','concealedSamples','silentConcealedSamples','insertedSamplesForDeceleration',
              'removedSamplesForAcceleration','totalSamplesReceived','totalSamplesDuration','jitterBufferEmittedCount'):
        out[k+'_per_sec']=rate(k)
    for k in ('jitterBufferDelay','jitterBufferTargetDelay','jitterBufferMinimumDelay'): out[k+'_ms']=delay(k)
    if out['totalSamplesReceived_per_sec'] is not None and out['concealedSamples_per_sec'] is not None:
        out['nominal_minus_concealed_per_sec']=round(out['totalSamplesReceived_per_sec']-out['concealedSamples_per_sec'],1)
    return out


def rate_rtp(rows, side):
    key=side+'_us'; rows=[r for r in rows if r.get(side) and r[key]]
    pts=[]; base=None; previous=None; steps=[]; seq_steps=[]; reordered=0
    for r in rows:
        ts,seq=r[side]['timestamp'],r[side]['seq']
        if base is None: base=ts
        if previous is not None:
            dd=(ts-previous[0])&0xffffffff
            if dd>=2**31:
                reordered+=1; continue
            steps.append(dd);seq_steps.append((seq-previous[1])&0xffff)
        pts.append((r[key]/1000,1000*((ts-base)&0xffffffff)/r['clockRate']))
        previous=(ts,seq)
    return {'n':len(rows),'slope':slope(pts),'packet_tick_median':med(steps),'nonunit_seq':sum(x!=1 for x in seq_steps),
            'reordered':reordered,'max_wall_gap_ms':round(max(((b[key]-a[key])/1000 for a,b in zip(rows,rows[1:])),default=0),2)}


def window_segments(windows, hz, analysers):
    # Off-pitch waves must persist and agree with independent autocorrelation.
    candidates=[]; chain=[]
    for w in windows:
        f=w.get('hz'); ref=w.get('ref',{}).get('hz')
        bad=finite(f) and not w.get('empty') and w['rms']>=.01 and finite(ref) and abs(ref-997)<=2 and .01<=abs(f/hz-1)<.12
        if not bad or chain and (w['frame']!=chain[-1]['frame']+chain[-1]['length'] or abs(f-chain[-1]['hz'])>3):
            if chain: candidates.append(chain)
            chain=[]
        if bad: chain.append(w)
    if chain: candidates.append(chain)
    out=[]
    for group in candidates:
        lo,hi=group[0]['epochMs'],group[-1]['epochMs']
        if hi-lo<290: continue
        center=med(w['hz'] for w in group)
        hits=[r['analyser']['hz'] for r in analysers if lo<=r['epochMs']<=hi+60 and finite(r.get('analyser',{}).get('hz'))]
        agreeing=[x for x in hits if abs(x-center)<=3]
        out.append(dict(first=lo,last=hi,hz=center,duration_ms=round(hi-lo+20,1),confirmed=len(agreeing)>=2,
                        analyser=med(hits),ref=med(w['ref']['hz'] for w in group)))
    return out


def analyze_trial(trial, dwell, listener, source, capture, relay, machine):
    after=trial['shown']; end=trial['end']; t=trial['epochMs']; hz=trial['hz']
    silence_rtp=[r for r in relay if dwell and dwell['quietOn']<=r['epochMs']<=t]
    quiet_counts={'quiet_rx_packets':len(silence_rtp),
              'quiet_tx_packets':sum(bool(r.get('out') and r['out']['ok']) for r in silence_rtp),
              'quiet_first_ms':silence_rtp[0]['epochMs']-dwell['quietOn'] if silence_rtp else None,
              'quiet_last_ms':silence_rtp[-1]['epochMs']-dwell['quietOn'] if silence_rtp else None,
              'quiet_largest_ingress_gap_ms':max((b['epochMs']-a['epochMs'] for a,b in zip(silence_rtp,silence_rtp[1:])),default=None)}
    dwell_ok=(trial['kind']=='control' or bool(dwell and dwell['totalWindows'] and
              dwell['quietWindows']==dwell['totalWindows'] and dwell['coverageMs']>=dwell['requestedDwellMs']-220 and
              trial['dwellMs']>=dwell['requestedDwellMs']))
    if after is None:
        return {**trial,'classification':'unknown-picture','dwell_ok':dwell_ok,'relay':quiet_counts}
    audible=[x for x in listener if x.get('play') and after<=x['epochMs']<=end+110]
    windows=sorted((w for r in audible for w in r['windows'] if after<=w['epochMs']<=end),key=lambda w:w['frame'])
    coverage=bool(windows and windows[0]['epochMs']-after<220 and end-windows[-1]['epochMs']<280 and
                  all(b['frame']==a['frame']+a['length'] for a,b in zip(windows,windows[1:])))
    stretches=window_segments(windows,hz,audible)
    positive=[s for s in stretches if s['confirmed']]
    n_shape=sum(finite(w['hz']) for w in windows)
    quality='wrong-pitch' if positive and dwell_ok else 'incomplete-dwell' if not dwell_ok else 'unknown-listener' if not coverage else (
        'unconfirmed-pitch' if stretches else 'nominal-no-sustained-shift' if n_shape and trial['stable'] is not None else 'silent-or-unstable')
    if positive:
        lo,hi=positive[0]['first'],positive[-1]['last']
    else:
        lo,hi=after,min(end,after+2500)
    # Each station uses timestamp/identity of its own rows, never by row number.
    native=[r for r in audible if lo<=r['epochMs']<=hi+100]
    meter=browser_clock(native,'missing')
    meter.update(listen_worklet_hz=med(w['hz'] for w in windows if lo<=w['epochMs']<=hi),
                 listen_analyser_hz=med(r['analyser']['hz'] for r in native),
                 listen_ref_hz=med(w['ref']['hz'] for w in windows if lo<=w['epochMs']<=hi),
                 sink_modes=sorted({r['sink'] for r in native}))
    site=[s for s in source if lo<=s['epochMs']<=hi and s.get('observedTone')==hz and s['state']=='running']
    observed=[r for r in relay if lo<=r['epochMs']<=hi]
    keeper=Counter((r['feed'],r['target'],r['generation']) for r in observed if r.get('out') and r['out']['ok']).most_common(1)
    identity=keeper[0][0] if keeper else None
    relevant=[r for r in observed if identity and (r['feed'],r['target'],r['generation'])==identity]
    caps=[r for r in capture if lo<=r['epochMs']<=hi and identity and (r['target'],r['generation'])==identity[1:]]
    capture_events=[r for r in capture if t-100<=r['epochMs']<=end and r.get('event') in ('capture-request','track-open','release-unmuted')]
    caps=[r for r in caps if r.get('event')=='pcm']
    captracks=Counter(r['localTrack'] for r in caps)
    if len(captracks)>1: caps=[r for r in caps if r['localTrack']==captracks.most_common(1)[0][0]]
    decoded=[r['decoded'] for r in relevant if r.get('decoded',{}).get('status')=='ok']
    first_src=min((r['epochMs'] for r in source if r.get('observedTone')==hz and finite(r.get('actualHz')) and abs(r['actualHz']-hz)<3),default=None)
    gaps=[]; gap=None
    for w in windows:
        if w['rms']<.01 and not w['empty']:
            if gap is None: gap=[w['epochMs'],w['epochMs']]
            else: gap[1]=w['epochMs']
        elif gap is not None:
            if gap[1]-gap[0]>25: gaps.append([round(x-after,1) for x in gap])
            gap=None
    if gap and gap[1]-gap[0]>25: gaps.append([round(x-after,1) for x in gap])
    pkt_ok=[r for r in relevant if r.get('out') and r['out']['ok']]
    load=[float(m['load'][0].split()[0]) for m in machine if lo<=m['epochMs']<=hi and m.get('load')]
    recovery=None; start=None; prev=None
    for w in windows:
        f=w['hz']; ref=w['ref']['hz']
        if w['epochMs'] <= (positive[-1]['last'] if positive else after) or w['empty'] or not finite(f) or abs(f-hz)>3 or not finite(ref) or abs(ref-997)>2:
            start=prev=None; continue
        if prev is None or w['frame']!=prev['frame']+prev['length']: start=w['epochMs']
        prev=w
        if w['epochMs']-start>=1000:
            recovery=start; break
    all_post=[r for r in listener if t <= r['epochMs'] <= end]
    pictures=[r for r in all_post if 'frameCount' in r]
    video_observed={'frames_presented':pictures[-1]['frameCount']-pictures[0]['frameCount'],
        'motion_changes':pictures[-1]['motionChanges']-pictures[0]['motionChanges']} if len(pictures)>1 else None
    picture_stats=native_delta([{**r,'native':r.get('nativePicture')} for r in all_post])
    return {**trial,'classification':quality,'dwell_ok':dwell_ok,'coverage':coverage,'windows':len(windows),'gaps_ms':gaps,
            'native_full':native_delta(all_post),'video_native_full':picture_stats,'video_observed':video_observed,
            'picture_first_ms':round(after-t,1),'stable_after_command_ms':round(recovery-t,1) if recovery else None,
            'pitch_segments':[dict(s,first_ms=round(s['first']-after,1),last_ms=round(s['last']-after,1)) for s in stretches],
            'stable_after_picture_ms':round(recovery-after,1) if recovery else None,'selected_span_ms':round(hi-lo,1),
            'source':{**browser_clock(site,'actualHz'),'first_source_vs_cmd_ms':round(first_src-t,1) if first_src else None},
            'capture':{**browser_clock(caps,'hz'),'tracks':dict(captracks),'events':[dict(r,relativeMs=round(r['epochMs']-t,1)) for r in capture_events]},
            'listener':meter,'native':native_delta(native),'relay':{'feed':identity,'in':rate_rtp(relevant,'in'),'out':rate_rtp(pkt_ok,'out'),
                  'fingerprint_mismatch':sum(r['in']['fingerprint']!=r['out']['fingerprint'] for r in pkt_ok),
                  'decoded':{'n':len(decoded),'pitch':med(r.get('hz') for r in decoded), 'quiet':sum(r.get('rms',1)<.01 for r in decoded),
                      'tick_samples':med(r.get('toc_samples') for r in decoded)},**quiet_counts},
            'host_load_range':[min(load),max(load)] if load else None}


def main():
    for block in sorted(p for p in ROOT.iterdir() if p.is_dir()):
        observations=load(block/'observations.jsonl'); stations=load(block/'stations.jsonl')
        src=load(block/'source.jsonl'); machine=load(block/'machine.jsonl')
        listener=[r for r in observations if r['station']=='listener']
        native=[r for r in observations if r['station']=='native-alone']
        cap=[r['data'] for r in stations if r['station']=='capture' and r.get('data')]
        relay=[r for r in stations if r['station']=='relay' and r.get('event')=='packet']
        by_trial={r['id']:r for r in observations if r['station']=='dwell'}
        receipt=block/'block.json'
        print(json.dumps({'block':block.name,'kind':'block-summary','receipt':json.loads(receipt.read_text()) if receipt.is_file() else None,
             'drops':[r for r in stations if r.get('event')=='diagnostic-drop'],
             'probe_errors':sum(r.get('event')=='probe-error' for r in stations),
             'native_without_context':native,
             'actual_flags':sorted({(b['role'],tuple(b['audio_flags'])) for m in machine for b in m['browsers']}),
             'device_evidence':sorted({(b['role'],tuple(b['audio_fds'])) for m in machine for b in m['browsers']}),
             'soundNodes':sorted({n for m in machine for n in m['soundNodes']})},separators=(',',':')))
        for trial in observations:
            if trial['station']=='trial':
                row=analyze_trial(trial,by_trial.get(trial['id']),listener,src,cap,relay,machine)
                print(json.dumps(row,separators=(',',':')))


if __name__=='__main__':main()
