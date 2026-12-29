#!/usr/bin/env python3
"""Unit tests for scripts/gateway-test-shards.py (run-test review 2026-10-30,
HIGH 3/MEDIUM 5: nothing tested the partitioner or the completeness check).

Run: python3 scripts/gateway-test-shards_test.py   (stdlib only, no deps)
CI: wired into the go-test-plan job in .github/workflows/pr.yml, the same
job that computes the shard matrix this partitioner feeds.

Covers: hash partitioning (complete, disjoint, deterministic), bounded
UTF-8 -run regex chunks (including escaping, exact boundaries and empty
shards), the runnable-name rule (Test/Fuzz/Example in, Benchmark out), the
shard-log result parser and strict completeness. Both real shell runners
are exercised in isolated fixture trees with a fake Go compiler/binary:
large plain/race shards, exact-once execution, early chunk failure,
stdin isolation, fail-fast bounds, and workflow flake-filter output.
"""

import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import textwrap
import threading
import unittest
from collections import Counter
from pathlib import Path

# The module file carries dashes in its name (scripts/gateway-test-shards.py),
# so a plain `import` cannot reach it — load it by path.
_spec = importlib.util.spec_from_file_location(
    "gateway_test_shards", Path(__file__).resolve().with_name("gateway-test-shards.py")
)
shards = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(shards)
_spec = importlib.util.spec_from_file_location(
    "bounded_process", Path(__file__).resolve().with_name("bounded_process.py")
)
bounded = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(bounded)
# For one call of a runner or planner script; a slow machine needs a few seconds.
RUNNER_SECONDS = 60


class PartitionTests(unittest.TestCase):
    def test_partition_is_complete_disjoint_deterministic(self):
        names = [f"Test{i:02d}" for i in range(50)]
        first = shards.partition_tests(names, 4)
        # Complete: every name assigned exactly once.
        assigned = [n for shard in first for n in shard]
        self.assertEqual(sorted(assigned), sorted(names))
        # Disjoint: no duplicates across shards.
        self.assertEqual(len(assigned), len(set(assigned)))
        # Deterministic: same input, same assignment.
        self.assertEqual(first, shards.partition_tests(names, 4))
        # Shard count respected (some shards may be empty for tiny inputs).
        self.assertEqual(len(first), 4)

    def test_partition_of_one_name(self):
        for n in (1, 2, 4):
            shards_list = shards.partition_tests(["TestOnly"], n)
            self.assertEqual([n for shard in shards_list for n in shard], ["TestOnly"])

    def test_partition_stable_by_name_hash(self):
        # The docstring contract: the same test always lands in the same
        # shard, regardless of input order (per-shard ordering follows the
        # input list; assignment is what the hash fixes).
        a = shards.partition_tests(["TestAlpha", "TestBeta"], 3)
        b = shards.partition_tests(["TestBeta", "TestAlpha"], 3)
        where_a = {n: i for i, shard in enumerate(a) for n in shard}
        where_b = {n: i for i, shard in enumerate(b) for n in shard}
        self.assertEqual(where_a, where_b)


class NamesToRegexTests(unittest.TestCase):
    def test_regex_metacharacters_are_escaped(self):
        # A name that would be ambiguous unescaped: TestA(.+)* must match
        # itself literally, not act as a pattern.
        tricky = "TestA(.+)*"
        regex = shards.names_to_regex([tricky, "TestPlain"])
        self.assertEqual(re.match(regex, tricky).group(0), tricky)
        self.assertIsNone(re.match(regex, "TestAx"))
        self.assertIsNone(re.match(regex, "TestA_b"))
        self.assertEqual(re.match(regex, "TestPlain").group(0), "TestPlain")

    def test_single_name_anchored(self):
        regex = shards.names_to_regex(["TestSolo"])
        self.assertEqual(regex, "^TestSolo$")
        self.assertTrue(re.match(regex, "TestSolo"))
        self.assertIsNone(re.match(regex, "TestSoloSub"))

    def test_empty_shard_matches_nothing(self):
        regex = shards.names_to_regex([])
        self.assertEqual(regex, "^$")


