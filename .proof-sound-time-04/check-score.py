"""Exercise the scorer on constructed browser verdicts and real archived STALL text."""
from contextlib import redirect_stdout
from io import StringIO
from pathlib import Path
import re
import runpy
import sys

score = runpy.run_path(str(Path(__file__).with_name('score.py')))
TEST, FIELDS, COUNTS, FLAGS = (score[k] for k in ('TEST', 'FIELDS', 'COUNTS', 'FLAGS'))


def trace(case, mode, lead=None, tail=None, unknown=0):
    row = dict.fromkeys(FIELDS + COUNTS, 0)
    row.update(OldControl=4, NewAfterPicture=8, OldPicture='true', NewPicture='true', BlankPicture='false', NewBeforeMarker='false')
    if case == 'new_tab':
        row.update(BlankPicture='true', NewOnBlank=2, NewOnPainted=3, NewOnUnknown=unknown, NewFromMs=220)
    if tail is not None or mode == 'old':
        row['OldUntilMs'] = 101 if tail is None else tail
    if lead is not None or mode == 'early':
        value = 105 if lead is None else lead
        row['NewFromMs' if case == 'switch' else 'NewLeadOverOldPictureMs'] = value
        if case == 'new_tab':
            row['NewOnOld'] = 2
    return '    live.go:1: T9 audio / picture trace: {' + ' '.join(f'{k}:{row[k]}' for k in FIELDS + COUNTS + FLAGS) + '}'


def plant_rows(ident, mode, ms):
    picture = 10_000 if mode == 'old' else ms * 1_000 + 1_000
    count = (ms + (10 if mode == 'old' else 0) + 19) // 20
    return [f'SOUND_PROOF packet id={ident} us={i*20_000} seq={(65534 + i) % 65536} rtp={(2**32-960 + i*960) % 2**32} bytes=201'
            for i in range(count)] + [f'SOUND_PROOF picture id={ident} mode={mode} ms={ms} us={picture}']


def group(mode, ms=0, lead=None, tail=None, unknown=0):
    out = [f'=== RUN   {TEST}']
    state = 'PASS' if mode == 'clean' else 'FAIL'
    for i, case in enumerate(('switch', 'new_tab'), 1):
        out.extend((f'=== RUN   {TEST}/{case}', f'=== NAME  {TEST}'))
        if mode != 'clean':
            out.extend(plant_rows(i, mode, ms))
        out.extend((f'=== NAME  {TEST}/{case}', trace(case, mode, lead, tail, unknown)))
        if mode == 'old':
            old = 101 if tail is None else tail
            out.append(f'    live.go:1: T9: old tab tone lasted {old:.6f} ms after the tab picture changed, limit 70 ms')
        elif mode == 'early':
            v = 105 if lead is None else lead
            msg = 'T9: new tab tone started {:.6f} ms before its picture' if case == 'switch' else 'S9c: new tab tone started {:.6f} ms before the old picture left'
            out.append('    live.go:1: ' + msg.format(v) + ', fails at 80 ms')
    out.extend(f'{indent}--- {state}: {TEST}{suffix} (1.25s)' for indent, suffix in (('', ''), ('    ', '/switch'), ('    ', '/new_tab')))
    return '\n'.join(out) + '\n'


checks = 0


def check(label, raw, expected, mode='clean', ms=0, status=0, repeats=1, key=None):
    global checks
    with redirect_stdout(StringIO()) as capture:
        got = score['assess'](raw, mode, ms, status, repeats)
    msg = capture.getvalue()
    assert got == expected and (not key or key in msg), (label, got, expected, msg)
    print(f'VERIFIED {label}: score={got}' + (f' ({key})' if key else ''))
    checks += 1


check('clean at allowable edges', group('clean', lead=79, tail=70), 0)
check('clean is not quiet-only', group('clean').replace('OldControl:4', 'OldControl:0'), 1, key='old-tone control')
check('open gap is not zero', group('clean', lead=0), 1, key='without a usable departure frame')
pre = group('clean').replace('NewBeforeMarker:false', 'NewBeforeMarker:true', 1)
check('pre-action tone cannot carry a measured lead', pre, 1, key='pre-action tone cannot have a measured lead')
for field in ('NewFirstWindowStartMs', 'NewFromMs', 'NewLeadOverOldPictureMs'):
    pre = pre.replace(f'{field}:0 ', f'{field}:-1 ', 1)
check('pre-action tone on clean trial is a hard red', pre, 1, key='not a measured lead violation')
check('unavailable lead without pre-action flag is malformed', pre.replace('NewBeforeMarker:true', 'NewBeforeMarker:false', 1),
      1, key='negative or non-finite timing/count')
