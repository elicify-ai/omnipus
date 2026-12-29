"""Independent wire, picture and capture joins. Emit only schema-picked synthetic evidence."""
import argparse
import json
import math
from pathlib import Path
import re
import runpy
import statistics

server_parse=runpy.run_path(str(Path(__file__).with_name('server-measurements.py')))['parse']

ACK = 'browser_input_control_ack'
GROUPS = {'fixed-early', 'fixed-late', 'release-late'}
OUTCOMES = {'arrived', 'wrong-target', 'OPEN', 'refused-visible', 'OPEN-inherited-notice', 'OPEN-late-message', 'lost-without-visible-message'}


def load(path):
    if not path.is_file():
        return []
    with path.open() as stream:
        return [json.loads(line) for line in stream if line.strip()]


def num(x):
    return x if type(x) in (int, float) and math.isfinite(x) else None


def diff(a,b):
    return round(a-b, 3) if num(a) is not None and num(b) is not None else None


def subset(row, keys):
    return {k:num(row.get(k)) for k in keys.split()}


def command(row):
    if not isinstance(row, dict):
        return None
    clean = subset(row, 'epochMs wireSeq inputEpoch controlEpoch')
    if type(row.get('ok')) is bool:
        clean['ok'] = row['ok']
    return clean


def ack(rows, sent):
    if sent is None or any(type(sent.get(k)) is not int for k in ('wireSeq','inputEpoch','controlEpoch')):
        return []
    return sorted((r for r in rows if r.get('kind')==ACK and r.get('direction')=='in' and
                   r['wireSeq']>sent['wireSeq'] and all(r.get(k)==sent[k] for k in ('inputEpoch','controlEpoch'))),
                  key=lambda r:r['wireSeq'])


def ack_value(rows):
    results = [r.get('ok') for r in rows]
    if not results or any(type(ok) is not bool for ok in results):
        return 'OPEN'
    return ('ok' if results[0] else 'failed') if len(set(results))==1 else 'OPEN-conflicting'


def outbound(rows, kind, after=-1, floor=-1):
    return next((r for r in rows if r.get('kind')==kind and r.get('direction')=='out' and r['wireSeq']>after and r['epochMs']>=floor),None)


def classify(wire, size, opened, group):
    acks = ack(wire,size)
    if not size or not opened:
        return None, None, False
    prior = [a for a in acks if a['wireSeq']<opened['wireSeq']]
    from_size = diff(opened['epochMs'],size['epochMs'])
    from_ack = diff(opened['epochMs'],prior[0]['epochMs']) if prior else None
    if group=='fixed-early':
        qualified = type(size.get('inputEpoch')) is int and type(size.get('controlEpoch')) is int and not prior and 225<=from_size<=425
    else:
        qualified = from_ack is not None and from_ack>=200
    return from_size, from_ack, qualified


