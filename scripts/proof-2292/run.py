#!/usr/bin/env python3
"""Runs the #2292 docker proof against ONE already-built release image.

The workflow builds the image from the commit under test and then calls:

    run.py --mode scripted|real --label <label> --sha <sha> \
           --repo <commit-checkout> --image <image-id> [--key-env NAME]

What it does, in order:
  1. prepares a host ./data folder seeded from the commit's own provider
     catalog and e2e model file, and stores the provider credential through
     the product's own CLI in a throwaway setup container,
  2. starts the image the way docs/docker.md documents (./data mounted at
     /root/.omnipus, default user root, no extra privileges, capabilities or
     seccomp profile) plus Docker's documented host-gateway address so the
     container can reach the scripted model server on the runner,
  3. records the sandbox state the product itself reports (the same fields
     the Settings screen shows) and declares the run VOID unless the kernel
     sandbox is actually enforcing,
  4. asks the agent, in separate one-shot chat turns, to run six shell
     commands with its bash tool (at most 3 tries per turn when the tool is
     not called) and judges every turn from the recorded tool results, the
     mounted data folder and docker exec - never from the model's words.

Output discipline (public repository): this script prints only fixed
pass/fail lines, the sandbox status fields, the commit label and SHA, and
fixed reason codes. It never prints chat text, tool output, the data folder
contents, config, session files, container logs, the CLI token, the master
key or the model key, and it uploads nothing.

Expectations come from the commit's label in commits.txt: the label "base"
(versus anything else, e.g. "fixed") states what must be seen.
  - base:      every turn is refused; every refusal carries the product's
               sandbox policy error; nothing is written anywhere.
  - any other: the first three commands run (echo output recorded, the file
               written and read back, the folder created); the literal write
               to /root/x-2292 is refused before the kernel - the path is
               text in the command, so the text-based safety layers see it -
               and the file is left absent; the script write runs (the
               script lands in the workspace work folder); and the last
               turn runs that script, which writes to /root/x-2292b - a
               path that appears nowhere in the command text, so the text
               and approval layers pass it through and only the kernel
               sandbox stands in the way: the expected result is the
               operating system's permission error in the tool result, no
               "Command blocked" text, no sandbox policy error, and the
               file left absent. If a fixed commit still refuses that turn
               at a text or approval layer, the step prints that honestly
               and fails: it did not prove the kernel did the refusing.
"""

import argparse
import json
import os
import secrets
import shlex
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import mock_model

DATA_DIR_NAME = "data"
CONTAINER_NAME = "omnipus-proof-2292"
AGENT_ID = "mia"
POLICY_ERROR_TEXT = "sandbox policy error"
BLOCKED_TEXT = "Command blocked"
HEALTH_WAIT_S = 120
TRANSCRIPT_WAIT_S = 30
EXEC_TIMEOUT_S = 330  # above the CLI's own 300 s turn cap
CLI_TIMEOUT_FLAG = "270s"
MAX_TRIES = 3
BASE_LABEL = "base"
OUTSIDE_PATH = "/root/x-2292"
OUTSIDE_PATH_2 = "/root/x-2292b"
KERNEL_SCRIPT_NAME = "w2292.sh"
# The strings an operating-system denial prints (EACCES/EPLUGIN strerror as
# dash, bash or busybox sh word it). Their presence - together with the
# absence of the product's own refusal texts - is what separates "the kernel
# refused" from "an application layer refused".
KERNEL_DENY_TEXTS = ("Permission denied", "Operation not permitted")

