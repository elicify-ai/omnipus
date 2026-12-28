#!/usr/bin/env python3
"""Three native-runner compatibility cases for the pinned heavy image."""

import argparse
import copy
import errno
import json
import os
from pathlib import Path
import re
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import run as driver

COMMIT_FILE = Path(__file__).with_name("container-commit.txt")
CASES = {"A": "x86_64", "B": "x86_64", "C": "aarch64"}
LANDLOCK_CALLS = {"landlock_create_ruleset", "landlock_add_rule", "landlock_restrict_self"}
BROWSER_ACCOUNT = "proof2338-browser"

# Pinned Linux syscall numbers are the same on the two native architectures.
# Only the create call asks for the ABI; the remaining B controls use invalid
# descriptors and never attach a ruleset. All three must specifically be ENOSYS.
PROBE = """
import ctypes, errno, platform, sys
if platform.machine() != sys.argv[1]:
    raise SystemExit(2)
libc = ctypes.CDLL(None, use_errno=True)
libc.syscall.restype = ctypes.c_long

def call(number, a, b, c):
    ctypes.set_errno(0)
    result = libc.syscall(ctypes.c_long(number), ctypes.c_long(a),
                          ctypes.c_long(b), ctypes.c_long(c))
    return result, ctypes.get_errno()

version, failure = call(444, 0, 0, 1)
if sys.argv[2] == 'fallback':
    unavailable = (-1, errno.ENOSYS)
    if ((version, failure) == unavailable and call(445, -1, 0, 0) == unavailable
            and call(446, -1, 0, 0) == unavailable):
        print('none')
elif version > 0 and failure == 0:
    print(version)
"""


def read_product_commit():
    raw = COMMIT_FILE.read_bytes()
    if re.fullmatch(rb"[0-9a-fA-F]{40}\n?", raw) is None:
        raise ValueError("expected exactly one 40-digit hexadecimal commit")
    return raw.removesuffix(b"\n").decode("ascii").lower()


def compatibility_profile(default):
    """Change only the three feature calls; leave all other Docker rules intact."""
    profile = copy.deepcopy(default)
    if profile["defaultAction"] != "SCMP_ACT_ERRNO":
        raise ValueError("unexpected default profile action")
    changed = set()
    kept = []
    for rule in profile["syscalls"]:
        names = rule["names"]
        changed.update(LANDLOCK_CALLS.intersection(names))
        remaining = [name for name in names if name not in LANDLOCK_CALLS]
        if remaining:
            kept.append({**rule, "names": remaining})
    if changed != LANDLOCK_CALLS:
        raise ValueError("incomplete default profile")
    profile["syscalls"] = kept + [{"names": sorted(LANDLOCK_CALLS),
                                    "action": "SCMP_ACT_ERRNO", "errnoRet": errno.ENOSYS}]
    return profile


def make_profile(scratch):
    version = driver.docker_server_version()
    if not re.fullmatch(r"\d+\.\d+\.\d+", version):
        return None
    default_path = scratch / "docker-default.json"
    fetched = driver.fetch_default_seccomp_profile(version, default_path)
    if not fetched or fetched[0] != version:
        return None
    try:
        profile = compatibility_profile(json.loads(default_path.read_text(encoding="utf-8")))
        path = scratch / "compatibility.json"
        with path.open("x", encoding="utf-8") as handle:
            json.dump(profile, handle)
        return path
    except (OSError, KeyError, TypeError, ValueError):
        return None


def observed_abi(result):
    if result.returncode != 0:
        return None
    text = result.stdout.strip()
    if text == "none":
        return text
    if re.fullmatch(r"[1-9][0-9]{0,2}", text):
        return int(text)
    return None


def probe_abi(image, case, profile=None):
    security = ["--security-opt", f"seccomp={profile}"] if profile else []
    result = driver.docker(["run", *security, "--entrypoint", "python3", image,
                            "-I", "-c", PROBE, CASES[case], "fallback" if profile else "native"],
                           timeout=40)
    return observed_abi(result)


def abi_matches(case, abi, default_abi=None):
    if case == "B":
        return abi == "none" and type(default_abi) is int and default_abi > 0
    return type(abi) is int and abi > 0


def status_matches(status, case, abi, mode="enforce"):
    if not isinstance(status, dict) or status.get("mode") != mode:
        return False
    return (status.get("kernel_sandbox_active") is (case != "B" and mode == "enforce")
            and status.get("kernel_level") is (case != "B")
            and status.get("backend") == ("fallback" if case == "B" else f"landlock-v{abi}"))


