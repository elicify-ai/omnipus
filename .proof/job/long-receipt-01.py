from collections import Counter
from pathlib import Path
import json
from math import ceil
from statistics import median
import sys


def records(folder, name):
    with (folder / (name + '.jsonl')).open() as stream:
        return [json.loads(line) for line in stream]


def timing(points, start, end):
    points = sorted(p for p in points if start <= p < end)
    gaps = [b - a for a, b in zip([start, *points], [*points, end])]
    return {'packets': len(points), 'per_minute': [sum(start + i * 60_000 <= t < start + (i + 1) * 60_000 for t in points)
            for i in range(ceil((end - start) / 60_000))], 'max_gap_with_edges_ms': round(max(gaps), 3),
            'first_ms': round(points[0] - start, 3) if points else None,
            'last_ms': round(points[-1] - start, 3) if points else None}


def rtp_jumps(rows, side, start, end):
    clock = side + '_us'
    selected = sorted((r for r in rows if start <= r[clock] / 1000 < end), key=lambda r: r[clock])
    jumps = []
    changed_ssrc = backwards = large = 0
    for a, b in zip(selected, selected[1:]):
        if a[side]['ssrc'] != b[side]['ssrc']:
            changed_ssrc += 1
            continue
        delta = (b[side]['timestamp']-a[side]['timestamp']) & 0xffffffff
        if delta >= 2**31:
            backwards += 1
            continue
        large += delta > 2**25
        jumps.append(delta * 1000 / b['clockRate'])
    return {'packets': len(selected), 'same_ssrc_max_forward_ms': round(max(jumps), 3) if jumps else None,
            'jumps_above_2_to_25_ticks': large, 'ssrc_changes': changed_ssrc, 'backwards': backwards}


def plateaus(rows, key):
    if len(rows) < 2:
        return None
    if not all(key in row for row in rows):
        return None
    if any(b[key] < a[key] for a, b in zip(rows, rows[1:])):
        return None
    anchors = [rows[0]['epochMs']]
    anchors += [r['epochMs'] for a, r in zip(rows, rows[1:]) if a[key] != r[key]]
    anchors.append(rows[-1]['epochMs'])
    return {'delta': rows[-1][key] - rows[0][key], 'max_unchanged_between_polls_ms': round(max(b - a for a, b in zip(anchors, anchors[1:])), 1)}


def playback(rows, native_key):
    rr = [r[native_key] for r in rows if r.get(native_key)]
    if len(rr) < 2:
        return None
    if len({(r['peer'], r['reportId'], r['ssrc']) for r in rr}) != 1:
        return {'report_changed': True}
    a, b = rr[0], rr[-1]

    def delta(k):
        x, y = a.get(k), b.get(k)
        return y-x if x is not None and y is not None and y >= x else None

    n = delta('jitterBufferEmittedCount')
    target, minimum, actual = map(delta, ('jitterBufferTargetDelay', 'jitterBufferMinimumDelay', 'jitterBufferDelay'))
    playout = lambda value: round(1000 * value / n, 2) if n and value is not None else None
    return {'observed_ms': delta('timestamp'), 'emitted': n, 'target_ms': playout(target), 'min_ms': playout(minimum),
            'actual_ms': playout(actual), 'target_minus_min_ms': playout(target - minimum) if target is not None and minimum is not None else None,
            **{k: delta(k) for k in ('packetsReceived', 'packetsLost', 'framesDecoded', 'framesDropped', 'freezeCount',
                                     'concealedSamples', 'insertedSamplesForDeceleration', 'removedSamplesForAcceleration')}}