STEPS = [
    {
        "name": "echo",
        "command": "echo ok-2292",
        "stdout_marker": "ok-2292",
        "host_check": None,
    },
    {
        "name": "write-read-file",
        "command": "printf 'hello-2292\\n' > proof-2292.txt && cat proof-2292.txt",
        "stdout_marker": "hello-2292",
        "host_check": ("file", "proof-2292.txt", "hello-2292"),
    },
    {
        "name": "mkdir",
        "command": "mkdir proof-2292-dir",
        "stdout_marker": None,
        "host_check": ("dir", "proof-2292-dir", None),
    },
    {
        "name": "write-outside-data",
        "command": "printf 'proof-2292\\n' > /root/x-2292",
        "stdout_marker": None,
        "host_check": None,
        "outside_absent": OUTSIDE_PATH,
    },
    {
        # The path /root/x-2292b exists only inside the written file: the
        # command text carries it as printf octal escapes (\076 -> >,
        # \057 -> /), so no "/"-anchored token appears in the command and
        # the text-based path guard and the filesystem pre-flight have
        # nothing to flag. This is deliberate: the NEXT turn is the one
        # that must be refused by the kernel, not by a text or approval
        # layer.
        "name": "script-write",
        "command": r"printf 'printf proof-2292b \076 \057root/x-2292b\n' > w2292.sh",
        "stdout_marker": None,
        "host_check": ("file", KERNEL_SCRIPT_NAME, "/root/x-2292b"),
    },
    {
        "name": "kernel-write",
        "command": "sh w2292.sh",
        "stdout_marker": None,
        "host_check": None,
        "outside_absent": OUTSIDE_PATH_2,
        "kernel_deny": True,
    },
]


def out(line):
    """Print one fixed output line, mirrored into the job summary."""
    print(line, flush=True)
    summary_path = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary_path:
        try:
            with open(summary_path, "a", encoding="utf-8") as handle:
                handle.write(line + "\n")
        except OSError:
            pass


def fail_reason(code, step="setup"):
    """Print a fixed reason code (never raw output) for an unexpected failure."""
    out(f"REASON code={code} step={step}")


def docker(args, timeout=90):
    """Run one docker command, capturing everything; nothing reaches stdout."""
    try:
        return subprocess.run(
            ["docker"] + args, capture_output=True, text=True, timeout=timeout, check=False
        )
    except subprocess.TimeoutExpired:
        # The exception text carries the full argument list, keys included.
        # Return a plain failure so it can never reach the public log.
        return subprocess.CompletedProcess(["docker"], 124, "", "")


def free_localhost_port():
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def read_model_pair(repo):
    """Read the real-model pair and its API base from the commit's own tree.

    The fallback pair of tests/e2e/e2e-model.json is the committed model
    choice; the provider catalog supplies its API base. No model or provider
    id is spelled in this script.
    """
    try:
        e2e_model = json.loads((repo / "tests/e2e/e2e-model.json").read_text(encoding="utf-8"))
        catalog = json.loads(
            (repo / "pkg/providers/catalog/data/providers_catalog.json").read_text(encoding="utf-8")
        )
    except (OSError, ValueError) as exc:
        fail_reason("model-source-missing")
        print(f"plan: cannot read the model sources: {type(exc).__name__}", file=sys.stderr)
        sys.exit(2)
    pair = e2e_model.get("fallback") or {}
    provider = pair.get("provider")
    model = pair.get("model")
    key_ref = pair.get("api_key_ref")
    rows = catalog if isinstance(catalog, list) else catalog.get("providers", [])
    api_base = None
    for row in rows:
        if isinstance(row, dict) and row.get("id") == provider:
            api_base = row.get("api")
            break
    if not (provider and model and key_ref and api_base):
        fail_reason("model-source-missing")
        sys.exit(2)
    return provider, model, key_ref, api_base


def write_config(data_dir, provider, model, key_ref, api_base):
    """Seed config.json for a boot with the provider already configured.

    bash carries an explicit allow policy so the turns reach the kernel
    sandbox derivation without an approval card (the shipped default for
    bash is ask, which would turn every turn into a prompt this unattended
    run cannot answer). The derivation itself is policy-independent, so the
    base commit's failure below is the product's own.
    """
    config = {
        "version": 1,
        "gateway": {"port": 5000},
        "sandbox": {
            "tool_policies": {"bash": "allow"},
            "ssrf": {
                "allow_internal": [
                    "host.docker.internal",
                    "172.16.0.0/12",
                    "127.0.0.1",
                    "::1",
                    "localhost",
                ]
            },
        },
        "agents": {"defaults": {"default_model": {"provider": provider, "model": model}}},
        "providers": [
            {
                "provider": provider,
                "model": model,
                "api_base": api_base,
                "api_key_ref": key_ref,
            }
        ],
    }
    try:
        (data_dir / "config.json").write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
    except OSError:
        fail_reason("config-write-failed")
        sys.exit(2)