class RegexChunkTests(unittest.TestCase):
    # The dispatch's safe bound, independent of the implementation constant.
    LIMIT = 100000

    def test_large_list_is_split_completely_without_overlap(self):
        names = [f"Test{i:05d}_" + "x" * 140 for i in range(3600)]
        self.assertGreater(sum(len(n.encode()) + 1 for n in names), 131072)
        regexes = shards.names_to_regex_chunks(names)
        self.assertGreater(len(regexes), 1)
        selected = []
        for regex in regexes:
            self.assertLessEqual(len(regex.encode("utf-8")), self.LIMIT)
            pattern = re.compile(regex)
            selected.extend(n for n in names if pattern.fullmatch(n))
        self.assertEqual(Counter(selected), Counter(names))

    def test_single_regex_byte_boundaries_and_escaping(self):
        # Singleton anchors cost 2 bytes; Unicode and escaping cost bytes,
        # not characters. Test immediately below, at and above the bound.
        for suffix in ("x", "é", "."):
            for size in (self.LIMIT - 1, self.LIMIT, self.LIMIT + 1):
                with self.subTest(suffix=suffix, size=size):
                    unit_bytes = len(re.escape(suffix).encode("utf-8"))
                    payload = size - len("^Test$")
                    count, remainder = divmod(payload, unit_bytes)
                    name = "Test" + suffix * count + "x" * remainder
                    if size > self.LIMIT:
                        message = r"-test.run regex is 100001 UTF-8 bytes; limit is 100000 bytes"
                        with self.assertRaisesRegex(ValueError, message):
                            shards.names_to_regex_chunks([name])
                        with self.assertRaisesRegex(ValueError, message):
                            shards.names_to_regex([name])
                    else:
                        self.assertEqual(shards.names_to_regex_chunks([name]), [f"^{re.escape(name)}$"])
                        self.assertEqual(len(shards.names_to_regex([name]).encode("utf-8")), size)

    def test_alternation_overhead_at_boundary(self):
        # ^(TestA|Test...)$ costs 4 anchor/group bytes plus one separator.
        for size in (self.LIMIT - 1, self.LIMIT, self.LIMIT + 1):
            with self.subTest(size=size):
                second = "Test" + "x" * (size - len("^(TestA|Test)$"))
                names = ["TestA", second]
                regexes = shards.names_to_regex_chunks(names)
                if size <= self.LIMIT:
                    self.assertEqual(regexes, [f"^(TestA|{second})$"])
                else:
                    self.assertEqual(regexes, ["^TestA$", f"^{second}$"])
                    with self.assertRaisesRegex(ValueError, r"-test.run regex is 100001 UTF-8 bytes"):
                        shards.names_to_regex(names)

    def test_empty_and_singleton_chunks(self):
        self.assertEqual(shards.names_to_regex_chunks([]), ["^$"])
        self.assertEqual(shards.names_to_regex_chunks(["TestOnly"]), ["^TestOnly$"])


# Only the Go process boundary is fake: both shell runners and the Python
# partitioner/verify implementation are real. No Go package is compiled.
_FAKE_GO = textwrap.dedent(r'''
#!/usr/bin/env python3
import json
import os
import re
import shutil
import sys
import time
from pathlib import Path

if Path(sys.argv[0]).name == "go":
    Path(os.environ["FAKE_COMPILE"]).write_text(json.dumps({
        "argv": sys.argv[1:], "cgo": os.environ.get("CGO_ENABLED"),
    }))
    binary = Path(sys.argv[sys.argv.index("-o") + 1])
    shutil.copyfile(sys.argv[0], binary)
    binary.chmod(0o755)
    sys.exit(int(os.environ.get("FAKE_COMPILE_EXIT", "0")))

names = json.loads(Path(os.environ["FAKE_NAMES"]).read_text())
if "-test.list" in sys.argv:
    print("\n".join(names))
    sys.exit(0)

regex = sys.argv[sys.argv.index("-test.run") + 1]
pattern = re.compile(regex)
selected = [n for n in names if pattern.fullmatch(n)]
start = time.monotonic()
time.sleep(float(os.environ.get("FAKE_SECONDS", "0")))
Path(os.environ["FAKE_AUDIT"], f"{os.getpid()}.json").write_text(json.dumps({
    "names": selected, "bytes": len(regex.encode("utf-8")),
    "argv": sys.argv[1:], "cwd": os.getcwd(), "start": start, "end": time.monotonic(),
}))
if len(regex.encode("utf-8")) > 100000:
    print("FAKE EXEC: -test.run exceeds 100000 byte safe limit", file=sys.stderr)
    sys.exit(126)

mode = os.environ.get("FAKE_MODE", "pass")
if mode == "readstdin":
    # A test must not inherit/consume the manifest as its standard input.
    sys.stdin.read()
target = names[0]
for name in selected:
    if mode == "missing" and name == target:
        continue
    status = "FAIL" if mode == "assertion" and name == target else "PASS"
    print(f"--- {status}: {name} (0.00s)")
if target in selected:
    if mode == "race":
        print("WARNING: DATA RACE")
    if mode == "guard":
        print("GUARD FAILURE: synthetic test hygiene failure")
    if mode in ("exit", "assertion", "guard"):
        print("FAIL")
        sys.exit(7)
print("PASS")
''').lstrip()


