"""Append one characterization case in a source copy, and generate independent sine fixtures."""
from pathlib import Path
import math
import shutil
import struct
import sys
import wave


RATE = 48_000
HZ = (330, 660, 1320)


def tone(path, hz):
    # One exact second has an integer number of cycles: no loop-edge click.
    raw = struct.pack(f'<{RATE}h', *(round(0.20*32767*math.sin(2*math.pi*hz*i/RATE)) for i in range(RATE)))
    with path.open('xb') as out, wave.open(out, 'wb') as f:
        f.setnchannels(1)
        f.setsampwidth(2)
        f.setframerate(RATE)
        f.writeframes(raw*8)


def prepare(kit, tree, assets):
    spec = tree / 'tests/e2e/browser-live-video.spec.ts'
    original = spec.read_bytes()
    entry = b'Tab output retention: real close, pause and retained-playing control'
    for anchor in (b'async function runLiveProbeSetup(', b'async function resolveWorkspaceId(', b'async function activeTab(',
                   b'async function assertLiveWebrtcSinkIsVideo(', b'import { test } from "./fixtures/console-errors";'):
        if original.count(anchor) != 1:
            raise ValueError(f'not an exact Mac spec anchor: {anchor!r}')
    if entry in original:
        raise ValueError('scratch spec already carries Tab output retention')
    extra = (kit / 'tab-case.ts').read_bytes()
    if extra.count(entry) != 1:
        raise ValueError('extra diagnostic case must have exactly one title')
    assets.mkdir()
    for source in ('source.html','tabs-source.js'):
        shutil.copyfile(kit / source, assets / source)
    for hz in HZ:
        tone(assets / f'tone-{hz}.wav', hz)
    fixture = spec.parent / 'fixtures'
    for source,dest in ((kit/'receiver.mjs',fixture/'tab-limit-receiver.mjs'),
                        (kit.parent/'.proof-limit/telemetry.cjs',fixture/'tab-limit-native.cjs')):
        with dest.open('xb') as f:
            f.write(source.read_bytes())
    with spec.open('ab') as out:
        out.write(b'\n'+extra)
    if not spec.read_bytes().startswith(original):
        raise ValueError('the original Playwright spec prefix changed')
    print('TABS_TEST_STAGED exact original assertions retained; one appended characterization test; 330/660/1320 Hz PCM sources')


if __name__ == '__main__':
    prepare(*map(Path,sys.argv[1:]))
