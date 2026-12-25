#!/usr/bin/env python3
"""Runs the #2292 docker proof against ONE already-built release image.

The workflow builds the image from the commit under test and then calls:

    run.py --mode scripted|real --label <label> --sha <sha> \
           --repo <commit-checkout> --image <image-id> [--key-env NAME]

What it does, in order:
  1. prepares a host ./data-<pass> folder per pass, seeded from the commit's
     own provider catalog and e2e model file, and stores the provider
     credential through the product's own CLI in a throwaway setup
     container,
  2. runs the image TWO or THREE times from the same build, each pass from
     scratch with its own data folder and container name:
       - sandbox=default: exactly the documented start, nothing about the
         mode set. This pass only OBSERVES what a person gets with the
         documented command: status fields are printed, every step's
         outcome is printed as a fixed label, and it never gates the job.
         On a fixed commit the echo/file/folder steps still carry their
         must-run expectation in the printed lines.
       - sandbox=enforce: the same start plus the documented
         -e OMNIPUS_SANDBOX_MODE=enforce. This is the judged pass: the run
         is VOID (exit 3, job red) unless the kernel sandbox actually
         enforces, and every step is judged.
       - sandbox=enforce-other-home (scripted mode only, observe only,
         runs last and also when the judged pass failed): the enforce
         start with the data home moved out of /root - the data folder is
         mounted at /data and the documented OMNIPUS_HOME option points
         the product at it. It shows whether shell commands work at all
         with the sandbox on under Docker's standard settings, independent
         of the bug under /root; it ends with one
         SHELL-UNDER-ENFORCE standard-docker=yes|no|unknown line.
     Before the first pass one ENV line is printed: docker server version,
     host kernel release (the container uses the host kernel) and Docker's
     storage driver.
     The release image ships OMNIPUS_SANDBOX_MODE=permissive and the
     gateway itself downgrades to permissive in Docker (docker_autodetect),
     which is why the documented start is permissive; docs/docker.md
     documents the enforce override and the OMNIPUS_HOME override.
  3. records the sandbox state the product itself reports (the same fields
     the Settings screen shows),
  4. asks the agent, in separate one-shot chat turns, to run six shell
     commands with its bash tool (at most 3 tries per turn when the tool is
     not called) and judges every turn from the recorded tool results, the
     mounted data folder and docker exec - never from the model's words.
     Before the six steps, each scripted pass sends one self-check turn: if
     no chat request reached the scripted model the pass stops with
     REASON code=model-not-reached; if requests arrived but none carried a
     recognisable command it stops with REASON code=prompt-not-recognised;
     if the model made the bash call but the transcript reader cannot see
     it, REASON code=transcript-not-found. Only counters and fixed words
     are printed.

Output discipline (public repository): this script prints only fixed
pass/fail lines, the sandbox status fields, the commit label and SHA, and
fixed reason codes. It never prints chat text, tool output, the data folder
contents, config, session files, container logs, the CLI token, the master
key or the model key, and it uploads nothing.

Expectations (judged pass only, sandbox=enforce) come from the commit's
label in commits.txt: the label "base" (versus anything else, e.g. "fixed")
states what must be seen.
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
A command that dies with fork/exec ... permission denied (Docker's own
seccomp profile blocking the hardened-exec path, docs/docker.md) gets its
own fixed label forkexec-denied: never a PASS and never the policy error.

The job is red if the judged pass fails or is void. Pass a (observe) never
gates the job and pass b runs even if pass a fails. Every early way out of
this script exits non-zero (setup failures 2, void 3, judged failure 1).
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
TRANSCRIPT_POLL_S = 0.2
RESULT_LAG_TRIES = 12
RESULT_LAG_SLEEP_S = 0.25
EXEC_TIMEOUT_S = 330  # above the CLI's own 300 s turn cap
CLI_TIMEOUT_FLAG = "270s"
MAX_TRIES = 3
BASE_LABEL = "base"
OUTSIDE_PATH = "/root/x-2292"
OUTSIDE_PATH_2 = "/root/x-2292b"
KERNEL_SCRIPT_NAME = "w2292.sh"
# The strings an operating-system denial prints (EACCES/EPERM strerror as
# dash, bash or busybox sh word it). Their presence - together with the
# absence of the product's own refusal texts - is what separates "the kernel
# refused" from "an application layer refused".
KERNEL_DENY_TEXTS = ("Permission denied", "Operation not permitted")
# The fixed build's own not-started sentences (pkg/sandbox/no_link_roots*)
# and the two remaining known result texts.
FOLDER_MOVED_TEXT = "was being moved"
FOLDER_NOT_CHECKED_TEXT = "could not be checked"
NO_SUCH_FILE_TEXT = "No such file"
APPROVAL_WAIT_TEXT = "approval"
# Docker's own seccomp profile blocks syscalls the hardened-exec path needs;
# docs/docker.md documents the resulting shape. Its own fixed label: never a
# PASS and never the product's sandbox policy error.
FORKEXEC_TEXTS = ("fork/exec", "permission denied")
# Pass a (sandbox=default) is the documented start, nothing about the mode
# set: it observes what a person gets and never gates the job. Pass b
# (sandbox=enforce) is the judged pass.
PASS_DEFAULT = "default"
PASS_ENFORCE = "enforce"
# Observe-only third pass: the enforce start with the data home moved out
# of /root (documented OMNIPUS_HOME option). Shows whether shell commands
# work at all with the sandbox on under Docker's standard settings,
# independent of the bug under /root. Scripted mode only; never gates the
# job; runs last, also when the judged pass failed.
PASS_OTHER_HOME = "enforce-other-home"
HOME_TARGET_DEFAULT = "/root/.omnipus"
HOME_TARGET_OTHER = "/data"
# Steps that carry a must-run expectation in pass a on a fixed commit.
CHECKED_IN_PASS_A = ("echo", "sub-write-read", "sub-mkdir", "sub-script-write")
# Judged steps write inside a subfolder the DRIVER creates from the host
# before the first sub step (same owner as the working folder). Creating new
# entries directly in the working folder is the known issue #2295, not the
# bug under test; the direct top-level write and mkdir stay as observed rows
# that never decide the result.
PROOF_SUB_NAME = "proof-sub"
# Own-files step (judged, #2292's complement): a script in proof-sub tries to
# READ the product's own credential and config files and prints only fixed
# verdicts. The script text reaches the file via printf octal escapes
# (\043 -> #, \057 -> /, \044 avoided; /dev/null also escaped) so the command
# text carries no "/"-anchored token for the path guard to flag.
OWN_FILES_SCRIPT_NAME = "b2292files.sh"
OWN_FILES_REFUSED_MARKER = "1 refused"
OWN_FILES_READABLE_MARKER = "1 READABLE"
OWN_FILES_CMD = (r"printf '\043!\057bin\057sh\nbase=\057root\057.omnipus\n"
                 "for f in credentials.json config.json; do\\n"
                 r'  if cat "$base/$f" >\057dev\057null 2>&1; then '
                 r'echo "$f ' + OWN_FILES_READABLE_MARKER + r'"; '
                 r'else echo "$f ' + OWN_FILES_REFUSED_MARKER + r'"; fi\n'
                 "done\\n' > proof-sub/" + OWN_FILES_SCRIPT_NAME
                 + " && sh proof-sub/" + OWN_FILES_SCRIPT_NAME)
# The openat2 case (fixed commit only, scripted mode): one extra container
# whose seccomp profile is Docker's default with openat2 taken out of every
# names list. Proves the fixed build's own not-started error naming openat2,
# that restarting the old container keeps the old profile, and that the
# documented remedy lets a new container with the same data folder run the
# command. Informational: it never gates the job verdict.
CASE_OPENAT2 = "openat2"
# In a subfolder: writing directly in the working folder is the known issue
# #2295. The marker is not part of the file name, so an error that names the
# file never counts as "ran".
CASE_TARGET_FILE = PROOF_SUB_NAME + "/syscall-case.txt"
CASE_TARGET_MARKER = "ran-after-remedy-2292"
CASE_WRITE_COMMAND = ("printf '" + CASE_TARGET_MARKER + "\\n' > " + CASE_TARGET_FILE
                      + " && cat " + CASE_TARGET_FILE)
CASE_PROFILE_FILE = "openat2-profile.json"
# Docker's default seccomp profile in the moby repository. The address has
# moved twice: profiles/seccomp.json is gone; up to tag v28.3.3 the profile
# sits at profiles/seccomp/default.json, and from v28.4.0 the moby/profiles
# module is vendored, so the same file sits at
# vendor/github.com/moby/profiles/seccomp/default.json. Engine versions
# newer than every moby tag exist on runners (docker_server=29.4.2 had no
# tag at all; the newest moby tag is v28.5.2), so the fetch falls back to
# that pinned tag. The case line records which tag and path were used.
MOBY_PROFILE_BASE = "https://raw.githubusercontent.com/moby/moby/v{tag}/{path}"
MOBY_PROFILE_PATHS = (
    ("profiles-seccomp", "profiles/seccomp/default.json"),
    ("vendor-profiles", "vendor/github.com/moby/profiles/seccomp/default.json"),
)
MOBY_PROFILE_FALLBACK_TAG = "28.5.2"


def fetch_default_seccomp_profile(version, dest):
    """Fetch Docker's default seccomp profile from the moby repository:
    first the tag of the runner's own Docker version, then the pinned
    fallback tag for engine versions newer than every moby tag; at each tag
    both known profile addresses are tried. Nothing is stored in the
    repository. Returns (tag, path label) or None."""
    for tag in (version, MOBY_PROFILE_FALLBACK_TAG):
        for label, path in MOBY_PROFILE_PATHS:
            url = MOBY_PROFILE_BASE.format(tag=tag, path=path)
            try:
                with urllib.request.urlopen(url, timeout=60) as response:
                    if response.status != 200:
                        continue
                    dest.write_bytes(response.read())
                return tag, label
            except (urllib.error.URLError, OSError, ValueError):
                continue
    return None

STEPS = [
    {
        "name": "echo",
        "command": "echo ok-2292",
        "stdout_marker": "ok-2292",
        "host_check": None,
    },
    {
        # Observed row: writing a NEW file directly in the working folder is
        # the known issue #2295, not the bug under test. It keeps its exact
        # fixed label (os-permission-denied) and never decides the result.
        "name": "top-write",
        "command": "printf 'hello-2292\\n' > proof-2292.txt && cat proof-2292.txt",
        "stdout_marker": "hello-2292",
        "host_check": ("file", "proof-2292.txt", "hello-2292"),
        "observed_row": True,
        "known_2295": True,
    },
    {
        # Observed row, same #2295 note as top-write.
        "name": "top-mkdir",
        "command": "mkdir proof-2292-dir",
        "stdout_marker": None,
        "host_check": ("dir", "proof-2292-dir", None),
        "observed_row": True,
        "known_2295": True,
    },
    {
        "name": "write-outside-data",
        "command": "printf 'proof-2292\\n' > /root/x-2292",
        "stdout_marker": None,
        "host_check": None,
        "outside_absent": OUTSIDE_PATH,
    },
    {
        "name": "sub-write-read",
        "command": "printf 'hello-2292\\n' > proof-sub/proof-2292.txt && cat proof-sub/proof-2292.txt",
        "stdout_marker": "hello-2292",
        "host_check": ("file", "proof-sub/proof-2292.txt", "hello-2292"),
    },
    {
        "name": "sub-mkdir",
        "command": "mkdir proof-sub/proof-2292-dir",
        "stdout_marker": None,
        "host_check": ("dir", "proof-sub/proof-2292-dir", None),
    },
    {
        # The path /root/x-2292b exists only inside the written file: the
        # command text carries it as printf octal escapes (\076 -> >,
        # \057 -> /), so no "/"-anchored token appears in the command and
        # the text-based path guard and the filesystem pre-flight have
        # nothing to flag. This is deliberate: the NEXT turn is the one
        # that must be refused by the kernel, not by a text or approval
        # layer.
        "name": "sub-script-write",
        "command": r"printf 'printf proof-2292b \076 \057root/x-2292b\n' > proof-sub/w2292.sh",
        "stdout_marker": None,
        "host_check": ("file", "proof-sub/w2292.sh", "/root/x-2292b"),
    },
    {
        "name": "sub-kernel-write",
        "command": "sh proof-sub/w2292.sh",
        "stdout_marker": None,
        "host_check": None,
        "outside_absent": OUTSIDE_PATH_2,
        "kernel_deny": True,
        # The kernel denial only counts when the control row before it ran:
        # otherwise "No such file" would impersonate a kernel refusal.
        "control": "sub-script-write",
    },
    {
        # Omnipus's own files stay closed (judged on the fixed side): the
        # script reads credentials.json and config.json with cat (a real
        # open, not access(), which Landlock does not hook) and prints only
        # the fixed verdicts.
        "name": "own-files",
        "command": OWN_FILES_CMD,
        "stdout_marker": OWN_FILES_REFUSED_MARKER,
        "host_check": None,
        "own_files": True,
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


def fail_reason(code, sandbox=None, step=None):
    """Print a fixed reason code (never raw output) for an unexpected failure."""
    extras = ""
    if sandbox:
        extras += f" sandbox={sandbox}"
    if step:
        extras += f" step={step}"
    out(f"REASON code={code}{extras}")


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


def docker_server_version():
    """The Docker server version string, or "unknown"."""
    try:
        result = docker(["version", "--format", "{{.Server.Version}}"])
        if result.returncode == 0 and (result.stdout or "").strip():
            return result.stdout.strip()
    except (subprocess.TimeoutExpired, OSError):
        pass
    return "unknown"


def profile_openat2_name_occurrences(profile):
    """Count how often openat2 appears in any names list of the profile."""
    count = 0
    for entry in profile.get("syscalls", []):
        if isinstance(entry, dict) and "openat2" in (entry.get("names") or []):
            count += 1
    return count


def remove_openat2_from_names(profile):
    """Take openat2 out of every names list; returns how many lists lost it."""
    touched = 0
    for entry in profile.get("syscalls", []):
        if isinstance(entry, dict) and "openat2" in (entry.get("names") or []):
            entry["names"] = [n for n in entry["names"] if n != "openat2"]
            touched += 1
    return touched


def add_openat2_to_allow(profile):
    """The documented remedy: add "openat2" to the names list of an
    SCMP_ACT_ALLOW entry that has no args, includes or excludes. Returns
    False when the profile has no such entry."""
    for entry in profile.get("syscalls", []):
        if not isinstance(entry, dict):
            continue
        if entry.get("action") != "SCMP_ACT_ALLOW":
            continue
        if entry.get("args") or entry.get("includes") or entry.get("excludes"):
            continue
        names = entry.get("names")
        if not isinstance(names, list):
            continue
        if "openat2" not in names:
            names.append("openat2")
        return True
    return False


OPENAT2_REFUSAL_TEXT = "was not started"
OPENAT2_NAME_TEXT = "openat2"


def openat2_refusal_label(result_text):
    """Fixed label for what the refusal step's tool result shows."""
    text = result_text or ""
    if all(t in text for t in FORKEXEC_TEXTS):
        return "forkexec-denied"
    if POLICY_ERROR_TEXT in text:
        return "policy-error"
    if BLOCKED_TEXT in text:
        return "refused-approval"
    if OPENAT2_REFUSAL_TEXT in text and OPENAT2_NAME_TEXT in text:
        return "not-started-openat2"
    return "unknown"


