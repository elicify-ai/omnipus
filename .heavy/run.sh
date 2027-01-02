#!/usr/bin/env bash
set -euo pipefail

# Isolated Python keeps repository files off the import path and executes argv
# directly. HEAVY_CHECKOUT and HEAVY_RESULT_DIR override the Actions paths.
exec python3 -I - <<'PY'
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import time


def location(override, default, suffix=""):
    if value := os.environ.get(override):
        return Path(value).resolve()
    if value := os.environ.get(default):
        return (Path(value) / suffix).resolve()
    raise ValueError(f"set {override} or {default}")


def read_job(checkout):
    heavy = checkout / ".heavy"
    manifest = heavy / "job.json"
    if heavy.is_symlink() or manifest.is_symlink():
        raise ValueError(".heavy and job.json must not be symlinks")
    with manifest.open(encoding="utf-8") as source:
        job = json.load(source)
    if not isinstance(job, dict) or type(job.get("v")) is not int or job["v"] != 1:
        raise ValueError("expected a version 1 job manifest")
    for key in ("job", "team", "root", "cwd"):
        if not isinstance(job.get(key), str) or "\0" in job[key]:
            raise ValueError(f"invalid job field: {key}")
    if not re.fullmatch(r"[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}", job["job"]):
        raise ValueError("invalid job ID")
    if not job["team"] or "/" in job["team"]:
        raise ValueError("invalid team")
    if ref := os.environ.get("GITHUB_REF_NAME"):
        if ref != f"heavy/{job['team']}/{job['job']}":
            raise ValueError("job manifest does not match the branch")
    argv = job.get("argv")
    if (not isinstance(argv, list) or not argv or not argv[0]
            or any(not isinstance(arg, str) or "\0" in arg for arg in argv)):
        raise ValueError("argv must be a nonempty array of argument strings with a command")
    timeout = job.get("timeout_s")
    if type(timeout) not in (int, float) or not 0 < timeout <= 6 * 60 * 60:
        raise ValueError("timeout_s must be positive and no more than six hours")
    return job


def place_checkout(checkout, root):
    # Keep GITHUB_WORKSPACE intact for subsequent Actions steps. Omit only the
    # injected workflow directory, then put the original workflows back.
    def ignore(directory, _names):
        return {"workflows"} if Path(directory) == checkout / ".github" else set()

    shutil.copytree(checkout, root, symlinks=True, ignore=ignore)
    saved = root / ".heavy" / "workflows"
    if saved.exists() or saved.is_symlink():
        (root / ".github").mkdir(exist_ok=True)
        saved.rename(root / ".github" / "workflows")


def snapshot(root):
    files = {}

    def walk(directory):
        with os.scandir(root / directory) as entries:
            for entry in entries:
                relative = directory / entry.name
                if entry.name in {".git", "node_modules", ".heavy"} or relative.parts[-2:] == (".github", "workflows"):
                    continue
                mode = entry.stat(follow_symlinks=False).st_mode
                if stat.S_ISDIR(mode):
                    walk(relative)
                elif stat.S_ISLNK(mode):
                    files[relative.as_posix()] = (mode, os.readlink(entry.path))
                elif stat.S_ISREG(mode):
                    with open(entry.path, "rb") as source:
                        files[relative.as_posix()] = (mode, hashlib.file_digest(source, "sha256").digest())

    walk(Path())
    return files


def job_keys(job):
    # A key the job asked for must be there: a live test that finds no key
    # skips itself and would look green. MiniMax is used only when asked for.
    asked = job.get("secrets", [])
    missing = [name for name in asked if not os.environ.get(name)]
    if missing:
        raise ValueError("GitHub holds no value for " + ", ".join(missing))
    names = ["OPENROUTER_API_KEY"] + (["MINIMAX_API_KEY"] if "MINIMAX_API_KEY" in asked else [])
    return [value.encode() for name in names if (value := os.environ.get(name))]


def redact(data, keys):
    for key in keys:
        data = data.replace(key, b"***")
    return data


