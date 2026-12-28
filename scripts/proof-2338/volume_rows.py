#!/usr/bin/env python3
"""Case V: fresh Docker volume startup, persistence, and before-fix control."""

import argparse
import json
from pathlib import Path
import re
import subprocess
import sys
import time
import uuid

sys.path.insert(0, str(Path(__file__).resolve().parent))
import build_failure
import container_cases as cases
import run as driver

DATA = "/home/omnipus/.omnipus"
MARKER = DATA + "/proof-2338-volume-marker"
FIX = b"RUN install -d -o omnipus -g omnipus -m 0700 /home/omnipus/.omnipus\n"
BOOT_ERROR = f"creating log directory: mkdir {DATA}/logs: permission denied"
ROWS = ("named-volume", "no-volume", "volume-before")
WAIT_S = 60


def without_volume_fix(raw):
    lines = raw.splitlines(keepends=True)
    if lines.count(FIX) != 1:
        return None
    return b"".join(line for line in lines if line != FIX)


def overall(rows):
    if "FAIL" in rows.values():
        return "FAIL"
    return "PASS" if rows == dict.fromkeys(ROWS, "PASS") else "not-judged"


def object_from(text):
    try:
        result = json.loads(text)
    except ValueError:
        return None
    return result if isinstance(result, dict) else None


def active_enforce(health):
    state = health.get("sandbox") if health else None
    return (isinstance(state, dict) and state.get("mode") == "enforce"
            and state.get("applied") is True and state.get("landlock_enforced") is True
            and re.fullmatch(r"landlock-v[1-9][0-9]*", str(state.get("backend", ""))) is not None)


class VolumeProof:
    def __init__(self, label):
        self.label = label

    def create_volume(self, suffix):
        name = f"{self.label}-{suffix}"
        made = driver.docker(["volume", "create", name], timeout=15)
        return name if made.returncode == 0 and made.stdout.strip() == name else None

    def start(self, image, suffix, volume=None):
        # No user, environment, startup command or security-profile override.
        args = ["run", "-d", "--name", f"{self.label}-{suffix}"]
        if volume is not None:
            args += ["--mount", f"type=volume,source={volume},target={DATA}"]
        launched = driver.docker([*args, image], timeout=25)
        cid = launched.stdout.strip()
        return cid if launched.returncode == 0 and re.fullmatch(r"[0-9a-f]{64}", cid) else None

    def state(self, cid):
        inspected = driver.docker(["inspect", "--format", "{{json .State}}", cid], timeout=10)
        return object_from(inspected.stdout) if inspected.returncode == 0 else None

    def health(self, cid):
        # Probe inside the container: no host port, user token or bind mount.
        response = driver.docker(["exec", cid, "curl", "-sS", "--max-time", "3", "-w", "\n%{http_code}",
                                  "http://127.0.0.1:5000/health"], timeout=7)
        body, _, code = response.stdout.rpartition("\n")
        return response.returncode == 0 and code == "200", object_from(body)

    def healthy(self, cid):
        if cid is None:
            return False
        deadline = time.monotonic() + WAIT_S
        while time.monotonic() < deadline:
            state = self.state(cid)
            if not state or state.get("Status") in {"exited", "dead"}:
                return False
            if state.get("Status") == "running":
                ok, payload = self.health(cid)
                if ok and active_enforce(payload):
                    return True
            time.sleep(0.5)
        return False

    def boot_refused(self, cid):
        if cid is None:
            return False
        deadline = time.monotonic() + WAIT_S
        while time.monotonic() < deadline:
            state = self.state(cid)
            if not state or state.get("Status") == "dead" or state.get("Error"):
                return False
            if state.get("Status") == "exited":
                code = state.get("ExitCode")
                if type(code) is not int or code <= 0 or state.get("OOMKilled") is not False:
                    return False
                logs = driver.docker(["logs", cid], timeout=10)
                return logs.returncode == 0 and BOOT_ERROR in logs.stdout + "\n" + logs.stderr
            if state.get("Status") == "running" and self.health(cid)[0]:
                return False
            time.sleep(0.5)
        return False

    def folder_owned(self, cid):
        meta = driver.docker(["exec", cid, "stat", "-c", "%u %a", DATA], timeout=10)
        return meta.returncode == 0 and meta.stdout == "1000 700\n"

    def read_marker(self, cid):
        read = driver.docker(["exec", cid, "cat", MARKER], timeout=10)
        return read.returncode == 0 and read.stdout == self.label

    def named_volume(self, image):
        name = self.create_volume("fixed")
        if name is None:
            return "FAIL"
        first = self.start(image, "named", name)
        if not self.healthy(first) or not self.folder_owned(first):
            return "FAIL"
        write = driver.docker(["exec", first, "sh", "-c", 'test "$(id -u)" = 1000 && printf %s "$1" > "$2"',
                               "write", self.label, MARKER], timeout=10)
        if write.returncode or not self.read_marker(first):
            return "FAIL"
        restarted = driver.docker(["restart", "-t", "10", first], timeout=30)
        if restarted.returncode or not self.healthy(first) or not self.read_marker(first):
            return "FAIL"
        # No volume flag on rm: remove only this proven container on the runner.
        removed = driver.docker(["rm", "-f", first], timeout=30)
        if removed.returncode:
            return "FAIL"
        second = self.start(image, "recreated", name)
        return ("PASS" if second != first and self.healthy(second) and self.folder_owned(second)
                and self.read_marker(second) else "FAIL")

    def no_volume(self, image):
        return "PASS" if self.healthy(self.start(image, "anonymous")) else "FAIL"

    def volume_before(self, image):
        name = self.create_volume("before")
        if name is None:
            return "FAIL"
        named = self.boot_refused(self.start(image, "before-named", name))
        anonymous = self.boot_refused(self.start(image, "before-anonymous"))
        return "PASS" if named and anonymous else "FAIL"