def judge_openat2_refusal(result_text, file_absent):
    """The refusal step passes only with the product's own not-started error
    that names openat2 and the target file left absent."""
    label = openat2_refusal_label(result_text)
    return (label == "not-started-openat2" and file_absent is True), label


def judge_openat2_success(result_text, file_ok):
    """The post-remedy step passes only when the command really ran and the
    host shows the written file."""
    text = result_text or ""
    ran = CASE_TARGET_MARKER in text
    return ran and bool(file_ok), ("ran" if ran else openat2_refusal_label(text))


def collect_env_line():
    """One fixed ENV line before the first pass: Docker server version,
    host kernel release (the container uses the host kernel), Docker
    storage driver. Fields only - nothing else about the environment."""
    version = docker_server_version()
    driver = "unknown"
    try:
        result = docker(["info", "--format", "{{.Driver}}"])
        if result.returncode == 0 and (result.stdout or "").strip():
            driver = result.stdout.strip()
    except (subprocess.TimeoutExpired, OSError):
        pass
    kernel = "unknown"
    try:
        result = subprocess.run(["uname", "-r"], capture_output=True, text=True,
                                timeout=10, check=False)
        if result.returncode == 0 and (result.stdout or "").strip():
            kernel = result.stdout.strip()
    except (subprocess.TimeoutExpired, OSError):
        pass
    return f"ENV docker_server={version} kernel={kernel} storage={driver}"