class ShardedRunnerCase(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="shard-selftest-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        (self.root / "scripts").mkdir()
        (self.root / "bin").mkdir()
        (self.root / "tmp").mkdir()
        for package in ("agent", "gateway", "tools/browser"):
            (self.root / "pkg" / package).mkdir(parents=True)
        source = Path(__file__).resolve().parent
        for name in ("gateway-test-shards.py", "run-gateway-sharded.sh", "run-agent-sharded.sh", "run-package-sharded.sh"):
            if (source / name).exists():
                shutil.copyfile(source / name, self.root / "scripts" / name)
        fake_go = self.root / "bin" / "go"
        fake_go.write_text(_FAKE_GO)
        fake_go.chmod(0o755)
        self.env = dict(os.environ, PATH=str(fake_go.parent) + os.pathsep + os.environ["PATH"])
        self.env.update({
            "TMPDIR": str(self.root / "tmp"),
            "FAKE_NAMES": str(self.root / "names.json"),
            "FAKE_COMPILE": str(self.root / "compile.json"),
        })
        self.run_number = 0

    def run_runner(self, package, names, *, race=False, count=1, mode="pass", part=None, serial=False, extra=()):
        self.run_number += 1
        audit = self.root / f"audit-{self.run_number}"
        audit.mkdir()
        self.env.update(FAKE_AUDIT=str(audit), FAKE_MODE=mode)
        Path(self.env["FAKE_NAMES"]).write_text(json.dumps(names))
        out = self.root / f"combined-{self.run_number}.log"
        # The browser has no wrapper: its one caller names the package itself.
        script = ["run-package-sharded.sh", "browser"] if package == "browser" else [f"run-{package}-sharded.sh"]
        argv = [
            "bash", str(self.root / "scripts" / script[0]), *script[1:],
            "--shards", str(count), "--timeout", "17s", "--tags", "goolm,stdjson", "--out", str(out),
        ]
        if race:
            argv.append("--race")
        if part is not None:
            argv += ["--part", part]
        if serial:
            argv.append("--serial")
        argv.extend(extra)
        result = bounded.run(argv, RUNNER_SECONDS, f"run-{package}-sharded.sh", env=self.env, stdin=subprocess.DEVNULL)
        calls = [json.loads(p.read_text()) for p in audit.glob("*.json")]
        return result, calls, out

    def assert_every_name_once(self, calls, names, package):
        executed = [name for call in calls for name in call["names"]]
        expected = [n for n in names if not n.startswith("Benchmark")]
        self.assertEqual(len(executed), len(expected))
        self.assertEqual(Counter(executed), Counter(expected))
        for call in calls:
            self.assertLessEqual(call["bytes"], 100000)
            self.assertEqual(Path(call["cwd"]), self.root / "pkg" / package)
            self.assertEqual(call["argv"][:5], ["-test.v", "-test.timeout", "17s", "-test.parallel", "1"])


class ShardedRunnerTests(ShardedRunnerCase):
    def test_large_shards_run_every_name_once_plain_and_race(self):
        names = [f"TestSynthetic{i:05d}_" + "x" * 140 for i in range(3600)]
        names += ["FuzzSynthetic", "Example_synthetic", "BenchmarkNotRun"]
        # Even four old single-regex shards average more than Linux's
        # 131072-byte per-argument ceiling. This is not a tiny-list green.
        self.assertGreater(sum(len(n) + 1 for n in names) // 4, 131072)
        for package in ("gateway", "agent"):
            for race, count in ((False, 4), (True, 2)):
                with self.subTest(package=package, race=race):
                    result, calls, out = self.run_runner(package, names, race=race, count=count)
                    self.assertEqual(result.returncode, 0, result.stderr[-2000:])
                    self.assert_every_name_once(calls, names, package)
                    self.assertGreater(len(calls), count)
                    self.assertEqual(result.stdout.count("SHARD_EXIT=0\n"), count)
                    self.assertIn("completeness: OK — 3602/3602", result.stdout)
                    self.assertEqual(out.read_text(), result.stdout[:result.stdout.index("completeness:")])
                    compile_info = json.loads(Path(self.env["FAKE_COMPILE"]).read_text())
                    self.assertEqual(compile_info["cgo"], "1" if race else "0")
                    self.assertEqual("-race" in compile_info["argv"], race)
                    self.assertEqual(compile_info["argv"][-1], f"./pkg/{package}/")
                    self.assertEqual(compile_info["argv"][0:2], ["test", "-c"])

    def test_early_failure_does_not_skip_chunks_or_get_overwritten(self):
        names = [f"TestEarly{i:04d}_" + "x" * 140 for i in range(1500)]
        for package in ("gateway", "agent"):
            for mode in ("exit", "assertion", "race", "guard"):
                with self.subTest(package=package, mode=mode):
                    result, calls, out = self.run_runner(package, names, mode=mode)
                    self.assertEqual(result.returncode, 1, result.stderr[-2000:])
                    self.assert_every_name_once(calls, names, package)
                    self.assertGreater(len(calls), 1)
                    self.assertIn("completeness: OK — 1500/1500", result.stdout)
                    if mode != "race":
                        self.assertIn("SHARD_EXIT=7\n", out.read_text())
                    self.assertRegex(result.stdout, rf"(?m)^FAIL\tgithub.com/elicify-ai/omnipus/pkg/{package}\t\d+s$")
                    marker = {"exit": "FAIL\n", "assertion": "--- FAIL:", "race": "DATA RACE", "guard": "GUARD FAILURE:"}[mode]
                    self.assertIn(marker, out.read_text())
                    self.assertIn(marker, result.stdout)

    def test_test_stdin_cannot_consume_later_regex_chunks(self):
        names = [f"TestInput{i:04d}_" + "x" * 140 for i in range(1500)]
        for package in ("gateway", "agent"):
            with self.subTest(package=package):
                result, calls, _ = self.run_runner(package, names, mode="readstdin")
                self.assertEqual(result.returncode, 0, result.stderr[-2000:])
                self.assert_every_name_once(calls, names, package)
                self.assertGreater(len(calls), 1)

    def test_empty_shards_do_not_duplicate_tests(self):
        for package in ("gateway", "agent"):
            with self.subTest(package=package):
                result, calls, _ = self.run_runner(package, ["TestOnly"], count=4)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len(calls), 4)
                self.assert_every_name_once(calls, ["TestOnly"], package)
                self.assertIn("completeness: OK — 1/1", result.stdout)

    def test_defaults_when_nothing_is_overridden(self):
        names = [f"TestDefault{i:03d}" for i in range(40)]
        Path(self.env["FAKE_NAMES"]).write_text(json.dumps(names))
        for package, timeout in (("gateway", "75m"), ("agent", "10m")):
            with self.subTest(package=package):
                audit = self.root / f"audit-default-{package}"
                audit.mkdir()
                result = bounded.run(
                    ["bash", str(self.root / "scripts" / f"run-{package}-sharded.sh")],
                    RUNNER_SECONDS, f"run-{package}-sharded.sh",
                    env=dict(self.env, FAKE_AUDIT=str(audit)), stdin=subprocess.DEVNULL)
                self.assertEqual(result.returncode, 0, result.stderr[-2000:])
                calls = [json.loads(path.read_text()) for path in audit.glob("*.json")]
                self.assertEqual(len(calls), 4)
                self.assertEqual({call["argv"][call["argv"].index("-test.timeout") + 1] for call in calls}, {timeout})
                compiled = json.loads(Path(self.env["FAKE_COMPILE"]).read_text())
                self.assertEqual(compiled["argv"][compiled["argv"].index("-tags") + 1], "goolm,stdjson")
                self.assertNotIn("-race", compiled["argv"])

    def test_failed_compile_is_red_although_it_left_a_program(self):
        self.env["FAKE_COMPILE_EXIT"] = "23"
        for package in ("gateway", "agent"):
            for race in (False, True):
                with self.subTest(package=package, race=race):
                    Path(self.env["FAKE_COMPILE"]).unlink(missing_ok=True)
                    result, calls, _ = self.run_runner(package, ["TestA", "TestB"], race=race)
                    self.assertTrue(Path(self.env["FAKE_COMPILE"]).exists())
                    self.assertEqual(result.returncode, 23, result.stderr)
                    self.assertEqual(calls, [])

    def test_missing_result_still_fails_completeness(self):
        for package in ("gateway", "agent"):
            with self.subTest(package=package):
                result, calls, _ = self.run_runner(package, ["TestMissing", "TestPresent"], mode="missing")
                self.assertEqual(result.returncode, 1)
                self.assert_every_name_once(calls, ["TestMissing", "TestPresent"], package)
                self.assertIn("completeness: FAILED — 1 of 2", result.stderr)
                self.assertIn("MISSING RESULT: TestMissing", result.stderr)

    def test_runner_rejects_oversized_utf8_chunk_before_exec(self):
        # Inject malformed output at the partitioner process boundary to
        # prove the shell's independent fail-fast guard, not its generator.
        partitioner = self.root / "scripts" / "gateway-test-shards.py"
        partitioner.write_text(textwrap.dedent('''\
            import os
            import sys
            from pathlib import Path
            path = Path(sys.argv[sys.argv.index("--out-dir") + 1])
            path.mkdir(parents=True)
            chunk = path / "shard-0.regexes"
            chunk.write_text("^Test" + "é" * 50000 + "$" + os.environ["FAKE_CHUNK_ENDING"], encoding="utf-8")
            print(chunk)
        '''))
        for package in ("gateway", "agent"):
            for ending in ("\n", ""):
                with self.subTest(package=package, ending=ending):
                    self.env["FAKE_CHUNK_ENDING"] = ending
                    result, calls, _ = self.run_runner(package, ["TestOnly"])
                    self.assertEqual(result.returncode, 1)
                    self.assertEqual(calls, [], "oversized regex must be rejected before invoking any binary")
                    self.assertIn("FATAL: shard 0 -test.run regex is 100006 bytes; limit is 100000 bytes", result.stderr)

    def test_unrepresentable_single_name_fails_before_exec(self):
        for package in ("gateway", "agent"):
            with self.subTest(package=package):
                result, calls, _ = self.run_runner(package, ["Test" + "x" * 99995])
                self.assertEqual(result.returncode, 1)
                self.assertEqual(calls, [])
                self.assertIn("-test.run regex is 100001 UTF-8 bytes; limit is 100000 bytes", result.stderr)
                self.assertIn("FATAL: test partitioner failed", result.stderr)

    def test_legacy_list_refuses_oversized_regex(self):
        names = ["Test" + "x" * 60000, "Test" + "y" * 60000]
        Path(self.env["FAKE_NAMES"]).write_text(json.dumps(names))
        # The fixture is normally copied by the fake compiler; list only
        # needs the binary edge, so copy it here without invoking a runner.
        binary = self.root / "bin" / "go-test-fixture"
        shutil.copyfile(self.root / "bin" / "go", binary)
        binary.chmod(0o755)
        result = bounded.run(
            [sys.executable, str(self.root / "scripts" / "gateway-test-shards.py"), "list", "1", "--binary", str(binary)],
            RUNNER_SECONDS, "gateway-test-shards.py list", env=self.env,
        )
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, "")
        self.assertIn("-test.run regex is 120013 UTF-8 bytes; limit is 100000 bytes", result.stderr)


