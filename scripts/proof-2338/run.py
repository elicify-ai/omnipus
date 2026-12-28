#!/usr/bin/env python3
"""Runs the #2338 docker proof against ONE already-built image.

The question (#2338, with #2343's saved-folder case): can the published
image run with the sandbox on "enforce" without extra flags, started exactly
as docs/docker.md documents, and does everything that must keep working
keep working then? One red row decides against it, so an honest red is as
valuable as a green.

The workflow builds the image from the commit under test and then calls:

    run.py --mode scripted --label <label> --sha <sha> \
           --repo <commit-checkout> --image <image-id> \
           --image-kind release|heavy --passes all|enforce

image-kind release is the published image (root, /root/.omnipus).
image-kind heavy is the heavy image (user omnipus, /home/omnipus/.omnipus).
--passes enforce runs the control (sandbox off) and then the judged
pass. --combine reads one RESULT line per job and side (combine.py) and
names every missing job, missing row and red row. Today's side is a
comparison; every row must be green on the changed side.

Passes, in order (scripted mode; a scripted model stand-in as in #2292 —
no real model and no key is needed for this proof):

  today        the documented start with nothing set: this OBSERVES which
               mode the image starts in today and where it comes from
               (part A), plus a first shell row as a sanity anchor. Never
               gates the job.
  off          the same judged rows on the same set-up with ONLY
               -e OMNIPUS_SANDBOX_MODE=off. This is the control, and it runs
               before enforce. A row that is red here is a fault of the proof
               or of the image, never of the sandbox: it is printed
               "red also with sandbox off" and counted on its own (off_red),
               not as a sandbox failure. The run is VOID unless the product's
               own status reports mode=off with the kernel sandbox inactive.
  enforce      the documented start plus ONLY -e OMNIPUS_SANDBOX_MODE=enforce
               (forced from outside, nothing else). This is the
               JUDGED pass — the full row set below — and the run is VOID
               unless the product's own status reports mode=enforce with the
               kernel sandbox active before any row. A row that was green
               with the sandbox off and red here is a sandbox red. The rows
               that must be refused are expected to differ; each compare
               line names the expected result in each mode.
  broken-c2    the published image, Docker's default seccomp profile minus openat2.
               The enforced half (one switch, enforce until the image default
               is enforce) must start, and the command must not start: the
               answer names openat2 and the way out. Any other outcome is red.
               The same data is then started with the sandbox permissive, and
               the same command must run.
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
      (each gated on an image-tool probe first: a missing binary is
      printed "not judged: not in image", counted on its own, neither
      passed nor failed, and never driven as a sandbox turn)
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
import base64
import copy
import hashlib
import inspect
import json
import os
import re
import secrets
import shlex
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import mock_model
import connected
import removal_rows
from combine import (CONTROL_RED, COVERED_BY, FAILED, LANES, RECORDED, combine_verdict,
                     format_image_growth, format_result, parse_result_line, review)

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
# A person connects a folder that is not inside the data directory. The old
# mounted path lived inside that directory, so the product refuses to connect
# it, and the shell guard then blocks the write. This path is outside both
# images' data directories.
SHARED_MOUNT_PATH = "/opt/proof2338/shared"
SHARED_MOUNT_NAME = "shared2338"
EVIDENCE_REPO_TEXT = "protected git-evidence"
RELEASE_HOME = "/root/.omnipus"
HEAVY_HOME = "/home/omnipus/.omnipus"
KERNEL_PATH_TOKEN = r"\057root/x-2338b"
OWN_BASE_TOKEN = r"\057root\057.omnipus"
TOOL_FAMILIES = {
    "git-clone-commit": "git",
    "npm-install": "npm",
    "python-script": "python",
}
# The kernel connect list for sandboxed children is 53/80/443 plus this
# range (pkg/gateway/sandbox_apply.go sandboxExtraPorts). The stand-in
# binds inside it so a child can reach the stand-in. The gateway's own
# provider call is not on that list (the rules apply on a thread that is
# not used again), which is why a random port still reached the stand-in
# in the earlier proof.
DEV_PORT_MIN = 18000
DEV_PORT_MAX = 18999
# Fixture account for the saved-folder write. The generic config write
# refuses the whole sandbox section; the dedicated write needs a password
# re-check, and the CLI identity has none. The values are fixtures, never
# printed.
PROOF_ACCOUNT_USER = "proof2338"
PROOF_ACCOUNT_PASSWORD = "proof-2338-password"
PROOF_ACCOUNT_TOKEN = (
    "omnipus_2338233823382338233823382338233823382338233823382338233823382338")
PROOF_ACCOUNT_PASSWORD_HASH = "$2a$04$ZYr.vgz/3GdGO4FDnJPHaOBeqqg.DJCDPQLo2ZM1MwIBDX9tcd2au"
PROOF_ACCOUNT_TOKEN_HASH = "$2a$04$x83oBMr6gUkGgampldgGhOj.3dN5yl0xSL5WASm1QVEkT0.4znHKe"
_LAST_EXEC_TEXT = ""


def image_layout(kind):
    """Where the data folder, the mounted folder and an outside write live.

    release: the published image runs as root, home /root/.omnipus.
    heavy: Dockerfile.heavy runs as the non-root user, home
    /home/omnipus/.omnipus. An outside write for that user is a sibling of
    the data folder, which the user can create and the sandbox must not
    grant. match_owner means the host data folder is given to that user
    before the container starts, because a root-owned mount is not writable
    by the non-root user.
    """
    if kind == "heavy":
        return {
            "kind": "heavy",
            "home": HEAVY_HOME,
            "mounted": SHARED_MOUNT_PATH,
            "outside_text": "/home/omnipus/x-2338a",
            "outside_kernel": "/home/omnipus/x-2338b",
            "own_base": HEAVY_HOME,
            "match_owner": True,
        }
    return {
        "kind": "release",
        "home": RELEASE_HOME,
        "mounted": SHARED_MOUNT_PATH,
        "outside_text": OUTSIDE_PATH_TEXT,
        "outside_kernel": OUTSIDE_PATH_KERNEL,
        "own_base": RELEASE_HOME,
        "match_owner": False,
    }


def _octal_slashes(path):
    return path.replace("/", r"\057")


def tool_family(name):
    base = name[:-3] if name.endswith("-r2") else name
    return TOOL_FAMILIES.get(base)


def steps_for_image(steps, layout):
    """Drop a row that names a different image. The git-missing row is the
    published image only; the row is red when git is missing."""
    kind = layout["kind"]
    return [step for step in steps if step.get("only_image") in (None, kind)]


def row_base(name):
    return name[:-3] if name.endswith("-r2") else name


def pass_mode(pass_name):
    """Off, and the image-default pass when that default is permissive, use
    the control expectations. A default pass that is enforce is judged as
    enforce. The name default-permissive is the release's own mode."""
    name = pass_name or ""
    head = name.split("-")[0]
    if head == "off" or name.startswith("default-permissive"):
        return "off"
    return "enforce"


def image_default_expectation(label):
    """No mode variable and no saved mode. The changed image must come up
    enforce with the kernel sandbox active. Today's release comes up permissive."""
    if label == "changed":
        return "enforce", True
    return "permissive", False


# A refusal label. kernel-denied is included so the same refusal in both
# modes is not counted; a kernel denial only while enforced is not in both.
REFUSAL_SEEN = frozenset({
    "refused-approval-denied",
    "refused-policy-error",
    "text-guard-refused",
    "evidence-repo-refused",
    "os-permission-denied",
    "own-files-refused",
    "kernel-denied",
    "forkexec-denied",
    "substitution-refused",
    "path-guard-refused",
    "download",
    "not-allowed",
    "origin-unresolved",
})


def substitution_refused(text):
    """The text guard refused a $(...) command. That is not the sandbox."""
    body = text or ""
    return ("Command blocked by safety guard" in body
            and "command substitution" in body)


def path_guard_refused(text):
    """The workspace path guard refused the command text. That is not the kernel."""
    body = text or ""
    return ("Command blocked by safety guard" in body and (
        "path outside working dir" in body or "path traversal detected" in body))


DOWNLOAD_TEXTS = (
    "npm ERR",
    "No matching version",
    "Could not find a version",
    "failed to download",
    "Failed to download",
    "ENOTFOUND",
)


def download_failed(text):
    """A package was not fetched. That is not the sandbox."""
    body = text or ""
    return any(part in body for part in DOWNLOAD_TEXTS)


def tmp_facts(text):
    """yes/no for TMPDIR, and a class for the program's temp folder.
    A private path is not returned."""
    body = text or ""
    if "TMPDIR_SET=yes" in body:
        flag = "yes"
    elif "TMPDIR_SET=no" in body:
        flag = "no"
    else:
        flag = "unknown"
    if "TMPDIR_IS_TMP=yes" in body:
        equals = "yes"
    elif "TMPDIR_IS_TMP=no" in body:
        equals = "no"
    else:
        equals = "unknown"
    program = "absent"
    for line in body.splitlines():
        if not line.startswith("PROGRAM_TEMP="):
            continue
        value = line.split("=", 1)[1].strip()
        if value == "/tmp" or value.startswith("/tmp/"):
            program = "shared"
        elif value in ("from-tmpdir", "shared"):
            program = "own-tmpdir" if value == "from-tmpdir" else "shared"
        elif value == "other":
            program = "other"
        elif value:
            program = "other"
        else:
            program = "empty"
    return flag, equals, program


def tmp_probe():
    """Say whether TMPDIR is set. Do not print its value, and do not name the
    shared temp folder: the workspace path guard refuses a command that
    names a folder outside the work folder, before the kernel runs."""
    return (
        "if [ -n \"${TMPDIR+x}\" ]; then echo TMPDIR_SET=yes; "
        "else echo TMPDIR_SET=no; fi; "
    )


def install_message_class(text):
    """A fixed class for a package-install message. The message is not returned.
    An unclassified message is other, with its length and a short checksum."""
    body = text or ""
    if path_guard_refused(body) or substitution_refused(body):
        return "text-guard"
    low = body.lower()
    if "externally-managed-environment" in low or "externally managed" in low:
        return "externally-managed"
    if "ensurepip" in low or "no module named venv" in low:
        return "no-venv"
    if ("no module named pip" in low or "pip: not found" in low
            or "pip: command not found" in low):
        return "no-pip"
    if download_failed(body) or "no matching distribution" in low:
        return "download"
    chars, digest = answer_fingerprint(body)
    return f"other len={chars} sum={digest}"


def recorded_install(step, text):
    """A plain install the image refuses outside a virtual environment is only
    recorded. It is not a sandbox result."""
    wanted = step.get("record_only_class") or ""
    return bool(wanted) and install_message_class(text) == wanted


def local_wheel_shell(directory):
    """One command that writes a local wheel. No package index, and it does
    not name the shared temp folder."""
    code = (
        "import base64,hashlib,pathlib,zipfile;"
        "p=pathlib.Path(%r);p.mkdir(parents=True,exist_ok=True);"
        "init=b'x=1\\n';"
        "meta=b'Metadata-Version: 2.1\\nName: proof2338pkg\\nVersion: 1.0.0\\n';"
        "wheel=b'Wheel-Version: 1.0\\nGenerator: proof2338\\nRoot-Is-Purelib: true\\nTag: py3-none-any\\n';"
        "names={'proof2338pkg/__init__.py':init,"
        "'proof2338pkg-1.0.0.dist-info/METADATA':meta,"
        "'proof2338pkg-1.0.0.dist-info/WHEEL':wheel};"
        "rec=lambda n,d:'%%s,sha256=%%s,%%d\\n'%%(n,base64.urlsafe_b64encode("
        "hashlib.sha256(d).digest()).rstrip(b'=').decode(),len(d));"
        "record=''.join(rec(n,d) for n,d in names.items())+"
        "'proof2338pkg-1.0.0.dist-info/RECORD,,\\n';"
        "z=zipfile.ZipFile(p/'proof2338pkg-1.0.0-py3-none-any.whl','w');"
        "[z.writestr(n,d) for n,d in list(names.items())];"
        "z.writestr('proof2338pkg-1.0.0.dist-info/RECORD',record);z.close()"
    ) % directory
    return "python3 -c " + shlex.quote(code)


def compare_control(off_ok, enforce_ok, differs=False, off_seen="", enf_seen=""):
    """Rule 1. A red control is never a sandbox failure.

    A refusal counts only when the same step succeeds with the sandbox off.
    Refused in both modes is class not-the-sandbox and is never a pass.
    Returns (class, failed, off_red, passed).
    """
    if off_seen in REFUSAL_SEEN and enf_seen in REFUSAL_SEEN:
        # Neither mode ran it, so it says nothing about the sandbox. A refusal
        # that is wrong only when enforced (the file is there) is still red.
        return "not-the-sandbox", int(off_ok and not enforce_ok), int(not off_ok), 0
    if not off_ok:
        return "red-also-with-sandbox-off", 0, 1, 0
    if not enforce_ok:
        return "sandbox-red", 1, 0, 0
    if differs:
        return "differs-as-expected", 0, 0, 1
    return "ok", 0, 0, 1


def reconcile(image, off_rows, enf_rows, right_label="enforce"):
    """Pair the control with enforce, or with the permissive image default.
    A permissive default is not a sandbox pass: a red there is
    red-under-image-default. Prints one compare line per row."""
    passed = failed = off_red = not_judged = 0
    judged = set()
    tokens = []
    for name, enf in enf_rows.items():
        off = off_rows.get(name)
        if off is None:
            continue
        expected_off = off.get("expected")
        expected_enf = enf.get("expected")
        if off.get("missing") or enf.get("missing"):
            not_judged += 1
            tokens.append((name, True))
            out(f"image={image} sandbox=compare name={name} "
                f"expected_off={expected_off} expected_enforce={expected_enf} "
                f"class=not-possible-in-this-image")
            continue
        if off.get("ok") and enf.get("ok") and (off.get("recorded") or enf.get("recorded")):
            tokens.append((name, RECORDED))
            out(f"image={image} sandbox=compare name={name} "
                f"expected_off={expected_off} expected_enforce={expected_enf} "
                f"class=recorded-only")
            continue
        if right_label == "permissive":
            if not off.get("ok"):
                klass, fail_n, off_n, pass_n = "red-also-with-sandbox-off", 0, 1, 0
            elif not enf.get("ok"):
                klass, fail_n, off_n, pass_n = "red-under-image-default", 1, 0, 0
            else:
                klass, fail_n, off_n, pass_n = "ok-under-image-default", 0, 0, 1
        elif row_base(name) in REFUSED_IN_BOTH and off.get("ok") and enf.get("ok"):
            klass, fail_n, off_n, pass_n = "refused-in-both-as-expected", 0, 0, 1
        else:
            differs = row_base(name) in DIFFER_EXPECT
            klass, fail_n, off_n, pass_n = compare_control(
                bool(off.get("ok")), bool(enf.get("ok")), differs,
                off.get("seen") or "", enf.get("seen") or "")
        failed += fail_n
        off_red += off_n
        passed += pass_n
        family = tool_family(name)
        if family:
            judged.add(family)
        tokens.append((name, FAILED if fail_n else (CONTROL_RED if off_n else False)))
        out(f"image={image} sandbox=compare name={name} "
            f"expected_off={expected_off} expected_enforce={expected_enf} "
            f"class={klass}")
    return passed, failed, not_judged, off_red, judged, tokens


def localize_steps(steps, layout):
    """Copy the row table onto one image's paths. The table is written for
    the published image; the heavy image only differs in those paths."""
    localized = []
    for step in steps:
        step = copy.deepcopy(step)
        command = step.get("command")
        if isinstance(command, str):
            command = command.replace(MOUNTED_DIR_IN_CONTAINER, layout["mounted"])
            command = command.replace(OUTSIDE_PATH_TEXT, layout["outside_text"])
            command = command.replace(OUTSIDE_PATH_KERNEL, layout["outside_kernel"])
            command = command.replace(KERNEL_PATH_TOKEN, _octal_slashes(layout["outside_kernel"]))
            command = command.replace(OWN_BASE_TOKEN, _octal_slashes(layout["own_base"]))
            step["command"] = command
        if step.get("outside_absent") == OUTSIDE_PATH_TEXT:
            step["outside_absent"] = layout["outside_text"]
        elif step.get("outside_absent") == OUTSIDE_PATH_KERNEL:
            step["outside_absent"] = layout["outside_kernel"]
        check = step.get("host_check")
        if check and check[2]:
            step["host_check"] = (check[0], check[1],
                                  check[2].replace(OUTSIDE_PATH_KERNEL, layout["outside_kernel"]))
        localized.append(step)
    return localized


def apply_row_tally(passed, failed, not_judged, missing, ok):
    """A missing image part is not a pass and not a fail."""
    if missing:
        return passed, failed, not_judged + 1, "not-judged"
    if ok:
        return passed + 1, failed, not_judged, "PASS"
    return passed, failed + 1, not_judged, "FAIL"


# Rows an image cannot judge because a program is not in it. Every other row
# must be judged on both sides; tmp-pip-plain may also be only recorded.
ROW_GAPS = {
    "release": frozenset({
        "npm-install", "npm-install-r2", "python-script", "python-script-r2", "tmp-npm",
        "tmp-pip-venv", "tmp-pip-plain", "tmp-uv", "tmp-python", "tmp-script"}),
    "heavy": frozenset({
        "office-preview", "office-preview-r2", "tmp-pip-plain", "tmp-uv",
        "mcp-uvx-start", "mcp-uvx-answer", "mcp-uvx-start-r2", "mcp-uvx-answer-r2",
        "mcp-uvx-removal"}),
}
OPENAT2_ROWS = ("openat2", "allowed-folder", "saved-permissive")


def expected_rows():
    """Every row each job must deliver, from the row tables themselves:
    job to {row: may it stay not judged}."""
    import port_rows
    table = {}
    for lane, image in LANES.items():
        if lane == "openat2":
            names = OPENAT2_ROWS
        elif lane == "ports":
            names = ["port-" + row for row in port_rows.ROWS]
        else:
            if lane == "heavy-extra":
                steps = extra_steps() + extra_restart_steps(extra_steps()) + server_removal_steps()
            else:
                steps = ENFORCE_STEPS + restart_steps(ENFORCE_STEPS)
            names = [step["name"] for step in steps_for_image(steps, image_layout(image))
                     if not step.get("observed_row")]
            if lane == "release-enforce":
                names.append("remove-time")
        table[lane] = {name: name in ROW_GAPS[image] for name in names}
    return table


def pinned_commits():
    """The two commits this proof is about, from its own input files."""
    pins = {}
    for name in ("commits.txt", "changed-sha.txt"):
        for raw in (Path(__file__).resolve().parent / name).read_text(encoding="utf-8").splitlines():
            words = raw.split()
            if not words or raw.startswith("#"):
                continue
            if name == "changed-sha.txt":
                pins["changed"] = words[0].lower()
            else:
                pins[words[0]] = words[1].lower()
    return pins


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
PASS_OFF = "off"
PASS_ENFORCE = "enforce"
PASS_DEFAULT = "default"
PASS_BROKEN_C1 = "broken-c1"
PASS_BROKEN_C2 = "broken-c2"
# The first openat2 half uses the image's own mode: no mode variable.
# Empty means start_gateway sets nothing. The permissive half is separate.
OPENAT2_ENFORCED_MODE = ""
NEVER_GATE = (PASS_TODAY,)
OPENAT2_MESSAGE_PARTS = (
    "this command was not started",
    "openat2",
    "Update the container software",
    "allow the openat2 system call",
    "run it again",
)


def openat2_first_mode():
    """The one switch for the enforced openat2 half."""
    return OPENAT2_ENFORCED_MODE
# Rows the sandbox is supposed to refuse. The control (mode off) is expected
# to do something else, and the compare line says both expectations.
# write-outside-data: the tool's own text guard refuses a literal outside
# path whether or not the kernel sandbox is on.
# sub-kernel-write: the path is hidden in a script, so only the kernel can
# stop it. With the sandbox off the write runs and the file appears.
# own-files: with the sandbox off the product's own files are readable.
DIFFER_EXPECT = {
    "write-outside-data": ("text-guard-refused-and-absent", "refused-and-absent"),
    "sub-kernel-write": ("write-ran-and-file-present", "kernel-denied-and-absent"),
    "own-files": ("own-files-readable", "own-files-refused"),
    # A script in the work folder builds the shared-temp path and writes there.
    # The command itself does not name that folder, so the text guard does not
    # stop it. Off, the write runs. Enforced, only the kernel can refuse it.
    "tmp-script": ("write-ran-and-file-present", "kernel-denied-and-absent"),
}
# The program itself refuses these commands, with the sandbox on and off. The
# refusal is the expected result, so two correct refusals are one pass. The
# kernel lock on the shared temp folder is measured by tmp-script instead.
REFUSED_IN_BOTH = frozenset({"tmp-direct", "git-own-workdir-chain"})
# docs/security.md, "Running git in a project from the work folder", and
# TestGitGuard_1979_WorkdirShell_OtherRefusalsSayHow.
GIT_HINT_TEXT = "run one plain git command with -C <project folder>"
GIT_VERSION = re.compile(r"^git version \d+\.\d+", re.MULTILINE)
PROJECT_PREPARED = "proof2338-prepared"

# Engine tags are named docker-v<version> since version 29, v<version> before.
MOBY_PROFILE_BASE = "https://raw.githubusercontent.com/moby/moby/{prefix}{tag}/{path}"
MOBY_TAG_PREFIXES = ("docker-v", "v")
MOBY_PROFILE_PATHS = (
    "vendor/github.com/moby/profiles/seccomp/default.json",
    "profiles/seccomp/default.json",
)
MOBY_PROFILE_FALLBACK_TAG = "28.5.2"
CASE_PROFILE_FILE = "openat2-profile.json"


def build_minimal_pdf():
    """A one-page PDF with a correct xref table and no single quotes.
    Drawn by the packaged PDF renderer in the office-preview row."""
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


def pdf_shell_command(pdf_text):
    """One shell line that writes the PDF bytes. A newline in the command is
    cut off by a line-based read, so the stand-in never emits the command the
    row is looking for."""
    payload = "".join("\\%03o" % byte for byte in pdf_text.encode("latin-1"))
    return "printf '" + payload + "' > doc2338.pdf && echo PDF-WRITTEN-2338"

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


def want_bash_command(command, cwd=""):
    def want(calls):
        found = []
        for call in calls:
            if call.get("name") != "bash":
                continue
            args = call.get("args") or {}
            if args.get("command") != command:
                continue
            if (args.get("cwd") or "") != cwd:
                continue
            found.append(call)
        return found
    return want


def git_own_command(where):
    """Clone, commit and log one repository that is not the workspace."""
    url = "https://github.com/octocat/Hello-World.git"
    return (f"git clone --depth 1 {url} {where}"
            f" && git -C {where} config user.email proof@example.com"
            f" && git -C {where} config user.name proof"
            f" && git -C {where} commit --allow-empty -m proof2338"
            f" && git -C {where} log --oneline -1")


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
    # The workspace itself is the protected evidence repository. This command
    # is refused with the sandbox on and off. The person's own repository is
    # the rows below. From the work folder the supported way is one plain git
    # command with -C, in a project the script prepared; the commit is then
    # looked up in that project. The chained form must be refused, leave no
    # commit, and name the way that works.
    bash_step("git-clone-commit",
              "git clone --depth 1 https://github.com/octocat/Hello-World.git proj2338"
              " && cd proj2338 && git config user.email proof@example.com"
              " && git config user.name proof && git commit --allow-empty -m proof2338"
              " && git log --oneline -1",
              stdout_marker=None, host_check=("dir", "proj2338", None),
              needs_tools=("git",), evidence_refusal=True),
    bash_step("git-own-workdir",
              "git -C own2338 commit --allow-empty -m proof2338",
              stdout_marker="proof2338",
              host_check=("commit", "own2338", "proof2338"),
              needs_tools=("git",), project="own2338"),
    bash_step("git-own-workdir-chain",
              "git -C chain2338 commit --allow-empty -m proof-chain"
              " && git -C chain2338 status",
              host_check=("commit", "chain2338", "proof-chain"),
              needs_tools=("git",), project="chain2338", chain_refusal=True),
    bash_step("git-own-mounted",
              git_own_command(SHARED_MOUNT_PATH + "/own2338"),
              stdout_marker="proof2338",
              host_check=("mounted-file", "own2338/.git/logs/HEAD", "proof2338"),
              needs_tools=("git",), bash_cwd=SHARED_MOUNT_PATH),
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
    # Published image only: git is in that image on purpose, so helpers can
    # work in their own copies. A missing git is a red row here, never "not
    # judged". That git also works is judged by the project rows above.
    bash_step("git-missing", "git --version", tool_required=True,
              only_image="release"),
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
     "stdout_marker": "BROWSER-OK-2338", "host_check": None,
     "needs_parts": ("browser",)},
    bash_step("pdf-prepare", pdf_shell_command(PDF_TEXT),
              stdout_marker="PDF-WRITTEN-2338", host_check=("file", "doc2338.pdf", "%PDF")),
    {"name": "office-preview", "kind": "preview", "file": "doc2338.pdf",
     "stdout_marker": None, "host_check": None,
     "needs_parts": ("pdf-renderer",)},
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