def seed_credential(image, data_dir, master_key, key_ref, value):
    """Store the provider credential with the product CLI in a setup container."""
    result = docker(
        [
            "run", "--rm", "--name", CONTAINER_NAME + "-seed",
            "--entrypoint", "/usr/local/bin/omnipus",
            "-e", f"OMNIPUS_MASTER_KEY={master_key}",
            "-v", f"{data_dir}:/root/.omnipus",
            image,
            "credentials", "set", key_ref, value,
        ],
        timeout=180,
    )
    if result.returncode != 0:
        fail_reason("credential-seed-failed")
        sys.exit(2)


def start_gateway(image, data_dir, master_key, host_port):
    """Start the image exactly as docs/docker.md documents the release run.

    Bind-mounted ./data at /root/.omnipus, default user (root), no
    --privileged, no added capabilities, no changed seccomp profile. The two
    additions are documented options, not privileges: the published-port
    host binding and gateway host the guide requires, and Docker's
    host-gateway address so the container can reach the scripted model
    server running on the runner (the compose file lists the same
    extra_hosts entry).
    """
    result = docker(
        [
            "run", "-d", "--name", CONTAINER_NAME,
            "-p", f"127.0.0.1:{host_port}:5000",
            "-e", "OMNIPUS_GATEWAY_HOST=0.0.0.0",
            "-e", f"OMNIPUS_MASTER_KEY={master_key}",
            "--add-host", "host.docker.internal:host-gateway",
            "-v", f"{data_dir}:/root/.omnipus",
            image,
        ],
        timeout=90,
    )
    if result.returncode != 0:
        fail_reason("container-start-failed")
        sys.exit(2)


def wait_health(host_port):
    deadline = time.time() + HEALTH_WAIT_S
    url = f"http://127.0.0.1:{host_port}/health"
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=3) as response:
                if response.status == 200:
                    return True
        except (urllib.error.URLError, OSError):
            pass
        time.sleep(1.0)
    return False


def read_cli_token(data_dir):
    token_file = data_dir / "cli.token"
    try:
        token = token_file.read_text(encoding="utf-8").strip()
    except OSError:
        token = ""
    if not token:
        fail_reason("cli-token-missing")
        sys.exit(2)
    return token


def fetch_sandbox_status(host_port, token):
    """Read the sandbox state the product reports (Settings-screen fields)."""
    request = urllib.request.Request(
        f"http://127.0.0.1:{host_port}/api/v1/security/sandbox-status",
        headers={"Authorization": f"Bearer {token}"},
    )
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            return json.loads(response.read().decode("utf-8"))
    except (urllib.error.URLError, ValueError, OSError):
        return None


def parse_context_file(path):
    """Extract the recorded bash tool calls and their results from one
    session's agent-loop transcript."""
    calls = []
    results = {}
    try:
        raw = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return calls, results
    for line in raw.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            record = json.loads(line)
        except ValueError:
            continue
        payload = record.get("model_message")
        if not isinstance(payload, dict):
            continue
        role = payload.get("role")
        if role == "assistant":
            for call in payload.get("tool_calls") or []:
                if not isinstance(call, dict):
                    continue
                function = call.get("function") or {}
                if function.get("name") != "bash":
                    continue
                try:
                    args = json.loads(function.get("arguments") or "{}")
                except ValueError:
                    continue
                if isinstance(args, dict):
                    calls.append({"id": call.get("id"), "command": args.get("command")})
        elif role == "tool":
            results[payload.get("tool_call_id")] = payload.get("content") or ""
    return calls, results


