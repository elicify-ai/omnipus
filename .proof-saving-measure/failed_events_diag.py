#!/usr/bin/env python3
"""Safe, allowlisted diagnostic for events.jsonl failed-event accounting.

It reads the same call/event schema as summarize.py and prints grouped counts
for every failed event (`failed` truthy), including calls that lack result
metadata and failed events outside records summarize.py counts. Output fields
are restricted to safe allowlisted categories: counts, cell tuple, accounting
scope, event kind, operation name, errno category, relative code callsite,
tool name, and call-mark booleans. It never prints raw lines, raw error
strings, file paths, file contents, environment, keys, or arbitrary values.

Exit 0: input parsed and failed-event counts reconcile.
Exit 1: parse/schema problem, unreconciled counts, or --expected-failed mismatch.
Exit 2: cannot read an input path.
This diagnostic never turns a failed measurement into a PASS; summarize.py
keeps its strict rejection of every failed event.
"""

import argparse
import collections as C
import json
import re
import sys

SAFE_KINDS = frozenset({"mark", "span", "flush", "lock", "hold", "open", "bytes"})
SAFE_ERRNOS = frozenset({
    "not_recorded", "redacted", "enoent", "eacces", "eperm", "eexist",
    "enospc", "eio", "ebusy", "einval", "enotdir", "eisdir",
    "enametoolong", "emfile", "erofs", "edquot", "eloop", "other",
})
SAFE_OP_RE = re.compile(r"^[A-Za-z][A-Za-z0-9_.:+-]{0,63}$")
SAFE_TOOL_RE = re.compile(r"^[A-Za-z][A-Za-z0-9_.:-]{0,63}$")
SAFE_SITE_RE = re.compile(
    r"^(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\.go"
    r"(?:::[A-Za-z0-9_().*/+-]{1,160})?$"
)
CELL_RE = re.compile(r"^\d+:\d+:\d+$")


def safe_match(value, rx, missing="missing"):
    if value is None or value == "":
        return missing
    if not isinstance(value, str):
        return "redacted"
    if ".." in value or "\\" in value or value.startswith("/"):
        return "redacted"
    return value if rx.match(value) else "redacted"


def safe_site(value):
    if value is None or value == "":
        return "missing"
    if not isinstance(value, str):
        return "redacted"
    if ".." in value or "\\" in value or value.startswith("/"):
        return "redacted"
    if not SAFE_SITE_RE.match(value):
        return "redacted"
    return value


def safe_errno(value):
    if value is None or value == "":
        return "not_recorded"
    if isinstance(value, str) and value in SAFE_ERRNOS:
        return value
    return "redacted"


def safe_kind(value):
    if isinstance(value, str) and value in SAFE_KINDS:
        return value
    return "redacted"


def safe_op(value):
    return safe_match(value, SAFE_OP_RE)


def safe_tool(value):
    return safe_match(value, SAFE_TOOL_RE)


def parse_cell(value):
    if not isinstance(value, str) or not CELL_RE.match(value):
        raise argparse.ArgumentTypeError("expected M:N:A with integers")
    return value


def read_lines(path_index, path):
    if path == "-":
        return sys.stdin.read().splitlines()
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            return fh.read().splitlines()
    except OSError:
        print(f"FAILED_DIAG file_read_error file_index={path_index}", flush=True)
        raise SystemExit(2)