def observed_capture(row, health, station, variant, server):
    open_ms=row['opened']['epochMs']; shown=row['picture']
    rtp=type(row.get('rtpTimestamp')) is int and row['rtpTimestamp']
    exact=[h for h in health if rtp is not False and h.get('rtpTimestamp')==rtp and
           open_ms<=h['epochMs']<=shown+500 and type(h.get('generation')) is int and
           (variant=='release' or h.get('tabId')==row['expectedTab'])]
    generations={h['generation'] for h in exact}
    gen=next(iter(generations)) if len(generations)==1 else None
    transition=[h for h in health if variant!='release' and h.get('tabId')==row['expectedTab'] and open_ms<=h['epochMs']<=shown]
    if variant=='release':
        # A legacy tab position is not stable tab identity; do not pretend to match it.
        transition=[h for h in health if gen is not None and h.get('generation')==gen and open_ms<=h['epochMs']<=shown]
    health_ms=diff(exact[0]['epochMs'],transition[0]['epochMs']) if exact and transition else None
    result={'healthFirstToExactRtpMs':health_ms,'healthFirstToExactRtpBasis':('legacy-same-generation' if variant=='release' else 'stable-tab') if health_ms is not None else 'OPEN',
            'exactDisplayedGeneration':gen,'selectionGapMs':None,'selectionAttemptsDelta':None,'selectionBasis':'unavailable-exact-release' if variant=='release' else 'OPEN'}
    if variant=='release':
        return result
    selections=[s for s in station if s.get('station')=='capture' and s.get('event')=='selection' and
                num(s.get('wall_ms')) is not None and open_ms<=s['wall_ms']<=shown and
                s.get('target_id') and s.get('target_id')==s.get('captured_target_id') and
                type(s.get('tab_id')) is int and s['tab_id']==s.get('found_tab_id')]
    suffix=f'/b-{row["fixtureOrdinal"]}.html'
    named=[s for s in selections if (s.get('path') or '').endswith(suffix)]
    exact_selected=[s for s in selections if gen is not None and s.get('generation')==gen and not (s.get('path') or '').endswith('.html')]
    if not named and len(exact_selected)==1:
        named=exact_selected
    identity={(s['target_id'],s['tab_id']) for s in named}
    if len(identity)!=1:
        return result
    target_id,chrome_tab=next(iter(identity))
    same=sorted((s for s in selections if (s['target_id'],s['tab_id']) in identity),key=lambda s:s['wall_ms'])
    result.update(capture_details(row, target_id, chrome_tab, station, server))
    ending=[s for s in named if s.get('generation')==gen]
    if len(ending)!=1 or not same or same[0]['wall_ms']>ending[0]['wall_ms']:
        return result
    a,b=same[0],ending[0]
    result.update(selectionGapMs=diff(b['wall_ms'],a['wall_ms']),selectionAttemptsDelta=diff(b.get('attempt'),a.get('attempt')),
                  selectionBasis='exact-rtp-and-same-target+chrome-tab',firstCaptureGeneration=num(a.get('generation')))
    if a is b:
        # An observed single selection is evidence of no earlier matching selection in these records, not proof of no other capture.
        result['selectionBasis']='one-observed-selection-exact-rtp'
    return result


def capture_details(row,target_id,chrome_tab,station,server):
    start,end=row['opened']['epochMs'],row['end']
    usable=[s for s in station if s.get('target_id')==target_id and s.get('tab_id')==chrome_tab and
            num(s.get('wall_ms')) is not None and start<=s['wall_ms']<=end]
    first_media=next((s for s in usable if s.get('event')=='media_requested'),None)
    aborts=[s for s in usable if s.get('event')=='media_rejected' and s.get('shutdown_abort') is True]
    first_key=(first_media.get('generation'),first_media.get('socket_id')) if first_media else None
    failed=next((s for s in aborts if (s.get('generation'),s.get('socket_id'))==first_key and s['wall_ms']>=first_media['wall_ms']),None)
    events=[]
    for s in usable:
        event=s.get('event')
        if event not in ('media_requested','media_obtained','media_rejected','stream_id_requested','stream_id_obtained'):
            continue
        events.append({'event':event,**subset(s,'wall_ms generation socket_id encoder_attempt sequence'),
                       'shutdownAbort':s.get('shutdown_abort') is True,'stale':s.get('stale') is True})
    closes=[s for s in station if s.get('event')=='ingest_socket_close' and num(s.get('wall_ms')) is not None and start<=s['wall_ms']<=end]
    requests=[s for s in server if s['kind']=='recording' and s['target']==target_id and start<=s['wall']<=end]
    kept=[s for s in server if s['kind']=='viewport' and s['target']==target_id and start<=s['wall']<=end]
    same_retry=[s for s in usable if failed and s.get('event')=='media_requested' and s.get('socket_id')==failed.get('socket_id') and
                s.get('generation')==failed.get('generation') and s.get('sequence',0)>failed.get('sequence',0)]
    retry=same_retry[0] if same_retry else None
    same_result=next((s for s in usable if retry and s.get('socket_id')==retry.get('socket_id') and s.get('generation')==retry.get('generation') and
                      s.get('sequence',0)>retry.get('sequence',0) and s.get('event') in ('media_obtained','media_rejected')),None)
    return {'captureTarget':target_id,'chromeTab':chrome_tab,'serverRecordingRequests':requests,'recordingSentCount':sum(s['sent'] is True for s in requests) if requests else None,
            'windowKept':kept,'mediaEvents':events,'abortText':'AbortError: Failed due to shutdown' if aborts else None,
            'firstCaptureShutdownAbort':bool(failed) if first_media else None,'sameSocketRetryCount':len(same_retry) if failed else None,
            'sameSocketRetryDelayMs':diff(retry['wall_ms'],failed['wall_ms']) if retry else None,
            'sameSocketRetryWorked':same_result.get('event')=='media_obtained' and same_result.get('stale') is not True if same_result else None,
            'sameSocketRetryAbortedAgain':same_result.get('shutdown_abort') is True if same_result else None,
            'socketCloses':[subset(s,'wall_ms socket_id code') for s in closes]}