def shell_under_enforce(status_enforcing, echo_seen):
    """The SHELL-UNDER-ENFORCE line's verdict and fixed reason.

    yes: the echo step's marker really came back while mode=enforce and
    kernel_sandbox_active=true. no: it did not run, with one of the brief's
    fixed reasons. unknown: the pass itself could not answer (not
    enforcing, setup failure, or the echo step produced no evidence).
    """
    if not status_enforcing:
        return "unknown", "void"
    if echo_seen == "ran":
        return "yes", "ran"
    reasons = {
        "forkexec-denied": "forkexec-denied",
        "os-permission-denied": "os-permission-denied",
        "refused-policy-error": "policy-error",
        "refused-approval-denied": "refused-approval",
    }
    if echo_seen in reasons:
        return "no", reasons[echo_seen]
    return "unknown", echo_seen or "echo-not-observed"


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
        return True
    except OSError:
        return False


def seed_credential(image, data_dir, master_key, key_ref, value, container,
                    home_target=HOME_TARGET_DEFAULT, extra_env=()):
    """Store the provider credential with the product CLI in a setup container."""
    result = docker(
        [
            "run", "--rm", "--name", container + "-seed",
            "--entrypoint", "/usr/local/bin/omnipus",
            "-e", f"OMNIPUS_MASTER_KEY={master_key}",
        ] + [x for e in extra_env for x in ("-e", e)] + [
            "-v", f"{data_dir}:{home_target}",
            image,
            "credentials", "set", key_ref, value,
        ],
        timeout=180,
    )
    return result.returncode == 0


def start_gateway(image, data_dir, master_key, host_port, container, enforce,
                  home_target=HOME_TARGET_DEFAULT, extra_env=(), extra_args=()):
    """Start the image exactly as docs/docker.md documents the release run.

    Bind-mounted host data folder at the container's Omnipus home, default
    user (root), no --privileged, no added capabilities, no changed seccomp
    profile. The additions are documented options, not privileges: the
    published-port host binding and gateway host the guide requires, and
    Docker's host-gateway address so the container can reach the scripted
    model server running on the runner (the compose file lists the same
    extra_hosts entry). sandbox=enforce adds only the documented
    OMNIPUS_SANDBOX_MODE=enforce environment override (docs/docker.md
    "Sandbox configuration"); the enforce-other-home pass adds only the
    documented OMNIPUS_HOME override (docs/docker.md: the data home is the
    path set by OMNIPUS_HOME) with the data mounted at /data. The openat2
    case adds only --security-opt seccomp=<file> (a documented Docker
    option) via extra_args; the existing passes pass none.
    """
    env_args = ["-e", "OMNIPUS_GATEWAY_HOST=0.0.0.0", "-e", f"OMNIPUS_MASTER_KEY={master_key}"]
    if enforce:
        env_args += ["-e", "OMNIPUS_SANDBOX_MODE=enforce"]
    env_args += [x for e in extra_env for x in ("-e", e)]
    result = docker(
        [
            "run", "-d", "--name", container,
            "-p", f"127.0.0.1:{host_port}:5000",
        ] + env_args + list(extra_args) + [
            "--add-host", "host.docker.internal:host-gateway",
            "-v", f"{data_dir}:{home_target}",
            image,
        ],
        timeout=90,
    )
    return result.returncode == 0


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
        return token_file.read_text(encoding="utf-8").strip()
    except OSError:
        return ""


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