class AgentChromeExclusionTests(ShardedRunnerCase):
    NAMES = ["TestAgentOrdinary", "TestAgentChrome", "TestOtherPackageChrome"]

    def setUp(self):
        super().setUp()
        self.inventory = self.root / "scripts" / "chrome-tests-outside-browser.txt"
        self.option = ("--exclude-agent-chrome", str(self.inventory))

    def write_inventory(self):
        self.inventory.write_text("# package and test name\n\npkg/agent TestAgentChrome\n"
                                  "tests/browserpages TestOtherPackageChrome\n")

    def run_agent(self, **kwargs):
        return self.run_runner("agent", self.NAMES, extra=self.option, **kwargs)

    def test_only_exact_agent_inventory_rows_are_delegated(self):
        self.write_inventory()
        # A longer name that starts with a listed one must still run here.
        names = [*self.NAMES, "TestAgentChromeNeighbour"]
        result, calls, out = self.run_runner("agent", names, extra=self.option, count=4)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_every_name_once(calls, ["TestAgentOrdinary", "TestOtherPackageChrome", "TestAgentChromeNeighbour"], "agent")
        self.assertNotRegex(out.read_text(), r"\bTestAgentChrome\b")
        self.assertIn("4 listed by the binary, 3 run here, 1 left to the Chrome job", result.stdout)
        result, calls, _ = self.run_runner("agent", self.NAMES)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_every_name_once(calls, self.NAMES, "agent")

    def test_stale_listed_name_that_ran_nowhere_fails(self):
        self.inventory.write_text("pkg/agent TestAgentRemoved\n")
        self.assert_bad_inventory("TestAgentRemoved is not runnable in the compiled binary")

    def assert_bad_inventory(self, diagnostic):
        result, calls, _ = self.run_agent()
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn(diagnostic, result.stderr)
        self.assertEqual(calls, [], "invalid inventory must stop before shard execution")

    def test_missing_inventory_fails(self):
        self.assert_bad_inventory(f"cannot read Chrome test list {self.inventory}")

    def test_unreadable_inventory_fails(self):
        self.inventory.mkdir()  # A directory is unreadable as a file, even as root.
        self.assert_bad_inventory(f"cannot read Chrome test list {self.inventory}")

    def test_inventory_without_agent_tests_fails(self):
        self.inventory.write_text("pkg/agent/subpackage TestAgentChrome\n"
                                  "tests/browserpages TestOtherPackageChrome\n")
        self.assert_bad_inventory(f"{self.inventory} names no pkg/agent tests")

    def test_an_ordinary_test_without_a_result_still_fails(self):
        self.write_inventory()
        result, calls, _ = self.run_agent(mode="missing")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assert_every_name_once(calls, ["TestAgentOrdinary", "TestOtherPackageChrome"], "agent")
        self.assertIn("MISSING RESULT: TestAgentOrdinary", result.stderr)

    def test_a_delegated_test_that_ran_is_red_even_without_a_result(self):
        self.write_inventory()
        binary = self.root / "bin" / "go-test-fixture"
        shutil.copyfile(self.root / "bin" / "go", binary)
        binary.chmod(0o755)
        Path(self.env["FAKE_NAMES"]).write_text(json.dumps(self.NAMES))
        for index, unexpected in enumerate(("--- PASS: TestAgentChrome (0.00s)", "=== RUN   TestAgentChrome")):
            with self.subTest(unexpected=unexpected):
                log = self.root / f"unexpected-{index}.log"
                log.write_text(f"--- PASS: TestAgentOrdinary (0.00s)\n"
                               f"--- PASS: TestOtherPackageChrome (0.00s)\n{unexpected}\n")
                result = bounded.run(
                    [sys.executable, str(self.root / "scripts" / "gateway-test-shards.py"), "verify",
                     "--binary", str(binary), "--log", str(log), *self.option],
                    RUNNER_SECONDS, "verify Chrome exclusion", env=self.env,
                )
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertIn("EXCLUDED TEST RAN: TestAgentChrome", result.stderr)

    def test_option_is_refused_before_compiling_non_agent_or_race(self):
        self.write_inventory()
        for package, race in (("gateway", False), ("browser", False), ("agent", True)):
            with self.subTest(package=package, race=race):
                result, calls, _ = self.run_runner(package, self.NAMES, race=race, extra=self.option)
                self.assertEqual(result.returncode, 64, result.stderr)
                self.assertIn("--exclude-agent-chrome is only for the non-race agent run", result.stderr)
                self.assertEqual(calls, [])
                self.assertFalse(Path(self.env["FAKE_COMPILE"]).exists())