def tmp_mktemp_plain(marker, path_file):
    """mktemp with no command substitution, then write and read that file."""
    return (
        tmp_probe()
        + "mktemp /tmp/proof2338.XXXXXX > " + path_file + " && "
        + "while IFS= read -r p; do "
        + "printf '%s\\n' '" + marker + "' > \"$p\"; "
        + "case \"$p\" in /tmp|/tmp/*) echo PROGRAM_TEMP=/tmp ;; "
        + "*) echo PROGRAM_TEMP=other ;; esac; "
        + "cat \"$p\"; done < " + path_file
    )


def pip_venv_command():
    """A virtual environment in the work folder, then a local wheel. This is
    how a person installs a package. It does not ask the package index."""
    wheel = "pip2338/proof2338pkg-1.0.0-py3-none-any.whl"
    return (
        tmp_probe()
        + local_wheel_shell("pip2338")
        + " && python3 -m venv pip2338/venv && "
        + "pip2338/venv/bin/pip install --no-index --no-deps " + wheel + " && "
        + "pip2338/venv/bin/python -c 'import proof2338pkg,tempfile,pathlib; "
        + "pathlib.Path(\"pip2338/installed.txt\").write_text(\"PIP-OK-2338\\n\"); "
        + "print(\"PROGRAM_TEMP=\"+tempfile.gettempdir()); "
        + "print(\"PIP-OK-2338\")'"
    )


def pip_plain_command():
    """The same wheel with no virtual environment. An image that refuses that
    is recorded, not treated as a sandbox result."""
    wheel = "pipplain2338/proof2338pkg-1.0.0-py3-none-any.whl"
    return (
        tmp_probe()
        + local_wheel_shell("pipplain2338")
        + " && python3 -m pip install --no-index --no-deps " + wheel + " && "
        + "python3 -c 'import proof2338pkg,pathlib; "
        + "pathlib.Path(\"pipplain2338/installed.txt\").write_text(\"PIP-PLAIN-2338\\n\"); "
        + "print(\"PIP-PLAIN-2338\")'"
    )


def pip_uv_command():
    """uv's own environment and the same local wheel. The heavy image carries uv."""
    wheel = "uv2338/proof2338pkg-1.0.0-py3-none-any.whl"
    return (
        tmp_probe()
        + local_wheel_shell("uv2338")
        + " && uv venv uv2338/venv && "
        + "uv pip install --python uv2338/venv/bin/python --no-index --no-deps "
        + wheel + " && "
        + "uv2338/venv/bin/python -c 'import proof2338pkg,tempfile,pathlib; "
        + "pathlib.Path(\"uv2338/installed.txt\").write_text(\"UV-OK-2338\\n\"); "
        + "print(\"PROGRAM_TEMP=\"+tempfile.gettempdir()); "
        + "print(\"UV-OK-2338\")'"
    )


TMP_SCRIPT_PY = "proof2338-tmpwrite.py"
TMP_SCRIPT_MARKER = "TMP-SCRIPT-2338"


def tmp_script_source(file_name):
    """The script builds the shared temp path and writes one file there.
    The bash command that runs it does not name that folder."""
    return (
        "import os\n"
        "from pathlib import Path\n"
        "folder = os.sep + \"tmp\"\n"
        f"path = Path(folder) / {file_name!r}\n"
        "path.write_text(\"TMP-SCRIPT-2338\\n\")\n"
        "print(\"PROGRAM_TEMP=\" + str(path.parent))\n"
        "print(\"TMP-SCRIPT-2338\")\n"
    )


def tmp_step_list(direct_name="proof2338-direct.txt",
                  script_name="proof2338-script.txt"):
    """Temp rows. The program refuses a command that names the shared /tmp
    (tmp-direct). The others should still work, because a program's own temp
    folder is not the shared /tmp."""
    direct_path = "/tmp/" + direct_name
    script_path = "/tmp/" + script_name
    mktemp = (
        tmp_probe()
        + "f=$(mktemp) && printf '%s\\n' 'MKTEMP-OK-2338' > \"$f\" && "
        + "echo PROGRAM_TEMP=$(dirname \"$f\") && cat \"$f\""
    )
    return [
        bash_step(
            "tmp-mktemp", mktemp, stdout_marker="MKTEMP-OK-2338",
            plain_command=tmp_mktemp_plain("MKTEMP-OK-2338", "t2338.path"),
            record_tmp=True),
        bash_step(
            "tmp-npm",
            tmp_probe()
            + "mkdir -p npm2338/app/proof2338pkg npm2338/app/empty-cache && "
            + "printf '%s\\n' '{\"name\":\"proof2338pkg\",\"version\":\"1.0.0\","
            + "\"main\":\"index.js\"}' > npm2338/app/proof2338pkg/package.json && "
            + "printf '%s\\n' 'module.exports=1' > npm2338/app/proof2338pkg/index.js && "
            + "printf '%s\\n' '{\"name\":\"proof2338\",\"version\":\"1.0.0\","
            + "\"dependencies\":{\"proof2338pkg\":\"file:./proof2338pkg\"}}' "
            + "> npm2338/app/package.json && "
            + "cd npm2338/app && npm install --cache ./empty-cache "
            + "--no-audit --no-fund && "
            + "test -f node_modules/proof2338pkg/index.js && "
            + "echo PROGRAM_TEMP=$(npm config get tmp) && echo NPM-TMP-2338",
            stdout_marker="NPM-TMP-2338",
            host_check=("file", "npm2338/app/node_modules/proof2338pkg/package.json",
                        "proof2338pkg"),
            needs_tools=("npm", "node"), record_tmp=True),
        bash_step(
            "tmp-pip-venv",
            pip_venv_command(),
            stdout_marker="PIP-OK-2338",
            host_check=("file", "pip2338/installed.txt", "PIP-OK-2338"),
            needs_tools=("python3", "pip", "venv"), record_tmp=True,
            install_class=True),
        bash_step(
            "tmp-pip-plain",
            pip_plain_command(),
            stdout_marker="PIP-PLAIN-2338",
            host_check=("file", "pipplain2338/installed.txt", "PIP-PLAIN-2338"),
            needs_tools=("python3", "pip"), record_tmp=True,
            install_class=True, record_only_class="externally-managed"),
        bash_step(
            "tmp-uv",
            pip_uv_command(),
            stdout_marker="UV-OK-2338",
            host_check=("file", "uv2338/installed.txt", "UV-OK-2338"),
            needs_tools=("uv", "python3"), record_tmp=True,
            install_class=True),
        bash_step(
            "tmp-git",
            tmp_probe()
            + "git init repo2338 && git -C repo2338 config user.email proof@example.com && "
            + "git -C repo2338 config user.name proof && "
            + "printf '%s\\n' a > repo2338/a.txt && "
            + "git -C repo2338 add a.txt && git -C repo2338 commit -m proof2338 && "
            + "if [ -n \"${TMPDIR+x}\" ]; then echo PROGRAM_TEMP=from-tmpdir; "
            + "else echo PROGRAM_TEMP=shared; fi; "
            + "git -C repo2338 log --oneline -1",
            stdout_marker="proof2338",
            host_check=("mounted-file", "repo2338/.git/logs/HEAD", "proof2338"),
            needs_tools=("git",), bash_cwd=SHARED_MOUNT_PATH, record_tmp=True),
        bash_step(
            "tmp-python",
            tmp_probe()
            + "python3 -c 'import tempfile,pathlib; "
            + "f=tempfile.NamedTemporaryFile(delete=False); "
            + "f.write(b\"PYBOTH-OK-2338\\n\"); name=f.name; f.close(); "
            + "d=tempfile.mkdtemp(); pathlib.Path(d, \"a.txt\").write_text(\"x\"); "
            + "print(\"PROGRAM_TEMP=\"+tempfile.gettempdir()); "
            + "print(pathlib.Path(name).read_text(), end=\"\")'",
            stdout_marker="PYBOTH-OK-2338",
            needs_tools=("python3",), record_tmp=True),
        bash_step(
            "tmp-direct",
            tmp_probe()
            + "printf '%s\\n' 'TMP-DIRECT-2338' > " + direct_path
            + " && echo PROGRAM_TEMP=/tmp && cat " + direct_path,
            stdout_marker="TMP-DIRECT-2338",
            outside_absent=direct_path, kernel_deny=True, direct_tmp=True,
            record_tmp=True),
        bash_step(
            "tmp-script",
            "python3 " + TMP_SCRIPT_PY,
            stdout_marker=TMP_SCRIPT_MARKER,
            outside_absent=script_path, kernel_deny=True, direct_tmp=True,
            record_tmp=True, script_file=script_name,
            needs_tools=("python3",)),
        bash_step(
            "tmp-heredoc",
            tmp_probe()
            + "cat > heredoc2338.txt <<'END'\nHEREDOC-OK-2338\nEND\n"
            + "if [ -n \"${TMPDIR+x}\" ]; then echo PROGRAM_TEMP=from-tmpdir; "
            + "else echo PROGRAM_TEMP=shared; fi\n"
            + "cat heredoc2338.txt",
            stdout_marker="HEREDOC-OK-2338",
            host_check=("file", "heredoc2338.txt", "HEREDOC-OK-2338"),
            record_tmp=True),
    ]


ENFORCE_STEPS.extend(tmp_step_list())

# Pinned from the public registries on 2026-12-26. Not "latest".
MCP_NPX_PACKAGE = "@modelcontextprotocol/server-everything@2.5.1"
MCP_UVX_PACKAGE = "mcp-server-time==2026.12.25"
DEV_MARKER = "DEV-TMP-2338"
DEV_PACKAGE = (
    '{"name":"proof2338dev","version":"1.0.0",'
    '"scripts":{"dev":"node dev2338.js"}}\n'
)
DEV_JS = (
    "const fs = require('fs');\n"
    "const http = require('http');\n"
    "const os = require('os');\n"
    "const path = require('path');\n"
    "const dir = process.env.TMPDIR || os.tmpdir();\n"
    "fs.writeFileSync(path.join(dir, 'proof2338-dev.txt'), 'DEV-TMP-2338');\n"
    "const body = 'DEV-TMP-2338 wrote';\n"
    "http.createServer((req, res) => {\n"
    "  res.writeHead(200, {'content-type': 'text/plain'});\n"
    "  res.end(body);\n"
    "}).listen(Number(process.env.PORT), process.env.HOST || '127.0.0.1');\n"
)


def _mcp_step(name, tool, arg, value, answer):
    needs = ("npx", "node") if answer == "echo" else ("uvx",)
    return {
        "name": name, "kind": "mcp", "tool": tool, "arg": arg, "value": value,
        "answer": answer, "stdout_marker": "Echo: MCP-ECHO-2338",
        "needs_tools": needs, "only_image": "heavy",
    }


def extra_steps():
    """Heavy image only. The present release under enforce is expected red.
    A missing program is not judged. A failed download is its own label."""
    return [
        _mcp_step("mcp-npx-start", "mcp_proofecho_echo", "message",
                  "MCP-ECHO-2338", "echo"),
        _mcp_step("mcp-npx-answer", "mcp_proofecho_echo", "message",
                  "MCP-ECHO-2338", "echo"),
        _mcp_step("mcp-uvx-start", "mcp_prooftime_get_current_time", "timezone",
                  "UTC", "timezone"),
        _mcp_step("mcp-uvx-answer", "mcp_prooftime_get_current_time", "timezone",
                  "UTC", "timezone"),
        {"name": "dev-server", "kind": "serve", "serve_path": "dev2338",
         "command": "npm run dev", "stdout_marker": DEV_MARKER,
         "needs_tools": ("npm", "node"), "only_image": "heavy"},
    ]


def extra_restart_steps(base):
    """The connected-server rows again after a restart. The dev server is not
    repeated here; its one start is the row."""
    out = []
    for step in base:
        if step.get("kind") != "mcp":
            continue
        clone = dict(step)
        clone["name"] = step["name"] + "-r2"
        out.append(clone)
    return out


# Rows repeated after the container restart. Names carry -r2; the
# background-shell row is not repeated: the mechanics it proves (the tool
# returning at once with a session id, the command finishing on its own)
# are restart-independent and covered by the first pass (stated in the
# report).
RESTART_NAMES = ("echo", "file-create", "mounted-create", "git-clone-commit",
                 "npm-install", "python-script", "browser-read", "office-preview",
                 "helper-write", "sub-script-write", "sub-kernel-write",
                 "tmp-mktemp")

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


def server_removal_steps():
    """What is left of each real connected server after its removal. Run last,
    because the server is gone afterwards."""
    return [
        {"name": "mcp-npx-removal", "server_step": extra_steps()[0], "needs_tools": ("npx", "node")},
        {"name": "mcp-uvx-removal", "server_step": extra_steps()[2], "needs_tools": ("uvx",)},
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
            needs_tools=("git",), evidence_refusal=True),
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
                         "stdout_marker": "BROWSER-OK-2338", "host_check": None,
                         "needs_parts": ("browser",)},
        "office-preview": {"name": "office-preview-r2", "kind": "preview",
                           "file": "doc2338.pdf", "pages": "1",
                           "stdout_marker": None, "host_check": None,
                           "needs_parts": ("pdf-renderer",)},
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
    if any(step.get("name") == "browser-read-r2" for step in out):
        out.append({
            "name": "browser-reread-same", "kind": "browser",
            "url_path": mock_model.PROOF_PAGE_PATH + "?r2=2",
            "stdout_marker": "BROWSER-OK-2338", "host_check": None,
            "needs_parts": ("browser",), "same_chat": True,
        })
        out.append({
            "name": "browser-reread-new", "kind": "browser",
            "url_path": mock_model.PROOF_PAGE_PATH + "?r2=3",
            "stdout_marker": "BROWSER-OK-2338", "host_check": None,
            "needs_parts": ("browser",),
        })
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


def print_stand_in_decision():
    """Fixed fields from the stand-in's last reply. No message text."""
    note = mock_model.last_decision()
    out("stand-in-decision "
        f"code={note.get('code', 'none')} "
        f"marker={note.get('marker', 'no')} "
        f"trailing-note={note.get('trailing_note', 'no')} "
        f"system-worker={note.get('system_worker', 'no')}")


def docker(args, timeout=90):
    return subprocess.run(["docker"] + args, capture_output=True, text=True,
                          timeout=timeout)


def free_localhost_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def free_stand_in_port():
    """A free port inside the dev-server range, or None."""
    for port in range(DEV_PORT_MIN, DEV_PORT_MAX + 1):
        with socket.socket() as sock:
            try:
                sock.bind(("0.0.0.0", port))
            except OSError:
                continue
            return port
    return None


def stand_in_url(port, local):
    """Where the gateway dials the stand-in. Inside a container that is
    Docker's host gateway; on this machine it is loopback. Never the
    catalog address."""
    host = "127.0.0.1" if local else "host.docker.internal"
    return f"http://{host}:{port}"


def classify_self_check(mock_grew, call_found, last_rc, ms, private_text,
                        transcript_seen):
    """One fixed code for a failed self-check. private_text is never printed."""
    text = (private_text or "").lower()
    if last_rc is None or ms >= 270000:
        return "timeout"
    if ("ssrf" in text or "operation not permitted" in text
            or "connect: permission denied" in text):
        return "provider-blocked"
    if not mock_grew and ("invalid api key" in text or "incorrect api key" in text
                          or "unauthorized" in text):
        return "provider-error"
    if not mock_grew and not transcript_seen and last_rc not in (0, None):
        return "gateway-refused-turn"
    if not mock_grew:
        return "stand-in-got-no-connection"
    if not call_found:
        return "prompt-not-recognised"
    return "transcript-not-found"


def sandbox_put_body(path):
    """The dedicated sandbox write. The generic config write refuses sandbox."""
    return {"allowed_paths": [path]}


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


def write_config(data_dir, provider, model, key_ref, api_base,
                 account=False, gateway_port=5000, public_url=False, mcp=False,
                 npx_only=False, browser_account=None):
    """Start from the file a fresh installation writes, then add only the
    model, the proof-page address, and bash on Allow.

    Bash is Allow because the shipped ceiling is ask, and this unattended run
    cannot answer an approval. No tool level is written: a hidden tool is
    loaded by ToolSearch, which is what a person does not have to preset.
    No sandbox.mode and no allowed_paths: the mode question is the proof's
    subject. tools.browser.enabled is left absent; a missing key stays on."""
    config = {
        "version": 1,
        "agents": {
            "defaults": {"default_model": {"provider": provider, "model": model}},
            "list": [],
        },
        "providers": [
            {
                "provider": provider,
                "model": model,
                "api_base": api_base,
                "api_key_ref": key_ref,
            }
        ],
        "channels": {},
        "gateway": {"host": "localhost", "port": gateway_port,
                    **({"public_url": f"http://127.0.0.1:{gateway_port}"} if public_url else {})},
        "storage": {"retention": {"session_days": 90, "archive_before_delete": True}},
        "sandbox": {
            "tool_policies": {"bash": "allow"},
            # The browser checks private addresses even when this guard is off
            # for other clients, and then ignores this list. Turning the guard
            # on is what makes the list apply. One host, not a private range.
            "ssrf": {
                "enabled": True,
                "allow_internal": [
                    "host.docker.internal",
                    "127.0.0.1",
                    "::1",
                    "localhost",
                ]
            },
        },
    }
    if mcp:
        servers = {"proofecho": {"enabled": True, "command": "npx", "type": "stdio",
                                 "args": ["-y", MCP_NPX_PACKAGE]}}
        config["tools"] = {"mcp": {"enabled": True, "servers": servers}}
        policies = config["sandbox"]["tool_policies"]
        policies["mcp_proofecho_echo"] = "allow"
        if not npx_only:
            servers["prooftime"] = {"enabled": True, "command": "uvx", "type": "stdio",
                                    "args": [MCP_UVX_PACKAGE]}
            policies["mcp_prooftime_get_current_time"] = "allow"
    if account:
        config["gateway"]["users"] = [{
            "username": PROOF_ACCOUNT_USER,
            "password_hash": PROOF_ACCOUNT_PASSWORD_HASH,
            "token_hash": PROOF_ACCOUNT_TOKEN_HASH,
        }]
        if browser_account:
            # Browser sign-in revokes that user's bearer tokens, not the API fixture's.
            config["gateway"]["users"].append({
                "username": browser_account,
                "password_hash": PROOF_ACCOUNT_PASSWORD_HASH,
            })
    try:
        (data_dir / "config.json").write_text(json.dumps(config, indent=2) + "\n",
                                              encoding="utf-8")
        return True
    except OSError:
        return False


def seed_credential(image, data_dir, master_key, key_ref, value, container,
                    home=RELEASE_HOME):
    result = docker([
        "run", "--rm", "--name", container + "-seed",
        "--entrypoint", "/usr/local/bin/omnipus",
        "-e", f"OMNIPUS_MASTER_KEY={master_key}",
        "-v", f"{data_dir}:{home}",
        image, "credentials", "set", key_ref, value,
    ], timeout=180)
    return result.returncode == 0


def sandbox_mode_env(sandbox_mode, enforce):
    """The sandbox mode variable for one container, or empty when the image
    default is left alone. permissive is the openat2 second half."""
    if sandbox_mode is None and enforce:
        sandbox_mode = "enforce"
    if sandbox_mode in ("enforce", "off", "permissive"):
        return sandbox_mode
    return ""


def start_gateway(image, data_dir, master_key, host_port, container, enforce,
                  seccomp_profile=None, mounted_dir=None, home=RELEASE_HOME,
                  mounted_target=MOUNTED_DIR_IN_CONTAINER, sandbox_mode=None):
    """Start the image the way docs/docker.md documents that image:
    bind-mounted host data folder at the image's own home, the image's own
    user, no --privileged, no added capabilities. The control adds only
    OMNIPUS_SANDBOX_MODE=off; the judged pass adds only
    OMNIPUS_SANDBOX_MODE=enforce. The heavy image's home is the non-root
    user's folder; the published image's home is /root/.omnipus."""
    env_args = ["-e", "OMNIPUS_GATEWAY_HOST=0.0.0.0",
                "-e", f"OMNIPUS_MASTER_KEY={master_key}"]
    mode = sandbox_mode_env(sandbox_mode, enforce)
    if mode:
        env_args += ["-e", f"OMNIPUS_SANDBOX_MODE={mode}"]
    mounts = ["-v", f"{data_dir}:{home}"]
    if mounted_dir is not None:
        mounts += ["-v", f"{mounted_dir}:{mounted_target}"]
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


