#!/usr/bin/env python3
"""Summarise the saved RED logs of a leaf selection (RED evidence, not a runner).

Usage: python3 -I tests/b2_red/summarise_logs.py <selection.json> <logdir> <out.md>

For every selected leaf it reads <logdir>/<slug>.log and <slug>.exit (the files
run_selected.py wrote) and prints one table row: the raw exit code, how many
named "--- FAIL" and "--- PASS" lines the log holds, and the first failing
assertion (file:line, the testify "Error:" line and its "Messages:" line, or
the BLOCKED text). The row is a reading aid for the report; the log itself is
the evidence.
"""
import json
import re
import sys
from pathlib import Path


def slug(row):
    name = row["test"]
    if row.get("subtest"):
        name += "-" + row["subtest"]
    return re.sub(r"[^A-Za-z0-9_.-]", "_", name)


def first_failure(text):
    lines = text.splitlines()
    for i, line in enumerate(lines):
        if "Error Trace:" in line:
            trace = line.split("Error Trace:")[1].strip().rsplit("/", 1)[-1]
            err, msg = "", ""
            for follow in lines[i + 1 : i + 12]:
                stripped = follow.strip()
                if stripped.startswith("Error:") and not err:
                    err = stripped[len("Error:") :].strip()
                elif stripped.startswith("Messages:") and not msg:
                    msg = stripped[len("Messages:") :].strip()
                    break
            return "%s | %s | %s" % (trace, err, msg)
        if "BLOCKED:" in line:
            return line.strip()
        if line.startswith("panic:") or "panic: " in line:
            return line.strip()
    return "(no testify failure line; see the log)"


def main():
    selection = json.loads(Path(sys.argv[1]).read_text())
    logdir = Path(sys.argv[2])
    out = ["| Scenario | Test | Raw exit | FAIL | PASS | First failing assertion |", "|---|---|---|---|---|---|"]
    for row in selection:
        base = logdir / slug(row)
        log = Path(str(base) + ".log")
        exit_file = Path(str(base) + ".exit")
        if not log.exists():
            out.append("| %s | %s | (no log) | | | |" % (row["scenario"], row["test"]))
            continue
        text = log.read_text(errors="replace")
        exit_code = exit_file.read_text().strip() if exit_file.exists() else "?"
        fails = len(re.findall(r"--- FAIL: ", text))
        passes = len(re.findall(r"--- PASS: ", text))
        failure = first_failure(text).replace("|", "/")
        out.append("| %s | %s%s | %s | %d | %d | %s |" % (
            row["scenario"], row["test"], ("/" + row["subtest"]) if row.get("subtest") else "",
            exit_code, fails, passes, failure))
    Path(sys.argv[3]).write_text("\n".join(out) + "\n")


if __name__ == "__main__":
    main()