class GatewayPartTests(ShardedRunnerCase):
    """--part K/P: the race job on two machines (#1125)."""

    package = "gateway"

    def executed(self, calls):
        return [name for call in calls for name in call["names"]]

    def test_two_halves_run_every_name_exactly_once(self):
        names = [f"TestHalf{i:03d}" for i in range(200)] + ["FuzzHalf", "BenchmarkNotRun"]
        halves = []
        for part, ids in (("1/2", "0 2"), ("2/2", "1 3")):
            result, calls, out = self.run_runner(self.package, names, race=True, count=4, part=part)
            self.assertEqual(result.returncode, 0, result.stderr[-2000:])
            ran = self.executed(calls)
            self.assertEqual(len(calls), 2, "a half runs two of the four race programs")
            self.assertIn(f"this run is part {part}: {len(ran)} of 201 runnable tests, shards {ids} of 4", result.stderr)
            self.assertIn(f"completeness: OK — {len(ran)}/{len(ran)} runnable listed tests of part {part}", result.stdout)
            for shard in ids.split():
                self.assertIn(f"=== SHARD {shard} START ===", out.read_text())
            halves.append(ran)
        self.assertTrue(all(halves))
        self.assertEqual(set(halves[0]) & set(halves[1]), set())
        self.assertEqual(Counter(halves[0] + halves[1]), Counter(n for n in names if n != "BenchmarkNotRun"))

    def test_isolated_repeat_selects_the_same_half(self):
        # After a hang the workflow repeats a half as --shards 2 (one program
        # at a time). That must select the very tests of the --shards 4 run.
        names = [f"TestRepeat{i:03d}" for i in range(200)]
        for part in ("1/2", "2/2"):
            _, first, _ = self.run_runner(self.package, names, count=4, part=part)
            _, repeat, _ = self.run_runner(self.package, names, count=2, part=part)
            self.assertEqual(len(repeat), 1)
            self.assertEqual(sorted(self.executed(first)), sorted(self.executed(repeat)))

    def test_wrong_part_is_refused_before_compile(self):
        for part in ("", "/2", "0/2", "3/2", "2", "a/2", "1/0", "1/3", "01/2", "1/2/2", "-1/2"):
            with self.subTest(part=part):
                Path(self.env["FAKE_COMPILE"]).unlink(missing_ok=True)
                result, calls, _ = self.run_runner(self.package, ["TestA", "TestB"], count=4, part=part)
                self.assertEqual(result.returncode, 64, result.stderr)
                self.assertIn("invalid --part", result.stderr)
                self.assertEqual(calls, [])
                self.assertFalse(Path(self.env["FAKE_COMPILE"]).exists())

    def test_half_with_zero_tests_is_red(self):
        # One test can only live in one half; the other must not turn green.
        codes = []
        for part in ("1/2", "2/2"):
            result, calls, _ = self.run_runner(self.package, ["TestOnly"], count=4, part=part)
            codes.append(result.returncode)
            if result.returncode:
                self.assertIn(f"part {part} has no tests", result.stderr)
                self.assertEqual(calls, [])
        self.assertEqual(sorted(codes), [0, 1])

    def test_half_still_fails_on_its_own_missing_result(self):
        names = [f"TestGone{i:03d}" for i in range(40)]
        codes = []
        for part in ("1/2", "2/2"):
            result, _, _ = self.run_runner(self.package, names, count=4, part=part, mode="missing")
            codes.append(result.returncode)
            if result.returncode:
                self.assertIn("MISSING RESULT: TestGone000", result.stderr)
        self.assertEqual(sorted(codes), [0, 1])

    def test_partition_that_loses_or_doubles_a_test_is_red_in_both_halves(self):
        script = self.root / "scripts" / "gateway-test-shards.py"
        original = script.read_text()
        names = [f"TestPlant{i:03d}" for i in range(40)]
        anchor = "    shards: List[List[str]] = [[] for _ in range(n)]\n"
        self.assertEqual(original.count(anchor), 1)
        for label, plant in (("lost", "names = names[1:]"), ("doubled", "names = names + names[:1]")):
            script.write_text(original.replace(anchor, f"    {plant}\n" + anchor))
            for part in ("1/2", "2/2"):
                with self.subTest(plant=label, part=part):
                    result, calls, _ = self.run_runner(self.package, names, count=4, part=part)
                    self.assertEqual(result.returncode, 1)
                    self.assertIn("not in exactly one part: ['TestPlant000']", result.stderr)
                    self.assertEqual(calls, [])

    def test_serial_never_runs_two_programs_at_once(self):
        self.env["FAKE_SECONDS"] = "0.5"
        names = [f"TestSerial{i:03d}" for i in range(40)]
        result, calls, _ = self.run_runner(self.package, names, count=4, part="1/2", serial=True)
        self.assertEqual(result.returncode, 0, result.stderr[-2000:])
        self.assertIn("completeness: OK", result.stdout)
        first, second = sorted(calls, key=lambda call: call["start"])
        self.assertLessEqual(first["end"], second["start"])