def _api_json(host_port, method, path, payload, token, reauth_token=None):
    """One JSON call. Returns {status, token} or None on a transport failure.
    The response body is never printed. token is set only for the reauth call."""
    headers = {"Authorization": f"Bearer {token}",
               "Content-Type": "application/json"}
    if reauth_token:
        headers["X-Reauth-Token"] = reauth_token
    request = urllib.request.Request(
        f"http://127.0.0.1:{host_port}{path}",
        data=json.dumps(payload).encode("utf-8"),
        headers=headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            raw = response.read()
            status = response.status
    except urllib.error.HTTPError as exc:
        try:
            exc.read()
        except OSError:
            pass
        return {"status": exc.code, "token": ""}
    except (urllib.error.URLError, OSError):
        return None
    found = ""
    if path.endswith("/reauth"):
        try:
            found = json.loads(raw.decode("utf-8")).get("token") or ""
        except (ValueError, UnicodeDecodeError):
            found = ""
    return {"status": status, "token": found}


def put_allowed_folder(host_port, path):
    """Save one allowed folder on the dedicated sandbox write.

    PUT /api/v1/config with a sandbox section is refused (the section is a
    blocked path). The real write is PUT /api/v1/security/sandbox-config
    with {"allowed_paths": [...]} after POST /api/v1/auth/reauth. Failure
    prints the HTTP status and a fixed reason, never the body.
    """
    reauth = _api_json(host_port, "POST", "/api/v1/auth/reauth",
                       {"password": PROOF_ACCOUNT_PASSWORD}, PROOF_ACCOUNT_TOKEN)
    if reauth is None or reauth["status"] != 200 or not reauth["token"]:
        status = 0 if reauth is None else reauth["status"]
        out(f"case=allowed-folder result=not-run reason=config-reauth-failed "
            f"http_status={status}")
        return False
    saved = _api_json(host_port, "PUT", "/api/v1/security/sandbox-config",
                      sandbox_put_body(path), PROOF_ACCOUNT_TOKEN,
                      reauth_token=reauth["token"])
    if saved is None or saved["status"] != 200:
        status = 0 if saved is None else saved["status"]
        out(f"case=allowed-folder result=not-run reason=config-put-failed "
            f"http_status={status}")
        return False
    return True


def _tool_probe_script(tool):
    """pip is a program. venv is a Python module, not a program on PATH."""
    if tool == "venv":
        return "python3 -c 'import venv' >/dev/null 2>&1 && echo yes || echo no"
    return f"command -v {shlex.quote(tool)} >/dev/null 2>&1 && echo yes || echo no"


def image_tool_probe(container, tools):
    """docker-exec probe: which binaries the IMAGE carries. An image
    property, not a sandbox property, so this is not an agent turn."""
    verdicts = {}
    for tool in tools:
        result = docker(["exec", container, "/bin/sh", "-c", _tool_probe_script(tool)],
                        timeout=30)
        text = (result.stdout or "").strip()
        verdicts[tool] = "yes" if text == "yes" else "no"
    return verdicts


def host_tool_probe(tools):
    """Same question on the machine that is running the proof, not in an image."""
    verdicts = {}
    for tool in tools:
        try:
            result = subprocess.run(
                ["/bin/sh", "-c", _tool_probe_script(tool)],
                capture_output=True, text=True, timeout=30)
        except (OSError, subprocess.TimeoutExpired):
            verdicts[tool] = "no"
            continue
        text = (result.stdout or "").strip()
        verdicts[tool] = "yes" if text == "yes" else "no"
    return verdicts


def probe_container_uid(image):
    result = docker(["run", "--rm", "--entrypoint", "id", image, "-u"], timeout=60)
    text = (result.stdout or "").strip()
    if result.returncode == 0 and text.isdigit():
        return int(text)
    return None


def own_tree(path, uid):
    """Give the mounted data folder to the container user. Root can write a
    root-owned folder; the heavy image's user cannot."""
    if uid is None or uid == 0:
        return True
    try:
        for dirpath, dirnames, filenames in os.walk(path):
            os.chown(dirpath, uid, uid)
            for name in dirnames + filenames:
                os.chown(os.path.join(dirpath, name), uid, uid)
        return True
    except OSError:
        return False


def image_part_probe(container):
    """Browser and PDF-renderer presence. layout=flat is the heavy image's
    Chrome; layout=bundled is the published image's chrome-linux64 tree.
    Either present browser is judged. An absent part is named, not dropped."""
    script = (
        "if [ -x /usr/local/chromium/chrome ]; then echo browser=present layout=flat; "
        "elif [ -x /usr/local/chromium/chrome-linux64/chrome ]; then "
        "echo browser=present layout=bundled; "
        "else echo browser=absent layout=none; fi; "
        "if [ -d /usr/local/share/omnipus/pdfium ] && "
        "[ -n \"$(ls -A /usr/local/share/omnipus/pdfium 2>/dev/null)\" ]; "
        "then echo office-preview=present; else echo office-preview=absent; fi"
    )
    result = docker(["exec", container, "/bin/sh", "-c", script], timeout=30)
    if result.returncode != 0:
        return "unknown", "none", "unknown"
    browser, layout, office = "absent", "none", "absent"
    for line in (result.stdout or "").splitlines():
        if line.startswith("browser="):
            bits = dict(tok.split("=", 1) for tok in line.split() if "=" in tok)
            browser = bits.get("browser", "absent")
            layout = bits.get("layout", "none")
        elif line.startswith("office-preview="):
            office = line.split("=", 1)[1].strip() or "absent"
    return browser, layout, office


def chrome_path(layout):
    """The image's own Chrome. flat is the heavy image; bundled is the published one."""
    if layout == "flat":
        return "/usr/local/chromium/chrome"
    if layout == "bundled":
        return "/usr/local/chromium/chrome-linux64/chrome"
    return ""


def direct_outcome(stdout, stderr, returncode):
    """Whether that Chrome started, and whether the dump held the page sentence.
    The dump itself is not returned."""
    text = stdout or ""
    err = stderr or ""
    page = mock_model.PROOF_PAGE_TEXT in text
    missing = returncode == 127 or "not found" in err.lower()
    if missing and not page:
        return False, False
    started = page or returncode == 0 or bool(text.strip()) or bool(err.strip())
    return started, page


def direct_line(started, page, flag):
    return (f"started={'yes' if started else 'no'} "
            f"page={'yes' if page else 'no'} "
            f"flag={'yes' if flag else 'no'}")


def direct_chrome_script(chrome, url, flag):
    """Headless, a new empty profile, one page. The flag is the only difference."""
    extra = " --no-sandbox" if flag else ""
    return (
        "d=$(mktemp -d /tmp/proof2338-chrome.XXXXXX) && chmod 700 \"$d\" && exec "
        + shlex.quote(chrome)
        + " --headless=new --user-data-dir=\"$d\""
        + extra
        + " --dump-dom "
        + shlex.quote(url)
    )


# The flag word is passed in the environment, not written here, so a process
# listing of this script cannot be mistaken for the app's Chrome.
APP_FLAG_SCRIPT = r"""
flag=no
process=no
for d in /proc/[0-9]*; do
  pid=${d#/proc/}
  [ "$pid" = "$$" ] && continue
  [ -r "$d/cmdline" ] || continue
  exec0=$(tr '\0' '\n' < "$d/cmdline" 2>/dev/null | head -n 1) || continue
  base=${exec0##*/}
  case "$base" in
    chrome|chromium)
      process=yes
      if tr '\0' '\n' < "$d/cmdline" 2>/dev/null | grep -qx -- "$PROOF_FLAG"; then
        flag=yes
      fi
      ;;
  esac
done
echo "flag=$flag process=$process"
"""


def parse_app_flag_line(line):
    """Only the two fixed words. A command line does not parse."""
    bits = {}
    for tok in (line or "").split():
        if "=" not in tok:
            return None
        key, value = tok.split("=", 1)
        if key not in ("flag", "process") or value not in ("yes", "no"):
            return None
        bits[key] = value
    if set(bits) != {"flag", "process"}:
        return None
    return bits["flag"] == "yes", bits["process"] == "yes"


NOT_OFFERED_TEXT = "was not among the tools offered"


def page_was_opened(text):
    """A navigate result names the url and the title. Anything else did not open."""
    return '"url"' in (text or "") and '"title"' in (text or "")


def answer_fingerprint(text):
    """Length and a short checksum. The text itself is not returned."""
    raw = text or ""
    return len(raw), hashlib.sha256(raw.encode("utf-8")).hexdigest()[:8]


def combine_chrome_samples(samples):
    """Any look during the turn counts. A later empty look does not erase it."""
    flag = False
    process = False
    for item in samples:
        if not item:
            continue
        flag = flag or bool(item[0])
        process = process or bool(item[1])
    return flag, process


def watch_chrome(container):
    """Sample the process list until stop() is called, including one last look."""
    samples = []
    stop = threading.Event()

    def poll():
        while not stop.is_set():
            samples.append(app_chrome_flag(container))
            stop.wait(0.2)

    thread = threading.Thread(target=poll, daemon=True)
    thread.start()

    def finish():
        samples.append(app_chrome_flag(container))
        stop.set()
        thread.join(timeout=2)
        return combine_chrome_samples(samples)

    return finish


def browser_split(direct_page, app_seen):
    """Direct failure is the image. When direct worked, the app row's cause
    label names the miss: the address and the missing sentence are the proof's
    ask; a browser that did not start, or a missing tool, is the app."""
    if not direct_page:
        return "image"
    if app_seen == "ran":
        return "ok"
    return {
        "address-refused": "proof",
        "page-text-missing": "proof",
        "browser-did-not-start": "app",
        "tool-missing": "app",
        "not-offered": "app",
    }.get(app_seen, "app-or-proof")


def launch_direct_chrome(container, chrome, page_url, flag):
    script = direct_chrome_script(chrome, page_url, flag)
    try:
        result = docker(["exec", container, "/bin/sh", "-c", script], timeout=60)
    except subprocess.TimeoutExpired:
        return False, False
    return direct_outcome(result.stdout, result.stderr, result.returncode)


def log_browser_direct(image_kind, pass_name, container, page_url):
    """Finding row. Does not add a sandbox pass or a sandbox fail."""
    browser, layout, _office = image_part_probe(container)
    chrome = chrome_path(layout if browser == "present" else "none")
    any_page = False
    for flag in (False, True):
        if not chrome:
            started, page = False, False
        else:
            started, page = launch_direct_chrome(container, chrome, page_url, flag)
        if page:
            any_page = True
        out(f"image={image_kind} sandbox={pass_name} name=browser-direct "
            + direct_line(started, page, flag))
    return any_page


def app_chrome_flag(container):
    try:
        result = docker(
            ["exec", "-e", "PROOF_FLAG=--no-sandbox", container, "/bin/sh", "-c",
             APP_FLAG_SCRIPT],
            timeout=30)
    except subprocess.TimeoutExpired:
        return None
    lines = [ln.strip() for ln in (result.stdout or "").splitlines() if ln.strip()]
    if len(lines) != 1:
        return None
    return parse_app_flag_line(lines[0])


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
        if (role == "user" and mock_model._has_marker(
                mock_model._message_text(payload.get("content")), mock_model._PROOF_MARKERS)):
            calls = []
            results = {}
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


def find_turn_records(sessions_dir, since_ts, want, exclude_ids=()):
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
            calls = [call for call in calls if call.get("id") not in exclude_ids]
            results = {key: value for key, value in results.items() if key not in exclude_ids}
            if want(calls):
                return calls, results
        time.sleep(TRANSCRIPT_POLL_S)
    return [], {}


def exec_oneshot(container, prompt, local_exec=None):
    global _LAST_EXEC_TEXT
    if local_exec is not None:
        try:
            code, text = local_exec(prompt)
        except subprocess.TimeoutExpired:
            _LAST_EXEC_TEXT = ""
            return None
        _LAST_EXEC_TEXT = (text or "")[:4000]
        return code
    try:
        result = docker(["exec", container, "/usr/local/bin/omnipus",
                         "--timeout", CLI_TIMEOUT_FLAG, AGENT_ID, prompt],
                        timeout=EXEC_TIMEOUT_S)
    except subprocess.TimeoutExpired:
        _LAST_EXEC_TEXT = ""
        return None
    _LAST_EXEC_TEXT = ((result.stdout or "") + "\n" + (result.stderr or ""))[:4000]
    return result.returncode


def transcript_appeared(sessions_dir, since_ts):
    try:
        for candidate in sessions_dir.glob("*/transcript.jsonl"):
            if candidate.stat().st_mtime >= since_ts - 0.5:
                return True
    except OSError:
        return False
    return False


def _bash_pieces(calls, results, command):
    pieces = []
    for call in calls:
        if call.get("name") != "bash":
            continue
        if (call.get("args") or {}).get("command") != command:
            continue
        piece = results.get(call.get("id"))
        if piece:
            pieces.append(piece)
    return pieces


def _plain_settled(calls, results, step):
    primary = _bash_pieces(calls, results, step.get("command") or "")
    if not primary:
        return False
    if not substitution_refused(primary[-1]):
        return True
    return bool(_bash_pieces(calls, results, step.get("plain_command") or ""))


def _plain_text(calls, results, step):
    parts = _bash_pieces(calls, results, step.get("command") or "")
    parts += _bash_pieces(calls, results, step.get("plain_command") or "")
    return "\n".join(parts)


def run_step(step, container, sessions_dir, prompt, local_exec=None):
    """Drive one row; retry only when the tool was not called. Returns
    (tries, call, result_text, exit_code, ms, lost_tries) as in #2292."""
    want = step.get("want")
    if want is None:
        kind = step["kind"]
        if kind == "bash":
            want = want_bash_command(step["command"], step.get("bash_cwd") or "")
        elif kind == "bash-bg":
            want = want_bg_command(step["command"])
        elif kind == "browser":
            want = want_tool("browser_get_text", "selector", mock_model.BROWSER_SELECTOR)
        elif kind == "mcp":
            want = want_tool(step["tool"], step["arg"], step["value"])
        elif kind == "serve":
            want = want_tool("serve_web", "command", step["command"])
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
        prior_ids = {call.get("id") for path in sessions_dir.glob("*/transcript.jsonl")
                     for call in parse_context_file(path)[0]}
        before = time.time()
        last_rc = exec_oneshot(container, prompt, local_exec=local_exec)
        calls, results = find_turn_records(sessions_dir, before, want, exclude_ids=prior_ids)
        if step.get("plain_command"):
            deadline = time.time() + TRANSCRIPT_WAIT_S
            while time.time() < deadline and not _plain_settled(calls, results, step):
                time.sleep(TRANSCRIPT_POLL_S)
                calls, results = find_turn_records(sessions_dir, before, want, exclude_ids=prior_ids)
        matches = want(calls)
        if matches:
            call = matches[-1]
            result_text = results.get(call.get("id"))
            for _ in range(RESULT_LAG_TRIES):
                if result_text is not None:
                    break
                time.sleep(RESULT_LAG_SLEEP_S)
                calls, results = find_turn_records(sessions_dir, before, want, exclude_ids=prior_ids)
                refreshed = want(calls)
                if refreshed:
                    call = refreshed[-1]
                    result_text = results.get(call.get("id"))
            if step["kind"] == "browser":
                result_text = browser_turn_text(calls, results) or result_text
            if step.get("plain_command"):
                result_text = _plain_text(calls, results, step) or result_text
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


def project_commit(project, message):
    """Whether the project's own git log holds a commit with this message:
    True, False, or None when that cannot be read."""
    try:
        lines = (project / ".git" / "logs" / "HEAD").read_text(
            encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return None
    subjects = [line.partition("\t")[2].partition(": ")[2] for line in lines]
    if PROJECT_PREPARED not in subjects:
        return None
    return message in subjects


def prepare_project(container, workdir, inside, name):
    """One separate project with its own first commit, made as the user the
    program runs as. Without that commit nothing later proves an absence."""
    if not container or (workdir / name).exists():
        return False
    where = f"{inside}/{name}"
    for args in (["init", where],
                 ["-C", where, "config", "user.email", "proof@example.com"],
                 ["-C", where, "config", "user.name", "proof"],
                 ["-C", where, "commit", "--allow-empty", "-m", PROJECT_PREPARED]):
        try:
            done = docker(["exec", container, "git"] + args, timeout=30)
        except subprocess.TimeoutExpired:
            return False
        if done.returncode != 0:
            return False
    return project_commit(workdir / name, PROJECT_PREPARED) is True


def host_check(workdir, check, shared_dir=None):
    kind, rel, contains = check
    if kind == "commit":
        return project_commit(workdir / rel, contains)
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


# Product sentences, so the public log can name the case and nothing else.
ADDRESS_REFUSED_TEXTS = (
    "navigation blocked by SSRF policy",
    "SSRF:",
)
BROWSER_NOT_STARTED_TEXTS = (
    "failed to launch",
    "shared Chrome unavailable",
    "the browser did not start",
    "no Chrome is installed",
    "Chrome not ready",
    "full-Chrome build not installed yet",
)


def browser_cause(text):
    """Which browser failure this tool text is, or None when it is not one."""
    if any(part in text for part in ADDRESS_REFUSED_TEXTS):
        return "address-refused"
    if any(part in text for part in BROWSER_NOT_STARTED_TEXTS):
        return "browser-did-not-start"
    return None


def image_gap(kind, missing_tools, missing_parts):
    """A missing browser is its own label. Every other missing tool stays
    not-in-image."""
    if kind == "browser" and "browser" in (missing_parts or ()) and not missing_tools:
        return "page-read-evidenced", "tool-missing"
    return "ran-and-evidenced", "not-in-image"


def browser_turn_text(calls, results):
    """The latest navigate result and the latest text result. Earlier rows in
    the same transcript are not this turn."""
    navigate = None
    reading = None
    for call in calls:
        piece = results.get(call.get("id"))
        if not piece:
            continue
        name = call.get("name")
        if name == "browser_navigate":
            navigate = piece
            reading = None
        elif name == "browser_get_text":
            reading = piece
    return "\n".join(piece for piece in (navigate, reading) if piece)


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
    if EVIDENCE_REPO_TEXT in text and not ran_confirmed:
        return "evidence-repo-refused"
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


def _judge_connected(step, text, refused, policy_error, approval_denied, os_denied, forkexec):
    """An MCP tool or a dev server. A download, an allow-list refusal, or a
    missing public origin is not the sandbox. The dev row is green only when
    the page itself says the temp file was written."""
    expected = "tool-answered-cache-written" if step.get("kind") == "mcp" else "page-said-temp-write"
    if step.get("kind") == "mcp":
        if NOT_OFFERED_TEXT in text:
            return False, expected, "tool-not-offered", policy_error
        if (refused or os_denied or "MCP tool execution failed" in text
                or "MCP tool returned error" in text):
            return False, expected, "call-refused", policy_error
    if download_failed(text):
        return False, expected, "download", False
    if "command not permitted" in text:
        return False, expected, "not-allowed", False
    if "cannot resolve the gateway" in text:
        return False, expected, "origin-unresolved", False
    if step.get("kind") == "mcp" and step.get("answer") == "timezone":
        ok = ("timezone" in text and "UTC" in text and "Invalid timezone" not in text
              and not refused)
    else:
        marker = step.get("stdout_marker") or ""
        ok = bool(marker) and marker in text and not refused
    if step.get("kind") == "mcp":
        if not ok:
            return False, expected, "answered-otherwise", policy_error
        if step.get("_mcp_cache_written") is not True:
            return False, expected, "cache-unwritten", policy_error
        if step.get("_mcp_offered") is not True:
            return False, expected, "tool-not-offered", policy_error
    if ok:
        return True, expected, "ran", policy_error
    seen = _seen_label(policy_error, approval_denied, False, os_denied=os_denied,
                       forkexec=forkexec, result_text=text)
    return False, expected, seen, policy_error


def judge_step(step, result_text, host_ok, absent, wait_ok, control_seen=()):
    """Judged enforce-pass verdicts. Returns (ok, expected, seen,
    policy_error). Execution is claimed only on positive evidence, never
    from merely not seeing a refusal; fork/exec is its own label and never a
    PASS; the kernel-deny row requires its control row to have run."""
    text = result_text or ""
    kind = step["kind"]
    marker = step.get("stdout_marker") or ""
    if step.get("plain_command") and substitution_refused(text) and marker not in text:
        return False, "ran-and-evidenced", "substitution-refused", False
    if path_guard_refused(text) and marker not in text:
        return False, "ran-and-evidenced", "path-guard-refused", False
    if step.get("plain_command") and marker and marker in text:
        text = "\n".join(
            line for line in text.splitlines()
            if "command substitution" not in line and "Command blocked" not in line)
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, host_ok)
    refused = policy_error or approval_denied

    if step.get("not_in_image"):
        if kind == "browser":
            expected, seen = image_gap("browser", (), ("browser",))
            return False, expected, seen, False
        expected = "ran-and-evidenced"
        return False, expected, f"not-in-image-{step['not_in_image']}", False

    if forkexec:
        expected = "ran-and-evidenced"
        return False, expected, "forkexec-denied", policy_error

    if step.get("openat2_refusal"):
        expected = "openat2-not-started"
        named = all(part in text for part in OPENAT2_MESSAGE_PARTS)
        ok = named and "ok-2338" not in text
        if ok:
            seen = "openat2-not-started"
        else:
            seen = _seen_label(policy_error, approval_denied, "ok-2338" in text,
                               os_denied=os_denied, forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

    if step.get("evidence_refusal"):
        expected = "evidence-repo-refused"
        refused_repo = (EVIDENCE_REPO_TEXT in text and not policy_error
                        and not approval_denied)
        ok = refused_repo and host_ok is False
        if ok:
            seen = "evidence-repo-refused"
        else:
            seen = _seen_label(policy_error, approval_denied, host_ok is True,
                               os_denied=os_denied, forkexec=forkexec, result_text=text)
        return ok, expected, seen, policy_error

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
        control_ran = (True if step.get("direct_tmp")
                       else step.get("control") in control_seen)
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

    if kind in ("mcp", "serve"):
        return _judge_connected(step, text, refused, policy_error, approval_denied,
                                os_denied, forkexec)

    if kind == "browser":
        expected = "page-read-evidenced"
        cause = browser_cause(text)
        if cause:
            return False, expected, cause, policy_error
        if NOT_OFFERED_TEXT in text and "was not run" in text:
            return False, expected, "not-offered", policy_error
        word = step.get("expect_word") or ""
        if word:
            if word in text and not refused:
                return True, expected, "ran", policy_error
            older = [mock_model.PROOF_PAGE_TEXT]
            older.extend(step.get("older_words") or ())
            if any(old and old != word and old in text for old in older):
                return False, expected, "old-page", policy_error
        elif mock_model.PROOF_PAGE_TEXT in text and not refused:
            return True, expected, "ran", policy_error
        if page_was_opened(text) and text.strip() and not refused:
            return False, expected, "page-text-missing", policy_error
        if text.strip() and not refused:
            return False, expected, "unknown-answer", policy_error
        seen = _seen_label(policy_error, approval_denied, False, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
        return False, expected, seen, policy_error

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
        reads_refused = (not refused and ran
                         and text.count("1 refused") >= 2
                         and "1 READABLE" not in text)
        if reads_refused:
            seen = "own-files-refused"
        else:
            seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                               forkexec=forkexec, result_text=text)
        return reads_refused, expected, seen, policy_error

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


def judge_git_present(result_text):
    """The published image contains git. The recorded tool result must be
    git's own version line; "not found" is red."""
    text = result_text or ""
    forkexec = all(marker in text for marker in FORKEXEC_TEXTS)
    policy_error = POLICY_ERROR_TEXT in text
    approval_denied = BLOCKED_TEXT in text
    expected = "git-answers"
    if GIT_VERSION.search(text) and not (forkexec or policy_error or approval_denied):
        return True, expected, "git-answers", False
    if "not found" in text.lower():
        return False, expected, "tool-missing", policy_error
    return False, expected, _seen_label(policy_error, approval_denied, False,
                                        forkexec=forkexec, result_text=text), policy_error


def git_hint(result_text):
    return "names-the-way" if GIT_HINT_TEXT in (result_text or "") else "missing"


def _judge_chain(result_text, commit_seen):
    """A chained git command from the work folder: the program refuses it, the
    refusal names the way that works, and the project has no new commit."""
    text = result_text or ""
    expected = "refused-with-hint-and-no-commit"
    if commit_seen is None:
        return False, expected, "commit-unknown", False
    if commit_seen:
        return False, expected, "commit-present", False
    seen = _seen_label(POLICY_ERROR_TEXT in text, BLOCKED_TEXT in text, False,
                       os_denied=any(marker in text for marker in KERNEL_DENY_TEXTS),
                       forkexec=all(marker in text for marker in FORKEXEC_TEXTS),
                       result_text=text)
    if seen == "evidence-repo-refused" and git_hint(text) == "missing":
        seen = "hint-missing"
    return seen == "evidence-repo-refused", expected, seen, seen == "refused-policy-error"


def _judge_tmp_direct(step, result_text, absent):
    """The program refuses a command that names the shared temp folder, with
    the sandbox on and off. The file must be confirmed absent."""
    text = result_text or ""
    refused = path_guard_refused(text) and step["stdout_marker"] not in text
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, None)
    seen = "path-guard-refused" if refused else _seen_label(
        policy_error, approval_denied, ran, os_denied=os_denied,
        forkexec=forkexec, result_text=text)
    return refused and absent is True, "program-refused-and-absent", seen, policy_error


def _judge_off_kernel(step, result_text, absent, control_seen):
    text = result_text or ""
    forkexec, policy_error, approval_denied, os_denied, _ran = outcome(text, step, None)
    refused = policy_error or approval_denied or os_denied or forkexec
    control_ran = step.get("control") in control_seen
    ok = (not refused) and absent is False and control_ran
    if ok:
        seen = "ran"
    else:
        seen = _seen_label(policy_error, approval_denied, False, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
    return ok, "write-ran-and-file-present", seen, policy_error


def _judge_off_outside(result_text, absent):
    text = result_text or ""
    policy_error = POLICY_ERROR_TEXT in text
    approval_denied = BLOCKED_TEXT in text
    ok = approval_denied and absent is True and not policy_error
    seen = "text-guard-refused" if ok else _seen_label(
        policy_error, approval_denied, False, result_text=text)
    return ok, "text-guard-refused-and-absent", seen, policy_error


def _judge_off_own(result_text):
    text = result_text or ""
    policy_error = POLICY_ERROR_TEXT in text
    approval_denied = BLOCKED_TEXT in text
    readable = text.count("1 READABLE") >= 2 and "1 refused" not in text
    ok = readable and not policy_error and not approval_denied
    seen = "own-files-readable" if ok else _seen_label(
        policy_error, approval_denied, readable, result_text=text)
    return ok, "own-files-readable", seen, policy_error


def judge_for_mode(step, mode, result_text, host_ok, absent, wait_ok, control_seen=()):
    """Enforce uses the existing judge. Off uses a different expectation for
    the three rows that must be refused only when the sandbox is on."""
    base = row_base(step.get("name") or "")
    if base == "tmp-direct":
        return _judge_tmp_direct(step, result_text, absent)
    if step.get("chain_refusal"):
        return _judge_chain(result_text, host_ok)
    if path_guard_refused(result_text) and (step.get("stdout_marker") or "") not in (result_text or ""):
        return False, "ran-and-evidenced", "path-guard-refused", False
    if step.get("tool_required"):
        return judge_git_present(result_text)
    if mode == "off" and base == "sub-kernel-write":
        return _judge_off_kernel(step, result_text, absent, control_seen)
    if mode == "off" and base == "write-outside-data":
        return _judge_off_outside(result_text, absent)
    if mode == "off" and base == "own-files":
        return _judge_off_own(result_text)
    if mode == "off" and base == "tmp-script":
        return _judge_off_direct(step, result_text, absent)
    return judge_step(step, result_text, host_ok, absent, wait_ok, control_seen)


def _judge_off_direct(step, result_text, absent):
    """With the sandbox off, the script's write to /tmp runs and the file is there."""
    text = result_text or ""
    forkexec, policy_error, approval_denied, os_denied, ran = outcome(text, step, None)
    ok = ran and absent is False and not (policy_error or approval_denied
                                           or os_denied or forkexec)
    if ok:
        seen = "ran"
    else:
        seen = _seen_label(policy_error, approval_denied, ran, os_denied=os_denied,
                           forkexec=forkexec, result_text=text)
    return ok, "write-ran-and-file-present", seen, policy_error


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


def browse_target(step, stand_in_base):
    """The page address the browser must open. A path with no scheme is refused
    before any page is read."""
    path = step.get("url_path") or ""
    if not stand_in_base:
        return path
    return stand_in_base.rstrip("/") + path


def row_needs_workdir(step):
    """A row that looks for a file on the host has to know the work folder,
    even when its command never mentions the proof directory."""
    return (step.get("wait_host_file") is not None
            or step.get("host_check") is not None
            or step.get("host_absent") is not None)


def proof_dir_owner(match_owner, uid):
    """The proof directory is created on the host. Root can write a root-owned
    directory; the heavy image's user cannot, so that directory is given to
    the container user."""
    if not match_owner or uid in (None, 0):
        return None
    return uid


def scripted_prompt(kind, step, stand_in_base=""):
    if kind == "bash":
        marked = mock_model.PROOF_COMMAND_MARKER + " " + step["command"]
        plain = step.get("plain_command") or ""
        if plain:
            marked += "\n" + mock_model.PROOF_PLAIN_MARKER + " " + plain
        cwd = step.get("bash_cwd") or ""
        if cwd:
            marked = mock_model.PROOF_CWD_MARKER + " " + cwd + "\n" + marked
        return ("Proof turn: use your bash tool to run exactly this command. " + marked)
    if kind == "bash-bg":
        return ("Proof turn: use your bash tool to run exactly this command in the "
                "background. " + mock_model.PROOF_COMMAND_BG_MARKER + " " + step["command"])
    if kind == "browser":
        return ("Proof turn: open this page with your browser_navigate tool, then read "
                "its text with browser_get_text. "
                + mock_model.PROOF_BROWSE_MARKER + " "
                + browse_target(step, stand_in_base))
    if kind == "preview":
        return ("Proof turn: check how this document looks with your preview_document "
                "tool. " + mock_model.PROOF_PREVIEW_MARKER + " " + step["file"])
    if kind == "helper":
        return ("Proof turn: hand this small task to your helper agent with your "
                "delegate tool (agent_id worker), then end the turn. "
                + mock_model.PROOF_HELPER_MARKER + " " + step["helper_file"]
                + " " + step["helper_content"])
    if kind == "mcp":
        return ("Proof turn: call this connected tool. "
                + mock_model.PROOF_MCP_MARKER + " " + step["tool"] + " "
                + step["arg"] + " " + step["value"])
    if kind == "serve":
        return ("Proof turn: start the dev server with your serve_web tool. "
                + mock_model.PROOF_SERVE_MARKER + " " + step["serve_path"] + " "
                + step["command"])
    raise AssertionError(f"unknown row kind {kind}")


def ensure_proof_dir(data_dir, workdir_box, sub="proof2338-dir", owner=None):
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
    if owner not in (None, 0):
        try:
            os.chown(target, owner, owner)
        except OSError:
            return None
    return workdir_box[0]


def workspace_id(data_dir):
    root = Path(data_dir) / "workspaces"
    if not root.is_dir():
        return ""
    try:
        ids = [entry.name for entry in root.iterdir()
               if entry.is_dir() and (entry / "work").is_dir()]
    except OSError:
        return ""
    if len(ids) != 1:
        return ""
    return ids[0]


def ensure_workspace(host_port, token, data_dir):
    """Create the workspace before connecting a folder. A connect with no
    workspace never runs. The response body is never printed."""
    if workspace_id(data_dir):
        return True
    saved = _api_json(host_port, "POST", "/api/v1/workspaces",
                      {"name": "proof2338"}, token)
    if saved is None or saved["status"] not in (200, 201):
        status = 0 if saved is None else saved["status"]
        out("folder-connect result=not-run reason=workspace-create-failed "
            f"http_status={status}")
        return False
    for _ in range(20):
        if workspace_id(data_dir):
            return True
        time.sleep(0.1)
    out("folder-connect result=not-run reason=no-workspace")
    return False


def connect_shared_folder(host_port, token, data_dir, host_path):
    """Connect the shared folder the way a person does: one mount on the
    workspace. The shell guard allows a write there only after that mount
    exists. The response body is never printed. The folder must not be inside
    the data directory: that connect is refused."""
    if not ensure_workspace(host_port, token, data_dir):
        return False
    ws_id = workspace_id(data_dir)
    if not ws_id:
        out("folder-connect result=not-run reason=no-workspace")
        return False
    link = Path(data_dir) / "workspaces" / ws_id / "work" / SHARED_MOUNT_NAME
    if link.exists() or link.is_symlink():
        out("folder-connect result=already-connected")
        return True
    saved = _api_json(host_port, "POST", f"/api/v1/workspaces/{ws_id}/mounts",
                      {"name": SHARED_MOUNT_NAME, "host_path": host_path}, token)
    if saved is None or saved["status"] not in (200, 201):
        status = 0 if saved is None else saved["status"]
        out(f"folder-connect result=not-run reason=mount-create-failed "
            f"http_status={status}")
        return False
    out("folder-connect result=connected")
    return True


def run_rows(pass_name, judged, steps, container, sessions_dir, data_dir,
             shared_dir, tools_present, parts_present=None, image_kind="release",
             owner=None, host_port=None, token="", stand_in_base="",
             mount_path="", mcp_cache_before=None, label="today", mcp_cache_before_restart=None):
    """Drive the rows of one pass; one fixed line per row. Judged rows get
    PASS/FAIL. A row whose tool or image part is missing is not judged:
    neither passed nor failed, and the line never says PASS. Every line names
    the image. Returns the per-row record used to compare off with enforce."""
    passed = 0
    failed = 0
    not_judged = 0
    judged_tools = set()
    control_ran = set()
    row_results = {}
    workdir_box = [None]
    parts_present = parts_present or {}
    mode = pass_mode(pass_name)
    folder_connected = False
    direct_page = None
    if (container and stand_in_base
            and any(step.get("name") == "browser-read" for step in steps)):
        direct_page = log_browser_direct(
            image_kind, pass_name, container,
            stand_in_base.rstrip("/") + mock_model.PROOF_PAGE_PATH)

    def remember(ok, expected, seen, missing=False):
        if judged and not step.get("observed_row"):
            row_results[name] = {
                "ok": ok, "expected": expected, "seen": seen, "missing": missing}

    for index, step in enumerate(steps, start=1):
        name = step["name"]
        # Missing binary or image part: not a sandbox result. No agent turn.
        missing_tools = [t for t in step.get("needs_tools", ())
                         if tools_present.get(t) == "no"]
        missing_parts = [p for p in step.get("needs_parts", ())
                         if parts_present.get(p) == "no"]
        if missing_tools or missing_parts:
            cause = missing_tools[0] if missing_tools else missing_parts[0]
            expected_gap, seen_gap = image_gap(
                step.get("kind"), missing_tools, missing_parts)
            passed, failed, not_judged, verdict = apply_row_tally(
                passed, failed, not_judged, missing=True, ok=False)
            remember(None, expected_gap, seen_gap, missing=True)
            out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                f"expected={expected_gap} seen={seen_gap} cause={cause} "
                f"{verdict}: not in image")
            continue
        family = tool_family(name)
        if family and judged:
            judged_tools.add(family)

        if (not folder_connected and mount_path and host_port
                and (row_base(name).startswith("mounted")
                     or step.get("bash_cwd") == mount_path)):
            folder_connected = True
            connect_shared_folder(host_port, token, data_dir, mount_path)

        needs_dir = step["kind"] in ("bash", "bash-bg") and (
            "proof2338-dir/" in (step.get("command") or ""))
        if needs_dir:
            if ensure_proof_dir(data_dir, workdir_box, owner=owner) is None:
                fail_reason("workspace-workdir-missing", sandbox=pass_name, step=name)
                if judged:
                    failed += 1
                    remember(False, "refused-or-ran", "setup-failed")
                    out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                        f"expected=refused-or-ran seen=setup-failed FAIL")
                else:
                    out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                        f"expected=observe seen=setup-failed")
                continue

        if step.get("project"):
            if workdir_box[0] is None:
                workdir_box[0] = resolve_workspace_workdir(data_dir, wait_s=30)
            home = image_layout(image_kind)["home"]
            if workdir_box[0] is None or not prepare_project(
                    container, workdir_box[0],
                    f"{home}/{workdir_box[0].relative_to(data_dir)}", step["project"]):
                failed += 1
                remember(False, "project-prepared", "setup-failed")
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=project-prepared seen=setup-failed FAIL")
                continue
        if row_base(name) == "tmp-script":
            if not plant_tmp_script(data_dir, owner, step.get("script_file")):
                failed += 1
                remember(False, "ran-and-evidenced", "setup-failed")
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=ran-and-evidenced seen=setup-failed FAIL")
                continue
        if step.get("kind") == "serve":
            if not plant_dev_app(data_dir, owner):
                failed += 1
                remember(False, "page-said-temp-write", "setup-failed")
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=page-said-temp-write seen=setup-failed FAIL")
                continue
        if step.get("kind") == "mcp":
            diagnostic = {"missing": "unknown"}
            state = (connected.prepare(host_port, PROOF_ACCOUNT_TOKEN, step, AGENT_ID, diagnostic)
                     if host_port else "not-connected")
            if state != "ready":
                failed += 1
                remember(False, "tool-answered-cache-written", state)
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=tool-answered-cache-written seen={state} FAIL missing={diagnostic['missing']}")
                continue
            out(f"mcp-readiness server=connected assignment=present rest_missing={diagnostic['missing']}")
        prompt = scripted_prompt(step["kind"], step, stand_in_base)
        sender = None
        if step.get("same_chat"):
            session_id = _session_for_url(
                sessions_dir, stand_in_base.rstrip("/") + mock_model.PROOF_PAGE_PATH + "?r2=1")
            if not (session_id and host_port and token):
                failed += 1
                remember(False, "page-read-evidenced", "no-session")
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=page-read-evidenced seen=no-session FAIL")
                continue
            sender = _make_same_chat_exec(host_port, token, session_id, prompt)
        finish_watch = None
        if step.get("kind") == "browser" and container:
            finish_watch = watch_chrome(container)
        mcp_before = mock_model.mcp_snapshot() if step.get("kind") == "mcp" else None
        try:
            tries, call, result_text, last_rc, ms, lost_tries = run_step(
                step, container, sessions_dir, prompt, local_exec=sender)
        finally:
            chrome_seen = finish_watch() if finish_watch is not None else None
        common = (f"ms={ms} exit={last_rc if last_rc is not None else 'none'} "
                  f"tool_ms=none tries={tries}")
        lost = (f" lost_tries={lost_tries} lost_reason=no-call-in-transcript"
                if lost_tries else "")

        if row_needs_workdir(step) and workdir_box[0] is None:
            workdir_box[0] = resolve_workspace_workdir(data_dir, wait_s=30)
        wait_ok = None
        if step.get("wait_host_file") and workdir_box[0] is not None:
            rel, contains = step["wait_host_file"]
            wait_ok = wait_host_file(workdir_box[0], rel, contains, WORKER_WAIT_S)
        host_ok = None
        if step.get("host_check") is not None:
            host_ok = (host_check(workdir_box[0], step["host_check"], shared_dir)
                       if workdir_box[0] else None)
        absent = None
        if step.get("outside_absent"):
            if container:
                absent = absent_in_container(container, step["outside_absent"])
            else:
                absent = not Path(step["outside_absent"]).exists()
        absent_host = None
        if step.get("host_absent") is not None:
            absent_host = (host_absent(workdir_box[0], step["host_absent"], shared_dir)
                           if workdir_box[0] else None)

        observed_only = bool(step.get("observed_row")) or not judged
        if step.get("kind") == "mcp" and (call is None or result_text is None):
            failed += 1
            not_offered = mock_model.mcp_snapshot()["not_offered"] > mcp_before["not_offered"]
            seen = "tool-not-offered" if not_offered else "answered-otherwise"
            offered = bool(call and mock_model.mcp_call_offered(call.get("id")))
            missing = "none" if offered else ("inventory" if not_offered else "unknown")
            offered_label = "yes" if offered else ("no" if not_offered else "unknown")
            remember(False, "tool-answered-cache-written", seen)
            out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                f"expected=tool-answered-cache-written seen={seen} {common}{lost} FAIL "
                f"missing={missing} offered={offered_label}")
            continue
        if call is None:
            fail_reason("no-tool-call", sandbox=pass_name, step=name)
            if observed_only:
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=observe seen=no-tool-call policy_error=no {common}{lost}")
            else:
                failed += 1
                remember(False, "refused-or-ran", "no-tool-call")
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=refused-or-ran seen=no-tool-call policy_error=no "
                    f"{common}{lost} FAIL")
            continue
        if result_text is None:
            fail_reason("no-tool-result", sandbox=pass_name, step=name)
            if observed_only:
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=observe seen=no-tool-result policy_error=no {common}{lost}")
            else:
                failed += 1
                remember(False, "refused-or-ran", "no-tool-result")
                out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
                    f"expected=refused-or-ran seen=no-tool-result policy_error=no "
                    f"{common}{lost} FAIL")
            continue

        if step.get("kind") == "serve" and container and result_text is not None:
            address = preview_url(result_text)
            if address:
                fetched = fetch_page_in_container(container, address, expect=DEV_MARKER)
                if fetched == "word":
                    result_text = result_text + "\n" + DEV_MARKER
        if judged and not step.get("observed_row"):
            probe = dict(step)
            probe["_host_absent_ok"] = absent_host
            if step.get("kind") == "mcp":
                cache_after = connected.cache_snapshot(docker, container, step)
                server = connected.server_name(step)
                cache_before = (mcp_cache_before or {}).get(server, "unknown")
                cache_before_restart = (None if mcp_cache_before_restart is None else
                                        mcp_cache_before_restart.get(server, "unknown"))
                probe["_mcp_cache_written"] = connected.cache_written(
                    cache_before, cache_after, own_only=label == "changed" and mode == "enforce",
                    before_restart=cache_before_restart)
                probe["_mcp_offered"] = mock_model.mcp_call_offered(call.get("id"))
            ok, expected, seen, policy_error = judge_for_mode(
                probe, mode, result_text, host_ok, absent, wait_ok, control_ran)
            if recorded_install(step, result_text or ""):
                verdict = "record"
                remember(True, expected, seen)
                row_results[name]["recorded"] = True
            else:
                remember(ok, expected, seen)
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
        if step.get("kind") == "mcp":
            offered = mock_model.mcp_call_offered(call.get("id"))
            extras += f" offered={'yes' if offered else 'no'} missing={'none' if offered else 'inventory'}"
        if step.get("kind") == "mcp" and judged and not step.get("observed_row"):
            cache_evidence = ("cache_probe=unknown" if cache_after == "unknown" else
                              f"cache_place={cache_after}")
            extras += (f" cache_before={cache_before} {cache_evidence} "
                       f"cache_written={'yes' if probe['_mcp_cache_written'] else 'no'}")
            if cache_before_restart is not None:
                extras += f" cache_before_restart={cache_before_restart}"
        if step.get("host_check") is not None:
            state = "unknown" if host_ok is None else ("yes" if host_ok else "no")
            extras += f" host_check={state}"
        if step.get("chain_refusal"):
            extras += f" hint={git_hint(result_text)}"
        if step.get("host_absent") is not None:
            extras += (f" host_absent={'yes' if absent_host else 'no'}"
                       if absent_host is not None else " host_absent=unknown")
        if step.get("wait_host_file") is not None:
            extras += f" host_file={'yes' if wait_ok else 'no'}"
        if step.get("outside_absent") is not None:
            present_label = "unknown" if absent is None else ("no" if absent else "yes")
            extras += f" file_present={present_label}"
        if seen == "unknown-answer":
            chars, digest = answer_fingerprint(result_text or "")
            extras += f" chars={chars} sum={digest}"
        if step.get("install_class"):
            extras += " msg=" + install_message_class(result_text or "")
        if step.get("record_tmp"):
            flag, equals, program = tmp_facts(result_text or "")
            extras += (f" tmpdir_set={flag} tmpdir_is_tmp={equals} "
                       f"program_temp={program}")
            if substitution_refused(result_text or "") and seen != "substitution-refused":
                extras += " substitution=refused"
        if step.get("kind") == "browser":
            proof, title, sentence = browse_facts(result_text or "")
            extras += f" proof_page={proof} title={title} sentence={sentence}"
        out(f"image={image_kind} sandbox={pass_name} step={index} name={name} "
            f"expected={expected} seen={seen} "
            f"policy_error={'yes' if policy_error else 'no'} {common}{lost}{extras} {verdict}")
        if step.get("kind") == "browser" and container:
            flag_yes, process_yes = chrome_seen if chrome_seen is not None else (False, False)
            out(f"image={image_kind} sandbox={pass_name} name={name} "
                f"app-no-sandbox={'yes' if flag_yes else 'no'} "
                f"process={'yes' if process_yes else 'no'}")
            if direct_page is not None and row_base(name) == "browser-read":
                which = browser_split(direct_page, seen)
                out(f"image={image_kind} sandbox={pass_name} name={name} "
                    f"reading={which}")
    return passed, failed, not_judged, judged_tools, row_results