def build(repo, dockerfile, tag, scratch, budget):
    result = driver.docker(["build", "--progress=plain", "-f", str(dockerfile), "-t", tag, str(repo)], timeout=budget)
    logs = result.stdout + "\n" + result.stderr
    (scratch / f"{tag}.log").write_text(logs, encoding="utf-8")
    if result.returncode:
        driver.out(build_failure.diagnostic(logs))
        return None
    image = driver.docker(["image", "inspect", "--format", "{{.Id}}", tag], timeout=15)
    identity = image.stdout.strip()
    return identity if image.returncode == 0 and re.fullmatch(r"sha256:[0-9a-f]{64}", identity) else None


def checked(function, *args):
    """An unavailable observation cannot pass or print process details."""
    try:
        return function(*args)
    except (OSError, ValueError, subprocess.SubprocessError):
        return None


def run_rows(repo, scratch):
    pin = cases.read_product_commit()
    head = subprocess.run(["git", "-C", str(repo), "rev-parse", "HEAD"], capture_output=True, text=True, timeout=10)
    if head.returncode or head.stdout.strip() != pin:
        return {}
    dockerfile = repo / "docker/Dockerfile.heavy"
    before = without_volume_fix(dockerfile.read_bytes())
    if before is None:
        return {}
    scratch.mkdir(mode=0o700)
    control = scratch / "Dockerfile.heavy.before"
    control.write_bytes(before)
    lane = VolumeProof(f"proof-2338-v-{uuid.uuid4().hex}")
    fixed = checked(build, repo, dockerfile, lane.label + "-fixed", scratch, 17 * 60)
    rows = {}
    if fixed:
        rows["named-volume"] = checked(lane.named_volume, fixed)
        rows["no-volume"] = checked(lane.no_volume, fixed)
        previous = checked(build, repo, control, lane.label + "-before", scratch, 5 * 60)
        if previous and previous != fixed:
            rows["volume-before"] = checked(lane.volume_before, previous)
    return rows


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--repo", required=True, type=Path)
    parser.add_argument("--scratch", required=True, type=Path)
    args = parser.parse_args()
    rows = checked(run_rows, args.repo.resolve(), args.scratch.resolve()) or {}
    for name in ROWS:
        driver.out(f"CASE V {name} {rows.get(name) or 'not-judged'}")
    verdict = overall(rows)
    driver.out(f"CASE V {verdict}")
    return {"PASS": 0, "FAIL": 1, "not-judged": 3}[verdict]


if __name__ == "__main__":
    raise SystemExit(main())