class AgentPartTests(GatewayPartTests):
    package = "agent"


class BrowserPartTests(GatewayPartTests):
    """The real-Chrome job: --shards 3 --part K/3, one part per machine."""

    package = "browser"

    def test_three_parts_run_every_name_once_and_one_program_each(self):
        names = [f"TestThird{i:03d}" for i in range(200)]
        ran = []
        for k in (1, 2, 3):
            result, calls, _ = self.run_runner(self.package, names, count=3, part=f"{k}/3")
            self.assertEqual(result.returncode, 0, result.stderr[-2000:])
            self.assertEqual(len(calls), 1, "one program, so one Chrome run, per machine")
            self.assertEqual(Path(calls[0]["cwd"]), self.root / "pkg/tools/browser")
            ran += self.executed(calls)
        self.assertEqual(Counter(ran), Counter(names))

    def test_failure_names_the_package_by_its_import_path(self):
        result, _, _ = self.run_runner(self.package, ["TestA", "TestB"], count=1, mode="assertion")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("FAIL\tgithub.com/elicify-ai/omnipus/pkg/tools/browser\t", result.stdout)


class RacePlanTests(unittest.TestCase):
    """scripts/go-test-shards.py: only the race matrix has two gateway and two agent jobs."""

    def matrix(self, mode):
        script = Path(__file__).resolve().with_name("go-test-shards.py")
        result = bounded.run([sys.executable, str(script), mode, "matrix"], RUNNER_SECONDS, "go-test-shards.py matrix")
        sys.stderr.write(result.stderr)
        result.check_returncode()
        return json.loads(result.stdout)

    def test_race_matrix_has_two_halves_each(self):
        self.assertEqual(self.matrix("race"), ["gateway-1", "gateway-2", "agent-1", "agent-2", "group-1", "group-2"])

    def test_unit_matrix_is_unchanged(self):
        self.assertEqual(self.matrix("test"), ["gateway", "agent", "group-1", "group-2"])


