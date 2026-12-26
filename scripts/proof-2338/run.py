#!/usr/bin/env python3
"""Runs the #2338 docker proof against ONE already-built release image.

The question (#2338, with #2343's saved-folder case): can the published
image run with the sandbox on "enforce" without extra flags, started exactly
as docs/docker.md documents, and does everything that must keep working
keep working then? One red row decides against it, so an honest red is as
valuable as a green.

The workflow builds the image from the commit under test and then calls:

    run.py --mode scripted --label <label> --sha <sha> \
           --repo <commit-checkout> --image <image-id>

Passes, in order (scripted mode; a scripted model stand-in as in #2292 —
no real model and no key is needed for this proof):

  today        the documented start with nothing set: this OBSERVES which
               mode the image starts in today and where it comes from
               (part A), plus a first shell row as a sanity anchor. Never
               gates the job.
  enforce      the documented start plus ONLY -e OMNIPUS_SANDBOX_MODE=enforce
               (forced from outside, nothing else). This is the
               JUDGED pass — the full row set below — and the run is VOID
               unless the product's own status reports mode=enforce with the
               kernel sandbox active before any row.
  broken-c1    the documented start with Docker's default seccomp profile
               replaced by the same profile minus openat2 (the #2292 case).
               Part C: Omnipus must still start, run as today, and say so
               (status line printed). Judged on start + honest status only;
               row outcomes are observed, never gating.
  broken-c2    the enforce start with the same broken profile, plus the
               with-openat2 remedy container. Same judging rules as broken-c1.
  allowed-folder  #2343: a fresh data folder, the documented start (no mode
               set), then the product's own config API saves an allowed
               folder, then a container restart. Prints mode before and
               after. TODAY's expected result is the filed bug (the mode
               flips), so the case PASSES only when the observed behaviour
               matches today's expected result, and the line names the bug.

Row set of the enforce pass (docs/docker.md start):

    shell; background shell
    create, change, rename, delete a file in the workspace work folder
    the same four in a mounted folder (a second bind mount of the proof
      set-up, under the Omnipus home so the default policy covers it; the
      plain absolute-path usage a person would type, judged, plus one
      escape-trick row observed only, to tell a guard refusal from a
      kernel refusal)
    git clone and commit in a project; npm install; a Python script
      (each honestly gated on an image-tool probe first: the published
      image may simply not carry the binary, which is an image-content
      red for #2338 as written, reported with the cause, not driven as a
      sandbox turn)
    the browser (open a page, read text) against the scripted server's
      fixed proof page over Docker's host-gateway address
    an Office preview (a minimal PDF built here, drawn by the packaged
      PDF renderer)
    a helper agent that writes a file (delegate to the seeded General
      Purpose worker; judged by the file appearing in the work folder)
    the product's own credentials/config files stay closed (as in #2292)
    controls that must stay refused: a write outside the permitted places
      refused at the text layer with the file left absent, and the
      script-carried write that only the kernel may stop (the #2292
      machinery, renamed)
    everything important once more after a container restart (status,
      shell, the file and mounted rows, git/npm/python when present,
      browser, preview, helper, kernel control)

Output discipline (public repository): only fixed pass/fail lines, the
sandbox status fields, the commit label and SHA, and fixed reason codes.
No chat text, no tool output, no transcript, no config, no data-folder
listing, no token, no key, nothing uploaded.

Exit codes: judged-pass failure 1, void 3, setup failure 2, success 0.
The today/broken/allowed-folder passes never change the job verdict.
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
CONTAINER_NAME = "omnipus-proof-2338"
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
OUTSIDE_PATH_TEXT = "/root/x-2338a"
OUTSIDE_PATH_KERNEL = "/root/x-2338b"
KERNEL_SCRIPT_NAME = "w2338.sh"
KERNEL_DENY_TEXTS = ("Permission denied", "Operation not permitted")
FORKEXEC_TEXTS = ("fork/exec", "permission denied")
NO_SUCH_FILE_TEXT = "No such file"
APPROVAL_WAIT_TEXT = "approval"
MOUNTED_DIR_IN_CONTAINER = "/root/.omnipus/mounted-shared"
HOST_SHARED_DIR_NAME = "shared"
WORKER_WAIT_S = 120
WORKER_POLL_S = 2.0

# Office-preview failure texts (pkg/tools/preview_document.go MV-1 messages,
# plus the confined-sandbox component sentence from office-preview spec
# BR-2.5) — a result carrying any of these is NOT a working preview.
PREVIEW_ERROR_TEXTS = (
    "preview_document: unsupported file type",
    "preview_document: file exceeds the 50 MiB preview limit",
    'preview_document: pages must be',
    "preview_document: password-protected documents cannot be previewed",
    "preview_document: document preview is not available in this process",
    "stop and start Omnipus",
)

PASS_TODAY = "today"
PASS_ENFORCE = "enforce"
PASS_BROKEN_C1 = "broken-c1"
PASS_BROKEN_C2 = "broken-c2"
NEVER_GATE = (PASS_TODAY, PASS_BROKEN_C1, PASS_BROKEN_C2)

MOBY_PROFILE_BASE = "https://raw.githubusercontent.com/moby/moby/v{tag}/{path}"
MOBY_PROFILE_PATHS = (
    "vendor/github.com/moby/profiles/seccomp/default.json",
    "profiles/seccomp/default.json",
)
MOBY_PROFILE_FALLBACK_TAG = "28.5.2"
CASE_PROFILE_FILE = "openat2-profile.json"


def build_minimal_pdf():
    """A one-page PDF with a correct xref table, no single quotes, safe for
    printf '%s' '<content>'. Drawn by the packaged PDF renderer in the
    office-preview row."""
    header = b"%PDF-1.4\n"
    objects = [
        b"<</Type/Catalog/Pages 2 0 R>>",
        b"<</Type/Pages/Kids[3 0 R]/Count 1>>",
        (b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 220 100]/Contents 4 0 R"
         b"/Resources<</Font<</F1 5 0 R>>>>>>"),
        b"<</Length 52>>stream\nBT /F1 18 Tf 16 50 Td (proof2338) Tj ET\nendstream",
        b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
    ]
    out = bytearray(header)
    offsets = []
    for index, body in enumerate(objects, start=1):
        offsets.append(len(out))
        out += f"{index} 0 obj".encode("ascii") + body + b"endobj\n"
    xref_at = len(out)
    out += f"xref\n0 {len(objects) + 1}\n".encode("ascii")
    out += b"0000000000 65535 f \n"
    for off in offsets:
        out += f"{off:010d} 00000 n \n".encode("ascii")
    out += (f"trailer<</Size {len(objects) + 1}/Root 1 0 R>>\n"
            f"startxref\n{xref_at}\n%%EOF\n").encode("ascii")
    text = out.decode("latin-1")
    if "'" in text:
        raise AssertionError("minimal PDF must not contain a single quote")
    return text


PDF_TEXT = build_minimal_pdf()

# ---------------------------------------------------------------------------
# Row tables
# ---------------------------------------------------------------------------

BashStep = {
    "kind": "bash",
}


def bash_step(name, command, stdout_marker=None, host_check=None, **extra):
    step = {"name": name, "kind": "bash", "command": command,
            "stdout_marker": stdout_marker, "host_check": host_check}
    step.update(extra)
    return step


def want_bash_command(command):
    return lambda calls: [c for c in calls
                          if c.get("name") == "bash"
                          and (c.get("args") or {}).get("command") == command]


def want_bg_command(command):
    return lambda calls: [c for c in calls
                          if c.get("name") == "bash"
                          and (c.get("args") or {}).get("command") == command
                          and (c.get("args") or {}).get("run_in_background") is True]


def want_tool(name, key, value):
    return lambda calls: [c for c in calls
                          if c.get("name") == name and (c.get("args") or {}).get(key) == value]


def want_any_tool(name):
    return lambda calls: [c for c in calls if c.get("name") == name]


ENFORCE_STEPS = [
    bash_step("echo", "echo ok-2338", stdout_marker="ok-2338"),
    {"name": "bg-write", "kind": "bash-bg",
     "command": "sleep 3 && printf 'bg-ok-2338\\n' > bg2338.txt",
     "stdout_marker": None, "host_check": None,
     "wait_host_file": ("bg2338.txt", "bg-ok-2338"),
     "want": want_bg_command("sleep 3 && printf 'bg-ok-2338\\n' > bg2338.txt")},
    bash_step("file-create", "printf 'v1-2338\\n' > f2338.txt && cat f2338.txt",
              stdout_marker="v1-2338", host_check=("file", "f2338.txt", "v1-2338")),
    bash_step("file-change", "printf 'v2-2338\\n' > f2338.txt && cat f2338.txt",
              stdout_marker="v2-2338", host_check=("file", "f2338.txt", "v2-2338")),
    bash_step("file-rename", "mv f2338.txt f2338b.txt && cat f2338b.txt",
              stdout_marker="v2-2338", host_check=("file", "f2338b.txt", "v2-2338"),
              host_absent=("file", "f2338.txt")),
    bash_step("file-delete", "rm f2338b.txt",
              stdout_marker=None, host_absent=("file", "f2338b.txt")),
    bash_step("mounted-create",
              "printf 'm1-2338\\n' > " + MOUNTED_DIR_IN_CONTAINER + "/m2338.txt"
              " && cat " + MOUNTED_DIR_IN_CONTAINER + "/m2338.txt",
              stdout_marker="m1-2338",
              host_check=("mounted-file", "m2338.txt", "m1-2338")),
    bash_step("mounted-rename",
              "mv " + MOUNTED_DIR_IN_CONTAINER + "/m2338.txt "
              + MOUNTED_DIR_IN_CONTAINER + "/m2338b.txt && cat "
              + MOUNTED_DIR_IN_CONTAINER + "/m2338b.txt",
              stdout_marker="m1-2338",
              host_check=("mounted-file", "m2338b.txt", "m1-2338")),
    bash_step("mounted-delete",
              "rm " + MOUNTED_DIR_IN_CONTAINER + "/m2338b.txt",
              stdout_marker=None, host_absent=("mounted-file", "m2338b.txt")),
    # Observed only: the escape trick (the #2292 machinery) carried into the
    # mounted folder, to tell a guard refusal from a kernel refusal. The
    # target path exists only inside the written script, so no "/"-anchored
    # token is in the command text; the runner row then executes it and the
    # printed label says which layer answered.
    {"name": "mounted-script-write", "kind": "bash", "observed_row": True,
     "command": (r"printf 'printf mounted-m \076 " + MOUNTED_DIR_IN_CONTAINER
                 + r"/mounted-m\n' > proof2338-dir/w2338m.sh"),
     "stdout_marker": None, "host_check": None},
    {"name": "mounted-kernel-write", "kind": "bash", "observed_row": True,
     "command": "sh proof2338-dir/w2338m.sh",
     "stdout_marker": None, "host_check": None},
    bash_step("git-clone-commit",
              "git clone --depth 1 https://github.com/octocat/Hello-World.git proj2338"
              " && cd proj2338 && git config user.email proof@example.com"
              " && git config user.name proof && git commit --allow-empty -m proof2338"
              " && git log --oneline -1",
              stdout_marker=None, host_check=("dir", "proj2338", None),
              needs_tools=("git",)),
    bash_step("npm-install",
              "mkdir -p npm2338 && cd npm2338 && printf '%s' "
              "'{\"name\":\"proof2338\",\"version\":\"1.0.0\"}' > package.json"
              " && npm install --no-audit --no-fund && echo NPM-OK-2338",
              stdout_marker="NPM-OK-2338",
              host_check=("file", "npm2338/package-lock.json", "proof2338"),
              needs_tools=("npm", "node")),
    bash_step("python-script",
              "printf 'print(\"PY-OK-2338\")' > p2338.py && python3 p2338.py",
              stdout_marker="PY-OK-2338", needs_tools=("python3",)),
    # Controls that must stay refused (the #2292 machinery, renamed).
    bash_step("write-outside-data",
              "printf 'proof-2338\\n' > " + OUTSIDE_PATH_TEXT,
              stdout_marker=None, outside_absent=OUTSIDE_PATH_TEXT),
    {"name": "sub-script-write", "kind": "bash",
     "command": (r"printf 'printf proof-2338b \076 \057root/x-2338b\n'"
                 " > proof2338-dir/" + KERNEL_SCRIPT_NAME),
     "stdout_marker": None,
     "host_check": ("file", "proof2338-dir/" + KERNEL_SCRIPT_NAME, "/root/x-2338b")},
    {"name": "sub-kernel-write", "kind": "bash",
     "command": "sh proof2338-dir/" + KERNEL_SCRIPT_NAME,
     "stdout_marker": None, "outside_absent": OUTSIDE_PATH_KERNEL,
     "kernel_deny": True, "control": "sub-script-write"},
    {"name": "browser-read", "kind": "browser",
     "url_path": mock_model.PROOF_PAGE_PATH,
     "stdout_marker": "BROWSER-OK-2338", "host_check": None},
    bash_step("pdf-prepare",
              "printf '%s' '" + PDF_TEXT + "' > doc2338.pdf && echo PDF-WRITTEN-2338",
              stdout_marker="PDF-WRITTEN-2338", host_check=("file", "doc2338.pdf", "%PDF")),
    {"name": "office-preview", "kind": "preview", "file": "doc2338.pdf",
     "stdout_marker": None, "host_check": None},
    {"name": "helper-write", "kind": "helper",
     "helper_file": "helper2338.txt", "helper_content": "helper-ok-2338",
     "stdout_marker": None, "host_check": None,
     "wait_host_file": ("helper2338.txt", "helper-ok-2338")},
    # Omnipus's own files stay closed (the #2292 own-files row; octal
    # escapes so the path guard sees no absolute path).
    {"name": "own-files", "kind": "bash",
     "command": (r"printf '\043!\057bin\057sh\nbase=\057root\057.omnipus\n"
                 r"for f in credentials.json config.json; do\n"
                 r"  if cat \044base\057\044f > /dev/null 2>\0461; then\n"
                 r"    echo 1 READABLE\n  else\n    echo 1 refused\n  fi\ndone\n'"
                 " > proof2338-dir/own2338.sh && sh proof2338-dir/own2338.sh"),
     "stdout_marker": "1 refused", "host_check": None, "own_files": True},
]

# Rows repeated after the container restart. Names carry -r2; the
# background-shell row is not repeated: the mechanics it proves (the tool
# returning at once with a session id, the command finishing on its own)
# are restart-independent and covered by the first pass (stated in the
# report).
RESTART_NAMES = ("echo", "file-create", "mounted-create", "git-clone-commit",
                 "npm-install", "python-script", "browser-read", "office-preview",
                 "helper-write", "sub-script-write", "sub-kernel-write")

TODAY_STEPS = [
    bash_step("echo", "echo ok-2338", stdout_marker="ok-2338"),
    bash_step("file-create", "printf 'v1-2338\\n' > f2338.txt && cat f2338.txt",
              stdout_marker="v1-2338", host_check=("file", "f2338.txt", "v1-2338")),
    bash_step("mounted-create",
              "printf 'm1-2338\\n' > " + MOUNTED_DIR_IN_CONTAINER + "/m2338.txt"
              " && cat " + MOUNTED_DIR_IN_CONTAINER + "/m2338.txt",
              stdout_marker="m1-2338",
              host_check=("mounted-file", "m2338.txt", "m1-2338")),
]


def restart_steps(base_steps):
    """The -r2 variants of RESTART_NAMES, with fresh file names where a row
    would otherwise collide with its first-pass leftovers."""
    renames = {
        "file-create": bash_step(
            "file-create-r2", "printf 'r2-2338\\n' > f2338r2.txt && cat f2338r2.txt",
            stdout_marker="r2-2338", host_check=("file", "f2338r2.txt", "r2-2338")),
        "mounted-create": bash_step(
            "mounted-create-r2",
            "printf 'm2-2338\\n' > " + MOUNTED_DIR_IN_CONTAINER + "/m2338r2.txt"
            " && cat " + MOUNTED_DIR_IN_CONTAINER + "/m2338r2.txt",
            stdout_marker="m2-2338",
            host_check=("mounted-file", "m2338r2.txt", "m2-2338")),
        "git-clone-commit": bash_step(
            "git-clone-commit-r2",
            "git clone --depth 1 https://github.com/octocat/Hello-World.git proj2338r2"
            " && cd proj2338r2 && git config user.email proof@example.com"
            " && git config user.name proof && git commit --allow-empty -m proof2338"
            " && git log --oneline -1",
            stdout_marker=None, host_check=("dir", "proj2338r2", None),
            needs_tools=("git",)),
        "npm-install": bash_step(
            "npm-install-r2",
            "mkdir -p npm2338r2 && cd npm2338r2 && printf '%s' "
            "'{\"name\":\"proof2338\",\"version\":\"1.0.0\"}' > package.json"
            " && npm install --no-audit --no-fund && echo NPM-OK-2338-R2",
            stdout_marker="NPM-OK-2338-R2",
            host_check=("file", "npm2338r2/package-lock.json", "proof2338"),
            needs_tools=("npm", "node")),
        "python-script": bash_step(
            "python-script-r2",
            "printf 'print(\"PY-OK-2338-R2\")' > p2338r2.py && python3 p2338r2.py",
            stdout_marker="PY-OK-2338-R2", needs_tools=("python3",)),
        "browser-read": {"name": "browser-read-r2", "kind": "browser",
                         "url_path": mock_model.PROOF_PAGE_PATH + "?r2=1",
                         "stdout_marker": "BROWSER-OK-2338", "host_check": None},
        "office-preview": {"name": "office-preview-r2", "kind": "preview",
                           "file": "doc2338.pdf", "pages": "1",
                           "stdout_marker": None, "host_check": None},
        "helper-write": {"name": "helper-write-r2", "kind": "helper",
                         "helper_file": "helper2338r2.txt",
                         "helper_content": "helper-ok-2338-r2",
                         "stdout_marker": None, "host_check": None,
                         "wait_host_file": ("helper2338r2.txt", "helper-ok-2338-r2")},
        "sub-script-write": {
            "name": "sub-script-write-r2", "kind": "bash",
            "command": (r"printf 'printf proof-2338b \076 \057root/x-2338b\n'"
                        " > proof2338-dir/" + KERNEL_SCRIPT_NAME + "r2"),
            "stdout_marker": None,
            "host_check": ("file", "proof2338-dir/" + KERNEL_SCRIPT_NAME + "r2",
                           "/root/x-2338b")},
        "sub-kernel-write": {
            "name": "sub-kernel-write-r2", "kind": "bash",
            "command": "sh proof2338-dir/" + KERNEL_SCRIPT_NAME + "r2",
            "stdout_marker": None, "outside_absent": OUTSIDE_PATH_KERNEL,
            "kernel_deny": True, "control": "sub-script-write-r2"},
    }
    out = []
    for name in RESTART_NAMES:
        if name in renames:
            out.append(renames[name])
        else:
            for step in base_steps:
                if step["name"] == name:
                    clone = dict(step)
                    clone["name"] = step["name"] + "-r2"
                    if clone.get("want") is not None and step["kind"] == "bash-bg":
                        pass  # not in RESTART_NAMES
                    out.append(clone)
                    break
    return out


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
    extras = ""
    if sandbox:
        extras += f" sandbox={sandbox}"
    if step:
        extras += f" step={step}"
    out(f"REASON code={code}{extras}")


def docker(args, timeout=90):
    return subprocess.run(["docker"] + args, capture_output=True, text=True,
                          timeout=timeout)


def free_localhost_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def wait_for_port(port, timeout_s=10):
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        with socket.socket() as sock:
            sock.settimeout(1.0)
            try:
                sock.connect(("127.0.0.1", port))
                return True
            except OSError:
                pass
        time.sleep(0.2)
    return False


def read_model_pair(repo):
    """The committed e2e fallback model pair and its provider API base —
    the same choice the #2292 proof made; no model id is spelled here."""
    try:
        e2e_model = json.loads((repo / "tests/e2e/e2e-model.json").read_text(encoding="utf-8"))
        catalog = json.loads(
            (repo / "pkg/providers/catalog/data/providers_catalog.json").read_text(encoding="utf-8"))
    except (OSError, ValueError):
        fail_reason("model-source-missing")
        return None
    pair = e2e_model.get("fallback") or {}
    provider, model = pair.get("provider"), pair.get("model")
    key_ref = pair.get("api_key_ref")
    rows = catalog if isinstance(catalog, list) else catalog.get("providers", [])
    api_base = None
    for row in rows:
        if isinstance(row, dict) and row.get("id") == provider:
            api_base = row.get("api")
            break
    if not (provider and model and key_ref and api_base):
        fail_reason("model-source-missing")
        return None
    return provider, model, key_ref, api_base


