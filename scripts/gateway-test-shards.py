#!/usr/bin/env python3
"""Partition Go package tests for parallel binary execution.

Usage:
  python3 scripts/gateway-test-shards.py list N --binary B
      Emit N bounded regex patterns, one per shard; reject oversized shards.
  python3 scripts/gateway-test-shards.py chunks N --binary B --out-dir D
      Emit N absolute file paths, one per shard. Each file contains bounded
      regex patterns (one per line) to run sequentially within that shard.
  python3 scripts/gateway-test-shards.py check
      Verify the partition is complete and non-overlapping.
  python3 scripts/gateway-test-shards.py count --binary B
      Print the number of runnable tests.
  python3 scripts/gateway-test-shards.py verify --binary B --log L
      Require a top-level `--- PASS|FAIL|SKIP` result for each expected test,
      using the same binary and runnable-name rule as the partition.

For the non-race agent run, `chunks` and `verify` take --exclude-agent-chrome FILE.
Tests named for the agent package in the Chrome inventory must be runnable in
this binary but must run only in the dedicated Chrome job, not in these shards.

`chunks N` and `verify N` accept --part K/P for a run on P machines (#1125):
part K owns the shards i with i % P == K - 1. `chunks` then emits only those
shards and `verify N` expects only their tests. Both first prove that the
parts together hold every runnable test exactly once, and refuse a part
without tests.

Partitioning: deterministic hash of test name modulo N.
This ensures the same test always goes to the same shard across runs.

Which `-test.list` names are partitioned — fixture-verified 2026-10-30
against a compiled `go test -c` binary of a package holding all four kinds
(Test, Benchmark, Fuzz, Example with and without an Output comment):

  Prefix      Listed by -test.list        Runs under a plain binary run?
  ----------  --------------------------  ------------------------------------
  Test*       yes                         yes; reports `--- PASS/FAIL/SKIP:`
  Fuzz*       yes                         yes (seed corpus); reports like a test
  Example*    only those WITH a           yes; reports like a test
              `// Output:` comment —
              output-less examples are
              not listed at all
  Benchmark*  yes                         NO — needs -test.bench; never reports

So the runnable set is Test*/Fuzz*/Example*: exactly what -test.list emits
minus Benchmark*. `list`/`chunks` partition it and `verify` expects it, so a listed
test can no longer silently miss every shard regex (the old filter kept
only `Test`-prefixed names, dropping Fuzz*/Example* — none existed in
pkg/agent or pkg/gateway at fix time, i.e. a latent gap).
"""

import argparse
import hashlib
import re
import subprocess
import sys
from collections import Counter
from pathlib import Path
from typing import List, Set, Tuple

# Linux limits each argv string to MAX_ARG_STRLEN (131072 bytes on CI's
# 4 KiB pages), regardless of the larger total ARG_MAX budget. Leave room
# for the terminating NUL and count UTF-8 bytes, including regex escaping.
MAX_RUN_REGEX_BYTES = 100000

# Names matching these prefixes are executed by a plain run of the compiled
# test binary and report a top-level result line. See the module docstring
# for the fixture evidence; Benchmark* is deliberately absent (listed by
# -test.list but never executed without -test.bench, so it can never have a
# result line and would make the completeness check fail forever).
RUNNABLE_PREFIXES = ("Test", "Fuzz", "Example")


def is_runnable(name: str) -> bool:
    """Whether a -test.list name runs and reports under a plain binary run."""
    return name.startswith(RUNNABLE_PREFIXES)


def get_test_names(binary_path: str = None) -> List[str]:
    """Get all runnable test names from a compiled test binary or via go test."""
    if binary_path:
        result = subprocess.run(
            [binary_path, "-test.list", ".*"],
            capture_output=True,
            text=True,
            check=True,
        )
        listed = result.stdout.splitlines()
    else:
        # Fallback: use go test -list (requires build tags handled by caller)
        result = subprocess.run(
            ["go", "test", "-list", ".*", "./pkg/gateway"],
            capture_output=True,
            text=True,
            check=True,
        )
        listed = result.stdout.splitlines()
    return [name for name in listed if is_runnable(name)]