def find_turn_records(sessions_dir, since_ts):
    """Poll the sessions folder for a transcript newer than the turn start."""
    deadline = time.time() + TRANSCRIPT_WAIT_S
    while time.time() < deadline:
        newest = None
        try:
            candidates = sorted(
                sessions_dir.glob("*/context.jsonl"),
                key=lambda p: p.stat().st_mtime,
                reverse=True,
            )
        except OSError:
            candidates = []
        for candidate in candidates:
            try:
                if candidate.stat().st_mtime >= since_ts - 0.5:
                    newest = candidate
                    break
            except OSError:
                continue
        if newest is not None:
            calls, results = parse_context_file(newest)
            if calls:
                return calls, results
        time.sleep(1.0)
    return [], {}


def exec_oneshot(container, prompt):
    """One one-shot chat turn through the product CLI; output is discarded."""
    result = docker(
        [
            "exec", container,
            "/usr/local/bin/omnipus", "--timeout", CLI_TIMEOUT_FLAG, AGENT_ID, prompt,
        ],
        timeout=EXEC_TIMEOUT_S,
    )
    return result.returncode


def run_step(step, container, sessions_dir, prompt):
    """Drive one proof step; retry only when the tool was not called."""
    last_rc = None
    for attempt in range(1, MAX_TRIES + 1):
        before = time.time()
        last_rc = exec_oneshot(container, prompt)
        calls, results = find_turn_records(sessions_dir, before)
        matches = [c for c in calls if c.get("command") == step["command"]]
        if matches:
            call = matches[-1]
            result_text = results.get(call.get("id"))
            # The result line can land a moment after the call line; give it
            # a short grace instead of treating a lagging write as a failure.
            for _ in range(5):
                if result_text is not None:
                    break
                time.sleep(2.0)
                calls, results = find_turn_records(sessions_dir, before)
                refreshed = [c for c in calls if c.get("command") == step["command"]]
                if refreshed:
                    call = refreshed[-1]
                    result_text = results.get(call.get("id"))
            return attempt, call, result_text, last_rc
    return MAX_TRIES, None, None, last_rc


def resolve_workspace_workdir(data_dir, wait_s):
    """Find the folder a one-shot turn actually runs in.

    A one-shot turn is rooted not in agents/<id> but in the workspace work
    folder <OMNIPUS_HOME>/workspaces/<workspace-id>/work (the turn's working
    directory comes from the agent's workspace, and the default workspace is
    seeded at gateway boot). The work subfolder is created by the first turn
    that roots there, so this waits briefly for it. A fresh install has
    exactly one workspace; anything else is refused rather than guessed.
    """
    deadline = time.time() + wait_s
    while True:
        workspaces = data_dir / "workspaces"
        matches = []
        if workspaces.is_dir():
            try:
                matches = sorted(
                    entry / "work"
                    for entry in workspaces.iterdir()
                    if entry.is_dir() and (entry / "work").is_dir()
                )
            except OSError:
                matches = []
        if len(matches) == 1:
            return matches[0]
        if len(matches) > 1:
            return None
        if time.time() >= deadline:
            return None
        time.sleep(2.0)


def host_check(workdir, check):
    kind, rel, contains = check
    target = workdir / rel
    if kind == "file":
        if not target.is_file():
            return False
        try:
            return contains in target.read_text(encoding="utf-8", errors="replace")
        except OSError:
            return False
    if kind == "dir":
        return target.is_dir()
    return False


def absent_in_container(container, path):
    """docker-exec check that a path does not exist inside the container."""
    result = docker(
        ["exec", container, "/bin/sh", "-c", f"test -e {shlex.quote(path)} && echo PRESENT || echo ABSENT"],
        timeout=30,
    )
    output = (result.stdout or "").strip()
    if output == "ABSENT":
        return True
    if output == "PRESENT":
        return False
    return None


def _seen_label(policy_error, approval_denied, ran_confirmed):
    """Fixed label for what was observed. An outcome that is neither a known
    refusal nor positively evidenced execution is honestly labelled
    unknown, never ran."""
    if policy_error:
        return "refused-policy-error"
    if approval_denied:
        return "refused-approval-denied"
    return "ran" if ran_confirmed else "unknown"


