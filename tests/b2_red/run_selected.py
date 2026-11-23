#!/usr/bin/env python3
"""Run explicit B2 RED leaves serially against an unchanged production tree.

Usage: python3 -I tests/b2_red/run_selected.py <scratch-root> <selection.json> <logs>
Every selection row has scenario, package, test and optional subtest. Nonzero
leaf statuses remain nonzero in both receipts and this runner's exit status.
This is not a suite discovery mechanism and never selects all package tests.
The leaf runs on the default placement of the pod heavy wrapper; set the
environment variable B2_RED_HEAVY_LOCAL=1 to use a local pod slot instead.
"""
import datetime
import json
import os
import pathlib
import re
import shlex
import subprocess
import sys

scratch, selection, logdir = map(pathlib.Path, sys.argv[1:])
rows = json.loads(selection.read_text())
logdir.mkdir(parents=True, exist_ok=True)
base = subprocess.check_output(["git", "-C", str(scratch), "rev-parse", "HEAD"], text=True).strip()
receipts = []
for row in rows:
    test = row["test"]
    sub = row.get("subtest")
    pattern = "^" + re.escape(test) + "$"
    if sub:
        pattern += "/^" + re.escape(sub) + "$"
    slug = re.sub(r"[^a-zA-Z0-9_.-]", "_", test + ("-" + sub if sub else ""))
    log = logdir / (slug + ".log")
    go_test = ["test", "-tags", "goolm,stdjson", "-p", "1", "-count=1", "-v", "-run", pattern, row["package"]]
    if os.environ.get("B2_RED_HEAVY_LOCAL") == "1":
        # A pod slot: the scratch tree is named with -C.
        command = ["heavy", "--local", "env", "CGO_ENABLED=0", "go", "-C", str(scratch)] + go_test
        workdir = None
    else:
        # The default placement of the pod wrapper (a build runner): the job is
        # the git worktree of the working directory, so the scratch tree is the cwd.
        command = ["heavy", "env", "CGO_ENABLED=0", "go"] + go_test
        workdir = str(scratch)
    with log.open("w") as stream:
        stream.write("COMMAND: " + shlex.join(command) + "\nCWD: " + (workdir or os.getcwd()) + "\nBASE: " + base + "\nUTC: " + datetime.datetime.now(datetime.timezone.utc).isoformat() + "\n")
        stream.flush()
        rc = subprocess.run(command, stdout=stream, stderr=subprocess.STDOUT, check=False, cwd=workdir).returncode
        stream.write("\nRAW_EXIT: " + str(rc) + "\n")
    log.with_suffix(".exit").write_text(str(rc) + "\n")
    output = log.read_text()
    fullname = test + ("/" + sub if sub else "")
    observed = re.search(r"--- (?:PASS|FAIL): " + re.escape(fullname) + r"(?:\s|$)", output) is not None
    receipt = dict(row, log=str(log), exit=rc, base=base, named_result=observed)
    receipts.append(receipt)
    print(f"{row['scenario']} {fullname}: exit={rc} named_result={observed} {log}", flush=True)
    (logdir / (selection.stem + "-receipts.json")).write_text(json.dumps(receipts, indent=2) + "\n")
    if not observed:
        print("STOP: no named test result; infrastructure/compile failure is not RED proof", flush=True)
        sys.exit(2)
sys.exit(1 if any(row["exit"] != 0 for row in receipts) else 0)
