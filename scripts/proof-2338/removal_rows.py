"""One measured REST removal and a five-removal container census."""

import http.client
import json
from pathlib import Path, PurePosixPath
import subprocess
import time
import urllib.error
import urllib.request

import port_io
from removal_fixture import ENDED, Process, STATES


SERVER = "proof-removal"
ROUTE = "/api/v1/mcp-servers"
FIXTURE = "removal_fixture.py"
BUDGET_S = 25
LATE_LOOK_S = 60


def select_variant(image, mode, label):
    if image == "release" and mode in ("enforce", "all"):
        return {"today": "release", "changed": "change"}.get(label)
    return None


def judge(variant, ms, server_running, helper_running):
    """The server must have ended and exactly the one known helper is left. No
    helper is better than known. The time bound is for the change only."""
    if server_running or helper_running > 1 or (variant == "change" and ms >= 1000):
        return "fail"
    return "pass" if helper_running else "better-than-known"


def tally(variant, verdict):
    if verdict in ("pass", "better-than-known"):
        return 1, 0, 0
    # Today without evidence is not judged; the combined step makes that red.
    if verdict == "open" and variant == "release":
        return 0, 0, 1
    return 0, 1, 0


def same_group_pair(entries):
    if len(entries) != 2:
        return False
    server, helper = entries
    return (server is not None and helper is not None and server.pid != helper.pid
            and server.state not in ENDED and helper.state not in ENDED
            and helper.parent == server.pid and helper.group == server.group)


def running_after(before, after):
    return sum(current is not None and current.state not in ENDED
               and (current.pid, current.start) == (initial.pid, initial.start)
               for initial, current in zip(before, after, strict=True))


def left_after(before, after):
    """(server, helpers) still running; an extra process counts as a helper."""
    extra = sum(entry is not None and entry.state not in ENDED for entry in after[2:])
    return (running_after(before[:1], after[:1]),
            running_after(before[1:], after[1:2]) + extra)


def install_fixture(data_dir):
    with (data_dir / FIXTURE).open("xb") as stream:
        stream.write(Path(__file__).with_name(FIXTURE).read_bytes())


def read_process(value):
    if value is None:
        return None
    if (not isinstance(value, list) or len(value) != 5 or type(value[3]) is not str
            or value[3] not in STATES or type(value[0]) is not int or value[0] <= 1
            or any(type(value[i]) is not int or value[i] < 0 for i in (1, 2, 4))):
        raise ValueError("invalid process observation")
    return Process(*value)


def snapshot(docker, container, script, mode):
    result = docker(["exec", container, port_io.PYTHON, "-IB", script, mode], timeout=4)
    if result.returncode != 0:
        raise ValueError("process probe returned nonzero")
    value = json.loads(result.stdout)
    if mode == "count":
        if type(value) is not int or value < 0:
            raise ValueError("invalid process count")
        return value
    if not isinstance(value, list) or len(value) < 2:
        raise ValueError("invalid process pair")
    return tuple(map(read_process, value))


def request(port, token, method, path, body, timeout):
    req = urllib.request.Request(f"http://127.0.0.1:{port}{path}", method=method,
        headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"},
        data=json.dumps(body).encode() if body is not None else None)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as response:
            return response.status, json.loads(response.read())
    except urllib.error.HTTPError as error:
        error.close()
        return error.code, None


def run(docker, container, data_dir, home, port, token, variant, out):
    deadline = time.monotonic() + BUDGET_S
    script = str(PurePosixPath(home) / FIXTURE)

    def left():
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError("removal budget exhausted")
        return remaining

    def bounded_docker(args, timeout):
        return docker(args, timeout=min(timeout, left()))

    def inspect(mode):
        return snapshot(bounded_docker, container, script, mode)

    def open_evidence(reason):
        out(f"removal-evidence variant={variant} result=OPEN reason={reason}")
        return "open"

    def count(reason):
        try:
            return inspect("count")
        except (OSError, ValueError, subprocess.SubprocessError):
            open_evidence(reason)
            return None

    phase = "fixture-install"
    try:
        install_fixture(data_dir)
        before = count("count-before")
        for attempt in range(5):
            measured = attempt == 0
            phase = "not-connected"
            status, body = request(port, token, "POST", ROUTE, {
                "name": SERVER, "transport": "stdio", "command": port_io.PYTHON,
                "args": ["-IB", script, "record" if measured else "serve"],
            }, min(4, left()))
            if (status != 201 or not isinstance(body, dict) or body.get("id") != SERVER
                    or body.get("status") != "connected" or body.get("tool_count") != 1):
                return open_evidence(phase)
            if measured:
                phase = "pair-before"
                pair = inspect("before")
                if not same_group_pair(pair):
                    return open_evidence(phase)
            phase = "remove-unconfirmed"
            timeout = min(5, left())
            started = time.monotonic_ns() if measured else None
            status, body = request(port, token, "DELETE", ROUTE + "/" + SERVER, None, timeout)
            if measured:
                ms = (time.monotonic_ns() - started) // 1_000_000
            if status != 200 or body != {"status": "removed", "id": SERVER}:
                return open_evidence(phase)
            if measured:
                phase = "pair-after"
                removed_at = time.monotonic()
                server_running, helper_running = left_after(pair, inspect("after"))
    except (OSError, ValueError, http.client.HTTPException, subprocess.SubprocessError):
        return open_evidence(phase)
    # Publish only once all five removals are confirmed. The census remains observational.
    verdict = judge(variant, ms, server_running, helper_running)
    out(f"case=remove-time variant={variant} ms={ms} server_running={server_running} "
        f"helper_running={helper_running} verdict={verdict}")
    after = count("count-after")
    if before is not None and after is not None:
        out(f"case=ended-left variant={variant} before={before} after={after}")
    time.sleep(max(0, removed_at + LATE_LOOK_S - time.monotonic()))
    try:
        late = snapshot(docker, container, script, "after60")
    except (OSError, ValueError, subprocess.SubprocessError):
        return open_evidence("helper-after-60s")
    still = "yes" if running_after(pair[1:], late[1:2]) else "no"
    out(f"case=remove-time-60s variant={variant} still_running_60s={still}")
    return verdict