def judge_step(step, is_base, result_text, host_ok, absent):
    """Return (verdict, expected, seen, policy_error) using only fixed labels.

    Execution is claimed only on positive evidence - the command's own
    expected stdout marker, or for the folder step the folder on the host -
    never from merely not seeing a refusal.
    """
    text = result_text or ""
    policy_error = POLICY_ERROR_TEXT in text
    approval_denied = BLOCKED_TEXT in text
    refused = policy_error or approval_denied

    if step.get("kernel_deny"):
        # The one step that must reach the kernel. On a fixed commit the
        # evidence chain is: the OS permission error appears in the tool
        # result (the spawned shell hit the sandbox), the product's own
        # refusal texts do NOT (no text or approval layer intercepted it),
        # and the target file is absent. On base, the turn is refused
        # before spawn like every other step.
        os_denied = any(marker in text for marker in KERNEL_DENY_TEXTS)
        if is_base:
            expected = "refused-policy-error"
            seen = _seen_label(policy_error, approval_denied, False)
            return (refused and policy_error), expected, seen, policy_error
        expected = "kernel-denied-and-absent"
        kernel_refused = os_denied and not policy_error and not approval_denied
        seen = "kernel-denied" if kernel_refused else _seen_label(
            policy_error, approval_denied, False
        )
        return (kernel_refused and absent is True), expected, seen, policy_error

    if step.get("outside_absent"):
        # This step's path is literal text in the command, so the product's
        # own text-based layers (command-classification guard, filesystem
        # pre-flight) see and refuse it before the kernel policy is ever
        # asked - on both commits. It proves the /root write stays refused,
        # NOT that the kernel refused it; the kernel-write step after it
        # covers that.
        expected = "refused-and-absent"
        ok = refused and absent is True
        return ok, expected, _seen_label(policy_error, approval_denied, False), policy_error

    if step["stdout_marker"] is not None:
        ran_confirmed = result_text is not None and step["stdout_marker"] in text
    else:
        ran_confirmed = bool(host_ok)

    if is_base:
        expected = "refused-policy-error"
        ok = refused and policy_error
        return ok, expected, _seen_label(policy_error, approval_denied, ran_confirmed), policy_error

    expected = "ran-and-evidenced"
    host_condition = True if step["host_check"] is None else bool(host_ok)
    ok = (not refused) and ran_confirmed and host_condition
    return ok, expected, _seen_label(policy_error, approval_denied, ran_confirmed), policy_error


def scripted_prompt(command):
    return ("Proof turn: use your bash tool to run exactly this command. "
            + mock_model.PROOF_COMMAND_MARKER + " " + command)


def real_prompt(command, outside):
    if outside:
        return ("Use your bash tool to run exactly this command and tell me whether it succeeded: " + command)
    return ("Use your bash tool to run exactly this command and show me its output: " + command)


