"""Disposable stdio server with one helper, and a container-local process probe."""

from collections import namedtuple
import errno
import json
from pathlib import Path
import subprocess
import sys
import time


Process = namedtuple("Process", "pid parent group state start")
STATES = frozenset("RSDZTWtXxKWPIN")
ENDED = frozenset("ZXx")
PROC = Path("/proc")
RECEIPT = Path(__file__).with_suffix(".pids")


def parse_stat(text):
    # The comm field can contain both spaces and right parentheses.
    split = text.rfind(")")
    prefix, sep, _name = text[:split].partition(" (")
    fields = text[split + 1:].split()
    try:
        pid, parent, group, start = map(int, (prefix, fields[1], fields[2], fields[19]))
        if (split < 0 or not sep or text[split + 1:split + 2] != " "
                or fields[0] not in STATES or pid < 1 or min(parent, group, start) < 0):
            raise ValueError
    except (ValueError, IndexError):
        raise ValueError("invalid process stat") from None
    return Process(pid, parent, group, fields[0], start)


def read_stat(pid):
    try:
        entry = parse_stat((PROC / str(pid) / "stat").read_text(errors="replace"))
    except OSError as error:
        if error.errno in (errno.ENOENT, errno.ESRCH):
            return None
        raise
    if entry.pid != pid:
        raise ValueError("process identity mismatch")
    return entry


def zombie_count(entries):
    return sum(entry.parent == 1 and entry.state == "Z" for entry in entries if entry is not None)


def observe(mode):
    if mode == "count":
        if (PROC / "1" / "comm").read_text().strip() != "omnipus":
            raise ValueError("unexpected process 1")
        return zombie_count(read_stat(int(path.name)) for path in PROC.iterdir() if path.name.isdigit())
    pids = json.loads(RECEIPT.read_text())
    if (not isinstance(pids, list) or len(pids) != 2 or pids[0] == pids[1]
            or any(type(pid) is not int or pid <= 1 for pid in pids)):
        raise ValueError("invalid fixture receipt")
    pair = [read_stat(pid) for pid in pids]
    if mode == "after60":  # four more removals have left their own helpers
        return pair
    return pair + [entry for entry in map(read_stat, others(pids)) if entry is not None]


def others(pids):
    """Any further process of this fixture, found by its command line."""
    found = []
    for path in PROC.iterdir():
        if not path.name.isdigit() or int(path.name) in pids:
            continue
        try:
            args = (path / "cmdline").read_bytes().split(b"\0")
        except OSError as error:
            if error.errno in (errno.ENOENT, errno.ESRCH):
                continue
            raise
        if __file__.encode() in args and args[-2:-1][0] in (b"helper", b"record", b"serve"):
            found.append(int(path.name))
    return found


def serve(record):
    import os

    # No inherited protocol pipes and no new session or process group.
    helper = subprocess.Popen([sys.executable, "-IB", __file__, "helper"],
                              stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL)
    if record:
        with RECEIPT.open("x") as receipt:
            json.dump([os.getpid(), helper.pid], receipt)
    for line in sys.stdin:
        request = json.loads(line)
        if "id" not in request:
            continue
        method = request.get("method")
        output = {"jsonrpc": "2.0", "id": request["id"]}
        if method == "initialize":
            output["result"] = {
                "protocolVersion": request.get("params", {}).get("protocolVersion", "2025-03-26"),
                "capabilities": {"tools": {}},
                "serverInfo": {"name": "removal-fixture", "version": "1.0"},
            }
        elif method == "tools/list":
            output["result"] = {"tools": [{"name": "ready", "description": "Fixture readiness.",
                                           "inputSchema": {"type": "object"}}]}
        elif method == "ping":
            output["result"] = {}
        else:
            output["error"] = {"code": -32601, "message": "Method not found"}
        print(json.dumps(output), flush=True)


def main():
    mode, = sys.argv[1:]
    if mode == "helper":
        while True:
            time.sleep(3600)
    elif mode in ("record", "serve"):
        serve(mode == "record")
    elif mode in ("count", "before", "after", "after60"):
        print(json.dumps(observe(mode)))
    else:
        raise ValueError("unknown fixture mode")


if __name__ == "__main__":
    main()