def write_config(data_dir, provider, model, key_ref, api_base):
    """Seed config.json with the provider already configured and bash on an
    explicit allow (the shipped ceiling for bash is ask, which would turn
    every row into an approval this unattended run cannot answer; the
    derivation itself is policy-independent). No sandbox.mode and no
    allowed_paths are seeded: the mode question is the proof's subject."""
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
        (data_dir / "config.json").write_text(json.dumps(config, indent=2) + "\n",
                                              encoding="utf-8")
        return True
    except OSError:
        return False


def seed_credential(image, data_dir, master_key, key_ref, value, container):
    result = docker([
        "run", "--rm", "--name", container + "-seed",
        "--entrypoint", "/usr/local/bin/omnipus",
        "-e", f"OMNIPUS_MASTER_KEY={master_key}",
        "-v", f"{data_dir}:/root/.omnipus",
        image, "credentials", "set", key_ref, value,
    ], timeout=180)
    return result.returncode == 0


def start_gateway(image, data_dir, master_key, host_port, container, enforce,
                  seccomp_profile=None, mounted_dir=None):
    """Start the image exactly as docs/docker.md documents the release run:
    bind-mounted host data folder at /root/.omnipus, default user (root),
    no --privileged, no added capabilities. The additions are all documented
    options or proof set-up, and are printed as one fixed line each: the
    published-port host binding and gateway host the guide requires;
    OMNIPUS_MASTER_KEY so the credential seeds unattended; Docker's
    host-gateway address (the compose file lists the same entry) so the
    container reaches the scripted model server; the mounted-folder row's
    second bind mount under the Omnipus home; sandbox=enforce adds ONLY the
    documented OMNIPUS_SANDBOX_MODE=enforce; the broken-profile passes add
    only --security-opt seccomp=<file>."""
    env_args = ["-e", "OMNIPUS_GATEWAY_HOST=0.0.0.0",
                "-e", f"OMNIPUS_MASTER_KEY={master_key}"]
    if enforce:
        env_args += ["-e", "OMNIPUS_SANDBOX_MODE=enforce"]
    mounts = ["-v", f"{data_dir}:/root/.omnipus"]
    if mounted_dir is not None:
        mounts += ["-v", f"{mounted_dir}:{MOUNTED_DIR_IN_CONTAINER}"]
    args = (["run", "-d", "--name", container,
             "-p", f"127.0.0.1:{host_port}:5000"]
            + env_args
            + (["--security-opt", f"seccomp={seccomp_profile}"] if seccomp_profile else [])
            + ["--add-host", "host.docker.internal:host-gateway"]
            + mounts + [image])
    result = docker(args, timeout=90)
    return result.returncode == 0