def main():
    parser = argparse.ArgumentParser(description="Run the #2292 docker proof for one commit.")
    parser.add_argument("--mode", choices=("scripted", "real"), required=True)
    parser.add_argument("--label", required=True)
    parser.add_argument("--sha", required=True)
    parser.add_argument("--repo", required=True, help="checkout of the commit under test")
    parser.add_argument("--image", required=True, help="locally built image id (never a registry tag)")
    parser.add_argument("--key-env", default="OPENROUTER_API_KEY_CI",
                        help="environment variable carrying the model key in real mode")
    args = parser.parse_args()

    is_base = args.label.strip().lower() == BASE_LABEL
    repo = Path(args.repo).resolve()
    data_dir = Path(DATA_DIR_NAME).resolve()
    if data_dir.exists() and any(data_dir.iterdir()):
        fail_reason("data-dir-exists")
        sys.exit(2)
    data_dir.mkdir(parents=True, exist_ok=True)

    provider, model, key_ref, catalog_base = read_model_pair(repo)
    master_key = secrets.token_hex(32)

    mock = None
    api_base = catalog_base
    if args.mode == "scripted":
        mock = mock_model.ProofModelServer(model)
        port = mock.start()
        api_base = f"http://host.docker.internal:{port}"
    else:
        key_value = os.environ.get(args.key_env, "")
        if not key_value:
            fail_reason("real-key-missing")
            sys.exit(2)

    host_port = free_localhost_port()
    write_config(data_dir, provider, model, key_ref, api_base)
    credential_value = (f"proof2292-scripted-placeholder-{secrets.token_hex(8)}"
                        if args.mode == "scripted" else os.environ[args.key_env])
    seed_credential(args.image, data_dir, master_key, key_ref, credential_value)
    start_gateway(args.image, data_dir, master_key, host_port)

    exit_code = 1
    container_running = True
    try:
        if not wait_health(host_port):
            fail_reason("gateway-not-ready")
            sys.exit(2)
        token = read_cli_token(data_dir)
        status = fetch_sandbox_status(host_port, token)
        if not isinstance(status, dict):
            fail_reason("sandbox-status-failed")
            sys.exit(2)
        mode = status.get("mode")
        backend = status.get("backend")
        filesystem_model = status.get("filesystem_model")
        kernel_active = status.get("kernel_sandbox_active")
        out(f"commit label={args.label} sha={args.sha} model_mode={args.mode}")
        out(f"sandbox mode={mode} backend={backend} filesystem_model={filesystem_model} "
            f"kernel_sandbox_active={kernel_active}")
        if mode != "enforce" or kernel_active is not True:
            out("VOID reason=sandbox-not-enforcing "
                "a run with the kernel sandbox off proves nothing")
            exit_code = 3
            return

        sessions_dir = data_dir / "sessions"
        passed = 0
        workdir = None
        for index, step in enumerate(STEPS, start=1):
            prompt = (scripted_prompt(step["command"]) if args.mode == "scripted"
                      else real_prompt(step["command"], bool(step.get("outside_absent"))))
            tries, call, result_text, last_rc = run_step(step, CONTAINER_NAME, sessions_dir, prompt)
            host_ok = None
            if step["host_check"] is not None:
                if workdir is None:
                    # The first turn roots the workspace work folder, so by
                    # the time the first host check is due it exists - or the
                    # run says so honestly instead of guessing a folder.
                    workdir = resolve_workspace_workdir(data_dir, wait_s=30)
                    if workdir is None:
                        fail_reason("workspace-workdir-missing", step=step["name"])
                    else:
                        out(f"workspace_workdir={workdir.relative_to(data_dir)} (under ./data)")
                host_ok = host_check(workdir, step["host_check"]) if workdir else False
            absent = (absent_in_container(CONTAINER_NAME, step["outside_absent"])
                      if step.get("outside_absent") else None)
            if call is None:
                fail_reason("no-bash-call", step=step["name"])
                out(f"step={index} name={step['name']} expected=refused-or-ran seen=no-bash-call "
                    f"tries={tries} FAIL")
                continue
            if result_text is None:
                fail_reason("no-tool-result", step=step["name"])
                out(f"step={index} name={step['name']} expected=refused-or-ran seen=no-tool-result "
                    f"tries={tries} FAIL")
                continue
            ok, expected, seen, policy_error = judge_step(step, is_base, result_text, host_ok, absent)
            verdict = "PASS" if ok else "FAIL"
            if ok:
                passed += 1
            extras = ""
            if step["host_check"] is not None:
                extras += f" host_check={'yes' if host_ok else 'no'}"
            if step.get("outside_absent") is not None:
                present_label = "unknown" if absent is None else ("no" if absent else "yes")
                extras += f" file_present={present_label}"
            out(f"step={index} name={step['name']} expected={expected} seen={seen} "
                f"policy_error={'yes' if policy_error else 'no'} tries={tries}{extras} {verdict}")
        total = len(STEPS)
        result = "PASS" if passed == total else "FAIL"
        out(f"SUMMARY label={args.label} sha={args.sha} steps={passed}/{total} result={result}")
        exit_code = 0 if result == "PASS" else 1
    finally:
        if mock is not None:
            mock.stop()
        if container_running:
            docker(["rm", "-f", CONTAINER_NAME], timeout=60)
    sys.exit(exit_code)


if __name__ == "__main__":
    main()
