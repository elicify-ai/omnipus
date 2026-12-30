#!/usr/bin/python3 -I
"""Private GitHub fixture: relay the existing Chrome pipe, adding read-only tab census.
No listening socket, no raw protocol logs, no writes to the app or extension.
"""
import json
import os
import signal
import sys
import threading
import time

CHROME = '/usr/bin/google-chrome'
ENCODER = 'chrome-extension://nibcmjlmohchocjndnbajhmlhkeldobo/encoder.html'
BASE = 2_000_000_000
QUERY = '''(async()=>{
 if(location.href!==%s || !globalThis.chrome?.tabs?.query) return null;
 const tabs=(await chrome.tabs.query({})).filter(t=>{
   const url=t.url ?? t.pendingUrl ?? '';
   return !/^(chrome-extension|devtools|chrome-devtools):/.test(url);
 });
 return [Date.now(),tabs.length,tabs.filter(t=>t.audible===true).length];
})()''' % json.dumps(ENCODER)


LOG_FD = 2


def note(message):
    os.write(LOG_FD, (message + '\n').encode())


def write_all(fd, payload):
    view = memoryview(payload)
    while view:
        view = view[os.write(fd, view):]


def relay(src, dst, inspect, write_lock=None):
    """Keep every original frame byte-for-byte, unless it is our own reply."""
    pending = bytearray()
    while chunk := os.read(src, 65536):
        pending.extend(chunk)
        frames = pending.split(b'\0')
        pending = frames.pop()
        for frame in frames:
            if inspect(frame):
                continue
            if write_lock is None:
                write_all(dst, frame + b'\0')
            else:
                with write_lock:
                    write_all(dst, frame + b'\0')
    if pending:
        raise ValueError('incomplete CDP pipe frame')


def as_frame(raw):
    try:
        frame = json.loads(raw)
        return frame if isinstance(frame, dict) else {}
    except (ValueError, UnicodeError):
        return {}


class Census:
    def __init__(self):
        self.session = None
        self.current = None
        self.sequence = BASE

    def to_browser(self, raw):
        if b'Page.navigate' in raw and ENCODER.encode() in raw:
            msg = as_frame(raw)
            if msg.get('method') == 'Page.navigate' and msg.get('params', {}).get('url') == ENCODER:
                self.session = msg.get('sessionId')
        return False

    def from_browser(self, raw):
        msg = as_frame(raw)
        method = msg.get('method')
        params = msg.get('params', {})
        if method == 'Target.attachedToTarget' and params.get('targetInfo', {}).get('url') == ENCODER:
            self.session = params.get('sessionId')
        elif method == 'Page.frameNavigated' and params.get('frame', {}).get('url') == ENCODER:
            self.session = msg.get('sessionId')
        elif method == 'Target.detachedFromTarget' and params.get('sessionId') == self.session:
            self.session = None
        ident = msg.get('id')
        if type(ident) is not int or not BASE <= ident < self.sequence:
            return False
        result = msg.get('result', {}).get('result', {}).get('value')
        if (isinstance(result, list) and len(result) == 3 and all(type(n) is int for n in result)
                and abs(result[0] - time.time_ns() // 1_000_000) < 10_000 and 0 <= result[2] <= result[1]):
            note('LIMIT_TABS %d %d %d' % tuple(result))
        elif ident == self.current:
            note('LIMIT_CENSUS_UNAVAILABLE')
        if ident == self.current:
            self.current = None
        return True

    def request(self):
        if not self.session:
            return None
        ident = self.sequence
        self.sequence += 1
        self.current = ident
        return (json.dumps({'id': ident, 'method': 'Runtime.evaluate', 'sessionId': self.session,
                            'params': {'expression': QUERY, 'awaitPromise': True, 'returnByValue': True}},
                           separators=(',', ':')).encode() + b'\0')


def main(argv):
    if '--remote-debugging-pipe' not in argv:
        os.execv(CHROME, [CHROME, *argv])
    if any(arg.startswith('--remote-debugging-port') for arg in argv):
        return 78
    global LOG_FD
    LOG_FD = os.open(os.path.abspath(sys.argv[0]) + '.stderr', os.O_APPEND | os.O_CREAT | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
    inbound, send = os.pipe()
    receive, outbound = os.pipe()
    dup, close = os.POSIX_SPAWN_DUP2, os.POSIX_SPAWN_CLOSE
    actions = [(dup, LOG_FD, 2), (dup, inbound, 3), (dup, outbound, 4),
               *((close, fd) for fd in (LOG_FD, inbound, send, receive, outbound))]
    child = os.posix_spawn(CHROME, [CHROME, '--enable-logging=stderr', *argv], os.environ, file_actions=actions)
    os.close(inbound)
    os.close(outbound)
    note(f'LIMIT_CHROME_PIPE_READY {time.time_ns() // 1_000_000}')
    census = Census()
    stopped = threading.Event()
    outbound_lock = threading.Lock()

    def bridge(src, dst, inspect, lock=None):
        try:
            relay(src, dst, inspect, lock)
        except (OSError, ValueError):
            note('LIMIT_PIPE_CLOSED')
        finally:
            stopped.set()

    def stop(_signal, _frame):
        stopped.set()

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    threading.Thread(target=bridge, args=(3, send, census.to_browser, outbound_lock), daemon=True).start()
    threading.Thread(target=bridge, args=(receive, 4, census.from_browser), daemon=True).start()
    ticks = 0
    try:
        while not stopped.wait(0.5):
            ticks += 1
            if census.current is not None and ticks % 8:
                continue
            if not outbound_lock.acquire(blocking=False):
                continue
            try:
                if data := census.request():
                    write_all(send, data)
            finally:
                outbound_lock.release()
    except BrokenPipeError:
        stopped.set()
    finally:
        # Never leave Chrome alive when its original gateway pipe dies.
        try:
            os.kill(child, signal.SIGTERM)
        except ProcessLookupError:
            pass
        for _ in range(25):
            pid, status = os.waitpid(child, os.WNOHANG)
            if pid:
                return 0 if os.WIFEXITED(status) and os.WEXITSTATUS(status) == 0 else 1
            time.sleep(0.1)
        os.kill(child, signal.SIGKILL)
        os.waitpid(child, 0)
        return 1


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