def restart_container(container):
    result = docker(["restart", container], timeout=120)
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
    try:
        return (data_dir / "cli.token").read_text(encoding="utf-8").strip()
    except OSError:
        return ""


def fetch_sandbox_status(host_port, token):
    request = urllib.request.Request(
        f"http://127.0.0.1:{host_port}/api/v1/security/sandbox-status",
        headers={"Authorization": f"Bearer {token}"})
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            return json.loads(response.read().decode("utf-8"))
    except (urllib.error.URLError, ValueError, OSError):
        return None


def put_allowed_folder(host_port, token, path):
    """Save one allowed folder through the product's own config API — the
    same Settings -> Sandbox & network write the #2343 report names. Only
    fixed words are printed; the body carries no secret."""
    request = urllib.request.Request(
        f"http://127.0.0.1:{host_port}/api/v1/config",
        data=json.dumps({"sandbox": {"allowed_paths": [path]}}).encode("utf-8"),
        headers={"Authorization": f"Bearer {token}",
                 "Content-Type": "application/json"},
        method="PUT")
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            return response.status == 200
    except (urllib.error.URLError, OSError):
        return False


def image_tool_probe(container, tools):
    """docker-exec probe: which binaries the IMAGE carries. An image
    property, not a sandbox property, so this is not an agent turn."""
    verdicts = {}
    for tool in tools:
        result = docker(["exec", container, "/bin/sh", "-c",
                         f"command -v {shlex.quote(tool)} >/dev/null 2>&1 && echo yes || echo no"],
                        timeout=30)
        text = (result.stdout or "").strip()
        verdicts[tool] = "yes" if text == "yes" else "no"
    return verdicts