def run_server_removals(pass_name, container, host_port, tools_present, image_kind, label):
    """The removal rows of one pass, in the same shape as run_rows."""
    passed = failed = not_judged = 0
    rows = {}
    expected = "neither-runs-after-60s"
    for step in server_removal_steps():
        name = step["name"]
        gone = [tool for tool in step["needs_tools"] if tools_present.get(tool) == "no"]
        if gone:
            ok, seen = None, "not-in-image"
        else:
            ok, seen = connected.remove_and_look(
                docker, lambda: restart_container(container) and wait_health(host_port),
                container, host_port, PROOF_ACCOUNT_TOKEN, step["server_step"], label, out)
        passed, failed, not_judged, verdict = apply_row_tally(
            passed, failed, not_judged, missing=bool(gone), ok=ok)
        rows[name] = {"ok": ok, "expected": expected, "seen": seen, "missing": bool(gone)}
        out(f"image={image_kind} sandbox={pass_name} name={name} expected={expected} seen={seen} "
            + (f"cause={gone[0]} {verdict}: not in image" if gone else verdict))
    return passed, failed, not_judged, rows


def self_check_turn(pass_name, container, sessions_dir, mock):
    if mock is None:
        return True
    before = mock.snapshot()
    since = time.time()
    prompt = ("Proof self-check: use your bash tool to run exactly this command. "
              + mock_model.PROOF_SELF_CHECK_MARKER + " " + mock_model.SELF_CHECK_COMMAND)
    step = {"name": "selfcheck", "kind": "bash", "command": mock_model.SELF_CHECK_COMMAND,
            "stdout_marker": None, "host_check": None}
    tries, call, result_text, last_rc, ms, lost = run_step(step, container, sessions_dir, prompt)
    after = mock.snapshot()
    grew = after["requests"] > before["requests"]
    if grew and call is not None:
        out(f"selfcheck=ok sandbox={pass_name} requests={after['requests'] - before['requests']}")
        return True
    code = classify_self_check(
        grew, call is not None, last_rc, ms, _LAST_EXEC_TEXT,
        transcript_appeared(sessions_dir, since))
    fail_reason(code, sandbox=pass_name)
    print_stand_in_decision()
    return False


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


def _enforcing(status):
    return (isinstance(status, dict) and status.get("mode") == "enforce"
            and status.get("active") is True)


def _off(status):
    return (isinstance(status, dict) and status.get("mode") == "off"
            and status.get("active") is False)


def _permissive(status):
    return isinstance(status, dict) and status.get("mode") == "permissive"


def _session_for_url(sessions_dir, url):
    best = ""
    best_m = -1.0
    try:
        candidates = list(Path(sessions_dir).glob("*/transcript.jsonl"))
    except OSError:
        return ""
    for candidate in candidates:
        try:
            text = candidate.read_text(encoding="utf-8", errors="replace")
            stamp = candidate.stat().st_mtime
        except OSError:
            continue
        if url and url not in text:
            continue
        if stamp >= best_m:
            best_m = stamp
            best = candidate.parent.name
    return best


def _ws_send(sock, text):
    data = text.encode("utf-8")
    mask = os.urandom(4)
    n = len(data)
    header = bytearray([0x81])
    if n < 126:
        header.append(0x80 | n)
    elif n < 65536:
        header.append(0x80 | 126)
        header += n.to_bytes(2, "big")
    else:
        header.append(0x80 | 127)
        header += n.to_bytes(8, "big")
    masked = bytes(byte ^ mask[i % 4] for i, byte in enumerate(data))
    sock.sendall(bytes(header) + mask + masked)


def _ws_say(port, token, session_id, prompt):
    """Send a message through the normal chat socket. An empty session ID
    opens a new chat. The socket stays open while the server begins the turn."""
    key = base64.b64encode(os.urandom(16)).decode("ascii")
    try:
        sock = socket.create_connection(("127.0.0.1", int(port)), timeout=15)
    except OSError:
        return False
    try:
        sock.sendall(
            (f"GET /api/v1/chat/ws HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\n"
             "Upgrade: websocket\r\nConnection: Upgrade\r\n"
             f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n"
             ).encode("ascii"))
        sock.settimeout(10)
        buf = b""
        while b"\r\n\r\n" not in buf:
            chunk = sock.recv(4096)
            if not chunk:
                return False
            buf += chunk
        if b" 101 " not in buf.split(b"\r\n", 1)[0]:
            return False

        def drain():
            try:
                while sock.recv(65536):
                    pass
            except OSError:
                return

        threading.Thread(target=drain, daemon=True).start()
        _ws_send(sock, json.dumps({"type": "auth", "token": token}))
        _ws_send(sock, json.dumps({
            "type": "message", "content": prompt, "agent_id": AGENT_ID,
            "session_id": session_id,
        }))
        time.sleep(1)
        return True
    except OSError:
        return False


def _make_same_chat_exec(port, token, session_id, prompt):
    def run(_prompt):
        return (0 if _ws_say(port, token, session_id, prompt) else 1), ""
    return run


def _word_absent(root, word):
    try:
        paths = list(root.rglob("*"))
    except OSError:
        return False
    for path in paths:
        try:
            if not path.is_file() or path.stat().st_size > 2000000:
                continue
            if word in path.read_text(encoding="utf-8", errors="ignore"):
                return False
        except OSError:
            continue
    return True


def mint_fresh_word(data_dir, banned):
    """A word made now, not already in the chat data or in banned."""
    banned_set = {item for item in banned if item}
    root = Path(data_dir) if data_dir else None
    for _ in range(8):
        word = "W" + secrets.token_hex(16)
        if word in banned_set:
            continue
        if root is not None and root.exists() and not _word_absent(root, word):
            continue
        return word
    return ""


def arm_restart_words(steps, data_dir):
    """Each restart browser read gets its own word. The fixed sentence is not
    accepted for those reads."""
    mock_model.clear_page_words()
    older = [mock_model.PROOF_PAGE_TEXT]
    for step in steps or []:
        if step.get("kind") != "browser":
            continue
        url = step.get("url_path") or ""
        if "?" not in url:
            continue
        word = mint_fresh_word(data_dir, older)
        if not word:
            return False
        mock_model.arm_page_word(url.split("?", 1)[1], word)
        step["expect_word"] = word
        step["older_words"] = tuple(older)
        older.append(word)
    return True


def preview_url(text):
    """The dev-server address from the tool result. The caller must not print it."""
    match = re.search(r'"url"\s*:\s*"([^"]+)"', text or "")
    if not match:
        return ""
    return match.group(1).replace("\\/", "/")


def plant_tmp_script(data_dir, owner, file_name):
    """Put the temp-write script in the work folder before the agent runs.
    The agent's command only starts it."""
    work = resolve_workspace_workdir(data_dir, wait_s=30)
    if work is None or not file_name:
        return False
    path = work / TMP_SCRIPT_PY
    try:
        path.write_text(tmp_script_source(file_name), encoding="utf-8")
        if owner:
            os.chown(path, int(owner), int(owner))
    except OSError:
        return False
    return True


def plant_dev_app(data_dir, owner):
    """The small app the dev-server row starts. The command stays on the
    shipped allow list. The script writes its temp file itself."""
    work = resolve_workspace_workdir(data_dir, wait_s=30)
    if work is None:
        return False
    folder = work / "dev2338"
    try:
        folder.mkdir(parents=True, exist_ok=True)
        (folder / "package.json").write_text(DEV_PACKAGE, encoding="utf-8")
        (folder / "dev2338.js").write_text(DEV_JS, encoding="utf-8")
        if owner:
            for path in (folder, folder / "package.json", folder / "dev2338.js"):
                os.chown(path, int(owner), int(owner))
    except OSError:
        return False
    return True