def startup_matches(log, case, abi):
    plain = re.sub(r"\x1b\[[0-9;]*m", "", log)
    applied = [line for line in plain.splitlines() if "sandbox.applied" in line]
    degraded = [line for line in plain.splitlines() if "sandbox.degraded" in line]
    if case == "B":
        fields = {"requested_mode=enforce", "selected_backend=fallback", "reason=kernel_too_old_or_non_linux"}
        return not applied and any(fields <= set(line.split()) for line in degraded)
    fields = {f"backend=landlock-v{abi}", "mode=enforce"}
    return not degraded and any(fields <= set(line.split()) for line in applied)


def quiet_status(_label, status):
    if not isinstance(status, dict):
        return None
    return {"mode": status.get("mode"), "active": status.get("kernel_sandbox_active")}


def proof_config(data_dir, provider, model, key_ref, api_base, **_):
    if not driver.write_config(data_dir, provider, model, key_ref, api_base,
                               public_url=True, account=True, mcp=True, npx_only=True,
                               browser_account=BROWSER_ACCOUNT):
        return False
    try:
        path = data_dir / "config.json"
        config = json.loads(path.read_text(encoding="utf-8"))
        # The product logs sandbox.applied at info; its default level is warn.
        config["gateway"]["log_level"] = "info"
        path.write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
        # An unfinished set-up sends every browser sign-in to onboarding.
        (data_dir / "system").mkdir(mode=0o700)
        (data_dir / "system" / "state.json").write_text(json.dumps({
            "version": 1, "created_at": "2026-12-28T00:00:00Z", "onboarding_complete": True,
        }) + "\n", encoding="utf-8")
    except (OSError, ValueError, KeyError):
        return False
    return True


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--case", choices=CASES, required=True)
    parser.add_argument("--repo", type=Path, required=True)
    parser.add_argument("--image", required=True)
    parser.add_argument("--scratch", type=Path, required=True)
    args = parser.parse_args()
    from container_rows import Rows

    def verdict(label):
        driver.out(f"CASE {args.case} {label}")
        return {"PASS": 0, "FAIL": 1, "not-judged": 3}[label]

    try:
        # Also check the pin at the proof executable boundary, not just at build.
        pin = read_product_commit()
        args.repo = args.repo.resolve(strict=True)
        args.scratch = args.scratch.resolve()
        head = subprocess.run(["git", "-c", f"safe.directory={args.repo}", "-C", args.repo,
                               "rev-parse", "HEAD"], capture_output=True, text=True, timeout=10)
        if head.returncode or head.stdout.strip() != pin:
            return verdict("not-judged")
        args.scratch.mkdir(mode=0o700)
        os.chdir(args.scratch)
        default_abi = probe_abi(args.image, args.case)
        profile = make_profile(args.scratch) if args.case == "B" else None
        abi = probe_abi(args.image, args.case, profile) if profile else default_abi
        if not abi_matches(args.case, abi, default_abi):
            driver.out(f"CASE {args.case} abi-preflight not-judged")
            return verdict("not-judged")
        driver.out(f"CASE {args.case} landlock-abi={abi}")
        pair = driver.read_model_pair(args.repo)
        port = driver.free_stand_in_port()
        if pair is None or port is None:
            return verdict("not-judged")
        model_server = driver.mock_model.start_mock(port)
        try:
            if not driver.wait_for_port(port):
                return verdict("not-judged")
            args.label, args.sha = args.case, pin
            rows = Rows(args.case, abi, args.scratch)
            # The protected cases keep run_pass's original enforce gate.
            # B deliberately uses no protected-pass gate and is judged by its
            # separate fallback status, browser and proxy oracles in Rows.
            result = driver.run_pass(
                f"container-{args.case}", judged=True, args=args,
                provider=pair[0], model=pair[1], key_ref=pair[2],
                api_base=driver.stand_in_url(port, False), mock=None, mock_port=port,
                enforce=False, seccomp_profile=profile, steps=["container-cases"],
                mounted=False, tools_probe=False, layout=driver.image_layout("heavy"),
                require_mode=None if args.case == "B" else "enforce", row_runner=rows,
                config_writer=proof_config, status_reporter=quiet_status, retain_container=True)
            return verdict(rows.verdict() if result is not None else "not-judged")
        finally:
            model_server.stop()
    except (OSError, subprocess.SubprocessError, ValueError):
        return verdict("not-judged")


if __name__ == "__main__":
    if sys.argv[1:] == ["--print-commit"]:
        try:
            print(read_product_commit())
        except (OSError, ValueError):
            sys.exit("Product pin FAIL: expected exactly one 40-digit hexadecimal commit")
    else:
        sys.exit(main())