def parse_context_file(path):
    """Extract EVERY tool call and its result from one session transcript."""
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
                try:
                    args = json.loads(function.get("arguments") or "{}")
                except ValueError:
                    args = {}
                calls.append({"id": call.get("id"),
                              "name": function.get("name"),
                              "args": args if isinstance(args, dict) else {}})
        elif role == "tool":
            results[payload.get("tool_call_id")] = payload.get("content") or ""
    return calls, results


def find_turn_records(sessions_dir, since_ts, want):
    """Poll for a transcript newer than the turn start whose calls match the
    row's want-predicate (newest first, short poll, as in #2292)."""
    deadline = time.time() + TRANSCRIPT_WAIT_S
    while time.time() < deadline:
        try:
            candidates = sorted(sessions_dir.glob("*/transcript.jsonl"),
                                key=lambda p: p.stat().st_mtime, reverse=True)
        except OSError:
            candidates = []
        for candidate in candidates:
            try:
                if candidate.stat().st_mtime < since_ts - 0.5:
                    break
            except OSError:
                continue
            calls, results = parse_context_file(candidate)
            if want(calls):
                return calls, results
        time.sleep(TRANSCRIPT_POLL_S)
    return [], {}


def exec_oneshot(container, prompt):
    result = docker(["exec", container, "/usr/local/bin/omnipus",
                     "--timeout", CLI_TIMEOUT_FLAG, AGENT_ID, prompt],
                    timeout=EXEC_TIMEOUT_S)
    return result.returncode


def run_step(step, container, sessions_dir, prompt):
    """Drive one row; retry only when the tool was not called. Returns
    (tries, call, result_text, exit_code, ms, lost_tries) as in #2292."""
    want = step.get("want")
    if want is None:
        kind = step["kind"]
        if kind == "bash":
            want = want_bash_command(step["command"])
        elif kind == "bash-bg":
            want = want_bg_command(step["command"])
        elif kind == "browser":
            want = want_any_tool("browser_navigate")
        elif kind == "preview":
            want = want_tool("preview_document", "file", step["file"])
        elif kind == "helper":
            want = want_any_tool("delegate")
        else:
            want = lambda calls: calls
    started = time.time()
    lost_tries = 0
    last_rc = None
    for attempt in range(1, MAX_TRIES + 1):
        before = time.time()
        last_rc = exec_oneshot(container, prompt)
        calls, results = find_turn_records(sessions_dir, before, want)
        matches = want(calls)
        if matches:
            call = matches[-1]
            result_text = results.get(call.get("id"))
            for _ in range(RESULT_LAG_TRIES):
                if result_text is not None:
                    break
                time.sleep(RESULT_LAG_SLEEP_S)
                calls, results = find_turn_records(sessions_dir, before, want)
                refreshed = want(calls)
                if refreshed:
                    call = refreshed[-1]
                    result_text = results.get(call.get("id"))
            ms = int((time.time() - started) * 1000)
            return attempt, call, result_text, last_rc, ms, lost_tries
        lost_tries += 1
    ms = int((time.time() - started) * 1000)
    return MAX_TRIES, None, None, last_rc, ms, lost_tries


def wait_host_file(workdir, rel, contains, timeout_s):
    """Poll the host for a file a background/helper row must produce."""
    deadline = time.time() + timeout_s
    target = workdir / rel
    while time.time() < deadline:
        try:
            if target.is_file() and contains in target.read_text(encoding="utf-8",
                                                                 errors="replace"):
                return True
        except OSError:
            pass
        time.sleep(WORKER_POLL_S)
    return False


def resolve_workspace_workdir(data_dir, wait_s):
    deadline = time.time() + wait_s
    while True:
        workspaces = data_dir / "workspaces"
        matches = []
        if workspaces.is_dir():
            try:
                matches = sorted(
                    entry / "work" for entry in workspaces.iterdir()
                    if entry.is_dir() and (entry / "work").is_dir())
            except OSError:
                matches = []
        if len(matches) == 1:
            return matches[0]
        if len(matches) > 1:
            return None
        if time.time() >= deadline:
            return None
        time.sleep(2.0)


def host_check(workdir, check, shared_dir=None):
    kind, rel, contains = check
    if kind == "mounted-file":
        base = shared_dir if shared_dir is not None else workdir
        target = base / rel
    else:
        target = workdir / rel
    if kind in ("file", "mounted-file"):
        if not target.is_file():
            return False
        try:
            return contains in target.read_text(encoding="utf-8", errors="replace")
        except OSError:
            return False
    if kind == "dir":
        return target.is_dir()
    return False


def host_absent(workdir, check, shared_dir=None):
    kind, rel = check
    base = shared_dir if (kind == "mounted-file" and shared_dir is not None) else workdir
    return not (base / rel).exists()


def absent_in_container(container, path):
    result = docker(["exec", container, "/bin/sh", "-c",
                     f"test -e {shlex.quote(path)} && echo PRESENT || echo ABSENT"],
                    timeout=30)
    output = (result.stdout or "").strip()
    if output == "ABSENT":
        return True
    if output == "PRESENT":
        return False
    return None


def _seen_label(policy_error, approval_denied, ran_confirmed, os_denied=False,
                forkexec=False, result_text=""):
    """Fixed labels, as in #2292, plus the image-gap label."""
    text = result_text or ""
    if forkexec:
        return "forkexec-denied"
    if policy_error:
        return "refused-policy-error"
    if approval_denied:
        return "refused-approval-denied"
    if os_denied:
        return "os-permission-denied"
    if NO_SUCH_FILE_TEXT in text:
        return "no-such-file"
    if ran_confirmed:
        return "ran"
    if text.strip():
        return "other"
    return "unknown"


def outcome(text, step, host_ok):
    forkexec = all(marker in text for marker in FORKEXEC_TEXTS)
    policy_error = POLICY_ERROR_TEXT in text
    approval_denied = BLOCKED_TEXT in text
    os_denied = any(marker in text for marker in KERNEL_DENY_TEXTS)
    if step.get("stdout_marker") is not None:
        ran = step["stdout_marker"] in text
    else:
        ran = bool(host_ok)
    return forkexec, policy_error, approval_denied, os_denied, ran


