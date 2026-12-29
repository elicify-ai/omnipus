from json import dumps, loads
from math import isfinite
from pathlib import Path
from sys import argv


BLOCKS = ('01-R', '02-L')
WINDOWS = ('quiet', 'return-full', 'return-0-3s', 'return-3-10s', 'return-10-30s')


def rows(path):
    with path.open() as stream:
        return [loads(line) for line in stream]


def value(v):
    assert v is None or isinstance(v, bool) or (type(v) in (int,float) and isfinite(v)), 'non-numeric public field'
    return v


def fields(row, keys):
    return {k: value(row[k]) for k in keys.split() if k in row}


def packet_timing(row):
    bins = row['per_minute']
    assert len(bins) == 13 and all(type(b) is int and b >= 0 for b in bins)
    assert sum(bins) == row['packets']
    return {**fields(row, 'packets max_gap_with_edges_ms first_ms last_ms'), 'per_minute': bins}


def stable_pitch(obs, trial):
    if trial['shown'] is None:
        return None
    t0 = trial['shown']
    t1 = trial['end']
    windows = sorted((w for row in obs if row['station'] == 'listener' and row['play'] for w in row['windows']
                      if t0 <= w['epochMs'] <= t1), key=lambda w: w['frame'])
    peak = prev = None
    for w in windows:
        hz = w['hz']; ref = w['ref']['hz']
        if w['empty'] or w['rms'] < .01 or hz is None or abs(hz - trial['hz']) > 3 or ref is None or abs(ref-997) > 2:
            peak = prev = None
            continue
        if prev is None or w['frame'] != prev['frame']+prev['length']:
            peak = w['epochMs']
        prev = w
        if w['epochMs']-peak >= 1000:
            return round(peak-trial['epochMs'], 2)
    return None


def metadata(directory, summary):
    q = summary['quiet']
    obs = rows(directory/'observations.jsonl')
    [trial] = [r for r in obs if r['station'] == 'trial']
    [dwell] = [r for r in obs if r['station'] == 'dwell']
    [progress] = [r for r in obs if r['station'] == 'progress']
    assert progress['completed'] == progress['returns'] == 1 and trial['kind'] == 'return'
    assert trial['requestedDwellMs'] == 780_000 and trial['observationMs'] >= 30_000
    assert trial['epochMs'] >= dwell['quietOn'] + dwell['requestedDwellMs'], 'return before dwell deadline'
    assert q['source_quiet_rows'] > 0 and summary['packet_log_drops'] == 0
    assert q['listener_windows'] > 0
    machine = rows(directory/'machine'/'machine.jsonl')
    load1 = [float(r['load'][0].split()[0]) for r in machine if r.get('load')]
    audio_flag = lambda b, key: key in b['audio_flags']
    browsers = [b for m in machine for b in m['browsers']]
    roles = {role:[b for b in browsers if b['role']==role] for role in ('managed','listener')}
    native = 'packets same_ssrc_max_forward_ms jumps_above_2_to_25_ticks ssrc_changes backwards'
    return {
        'block': summary['block'], **fields(summary, 'observation_ms picture_first_ms packet_log_drops'),
        'stable_pitch_after_command_ms': value(stable_pitch(obs, trial)),
        'nominal_hz': value(trial['hz']),
        'listener_sample_rates_hz': sorted({value(r['sampleRate']) for r in obs if r['station'] == 'listener'}),
        'quiet': {**fields(q, 'observed_dwell_ms measured_to_command_ms return_after_requested_window_ms source_quiet_rows listener_windows listener_quiet_windows listener_empty_windows listener_discontinuities'),
            'source_running_rows': value(q['source_rows_by_state'].get('running',0)),
            'audio_rx': packet_timing(q['audio_rx']), 'audio_tx': packet_timing(q['audio_tx'])},
        'return_boundary_rtp_rx': fields(summary['return_boundary_rtp_rx'], native),
        'return_boundary_rtp_tx': fields(summary['return_boundary_rtp_tx'], native),
        'machine': {'load_1_min_min': value(min(load1)) if load1 else None, 'load_1_min_max': value(max(load1)) if load1 else None,
            'exposed_sound_nodes': any(bool(m['soundNodes']) for m in machine),
            'managed_observed': bool(roles['managed']),
            'managed_disable_audio_output': any(audio_flag(b,'--disable-audio-output') for b in roles['managed']),
            'listener_observed': bool(roles['listener']),
            'listener_mute_audio': any(audio_flag(b,'--mute-audio') for b in roles['listener'])},
    }


def interval(row):
    assert row['window'] in WINDOWS
    allowed = 'observed_ms emitted target_ms min_ms actual_ms target_minus_min_ms packetsReceived packetsLost framesDecoded framesDropped freezeCount concealedSamples insertedSamplesForDeceleration removedSamplesForAcceleration report_changed'
    out = {'block': row['block'], 'window': row['window'], **fields(row,'listener_sample_rows pitch_hz_median voiced_windows')}
    for key in ('audio','picture','frames','motion'):
        data = row[key]
        keys = allowed if key in ('audio','picture') else 'delta max_unchanged_between_polls_ms'
        out[key] = fields(data, keys) if data is not None else None
    return out


def main(root, unsanitized_counts, receipts):
    input_rows = rows(unsanitized_counts)
    assert all(r.get('block') in BLOCKS for r in input_rows) and len(input_rows) == 12
    result, short = [], []
    for block in BLOCKS:
        selected = [r for r in input_rows if r['block']==block]
        [summary] = [r for r in selected if 'quiet' in r]
        periods = [r for r in selected if 'window' in r]
        assert [r['window'] for r in periods] == list(WINDOWS)
        public = metadata(root/block, summary)
        result.append(public)
        result.extend(map(interval, periods))
        [recovered] = [r for r in result if r['block']==block and r.get('window')=='return-full']
        q = public['quiet']
        audio_held = (recovered['audio'] or {}).get('target_minus_min_ms')
        picture_held = (recovered['picture'] or {}).get('target_minus_min_ms')
        short.append(f"LONG_RESULT {block} dwell_ms={q['measured_to_command_ms']} audio_rx={q['audio_rx']['packets']} "
                     f"audio_tx={q['audio_tx']['packets']} pitch_hz={recovered['pitch_hz_median']} "
                     f"stable_ms={public['stable_pitch_after_command_ms']} audio_held_ms={audio_held} picture_held_ms={picture_held}")
    with (receipts/'long-results.jsonl').open('x') as out:
        for row in result:
            print(dumps(row,allow_nan=False,separators=(',',':')),file=out)
    for line in short:
        print(line,flush=True)


def self_test():
    assert fields({'packets':10, 'path':'https://example.invalid/ignore-me'}, 'packets') == {'packets':10}
    try:
        fields({'packets':'https://example.invalid/reject-me'}, 'packets')
    except AssertionError:
        pass
    else:
        raise AssertionError('string leaked through numeric filter')
    try:
        packet_timing({'packets':12, 'per_minute':[1]*13})
    except AssertionError:
        pass
    else:
        raise AssertionError('accepted inconsistent packet counts')
    print('receipt controls: discard arbitrary keys, reject strings in numeric fields and inconsistent packet counts')


if __name__ == '__main__':
    if argv[1:] == ['--self-test']:
        self_test()
    else:
        main(*map(Path,argv[1:]))