def run_command(job, cwd, log):
    env = dict(os.environ, GOMAXPROCS="4", GOFLAGS="-p=4", GOMEMLIMIT="6GiB", HEAVY_SLOT="github", PWD=str(cwd))
    # GitHub sets CI, and browser tests then skip unless asked for.
    env["OMNIPUS_BROWSER_E2E"] = "1"
    for name in ("OPENROUTER_API_KEY", "MINIMAX_API_KEY"):
        if not env.get(name):
            env.pop(name, None)
    for name in ("GITHUB_ENV", "GITHUB_OUTPUT", "GITHUB_PATH", "GITHUB_STATE", "GITHUB_STEP_SUMMARY"):
        env.pop(name, None)
    started = time.monotonic()
    with log.open("xb") as output:
        try:
            child = subprocess.Popen(job["argv"], cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                                     stdout=output, stderr=subprocess.STDOUT, start_new_session=True)
        except OSError as error:
            output.write(f"heavy: {error}\n".encode("utf-8", errors="backslashreplace"))
            code = 127 if isinstance(error, FileNotFoundError) else 126
        else:
            try:
                code = child.wait(timeout=job["timeout_s"])
                if code < 0:
                    code = 128 - code
            except subprocess.TimeoutExpired:
                # Stop the whole group, even if it ignores SIGTERM, and report
                # the deadline rather than a signal-derived exit status.
                try:
                    os.killpg(child.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                child.wait()
                code = 124
            if job_keys(job):
                # Nothing may keep writing to the log once it has been redacted.
                try:
                    os.killpg(child.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
    return code, round(time.monotonic() - started, 3)


def main():
    checkout = location("HEAVY_CHECKOUT", "GITHUB_WORKSPACE")
    result_dir = location("HEAVY_RESULT_DIR", "RUNNER_TEMP", "heavy-result")
    job = read_job(checkout)
    root = Path(job["root"])
    cwd = Path(job["cwd"])
    if not root.is_absolute() or root.is_symlink() or cwd.is_absolute() or ".." in cwd.parts:
        raise ValueError("expected an absolute root and a relative cwd within it")
    root = root.resolve()
    if root.is_relative_to(checkout) or checkout.is_relative_to(root):
        raise ValueError("job root must not overlap the checkout")
    if result_dir.is_relative_to(root) or result_dir.is_relative_to(checkout):
        raise ValueError("result directory must be outside the job root and checkout")
    place_checkout(checkout, root)
    cwd = (root / cwd).resolve(strict=True)
    if not cwd.is_relative_to(root) or not cwd.is_dir():
        raise ValueError("job cwd is not a directory inside the job root")
    result_dir.mkdir(parents=True)

    # As in CI, seed the ignored go:embed input before the copy-back baseline.
    gateway = root / "pkg/gateway"
    index = gateway / "spa/index.html"
    seeded_index = None
    if (gateway / "embed.go").is_file() and not (index.exists() or index.is_symlink()):
        index = index.resolve()
        if not index.is_relative_to(root):
            raise ValueError("gateway SPA directory must be inside the job root")
        index.parent.mkdir(parents=True, exist_ok=True)
        index.write_text("<!doctype html>\n", encoding="utf-8")
        seeded_index = index.relative_to(root).as_posix()

    before = snapshot(root)
    keys = job_keys(job)
    log = result_dir / "output.log"
    raw = result_dir.parent / f"heavy-raw-{job['job']}.log" if keys else log
    code, seconds = run_command(job, cwd, raw)
    if keys:
        log.write_bytes(redact(raw.read_bytes(), keys))
    with log.open("rb") as source:
        shutil.copyfileobj(source, sys.stdout.buffer)
    sys.stdout.flush()

    after = snapshot(root)
    # Ignore the synthetic input, but still copy back any real replacement.
    if seeded_index in before:
        _, placeholder = before.pop(seeded_index)
        if seeded_index in after and after[seeded_index][1] == placeholder:
            del after[seeded_index]
    changed = sorted(name for name, fingerprint in after.items() if before.get(name) != fingerprint)
    deleted = sorted(before.keys() - after.keys())
    if keys and (changed or deleted):
        note = "heavy: nothing is copied back from a job with a key: " + ", ".join((changed + deleted)[:20])
        note = redact(note.encode("utf-8", errors="backslashreplace"), keys) + b"\n"
        sys.stdout.buffer.write(note)
        sys.stdout.flush()
        with log.open("ab") as output:
            output.write(note)
        changed, deleted = [], []
    with tarfile.open(result_dir / "changed.tar.gz", "x:gz", dereference=False) as archive:
        for name in changed:
            archive.add(root / name, arcname=name, recursive=False)
    with (result_dir / "result.json").open("x", encoding="utf-8") as output:
        json.dump(dict(v=1, job=job["job"], exit_code=code, seconds=seconds, changed=changed, deleted=deleted), output)
        output.write("\n")
    return code


try:
    sys.exit(main())
except (OSError, ValueError, tarfile.TarError) as error:
    sys.exit(f"heavy: {error}")
PY