def main():
    parser = argparse.ArgumentParser(description="Safe failed-event diagnostic for events.jsonl")
    parser.add_argument("paths", nargs="+", help="events.jsonl path(s); '-' reads stdin")
    parser.add_argument("--cell", type=parse_cell, default=None, help="restrict to cell M:N:A")
    parser.add_argument("--expected-failed", type=int, default=None,
                        help="expected summarize.py failed-event count for the selected scope")
    args = parser.parse_args()

    groups = C.Counter()
    cells_all = C.Counter()
    cells_summary = C.Counter()
    stats = {
        "files": len(args.paths),
        "lines": 0,
        "json_records": 0,
        "parse_errors": 0,
        "schema_errors": 0,
        "client_records": 0,
        "call_records_seen": 0,
        "call_records_counted": 0,
        "duplicate_call_records": 0,
        "invalid_call_records": 0,
        "events": 0,
        "failed_all": 0,
        "failed_summary": 0,
        "nonbool_failed": 0,
        "missing_site": 0,
        "missing_owner": 0,
        "missing_errno": 0,
        "redacted_fields": 0,
        "missing_resultSaved": 0,
        "missing_end": 0,
    }
    seen = set()

    def account_failed(ev, scope, cell, tool, marks):
        kind = safe_kind(ev.get("kind"))
        op = safe_op(ev.get("name"))
        errno = safe_errno(ev.get("errno"))
        site = safe_site(ev.get("site"))
        owner = safe_site(ev.get("owner"))
        failed_val = ev.get("failed", False)
        failed_type = "bool" if isinstance(failed_val, bool) else "nonbool"
        if failed_type == "nonbool":
            stats["nonbool_failed"] += 1
        flags = (
            "begin=" + ("yes" if "begin" in marks else "no"),
            "end=" + ("yes" if "end" in marks else "no"),
            "startSaved=" + ("yes" if "startSaved" in marks else "no"),
            "resultSaved=" + ("yes" if "resultSaved" in marks else "no"),
        )
        key = (
            cell, scope, kind, op, errno, site, owner, tool,
            failed_type, flags[0], flags[1], flags[2], flags[3],
        )
        groups[key] += 1
        cells_all[cell] += 1
        stats["failed_all"] += 1
        if scope == "counted":
            stats["failed_summary"] += 1
            cells_summary[cell] += 1
        if site == "missing":
            stats["missing_site"] += 1
        if owner == "missing":
            stats["missing_owner"] += 1
        if errno == "not_recorded":
            stats["missing_errno"] += 1
        if any(x in ("redacted",) for x in (kind, op, site, owner, tool)) or errno == "redacted":
            stats["redacted_fields"] += 1
        if "resultSaved" not in marks:
            stats["missing_resultSaved"] += 1
        if "end" not in marks:
            stats["missing_end"] += 1

    for file_index, path in enumerate(args.paths):
        for line_no, line in enumerate(read_lines(file_index, path), start=1):
            stats["lines"] += 1
            try:
                rec = json.loads(line)
            except Exception:
                stats["parse_errors"] += 1
                continue
            if not isinstance(rec, dict):
                stats["schema_errors"] += 1
                continue
            stats["json_records"] += 1

            is_client = (rec.get("kind") == "client")
            events = rec.get("events")
            if is_client and events is None:
                events = []
            if not isinstance(events, list):
                stats["schema_errors"] += 1
                events = []
            good_events = []
            for ev in events:
                if isinstance(ev, dict):
                    good_events.append(ev)
                else:
                    stats["schema_errors"] += 1
            stats["events"] += len(good_events)

            if rec.get("kind") == "client":
                stats["client_records"] += 1
                scope, cell = "non_call", "unknown"
            else:
                stats["call_records_seen"] += 1
                rid = rec.get("id")
                parsed = None
                if isinstance(rid, str):
                    parts = rid.split("-")
                    if len(parts) == 7:
                        try:
                            parsed = tuple(int(x) for x in parts[1:7])
                        except ValueError:
                            parsed = None
                if parsed is None:
                    stats["invalid_call_records"] += 1
                    scope, cell = "invalid_call", "unknown"
                    marks = set()
                else:
                    if parsed in seen:
                        stats["duplicate_call_records"] += 1
                        scope = "duplicate_call"
                    else:
                        seen.add(parsed)
                        stats["call_records_counted"] += 1
                        scope = "counted"
                    cell = f"{parsed[0]}:{parsed[1]}:{parsed[2]}"
                    marks = set()
                    for ev in good_events:
                        if ev.get("kind") == "mark" and isinstance(ev.get("name"), str):
                            marks.add(ev["name"])

            tool = safe_tool(rec.get("tool"))
            for ev in good_events:
                if ev.get("failed", False):
                    account_failed(ev, scope, cell, tool, marks)

    selected_cells = sorted(cells_all)
    if args.cell is not None:
        selected_cells = [c for c in selected_cells if c == args.cell]

    selected_groups = []
    for key, count in groups.items():
        if args.cell is None or key[0] == args.cell:
            selected_groups.append((key, count))
    selected_groups.sort(key=lambda item: (-item[1], item[0]))

    selected_all = sum(c for cell, c in cells_all.items()
                       if args.cell is None or cell == args.cell)
    selected_summary = sum(c for cell, c in cells_summary.items()
                           if args.cell is None or cell == args.cell)
    group_sum = sum(count for _, count in selected_groups)
    reconcile = (group_sum == selected_all == selected_summary)
    expected_ok = True
    if args.expected_failed is not None:
        expected_ok = (selected_summary == args.expected_failed)

    print(
        "FAILED_DIAG version=1"
        f" files={stats['files']} lines={stats['lines']} json_records={stats['json_records']}"
        f" parse_errors={stats['parse_errors']} schema_errors={stats['schema_errors']}"
        f" client_records={stats['client_records']} call_records_seen={stats['call_records_seen']}"
        f" call_records_counted={stats['call_records_counted']}"
        f" duplicate_call_records={stats['duplicate_call_records']}"
        f" invalid_call_records={stats['invalid_call_records']}"
        f" events={stats['events']} nonbool_failed={stats['nonbool_failed']}"
    )
    print(
        "FAILED_DIAG"
        f" cell_filter={args.cell if args.cell is not None else 'all'}"
        f" failed_all={selected_all} failed_summary={selected_summary}"
        f" group_sum={group_sum} reconcile={'yes' if reconcile else 'no'}"
        f" missing_resultSaved={stats['missing_resultSaved']}"
        f" missing_end={stats['missing_end']}"
        f" missing_site={stats['missing_site']} missing_owner={stats['missing_owner']}"
        f" missing_errno={stats['missing_errno']} redacted_fields={stats['redacted_fields']}"
    )
    if args.expected_failed is not None:
        print(
            "FAILED_DIAG"
            f" expected_failed={args.expected_failed} matched={'yes' if expected_ok else 'no'}"
        )
    print(
        "FAILED_DIAG diagnostic_only=yes validation_unchanged=yes"
        f" summarize_rejects_failed={'yes' if selected_summary else 'no'}"
    )

    for cell in selected_cells:
        ca = cells_all.get(cell, 0)
        cs = cells_summary.get(cell, 0)
        cg = sum(c for k, c in selected_groups if k[0] == cell)
        print(f"CELL cell={cell} failed_all={ca} failed_summary={cs} group_sum={cg}")

    for key, count in selected_groups:
        (cell, scope, kind, op, errno, site, owner, tool,
         failed_type, f_begin, f_end, f_start, f_result) = key
        print(
            f"GROUP count={count} cell={cell} scope={scope} kind={kind}"
            f" op={op} errno={errno} site={site} owner={owner} tool={tool}"
            f" failed_type={failed_type} {f_begin} {f_end} {f_start} {f_result}"
        )

    bad = (
        stats["parse_errors"] or stats["schema_errors"] or stats["invalid_call_records"]
        or not reconcile or not expected_ok
    )
    if bad:
        print("FAILED_DIAG result=UNRECONCILED")
        raise SystemExit(1)
    print("FAILED_DIAG result=RECONCILED")
    raise SystemExit(0)


if __name__ == "__main__":
    main()