def pairs(value):
    return value if isinstance(value,list) and len(value)==2 and all(num(x) is not None for x in value) and value[0]<=value[1] else None


def project_click(observations,station,block,variant,server=()):
    wire=sorted((r for r in observations if r.get('station')=='click-ws'),key=lambda r:r['wireSeq'])
    health=[r for r in observations if r.get('station')=='click-video-health']
    rows=[r for r in observations if r.get('station') in ('next-click','next-open')]
    first_size=outbound(wire,'browser_viewport', floor=min((r.get('panelOpeningAt',math.inf) for r in rows),default=math.inf))
    previous_open_seq=-1
    for row in rows:
        group=row['group']; ordinal=row['ordinal']
        if group not in GROUPS or ordinal not in range(1,4):
            raise ValueError('bad group or ordinal')
        base={'type':'click','block':block,'variant':variant,'group':group,'ordinal':ordinal,'outcome':'OPEN','timingQualified':False}
        if row.get('station')=='next-open':
            opened=outbound(wire,'open',after=previous_open_seq,floor=row['panelOpeningAt'])
            a,b,q=classify(wire,first_size,opened,group)
            yield base|{'timingQualified':q if ordinal==1 else None,'sizeToOpenMs':a,'ackToOpenMs':b,'open':command(opened),
                        'openAck':ack_value(ack(wire,opened)),'setupOpen':True}
            continue
        size=first_size
        opened=outbound(wire,'open',after=previous_open_seq,floor=row['panelOpeningAt'])
        if command(opened)!=command(row.get('opened')) or opened is None or command(size)!=command(row.get('size')):
            yield base|{'setupOpen':True,'instrumentMismatch':True}
            continue
        previous_open_seq=opened['wireSeq']
        nav=outbound(wire,'navigate',after=previous_open_seq)
        if command(nav)!=command(row.get('nav')):
            nav=None
        a,b,q=classify(wire,size,opened,group)
        size_acks,open_acks,nav_acks=[ack(wire,r) for r in (size,opened,nav)]
        local,outward,target,retry=[pairs(row.get(k)) for k in ('localPair','outgoingPair','targetPair','retryPair')]
        outcome=row['outcome'] if row['outcome'] in OUTCOMES else 'OPEN'
        if outcome=='arrived' and not (local and outward and target):
            outcome='OPEN'
        pace=diff(opened['epochMs'],row.get('previousOpen'))
        picture=diff(row['picture'],opened['epochMs'])
        if picture is None or picture<0:
            outcome='OPEN'
        yield base|{'timingQualified':q if ordinal==1 else None,'sizeToOpenMs':a if ordinal==1 else None,'ackToOpenMs':b if ordinal==1 else None,
            'open':command(opened),'size':command(size) if ordinal==1 else None,'navigate':command(nav),
            'sizeAcks':list(map(command,size_acks)),'openAcks':list(map(command,open_acks)),'navigateAcks':list(map(command,nav_acks)),
            'openAck':ack_value(open_acks),'openAckMs':diff(open_acks[0]['epochMs'],opened['epochMs']) if open_acks else None,
            'openToPictureMs':picture,'navigateToPictureMs':diff(row['picture'],nav['epochMs']) if nav else None,
            'picture':num(row['picture']),'rtpTimestamp':num(row.get('rtpTimestamp')),'localPair':local,'outgoingPair':outward,'targetPair':target,'retryPair':retry,
            'clickFromPictureMs':diff(local[0],row['picture']) if local else None,'notices':num(row.get('notices')),'lateNotices':num(row.get('lateNotices')),'outcome':outcome,
            'addressUiConfirmed':num(row.get('addressShown')),'pageReady':num(row.get('sourceRecorder')),
            'sizeAck':ack_value(size_acks),'navigateAck':ack_value(nav_acks),'navigateAckAt':num(nav_acks[0]['epochMs']) if nav_acks else None,
            'previousOpenGapMs':pace,'aroundTwoSeconds':1750<=pace<=2250 if pace is not None else None}|observed_capture(row,health,station,variant,server)