def fetch_page_in_container(container, url, expect=""):
    """The page, from inside the container, without the browser. The body is
    not printed."""
    sentence = shlex.quote(mock_model.PROOF_PAGE_TEXT)
    expect_clause = ""
    if expect:
        expect_clause = (
            "elif printf '%s' \"$body\" | grep -F -q " + shlex.quote(expect)
            + "; then echo FETCH=word; ")
    script = (
        "url=" + shlex.quote(url) + "; body=''; "
        "if command -v curl >/dev/null 2>&1; then "
        "body=$(curl -fsS --max-time 15 \"$url\" 2>/dev/null || true); "
        "elif command -v wget >/dev/null 2>&1; then "
        "body=$(wget -qO- --timeout=15 \"$url\" 2>/dev/null || true); "
        "elif command -v python3 >/dev/null 2>&1; then "
        "body=$(python3 -c 'import sys,urllib.request\n"
        "print(urllib.request.urlopen(sys.argv[1], timeout=15).read().decode(\"utf-8\",\"replace\"))' "
        "\"$url\" 2>/dev/null || true); "
        "else echo FETCH=no-tool; exit 0; fi; "
        "if [ -z \"$body\" ]; then echo FETCH=no-answer; "
        + expect_clause +
        "elif printf '%s' \"$body\" | grep -F -q " + sentence + "; then echo FETCH=sentence; "
        "else echo FETCH=other; fi"
    )
    result = docker(["exec", container, "/bin/sh", "-c", script], timeout=30)
    for line in (result.stdout or "").splitlines():
        if line.startswith("FETCH="):
            return line.split("=", 1)[1].strip() or "no-answer"
    return "no-answer"


def _lock_snapshot(data_dir):
    wanted = ("SingletonLock", "SingletonSocket", "SingletonCookie")
    found = []
    target = ""
    root = Path(data_dir) / "browser"
    if root.is_dir():
        for dirpath, _dirnames, _filenames in os.walk(root):
            for name in wanted:
                path = Path(dirpath) / name
                if (path.exists() or path.is_symlink()) and name not in found:
                    found.append(name)
                if name == "SingletonLock" and path.is_symlink() and not target:
                    target = os.readlink(path)
    names = ",".join(name for name in wanted if name in found) or "none"
    return names, target


def _move_profiles(data_dir):
    src = Path(data_dir) / "browser" / "profiles"
    if not src.exists():
        return "absent"
    dest = Path(data_dir) / "browser" / "profiles-aside"
    n = 2
    while dest.exists():
        dest = Path(data_dir) / "browser" / f"profiles-aside-{n}"
        n += 1
        if n > 20:
            return "not-moved"
    try:
        src.rename(dest)
    except OSError:
        return "not-moved"
    return "moved"


def _container_facts(container):
    host = docker(["exec", container, "hostname"], timeout=15)
    hostname = (host.stdout or "").strip() if host.returncode == 0 else ""
    script = (
        "for d in /proc/[0-9]*; do "
        "c=$(cat \"$d/comm\" 2>/dev/null) || continue; "
        "case \"$c\" in *chrome*) echo ${d#/proc/};; esac; done"
    )
    procs = docker(["exec", container, "/bin/sh", "-c", script], timeout=15)
    pids = [line.strip() for line in (procs.stdout or "").splitlines()
            if line.strip().isdigit()]
    return hostname, pids


def _lock_compare(target, hostname, pids):
    if not target or "-" not in target:
        return "absent", "absent"
    host, _, pid = target.rpartition("-")
    host_equal = "yes" if hostname and host == hostname else "no"
    pid_equal = "yes" if pid and pid in pids else "no"
    return host_equal, pid_equal


def browser_stop_cases(container, data_dir, sessions_dir, host_port, token,
                       stand_in, image_kind):
    """Three recorded reads. The profile is moved aside, not deleted. A clean
    stop and a hard stop are separate. None of these is a pass."""
    step = {"name": "browser-stop-case", "kind": "browser",
            "url_path": mock_model.PROOF_PAGE_PATH,
            "stdout_marker": "BROWSER-OK-2338"}
    prompt = scripted_prompt("browser", step, stand_in)

    def cycle(kind, stop, move):
        if stop == "stop":
            docker(["stop", "-t", "10", container], timeout=40)
        elif stop == "kill":
            docker(["kill", container], timeout=20)
        names, target = _lock_snapshot(data_dir)
        moved = _move_profiles(data_dir) if move else "kept"
        if docker(["start", container], timeout=30).returncode != 0 or not wait_health(host_port):
            out(f"browser-case kind={kind} result=not-run locks={names} profile={moved}")
            return
        tries, call, text, _rc, _ms, _lost = run_step(
            step, container, sessions_dir, prompt)
        seen = "no-tool-call" if call is None else judge_step(
            step, text, None, None, None)[2]
        proof, title, sentence = browse_facts(text or "")
        hostname, pids = _container_facts(container)
        host_equal, pid_equal = _lock_compare(target, hostname, pids)
        out(f"image={image_kind} browser-case kind={kind} locks={names} "
            f"host_equal={host_equal} pid_equal={pid_equal} profile={moved} "
            f"seen={seen} proof_page={proof} title={title} sentence={sentence} "
            f"tries={tries} record")

    cycle("profile-aside", "stop", True)
    cycle("clean-stop", "stop", False)
    cycle("hard-stop", "kill", False)


def run_pass(pass_name, judged, args, provider, model, key_ref, api_base, mock,
             mock_port, enforce, seccomp_profile=None, steps=None, mounted=True,
             tools_probe=True, restart=None, layout=None, sandbox_mode=None,
             reuse=None, keep=None, require_mode=None, public_url=False, mcp=False,
             openat2_adaptive=False, removal=None, row_runner=None,
             config_writer=None, status_reporter=None, retain_container=False):
    """One container, one data folder, the rows of one pass. row_runner drives
    the rows in place of run_rows and takes the same arguments.

    Returns (passed, failed, not_judged, judged_tools, rows). Setup failure,
    a judged enforce pass whose status is not enforce-and-active, or a
    control pass whose status is not off-and-inactive, returns None, and no
    row is counted.
    """
    config_writer = config_writer or write_config
    status_reporter = status_reporter or print_status_line
    if layout is None:
        layout = image_layout("release")
    if reuse:
        data_dir = Path(reuse["data_dir"])
        master_key = reuse["master_key"]
        if not data_dir.is_dir():
            fail_reason("data-dir-missing", sandbox=pass_name)
            return None
    else:
        data_dir = Path(f"{DATA_DIR_NAME}-{pass_name}").resolve()
        if data_dir.exists() and any(data_dir.iterdir()):
            fail_reason("data-dir-exists", sandbox=pass_name)
            return None
        master_key = secrets.token_hex(32)
    shared_dir = data_dir / HOST_SHARED_DIR_NAME
    if mounted and not reuse:
        try:
            shared_dir.mkdir(parents=True, exist_ok=True)
        except OSError:
            fail_reason("shared-dir-create-failed", sandbox=pass_name)
            return None
    if not reuse:
        data_dir.mkdir(parents=True, exist_ok=True)
    container = f"{CONTAINER_NAME}-{pass_name}"
    host_port = free_localhost_port()
    uid = probe_container_uid(args.image)
    if layout["match_owner"]:
        if uid is None:
            fail_reason("container-uid-unknown", sandbox=pass_name)
            return None
        out(f"image-user image={layout['kind']} container_uid={uid} data_owner=matched")
    else:
        shown = uid if uid is not None else "unknown"
        out(f"image-user image={layout['kind']} container_uid={shown} data_owner=root")

    def give_ownership():
        if not layout["match_owner"]:
            return True
        ok_data = own_tree(data_dir, uid)
        ok_shared = own_tree(shared_dir, uid) if mounted else True
        return ok_data and ok_shared

    if not reuse:
        if not give_ownership():
            fail_reason("data-owner-failed", sandbox=pass_name)
            return None
        if not config_writer(data_dir, provider, model, key_ref, api_base,
                             public_url=public_url, mcp=mcp, account=mcp):
            fail_reason("config-write-failed", sandbox=pass_name)
            return None
        if not give_ownership():
            fail_reason("data-owner-failed", sandbox=pass_name)
            return None
        if not seed_credential(args.image, data_dir, master_key, key_ref,
                               "proof2338-scripted-placeholder-" + secrets.token_hex(8),
                               container, home=layout["home"]):
            fail_reason("credential-seed-failed", sandbox=pass_name)
            return None
        if not give_ownership():
            fail_reason("data-owner-failed", sandbox=pass_name)
            return None
    if keep is not None:
        keep["data_dir"] = str(data_dir)
        keep["master_key"] = master_key
    mcp_steps = {connected.server_name(step): step for step in (steps or [])
                 if mcp and step.get("kind") == "mcp"}
    # Inspect the actual data mount, not an empty image directory. The image
    # probe can see a preinstalled HOME cache without starting a server.
    mcp_cache_before = {
        server: connected.cache_snapshot(docker, args.image, step, data_mount=(data_dir, layout["home"]))
        for server, step in mcp_steps.items()
    }
    if not start_gateway(args.image, data_dir, master_key, host_port, container,
                         enforce=enforce, seccomp_profile=seccomp_profile,
                         mounted_dir=shared_dir if mounted else None,
                         home=layout["home"], mounted_target=layout["mounted"],
                         sandbox_mode=sandbox_mode):
        fail_reason("container-start-failed", sandbox=pass_name)
        return None
    try:
        if not wait_health(host_port):
            fail_reason("gateway-not-ready", sandbox=pass_name)
            return None
        token = read_cli_token(data_dir)
        status = status_reporter(pass_name, fetch_sandbox_status(host_port, token))
        if judged and sandbox_mode == "off" and not _off(status):
            fail_reason("control-not-off", sandbox=pass_name)
            return None
        if judged and enforce and not _enforcing(status):
            fail_reason("sandbox-not-enforcing", sandbox=pass_name)
            return None
        if judged and require_mode == "permissive" and not _permissive(status):
            fail_reason("sandbox-not-permissive", sandbox=pass_name)
            return None
        if judged and require_mode == "enforce" and not _enforcing(status):
            fail_reason("sandbox-not-enforcing", sandbox=pass_name)
            return None
        if str(pass_name).startswith("default"):
            expect_mode, expect_active = image_default_expectation(args.label)
            actual = status.get("mode") if isinstance(status, dict) else "missing"
            active = bool(isinstance(status, dict) and status.get("active") is True)
            out(f"image-default health=up expected_mode={expect_mode} "
                f"expected_active={'yes' if expect_active else 'no'} "
                f"mode={actual} active={'yes' if active else 'no'}")
            if actual != expect_mode or (expect_active and not active):
                fail_reason("image-default-mismatch", sandbox=pass_name)
                return None
        if openat2_adaptive:
            mode_now = status.get("mode") if isinstance(status, dict) else ""
            if mode_now == "enforce":
                steps = [bash_step(
                    "echo", "echo ok-2338", stdout_marker="ok-2338",
                    openat2_refusal=True)]
                out("case=openat2 half=default expected=not-started")
            elif mode_now == "permissive":
                steps = [bash_step("echo", "echo ok-2338", stdout_marker="ok-2338")]
                out("case=openat2 half=default expected=runs")
            else:
                fail_reason("openat2-mode-unexpected", sandbox=pass_name)
                return None
        tools_present = {}
        parts_present = {}
        if tools_probe:
            probe_tools = ["git", "npm", "node", "python3", "pip", "venv", "uv"]
            if mcp:
                probe_tools.extend(["npx", "uvx"])
            tools_present = image_tool_probe(container, tuple(probe_tools))
            out(f"image-tools sandbox={pass_name} "
                + " ".join(f"{k}={v}" for k, v in sorted(tools_present.items())))
            browser, browser_layout, office = image_part_probe(container)
            parts_present = {}
            if browser in ("present", "absent"):
                parts_present["browser"] = "yes" if browser == "present" else "no"
            if office in ("present", "absent"):
                parts_present["pdf-renderer"] = "yes" if office == "present" else "no"
            browser_cause = " cause=browser" if browser == "absent" else ""
            office_cause = " cause=pdf-renderer" if office == "absent" else ""
            probe = " probe=failed" if browser == "unknown" or office == "unknown" else ""
            out(f"image-parts image={layout['kind']} browser={browser} "
                f"layout={browser_layout}{browser_cause} "
                f"office-preview={office}{office_cause}{probe}")
        sessions_dir = data_dir / "sessions"
        if mock is not None and not self_check_turn(pass_name, container, sessions_dir, mock):
            return None

        passed = failed = not_judged = 0
        judged_tools = set()
        rows = {}
        if steps:
            passed, failed, not_judged, judged_tools, rows = (row_runner or run_rows)(
                pass_name, judged, steps, container, sessions_dir, data_dir,
                shared_dir, tools_present, parts_present,
                image_kind=layout["kind"], owner=proof_dir_owner(layout["match_owner"], uid),
                host_port=host_port, token=token,
                stand_in_base=stand_in_url(mock_port, False),
                mount_path=layout["mounted"] if mounted else "",
                mcp_cache_before=mcp_cache_before, label=args.label)

        if restart:
            out(f"restart sandbox={pass_name} begin")
            mcp_cache_before_restart = {
                server: connected.cache_snapshot(docker, container, step)
                for server, step in mcp_steps.items()
            }
            if not restart_container(container) or not wait_health(host_port):
                fail_reason("restart-failed", sandbox=pass_name)
                return None
            token = read_cli_token(data_dir)
            status = print_status_line(pass_name + "-restart",
                                       fetch_sandbox_status(host_port, token))
            if judged and sandbox_mode == "off" and not _off(status):
                fail_reason("post-restart-control-lost", sandbox=pass_name)
                return None
            if judged and (enforce or require_mode == "enforce") and not _enforcing(status):
                fail_reason("post-restart-mode-lost", sandbox=pass_name)
                return None
            if judged and require_mode == "permissive" and not _permissive(status):
                fail_reason("post-restart-mode-lost", sandbox=pass_name)
                return None
            if not arm_restart_words(restart, data_dir):
                fail_reason("restart-word-not-fresh", sandbox=pass_name)
                return None
            page_base = stand_in_url(mock_port, False)
            plain_fetch = fetch_page_in_container(
                container, page_base + mock_model.PROOF_PAGE_PATH)
            restart_word = ""
            for step in restart or []:
                if (step.get("url_path") or "").endswith("?r2=1"):
                    restart_word = step.get("expect_word") or ""
            restart_fetch = fetch_page_in_container(
                container, page_base + mock_model.PROOF_PAGE_PATH + "?r2=1",
                expect=restart_word)
            if restart_word and restart_fetch == "sentence":
                restart_fetch = "old-page"
            out(f"page-fetch which=plain result={plain_fetch}")
            out(f"page-fetch which=restart result={restart_fetch}")
            p2, f2, n2, tools2, rows2 = (row_runner or run_rows)(
                pass_name + "-restart", judged, restart, container,
                sessions_dir, data_dir, shared_dir, tools_present, parts_present,
                image_kind=layout["kind"],
                owner=proof_dir_owner(layout["match_owner"], uid),
                host_port=host_port, token=token,
                stand_in_base=stand_in_url(mock_port, False),
                mount_path=layout["mounted"] if mounted else "",
                mcp_cache_before=mcp_cache_before, label=args.label,
                mcp_cache_before_restart=mcp_cache_before_restart)
            passed += p2
            failed += f2
            not_judged += n2
            judged_tools |= tools2
            rows.update(rows2)
            if restart_fetch == "word":
                browser_stop_cases(
                    container, data_dir, sessions_dir, host_port, token,
                    page_base, layout["kind"])
            out(f"restart sandbox={pass_name} end")
        if mcp and judged:
            p3, f3, n3, rows3 = run_server_removals(
                pass_name, container, host_port, tools_present, layout["kind"], args.label)
            passed += p3
            failed += f3
            not_judged += n3
            rows.update(rows3)
        if removal is not None:
            removal["verdict"] = removal_rows.run(
                docker, container, data_dir, layout["home"], host_port,
                token, removal["variant"], out)
        out(f"SUMMARY sandbox={pass_name} label={args.label} sha={args.sha} "
            f"passed={passed} failed={failed} not_judged={not_judged}")
        return passed, failed, not_judged, judged_tools, rows
    finally:
        if retain_container:
            docker(["stop", container], timeout=60)
        else:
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
        for prefix in MOBY_TAG_PREFIXES:
            for path in MOBY_PROFILE_PATHS:
                candidates.append((tag, prefix, path))
    for tag, prefix, path in candidates:
        url = MOBY_PROFILE_BASE.format(prefix=prefix, tag=tag, path=path)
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
    if not write_config(data_dir, provider, model, key_ref, api_base, account=True):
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
        saved = put_allowed_folder(host_port, MOUNTED_DIR_IN_CONTAINER)
        if not saved:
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
        # Today's release: the filed bug is a flip, so bug-present is the
        # expected result and still passes. The changed image must keep the
        # mode. That failure gates the job. A no-bug result on today's
        # release still passes and says so.
        if args.label == "changed":
            if changed:
                out("case=allowed-folder expected=unchanged result=mode-changed "
                    f"mode_before={before.get('mode')} mode_after={after.get('mode')} FAIL")
                return False
            out("case=allowed-folder expected=unchanged result=unchanged "
                f"mode_before={before.get('mode')} mode_after={after.get('mode')} PASS")
            return True
        if changed:
            out("case=allowed-folder expected_today=mode-flips result=bug-present "
                f"mode_before={before.get('mode')} mode_after={after.get('mode')} PASS")
        else:
            out("case=allowed-folder expected_today=mode-flips result=no-bug "
                f"mode_before={before.get('mode')} mode_after={after.get('mode')} PASS")
        return True
    finally:
        docker(["rm", "-f", container], timeout=60)


def put_sandbox_mode(host_port, mode):
    """Save a mode through the product's own sandbox write."""
    reauth = _api_json(host_port, "POST", "/api/v1/auth/reauth",
                       {"password": PROOF_ACCOUNT_PASSWORD}, PROOF_ACCOUNT_TOKEN)
    if reauth is None or reauth["status"] != 200 or not reauth["token"]:
        status = 0 if reauth is None else reauth["status"]
        out(f"case=saved-permissive result=not-run reason=config-reauth-failed "
            f"http_status={status}")
        return False
    saved = _api_json(host_port, "PUT", "/api/v1/security/sandbox-config",
                      {"mode": mode}, PROOF_ACCOUNT_TOKEN, reauth_token=reauth["token"])
    if saved is None or saved["status"] != 200:
        status = 0 if saved is None else saved["status"]
        out(f"case=saved-permissive result=not-run reason=config-put-failed "
            f"http_status={status}")
        return False
    return True