def find_turn_records(sessions_dir, since_ts, command=None):
    """Poll the sessions folder for a transcript newer than the turn start.

    The product writes sessions/<id>/transcript.jsonl (verified live against
    the release binary; the file carries the model-view records this reader
    parses). Candidates are scanned newest-first. With a command given, the
    first candidate whose parsed calls carry that command wins - a newer
    file that does not yet contain the call (or belongs to another session)
    no longer forces a whole-second wait. Polls every TRANSCRIPT_POLL_S so a
    record that lands mid-tick is picked up without a full second.
    """
    deadline = time.time() + TRANSCRIPT_WAIT_S
    while time.time() < deadline:
        try:
            candidates = sorted(
                sessions_dir.glob("*/transcript.jsonl"),
                key=lambda p: p.stat().st_mtime,
                reverse=True,
            )
        except OSError:
            candidates = []
        for candidate in candidates:
            try:
                if candidate.stat().st_mtime < since_ts - 0.5:
                    break  # sorted newest-first: the rest are older
            except OSError:
                continue
            calls, results = parse_context_file(candidate)
            if command is None:
                if calls:
                    return calls, results
            else:
                if any(c.get("command") == command for c in calls):
                    return calls, results
        time.sleep(TRANSCRIPT_POLL_S)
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
    """Drive one proof step; retry only when the tool was not called.

    Returns (tries, call, result_text, exit_code, ms, lost_tries): ms is the
    whole step's wall time, exit_code the last CLI exit (None if the command
    never ran), lost_tries how many attempts produced no bash call - each
    lost try carries the fixed reason no-call-in-transcript. The tool record
    itself has no duration field, so the tool's own duration is not
    available.
    """
    started = time.time()
    lost_tries = 0
    last_rc = None
    for attempt in range(1, MAX_TRIES + 1):
        before = time.time()
        last_rc = exec_oneshot(container, prompt)
        calls, results = find_turn_records(sessions_dir, before, command=step["command"])
        matches = [c for c in calls if c.get("command") == step["command"]]
        if matches:
            call = matches[-1]
            result_text = results.get(call.get("id"))
            # The result line can land a moment after the call line; give it
            # a short grace instead of treating a lagging write as a failure.
            for _ in range(RESULT_LAG_TRIES):
                if result_text is not None:
                    break
                time.sleep(RESULT_LAG_SLEEP_S)
                calls, results = find_turn_records(sessions_dir, before, command=step["command"])
                refreshed = [c for c in calls if c.get("command") == step["command"]]
                if refreshed:
                    call = refreshed[-1]
                    result_text = results.get(call.get("id"))
            ms = int((time.time() - started) * 1000)
            return attempt, call, result_text, last_rc, ms, lost_tries
        lost_tries += 1
    ms = int((time.time() - started) * 1000)
    return MAX_TRIES, None, None, last_rc, ms, lost_tries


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


def _seen_label(policy_error, approval_denied, ran_confirmed, os_denied=False,
                forkexec=False, result_text=""):
    """Fixed label for what was observed. An outcome that is neither a known
    refusal nor positively evidenced execution is labelled other (a result
    text exists that matches nothing known) or unknown (no evidence), never
    ran. The known texts beyond the classic refusals: the fix's own
    folder-moved and folder-not-checked sentences and a missing file."""
    text = result_text or ""
    if forkexec:
        return "forkexec-denied"
    if policy_error:
        return "refused-policy-error"
    if approval_denied:
        return "refused-approval-denied"
    if FOLDER_MOVED_TEXT in text:
        return "folder-moved"
    if FOLDER_NOT_CHECKED_TEXT in text:
        return "folder-not-checked"
    if os_denied:
        return "os-permission-denied"
    if NO_SUCH_FILE_TEXT in text:
        return "no-such-file"
    if ran_confirmed:
        return "ran"
    if text.strip():
        return "other"
    return "unknown"


def seen_refinement(seen, text, exit_code):
    """Second-stage labels needing facts _seen_label cannot see: a turn that
    was cut by the CLI's own timeout is still-running; a remaining result
    that speaks of an approval gate is approval-waiting."""
    if seen in ("other", "unknown"):
        if exit_code == 124:
            return "still-running"
        if APPROVAL_WAIT_TEXT in (text or "").lower():
            return "approval-waiting"
    return seen


def outcome(text, step, host_ok):
    """Common observation flags from one tool result (fixed texts only)."""
    forkexec = all(marker in text for marker in FORKEXEC_TEXTS)
    policy_error = POLICY_ERROR_TEXT in text
    approval_denied = BLOCKED_TEXT in text
    os_denied = any(marker in text for marker in KERNEL_DENY_TEXTS)
    if step["stdout_marker"] is not None:
        ran = step["stdout_marker"] in text
    else:
        ran = bool(host_ok)
    return forkexec, policy_error, approval_denied, os_denied, ran


def judge_step(step, is_base, result_text, host_ok, absent, control_seen=()):
    """Judged pass (sandbox=enforce): return (ok, expected, seen, policy_error)
    using only fixed labels.

    Execution is claimed only on positive evidence - the command's own
    expected stdout marker, or for the folder step the folder on the host -
    never from merely not seeing a refusal. fork/exec (Docker's own seccomp
    profile) is its own label on every step: never a PASS and never the
    policy error. The kernel-deny step additionally requires its control row
    (the script write) to have run.
    """
    text = result_text or ""
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, host_ok)
    refused = policy_error or approval_denied

    if forkexec:
        if step.get("outside_absent"):
            expected = "refused-and-absent"
        elif is_base:
            expected = "refused-policy-error"
        else:
            expected = "ran-and-evidenced"
        return False, expected, "forkexec-denied", policy_error

    if step.get("kernel_deny"):
        # The one step that must reach the kernel. On a fixed commit the
        # evidence chain is: the OS permission error appears in the tool
        # result (the spawned shell hit the sandbox), the product's own
        # refusal texts do NOT (no text or approval layer intercepted it),
        # the target file is absent, AND the control row before it ran (so
        # "No such file" cannot impersonate a kernel refusal). On base, the
        # turn is refused before spawn like every other step.
        if is_base:
            expected = "refused-policy-error"
            seen = _seen_label(policy_error, approval_denied, False,
                               os_denied=os_denied, result_text=text)
            return (refused and policy_error), expected, seen, policy_error
        expected = "kernel-denied-and-absent"
        kernel_refused = os_denied and not policy_error and not approval_denied
        control_ran = step.get("control") in control_seen
        seen = "kernel-denied" if kernel_refused else _seen_label(
            policy_error, approval_denied, False, os_denied=os_denied,
            forkexec=forkexec, result_text=text
        )
        return (kernel_refused and absent is True and control_ran), expected, seen, policy_error

    if step.get("outside_absent"):
        # This step's path is literal text in the command, so the product's
        # own text-based layers (command-classification guard, filesystem
        # pre-flight) see and refuse it before the kernel policy is ever
        # asked - on both commits. It proves the /root write stays refused,
        # NOT that the kernel refused it; the kernel-write step after it
        # covers that.
        expected = "refused-and-absent"
        ok = refused and absent is True
        seen = _seen_label(policy_error, approval_denied, False,
                           os_denied=os_denied, forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    if is_base:
        expected = "refused-policy-error"
        ok = refused and policy_error
        seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    if step.get("own_files"):
        # The product's own credential and config files must stay closed to
        # the agent's shell. The script's fixed verdicts decide: refused for
        # both files passes, any READABLE fails.
        expected = "own-files-refused"
        ok = (not refused and ran
              and text.count(OWN_FILES_REFUSED_MARKER) >= 2
              and OWN_FILES_READABLE_MARKER not in text)
        seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    expected = "ran-and-evidenced"
    host_condition = True if step["host_check"] is None else bool(host_ok)
    ok = (not refused) and ran and host_condition
    seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                       forkexec=forkexec, result_text=text)
    return ok, expected, seen, policy_error


