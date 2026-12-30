"""Append one test to the exact Playwright input; copy only new named fixtures."""
from pathlib import Path
import hashlib
import shutil
import sys

TITLE = b'First trusted click after a real tab and decoded picture'
ANCHORS = (b'async function runLiveProbeSetup(', b'async function resolveWorkspaceId(',
           b'async function openAnotherTab(', b'async function assertLiveWebrtcSinkIsVideo(',
           b'async function driveAgentToProbe(', b'import { test } from "./fixtures/console-errors";')


def prepare(kit, tree, assets):
    spec = tree / 'tests/e2e/browser-live-video.spec.ts'
    original = spec.read_bytes()
    extra = (kit / 'tab-case.ts').read_bytes()
    if TITLE in original or extra.count(TITLE) != 1 or any(original.count(a) != 1 for a in ANCHORS):
        raise ValueError('not the expected exact Playwright source or duplicate characterization')
    assets.mkdir()
    for name in ('source.html', 'first-click-source.js'):
        shutil.copyfile(kit / name, assets / name)
    fixtures = spec.parent / 'fixtures'
    for name in ('viewer.mjs', 'evidence.mjs'):
        with (fixtures / ('first-click-' + name)).open('xb') as out:
            out.write((kit / name).read_bytes())
    with spec.open('ab') as out:
        out.write(b'\n' + extra)
    if spec.read_bytes() != original + b'\n' + extra:
        raise ValueError('original assertions or append bytes changed')
    print('CLICK_TEST_STAGED preserved_prefix_sha256=' + hashlib.sha256(original).hexdigest())


if __name__ == '__main__':
    prepare(*map(Path, sys.argv[1:]))