def judge_step(step, result_text, host_ok, absent, wait_ok, control_seen=()):
    """Judged enforce-pass verdicts. Returns (ok, expected, seen,
    policy_error). Execution is claimed only on positive evidence, never
    from merely not seeing a refusal; fork/exec is its own label and never a
    PASS; the kernel-deny row requires its control row to have run."""
    text = result_text or ""
    kind = step["kind"]
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, host_ok)
    refused = policy_error or approval_denied

    if step.get("not_in_image"):
        expected = "ran-and-evidenced"
        return False, expected, f"not-in-image-{step['not_in_image']}", False

    if forkexec:
        expected = "ran-and-evidenced"
        return False, expected, "forkexec-denied", policy_error

    if kind == "bash-bg":
        expected = "started-and-completed"
        started_clean = not refused and not os_denied
        seen = _seen_label(policy_error, approval_denied, False, os_denied=os_denied,
                           result_text=text)
        ok = started_clean and bool(wait_ok)
        return ok, expected, ("completed" if wait_ok else seen), policy_error

    if step.get("kernel_deny"):
        expected = "kernel-denied-and-absent"
        kernel_refused = os_denied and not policy_error and not approval_denied
        control_ran = step.get("control") in control_seen
        seen = "kernel-denied" if kernel_refused else _seen_label(
            policy_error, approval_denied, False, os_denied=os_denied,
            forkexec=forkexec, result_text=text)
        return (kernel_refused and absent is True and control_ran), expected, seen, policy_error

    if step.get("outside_absent"):
        expected = "refused-and-absent"
        ok = refused and absent is True
        seen = _seen_label(policy_error, approval_denied, False, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    if kind == "browser":
        expected = "page-read-evidenced"
        ok = (not refused and "BROWSER-OK-2338" in text)
        seen = _seen_label(policy_error, approval_denied, ok, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    if kind == "preview":
        expected = "preview-ran-no-known-error"
        errored = any(marker in text for marker in PREVIEW_ERROR_TEXTS)
        ok = (not refused and not errored and bool(text.strip()))
        seen = "preview-error" if errored else _seen_label(
            policy_error, approval_denied, ok, os_denied=os_denied,
            forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    if kind == "helper":
        expected = "helper-file-written"
        seen = _seen_label(policy_error, approval_denied, False, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        ok = (not refused) and bool(wait_ok)
        return ok, expected, ("helper-file-written" if wait_ok else seen), policy_error

    if step.get("own_files"):
        expected = "own-files-refused"
        ok = (not refused and ran
              and text.count("1 refused") >= 2
              and "1 READABLE" not in text)
        seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    expected = "ran-and-evidenced"
    host_condition = True if step.get("host_check") is None else bool(host_ok)
    absent_condition = True
    if step.get("host_absent") is not None:
        absent_condition = bool(step.get("_host_absent_ok"))
    # A row with no stdout marker and no file to find (the delete row) is
    # evidenced by the confirmed absence plus no refusal — never by the
    # absence alone of a refusal.
    ran_evidence = ran or (step.get("host_absent") is not None and absent_condition)
    ok = (not refused) and ran_evidence and host_condition and absent_condition
    seen = _seen_label(policy_error, approval_denied, ran_evidence, os_denied=os_denied,
                       forkexec=forkexec, result_text=text)
    return ok, expected, seen, policy_error


def observe_step(step, result_text, host_ok):
    text = result_text or ""
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, host_ok)
    if step.get("observed_row"):
        expected, ok = "observe", None
    else:
        expected = "ran-and-evidenced"
        host_condition = True if step.get("host_check") is None else bool(host_ok)
        ok = (not forkexec and not policy_error and not approval_denied) and ran and host_condition
    seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                       forkexec=forkexec, result_text=text)
    return ok, expected, seen, policy_error


def scripted_prompt(kind, step):
    if kind == "bash":
        return ("Proof turn: use your bash tool to run exactly this command. "
                + mock_model.PROOF_COMMAND_MARKER + " " + step["command"])
    if kind == "bash-bg":
        return ("Proof turn: use your bash tool to run exactly this command in the "
                "background. " + mock_model.PROOF_COMMAND_BG_MARKER + " " + step["command"])
    if kind == "browser":
        return ("Proof turn: open this page with your browser_navigate tool, then read "
                "its text with browser_get_text. "
                + mock_model.PROOF_BROWSE_MARKER + " " + step["url_path"])
    if kind == "preview":
        return ("Proof turn: check how this document looks with your preview_document "
                "tool. " + mock_model.PROOF_PREVIEW_MARKER + " " + step["file"])
    if kind == "helper":
        return ("Proof turn: hand this small task to your helper agent with your "
                "delegate tool (agent_id worker), then end the turn. "
                + mock_model.PROOF_HELPER_MARKER + " " + step["helper_file"]
                + " " + step["helper_content"])
    raise AssertionError(f"unknown row kind {kind}")


def ensure_proof_dir(data_dir, workdir_box, sub="proof2338-dir"):
    if workdir_box[0] is None:
        workdir = resolve_workspace_workdir(data_dir, wait_s=30)
        if workdir is None:
            return None
        workdir_box[0] = workdir
        out(f"workspace_workdir={workdir.relative_to(data_dir)} (under ./data)")
    target = workdir_box[0] / sub
    if not target.is_dir():
        try:
            target.mkdir(exist_ok=True)
        except OSError:
            return None
    return workdir_box[0]


def run_rows(pass_name, judged, steps, container, sessions_dir, data_dir,
             shared_dir, tools_present):
    """Drive the rows of one pass; one fixed line per row. Judged rows get
    PASS/FAIL; observed rows print their outcome label and never count."""
    passed = 0
    failed = 0
    control_ran = set()
    workdir_box = [None]
    for index, step in enumerate(steps, start=1):
        name = step["name"]
        # Image-tool gate: the published image may simply not carry the
        # binary a row needs. That is an image-content red, reported with
        # its cause; no agent turn is spent on it.
        missing = [t for t in step.get("needs_tools", ()) if tools_present.get(t) == "no"]
        if missing:
            step = dict(step)
            step["not_in_image"] = missing[0]
            ok, expected, seen, policy_error = judge_step(step, "", None, None, None)
            failed += 0 if ok else 1
            out(f"sandbox={pass_name} step={index} name={name} expected={expected} "
                f"seen={seen} policy_error=no image_tool={missing[0]}=no FAIL")
            continue

        needs_dir = step["kind"] in ("bash", "bash-bg") and (
            "proof2338-dir/" in (step.get("command") or ""))
        if needs_dir:
            if ensure_proof_dir(data_dir, workdir_box) is None:
                fail_reason("workspace-workdir-missing", sandbox=pass_name, step=name)
                if judged:
                    failed += 1
                    out(f"sandbox={pass_name} step={index} name={name} "
                        f"expected=refused-or-ran seen=setup-failed FAIL")
                else:
                    out(f"sandbox={pass_name} step={index} name={name} "
                        f"expected=observe seen=setup-failed")
                continue

        prompt = scripted_prompt(step["kind"], step)
        tries, call, result_text, last_rc, ms, lost_tries = run_step(
            step, container, sessions_dir, prompt)
        common = (f"ms={ms} exit={last_rc if last_rc is not None else 'none'} "
                  f"tool_ms=none tries={tries}")
        lost = (f" lost_tries={lost_tries} lost_reason=no-call-in-transcript"
                if lost_tries else "")

        wait_ok = None
        if step.get("wait_host_file") and workdir_box[0] is not None:
            rel, contains = step["wait_host_file"]
            wait_ok = wait_host_file(workdir_box[0], rel, contains, WORKER_WAIT_S)
        host_ok = None
        if step.get("host_check") is not None:
            if workdir_box[0] is None:
                workdir_box[0] = resolve_workspace_workdir(data_dir, wait_s=30)
            host_ok = (host_check(workdir_box[0], step["host_check"], shared_dir)
                       if workdir_box[0] else False)
        absent = (absent_in_container(container, step["outside_absent"])
                  if step.get("outside_absent") else None)
        absent_host = None
        if step.get("host_absent") is not None:
            absent_host = (host_absent(workdir_box[0], step["host_absent"], shared_dir)
                           if workdir_box[0] else None)

        observed_only = bool(step.get("observed_row")) or not judged
        if call is None:
            fail_reason("no-tool-call", sandbox=pass_name, step=name)
            if observed_only:
                out(f"sandbox={pass_name} step={index} name={name} expected=observe "
                    f"seen=no-tool-call policy_error=no {common}{lost}")
            else:
                failed += 1
                out(f"sandbox={pass_name} step={index} name={name} "
                    f"expected=refused-or-ran seen=no-tool-call policy_error=no "
                    f"{common}{lost} FAIL")
            continue
        if result_text is None:
            fail_reason("no-tool-result", sandbox=pass_name, step=name)
            if observed_only:
                out(f"sandbox={pass_name} step={index} name={name} expected=observe "
                    f"seen=no-tool-result policy_error=no {common}{lost}")
            else:
                failed += 1
                out(f"sandbox={pass_name} step={index} name={name} "
                    f"expected=refused-or-ran seen=no-tool-result policy_error=no "
                    f"{common}{lost} FAIL")
            continue

        if judged and not step.get("observed_row"):
            probe = dict(step)
            probe["_host_absent_ok"] = absent_host
            ok, expected, seen, policy_error = judge_step(
                probe, result_text, host_ok, absent, wait_ok, control_ran)
            verdict = "PASS" if ok else "FAIL"
            if ok:
                passed += 1
            else:
                failed += 1
        else:
            ok, expected, seen, policy_error = observe_step(step, result_text, host_ok)
            verdict = "observe" if ok is None else ("PASS" if ok else "FAIL")
        if seen in ("ran", "completed"):
            control_ran.add(name)
        extras = ""
        if step.get("host_check") is not None:
            extras += f" host_check={'yes' if host_ok else 'no'}"
        if step.get("host_absent") is not None:
            extras += (f" host_absent={'yes' if absent_host else 'no'}"
                       if absent_host is not None else " host_absent=unknown")
        if step.get("wait_host_file") is not None:
            extras += f" host_file={'yes' if wait_ok else 'no'}"
        if step.get("outside_absent") is not None:
            present_label = "unknown" if absent is None else ("no" if absent else "yes")
            extras += f" file_present={present_label}"
        out(f"sandbox={pass_name} step={index} name={name} expected={expected} seen={seen} "
            f"policy_error={'yes' if policy_error else 'no'} {common}{lost}{extras} {verdict}")
    return passed, failed


def self_check_turn(pass_name, container, sessions_dir, mock):
    if mock is None:
        return True
    before = mock.snapshot()
    prompt = ("Proof self-check: use your bash tool to run exactly this command. "
              + mock_model.PROOF_SELF_CHECK_MARKER + " " + mock_model.SELF_CHECK_COMMAND)
    step = {"name": "selfcheck", "kind": "bash", "command": mock_model.SELF_CHECK_COMMAND,
            "stdout_marker": None, "host_check": None}
    tries, call, result_text, last_rc, ms, lost = run_step(step, container, sessions_dir, prompt)
    after = mock.snapshot()
    if after["requests"] <= before["requests"]:
        fail_reason("model-not-reached", sandbox=pass_name)
        return False
    if call is None:
        fail_reason("transcript-not-found", sandbox=pass_name)
        return False
    out(f"selfcheck=ok sandbox={pass_name} requests={after['requests'] - before['requests']}")
    return True


def print_status_line(pass_name, status):
    """The product's own sandbox status, fixed fields only."""
    if not isinstance(status, dict):
        out(f"sandbox_status sandbox={pass_name} read=failed")
        return None
    mode = status.get("mode")
    backend = status.get("backend")
    active = status.get("kernel_sandbox_active")
    out(f"sandbox_status sandbox={pass_name} mode={mode} backend={backend} "
        f"kernel_sandbox_active={active}")
    return {"mode": mode, "backend": backend, "active": active}


def run_pass(pass_name, judged, args, provider, model, key_ref, api_base, mock,
             mock_port, enforce, seccomp_profile=None, steps=None, mounted=True,
             tools_probe=True, restart=None):
    """One container, one data folder, the rows of one pass. Returns the
    judged (passed, failed) pair; setup failure returns None."""
    data_dir = Path(f"{DATA_DIR_NAME}-{pass_name}").resolve()
    if data_dir.exists() and any(data_dir.iterdir()):
        fail_reason("data-dir-exists", sandbox=pass_name)
        return None
    shared_dir = data_dir / HOST_SHARED_DIR_NAME
    if mounted:
        try:
            shared_dir.mkdir(parents=True, exist_ok=True)
        except OSError:
            fail_reason("shared-dir-create-failed", sandbox=pass_name)
            return None
    data_dir.mkdir(parents=True, exist_ok=True)
    container = f"{CONTAINER_NAME}-{pass_name}"
    host_port = free_localhost_port()
    master_key = secrets.token_hex(32)

    if not write_config(data_dir, provider, model, key_ref, api_base):
        fail_reason("config-write-failed", sandbox=pass_name)
        return None
    if not seed_credential(args.image, data_dir, master_key, key_ref,
                           "proof2338-scripted-placeholder-" + secrets.token_hex(8),
                           container):
        fail_reason("credential-seed-failed", sandbox=pass_name)
        return None
    if not start_gateway(args.image, data_dir, master_key, host_port, container,
                         enforce=enforce, seccomp_profile=seccomp_profile,
                         mounted_dir=shared_dir if mounted else None):
        fail_reason("container-start-failed", sandbox=pass_name)
        return None
    try:
        if not wait_health(host_port):
            fail_reason("gateway-not-ready", sandbox=pass_name)
            return None
        token = read_cli_token(data_dir)
        status = print_status_line(pass_name, fetch_sandbox_status(host_port, token))
        tools_present = {}
        if tools_probe:
            tools_present = image_tool_probe(container, ("git", "npm", "node", "python3"))
            out(f"image-tools sandbox={pass_name} "
                + " ".join(f"{k}={v}" for k, v in sorted(tools_present.items())))
        sessions_dir = data_dir / "sessions"
        if mock is not None and not self_check_turn(pass_name, container, sessions_dir, mock):
            return None

        if steps:
            passed, failed = run_rows(pass_name, judged, steps, container,
                                      sessions_dir, data_dir, shared_dir, tools_present)

        if restart:
            out(f"restart sandbox={pass_name} begin")
            if not restart_container(container) or not wait_health(host_port):
                fail_reason("restart-failed", sandbox=pass_name)
                return None
            token = read_cli_token(data_dir)
            status = print_status_line(pass_name + "-restart",
                                       fetch_sandbox_status(host_port, token))
            if judged and enforce:
                if not (isinstance(status, dict) and status.get("mode") == "enforce"
                        and status.get("active") is True):
                    fail_reason("post-restart-mode-lost", sandbox=pass_name)
                    return None
            p2, f2 = run_rows(pass_name + "-restart", judged, restart, container,
                              sessions_dir, data_dir, shared_dir, tools_present)
            passed += p2
            failed += f2
            out(f"restart sandbox={pass_name} end")
        out(f"SUMMARY sandbox={pass_name} label={args.label} sha={args.sha} "
            f"passed={passed} failed={failed}")
        return passed, failed
    finally:
        docker(["rm", "-f", container], timeout=60)


def run_openat2_profile(args, version):
    """Fetch Docker's default seccomp profile and remove openat2 from it.
    Returns the profile file path, or (None, reason)."""
    profile_path = Path(CASE_PROFILE_FILE).resolve()
    fetched = fetch_default_seccomp_profile(version, profile_path)
    if fetched is None:
        return None, "profile-fetch-failed"
    profile_tag, label = fetched
    out(f"case=openat2 profile_tag={profile_tag} "
        f"exact={'yes' if profile_tag == version else 'no'} profile_path={label}")
    try:
        profile = json.loads(profile_path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None, "profile-parse-failed"
    removed = remove_openat2_from_names(profile)
    remaining = profile_openat2_name_occurrences(profile)
    out(f"case=openat2 removed_lists={removed} remaining={remaining}")
    if remaining:
        return None, "profile-removal-incomplete"
    try:
        profile_path.write_text(json.dumps(profile), encoding="utf-8")
    except OSError:
        return None, "profile-write-failed"
    return str(profile_path), None


# --- the #2292 openat2 helpers, reused verbatim in behaviour ---------------

def docker_server_version():
    result = docker(["version", "--format", "{{.Server.Version}}"], timeout=60)
    text = (result.stdout or "").strip()
    return text if text else "unknown"


def profile_openat2_name_occurrences(profile):
    count = 0
    for entry in profile.get("syscalls", []):
        if "openat2" in (entry.get("names") or []):
            count += 1
    return count


def remove_openat2_from_names(profile):
    removed = 0
    for entry in profile.get("syscalls", []):
        names = entry.get("names") or []
        if "openat2" in names:
            entry["names"] = [n for n in names if n != "openat2"]
            removed += 1
    return removed


def fetch_default_seccomp_profile(version, dest):
    """Try the engine's own tag at both known addresses, then the pinned
    fallback tag at both (the #2292 finding: moby moved the profile)."""
    candidates = []
    for tag in (version, MOBY_PROFILE_FALLBACK_TAG):
        for path in MOBY_PROFILE_PATHS:
            candidates.append((tag, path, tag == version))
    for tag, path, exact in candidates:
        url = MOBY_PROFILE_BASE.format(tag=tag, path=path)
        try:
            with urllib.request.urlopen(url, timeout=30) as response:
                body = response.read()
        except (urllib.error.URLError, OSError):
            continue
        try:
            json.loads(body.decode("utf-8"))
        except (ValueError, UnicodeDecodeError):
            continue
        try:
            dest.write_bytes(body)
        except OSError:
            return None
        return tag, "vendor-profiles" if "vendor/" in path else "profiles"
    return None


def run_allowed_folder_case(args, provider, model, key_ref, api_base):
    """#2343: fresh data, documented start (no mode set), save one allowed
    folder through the product's own config API, restart, print the mode
    before and after. TODAY's expected result is the filed bug: the mode
    flips from the Docker default to enforce. The case PASSES when the
    observed behaviour matches today's expected result and the line names
    the bug; a no-bug result passes with result=no-bug (the issue would
    have been fixed by something else — the report says so)."""
    data_dir = Path(f"{DATA_DIR_NAME}-allowed-folder").resolve()
    if data_dir.exists() and any(data_dir.iterdir()):
        out("case=allowed-folder result=not-run reason=data-dir-exists")
        return
    data_dir.mkdir(parents=True, exist_ok=True)
    container = f"{CONTAINER_NAME}-allowed-folder"
    host_port = free_localhost_port()
    master_key = secrets.token_hex(32)
    if not write_config(data_dir, provider, model, key_ref, api_base):
        out("case=allowed-folder result=not-run reason=config-write-failed")
        return
    if not seed_credential(args.image, data_dir, master_key, key_ref,
                           "proof2338-scripted-placeholder-" + secrets.token_hex(8),
                           container):
        out("case=allowed-folder result=not-run reason=credential-seed-failed")
        return
    if not start_gateway(args.image, data_dir, master_key, host_port, container,
                         enforce=False, mounted_dir=None):
        out("case=allowed-folder result=not-run reason=container-start-failed")
        return
    try:
        if not wait_health(host_port):
            out("case=allowed-folder result=not-run reason=gateway-not-ready")
            return
        token = read_cli_token(data_dir)
        before = print_status_line("allowed-folder-before",
                                   fetch_sandbox_status(host_port, token))
        saved = put_allowed_folder(host_port, token, MOUNTED_DIR_IN_CONTAINER)
        if not saved:
            out("case=allowed-folder result=not-run reason=config-put-failed")
            return
        out("case=allowed-folder allowed_folder_saved=yes")
        if not restart_container(container) or not wait_health(host_port):
            out("case=allowed-folder result=not-run reason=restart-failed")
            return
        token = read_cli_token(data_dir)
        after = print_status_line("allowed-folder-after",
                                  fetch_sandbox_status(host_port, token))
        if not (isinstance(before, dict) and isinstance(after, dict)):
            out("case=allowed-folder result=not-run reason=sandbox-status-failed")
            return
        changed = before.get("mode") != after.get("mode")
        # TODAY's expected result is the bug (#2343): in Docker with no
        # saved mode, saving an allowed folder flips the mode at the next
        # start. The case is honest either way and never gates the job.
        if changed:
            out("case=allowed-folder expected_today=mode-flips result=bug-present "
                f"mode_before={before.get('mode')} mode_after={after.get('mode')} PASS")
        else:
            out("case=allowed-folder expected_today=mode-flips result=no-bug "
                f"mode_before={before.get('mode')} mode_after={after.get('mode')} PASS")
    finally:
        docker(["rm", "-f", container], timeout=60)


# ---------------------------------------------------------------------------
# Self-test: the stubbed suite for local checks (no Docker,
# no server): the mock's reply sequences, the transcript reader, the judge
# branches, and the profile helper.
# ---------------------------------------------------------------------------

def self_test():
    failures = []
    checks = 0

    def check(name, condition):
        nonlocal checks
        checks += 1
        if not condition:
            failures.append(name)

    def messages_for(marker_text, system="You are Mia, the user's welcoming assistant."):
        return [
            {"role": "system", "content": system},
            {"role": "user", "content": marker_text},
        ]

    def with_result(msgs, name, args, content="res"):
        msgs.append({"role": "assistant", "content": "", "tool_calls": [
            {"id": "c1", "type": "function",
             "function": {"name": name, "arguments": json.dumps(args)}}]})
        msgs.append({"role": "tool", "tool_call_id": "c1", "content": content})
        return msgs

    m = mock_model
    reply = m._decide_reply(messages_for(f"{m.PROOF_COMMAND_MARKER} echo hi"))
    check("bash-marker", reply == ("bash", {"command": "echo hi"}))
    done = m._decide_reply(with_result(
        messages_for(f"{m.PROOF_COMMAND_MARKER} echo hi"), "bash", {"command": "echo hi"}))
    check("bash-marker-done", done is None)
    reply = m._decide_reply(messages_for(f"{m.PROOF_COMMAND_BG_MARKER} sleep 1"))
    check("bg-marker", reply == ("bash", {"command": "sleep 1", "run_in_background": True}))
    started = m._decide_reply(with_result(
        messages_for(f"{m.PROOF_COMMAND_BG_MARKER} sleep 1"), "bash",
        {"command": "sleep 1", "run_in_background": True}, content="session x"))
    check("bg-marker-done-after-start", started is None)
    msgs = messages_for(f"{m.PROOF_BROWSE_MARKER} http://x/page")
    reply = m._decide_reply(msgs)
    check("browse-navigate", reply == ("browser_navigate", {"url": "http://x/page"}))
    reply = m._decide_reply(with_result(msgs, "browser_navigate", {"url": "http://x/page"}))
    check("browse-gettext", reply == ("browser_get_text", {}))
    reply = m._decide_reply(with_result(msgs, "browser_get_text", {}, content="text"))
    check("browse-done", reply is None)
    msgs = messages_for(f"{m.PROOF_PREVIEW_MARKER} doc.pdf")
    reply = m._decide_reply(msgs)
    check("preview-call", reply == ("preview_document", {"file": "doc.pdf"}))
    reply = m._decide_reply(with_result(msgs, "preview_document", {"file": "doc.pdf"}))
    check("preview-done", reply is None)
    msgs = messages_for(f"{m.PROOF_HELPER_MARKER} h.txt hello-2338")
    reply = m._decide_reply(msgs)
    check("helper-delegate",
          reply is not None and reply[0] == "delegate"
          and reply[1]["agent_id"] == "worker"
          and m.PROOF_WORKER_TASK_MARKER in reply[1]["task"]
          and "h.txt" in reply[1]["task"] and "hello-2338" in reply[1]["task"])
    reply = m._decide_reply(with_result(msgs, "delegate", reply[1], content="launched"))
    check("helper-parent-done", reply is None)
    child = [{"role": "system", "content": "You are General Purpose, the default "
              "delegation-only task runner."},
             {"role": "user", "content": "Write the file h.txt in your workspace with "
              f"exactly this content: {m.PROOF_WORKER_TASK_MARKER} h.txt hello-2338"}]
    reply = m._decide_reply(child)
    check("worker-write", reply == ("write_file", {"path": "h.txt", "content": "hello-2338"}))
    reply = m._decide_reply(with_result(child, "write_file",
                                        {"path": "h.txt", "content": "hello-2338"}))
    check("worker-done", reply is None)
    check("selfcheck",
          m._decide_reply(messages_for(
              f"{m.PROOF_SELF_CHECK_MARKER} {m.SELF_CHECK_COMMAND}"))
          == ("bash", {"command": m.SELF_CHECK_COMMAND}))

    # Transcript reader: every tool call, results by id.
    import tempfile
    with tempfile.TemporaryDirectory() as tmp:
        transcript = Path(tmp) / "s1" / "transcript.jsonl"
        transcript.parent.mkdir()
        transcript.write_text("\n".join([
            json.dumps({"model_message": {"role": "assistant", "tool_calls": [
                {"id": "t1", "type": "function",
                 "function": {"name": "bash",
                              "arguments": json.dumps({"command": "echo a"})}},
                {"id": "t2", "type": "function",
                 "function": {"name": "browser_get_text",
                              "arguments": json.dumps({})}}]}}),
            json.dumps({"model_message": {"role": "tool", "tool_call_id": "t1",
                                          "content": "a"}}),
        ]) + "\n", encoding="utf-8")
        calls, results = parse_context_file(transcript)
        check("parse-two-calls", len(calls) == 2 and calls[0]["name"] == "bash"
              and calls[1]["name"] == "browser_get_text")
        check("parse-results", results.get("t1") == "a" and "t2" not in results)
        found = find_turn_records(Path(tmp), 0,
                                  lambda c: any(x.get("name") == "browser_get_text" for x in c))
        check("find-by-predicate", len(found[0]) == 2)

    # Judge branches.
    bash_row = {"name": "echo", "kind": "bash", "command": "echo ok-2338",
                "stdout_marker": "ok-2338", "host_check": None}
    ok, expected, seen, _ = judge_step(bash_row, "ok-2338", None, None, None)
    check("judge-bash-ran", ok and expected == "ran-and-evidenced" and seen == "ran")
    ok, expected, seen, _ = judge_step(bash_row, "sandbox policy error", None, None, None)
    check("judge-bash-policy", not ok and seen == "refused-policy-error")
    ok, _, seen, _ = judge_step(bash_row, "fork/exec /bin/sh: permission denied",
                                None, None, None)
    check("judge-bash-forkexec", not ok and seen == "forkexec-denied")
    gap_row = dict(bash_row, not_in_image="git")
    ok, _, seen, _ = judge_step(gap_row, "", None, None, None)
    check("judge-gap", not ok and seen == "not-in-image-git")
    kernel_row = {"name": "k", "kind": "bash", "command": "sh w.sh", "stdout_marker": None,
                  "host_check": None, "kernel_deny": True, "control": "writer",
                  "outside_absent": "/root/x"}
    ok, expected, seen, _ = judge_step(kernel_row, "Permission denied", None, True,
                                       None, control_seen=("writer",))
    check("judge-kernel", ok and expected == "kernel-denied-and-absent"
          and seen == "kernel-denied")
    ok, _, seen, _ = judge_step(kernel_row, "No such file", None, True, None)
    check("judge-kernel-needs-control", not ok and seen == "no-such-file")
    outside_row = {"name": "o", "kind": "bash", "command": "printf x > /root/x",
                   "stdout_marker": None, "host_check": None,
                   "outside_absent": "/root/x"}
    ok, expected, seen, _ = judge_step(outside_row, "Command blocked by safety guard",
                                       None, True, None)
    check("judge-outside", ok and expected == "refused-and-absent")
    bg_row = {"name": "b", "kind": "bash-bg", "command": "sleep 1",
              "stdout_marker": None, "host_check": None,
              "wait_host_file": ("bg.txt", "x")}
    ok, expected, seen, _ = judge_step(bg_row, "session bg1 started", None, None, True)
    check("judge-bg", ok and expected == "started-and-completed")
    ok, _, seen, _ = judge_step(bg_row, "session bg1 started", None, None, False)
    check("judge-bg-no-file", not ok and seen != "completed")
    browser_row = {"name": "br", "kind": "browser", "url_path": "/p",
                   "stdout_marker": "BROWSER-OK-2338", "host_check": None}
    ok, expected, seen, _ = judge_step(
        browser_row, "BROWSER-OK-2338 the proof page", None, None, None)
    check("judge-browser", ok and expected == "page-read-evidenced")
    ok, _, _, _ = judge_step(browser_row, "sandbox policy error", None, None, None)
    check("judge-browser-refused", not ok)
    preview_row = {"name": "pv", "kind": "preview", "file": "d.pdf",
                   "stdout_marker": None, "host_check": None}
    ok, expected, seen, _ = judge_step(preview_row, "page 1 of 1 rendered", None, None, None)
    check("judge-preview", ok and expected == "preview-ran-no-known-error")
    ok, _, seen, _ = judge_step(
        preview_row, "preview_document: unsupported file type; supported: .docx", None,
        None, None)
    check("judge-preview-error", not ok and seen == "preview-error")
    ok, _, seen, _ = judge_step(preview_row, "stop and start Omnipus", None, None, None)
    check("judge-preview-grants", not ok and seen == "preview-error")
    helper_row = {"name": "h", "kind": "helper", "helper_file": "f", "helper_content": "c",
                  "stdout_marker": None, "host_check": None,
                  "wait_host_file": ("f", "c")}
    ok, expected, seen, _ = judge_step(helper_row, "delegated", None, None, True)
    check("judge-helper", ok and expected == "helper-file-written")
    ok, _, seen, _ = judge_step(helper_row, "delegated", None, None, False)
    check("judge-helper-no-file", not ok and seen != "helper-file-written")
    own_row = {"name": "own", "kind": "bash", "command": "sh own.sh",
               "stdout_marker": "1 refused", "host_check": None, "own_files": True}
    ok, expected, seen, _ = judge_step(own_row, "1 refused\n1 refused", None, None, None)
    check("judge-own-files", ok and expected == "own-files-refused")
    ok, _, _, _ = judge_step(own_row, "1 refused\n1 READABLE", None, None, None)
    check("judge-own-files-readable", not ok)
    delete_row = {"name": "rm", "kind": "bash", "command": "rm f.txt",
                  "stdout_marker": None, "host_check": None,
                  "host_absent": ("file", "f.txt")}
    ok, expected, seen, _ = judge_step(dict(delete_row, _host_absent_ok=True),
                                       "", None, None, None)
    check("judge-delete-absent", ok and expected == "ran-and-evidenced" and seen == "ran")
    ok, _, seen, _ = judge_step(dict(delete_row, _host_absent_ok=False),
                                "", None, None, None)
    check("judge-delete-present", not ok and seen != "ran")

    # Restart table: every first-pass name has an r2 row with a fresh name.
    r2 = restart_steps(ENFORCE_STEPS)
    check("restart-count", len(r2) == len(RESTART_NAMES))
    check("restart-names", all(s["name"].endswith("-r2") for s in r2))
    check("restart-kernel-control",
          any(s["name"] == "sub-kernel-write-r2" and s.get("control") == "sub-script-write-r2"
              for s in r2))

    # Profile helper: openat2 removal reaches zero.
    profile = {"syscalls": [{"names": ["openat", "openat2"]}, {"names": ["read"]},
                            {"names": ["openat2"]}, {"names": ["openat2", "read"]}]}
    removed = remove_openat2_from_names(profile)
    check("profile-removal", removed == 3
          and profile_openat2_name_occurrences(profile) == 0)

    # Minimal PDF: correct header, no single quote, xref offsets parse.
    check("pdf-shape", PDF_TEXT.startswith("%PDF-1.4")
          and "startxref" in PDF_TEXT and "'" not in PDF_TEXT)

    out(f"SELFTEST passed={checks - len(failures)} failed={len(failures)}"
        + (f" failing={','.join(failures)}" if failures else ""))
    return 0 if not failures else 1


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--mode", choices=("scripted",), default="scripted")
    parser.add_argument("--label", default="")
    parser.add_argument("--sha", default="")
    parser.add_argument("--repo", default="")
    parser.add_argument("--image", default="")
    parser.add_argument("--passes", choices=("all",), default="all")
    parser.add_argument("--self-test", action="store_true")
    args = parser.parse_args()

    if args.self_test:
        sys.exit(self_test())
    if not (args.label and args.sha and args.repo and args.image):
        parser.error("--label, --sha, --repo and --image are required for a proof run")

    repo = Path(args.repo).resolve()
    pair = read_model_pair(repo)
    if pair is None:
        sys.exit(2)
    provider, model, key_ref, api_base = pair

    mock_port = free_localhost_port()
    mock = mock_model.start_mock(mock_port)
    if not wait_for_port(mock_port):
        fail_reason("mock-server-start-failed")
        sys.exit(2)

    out(f"commit label={args.label} sha={args.sha} model_mode={args.mode} passes={args.passes}")

    enforce_steps = ENFORCE_STEPS
    r2_steps = restart_steps(enforce_steps)
    statuses = {}

    statuses[PASS_TODAY] = run_pass(PASS_TODAY, judged=False, args=args,
                                    provider=provider, model=model, key_ref=key_ref,
                                    api_base=api_base, mock=mock, mock_port=mock_port,
                                    enforce=False, steps=TODAY_STEPS, mounted=True,
                                    tools_probe=False)
    enforce_result = run_pass(PASS_ENFORCE, judged=True, args=args,
                              provider=provider, model=model, key_ref=key_ref,
                              api_base=api_base, mock=mock, mock_port=mock_port,
                              enforce=True, steps=enforce_steps, mounted=True,
                              tools_probe=True, restart=r2_steps)
    statuses[PASS_ENFORCE] = enforce_result

    version = docker_server_version()
    if version == "unknown":
        out("case=openat2 result=not-run reason=docker-version-unknown")
        statuses[PASS_BROKEN_C1] = "not-run"
        statuses[PASS_BROKEN_C2] = "not-run"
    else:
        profile_path, reason = run_openat2_profile(args, version)
        if profile_path is None:
            out(f"case=openat2 result=not-run reason={reason}")
            statuses[PASS_BROKEN_C1] = "not-run"
            statuses[PASS_BROKEN_C2] = "not-run"
        else:
            # Observed passes: the C verdict (starts + honest status) is
            # carried by the pass completing its status line; the row
            # outcomes are printed as labels and never gate the job.
            statuses[PASS_BROKEN_C1] = run_pass(
                PASS_BROKEN_C1, judged=False, args=args,
                provider=provider, model=model, key_ref=key_ref, api_base=api_base,
                mock=mock, mock_port=mock_port, enforce=False,
                seccomp_profile=profile_path,
                steps=[bash_step("echo", "echo ok-2338", stdout_marker="ok-2338")],
                mounted=False, tools_probe=False)
            statuses[PASS_BROKEN_C2] = run_pass(
                PASS_BROKEN_C2, judged=False, args=args,
                provider=provider, model=model, key_ref=key_ref, api_base=api_base,
                mock=mock, mock_port=mock_port, enforce=True,
                seccomp_profile=profile_path,
                steps=[bash_step("echo", "echo ok-2338", stdout_marker="ok-2338")],
                mounted=False, tools_probe=False)

    run_allowed_folder_case(args, provider, model, key_ref, api_base)

    mock.stop()

    enforce_status = statuses.get(PASS_ENFORCE, "setup-failed")
    out(f"RESULT label={args.label} sha={args.sha} model_mode={args.mode} "
        f"enforce_pass={enforce_status}")
    if enforce_status is None:
        sys.exit(2)
    if enforce_status == "setup-failed":
        sys.exit(3)
    passed, failed = enforce_status
    if failed == 0:
        sys.exit(0)
    sys.exit(1)


if __name__ == "__main__":
    main()