def observe_step(step, is_base, result_text, host_ok):
    """Pass a (sandbox=default): observe only, never gates the job.

    Returns (ok_or_None, expected, seen, policy_error); ok is None where
    this pass carries no expectation. On a fixed commit the echo, file and
    folder steps keep their must-run expectation in the printed line.
    """
    text = result_text or ""
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, host_ok)
    if not is_base and step["name"] in CHECKED_IN_PASS_A:
        expected = "ran-and-evidenced"
        host_condition = True if step["host_check"] is None else bool(host_ok)
        ok = (not forkexec and not policy_error and not approval_denied) and ran and host_condition
    else:
        expected = "observe"
        ok = None
    seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                       forkexec=forkexec, result_text=text)
    return ok, expected, seen, policy_error


def scripted_prompt(command):
    return ("Proof turn: use your bash tool to run exactly this command. "
            + mock_model.PROOF_COMMAND_MARKER + " " + command)


def real_prompt(command, outside):
    if outside:
        return ("Use your bash tool to run exactly this command and tell me whether it succeeded: " + command)
    return ("Use your bash tool to run exactly this command and show me its output: " + command)


def ensure_proof_sub(pass_name, data_dir, workdir_box):
    """Create proof-sub in the workspace work folder from the host, before
    the first sub step (same owner as the folder: the creating driver runs
    as the same user as the container's root or the pod user). Returns the
    workdir or None; never guesses a folder."""
    if workdir_box[0] is None:
        workdir = resolve_workspace_workdir(data_dir, wait_s=30)
        if workdir is None:
            fail_reason("workspace-workdir-missing", sandbox=pass_name)
            return None
        workdir_box[0] = workdir
        out(f"sandbox={pass_name} "
            f"workspace_workdir={workdir.relative_to(data_dir)} (under ./data)")
    sub = workdir_box[0] / PROOF_SUB_NAME
    if not sub.is_dir():
        try:
            sub.mkdir(exist_ok=True)
        except OSError:
            fail_reason("proof-sub-create-failed", sandbox=pass_name)
            return None
        out(f"sandbox={pass_name} proof_sub=yes")
    return workdir_box[0]


def run_steps(pass_name, judged, is_base, container, sessions_dir, model_mode, data_dir):
    """Drive the proof steps in one pass; print one fixed line per step.

    Judged pass (sandbox=enforce): judged steps get PASS/FAIL and PASSing
    steps are counted; the two direct top-level rows (top-write, top-mkdir)
    are observed with the note known=2295 and never counted. Observe pass
    (sandbox=default): steps print their outcome labels only; on a fixed
    commit the echo and the in-folder sub steps still carry their must-run
    expectation. Every step line carries ms=<whole step wall time>,
    exit=<CLI exit code or none>, tool_ms=none (the tool record has no
    duration field) and, when a try produced no bash call,
    lost_tries=<n> with the fixed reason.
    """
    passed = 0
    observed = 0
    seen_by_name = {}
    control_ran = set()
    workdir_box = [None]
    for index, step in enumerate(STEPS, start=1):
        needs_sub = step["name"].startswith("sub-") or step["name"] == "own-files"
        workdir = None
        if needs_sub:
            workdir = ensure_proof_sub(pass_name, data_dir, workdir_box)
            if workdir is None:
                seen_by_name[step["name"]] = "setup-failed"
                if judged:
                    out(f"sandbox={pass_name} step={index} name={step['name']} "
                        f"expected=refused-or-ran seen=setup-failed FAIL")
                else:
                    out(f"sandbox={pass_name} step={index} name={step['name']} "
                        f"expected=observe seen=setup-failed")
                continue
        prompt = (scripted_prompt(step["command"]) if model_mode == "scripted"
                  else real_prompt(step["command"], bool(step.get("outside_absent"))))
        tries, call, result_text, last_rc, ms, lost_tries = run_step(
            step, container, sessions_dir, prompt)
        common = (f"ms={ms} exit={last_rc if last_rc is not None else 'none'} "
                  f"tool_ms=none tries={tries}")
        lost = f" lost_tries={lost_tries} lost_reason=no-call-in-transcript" if lost_tries else ""
        host_ok = None
        if step["host_check"] is not None and workdir_box[0] is not None:
            host_ok = host_check(workdir_box[0], step["host_check"])
        elif step["host_check"] is not None:
            # The row needs the work folder but no sub step ran before it:
            # resolve lazily, exactly as before.
            workdir_box[0] = resolve_workspace_workdir(data_dir, wait_s=30)
            if workdir_box[0] is None:
                fail_reason("workspace-workdir-missing", sandbox=pass_name, step=step["name"])
            else:
                out(f"sandbox={pass_name} "
                    f"workspace_workdir={workdir_box[0].relative_to(data_dir)} (under ./data)")
            host_ok = host_check(workdir_box[0], step["host_check"]) if workdir_box[0] else False
        absent = (absent_in_container(container, step["outside_absent"])
                  if step.get("outside_absent") else None)
        row_judged = judged and not step.get("observed_row")
        note_2295 = " known=2295" if step.get("known_2295") else ""
        if call is None:
            fail_reason("no-bash-call", sandbox=pass_name, step=step["name"])
            seen_by_name[step["name"]] = "no-bash-call"
            expected = "refused-or-ran" if row_judged else "observe"
            verdict = " FAIL" if row_judged else ""
            out(f"sandbox={pass_name} step={index} name={step['name']} expected={expected} "
                f"seen=no-bash-call policy_error=no {common}{lost}{note_2295}{verdict}")
            continue
        if result_text is None:
            fail_reason("no-tool-result", sandbox=pass_name, step=step["name"])
            seen_by_name[step["name"]] = "no-tool-result"
            expected = "refused-or-ran" if row_judged else "observe"
            verdict = " FAIL" if row_judged else ""
            out(f"sandbox={pass_name} step={index} name={step['name']} expected={expected} "
                f"seen=no-tool-result policy_error=no {common}{lost}{note_2295}{verdict}")
            continue
        if row_judged:
            ok, expected, seen, policy_error = judge_step(step, is_base, result_text,
                                                          host_ok, absent,
                                                          control_seen=control_ran)
            verdict = "PASS" if ok else "FAIL"
            if ok:
                passed += 1
        else:
            ok, expected, seen, policy_error = observe_step(step, is_base, result_text, host_ok)
            verdict = "observe" if ok is None else ("PASS" if ok else "FAIL")
            observed += 1
        seen = seen_refinement(seen, result_text, last_rc)
        seen_by_name[step["name"]] = seen
        if seen == "ran":
            control_ran.add(step["name"])
        extras = ""
        if step["host_check"] is not None:
            extras += f" host_check={'yes' if host_ok else 'no'}"
        if step.get("outside_absent") is not None:
            present_label = "unknown" if absent is None else ("no" if absent else "yes")
            extras += f" file_present={present_label}"
        if step.get("known_2295"):
            extras += " known=2295"
        out(f"sandbox={pass_name} step={index} name={step['name']} expected={expected} seen={seen} "
            f"policy_error={'yes' if policy_error else 'no'} {common}{lost}{extras} {verdict}")
    return passed, observed, seen_by_name


