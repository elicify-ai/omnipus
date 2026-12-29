"""Project synthetic test measurements; never copy raw logs, auth files, or gateway messages."""
from pathlib import Path
import json
import re
import sys

run, block, variant, dest = Path(sys.argv[1]), sys.argv[2], sys.argv[3], Path(sys.argv[4])
log = run/'playwright.log'
if log.is_file():
    for line in log.open():
        if re.fullmatch(r'E2E_PROVIDER_RECEIPT completed=\d+ errors=\d+ real_model_calls=\d+\s*',line):
            print(line.strip())
observations = run/'observations.jsonl'
if not observations.is_file():
    raise SystemExit(2)


def select(data, keys):
    return {k:data[k] for k in keys if k in data} if isinstance(data,dict) else None


controls = ('wireSeq','epochMs','inputEpoch','controlEpoch','ok')
point = ('station','epochMs','kind','trigger','state','blockedBy','notice','trusted','insideFrame','generation','rtpTimestamp','picture','pictureWidth','pictureHeight','cssWidth','cssHeight')
result = ('station','epochMs','id','group','stage','outcome','pictureMs','actionAt','firstCall','firstEnd','clickMs','clickFromPicture','readinessMs','initialBlockedBy','firstGate','retryAt','coverage','openReturnedAt')
proof_fields = ('elapsed','alreadyAnswered','inBand','qualifies','sizeAnswered','openAnswered','navAnswered')
with observations.open() as stream, dest.open('a') as out:
    for line in stream:
        row = json.loads(line)
        station = row.get('station')
        if station in ('click-result','click-proof-open'):
            record = select(row,result)
            p = row['proof']
            record['proof'] = select(p,proof_fields)
            for k in ('size','opened','nav'):
                record['proof'][k] = select(p.get(k),controls)
            for k in ('sizeAcks','openAcks','navAcks'):
                record['proof'][k] = [select(a,controls) for a in p[k]]
            steps = row.get('timingSteps')
            if steps:
                stage_fields = ('openSent','tabActive','navigateSent','sourceRecorder')
                record['timingSteps'] = select(steps,stage_fields)
                record['timingSteps']['captureHealth'] = [select(v,point) for v in steps['captureHealth']]
                record['timingSteps']['bPicture'] = select(steps['bPicture'],point)
            record.update({k:bool(row.get(k)) for k in ('targetReceipt','wrongTargetReceipt','retryReceipt','sourceAudibleBeforeRetry','sourceAudibleAfterRetry')})
            record.update(visibleNoticeCount=len(row.get('notices',[])),lateNoticeCount=len(row.get('lateNotice',[])))
            for k in ('sent','retrySent'):
                record[k] = [select(a,('kind','tabId','inputEpoch','controlEpoch','seq','epochMs')) for a in row.get(k,[])]
        elif station in ('click-video-health','click-audio-picture','click-panel'):
            record = select(row,point)
        elif station == 'click-ws':
            record = select(row, ('station','direction','kind','type','tabId',*controls))
        else:
            continue
        record.update(block=block,version=variant)
        encoded=json.dumps(record,separators=(',',':'))
        print(encoded,file=out)
        if station in ('click-result','click-proof-open'):
            print(encoded)
backend = run/'stations.jsonl'
if backend.is_file():
    with backend.open() as stream, dest.open('a') as out:
        for line in stream:
            r=json.loads(line)
            if r.get('event') in ('input_decision','diagnostic_drop'):
                v=select(r,('station','event','kind','received_wall_ms','decided_wall_ms','tab_id','active_tab_id','sequence',
                    'input_epoch','control_epoch','result','decision_reason','last_stage','rows'))
                v.update(block=block,version=variant)
                print(json.dumps(v,separators=(',',':')),file=out)