def agent_chrome_exclusions(path: str, names: List[str]) -> Set[str]:
    """Return the inventory's agent tests, rejecting entries absent from the binary."""
    try:
        lines = Path(path).read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeError) as error:
        raise ValueError(f"cannot read Chrome test list {path}: {error}") from error
    excluded = set()
    runnable = set(names)
    for number, line in enumerate(lines, start=1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        columns = line.split()
        if len(columns) != 2:
            raise ValueError(f"{path}:{number}: expected a package and test name")
        package, name = columns
        if package == "pkg/agent":
            if name not in runnable:
                raise ValueError(f"{path}:{number}: {name} is not runnable in the compiled binary")
            excluded.add(name)
    if not excluded:
        raise ValueError(f"{path} names no pkg/agent tests")
    return excluded


def partition_tests(names: List[str], n: int) -> List[List[str]]:
    """Partition test names into n shards using hash modulo."""
    shards: List[List[str]] = [[] for _ in range(n)]
    for name in names:
        h = int(hashlib.sha256(name.encode()).hexdigest(), 16)
        shard = h % n
        shards[shard].append(name)
    return shards


def select_part(names: List[str], n: int, part: str) -> Tuple[List[int], List[List[str]]]:
    """The shard numbers of part "K/P" and all n shards.

    Raises ValueError unless the P parts hold every name exactly once and
    this part has tests, so a half cannot be green while a test is in no half.
    """
    match = re.fullmatch(r"([1-9][0-9]*)/([1-9][0-9]*)", part)
    if not match or int(match[1]) > int(match[2]) or n % int(match[2]):
        raise ValueError(f"invalid --part {part!r}: want K/P with K from 1 to P and P dividing the {n} shards")
    index, count = int(match[1]), int(match[2])
    shards = partition_tests(names, n)
    parts = [[i for i in range(n) if i % count == k] for k in range(count)]
    assigned = Counter(name for ids in parts for i in ids for name in shards[i])
    expected = Counter(names)
    if assigned != expected:
        wrong = sorted(name for name in assigned | expected if assigned[name] != expected[name])
        raise ValueError(f"{len(wrong)} tests not in exactly one part: {wrong[:20]}")
    own = parts[index - 1]
    if not any(shards[i] for i in own):
        raise ValueError(f"part {part} has no tests")
    return own, shards


def names_to_regex(names: List[str]) -> str:
    """Build an exact-name -test.run regex, refusing unsafe argv lengths."""
    if not names:
        regex = "^$"  # Match nothing
    elif len(names) == 1:
        regex = f"^{re.escape(names[0])}$"
    else:
        escaped = "|".join(re.escape(n) for n in names)
        regex = f"^({escaped})$"
    size = len(regex.encode("utf-8"))
    if size > MAX_RUN_REGEX_BYTES:
        raise ValueError(
            f"-test.run regex is {size} UTF-8 bytes; limit is {MAX_RUN_REGEX_BYTES} bytes"
        )
    return regex


def names_to_regex_chunks(names: List[str]) -> List[str]:
    """Split one shard into bounded regexes without changing its test order."""
    regexes: List[str] = []
    chunk: List[str] = []
    name_bytes = 0
    for name in names:
        escaped_bytes = len(re.escape(name).encode("utf-8"))
        # Fail clearly if even the singleton cannot fit, before writing a
        # chunk manifest or attempting exec with an oversized argument.
        if escaped_bytes + 2 > MAX_RUN_REGEX_BYTES:
            names_to_regex([name])
        # A singleton has two anchor bytes. Multiple names have four
        # anchor/group bytes plus one separator per existing chunk member.
        candidate_bytes = name_bytes + escaped_bytes + (len(chunk) + 4 if chunk else 2)
        if chunk and candidate_bytes > MAX_RUN_REGEX_BYTES:
            regexes.append(names_to_regex(chunk))
            chunk = []
            name_bytes = 0
        chunk.append(name)
        name_bytes += escaped_bytes
    # Empty shards still get a match-nothing invocation, never an empty
    # -test.run (which would match the entire test binary).
    regexes.append(names_to_regex(chunk))
    return regexes


# Top-level result lines only: `-v` prints subtest results indented and with
# the parent path (`    --- PASS: TestX/sub (0.00s)`), so anchoring at column
# zero and excluding `/` from the name captures exactly one result per
# top-level test (a parent of failed subtests reports its own top-level
# `--- FAIL:` line).
_RESULT_LINE = re.compile(r"^--- (?:PASS|FAIL|SKIP): ([^/]+) \(")
_RUN_LINE = re.compile(r"^=== RUN\s+([^/\s]+)")


def result_names_from_log(log_path: str, started: Set[str] = None) -> Set[str]:
    """Distinct top-level result names; also collect starts when requested."""
    reported: Set[str] = set()
    with open(log_path, encoding="utf-8", errors="replace") as handle:
        for line in handle:
            if match := _RESULT_LINE.match(line):
                reported.add(match.group(1))
            elif started is not None and (match := _RUN_LINE.match(line)):
                started.add(match.group(1))
    return reported


def verify_log(binary_path: str, log_path: str, n: int = 4, part: str = None,
               chrome_list: str = None) -> int:
    """Require a result for each expected test and no execution of delegated tests."""
    expected = get_test_names(binary_path)
    excluded = set()
    if chrome_list is not None:
        try:
            excluded = agent_chrome_exclusions(chrome_list, expected)
        except ValueError as error:
            print(f"CHROME EXCLUSION ERROR: {error}", file=sys.stderr)
            return 1
    if not expected:
        print("ERROR: no runnable tests listed by the binary", file=sys.stderr)
        return 1
    total = len(expected)
    expected = [name for name in expected if name not in excluded]
    scope = ""
    if part is not None:
        try:
            own, shards = select_part(expected, n, part)
        except ValueError as error:
            print(f"ERROR: {error}", file=sys.stderr)
            return 1
        expected = [name for i in own for name in shards[i]]
        scope = f" of part {part} (of {total} in all parts)"
    started = set() if excluded else None
    try:
        reported = result_names_from_log(log_path, started)
    except OSError as error:
        print(f"ERROR: cannot read shard log {log_path}: {error}", file=sys.stderr)
        return 1
    unexpected = excluded & (reported | started) if excluded else set()
    for name in sorted(unexpected):
        print(f"CHROME EXCLUSION ERROR: EXCLUDED TEST RAN: {name}", file=sys.stderr)
    missing = sorted(set(expected) - reported)
    if missing:
        print(
            f"completeness: FAILED — {len(missing)} of {len(expected)} runnable "
            f"listed tests{scope} have no --- PASS/FAIL/SKIP result in {log_path}:",
            file=sys.stderr,
        )
        for name in missing:
            print(f"  MISSING RESULT: {name}", file=sys.stderr)
    if missing or unexpected:
        return 1
    if excluded:
        print(f"{total} listed by the binary, {len(expected)} run here, {len(excluded)} left to the Chrome job")
    print(
        f"completeness: OK — {len(expected)}/{len(expected)} runnable listed "
        f"tests{scope} have top-level results ({len(reported)} distinct result names)"
    )
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cmd", choices=("list", "chunks", "check", "count", "verify"))
    parser.add_argument("n", type=int, nargs="?", default=4, help="Number of shards (for list/chunks)")
    parser.add_argument("--binary", help="Path to pre-compiled test binary")
    parser.add_argument("--log", help="Combined shard log (for verify)")
    parser.add_argument("--out-dir", help="Directory for per-shard regex files (for chunks)")
    parser.add_argument("--part", help="K/P: only the K-th of P parts (for chunks/verify)")
    parser.add_argument("--exclude-agent-chrome", help="Chrome test inventory for the non-race agent run")
    args = parser.parse_args()
    if args.part is not None and args.cmd not in ("chunks", "verify"):
        parser.error("--part is only for chunks and verify")
    if args.cmd == "chunks" and not args.out_dir:
        parser.error("chunks requires --out-dir")
    if args.exclude_agent_chrome is not None and (args.cmd not in ("chunks", "verify") or not args.binary or args.part is not None):
        parser.error("--exclude-agent-chrome requires chunks or verify with --binary and without --part")

    if args.cmd == "verify":
        if not args.binary or not args.log:
            parser.error("verify requires --binary and --log")
        sys.exit(verify_log(args.binary, args.log, args.n, args.part, args.exclude_agent_chrome))

    names = get_test_names(args.binary)
    if not names and args.exclude_agent_chrome is None:
        print("ERROR: no tests found", file=sys.stderr)
        sys.exit(1)
    if args.exclude_agent_chrome is not None:
        try:
            excluded = agent_chrome_exclusions(args.exclude_agent_chrome, names)
        except ValueError as error:
            print(f"CHROME EXCLUSION ERROR: {error}", file=sys.stderr)
            sys.exit(1)
        names = [name for name in names if name not in excluded]

    if args.cmd == "count":
        print(f"{len(names)} tests")
        return

    shards = partition_tests(names, args.n)

    if args.cmd == "check":
        all_assigned = set()
        for i, shard in enumerate(shards):
            for name in shard:
                if name in all_assigned:
                    print(f"ERROR: duplicate assignment: {name}", file=sys.stderr)
                    sys.exit(1)
                all_assigned.add(name)
        missing = set(names) - all_assigned
        if missing:
            print(f"ERROR: unassigned tests: {missing}", file=sys.stderr)
            sys.exit(1)
        print(f"OK: {len(names)} tests partitioned into {args.n} shards")
        for i, shard in enumerate(shards):
            print(f"  shard {i}: {len(shard)} tests")
        return

    try:
        if args.cmd == "list":
            for shard in shards:
                print(names_to_regex(shard))
        elif args.cmd == "chunks":
            directory = Path(args.out_dir).resolve()
            directory.mkdir(parents=True, exist_ok=True)
            own = list(range(args.n))
            if args.part is not None:
                own, shards = select_part(names, args.n, args.part)
                print(
                    f"this run is part {args.part}: {sum(len(shards[i]) for i in own)} of {len(names)} "
                    f"runnable tests, shards {' '.join(map(str, own))} of {args.n}",
                    file=sys.stderr,
                )
            for i, shard in enumerate(shards):
                if i not in own:
                    continue
                regexes = names_to_regex_chunks(shard)
                path = directory / f"shard-{i}.regexes"
                path.write_text("\n".join(regexes) + "\n", encoding="utf-8")
                print(path)
    except (ValueError, OSError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