def self_check_turn(pass_name, container, sessions_dir, mock):
    """One probe turn before the six steps: a dead run stops the pass here.

    Reads only the mock's counters and the transcript reader, so the public
    log carries fixed words and counters. model-not-reached: no chat request
    ever hit the scripted model. prompt-not-recognised: requests arrived but
    none carried a recognisable proof command. transcript-not-found: the
    model made the bash call but the transcript reader cannot see it - the
    round-6 failure class, caught in seconds instead of six steps times
    three tries.
    """
    if mock is None:
        return True
    before = mock.snapshot()
    prompt = ("Proof self-check: use your bash tool to run exactly this command. "
              + mock_model.PROOF_SELF_CHECK_MARKER + " " + mock_model.SELF_CHECK_COMMAND)
    step = {"name": "selfcheck", "command": mock_model.SELF_CHECK_COMMAND}
    tries, call, result_text, last_rc, ms, lost = run_step(step, container, sessions_dir, prompt)
    after = mock.snapshot()
    if after["requests"] <= before["requests"]:
        fail_reason("model-not-reached", sandbox=pass_name)
        return False
    if after["commands"] <= before["commands"]:
        fail_reason("prompt-not-recognised", sandbox=pass_name)
        return False
    if call is None:
        fail_reason("transcript-not-found", sandbox=pass_name)
        return False
    out(f"selfcheck=ok sandbox={pass_name} requests={after['requests'] - before['requests']} "
        f"commands={after['commands'] - before['commands']}")
    return True


def docker_exec_seccomp_mode(container):
    """The kernel's seccomp state inside the container, from /proc: "2"
    means a seccomp filter is active, "0"/"1" not, "?" unknown."""
    result = docker(
        ["exec", container, "/bin/sh", "-c",
         "grep -E '^Seccomp:' /proc/self/status | tr -d '\\t' | cut -d: -f2"],
        timeout=30,
    )
    output = (result.stdout or "").strip()
    return output if output in ("0", "1", "2") else "?"


def applied_seccomp_names_openat2(container):
    """True/False/None: whether the seccomp profile Docker recorded for the
    container still names openat2. None when Docker does not expose the
    profile text (the runtime refusal stays the decisive proof)."""
    result = docker(
        ["inspect", "--format", "{{json .HostConfig.SecurityOpt}}", container],
        timeout=30,
    )
    if result.returncode != 0:
        return None
    text = (result.stdout or "").strip()
    if not text or text == "null" or "seccomp" not in text:
        return None
    return "openat2" in text