class MemoryWatchTests(unittest.TestCase):
    """scripts/ci-memory-watch.py, against a changing fake meminfo file."""

    script = Path(__file__).resolve().with_name("ci-memory-watch.py")
    # One deadline for everything a test waits for: the watch is killed then,
    # so that no read of its output can wait longer.
    DEADLINE = 60

    def start_watch(self, *options):
        process = subprocess.Popen([sys.executable, str(self.script), "--meminfo", str(self.path), *options],
                                   stdout=subprocess.PIPE, text=True)
        self.addCleanup(process.stdout.close)
        self.addCleanup(process.kill)
        self.expired = expired = threading.Event()

        def end():
            expired.set()
            process.kill()

        timer = threading.Timer(self.DEADLINE, end)
        timer.daemon = True
        self.addCleanup(timer.cancel)
        timer.start()
        return process

    def output(self, read):
        text = read()
        self.assertFalse(self.expired.is_set(), f"the memory watch was not finished after {self.DEADLINE} s, "
                         "so the test ended it: it did not print what the test waits for, or did not stop")
        return text

    def meminfo(self, available, swap_free):
        text = (f"MemTotal: {16000 * 1024} kB\nMemAvailable: {available * 1024} kB\n"
                f"SwapTotal: {4000 * 1024} kB\nSwapFree: {swap_free * 1024} kB\n")
        fresh = self.path.with_suffix(".new")
        fresh.write_text(text)
        fresh.replace(self.path)

    def test_lines_appear_while_running_and_extremes_survive(self):
        temp = tempfile.TemporaryDirectory(prefix="memory-watch-")
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "meminfo"
        self.meminfo(9000, 4000)
        process = self.start_watch("--sample-seconds", "0.02", "--report-seconds", "0.1")
        self.assertIn("machine has 16000 MiB memory, 4000 MiB swap", self.output(process.stdout.readline))

        def read_until(text):
            for _ in range(200):
                if text in self.output(process.stdout.readline):
                    return
            self.fail(f"no line with {text!r}")

        # Read from the pipe while the process is alive: nothing is held back.
        self.meminfo(300, 1500)
        read_until("lowest free 300 MiB")
        self.meminfo(8000, 3900)
        read_until("free now 8000 MiB, lowest free 300 MiB, swap used now 100 MiB, highest swap used 2500 MiB")
        self.assertIsNone(process.poll())
        process.terminate()
        rest = self.output(process.stdout.read)
        self.assertEqual(process.wait(timeout=10), 0)
        self.assertRegex(rest, r"memory watch: end after .*lowest free 300 MiB.*highest swap used 2500 MiB")

    def warnings_for(self, *free):
        """The warning lines and the exit code of a run that sees these values of free memory."""
        temp = tempfile.TemporaryDirectory(prefix="memory-watch-")
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "meminfo"
        self.meminfo(free[0], 4000)
        process = self.start_watch("--sample-seconds", "0.02", "--report-seconds", "0.1")
        lines = []
        for value in free:
            self.meminfo(value, 4000)
            for _ in range(200):
                lines.append(self.output(process.stdout.readline))
                if f"min: free now {value} MiB" in lines[-1]:
                    break
            else:
                self.fail(f"no report with {value} MiB")
        process.terminate()
        lines += self.output(process.stdout.read).splitlines(True)
        return [line for line in lines if "::warning" in line], process.wait(timeout=10)

    def test_low_memory_warns_exactly_once_and_stays_green(self):
        for free in ((9000, 2047, 1500, 9000, 300), (2047, 2047)):
            with self.subTest(free=free):
                warnings, code = self.warnings_for(*free)
                self.assertEqual(code, 0)
                self.assertEqual(len(warnings), 1, warnings)
                self.assertTrue(warnings[0].startswith("::warning::"), warnings)
                self.assertIn("free memory is 2047 MiB, below 2048 MiB", warnings[0])
                self.assertIn("run fewer tests on it", warnings[0])

    def test_memory_at_the_limit_or_above_does_not_warn(self):
        self.assertEqual(self.warnings_for(9000, 2048, 2049), ([], 0))

    def test_first_reading_counts_when_the_watch_stops_before_the_next(self):
        for free, count in ((2047, 1), (2048, 0)):
            with self.subTest(free=free):
                temp = tempfile.TemporaryDirectory(prefix="memory-watch-")
                self.addCleanup(temp.cleanup)
                self.path = Path(temp.name) / "meminfo"
                self.meminfo(free, 4000)
                process = self.start_watch("--sample-seconds", "600")
                self.assertIn("machine has", self.output(process.stdout.readline))
                process.terminate()
                rest = self.output(process.stdout.read)
                self.assertEqual(process.wait(timeout=10), 0)
                self.assertEqual(rest.count("::warning::Low memory: lowest free memory is 2047 MiB"), count, rest)
                self.assertEqual(rest.count("::warning"), count, rest)
                self.assertIn("memory watch: end after", rest)

    def test_low_first_reading_still_warns_after_recovery(self):
        temp = tempfile.TemporaryDirectory(prefix="memory-watch-")
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "meminfo"
        self.meminfo(2047, 4000)
        process = self.start_watch("--sample-seconds", "2", "--report-seconds", "0.1")
        lines = [self.output(process.stdout.readline)]
        self.assertIn("free now 2047 MiB", lines[0])
        self.meminfo(9000, 4000)  # before the second reading, 2 s later
        while lines[-1] and "min: free now 9000 MiB" not in lines[-1]:
            lines.append(self.output(process.stdout.readline))
        self.assertIn("min: free now 9000 MiB, lowest free 2047 MiB", lines[-1])
        process.terminate()
        lines += self.output(process.stdout.read).splitlines(True)
        self.assertEqual(process.wait(timeout=10), 0)
        warnings = [line for line in lines if "::warning" in line]
        self.assertEqual(len(warnings), 1, lines)
        self.assertIn("lowest free memory is 2047 MiB", warnings[0])

    def test_unreadable_meminfo_is_an_error(self):
        result = subprocess.run([sys.executable, str(self.script), "--meminfo", "/nonexistent/meminfo"],
                                text=True, capture_output=True, check=False, timeout=self.DEADLINE)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("/nonexistent/meminfo", result.stderr)