def project_sound(observations,block):
    for r in observations:
        if r.get('station')!='trial' or r.get('kind') not in ('open','switch'):
            continue
        yield {'type':'sound','block':block,'kind':r['kind'],**subset(r,'id epochMs oldHz newHz firstPictureMs targetPixelsMs sourceSoundMs oldEndMs newCleanMs correctedCleanMs newFirstMatchingMs observationMs'),
               **{k:r.get(k) is True for k in ('notJudged','sourceThroughout','silent','distorted','late')}}


def write_row(args):
    if not re.fullmatch(r'[ELSAR][0-9]{2}',args.block):
        raise ValueError('invalid synthetic row label')
    observations=load(args.run/'observations.jsonl')
    rows=list(project_sound(observations,args.block) if args.variant=='sound' else
              project_click(observations,load(args.run/'stations.jsonl') if args.variant=='fixed' else [],args.block,args.variant,
                            server_parse(args.run/'gateway.log') if args.variant=='fixed' else []))
    with args.evidence.open('a') as out:
        for row in rows:
            text=json.dumps(row,separators=(',',':'),allow_nan=False)
            print(text,file=out)
            if row['type']=='click':
                requests=','.join(f"g{s['generation']}:{s['width']}x{s['height']}@+{s['wall']-row['open']['epochMs']}:{'sent' if s['sent'] else 'failed'}" for s in row.get('serverRecordingRequests',[])) or 'OPEN'
                kept=','.join(str(s['kept']).lower() for s in row.get('windowKept',[])) or 'OPEN'
                print(f"RESULT {row['block']}/{row['ordinal']} group={row['group']} qualified={row['timingQualified']} "
                      f"picture_ms={row.get('openToPictureMs')} ack_ms={row.get('openAckMs')} click={row['outcome']} "
                      f"gap_ms={row.get('selectionGapMs')} pace_ms={row.get('previousOpenGapMs')} "
                      f"window_kept={kept} chrome_tab={row.get('chromeTab')} recapture={requests} abort={row.get('abortText') or ('none' if row.get('mediaEvents') else 'OPEN')}")
            else:
                print(f"RESULT {row['block']}/{row['id']} sound={row['kind']} original_ms={row['newCleanMs']} corrected_ms={row['correctedCleanMs']} "
                      f"source_ms={row['sourceSoundMs']} picture_ms={row['targetPixelsMs']} late_original={row['late']} coverage_open={row['notJudged']}")
    if args.variant=='sound':
        return 0 if len(rows)==10 else 2
    first=[r for r in rows if r['ordinal']==1]
    if len(first)!=1:
        print('ROW qualified=0 repeats=0 state=OPEN')
        return 2
    repeats=[r for r in rows if r['ordinal'] in (2,3) and not r.get('setupOpen')]
    print(f"ROW qualified={int(first[0]['timingQualified'])} repeats={len(repeats)} state={first[0]['outcome']}")
    return 0