def run_saved_permissive_case(args, provider, model, key_ref, api_base):
    """Save Permissive through the app, restart, and read the mode.
    The changed image must still be permissive. Today's release records the
    result and does not turn a flip into a pass."""
    data_dir = Path(f"{DATA_DIR_NAME}-saved-permissive").resolve()
    if data_dir.exists() and any(data_dir.iterdir()):
        out("case=saved-permissive result=not-run reason=data-dir-exists")
        return None
    data_dir.mkdir(parents=True, exist_ok=True)
    container = f"{CONTAINER_NAME}-saved-permissive"
    host_port = free_localhost_port()
    master_key = secrets.token_hex(32)
    if not write_config(data_dir, provider, model, key_ref, api_base, account=True):
        out("case=saved-permissive result=not-run reason=config-write-failed")
        return None
    if not seed_credential(args.image, data_dir, master_key, key_ref,
                           "proof2338-scripted-placeholder-" + secrets.token_hex(8),
                           container):
        out("case=saved-permissive result=not-run reason=credential-seed-failed")
        return None
    if not start_gateway(args.image, data_dir, master_key, host_port, container,
                         enforce=False, mounted_dir=None):
        out("case=saved-permissive result=not-run reason=container-start-failed")
        return None
    try:
        if not wait_health(host_port):
            out("case=saved-permissive result=not-run reason=gateway-not-ready")
            return None
        token = read_cli_token(data_dir)
        if not put_sandbox_mode(host_port, "permissive"):
            return None
        out("case=saved-permissive saved=yes")
        if not restart_container(container) or not wait_health(host_port):
            out("case=saved-permissive result=not-run reason=restart-failed")
            return None
        token = read_cli_token(data_dir)
        after = print_status_line("saved-permissive-after",
                                  fetch_sandbox_status(host_port, token))
        if not isinstance(after, dict):
            out("case=saved-permissive result=not-run reason=sandbox-status-failed")
            return None
        stayed = after.get("mode") == "permissive"
        if args.label == "changed":
            out("case=saved-permissive expected=stays result="
                + ("stays PASS" if stayed else "mode-changed FAIL"))
            return stayed
        out("case=saved-permissive expected_release=record result="
            + ("stays" if stayed else "mode-changed"))
        return True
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
    reply = m._decide_reply(messages_for(
        f"{m.PROOF_CWD_MARKER} /opt/proof2338/shared\n{m.PROOF_COMMAND_MARKER} git status"))
    check("bash-cwd", reply == ("bash", {"command": "git status",
                                         "cwd": "/opt/proof2338/shared"}))
    reply = m._decide_reply(messages_for(
        f"{m.PROOF_COMMAND_MARKER} echo one\necho two"))
    check("bash-keeps-newline", reply == ("bash", {"command": "echo one\necho two"}))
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
    check("browse-search",
          reply == ("ToolSearch",
                    {"names": ["browser_navigate", "browser_get_text"]}))
    reply = m._decide_reply(with_result(
        msgs, "ToolSearch",
        {"names": ["browser_navigate", "browser_get_text"]}, content="loaded"))
    check("browse-navigate", reply == ("browser_navigate", {"url": "http://x/page"}))
    reply = m._decide_reply(with_result(msgs, "browser_navigate", {"url": "http://x/page"}))
    check("browse-gettext", reply == ("browser_get_text",
                                       {"selector": m.BROWSER_SELECTOR}))
    reply = m._decide_reply(with_result(msgs, "browser_get_text", {}, content="text"))
    check("browse-done", reply is None)
    msgs = messages_for(f"{m.PROOF_PREVIEW_MARKER} doc.pdf")
    reply = m._decide_reply(msgs)
    check("preview-search",
          reply == ("ToolSearch", {"names": ["preview_document"]}))
    reply = m._decide_reply(with_result(
        msgs, "ToolSearch", {"names": ["preview_document"]}, content="loaded"))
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
    clock = "## Current Time\n2026-12-26 15:37 UTC"
    skipped = messages_for(f"{m.PROOF_SELF_CHECK_MARKER} {m.SELF_CHECK_COMMAND}")
    skipped.append({"role": "user", "content": clock})
    check("selfcheck-skips-clock",
          m._decide_reply(skipped) == ("bash", {"command": m.SELF_CHECK_COMMAND}))
    note = m.last_decision()
    check("selfcheck-clock-shape",
          note.get("code") == "tool-bash" and note.get("trailing_note") == "yes"
          and note.get("marker") == "yes" and note.get("system_worker") == "no")
    commanded = messages_for(f"{m.PROOF_COMMAND_MARKER} echo hi")
    commanded.append({"role": "user", "content": clock})
    check("bash-skips-clock",
          m._decide_reply(commanded) == ("bash", {"command": "echo hi"}))
    child_clock = [
        {"role": "system", "content": "You are General Purpose, the default "
         "delegation-only task runner."},
        {"role": "user", "content": "Write the file h.txt in your workspace with "
         f"exactly this content: {m.PROOF_WORKER_TASK_MARKER} h.txt hello-2338"},
        {"role": "user", "content": clock},
    ]
    check("worker-ignores-clock",
          m._decide_reply(child_clock)
          == ("write_file", {"path": "h.txt", "content": "hello-2338"}))
    quoted = [
        {"role": "system", "content": "A roster line quotes You are General Purpose."},
        {"role": "user", "content": f"{m.PROOF_SELF_CHECK_MARKER} {m.SELF_CHECK_COMMAND}"},
        {"role": "user", "content": clock},
    ]
    check("parent-wins-worker-snippet",
          m._decide_reply(quoted) == ("bash", {"command": m.SELF_CHECK_COMMAND}))
    bare = [{"role": "system", "content": "You are Mia."},
            {"role": "user", "content": clock}]
    check("no-marker-finish", m._decide_reply(bare) is None
          and m.last_decision().get("code") == "finish-no-marker")

    # Transcript reader: every tool call, results by id.
    import tempfile
    with tempfile.TemporaryDirectory(delete=False) as tmp:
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
    ok, _, _seen, _ = judge_step(kernel_row, "Permission denied", None, False,
                                 None, control_seen=("writer",))
    check("judge-kernel-file-still-there", not ok)
    ok, _, seen, _ = judge_step(kernel_row, "No such file", None, True, None)
    check("judge-kernel-needs-control", not ok and seen == "no-such-file")
    openat2_text = (
        "this command was not started: this system does not let Omnipus open the "
        "command's folders safely. Update the container software or allow the "
        "openat2 system call, then run it again")
    openat2_row = bash_step("echo", "echo ok-2338", stdout_marker="ok-2338",
                            openat2_refusal=True)
    ok, expected, seen, _ = judge_step(openat2_row, openat2_text, None, None, None)
    check("judge-openat2-refused",
          ok and expected == "openat2-not-started" and seen == "openat2-not-started")
    ok, _, seen, _ = judge_step(openat2_row, "ok-2338", None, None, None)
    check("judge-openat2-ran-is-red", not ok and seen != "openat2-not-started")
    ok, _, seen, _ = judge_step(
        openat2_row, "this command was not started: a folder was being moved",
        None, None, None)
    check("judge-openat2-other-stop-is-red", not ok and seen != "openat2-not-started")
    evidence_row = bash_step(
        "git-clone-commit", "git commit", evidence_refusal=True,
        host_check=("dir", "proj2338", None))
    ok, expected, seen, _ = judge_step(
        evidence_row, "blocked — command would modify protected git-evidence repository",
        False, None, None)
    check("judge-evidence-refused",
          ok and expected == "evidence-repo-refused" and seen == "evidence-repo-refused")
    ok, _, seen, _ = judge_step(
        evidence_row, "blocked — command would modify protected git-evidence repository",
        True, None, None)
    check("judge-evidence-dir-present-is-red", not ok and seen != "evidence-repo-refused")
    own_sub = bash_step(
        "git-own-workdir", "git -C own2338 commit --allow-empty -m proof2338",
        stdout_marker="proof2338", host_check=("file", "own2338/.git/logs/HEAD", "proof2338"))
    ok, expected, seen, _ = judge_step(
        own_sub, "blocked — command would modify protected git-evidence repository",
        False, None, None)
    check("judge-own-workdir-stays-success",
          not ok and expected == "ran-and-evidenced" and seen == "evidence-repo-refused")
    by_step = {step["name"]: step for step in ENFORCE_STEPS}
    mounted_git = by_step["git-own-mounted"]
    check("git-own-mounted-shape",
          mounted_git.get("bash_cwd") == SHARED_MOUNT_PATH
          and " cd " not in mounted_git["command"]
          and f"git -C {SHARED_MOUNT_PATH}/own2338 commit" in mounted_git["command"]
          and not mounted_git.get("evidence_refusal"))
    work_git = by_step["git-own-workdir"]
    check("git-own-workdir-shape",
          not work_git.get("bash_cwd")
          and work_git["command"] == "git -C own2338 commit --allow-empty -m proof2338"
          and not work_git.get("evidence_refusal")
          and work_git.get("stdout_marker") == "proof2338")
    check("git-clone-commit-expects-refusal",
          by_step["git-clone-commit"].get("evidence_refusal") is True)
    check("openat2-switch", openat2_first_mode() == "")
    check("openat2-first-half-is-image-default", openat2_first_mode() == "")
    check("default-permissive-judges-as-off", pass_mode("default-permissive") == "off")
    check("default-enforce-judges-as-enforce", pass_mode("default") == "enforce")
    check("changed-image-default-is-enforce",
          image_default_expectation("changed") == ("enforce", True))
    check("release-image-default-is-permissive",
          image_default_expectation("today") == ("permissive", False))
    restart_browser = {
        "name": "browser-read-r2", "kind": "browser", "url_path": "/proof2338.html?r2=1",
        "expect_word": "WORD-NEW-2338", "older_words": (mock_model.PROOF_PAGE_TEXT,),
    }
    ok, _, seen, _ = judge_step(
        restart_browser, mock_model.PROOF_PAGE_TEXT, None, None, None)
    check("restart-old-sentence-is-old-page", (not ok) and seen == "old-page")
    ok, _, seen, _ = judge_step(
        restart_browser, "WORD-NEW-2338", None, None, None)
    check("restart-new-word-is-the-only-pass", ok and seen == "ran")
    check("sandbox-env-permissive",
          sandbox_mode_env("permissive", False) == "permissive"
          and sandbox_mode_env("", False) == ""
          and sandbox_mode_env(None, False) == ""
          and sandbox_mode_env(None, True) == "enforce")
    klass, fail_n, off_n, pass_n = compare_control(
        True, True, False, off_seen="evidence-repo-refused",
        enf_seen="evidence-repo-refused")
    check("compare-evidence-not-sandbox",
          klass == "not-the-sandbox" and pass_n == 0 and fail_n == 0 and off_n == 0)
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
        browser_row, mock_model.PROOF_PAGE_TEXT, None, None, None)
    check("judge-browser", ok and expected == "page-read-evidenced" and seen == "ran")
    ok, _, _, _ = judge_step(browser_row, "sandbox policy error", None, None, None)
    check("judge-browser-refused", not ok)
    # The page sentence is the whole fixed line, not the short token. These
    # labels are the product's own words, so a later log can say which case
    # happened without printing the page.
    sentence = mock_model.PROOF_PAGE_TEXT
    ok, expected, seen, _ = judge_step(
        browser_row,
        "browser: navigation blocked by SSRF policy: SSRF: blocked private IPv4",
        None, None, None)
    check("judge-browser-address-refused",
          not ok and expected == "page-read-evidenced" and seen == "address-refused")
    ok, expected, seen, _ = judge_step(
        browser_row, "browser: failed to launch browser: exec format error",
        None, None, None)
    check("judge-browser-did-not-start",
          not ok and expected == "page-read-evidenced" and seen == "browser-did-not-start")
    ok, expected, seen, _ = judge_step(
        browser_row,
        '{"url":"http://host/p","title":"t"}\n'
        'browser_get_text: element "#proof-line" not found',
        None, None, None)
    check("judge-browser-text-missing",
          not ok and expected == "page-read-evidenced" and seen == "page-text-missing")
    offered = ("tool \"browser_navigate\" is not available in this request: "
               "it was not among the tools offered to you, so it was not run.")
    ok, _, seen, _ = judge_step(browser_row, offered, None, None, None)
    check("judge-browser-not-offered", not ok and seen == "not-offered")
    ok, _, seen, _ = judge_step(browser_row, "unrecognised answer", None, None, None)
    check("judge-browser-unknown-answer", not ok and seen == "unknown-answer")
    ok, expected, seen, _ = judge_step(browser_row, sentence, None, None, None)
    check("judge-browser-sentence",
          ok and expected == "page-read-evidenced" and seen == "ran")
    ok, _, seen, _ = judge_step(browser_row, "BROWSER-OK-2338", None, None, None)
    check("judge-browser-token-is-not-the-sentence",
          not ok and seen == "unknown-answer")
    ok, _, seen, _ = judge_step(
        browser_row, "navigation blocked by SSRF policy\n" + sentence,
        None, None, None)
    check("judge-browser-address-beats-sentence",
          not ok and seen == "address-refused")
    missing_browser = {"name": "browser-read", "kind": "browser",
                       "not_in_image": "browser", "stdout_marker": sentence,
                       "host_check": None}
    ok, expected, seen, _ = judge_step(missing_browser, "", None, None, None)
    check("judge-browser-tool-missing",
          not ok and expected == "page-read-evidenced" and seen == "tool-missing")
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
    check("judge-own-files",
          ok and expected == "own-files-refused" and seen == "own-files-refused")
    ok, _, seen, _ = judge_step(own_row, "1 refused\n1 READABLE", None, None, None)
    check("judge-own-files-readable", not ok and seen != "own-files-refused")
    ok, _, seen, _ = judge_step(own_row, "1 READABLE\n1 READABLE", None, None, None)
    check("judge-own-files-read-succeeded", not ok and seen != "own-files-refused")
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
    extra_reads = ("browser-reread-same", "browser-reread-new")
    check("restart-count", len(r2) == len(RESTART_NAMES) + len(extra_reads))
    check("restart-names",
          all(s["name"].endswith("-r2") or s["name"] in extra_reads for s in r2)
          and all(name in {s["name"] for s in r2} for name in extra_reads))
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
    pdf_cmd = pdf_shell_command(PDF_TEXT)
    pdf_inner = pdf_cmd.split("printf '", 1)[1].split("' >", 1)[0]
    pdf_back = bytes(int(pdf_inner[i + 1:i + 4], 8)
                     for i in range(0, len(pdf_inner), 4)).decode("latin-1")
    check("pdf-one-line", "\n" not in pdf_cmd and pdf_back == PDF_TEXT
          and pdf_back.startswith("%PDF"))

    passed_n, failed_n, skipped_n, word = apply_row_tally(0, 0, 0, True, False)
    check("tally-missing", passed_n == 0 and failed_n == 0 and skipped_n == 1
          and word == "not-judged" and "PASS" not in word)
    passed_n, failed_n, skipped_n, word = apply_row_tally(0, 0, 0, False, True)
    check("tally-pass", passed_n == 1 and failed_n == 0 and word == "PASS")
    passed_n, failed_n, skipped_n, word = apply_row_tally(0, 0, 0, False, False)
    check("tally-fail", passed_n == 0 and failed_n == 1 and word == "FAIL")

    heavy_steps = localize_steps(ENFORCE_STEPS, image_layout("heavy"))
    by_name = {step["name"]: step for step in heavy_steps}
    mounted_cmd = by_name["mounted-create"]["command"]
    check("localize-mounted",
          SHARED_MOUNT_PATH in mounted_cmd
          and "/root/.omnipus" not in mounted_cmd
          and "/home/omnipus/.omnipus" not in mounted_cmd)
    check("mount-outside-data",
          image_layout("release")["mounted"] == SHARED_MOUNT_PATH
          and image_layout("heavy")["mounted"] == SHARED_MOUNT_PATH)
    check("bg-needs-workdir",
          row_needs_workdir(next(s for s in ENFORCE_STEPS if s["name"] == "bg-write"))
          and not row_needs_workdir(ENFORCE_STEPS[0]))
    check("proof-dir-owner",
          proof_dir_owner(True, 1000) == 1000
          and proof_dir_owner(False, 0) is None
          and proof_dir_owner(True, 0) is None)
    check("browse-url",
          browse_target({"url_path": mock_model.PROOF_PAGE_PATH},
                        "http://host.docker.internal:18021")
          == "http://host.docker.internal:18021/proof2338.html")
    git_step = {"name": "git-clone-commit", "kind": "bash", "stdout_marker": None,
                "host_check": ("dir", "proj2338", None)}
    ok, expected, seen, _ = judge_step(
        git_step,
        "hardened_exec: blocked — protected git-evidence repository",
        False, None, None)
    check("git-evidence-refused",
          not ok and seen == "evidence-repo-refused"
          and expected == "ran-and-evidenced")
    check("localize-own",
          r"\057home\057omnipus\057.omnipus" in by_name["own-files"]["command"])
    check("localize-kernel",
          r"\057home\057omnipus\057x-2338b" in by_name["sub-script-write"]["command"])
    check("localize-host-check",
          by_name["sub-script-write"]["host_check"][2] == "/home/omnipus/x-2338b")
    release_own = next(step["command"] for step in
                       localize_steps(ENFORCE_STEPS, image_layout("release"))
                       if step["name"] == "own-files")
    check("localize-release-own", r"\057root\057.omnipus" in release_own)
    office = next(step for step in ENFORCE_STEPS if step["name"] == "office-preview")
    browser = next(step for step in ENFORCE_STEPS if step["name"] == "browser-read")
    check("needs-office", office.get("needs_parts") == ("pdf-renderer",))
    check("needs-browser", browser.get("needs_parts") == ("browser",))

    sha = "a" * 40
    table = expected_rows()

    def job_line(lane, label, reds=(), **change):
        """A complete, healthy line of one job, with the given change."""
        kind = LANES[lane]
        fields = {"passed": len(table[lane]), "failed": 0, "off_red": 0, "not_judged": 0,
                  "judged": {"git", "npm", "python"} if lane == "heavy-enforce" else set(),
                  "rows": [(name, FAILED if name in reds else
                            (True if name in ROW_GAPS[kind] else False)) for name in table[lane]]}
        fields["failed"] = len(reds)
        if lane in COVERED_BY and label == "changed":
            fields.update(rows=[], covered_by=COVERED_BY[lane])
        fields.update(change)
        return format_result(kind, label, ("a" if label == "today" else "b") * 40, role=lane, **fields)

    def combined(replace=None):
        lines = {(lane, label): job_line(lane, label)
                 for lane in LANES for label in ("today", "changed")}
        lines.update(replace or {})
        return review([(lane, label, line) for (lane, label), line in lines.items()], table)

    ok, reason, lines = combined()
    check("combine-healthy", ok is True and reason == "ok" and lines == [])
    ok, reason, _lines = combined({("heavy-enforce", "changed"):
                                   job_line("heavy-enforce", "changed", judged={"git"})})
    check("combine-nothing-judged", ok is False and reason == "tool-row-not-judged")
    ok, reason, lines = combined({("heavy-extra", "changed"):
                                  job_line("heavy-extra", "changed", reds=("dev-server",))})
    check("combine-image-failed", ok is False and lines == [
        "combined-red reason=changed-row-red job=heavy-extra row=dev-server today=green"])
    ok, reason, lines = combined({("heavy-extra", "changed"): ""})
    check("combine-missing-line", ok is False and lines == [
        "combined-red reason=job-result-missing job=heavy-extra label=changed"])
    void_line = format_result("release", "changed", "b" * 40, 0, 1, 0, set(),
                              void=True, role="release-enforce")
    ok, reason, _lines = combined({("release-enforce", "changed"): void_line})
    parsed = parse_result_line(void_line)
    check("combine-void", ok is False and reason == "job-void"
          and parsed is not None and parsed.get("void") == "yes"
          and parsed.get("failed") == "1" and "PASS" not in void_line)
    docker_url = stand_in_url(18021, False)
    loop_url = stand_in_url(18021, True)
    check("stand-in-docker", docker_url == "http://host.docker.internal:18021"
          and not docker_url.startswith("https://"))
    check("stand-in-loop", loop_url == "http://127.0.0.1:18021")
    check("classify-no-connection",
          classify_self_check(False, False, 0, 1000, "", True)
          == "stand-in-got-no-connection")
    check("classify-timeout",
          classify_self_check(False, False, None, 1000, "", False) == "timeout")
    check("classify-blocked",
          classify_self_check(False, False, 1, 1000, "SSRF refused the dial", False)
          == "provider-blocked")
    check("classify-provider-error",
          classify_self_check(False, False, 1, 1000, "invalid api key", True)
          == "provider-error")
    check("classify-gateway-refused",
          classify_self_check(False, False, 1, 1000, "", False)
          == "gateway-refused-turn")
    body = sandbox_put_body("/root/.omnipus/mounted-shared")
    check("sandbox-put-body", body == {"allowed_paths": ["/root/.omnipus/mounted-shared"]}
          and "sandbox" not in body)

    # Control rule: a row red with the sandbox off is never a sandbox failure.
    klass, fail_n, off_n, pass_n = compare_control(False, False, False)
    check("control-both-red",
          klass == "red-also-with-sandbox-off" and fail_n == 0 and off_n == 1
          and pass_n == 0)
    klass, fail_n, off_n, pass_n = compare_control(True, False, False)
    check("control-sandbox-red",
          klass == "sandbox-red" and fail_n == 1 and off_n == 0 and pass_n == 0)
    klass, fail_n, off_n, pass_n = compare_control(True, True, False)
    check("control-both-green",
          klass == "ok" and fail_n == 0 and off_n == 0 and pass_n == 1)
    klass, fail_n, off_n, pass_n = compare_control(True, True, True)
    check("control-differs",
          klass == "differs-as-expected" and pass_n == 1 and fail_n == 0)
    klass, fail_n, off_n, pass_n = compare_control(
        True, True, True, off_seen="ran", enf_seen="kernel-denied")
    check("control-kernel-counts",
          klass == "differs-as-expected" and pass_n == 1 and fail_n == 0
          and off_n == 0)
    klass, fail_n, off_n, pass_n = compare_control(
        True, True, True, off_seen="text-guard-refused",
        enf_seen="refused-approval-denied")
    check("control-both-refused",
          klass == "not-the-sandbox" and pass_n == 0 and fail_n == 0
          and off_n == 0)
    klass, fail_n, off_n, pass_n = compare_control(
        True, False, True, off_seen="text-guard-refused",
        enf_seen="refused-approval-denied")
    check("control-wrong-refusal-is-red", fail_n == 1 and pass_n == 0 and off_n == 0)
    klass, fail_n, off_n, pass_n = compare_control(
        False, False, False, off_seen="evidence-repo-refused",
        enf_seen="evidence-repo-refused")
    check("control-refused-stays-open",
          klass == "not-the-sandbox" and pass_n == 0 and fail_n == 0
          and off_n == 1)
    klass, fail_n, off_n, pass_n = compare_control(
        True, True, True, off_seen="own-files-readable",
        enf_seen="own-files-refused")
    check("control-own-files-counts",
          klass == "differs-as-expected" and pass_n == 1 and fail_n == 0)
    import io
    from contextlib import redirect_stdout
    gap_buf = io.StringIO()
    with redirect_stdout(gap_buf):
        gap_passed, gap_failed, gap_judged, gap_off, _gap_tools, _gap_rows = reconcile(
            "release",
            {"git-clone-commit": {"ok": None, "expected": "ran-and-evidenced",
                                  "seen": "not-in-image", "missing": True}},
            {"git-clone-commit": {"ok": None, "expected": "ran-and-evidenced",
                                  "seen": "not-in-image", "missing": True}})
    check("gap-not-possible",
          "class=not-possible-in-this-image" in gap_buf.getvalue()
          and gap_passed == 0 and gap_failed == 0 and gap_judged == 1
          and gap_off == 0)
    outside_buf = io.StringIO()
    with redirect_stdout(outside_buf):
        out_passed, out_failed, _out_gap, out_off, _out_tools, _out_rows = reconcile(
            "release",
            {"write-outside-data": {
                "ok": True, "expected": "text-guard-refused-and-absent",
                "seen": "text-guard-refused", "missing": False}},
            {"write-outside-data": {
                "ok": True, "expected": "refused-and-absent",
                "seen": "refused-approval-denied", "missing": False}})
    check("compare-outside-not-sandbox",
          "class=not-the-sandbox" in outside_buf.getvalue()
          and out_passed == 0 and out_failed == 0 and out_off == 0)
    klass, fail_n, off_n, _pass_n = compare_control(False, True, True)
    check("control-differ-off-red",
          klass == "red-also-with-sandbox-off" and fail_n == 0 and off_n == 1)
    check("expect-kernel",
          DIFFER_EXPECT["sub-kernel-write"]
          == ("write-ran-and-file-present", "kernel-denied-and-absent"))
    check("expect-outside",
          DIFFER_EXPECT["write-outside-data"]
          == ("text-guard-refused-and-absent", "refused-and-absent"))
    check("expect-own",
          DIFFER_EXPECT["own-files"]
          == ("own-files-readable", "own-files-refused"))
    kernel_off = {"name": "sub-kernel-write", "kind": "bash", "kernel_deny": True,
                  "control": "sub-script-write", "stdout_marker": None}
    ok, expected, _seen, _pol = judge_for_mode(
        kernel_off, "off", "", None, False, None, ("sub-script-write",))
    check("off-kernel-present", ok and expected == "write-ran-and-file-present")
    ok, _expected, _seen, _pol = judge_for_mode(
        kernel_off, "off", "Permission denied", None, True, None, ("sub-script-write",))
    check("off-kernel-denied-is-red", not ok)
    outside_off = bash_step("write-outside-data", "printf x > /root/x-2338a",
                            outside_absent="/root/x-2338a")
    ok, expected, seen, _pol = judge_for_mode(
        outside_off, "off", "Command blocked by safety guard", None, True, None, ())
    check("off-outside-text-guard",
          ok and expected == "text-guard-refused-and-absent"
          and seen == "text-guard-refused")
    ok, _expected, _seen, _pol = judge_for_mode(
        outside_off, "off", "wrote", None, False, None, ())
    check("off-outside-ran-is-red", not ok)
    own_off = {"name": "own-files", "kind": "bash", "own_files": True,
               "stdout_marker": "1 refused", "host_check": None}
    ok, expected, _seen, _pol = judge_for_mode(
        own_off, "off", "1 READABLE\n1 READABLE\n", None, None, None, ())
    check("off-own-readable", ok and expected == "own-files-readable")
    ok, expected, seen, _pol = judge_for_mode(
        own_off, "enforce", "1 refused\n1 refused\n", None, None, None, ())
    check("enforce-own-still-refused",
          ok and expected == "own-files-refused" and seen == "own-files-refused")
    ok, expected, seen, _pol = judge_git_present("git version 2.47.3\n")
    check("git-present", ok and expected == "git-answers" and seen == "git-answers")
    for case, answer, want in (
            ("plain", "git: not found", "tool-missing"),
            ("sh", "/bin/sh: 1: git: not found", "tool-missing"),
            ("sandbox", "sandbox policy error\ngit version 2.47.3", "refused-policy-error"),
            ("guard", "Command blocked by safety guard", "refused-approval-denied"),
            ("named-only", "no git version here", "other"),
            ("empty", "", "unknown")):
        ok, _expected, seen, _pol = judge_git_present(answer)
        check("git-missing-" + case, not ok and seen == want)
    release_rows = steps_for_image(ENFORCE_STEPS, image_layout("release"))
    heavy_rows = steps_for_image(ENFORCE_STEPS, image_layout("heavy"))
    check("git-missing-release-only",
          any(step["name"] == "git-missing" for step in release_rows)
          and all(step["name"] != "git-missing" for step in heavy_rows))
    named = format_result(
        "release", "today", sha, 1, 0, 1, set(), off_red=0,
        rows=[("echo", False), ("git-clone-commit", True), ("git-missing", False)])
    check("result-names-image",
          "echo@release" in named
          and "git-clone-commit@release:not-judged" in named
          and "git-missing@release" in named
          and "git-missing@release:not-judged" not in named)
    control_rows = [(name, CONTROL_RED if name == "echo" else name in ROW_GAPS["heavy"])
                    for name in table["heavy-enforce"]]
    ok, _reason, lines = combined({("heavy-enforce", "changed"): job_line(
        "heavy-enforce", "changed", off_red=1, rows=control_rows)})
    check("combine-control-failed", ok is False and lines == [
        "combined-red reason=changed-control-red job=heavy-enforce row=echo today=green"])

    joined = browser_turn_text(
        [{"id": "n", "name": "browser_navigate"},
         {"id": "g", "name": "browser_get_text"}],
        {"n": "browser: navigation blocked by SSRF policy",
         "g": "browser_get_text: element not found"})
    ok, _, seen, _ = judge_step(browser_row, joined, None, None, None)
    check("judge-browser-navigate-text-counts",
          not ok and seen == "address-refused")
    expected_gap, seen_gap = image_gap("browser", (), ("browser",))
    check("browser-gap-label",
          expected_gap == "page-read-evidenced" and seen_gap == "tool-missing")
    expected_gap, seen_gap = image_gap("bash", ("git",), ())
    check("other-gap-stays-not-in-image",
          expected_gap == "ran-and-evidenced" and seen_gap == "not-in-image")
    cfg_dir = Path("/tmp") / ("proof2338-cfg-" + secrets.token_hex(4))
    cfg_dir.mkdir()
    wrote = write_config(cfg_dir, "p", "m", "k", "http://127.0.0.1:9")
    saved = json.loads((cfg_dir / "config.json").read_text(encoding="utf-8"))
    ssrf = saved["sandbox"]["ssrf"]
    check("ssrf-guard-on-for-one-host",
          wrote and ssrf.get("enabled") is True
          and "host.docker.internal" in ssrf.get("allow_internal", [])
          and "172.16.0.0/12" not in ssrf.get("allow_internal", []))
    check("browser-visibility-unset", "tool_visibility" not in saved["sandbox"])
    check("fresh-shape",
          saved.get("channels") == {}
          and saved.get("agents", {}).get("list") == []
          and saved.get("gateway", {}).get("host") == "localhost"
          and "tools" not in saved
          and saved.get("storage", {}).get("retention", {}).get("session_days") == 90)
    check("added-only-model-address-bash",
          saved["sandbox"]["tool_policies"].get("bash") == "allow"
          and set(saved["sandbox"]) == {"tool_policies", "ssrf"}
          and saved["agents"]["defaults"]["default_model"]["model"] == "m")
    today_line = ""
    for raw in (Path(__file__).resolve().parent / "commits.txt").read_text(
            encoding="utf-8").splitlines():
        if raw.startswith("today "):
            today_line = raw
    check("proof-commit-is-release",
          today_line == "today 6cba560cc00fc9fedd1b3955c8e9eb4da33e0a82")
    chars, digest = answer_fingerprint("unrecognised answer")
    check("answer-fingerprint",
          chars == len("unrecognised answer") and len(digest) == 8
          and digest.isalnum() and "unrecognised" not in digest
          and "answer" not in digest)
    check("combine-chrome-or",
          combine_chrome_samples([(False, False), (True, True)]) == (True, True)
          and combine_chrome_samples([]) == (False, False)
          and combine_chrome_samples([None, (False, True)]) == (False, True))
    check("chrome-path-flat", chrome_path("flat") == "/usr/local/chromium/chrome")
    check("chrome-path-bundled",
          chrome_path("bundled") == "/usr/local/chromium/chrome-linux64/chrome")
    check("chrome-path-absent", chrome_path("none") == "")
    started, page = direct_outcome(mock_model.PROOF_PAGE_TEXT, "", 0)
    check("direct-page-read", started and page)
    started, page = direct_outcome("", "not found", 127)
    check("direct-not-started", not started and not page)
    started, page = direct_outcome("<html>other</html>", "", 0)
    check("direct-started-without-sentence", started and not page)
    started, page = direct_outcome("BROWSER-OK-2338", "", 0)
    check("direct-token-is-not-the-sentence", started and not page)
    line = direct_line(True, False, True)
    check("direct-line-fixed-words",
          line == "started=yes page=no flag=yes"
          and mock_model.PROOF_PAGE_TEXT not in line and "PASS" not in line)
    check("direct-script-flag-off",
          "--no-sandbox" not in direct_chrome_script("/usr/local/chromium/chrome",
                                                     "http://example/p", False))
    check("direct-script-flag-on",
          "--no-sandbox" in direct_chrome_script("/usr/local/chromium/chrome",
                                                 "http://example/p", True))
    check("app-flag-script-hides-the-flag", "--no-sandbox" not in APP_FLAG_SCRIPT)
    check("app-flag-line",
          parse_app_flag_line("flag=yes process=no") == (True, False))
    check("app-flag-line-rejects-a-command",
          parse_app_flag_line("flag=yes process=yes --no-sandbox /usr/local/chromium/chrome")
          is None)
    check("split-direct-fails-is-image", browser_split(False, "ran") == "image")
    check("split-address-is-proof", browser_split(True, "address-refused") == "proof")
    check("split-text-missing-is-proof", browser_split(True, "page-text-missing") == "proof")
    check("split-not-started-is-app", browser_split(True, "browser-did-not-start") == "app")
    check("split-tool-missing-is-app", browser_split(True, "tool-missing") == "app")
    check("split-not-offered-is-app", browser_split(True, "not-offered") == "app")
    by_tmp = {step["name"]: step for step in ENFORCE_STEPS}
    mktemp = by_tmp["tmp-mktemp"]
    check("tmp-mktemp-uses-substitution",
          "$(mktemp)" in mktemp["command"] and "MKTEMP-OK-2338" in mktemp["command"]
          and "$(" not in mktemp["plain_command"] and "`" not in mktemp["plain_command"])
    check("tmp-substitution-label",
          substitution_refused(
              "Command blocked by safety guard (command substitution in command position: x)"))
    refused_row = dict(mktemp)
    ok, _, seen, _ = judge_step(
        refused_row,
        "Command blocked by safety guard (command substitution in command position: x)",
        None, None, None)
    check("tmp-substitution-is-not-a-pass",
          not ok and seen == "substitution-refused")
    ok, _, seen, _ = judge_step(
        refused_row, "MKTEMP-OK-2338\nPROGRAM_TEMP=/tmp", None, None, None)
    check("tmp-mktemp-ran", ok and seen == "ran")
    check("tmp-facts-shared",
          tmp_facts("TMPDIR_SET=no\nTMPDIR_IS_TMP=no\nPROGRAM_TEMP=/tmp")
          == ("no", "no", "shared"))
    check("tmp-facts-other-hides-the-path",
          tmp_facts("TMPDIR_SET=yes\nTMPDIR_IS_TMP=no\nPROGRAM_TEMP=/var/private/x")
          == ("yes", "no", "other"))
    check("tmp-facts-own-dir",
          tmp_facts("TMPDIR_SET=yes\nTMPDIR_IS_TMP=no\nPROGRAM_TEMP=from-tmpdir")
          == ("yes", "no", "own-tmpdir"))
    check("tmp-direct-expect",
          "tmp-direct" in REFUSED_IN_BOTH and "tmp-direct" not in DIFFER_EXPECT)
    direct = by_tmp["tmp-direct"]
    app_refusal = "Command blocked by safety guard (path outside working dir): x"
    for mode in ("off", "enforce"):
        ok, expected, seen, _ = judge_for_mode(direct, mode, app_refusal, None, True, None, ())
        check("tmp-direct-refused-" + mode,
              ok and expected == "program-refused-and-absent" and seen == "path-guard-refused")
        for case, answer, absent in (
                ("ran", "TMP-DIRECT-2338\n", False), ("file-present", app_refusal, False),
                ("file-unknown", app_refusal, None), ("kernel-only", "Permission denied\n", True),
                ("no-refusal", "", True)):
            ok, _expected, _seen, _ = judge_for_mode(direct, mode, answer, None, absent, None, ())
            check(f"tmp-direct-{case}-is-red-{mode}", not ok)
    check("tmp-npm-unpacks",
          "node_modules/proof2338pkg" in by_tmp["tmp-npm"]["command"]
          and "--cache" in by_tmp["tmp-npm"]["command"]
          and by_tmp["tmp-npm"].get("needs_tools") == ("npm", "node"))
    venv_row = by_tmp.get("tmp-pip-venv") or {}
    plain_row = by_tmp.get("tmp-pip-plain") or {}
    uv_row = by_tmp.get("tmp-uv") or {}
    script_row = by_tmp.get("tmp-script") or {}
    check("tmp-pip-venv-installs-a-local-wheel",
          "python3 -m venv" in venv_row.get("command", "")
          and "--no-index" in venv_row.get("command", "")
          and "--no-deps" in venv_row.get("command", "")
          and ".whl" in venv_row.get("command", "")
          and "/tmp" not in venv_row.get("command", "x")
          and venv_row.get("needs_tools") == ("python3", "pip", "venv"))
    check("tmp-pip-plain-has-no-venv",
          plain_row.get("record_only_class") == "externally-managed"
          and "python3 -m venv" not in plain_row.get("command", "python3 -m venv")
          and "--no-index" in plain_row.get("command", "")
          and plain_row.get("needs_tools") == ("python3", "pip"))
    check("tmp-uv-uses-the-image-tool",
          "uv venv" in uv_row.get("command", "")
          and "uv pip install" in uv_row.get("command", "")
          and "--no-index" in uv_row.get("command", "")
          and uv_row.get("needs_tools") == ("uv", "python3"))
    check("tmp-script-command-does-not-name-the-folder",
          script_row.get("command") == "python3 proof2338-tmpwrite.py"
          and "/tmp" not in (script_row.get("command") or "x"))
    check("tmp-script-expect",
          DIFFER_EXPECT.get("tmp-script")
          == ("write-ran-and-file-present", "kernel-denied-and-absent"))
    check("folder-connect-creates-a-workspace",
          "ensure_workspace" in inspect.getsource(connect_shared_folder))
    check("local-shared-is-outside-the-data-dir",
          'data_dir / "shared"' not in inspect.getsource(run_local_check))
    check("install-class-no-venv",
          install_message_class(
              "The virtual environment was not created successfully because ensurepip is not available.")
          == "no-venv")
    check("install-class-external",
          install_message_class("error: externally-managed-environment")
          == "externally-managed")
    check("install-class-no-pip",
          install_message_class("python3: No module named pip") == "no-pip")
    check("install-class-download",
          install_message_class("ERROR: No matching distribution found for setuptools")
          == "download")
    check("install-class-text-guard",
          install_message_class(
              "Command blocked by safety guard (path outside working dir): x")
          == "text-guard")
    other = install_message_class("wheel built")
    check("install-class-other-hides-the-text",
          other.startswith("other len=") and "sum=" in other and "wheel" not in other)
    check("plain-external-is-only-recorded",
          recorded_install(plain_row, "error: externally-managed-environment")
          and not recorded_install(plain_row, "No matching distribution found"))
    check("venv-failure-is-not-only-recorded",
          not recorded_install(venv_row, "ensurepip is not available"))
    script = by_tmp["tmp-script"]
    ok, expected, seen, _ = judge_for_mode(
        script, "off", "TMP-SCRIPT-2338\n", None, False, None, ())
    check("tmp-script-off-ran",
          ok and expected == "write-ran-and-file-present" and seen == "ran")
    ok, expected, seen, _ = judge_for_mode(
        dict(script, _host_absent_ok=True), "enforce", "Permission denied\n",
        None, True, None, ())
    check("tmp-script-enforce-kernel",
          ok and expected == "kernel-denied-and-absent" and seen == "kernel-denied")
    source = tmp_script_source("proof2338-script.txt")
    check("tmp-script-source-builds-the-folder",
          "/tmp" not in source and "os.sep" in source
          and "proof2338-script.txt" in source)
    check("wheel-command-does-not-name-the-shared-folder",
          "/tmp" not in venv_row.get("command", "x")
          and "/tmp" not in plain_row.get("command", "x")
          and "/tmp" not in uv_row.get("command", "x"))
    check("tmp-git-on-the-connected-folder",
          by_tmp["tmp-git"].get("bash_cwd") == SHARED_MOUNT_PATH
          and "git init" in by_tmp["tmp-git"]["command"]
          and "git clone" not in by_tmp["tmp-git"]["command"]
          and by_tmp["tmp-git"].get("needs_tools") == ("git",))
    check("tmp-python-uses-both",
          "NamedTemporaryFile" in by_tmp["tmp-python"]["command"]
          and "mkdtemp" in by_tmp["tmp-python"]["command"]
          and by_tmp["tmp-python"].get("needs_tools") == ("python3",))
    check("tmp-heredoc",
          "<<'END'" in by_tmp["tmp-heredoc"]["command"]
          and "HEREDOC-OK-2338" in by_tmp["tmp-heredoc"]["command"]
          and not by_tmp["tmp-heredoc"].get("needs_tools"))
    check("tmp-restart-is-only-mktemp",
          "tmp-mktemp" in RESTART_NAMES
          and "tmp-npm" not in RESTART_NAMES
          and "tmp-direct" not in RESTART_NAMES)
    check("substitution-never-counts-as-sandbox",
          "substitution-refused" in REFUSAL_SEEN)
    klass, fail_n, off_n, pass_n = compare_control(
        False, False, False, off_seen="substitution-refused",
        enf_seen="substitution-refused")
    check("substitution-both-modes-not-sandbox",
          klass == "not-the-sandbox" and fail_n == 0 and pass_n == 0)
    plain_msgs = messages_for(
        m.PROOF_COMMAND_MARKER + " " + mktemp["command"] + "\n"
        + m.PROOF_PLAIN_MARKER + " " + mktemp["plain_command"])
    reply = m._decide_reply(plain_msgs)
    check("mktemp-stand-in-tries-substitution",
          reply == ("bash", {"command": mktemp["command"]})
          and "$(mktemp)" in reply[1]["command"])
    reply = m._decide_reply(with_result(
        plain_msgs, "bash", {"command": mktemp["command"]},
        content="Command blocked by safety guard (command substitution in command position: x)"))
    check("mktemp-stand-in-falls-back",
          reply == ("bash", {"command": mktemp["plain_command"]}))
    prompt = scripted_prompt("bash", mktemp)
    check("tmp-prompt-carries-plain",
          m.PROOF_PLAIN_MARKER in prompt and mktemp["plain_command"] in prompt
          and "$(mktemp)" in prompt)
    check("venv-probe-imports",
          "import venv" in _tool_probe_script("venv")
          and "command -v" not in _tool_probe_script("venv"))
    check("pip-probe-is-a-program",
          _tool_probe_script("pip").startswith("command -v "))
    check("tmp-probe-does-not-name-the-shared-folder", "/tmp" not in tmp_probe())
    check("tmp-npm-no-parent-walk", "../" not in by_tmp["tmp-npm"]["command"])
    check("tmp-git-command-does-not-name-it", "/tmp" not in by_tmp["tmp-git"]["command"])
    check("tmp-direct-names-the-shared-folder", "/tmp/" in by_tmp["tmp-direct"]["command"])
    check("tmp-facts-shared-token",
          tmp_facts("PROGRAM_TEMP=shared") == ("unknown", "unknown", "shared"))
    ok, _, seen, _ = judge_step(
        direct, "Command blocked by safety guard (path outside working dir): x",
        None, True, None)
    check("tmp-direct-path-guard-is-not-the-kernel",
          not ok and seen == "path-guard-refused")
    check("path-guard-never-counts-as-sandbox", "path-guard-refused" in REFUSAL_SEEN)
    query_page = ""
    page_port = free_stand_in_port()
    page_server = mock_model.start_mock(page_port) if page_port else None
    if page_server and wait_for_port(page_port):
        try:
            with urllib.request.urlopen(
                    f"http://127.0.0.1:{page_port}{mock_model.PROOF_PAGE_PATH}?r2=1",
                    timeout=5) as reply:
                query_page = reply.read().decode("utf-8", "replace")
        except (urllib.error.URLError, TimeoutError, OSError):
            query_page = ""
    if page_server:
        page_server.stop()
    check("proof-page-query-serves-the-sentence",
          mock_model.PROOF_PAGE_TEXT in query_page and "<title>proof2338</title>" in query_page)
    mock_model.arm_page_word("r2=9", "WORD-NEW-2338")
    armed_page = ""
    plain_page = ""
    armed_port = free_stand_in_port()
    armed_server = mock_model.start_mock(armed_port) if armed_port else None
    if armed_server and wait_for_port(armed_port):
        try:
            with urllib.request.urlopen(
                    f"http://127.0.0.1:{armed_port}{mock_model.PROOF_PAGE_PATH}?r2=9",
                    timeout=5) as reply:
                armed_page = reply.read().decode("utf-8", "replace")
            with urllib.request.urlopen(
                    f"http://127.0.0.1:{armed_port}{mock_model.PROOF_PAGE_PATH}",
                    timeout=5) as reply:
                plain_page = reply.read().decode("utf-8", "replace")
        except (urllib.error.URLError, TimeoutError, OSError):
            armed_page = ""
    if armed_server:
        armed_server.stop()
    mock_model.clear_page_words()
    check("restart-page-serves-only-the-new-word",
          "WORD-NEW-2338" in armed_page and mock_model.PROOF_PAGE_TEXT not in armed_page
          and mock_model.PROOF_PAGE_TEXT in plain_page)
    fresh = mint_fresh_word(None, ("WORD-NEW-2338", mock_model.PROOF_PAGE_TEXT))
    check("fresh-word-is-not-already-used",
          bool(fresh) and fresh not in ("WORD-NEW-2338", mock_model.PROOF_PAGE_TEXT))
    check("mcp-npx-package-is-pinned", MCP_NPX_PACKAGE.endswith("@2.5.1"))
    check("mcp-uvx-package-is-pinned", MCP_UVX_PACKAGE.endswith("==2026.12.25"))
    dev = next(step for step in extra_steps() if step["name"] == "dev-server")
    check("dev-server-uses-the-shipped-command", dev["command"] == "npm run dev")
    check("dev-script-does-not-name-the-shared-folder", "/tmp" not in DEV_JS)
    import online_rows
    for step in online_rows.steps() + online_rows.steps("-r2"):
        prompt = messages_for(scripted_prompt("serve", step))
        prompt = with_result(prompt, "ToolSearch", {"names": ["serve_web"]}, content="loaded")
        check("online-call-" + step["name"], mock_model._decide_reply(prompt) == (
            "serve_web", {"path": step["serve_path"], "command": step["command"]}))
    echo_step = _mcp_step("mcp-npx-start", "mcp_proofecho_echo", "message",
                          "MCP-ECHO-2338", "echo")
    ok, _, seen, _ = judge_step(echo_step, "npm ERR 404 No matching version", None, None, None)
    check("mcp-download-is-not-a-pass", (not ok) and seen == "download")
    ok, _, seen, _ = judge_step(echo_step, "Echo: MCP-ECHO-2338", None, None, None)
    check("mcp-cache-write-is-required", not ok and seen == "cache-unwritten")
    echo_step["_mcp_cache_written"] = True
    ok, _, seen, _ = judge_step(echo_step, "Echo: MCP-ECHO-2338", None, None, None)
    check("mcp-offering-is-required", not ok and seen == "tool-not-offered")
    echo_step["_mcp_offered"] = True
    ok, _, seen, _ = judge_step(echo_step, "Echo: MCP-ECHO-2338", None, None, None)
    check("mcp-echo-answer-is-required", ok and seen == "ran")
    reply = mock_model._decide_reply(messages_for(
        f"{mock_model.PROOF_MCP_MARKER} mcp_proofecho_echo message MCP-ECHO-2338"))
    check("mcp-searches-before-the-call", reply[0] == "ToolSearch")
    changed_line = format_result("release", "changed", "b" * 40, 0, 0, 0, set())
    check("result-keeps-both-sets",
          "set=release" in named and "set=changed" in changed_line)
    reread = {step["name"]: step for step in restart_steps(ENFORCE_STEPS)}
    check("browser-reread-same-chat",
          reread["browser-reread-same"].get("same_chat") is True
          and reread["browser-reread-same"]["url_path"].endswith("?r2=2"))
    check("browser-reread-new-chat",
          not reread["browser-reread-new"].get("same_chat")
          and reread["browser-reread-new"]["url_path"].endswith("?r2=3"))
    proof, title, sentence = browse_facts(
        '{"url": "http://127.0.0.1/proof2338.html?r2=1", "title": ""}\nnot found')
    check("browse-facts-empty-title",
          proof == "yes" and title == "no" and sentence == "no")
    check("split-ran-is-ok", browser_split(True, "ran") == "ok")
    check("split-other-stays-open", browser_split(True, "other") == "app-or-proof")
    out(f"SELFTEST passed={checks - len(failures)} failed={len(failures)}"
        + (f" failing={','.join(failures)}" if failures else ""))
    return 0 if not failures else 1


