#!/usr/bin/env python3
"""Synthetic wire test only: neither Chrome, Go, npm, nor a remote runner is started."""
import importlib.util
import json
import os
from pathlib import Path
import selectors
import sys
import time

KIT = Path(__file__).resolve().parent


def load_probe():
    spec = importlib.util.spec_from_file_location('probe', KIT / 'chrome-probe.py')
    probe = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(probe)
    return probe


def fake():
    assert '--enable-logging=stderr' in sys.argv and '--disable-audio-output' in sys.argv
    assert not any(a.startswith('--remote-debugging-port') for a in sys.argv)
    data = b''
    while chunk := os.read(3, 65536):
        data += chunk
        *messages, data = data.split(b'\0')
        for raw in messages:
            request = json.loads(raw)
            if request['method'] == 'Page.navigate':
                os.write(2, b'[10:20:1230/050915.123456:ERROR:media/audio/audio_manager_base.cc:418] Number of opened output audio streams 16 exceed the max allowed number 16\n')
                # Preserve bytes (including spaces) of this ordinary Chrome reply.
                os.write(4, b'{"id":9, "result": {"frameId":"fixture"}}\0')
            elif request['method'] == 'Runtime.evaluate':
                assert request['sessionId'] == 'encoder-fixture'
                assert 'chrome.tabs.query' in request['params']['expression'] and request['params']['awaitPromise']
                result = [time.time_ns() // 1_000_000, 11, 3]
                reply = {'id':request['id'], 'sessionId':request['sessionId'], 'result':{'result':{'value':result}}}
                os.write(4, json.dumps(reply).encode()+b'\0')
                os.write(4, b'{"method":"Fixture.marker", "params":{}}\0')


def test_bridge(directory):
    original_fds = (*os.pipe(), *os.pipe())
    # Use distinct source fds even when the parent had fds 3/4 free, just as
    # the real allocator arranges on the already-spawned wrapper side.
    read, send, receive, write = map(os.dup, original_fds)
    child_code = f'''import runpy,sys
m=runpy.run_path({str(KIT / 'chrome-probe.py')!r})
main=m['main']
main.__globals__['CHROME']={str(directory / 'fake-chrome')!r}
sys.argv=[{str(directory / 'private-browser')!r}]
sys.exit(main(['--remote-debugging-pipe','--disable-audio-output']))'''
    fake_script = directory / 'fake-chrome'
    fake_script.write_text(f'#!{sys.executable} -I\nimport runpy\nm=runpy.run_path({str(Path(__file__).resolve())!r})\nm["fake"]()\n')
    fake_script.chmod(0o700)
    for number in original_fds:
        os.close(number)
    actions = [(os.POSIX_SPAWN_DUP2, read, 3), (os.POSIX_SPAWN_DUP2, write, 4),
               *((os.POSIX_SPAWN_CLOSE, fd) for fd in (read,send,receive,write))]
    runner = os.posix_spawn(sys.executable, [sys.executable, '-I', '-c', child_code], os.environ, file_actions=actions)
    os.close(read)
    os.close(write)
    try:
        req = {'id':9,'method':'Page.navigate','sessionId':'encoder-fixture','params':{'url':load_probe().ENCODER}}
        data = json.dumps(req).encode() + b'\0'
        os.write(send,data[:7]); os.write(send,data[7:])
        expected = b'{"id":9, "result": {"frameId":"fixture"}}\0{"method":"Fixture.marker", "params":{}}\0'
        received = b''
        with selectors.DefaultSelector() as selector:
            selector.register(receive, selectors.EVENT_READ)
            deadline = time.monotonic() + 6
            while len(received) < len(expected) and (remaining := deadline-time.monotonic()) > 0:
                if selector.select(remaining):
                    chunk = os.read(receive, 65536)
                    if not chunk:
                        break
                    received += chunk
        assert received == expected, 'wire reply lost, altered or private census reply leaked to app'
    finally:
        os.close(send)
        os.close(receive)
        os.waitpid(runner, 0)
    output = (directory / 'private-browser.stderr').read_text()
    assert 'LIMIT_CHROME_PIPE_READY ' in output
    assert any(line.startswith('LIMIT_TABS ') and line.endswith(' 11 3') for line in output.splitlines())
    assert 'output audio streams 16 exceed the max allowed number 16' in output
    print('DRY_PIPE synthetic Chrome: original bytes preserved; injected census reply removed; 11 tabs/3 audible; native stderr retained')


if __name__ == '__main__':
    test_bridge(Path(sys.argv[1]))