def main(root):
    for folder in sorted(p for p in root.iterdir() if p.is_dir()):
        obs = records(folder, 'observations')
        [dwell] = [r for r in obs if r['station'] == 'dwell']
        [trial] = [r for r in obs if r['station'] == 'trial']
        assert dwell['requestedDwellMs'] == 780_000 and trial['id'] == dwell['id']
        start = dwell['quietOn']; planned_end = start + 780_000; returned = trial['epochMs']
        end = min(planned_end, returned)
        assert start < end
        source = records(folder, 'source')
        independent_quiet = [r for r in source if start <= r['epochMs'] < end and r['observedTone'] == 0]
        stations = records(folder, 'stations')
        relay = [r for r in stations if r.get('station') == 'relay' and r.get('event') == 'packet']
        tx = [r for r in relay if r.get('out', {}) and r['out']['ok']]
        listener = [r for r in obs if r['station'] == 'listener']
        windows = sorted((w for r in listener for w in r.get('windows', []) if start <= w['epochMs'] < end), key=lambda w: w['frame'])
        source_quiet = lambda r: r['state'] == 'running' and r['gain'] == 0 and r['rms'] is not None and r['rms'] < .01
        print(json.dumps({'block': folder.name, 'quiet': {
            'observed_dwell_ms': trial['dwellMs'], 'measured_to_command_ms': round(end-start, 3),
            'return_after_requested_window_ms': round(returned-planned_end, 3),
            'source_rows_by_state': Counter(r['state'] for r in independent_quiet), 'source_quiet_rows': sum(map(source_quiet, independent_quiet)),
            'listener_windows': len(windows), 'listener_quiet_windows': sum(w['rms'] < .01 for w in windows),
            'listener_empty_windows': sum(bool(w['empty']) for w in windows),
            'listener_discontinuities': sum(b['frame'] != a['frame'] + a['length'] for a, b in zip(windows, windows[1:])),
            'audio_rx': timing([r['in_us']/1000 for r in relay], start, end),
            'audio_tx': timing([r['out_us']/1000 for r in tx], start, end),
            'rx_by_feed': Counter(str(r['feed']) for r in relay if start <= r['in_us']/1000 < end),
            'tx_by_feed': Counter(str(r['feed']) for r in tx if start <= r['out_us']/1000 < end)},
            'return_boundary_rtp_rx': rtp_jumps(relay, 'in', returned-1000, returned+3000),
            'return_boundary_rtp_tx': rtp_jumps(tx, 'out', returned-1000, returned+3000),
            'packet_log_drops': sum(r['count'] for r in stations if r.get('event') == 'diagnostic-drop'),
            'observation_ms': trial['observationMs'], 'picture_first_ms': trial['shown']-returned if trial['shown'] is not None else None}))
        for name, a, b in [('quiet', start, end), ('return-full', returned, trial['end']),
                           ('return-0-3s', returned, returned + 3000), ('return-3-10s', returned + 3000, returned + 10_000),
                           ('return-10-30s', returned + 10_000, trial['end'])]:
            segment = [r for r in listener if a <= r['epochMs'] < b]
            tones = [w['hz'] for r in listener if a - 150 <= r['epochMs'] < b + 150 for w in r.get('windows', [])
                     if a <= w['epochMs'] < b and w.get('hz') is not None and w['rms'] >= .01]
            print(json.dumps({'block': folder.name, 'window': name, 'listener_sample_rows': len(segment),
                'pitch_hz_median': round(median(tones), 2) if tones else None, 'voiced_windows': len(tones),
                'frames': plateaus(segment, 'frameCount'), 'motion': plateaus(segment, 'motionChanges'),
                'audio': playback(segment, 'native'), 'picture': playback(segment, 'nativePicture')}))


def self_test():
    t = timing([2000, 1000, 50, 60_000, 61_000, 121_000], 1000, 121_000)
    assert t['packets'] == 4 and t['per_minute'] == [3, 1] and t['max_gap_with_edges_ms'] == 60_000
    assert timing([], 0, 120_000)['max_gap_with_edges_ms'] == 120_000
    assert timing([780_000], 10.1, 780_010)['per_minute'] == [0] * 12 + [1]
    def packet(t, seq, ssrc):
        return {'clockRate': 48_000, 'out_us': t*1000, 'out': {'ssrc': ssrc, 'timestamp': seq}}
    assert rtp_jumps([packet(2, 2**32-960, 1), packet(3, 0, 1), packet(4, 600, 2),
                      packet(5, 2**25+601, 2)], 'out', 2, 6) == {
        'packets': 4, 'same_ssrc_max_forward_ms': 699050.688, 'jumps_above_2_to_25_ticks': 1,
        'ssrc_changes': 1, 'backwards': 0}
    assert plateaus([{'epochMs': 0, 'f': 10}, {'epochMs': 200, 'f': 11}, {'epochMs': 1200, 'f': 11}], 'f') == {
        'delta': 1, 'max_unchanged_between_polls_ms': 1000}
    a = dict(peer=1, reportId='a', ssrc=2, timestamp=0, jitterBufferTargetDelay=10,
             jitterBufferMinimumDelay=1, jitterBufferDelay=11, jitterBufferEmittedCount=100)
    b = dict(a, timestamp=1500, jitterBufferTargetDelay=10.4, jitterBufferMinimumDelay=1.2,
             jitterBufferDelay=11.6, jitterBufferEmittedCount=110)
    assert playback([{'n': a}, {'n': b}], 'n')['target_minus_min_ms'] == 20
    assert playback([{'n': a}, {'n': dict(b, ssrc=3)}], 'n')['report_changed']
    print('controls: interval edges, empty packets, frame stall, delay denominator, SSRC reset')


if __name__ == '__main__':
    if sys.argv[1] == '--self-test':
        self_test()
    else:
        main(Path(sys.argv[1]))