def summarize(args):
    rows=load(args.evidence)
    open_items=[]; failures=[]
    for group,target,rep_target in [('fixed-early',20,0),('fixed-late',20,5),('release-late',10,3)]:
        group_rows=[r for r in rows if r.get('group')==group]
        parents=[r for r in group_rows if r['ordinal']==1 and r['timingQualified']]
        ids={r['block'] for r in parents}
        reps=[r for r in group_rows if r['ordinal']>1 and r['block'] in ids]
        pairs_by_block={block:{r['ordinal'] for r in reps if r['block']==block and not r.get('setupOpen')} for block in ids}
        repeated=sum(v=={2,3} for v in pairs_by_block.values())
        timings=[r['openToPictureMs'] for r in parents if num(r.get('openToPictureMs')) is not None and r['openToPictureMs']>=0]
        median=statistics.median(timings) if timings else None
        if len(parents)!=target or len(ids)!=target or len(timings)!=target or repeated!=rep_target:
            open_items.append(f'{group}: incomplete qualified/repeat/picture coverage')
        for r in [*parents,*reps]:
            ident=f"{r['block']}/{r['ordinal']}"
            if r.get('outcome','OPEN').startswith('OPEN') or r.get('openAck','OPEN').startswith('OPEN') or r.get('navigateToPictureMs') is None:
                open_items.append(f'{ident}: click, ACK, or navigate timing not proved')
            if group!='release-late' and (r.get('selectionGapMs') is None or r.get('openAckMs') is None):
                open_items.append(f'{ident}: exact capture selection/ACK timing not proved')
            if group!='release-late' and (not r.get('mediaEvents') or r.get('recordingSentCount') is None or 'windowKept' not in r):
                open_items.append(f'{ident}: server recording or capture instrumentation missing')
        if group!='release-late':
            for r in group_rows:
                outcome=r.get('outcome','OPEN')
                if (outcome!='arrived' and not outcome.startswith('OPEN')) or r.get('openAck')=='failed':
                    failures.append(f'{r["block"]}/{r["ordinal"]}: click {outcome}, executed open ACK {r.get("openAck")}')
        threshold={'fixed-early':1200,'fixed-late':700}.get(group)
        if threshold is not None and median is not None and len(timings)==target and median>threshold:
            failures.append(f'{group}: median open-to-picture {median:g} ms exceeds {threshold} ms')
        print(f'COHORT {group} qualified={len(parents)}/{target} repeats={repeated}/{rep_target} picture_median_ms={median} capture_open={sum(r.get("selectionGapMs") is None for r in [*parents,*reps])}')
    sound=[r for r in rows if r.get('type')=='sound']
    kinds={k:sum(r['kind']==k for r in sound) for k in ('open','switch')}
    if kinds!={'open':5,'switch':5} or len({r['id'] for r in sound})!=10 or any(r['notJudged'] or r['firstPictureMs'] is None or r['sourceSoundMs'] is None or r['newCleanMs'] is None or r['correctedCleanMs'] is None for r in sound):
        open_items.append(f'sound: count {kinds}, missing observation or onset')
    if any(r['silent'] or r['distorted'] for r in sound):
        failures.append('sound: verified silence or distortion')
    for s in failures: print('BLOCK',s)
    for s in open_items: print('OPEN',s)
    print(f'SUMMARY blocks={len(failures)} open={len(open_items)}')
    return 1 if failures else 2 if open_items else 0


def main():
    parser=argparse.ArgumentParser()
    modes=parser.add_subparsers(dest='mode',required=True)
    row=modes.add_parser('row')
    row.add_argument('run',type=Path); row.add_argument('block'); row.add_argument('variant',choices=['fixed','release','sound']); row.add_argument('evidence',type=Path)
    total=modes.add_parser('summary'); total.add_argument('evidence',type=Path)
    args=parser.parse_args()
    return write_row(args) if args.mode=='row' else summarize(args)


if __name__=='__main__':
    raise SystemExit(main())