check('open unknown window is not clean', group('clean', unknown=1), 1, key='unknown picture')
check('clean red lead is not a stall', group('clean', lead=80), 1, key='timing does not isolate clean')
check('clean red tail is not a stall', group('clean', tail=71), 1, key='timing does not isolate clean')
for mode, ms in [('old', 100), ('old', 150), ('early', 150), ('early', 200)]:
    raw = group(mode, ms) * 3
    args = (mode, ms, 1, 3)
    check(f'{mode}-{ms}: three parents and six independently scored leaves', raw, 0, *args, key='qualified=6/6')
    check(f'{mode}-{ms}: does not accept a missing repeat', group(mode, ms) * 2, 1, *args)
    check(f'{mode}-{ms}: does not accept an unrelated error', raw.replace('live.go:1: T9 audio', 'live.go:1: Error: test unrelated\n    live.go:1: T9 audio', 1), 1, *args)
    check(f'{mode}-{ms}: does not accept a lost packet', re.sub(r'^SOUND_PROOF packet.*\n', '', raw, count=1, flags=re.M), 1, *args)
    check(f'{mode}-{ms}: rejects wrong timestamp', raw.replace('rtp=0 bytes=', 'rtp=5 bytes=', 1), 1, *args, key='non-consecutive RTP')
    check(f'{mode}-{ms}: rejects wrong role assertion', raw.replace('fails at 80 ms' if mode == 'early' else 'limit 70 ms', 'wrong assertion', 1), 1, *args, key='missing exact')
    check(f'{mode}-{ms}: rejects a setup skip', raw.replace(f'--- FAIL: {TEST}/switch', f'--- SKIP: {TEST}/switch', 1), 1, *args)
for lead, expected in [(79, 1), (80, 0), (81, 0)]:
    check(f'early scoring fencepost {lead}', group('early', 150, lead=lead) * 3, expected, 'early', 150, 1, 3)
for dose, receiver in [(150, 94.977324), (200, 124.002268)]:
    raw = group('early', dose, lead=receiver) * 3
    args = ('early', dose, 1, 3)
    check(f'{dose} ms relay dose qualifies at a distinct {receiver} ms browser lead', raw, 0, *args,
          key=f'dose_ms={dose} relay')
    other = 200 if dose == 150 else 150
    check(f'{dose} ms browser red cannot establish a {other} ms relay dose', raw, 1, 'early', other, 1, 3,
          key='transition ID mismatch')
    # Keep the header right but drop the first packet of one train: browser red is not enough.
    check(f'{dose} ms rejects a short train even with browser red', re.sub(r'^SOUND_PROOF packet.*\n', '', raw, count=1, flags=re.M), 1,
          *args, key='missing packet/picture evidence')
    # Likewise, a correct train cannot stand in for the browser verdict.
    check(f'{dose} ms valid train cannot stand in for a browser red', group('early', dose, lead=79) * 3, 1,
          *args, key='timing does not isolate early')
for tail, expected in [(69, 1), (70, 1), (71, 0)]:
    check(f'old scoring fencepost {tail}', group('old', 100, tail=tail) * 3, expected, 'old', 100, 1, 3)

if len(sys.argv) > 1:
    raw = Path(sys.argv[1]).read_text()
    boundary = re.compile(r'^=== RUN\s+' + TEST + r'\s*\n', re.M)
    past = [f'=== RUN   {TEST}\n' + part for part in boundary.split(raw)[1:]
            if score['STALL_MESSAGE'] in part and re.search(r'/new_tab \(33\.(85|89)s\)', part)]
    assert len(past) == 2, len(past)
    for i, block in enumerate(past, 1):
        # These archived runs predate the added timing field. Only fill the
        # schema slot in the successful switch; do not reconstruct any PCM.
        block = block.replace('NewFromMs:', 'NewBeforeMarker:false NewLeadOverOldPictureMs:0 NewFromMs:')
        check(f'archived known stall {i}', block, 2, status=1, key='ingest-4 closed with no ingest-5-or-later offer')
        check(f'archived stall {i} plus next offer is a hard red', block.replace(score['STALL_MESSAGE'], score['STALL_MESSAGE'] + '\n    session.go:498: [ingest-5] offer received (5850 bytes SDP)'), 1, status=1)
        check(f'archived stall {i} plus unrelated failure is a hard red', block.replace(score['STALL_MESSAGE'], score['STALL_MESSAGE'] + '\n    diagnostic.go:1: Error: unrelated'), 1, status=1)
        check(f'archived stall {i} with wrong reason is a hard red', block.replace(score['STALL_MESSAGE'], 'wrong reason'), 1, status=1)
print(f'SCORER_CASES={checks}')