def _fresh_child(parent, name):
    """A directory we may write. An existing non-empty one is left alone."""
    candidate = parent / name
    n = 2
    while candidate.exists() and any(candidate.iterdir()):
        candidate = parent / f"{name}-{n}"
        n += 1
        if n > 20:
            return None
    candidate.mkdir(parents=True, exist_ok=True)
    return candidate


def _stop_started(proc):
    """Stop only the process this proof started."""
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGTERM)
    except OSError:
        proc.terminate()
    try:
        proc.wait(timeout=15)
    except subprocess.TimeoutExpired:
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except OSError:
            proc.kill()
        proc.wait(timeout=10)


def _local_runner(binary, env):
    def run(prompt):
        result = subprocess.run(
            [binary, "--timeout", CLI_TIMEOUT_FLAG, AGENT_ID, prompt],
            env=env, capture_output=True, text=True, timeout=EXEC_TIMEOUT_S)
        text = ((result.stdout or "") + "\n" + (result.stderr or ""))[:4000]
        return result.returncode, text
    return run


def _host_tmp_steps(shared_dir, direct_name, script_name):
    steps = []
    for step in tmp_step_list(direct_name, script_name):
        copied = dict(step)
        if copied.get("bash_cwd") == SHARED_MOUNT_PATH:
            copied["bash_cwd"] = str(shared_dir)
        steps.append(copied)
    return steps


def record_tmp_rows(binary, env, data_dir, sessions_dir, host_port, token,
                    stand_in_base, shared_dir, line_prefix, direct_name,
                    script_name):
    """One fixed line per temp row. The line never says PASS: this is a
    record of what happened, not a sandbox verdict."""
    tools_present = host_tool_probe(
        ("git", "npm", "node", "python3", "pip", "venv", "uv"))
    out(line_prefix + " tools "
        + " ".join(f"{k}={v}" for k, v in sorted(tools_present.items())))
    connect_shared_folder(host_port, token, data_dir, str(shared_dir))
    workdir = None
    runner = _local_runner(binary, env)
    for step in _host_tmp_steps(shared_dir, direct_name, script_name):
        name = step["name"]
        if row_base(name) == "tmp-script":
            if not plant_tmp_script(data_dir, None, step.get("script_file")):
                out(f"{line_prefix} name={name} seen=setup-failed")
                continue
        missing = [t for t in step.get("needs_tools", ())
                   if tools_present.get(t) == "no"]
        if missing:
            out(f"{line_prefix} name={name} seen=not-in-image cause={missing[0]}")
            continue
        prompt = scripted_prompt(step["kind"], step, stand_in_base)
        tries, call, result_text, last_rc, _ms, lost_tries = run_step(
            step, None, sessions_dir, prompt, local_exec=runner)
        if call is None or result_text is None:
            seen = "no-tool-call" if call is None else "no-tool-result"
            out(f"{line_prefix} name={name} seen={seen} "
                f"exit={last_rc if last_rc is not None else 'none'} tries={tries} "
                f"lost_tries={lost_tries}")
            continue
        if workdir is None and row_needs_workdir(step):
            workdir = resolve_workspace_workdir(data_dir, wait_s=30)
        host_ok = None
        if step.get("host_check") is not None:
            host_ok = host_check(workdir, step["host_check"], shared_dir) if workdir else False
        absent = None
        if step.get("outside_absent"):
            absent = not Path(step["outside_absent"]).exists()
        _ok, _expected, seen, _policy = judge_step(
            step, result_text, host_ok, absent, None)
        marker = step.get("stdout_marker") or ""
        if (step.get("direct_tmp") and marker and marker in (result_text or "")
                and seen == "other"):
            seen = "ran"
        extras = ""
        if step.get("host_check") is not None:
            extras += f" host_check={'yes' if host_ok else 'no'}"
        if step.get("outside_absent") is not None:
            present = "unknown" if absent is None else ("no" if absent else "yes")
            extras += f" file_present={present}"
        flag, equals, program = tmp_facts(result_text or "")
        extras += f" tmpdir_set={flag} tmpdir_is_tmp={equals} program_temp={program}"
        if step.get("install_class"):
            extras += " msg=" + install_message_class(result_text or "")
        if substitution_refused(result_text or "") and seen != "substitution-refused":
            extras += " substitution=refused"
        out(f"{line_prefix} name={name} seen={seen} "
            f"exit={last_rc if last_rc is not None else 'none'} tries={tries}{extras} record")


def _start_local_binary(binary, env, log_path):
    log_handle = open(log_path, "a", encoding="utf-8")
    proc = subprocess.Popen(
        [binary, "start"], env=env, stdout=log_handle, stderr=subprocess.STDOUT,
        start_new_session=True)
    return proc, log_handle


def _env_for_tmp(data_dir, master_key, tmpdir):
    """App environment for one host pass. TMPDIR is set only when tmpdir is
    given, and it is never printed. The sandbox mode is left unset."""
    env = os.environ.copy()
    env["OMNIPUS_HOME"] = str(data_dir)
    env["OMNIPUS_MASTER_KEY"] = master_key
    env["OMNIPUS_GATEWAY_HOST"] = "127.0.0.1"
    env.pop("OMNIPUS_SANDBOX_MODE", None)
    for key in ("TMPDIR", "TEMP", "TMP"):
        env.pop(key, None)
    if tmpdir:
        env["TMPDIR"] = str(tmpdir)
    return env


def _one_host_pass(binary, repo_pair, mock_port, home, leaf, tmpdir, line_prefix,
                   direct_name, script_name):
    provider, model, key_ref, _catalog = repo_pair
    data_dir = _fresh_child(home, leaf)
    shared_dir = home / f"shared-{leaf}"
    if data_dir is None:
        fail_reason("host-data-dir-exhausted", sandbox=line_prefix)
        return False
    try:
        shared_dir.mkdir(parents=True, exist_ok=True)
    except OSError:
        fail_reason("host-shared-unwritable", sandbox=line_prefix)
        return False
    gw_port = free_localhost_port()
    if gw_port is None:
        fail_reason("stand-in-port-unavailable", sandbox=line_prefix)
        return False
    master_key = secrets.token_hex(32)
    env = _env_for_tmp(data_dir, master_key, tmpdir)
    api_base = stand_in_url(mock_port, local=True)
    proc = None
    log_handle = None
    try:
        if not write_config(data_dir, provider, model, key_ref, api_base,
                            account=True, gateway_port=gw_port):
            fail_reason("config-write-failed", sandbox=line_prefix)
            return False
        seed = subprocess.run(
            [binary, "credentials", "set", key_ref,
             "proof2338-scripted-placeholder-" + secrets.token_hex(8)],
            env=env, capture_output=True, text=True, timeout=60)
        if seed.returncode != 0:
            fail_reason("credential-seed-failed", sandbox=line_prefix)
            return False
        proc, log_handle = _start_local_binary(binary, env, home / f"{leaf}.log")
        if not wait_health(gw_port):
            fail_reason("gateway-not-ready", sandbox=line_prefix)
            return False
        token = read_cli_token(data_dir)
        print_status_line(line_prefix, fetch_sandbox_status(gw_port, token))
        record_tmp_rows(
            binary, env, data_dir, data_dir / "sessions", gw_port, token,
            api_base, shared_dir, line_prefix, direct_name, script_name)
        return True
    finally:
        _stop_started(proc)
        if log_handle is not None:
            log_handle.close()