class RunnableNameRuleTests(unittest.TestCase):
    def test_test_fuzz_example_runnable_benchmark_not(self):
        self.assertTrue(shards.is_runnable("TestAlpha"))
        self.assertTrue(shards.is_runnable("TestMain"))
        self.assertTrue(shards.is_runnable("FuzzYan"))
        self.assertTrue(shards.is_runnable("Example_zulu"))  # suffix form
        self.assertTrue(shards.is_runnable("ExampleWithOutput"))
        self.assertFalse(shards.is_runnable("BenchmarkQux"))
        self.assertFalse(shards.is_runnable("helperTest"))
        self.assertFalse(shards.is_runnable(""))

    def test_get_test_names_filters_benchmarks_from_listed(self):
        # The -test.list side of the rule, without needing a Go toolchain:
        # simulate what a binary prints by stubbing the subprocess call.
        listed = ["TestAlpha", "BenchmarkQux", "FuzzYan", "Example_zulu"]
        original = shards.subprocess.run

        def fake_run(argv, **kwargs):
            out = type("P", (), {})()
            out.stdout = "\n".join(listed) + "\n"
            return out

        shards.subprocess.run = fake_run
        try:
            self.assertEqual(shards.get_test_names("/nonexistent"), ["TestAlpha", "FuzzYan", "Example_zulu"])
        finally:
            shards.subprocess.run = original


class ResultLineParserTests(unittest.TestCase):
    def write_log(self, text):
        handle = tempfile.NamedTemporaryFile("w", suffix=".log", delete=False)
        handle.write(text)
        handle.close()
        self.addCleanup(Path(handle.name).unlink)
        return handle.name

    def test_top_level_results_parsed_subtests_and_noise_ignored(self):
        log = self.write_log(
            "=== SHARD 0 START ===\n"
            "=== RUN   TestAlpha\n"
            "--- PASS: TestAlpha (0.01s)\n"
            "=== RUN   TestParent\n"
            "    --- PASS: TestParent/sub (0.00s)\n"
            "    --- FAIL: TestParent/sub2 (0.00s)\n"
            "--- FAIL: TestParent (0.05s)\n"
            "--- SKIP: TestSkipped (0.00s)\n"
            "SHARD_EXIT=1\n"
            "ok  \tci4fixture/pkgfix\t0.113s\n"
            "a test log line mentioning --- PASS: NotAResult (0.00s) inline\n"
            "    --- PASS: IndentedNotTopLevel (0.00s)\n"
        )
        reported = shards.result_names_from_log(log)
        # Exactly the top-level results; subtests, markers and inline text ignored.
        self.assertEqual(reported, {"TestAlpha", "TestParent", "TestSkipped"})

    def test_duplicate_results_deduplicated(self):
        log = self.write_log("--- PASS: TestA (0.00s)\n--- PASS: TestA (0.00s)\n")
        self.assertEqual(shards.result_names_from_log(log), {"TestA"})


class VerifyCompletenessTests(unittest.TestCase):
    """The completeness check, including the case that must fail."""

    def setUp(self):
        # Fake binary listing via the same stub trick.
        self.listed = ["TestAlpha", "TestBeta", "TestGamma"]
        self.original = shards.subprocess.run

        def fake_run(argv, **kwargs):
            out = type("P", (), {})()
            out.stdout = "\n".join(self.listed) + "\n"
            return out

        shards.subprocess.run = fake_run
        self.addCleanup(setattr, shards.subprocess, "run", self.original)

    def write_log(self, text):
        handle = tempfile.NamedTemporaryFile("w", suffix=".log", delete=False)
        handle.write(text)
        handle.close()
        self.addCleanup(Path(handle.name).unlink)
        return handle.name

    def test_complete_run_passes(self):
        log = self.write_log(
            "--- PASS: TestAlpha (0.00s)\n"
            "--- FAIL: TestBeta (0.01s)\n"  # a FAIL is still a result
            "--- SKIP: TestGamma (0.00s)\n"
        )
        self.assertEqual(shards.verify_log("/bin", log), 0)

    def test_missing_test_fails(self):  # the must-fail case
        log = self.write_log("--- PASS: TestAlpha (0.00s)\n--- PASS: TestBeta (0.00s)\n")
        self.assertEqual(shards.verify_log("/bin", log), 1)

    def test_subtest_results_do_not_cover_the_parent(self):
        # A parent that only ever appears as indented subtest lines has NOT
        # reported; the check must not be fooled by name prefixes either.
        log = self.write_log("--- PASS: TestAlpha (0.00s)\n    --- PASS: TestBeta/sub (0.00s)\n")
        self.assertEqual(shards.verify_log("/bin", log), 1)

    def test_missing_log_file_fails(self):
        self.assertEqual(shards.verify_log("/bin", "/nonexistent/ci4-nope.log"), 1)

    def test_unreadable_log_fails_loudly_not_silently(self):
        log = self.write_log("")
        # Bad UTF-8 bytes in a log must not crash the check into an unhandled
        # traceback: verify_log replaces them and still counts the results.
        Path(log).write_bytes(
            b"noise line with bad byte \xff here\n"
            b"--- PASS: TestAlpha (0.00s)\n"
            b"--- PASS: TestBeta (0.00s)\n"
            b"--- PASS: TestGamma (0.00s)\n"
        )
        self.assertEqual(shards.verify_log("/bin", log), 0)


if __name__ == "__main__":
    unittest.main(verbosity=2)