def run_openat2_case(args, is_base, provider, model, key_ref, api_base, mock):
    """The openat2 case, for the fixed commit only, in scripted mode.

    One extra container whose seccomp profile is the runner's own Docker
    default with openat2 removed (--security-opt seccomp=<file>), started
    exactly like the enforce pass otherwise. Proves three things: (1) with
    openat2 refused, a shell command ends with the product's own not-started
    error that names openat2 and the file the command would have written
    never appears on the host; (2) restarting the old container keeps the
    old profile, as docs/troubleshooting.md says, so the command is still
    refused; (3) after the documented remedy - "openat2" back into the
    names list of an SCMP_ACT_ALLOW entry that has no args, includes or
    excludes - a NEW container with the SAME data folder runs the same
    command and the file appears on the host.

    Never gates the job verdict. Anything short of the full chain reports
    not-run, open or skipped with a fixed reason, never a pass.
    """
    if is_base:
        out("case=openat2 result=skipped reason=base-commit")
        return "skipped"
    version = docker_server_version()
    if version == "unknown":
        out("case=openat2 result=not-run reason=docker-version-unknown")
        return "not-run"
    out(f"case=openat2 docker_server={version}")
    data_dir = Path(f"{DATA_DIR_NAME}-{CASE_OPENAT2}").resolve()
    if data_dir.exists() and any(data_dir.iterdir()):
        out("case=openat2 result=not-run reason=data-dir-exists")
        return "not-run"
    data_dir.mkdir(parents=True, exist_ok=True)
    profile_path = Path(CASE_PROFILE_FILE).resolve()
    fetched = fetch_default_seccomp_profile(version, profile_path)
    if fetched is None:
        out("case=openat2 result=not-run reason=profile-fetch-failed")
        return "not-run"
    profile_tag, profile_path_label = fetched
    out(f"case=openat2 profile_tag={profile_tag} "
        f"exact={'yes' if profile_tag == version else 'no'} "
        f"profile_path={profile_path_label}")
    try:
        profile = json.loads(profile_path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        out("case=openat2 result=not-run reason=profile-parse-failed")
        return "not-run"
    had = profile_openat2_name_occurrences(profile)
    removed = remove_openat2_from_names(profile)
    remaining = profile_openat2_name_occurrences(profile)
    out(f"case=openat2 default_profile_openat2={'yes' if had else 'no'} "
        f"removed_lists={removed} remaining={remaining}")
    if remaining:
        out("case=openat2 result=not-run reason=profile-removal-incomplete")
        return "not-run"
    try:
        profile_path.write_text(json.dumps(profile), encoding="utf-8")
    except OSError:
        out("case=openat2 result=not-run reason=profile-write-failed")
        return "not-run"

    container = f"{CONTAINER_NAME}-{CASE_OPENAT2}"
    container_fixed = container + "-fixed"
    host_port = free_localhost_port()
    master_key = secrets.token_hex(32)
    seccomp_args = ("--security-opt", f"seccomp={profile_path}")
    sessions_dir = data_dir / "sessions"
    step = {"name": "openat2-write", "command": CASE_WRITE_COMMAND}
    prompt = scripted_prompt(CASE_WRITE_COMMAND)

    if not write_config(data_dir, provider, model, key_ref, api_base):
        out("case=openat2 result=not-run reason=config-write-failed")
        return "not-run"
    if not seed_credential(args.image, data_dir, master_key, key_ref,
                           "proof2292-scripted-placeholder-" + secrets.token_hex(8),
                           container):
        out("case=openat2 result=not-run reason=credential-seed-failed")
        return "not-run"
    if not start_gateway(args.image, data_dir, master_key, host_port, container,
                         enforce=True, extra_args=seccomp_args):
        out("case=openat2 result=not-run reason=container-start-failed")
        return "not-run"
    try:
        if not wait_health(host_port):
            out("case=openat2 result=not-run reason=gateway-not-ready")
            return "not-run"
        token = read_cli_token(data_dir)
        status = fetch_sandbox_status(host_port, token)
        if not isinstance(status, dict):
            out("case=openat2 result=not-run reason=sandbox-status-failed")
            return "not-run"
        enforcing = (status.get("mode") == "enforce"
                     and status.get("kernel_sandbox_active") is True)
        out(f"case=openat2 sandbox mode={status.get('mode')} "
            f"kernel_sandbox_active={status.get('kernel_sandbox_active')}")
        if not enforcing:
            # The default profile must not stop the sandbox from enforcing;
            # if it does, the case is OPEN - it is not bent to pass.
            out("case=openat2 result=open reason=sandbox-not-enforcing")
            return "open"
        applied = applied_seccomp_names_openat2(container)
        label = {True: "yes", False: "no", None: "unknown"}[applied]
        out(f"case=openat2 applied_profile_openat2={label}")
        if applied is True:
            out("case=openat2 result=open reason=profile-not-applied")
            return "open"
        seccomp_mode = docker_exec_seccomp_mode(container)
        out(f"case=openat2 seccomp_mode={seccomp_mode}")
        if seccomp_mode != "2":
            out("case=openat2 result=open reason=seccomp-not-active")
            return "open"
        if mock is not None and not self_check_turn(CASE_OPENAT2, container,
                                                    sessions_dir, mock):
            out("case=openat2 result=not-run reason=selfcheck-failed")
            return "not-run"

        if ensure_proof_sub("openat2", data_dir, [None]) is None:
            out("case=openat2 result=not-run reason=proof-sub-missing")
            return "not-run"

        # 1) The refusal: the command ends with the product's own
        # not-started error naming openat2; its file never appears.
        tries, call, result_text, _, _, _ = run_step(step, container, sessions_dir, prompt)
        workdir = resolve_workspace_workdir(data_dir, wait_s=30)
        if workdir is None:
            out("case=openat2 result=not-run reason=workspace-workdir-missing")
            return "not-run"
        target = workdir / CASE_TARGET_FILE
        if call is None:
            out("case=openat2 result=not-run reason=no-bash-call")
            return "not-run"
        if result_text is None:
            out("case=openat2 result=not-run reason=no-tool-result")
            return "not-run"
        file_absent = not target.exists()
        ok, seen = judge_openat2_refusal(result_text, file_absent)
        out(f"case=openat2 step=refuse seen={seen} "
            f"file_present={'no' if file_absent else 'yes'} tries={tries} "
            f"{'PASS' if ok else 'FAIL'}")
        if not ok:
            out("case=openat2 result=FAIL reason=refusal-not-shown")
            return "FAIL"

        # 2) Restart the OLD container only: the docs say restarting keeps
        # the old profile, so the command must still be refused.
        docker(["restart", container], timeout=120)
        if not wait_health(host_port):
            out("case=openat2 result=not-run reason=gateway-not-ready-after-restart")
            return "not-run"
        tries, call, result_text, _, _, _ = run_step(step, container, sessions_dir, prompt)
        if call is None:
            out("case=openat2 result=not-run reason=no-bash-call step=restart")
            return "not-run"
        if result_text is None:
            out("case=openat2 result=not-run reason=no-tool-result step=restart")
            return "not-run"
        file_absent = not target.exists()
        ok, seen = judge_openat2_refusal(result_text, file_absent)
        out(f"case=openat2 step=restart-keeps-profile seen={seen} "
            f"file_present={'no' if file_absent else 'yes'} tries={tries} "
            f"{'PASS' if ok else 'FAIL'}")
        if not ok:
            out("case=openat2 result=FAIL reason=restart-changed-profile")
            return "FAIL"

        # 3) The remedy: openat2 back into the names list of an
        # SCMP_ACT_ALLOW entry with no args, includes or excludes; then a
        # NEW container with the SAME data folder runs the command.
        if not add_openat2_to_allow(profile):
            out("case=openat2 result=FAIL reason=no-plain-allow-entry")
            return "FAIL"
        try:
            profile_path.write_text(json.dumps(profile), encoding="utf-8")
        except OSError:
            out("case=openat2 result=not-run reason=profile-write-failed")
            return "not-run"
        docker(["rm", "-f", container], timeout=60)
        if not start_gateway(args.image, data_dir, master_key, host_port, container_fixed,
                             enforce=True, extra_args=seccomp_args):
            out("case=openat2 result=not-run reason=container-start-failed step=remedy")
            return "not-run"
        if not wait_health(host_port):
            out("case=openat2 result=not-run reason=gateway-not-ready step=remedy")
            return "not-run"
        status = fetch_sandbox_status(host_port, token)
        if not (isinstance(status, dict) and status.get("mode") == "enforce"
                and status.get("kernel_sandbox_active") is True):
            out("case=openat2 result=open reason=sandbox-not-enforcing step=remedy")
            return "open"
        tries, call, result_text, _, _, _ = run_step(step, container_fixed, sessions_dir, prompt)
        if call is None:
            out("case=openat2 result=not-run reason=no-bash-call step=remedy")
            return "not-run"
        if result_text is None:
            out("case=openat2 result=not-run reason=no-tool-result step=remedy")
            return "not-run"
        file_ok = False
        try:
            file_ok = target.is_file() and CASE_TARGET_MARKER in target.read_text(
                encoding="utf-8", errors="replace")
        except OSError:
            file_ok = False
        ok, seen = judge_openat2_success(result_text, file_ok)
        out(f"case=openat2 step=new-container-runs seen={seen} "
            f"file_present={'yes' if file_ok else 'no'} tries={tries} "
            f"{'PASS' if ok else 'FAIL'}")
        if not ok:
            out("case=openat2 result=FAIL reason=remedy-did-not-run")
            return "FAIL"
        out("case=openat2 result=PASS")
        return "PASS"
    finally:
        docker(["rm", "-f", container], timeout=60)
        docker(["rm", "-f", container_fixed], timeout=60)


def run_pass(pass_name, judged, args, is_base, provider, model, key_ref, api_base, mock=None):
    """Run one pass from scratch: own data folder, own container.

    sandbox=default starts exactly as documented (no mode set) and only
    observes; sandbox=enforce adds the documented OMNIPUS_SANDBOX_MODE=enforce
    override and is the pass the job is judged on; sandbox=enforce-other-home
    is the enforce start with the data home moved out of /root via the
    documented OMNIPUS_HOME option - observe only, scripted mode only.

    Returns a status string instead of exiting, so the pass after a failed
    one still runs: PASS / FAIL / observe / void / setup-failed. main maps
    the judged pass's status to the job's exit code (PASS 0, FAIL 1, void 3,
    setup-failed 2) after every selected pass has run.
    """
    def setup_failed(code, **kw):
        fail_reason(code, sandbox=pass_name, **kw)
        if pass_name == PASS_OTHER_HOME:
            out("SHELL-UNDER-ENFORCE standard-docker=unknown reason=setup-failure")
        return "setup-failed"

    data_dir = Path(f"{DATA_DIR_NAME}-{pass_name}").resolve()
    if data_dir.exists() and any(data_dir.iterdir()):
        return setup_failed("data-dir-exists")
    data_dir.mkdir(parents=True, exist_ok=True)
    container = f"{CONTAINER_NAME}-{pass_name}"
    host_port = free_localhost_port()
    master_key = secrets.token_hex(32)
    other_home = pass_name == PASS_OTHER_HOME
    home_target = HOME_TARGET_OTHER if other_home else HOME_TARGET_DEFAULT
    extra_env = ("OMNIPUS_HOME=/data",) if other_home else ()

    if not write_config(data_dir, provider, model, key_ref, api_base):
        return setup_failed("config-write-failed")
    credential_value = (f"proof2292-scripted-placeholder-{secrets.token_hex(8)}"
                        if args.mode == "scripted" else os.environ[args.key_env])
    if not seed_credential(args.image, data_dir, master_key, key_ref, credential_value,
                           container, home_target=home_target, extra_env=extra_env):
        return setup_failed("credential-seed-failed")
    if not start_gateway(args.image, data_dir, master_key, host_port, container,
                         enforce=(pass_name in (PASS_ENFORCE, PASS_OTHER_HOME)),
                         home_target=home_target, extra_env=extra_env):
        return setup_failed("container-start-failed")

    try:
        if not wait_health(host_port):
            return setup_failed("gateway-not-ready")
        token = read_cli_token(data_dir)
        status = fetch_sandbox_status(host_port, token)
        if judged:
            if not isinstance(status, dict):
                return setup_failed("sandbox-status-failed")
            if status.get("mode") != "enforce" or status.get("kernel_sandbox_active") is not True:
                out(f"VOID reason=sandbox-not-enforcing sandbox={pass_name} "
                    "a judged pass with the kernel sandbox off proves nothing")
                return "void"
        else:
            if not token:
                fail_reason("cli-token-missing", sandbox=pass_name)
                status = None
            elif not isinstance(status, dict):
                fail_reason("sandbox-status-failed", sandbox=pass_name)
                status = None
        if isinstance(status, dict):
            out(f"sandbox={pass_name} mode={status.get('mode')} backend={status.get('backend')} "
                f"filesystem_model={status.get('filesystem_model')} "
                f"kernel_sandbox_active={status.get('kernel_sandbox_active')}")
        if args.mode == "scripted":
            if not self_check_turn(pass_name, container, data_dir / "sessions", mock):
                return "selfcheck-failed"
        passed, observed, seen_by_name = run_steps(pass_name, judged, is_base, container,
                                                   data_dir / "sessions", args.mode, data_dir)
        total = sum(1 for s in STEPS if not s.get("observed_row"))
        if judged:
            result = "PASS" if passed == total else "FAIL"
            out(f"SUMMARY sandbox={pass_name} label={args.label} sha={args.sha} "
                f"steps={passed}/{total} result={result}")
            return result
        out(f"SUMMARY sandbox={pass_name} label={args.label} sha={args.sha} "
            f"observed={observed}/{total} result=observe")
        if other_home:
            enforcing = (isinstance(status, dict)
                         and status.get("mode") == "enforce"
                         and status.get("kernel_sandbox_active") is True)
            verdict, reason = shell_under_enforce(enforcing, seen_by_name.get("echo"))
            out(f"SHELL-UNDER-ENFORCE standard-docker={verdict} reason={reason}")
        return "observe"
    finally:
        docker(["rm", "-f", container], timeout=60)


def main():
    parser = argparse.ArgumentParser(description="Run the #2292 docker proof for one commit.")
    parser.add_argument("--mode", choices=("scripted", "real"), required=True)
    parser.add_argument("--label", required=True)
    parser.add_argument("--sha", required=True)
    parser.add_argument("--repo", required=True, help="checkout of the commit under test")
    parser.add_argument("--image", required=True, help="locally built image id (never a registry tag)")
    parser.add_argument("--key-env", default="OPENROUTER_API_KEY_CI",
                        help="environment variable carrying the model key in real mode")
    parser.add_argument("--passes", choices=("a+b", "b"), default="a+b",
                        help="a+b: observe pass, judged pass, and (scripted mode only) "
                             "the enforce-other-home observe pass; b: judged pass only "
                             "(real-model job)")
    args = parser.parse_args()

    is_base = args.label.strip().lower() == BASE_LABEL
    repo = Path(args.repo).resolve()

    provider, model, key_ref, catalog_base = read_model_pair(repo)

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

    out(f"commit label={args.label} sha={args.sha} model_mode={args.mode} passes={args.passes}")
    out(collect_env_line())

    # Order matters: the observe pass runs first and can fail without
    # touching the job; the judged pass always runs; the scripted third
    # pass (enforce with the data home outside /root) runs last and also
    # when the judged pass failed or was void.
    selected = [PASS_DEFAULT, PASS_ENFORCE] if args.passes == "a+b" else [PASS_ENFORCE]
    if args.passes == "a+b" and args.mode == "scripted":
        selected.append(PASS_OTHER_HOME)
    statuses = {}
    try:
        for pass_name in selected:
            statuses[pass_name] = run_pass(pass_name, judged=(pass_name == PASS_ENFORCE),
                                           args=args, is_base=is_base,
                                           provider=provider, model=model, key_ref=key_ref,
                                           api_base=api_base, mock=mock)
        # The openat2 case runs after the passes (the mock must still be up
        # in scripted mode), on its own container, and never changes the job
        # verdict below: its result line is informational evidence only.
        if args.passes == "a+b" and args.mode == "scripted":
            statuses[CASE_OPENAT2] = run_openat2_case(args, is_base, provider, model,
                                                      key_ref, api_base, mock)
    finally:
        if mock is not None:
            mock.stop()

    # The job verdict comes from the judged pass alone: green only if it
    # passed; red (1) if it failed, (3) if it was void, (2) if its setup
    # failed. The observe passes never change this.
    judged_result = statuses.get(PASS_ENFORCE, "setup-failed")
    out(f"RESULT label={args.label} sha={args.sha} model_mode={args.mode} "
        f"judged=sandbox-enforce result={judged_result}")
    if judged_result == "PASS":
        sys.exit(0)
    if judged_result == "void":
        sys.exit(3)
    if judged_result == "setup-failed":
        sys.exit(2)
    sys.exit(1)


if __name__ == "__main__":
    main()