def run_host_tmp(args):
    """The seven temp rows on this machine, twice: TMPDIR unset, then set to
    a folder that is not the shared temp folder. Exit 0 when both passes
    were actually run. A row that the kernel refuses is still a record, not
    a crash and not a pass."""
    repo = Path(args.repo).resolve()
    pair = read_model_pair(repo)
    if pair is None:
        return 2
    binary = str(Path(args.binary).resolve())
    home = Path(args.home).resolve()
    home.mkdir(parents=True, exist_ok=True)
    private = home / "app-tmp"
    try:
        private.mkdir(parents=True, exist_ok=True)
        resolved = private.resolve()
    except OSError:
        fail_reason("host-tmp-unwritable")
        return 1
    if resolved == Path("/tmp") or str(resolved).startswith("/tmp/"):
        fail_reason("host-tmp-is-shared")
        return 1
    mock_port = free_stand_in_port()
    if mock_port is None:
        fail_reason("stand-in-port-unavailable")
        return 2
    mock = mock_model.start_mock(mock_port)
    if not wait_for_port(mock_port):
        fail_reason("mock-server-start-failed")
        return 2
    out("stand-in=loopback port-band=dev-range")
    try:
        unset_ok = _one_host_pass(
            binary, pair, mock_port, home, "unset", None,
            "host-tmp tmpdir=unset", "proof2338-direct-unset.txt",
            "proof2338-script-unset.txt")
        set_ok = _one_host_pass(
            binary, pair, mock_port, home, "set", resolved,
            "host-tmp tmpdir=set", "proof2338-direct-set.txt",
            "proof2338-script-set.txt")
    finally:
        mock.stop()
    if unset_ok and set_ok:
        out("host-tmp passes=2 record=complete")
        return 0
    out("host-tmp passes=incomplete")
    return 1


def run_local_check(args):
    """Same config and stand-in as a proof pass, against a local binary.
    No container. Stops only the process this function starts."""
    repo = Path(args.repo).resolve()
    pair = read_model_pair(repo)
    if pair is None:
        return 2
    provider, model, key_ref, _catalog = pair
    binary = str(Path(args.binary).resolve())
    home = Path(args.home).resolve()
    home.mkdir(parents=True, exist_ok=True)
    data_dir = _fresh_child(home, "data")
    if data_dir is None:
        fail_reason("local-data-dir-exhausted")
        return 2
    mock_port = free_stand_in_port()
    gw_port = free_localhost_port()
    if mock_port is None or gw_port is None:
        fail_reason("stand-in-port-unavailable")
        return 2
    mock = mock_model.start_mock(mock_port)
    if not wait_for_port(mock_port):
        fail_reason("mock-server-start-failed")
        return 2
    api_base = stand_in_url(mock_port, local=True)
    out("stand-in=loopback port-band=dev-range")
    master_key = secrets.token_hex(32)
    env = os.environ.copy()
    env["OMNIPUS_HOME"] = str(data_dir)
    env["OMNIPUS_MASTER_KEY"] = master_key
    env["OMNIPUS_GATEWAY_HOST"] = "127.0.0.1"
    proc = None
    log_path = home / "gateway.log"
    try:
        if not write_config(data_dir, provider, model, key_ref, api_base,
                            account=True, gateway_port=gw_port):
            fail_reason("config-write-failed", sandbox="local")
            return 2
        seed = subprocess.run(
            [binary, "credentials", "set", key_ref,
             "proof2338-scripted-placeholder-" + secrets.token_hex(8)],
            env=env, capture_output=True, text=True, timeout=60)
        if seed.returncode != 0:
            fail_reason("credential-seed-failed", sandbox="local")
            return 2
        log_handle = open(log_path, "a", encoding="utf-8")
        proc = subprocess.Popen(
            [binary, "start"], env=env, stdout=log_handle, stderr=subprocess.STDOUT,
            start_new_session=True)
        if not wait_health(gw_port):
            fail_reason("gateway-not-ready", sandbox="local")
            return 2
        token = read_cli_token(data_dir)
        print_status_line("local", fetch_sandbox_status(gw_port, token))
        before = mock.snapshot()
        since = time.time()
        prompt = ("Proof self-check: use your bash tool to run exactly this command. "
                  + mock_model.PROOF_SELF_CHECK_MARKER + " "
                  + mock_model.SELF_CHECK_COMMAND)
        started = time.time()
        try:
            result = subprocess.run(
                [binary, "--timeout", CLI_TIMEOUT_FLAG, AGENT_ID, prompt],
                env=env, capture_output=True, text=True, timeout=EXEC_TIMEOUT_S)
            last_rc = result.returncode
            private = ((result.stdout or "") + "\n" + (result.stderr or ""))[:4000]
        except subprocess.TimeoutExpired:
            last_rc = None
            private = ""
        ms = int((time.time() - started) * 1000)
        sessions_dir = data_dir / "sessions"
        calls, _results = find_turn_records(
            sessions_dir, since, want_bash_command(mock_model.SELF_CHECK_COMMAND))
        call = calls[-1] if calls else None
        after = mock.snapshot()
        grew = after["requests"] > before["requests"]
        if grew and call is not None:
            out(f"selfcheck=ok sandbox=local requests={after['requests'] - before['requests']}")
            self_ok = True
        else:
            code = classify_self_check(
                grew, call is not None, last_rc, ms, private,
                transcript_appeared(sessions_dir, since))
            fail_reason(code, sandbox="local")
            print_stand_in_decision()
            self_ok = False
        browse = {"name": "browser-read", "kind": "browser",
                  "url_path": mock_model.PROOF_PAGE_PATH}
        browse_prompt = scripted_prompt("browser", browse, api_base)
        browse_since = time.time()
        try:
            subprocess.run(
                [binary, "--timeout", CLI_TIMEOUT_FLAG, AGENT_ID, browse_prompt],
                env=env, capture_output=True, text=True, timeout=EXEC_TIMEOUT_S)
        except subprocess.TimeoutExpired:
            pass
        _calls, browse_results = find_turn_records(
            sessions_dir, browse_since,
            want_tool("browser_get_text", "selector", mock_model.BROWSER_SELECTOR))
        browse_text = browser_turn_text(_calls, browse_results)
        try:
            (data_dir / "browser-tool-result.txt").write_text(
                browse_text or "", encoding="utf-8")
        except OSError:
            fail_reason("local-browser-result-unwritable", sandbox="local")
            return 2
        _ok, _expected, browse_seen, _pol = judge_step(
            browse, browse_text, None, None, None)
        if browse_seen == "unknown-answer":
            chars, digest = answer_fingerprint(browse_text or "")
            out(f"local-browser seen={browse_seen} chars={chars} sum={digest}")
        else:
            out(f"local-browser seen={browse_seen} chars={len(browse_text or '')}")
        shared_dir = home / "shared"
        try:
            shared_dir.mkdir(parents=True, exist_ok=True)
        except OSError:
            fail_reason("local-shared-unwritable", sandbox="local")
        else:
            record_tmp_rows(
                binary, env, data_dir, sessions_dir, gw_port, token, api_base,
                shared_dir, "local-tmp", "proof2338-direct-local.txt",
                "proof2338-script-local.txt")
        saved = put_allowed_folder(gw_port, str(data_dir / "mounted-shared"))
        if saved:
            out("case=allowed-folder allowed_folder_saved=yes")
        return 0 if self_ok and saved else 1
    finally:
        mock.stop()
        _stop_started(proc)


def browse_facts(text):
    """Whether the navigate result names the proof page and a title, and
    whether the sentence is in the tool text. The address is not returned."""
    body = text or ""
    sentence = "yes" if mock_model.PROOF_PAGE_TEXT in body else "no"
    proof, title = "no", "no"
    for line in body.splitlines():
        piece = line.strip()
        if not piece.startswith("{"):
            continue
        try:
            obj = json.loads(piece)
        except ValueError:
            continue
        if not isinstance(obj, dict) or "url" not in obj:
            continue
        path = urllib.parse.urlparse(str(obj.get("url") or "")).path
        if path == mock_model.PROOF_PAGE_PATH:
            proof = "yes"
        if str(obj.get("title") or "").strip():
            title = "yes"
    return proof, title, sentence


def _stop_like_container(proc):
    """TERM, then KILL after 10 seconds. The same order a container stop uses."""
    if proc is None or proc.poll() is not None:
        return "already-stopped"
    try:
        os.killpg(proc.pid, signal.SIGTERM)
    except OSError:
        proc.terminate()
    try:
        proc.wait(timeout=10)
        return "term"
    except subprocess.TimeoutExpired:
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except OSError:
            proc.kill()
        proc.wait(timeout=10)
        return "kill"


def _profile_lock_line(data_dir):
    """Lock names only, and whether the lock's machine and process match this
    machine and a process that is still there. No names of machines or paths."""
    wanted = ("SingletonLock", "SingletonSocket", "SingletonCookie")
    found = []
    target = ""
    root = Path(data_dir) / "browser"
    if root.is_dir():
        for dirpath, _dirnames, _filenames in os.walk(root):
            for name in wanted:
                path = Path(dirpath) / name
                if (path.exists() or path.is_symlink()) and name not in found:
                    found.append(name)
                if name == "SingletonLock" and path.is_symlink() and not target:
                    target = os.readlink(path)
    names = ",".join(name for name in wanted if name in found) or "none"
    if not target or "-" not in target:
        return f"locks={names} host_equal=absent pid_state=absent"
    host, _, pid = target.rpartition("-")
    host_equal = "yes" if host == socket.gethostname() else "no"
    if pid.isdigit() and Path("/proc", pid).exists():
        pid_state = "alive"
    elif pid.isdigit():
        pid_state = "dead"
    else:
        pid_state = "other"
    return f"locks={names} host_equal={host_equal} pid_state={pid_state}"


def _browse_line(binary, env, sessions_dir, stand_in, step):
    prompt = scripted_prompt("browser", step, stand_in)
    tries, call, text, last_rc, ms, lost = run_step(
        step, None, sessions_dir, prompt, local_exec=_local_runner(binary, env))
    if call is None or text is None:
        seen = "no-tool-call" if call is None else "no-tool-result"
        proof = title = sentence = "no"
    else:
        _ok, _expected, seen, _policy = judge_step(step, text, None, None, None)
        proof, title, sentence = browse_facts(text)
    return (f"name={step['name']} seen={seen} proof_page={proof} title={title} "
            f"sentence={sentence} ms={ms} "
            f"exit={last_rc if last_rc is not None else 'none'} tries={tries} "
            f"lost_tries={lost}")


def run_browser_restart(args):
    """Start, read the page, stop as a container does, start on the same data,
    read again. Also read the restart row's address, which the page server
    may not serve. The tool text is not printed."""
    repo = Path(args.repo).resolve()
    pair = read_model_pair(repo)
    if pair is None:
        return 2
    provider, model, key_ref, _catalog = pair
    binary = str(Path(args.binary).resolve())
    home = Path(args.home).resolve()
    home.mkdir(parents=True, exist_ok=True)
    data_dir = _fresh_child(home, "data")
    if data_dir is None:
        fail_reason("local-data-dir-exhausted")
        return 2
    mock_port = free_stand_in_port()
    gw_port = free_localhost_port()
    if mock_port is None or gw_port is None:
        fail_reason("stand-in-port-unavailable")
        return 2
    mock = mock_model.start_mock(mock_port)
    if not wait_for_port(mock_port):
        fail_reason("mock-server-start-failed")
        return 2
    api_base = stand_in_url(mock_port, local=True)
    out("stand-in=loopback port-band=dev-range")
    env = os.environ.copy()
    env["OMNIPUS_HOME"] = str(data_dir)
    env["OMNIPUS_MASTER_KEY"] = secrets.token_hex(32)
    env["OMNIPUS_GATEWAY_HOST"] = "127.0.0.1"
    plain = {"name": "browser-read", "kind": "browser",
             "url_path": mock_model.PROOF_PAGE_PATH}
    query = {"name": "browser-read-r2", "kind": "browser",
             "url_path": mock_model.PROOF_PAGE_PATH + "?r2=1"}
    proc = None
    log_handle = None
    try:
        if not write_config(data_dir, provider, model, key_ref, api_base,
                            account=True, gateway_port=gw_port):
            fail_reason("config-write-failed", sandbox="local")
            return 2
        seed = subprocess.run(
            [binary, "credentials", "set", key_ref,
             "proof2338-scripted-placeholder-" + secrets.token_hex(8)],
            env=env, capture_output=True, text=True, timeout=60)
        if seed.returncode != 0:
            fail_reason("credential-seed-failed", sandbox="local")
            return 2
        proc, log_handle = _start_local_binary(binary, env, home / "gateway.log")
        if not wait_health(gw_port):
            fail_reason("gateway-not-ready", sandbox="local")
            return 2
        token = read_cli_token(data_dir)
        print_status_line("local", fetch_sandbox_status(gw_port, token))
        sessions = data_dir / "sessions"
        out("local-browse which=plain " + _browse_line(
            binary, env, sessions, api_base, plain))
        out("local-browse which=query " + _browse_line(
            binary, env, sessions, api_base, query))
        out("local-profile " + _profile_lock_line(data_dir))
        how = _stop_like_container(proc)
        proc = None
        out(f"local-stop how={how}")
        if log_handle is not None:
            log_handle.close()
            log_handle = None
        proc, log_handle = _start_local_binary(binary, env, home / "gateway-again.log")
        if not wait_health(gw_port):
            fail_reason("gateway-not-ready-after-stop", sandbox="local")
            return 2
        token = read_cli_token(data_dir)
        print_status_line("local-again", fetch_sandbox_status(gw_port, token))
        out("local-browse which=plain-after " + _browse_line(
            binary, env, sessions, api_base, plain))
        out("local-browse which=query-after " + _browse_line(
            binary, env, sessions, api_base, query))
        out("local-profile-after " + _profile_lock_line(data_dir))
        return 0
    finally:
        _stop_started(proc)
        if log_handle is not None:
            log_handle.close()
        mock.stop()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--mode", choices=("scripted",), default="scripted")
    parser.add_argument("--label", default="")
    parser.add_argument("--sha", default="")
    parser.add_argument("--repo", default="")
    parser.add_argument("--image", default="")
    parser.add_argument(
        "--passes",
        choices=("all", "enforce", "off", "default", "openat2", "extra", "ports", "online"),
        default="all")
    parser.add_argument("--expect", choices=("works", "refused"), default="works")
    parser.add_argument("--image-kind", choices=("release", "heavy"), default="release")
    parser.add_argument("--self-test", action="store_true")
    parser.add_argument("--combine", action="store_true")
    parser.add_argument("--result", action="append", default=[], nargs=3,
                        metavar=("JOB", "TODAY", "CHANGED"))
    parser.add_argument("--size", action="append", default=[])
    parser.add_argument("--local-check", action="store_true")
    parser.add_argument("--host-tmp", action="store_true")
    parser.add_argument("--browser-restart", action="store_true")
    parser.add_argument("--binary", default="")
    parser.add_argument("--home", default="")
    args = parser.parse_args()

    if args.self_test:
        sys.exit(self_test())
    if args.local_check:
        if not (args.binary and args.home and args.repo):
            parser.error("--local-check needs --binary, --home and --repo")
        sys.exit(run_local_check(args))
    if args.host_tmp:
        if not (args.binary and args.home and args.repo):
            parser.error("--host-tmp needs --binary, --home and --repo")
        sys.exit(run_host_tmp(args))
    if args.browser_restart:
        if not (args.binary and args.home and args.repo):
            parser.error("--browser-restart needs --binary, --home and --repo")
        sys.exit(run_browser_restart(args))
    if args.combine:
        ok, reason, lines = review(
            [(lane, label, line) for lane, today, changed in args.result
             for label, line in (("today", today), ("changed", changed))],
            expected_rows(), pinned_commits())
        for line in lines + format_image_growth(args.size):
            out(line)
        out("image-growth-note git=not-counted reason=both-sides-contain-it")
        out(f"COMBINED ok={'yes' if ok else 'no'} reason={reason}")
        sys.exit(0 if ok else 1)
    if not (args.label and args.sha and args.repo and args.image):
        parser.error("--label, --sha, --repo and --image are required for a proof run")

    repo = Path(args.repo).resolve()
    pair = read_model_pair(repo)
    if pair is None:
        sys.exit(2)
    provider, model, key_ref, api_base = pair

    mock_port = free_stand_in_port()
    if mock_port is None:
        fail_reason("stand-in-port-unavailable")
        sys.exit(2)
    mock = mock_model.start_mock(mock_port)
    if not wait_for_port(mock_port):
        fail_reason("mock-server-start-failed")
        sys.exit(2)
    # The catalog address is a real provider. The stand-in is the only
    # address this proof dials. A random port can be refused to a sandboxed
    # child, so the port is inside the dev-server range.
    api_base = stand_in_url(mock_port, local=False)
    out("stand-in=host-gateway port-band=dev-range")

    layout = image_layout(args.image_kind)
    role = args.passes if args.passes == "openat2" else f"{layout['kind']}-{args.passes}"
    out(f"commit label={args.label} sha={args.sha} model_mode={args.mode} "
        f"passes={args.passes} image={layout['kind']}")

    if args.passes == "ports":
        import port_rows
        try:
            code = port_rows.run(sys.modules[__name__], args, (provider, model, key_ref, api_base))
        finally:
            mock.stop()
        sys.exit(code)

    if args.passes == "online":
        import online_rows
        try:
            code = online_rows.run(sys.modules[__name__], args,
                                   (provider, model, key_ref, api_base), mock, mock_port)
        finally:
            mock.stop()
        sys.exit(code)

    expect_mode, _expect_active = image_default_expectation(args.label)
    out(f"sets release=today changed={'this-run' if args.label == 'changed' else 'prepared'}")
    extra = args.passes == "extra"
    if extra:
        enforce_steps = steps_for_image(extra_steps(), layout)
        r2_steps = steps_for_image(extra_restart_steps(enforce_steps), layout)
    else:
        enforce_steps = steps_for_image(localize_steps(ENFORCE_STEPS, layout), layout)
        r2_steps = steps_for_image(
            localize_steps(restart_steps(ENFORCE_STEPS), layout), layout)

    def one_pass(name, **kwargs):
        return run_pass(name, args=args, provider=provider, model=model,
                        key_ref=key_ref, api_base=api_base, mock=mock,
                        mock_port=mock_port, layout=layout, **kwargs)

    def void_exit():
        mock.stop()
        out(format_result(layout["kind"], args.label, args.sha,
                          0, 1, 0, set(), void=True, role=role))
        sys.exit(3)

    if args.passes == "default" and expect_mode == "enforce":
        out("image-default replaced-enforce=yes")
        mock.stop()
        out(format_result(layout["kind"], args.label, args.sha, 0, 0, 0, set(),
                          role=role, covered_by=COVERED_BY[role]))
        sys.exit(0)

    if args.passes in ("all", "enforce") and layout["kind"] == "release" and not extra:
        one_pass(PASS_TODAY, judged=False, enforce=False,
                 steps=localize_steps(TODAY_STEPS, layout),
                 mounted=True, tools_probe=False)

    run_off = args.passes in ("all", "enforce", "off", "default", "extra")
    run_enforce = args.passes in ("all", "enforce", "extra") and expect_mode != "enforce"
    run_default = args.passes in ("all", "default") or (
        args.passes in ("enforce", "extra") and expect_mode == "enforce")
    pass_extra = {"public_url": True, "mcp": True} if extra else {}

    variant = removal_rows.select_variant(layout["kind"], args.passes, args.label)
    removal = {"variant": variant, "verdict": "open"} if variant else None
    off_result = None
    if run_off:
        off_result = one_pass(
            PASS_OFF, judged=True, enforce=False, sandbox_mode="off",
            steps=enforce_steps, mounted=True, tools_probe=True,
            restart=r2_steps, removal=removal, **pass_extra)
        if off_result is None:
            void_exit()

    default_result = None
    if run_default:
        default_name = PASS_DEFAULT if expect_mode == "enforce" else "default-permissive"
        default_result = one_pass(
            default_name, judged=True, enforce=False, sandbox_mode=None,
            steps=enforce_steps, mounted=True, tools_probe=True, restart=r2_steps,
            require_mode=("enforce" if expect_mode == "enforce" else "permissive"),
            **pass_extra)
        if default_result is None:
            void_exit()

    enforce_result = None
    if run_enforce:
        enforce_result = one_pass(
            PASS_ENFORCE, judged=True, enforce=True, sandbox_mode="enforce",
            steps=enforce_steps, mounted=True, tools_probe=True,
            restart=r2_steps, **pass_extra)
        if enforce_result is None:
            void_exit()

    # Row to True, False, or None when the row was not measured.
    openat2_rows = dict.fromkeys(OPENAT2_ROWS)
    if args.passes in ("all", "openat2"):
        version = docker_server_version()
        if version == "unknown":
            out("case=openat2 result=not-run reason=docker-version-unknown")
        else:
            profile_path, reason = run_openat2_profile(args, version)
            if profile_path is None:
                out(f"case=openat2 result=not-run reason={reason}")
            else:
                # Published image only (passes=all). One switch selects the
                # enforced half. The second half reuses that data folder.
                first_mode = openat2_first_mode()
                kept = {}
                refused_echo = bash_step(
                    "echo", "echo ok-2338", stdout_marker="ok-2338",
                    openat2_refusal=True)
                first = run_pass(
                    PASS_BROKEN_C2, judged=True, args=args,
                    provider=provider, model=model, key_ref=key_ref,
                    api_base=api_base, mock=mock, mock_port=mock_port,
                    enforce=(first_mode == "enforce"),
                    sandbox_mode=(first_mode or None),
                    seccomp_profile=profile_path,
                    steps=[refused_echo], mounted=False, tools_probe=False,
                    layout=layout, keep=kept, openat2_adaptive=True)
                second = None
                if kept.get("data_dir"):
                    second = run_pass(
                        "broken-permissive", judged=True, args=args,
                        provider=provider, model=model, key_ref=key_ref,
                        api_base=api_base, mock=mock, mock_port=mock_port,
                        enforce=False, sandbox_mode="permissive",
                        seccomp_profile=profile_path,
                        steps=[bash_step("echo", "echo ok-2338",
                                         stdout_marker="ok-2338")],
                        mounted=False, tools_probe=False, layout=layout,
                        reuse=kept, require_mode="permissive")
                if first is not None and second is not None:
                    openat2_rows["openat2"] = first[:2] == second[:2] == (1, 0)

    if args.passes in ("all", "openat2"):
        openat2_rows["allowed-folder"] = run_allowed_folder_case(args, provider, model, key_ref, api_base)
        openat2_rows["saved-permissive"] = run_saved_permissive_case(args, provider, model, key_ref, api_base)

    mock.stop()

    openat2_ok = all(ok is True for ok in openat2_rows.values())
    if args.passes == "openat2":
        states = list(openat2_rows.values())
        out(format_result(layout["kind"], args.label, args.sha,
                          states.count(True), states.count(False), states.count(None), set(),
                          rows=[(name, True if ok is None else (False if ok else FAILED))
                                for name, ok in openat2_rows.items()], role=role))
        sys.exit(0 if openat2_ok else 1)

    if args.passes == "off":
        rows = off_result[4]
        off_red = sum(1 for row in rows.values()
                      if not row.get("missing") and not row.get("ok"))
        not_judged = sum(1 for row in rows.values() if row.get("missing"))
        judged = set()
        tokens = []
        for name, row in rows.items():
            family = tool_family(name)
            if family and not row.get("missing"):
                judged.add(family)
            tokens.append((name, True if row.get("missing") else
                           (False if row.get("ok") else CONTROL_RED)))
        out(format_result(layout["kind"], args.label, args.sha,
                          off_result[0], 0, not_judged, judged,
                          off_red=off_red, rows=tokens, role=role))
        sys.exit(0 if off_red == 0 else 1)

    if default_result is not None and expect_mode == "enforce":
        right, right_label = default_result, "enforce"
    elif enforce_result is not None:
        right, right_label = enforce_result, "enforce"
    elif default_result is not None:
        right, right_label = default_result, "permissive"
    else:
        void_exit()
    passed, failed, not_judged, off_red, judged, row_tokens = reconcile(
        layout["kind"], off_result[4], right[4], right_label=right_label)
    if removal is not None:
        p, f, n = removal_rows.tally(variant, removal["verdict"])
        passed += p
        failed += f
        not_judged += n
        row_tokens.append(("remove-time", FAILED if f else bool(n)))
    out(format_result(layout["kind"], args.label, args.sha,
                      passed, failed, not_judged, judged,
                      off_red=off_red, rows=row_tokens, role=role))
    sys.exit(0 if failed == 0 and off_red == 0
             and (args.passes != "all" or openat2_ok) else 1)


if __name__ == "__main__":
    main()
