"""Dry checks for the published-image removal measurement."""

from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))


class RemovalChecks(unittest.TestCase):
    def modules(self):
        from importlib.util import find_spec
        for name in ("removal_fixture", "removal_rows"):
            if find_spec(name) is None:
                self.fail(f"BLOCKED: {name} not implemented — required by removal proof items 1–11")
        import removal_fixture
        import removal_rows
        return removal_fixture, removal_rows

    def test_stat_parses_full_name_and_exact_fields(self):
        fixture, _ = self.modules()
        text = "42 (name ) with spaces) Z 1 4 " + "0 " * 16 + "925 0"
        self.assertEqual(fixture.parse_stat(text), fixture.Process(42, 1, 4, "Z", 925))
        for malformed in ("", "42 (name) Z 1 4", text.replace(") Z", ") ?"),
                          text.replace("925", "oops")):
            with self.subTest(malformed=malformed), self.assertRaisesRegex(ValueError, "invalid process stat"):
                fixture.parse_stat(malformed)

    def test_counts_only_adopted_zombies_and_original_live_processes(self):
        fixture, rows = self.modules()
        server = fixture.Process(42, 1, 42, "S", 100)
        helper = fixture.Process(43, 42, 42, "S", 101)
        zombie = fixture.Process(43, 1, 42, "Z", 101)
        other_child = fixture.Process(45, 99, 99, "Z", 110)
        dead = fixture.Process(42, 1, 42, "X", 100)
        replacement = fixture.Process(42, 1, 42, "S", 999)
        self.assertEqual(fixture.zombie_count([server, helper, zombie, other_child, dead]), 1)
        self.assertEqual(rows.same_group_pair((server, helper)), True)
        for pair in ((None, helper), (server, zombie),
                     (server, helper._replace(group=13)), (server, helper._replace(parent=13))):
            self.assertEqual(rows.same_group_pair(pair), False, pair)
        for after, expected in (((server, helper), 2), ((None, helper), 1),
                                ((dead, zombie), 0), ((replacement, None), 0)):
            self.assertEqual(rows.running_after((server, helper), after), expected, after)

    def test_server_must_end_and_exactly_one_helper_is_known(self):
        _, rows = self.modules()
        for ms, server, helper, change, release in (
                (0, 0, 1, "pass", "pass"), (999, 0, 1, "pass", "pass"), (1000, 0, 1, "fail", "pass"),
                (1001, 0, 0, "fail", "better-than-known"), (20, 0, 0, "better-than-known", "better-than-known"),
                (20, 1, 1, "fail", "fail"), (20, 1, 0, "fail", "fail"), (20, 0, 2, "fail", "fail")):
            with self.subTest(ms=ms, server=server, helper=helper):
                self.assertEqual(rows.judge("change", ms, server, helper), change)
                self.assertEqual(rows.judge("release", ms, server, helper), release)
        for variant in ("change", "release"):
            for verdict, counted in (("pass", (1, 0, 0)), ("better-than-known", (1, 0, 0)), ("fail", (0, 1, 0))):
                self.assertEqual(rows.tally(variant, verdict), counted)
        self.assertEqual(rows.tally("change", "open"), (0, 1, 0))
        self.assertEqual(rows.tally("release", "open"), (0, 0, 1))

    def test_a_real_second_helper_is_seen_and_is_red(self):
        """Real fixture processes; the server ends, its helper and one more stay."""
        import json
        import os
        import shutil
        import subprocess
        import tempfile
        _, rows = self.modules()
        folder = Path(tempfile.mkdtemp(prefix="removal-", dir=os.environ.get("PROOF2338_SELFTEST_HOME")))
        script = str(folder / rows.FIXTURE)
        shutil.copyfile(Path(rows.__file__).with_name(rows.FIXTURE), script)

        def docker(args, timeout):
            return subprocess.run([sys.executable, *args[3:]], capture_output=True, text=True, timeout=timeout)

        def look(mode):
            return rows.snapshot(docker, "box", script, mode)
        server = subprocess.Popen([sys.executable, "-IB", script, "record"], stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, text=True, start_new_session=True)
        extra = None
        try:
            server.stdin.write(json.dumps({"jsonrpc": "2.0", "id": 1, "method": "ping"}) + "\n")
            server.stdin.flush()
            server.stdout.readline()
            before = look("before")
            self.assertEqual(rows.same_group_pair(before), True)
            self.assertEqual(rows.left_after(before, look("after")), (1, 1))
            server.kill()
            server.wait(10)
            self.assertEqual(rows.left_after(before, look("after")), (0, 1))
            extra = subprocess.Popen([sys.executable, "-IB", script, "helper"])
            self.assertEqual(rows.left_after(before, look("after")), (0, 2))
            self.assertEqual(len(look("after60")), 2)
            self.assertEqual(rows.judge("change", 20, 0, 2), "fail")
        finally:
            if extra is not None:
                extra.kill()
                extra.wait(10)
            os.killpg(server.pid, 9)
            server.wait(10)
            server.stdin.close()
            server.stdout.close()

    def test_only_full_release_image_passes_select_either_variant(self):
        _, rows = self.modules()
        for image in ("release", "heavy"):
            for mode in ("all", "enforce", "default", "off", "openat2", "extra", "ports"):
                for label in ("today", "changed", "unknown"):
                    expected = ({"today": "release", "changed": "change"}.get(label)
                                if image == "release" and mode in ("all", "enforce") else None)
                    self.assertEqual(rows.select_variant(image, mode, label), expected, (image, mode, label))

    def test_five_disposable_removals_measure_first_and_report_count_growth(self):
        fixture, rows = self.modules()
        for variant, elapsed, expected, census in (("change", 999, "pass", True),
                                                   ("change", 1000, "fail", True),
                                                   ("release", 2200, "pass", True),
                                                   ("change", 30, "pass", False)):
            with self.subTest(variant=variant, elapsed=elapsed, census=census):
                server = fixture.Process(42, 1, 42, "S", 100)
                helper = fixture.Process(43, 42, 42, "S", 101)
                events, lines = [], []

                def snapshot(docker, container, script, mode):
                    events.append(("proc", mode))
                    if mode == "count" and len(events) > 1 and not census:
                        raise ValueError("unreadable census")
                    return {"count": 2 if len(events) == 1 else 7,
                            "before": (server, helper), "after": (None, helper),
                            "after60": (None, helper._replace(state="Z"))}[mode]

                def request(port, token, method, path, body, timeout):
                    events.append((method, path))
                    self.assertGreater(timeout, 0)
                    if method == "POST":
                        self.assertEqual(body["transport"], "stdio")
                        self.assertEqual(body["name"], "proof-removal")
                        first = events == [("proc", "count"), ("POST", "/api/v1/mcp-servers")]
                        self.assertEqual(body["args"], ["-IB", "/data/removal_fixture.py",
                                                        "record" if first else "serve"])
                        return 201, {"id": "proof-removal", "status": "connected", "tool_count": 1}
                    self.assertEqual(body, None)
                    return 200, {"id": "proof-removal", "status": "removed"}

                with patch.object(rows, "install_fixture"), patch.object(rows, "snapshot", snapshot), \
                     patch.object(rows, "request", request), patch.object(rows.time, "sleep") as sleep, \
                     patch.object(rows.time, "monotonic_ns", side_effect=(0, elapsed * 1_000_000)):
                    result = rows.run(None, "container", Path("test-data"), "/data", 0, "", variant, lines.append)
                create = ("POST", "/api/v1/mcp-servers")
                delete = ("DELETE", "/api/v1/mcp-servers/proof-removal")
                self.assertEqual(events, [("proc", "count"), create, ("proc", "before"), delete,
                                          ("proc", "after")] + [create, delete] * 4 + [("proc", "count"), ("proc", "after60")])
                self.assertEqual(sleep.call_count, 1)
                self.assertGreater(sleep.call_args.args[0], 59)
                count_line = (f"case=ended-left variant={variant} before=2 after=7" if census else
                              f"removal-evidence variant={variant} result=OPEN reason=count-after")
                self.assertEqual(lines, [f"case=remove-time variant={variant} ms={elapsed} server_running=0 "
                                         f"helper_running=1 verdict={expected}", count_line,
                                         f"case=remove-time-60s variant={variant} still_running_60s=no"])
                self.assertEqual(result, expected)

    def test_disconnected_post_never_deletes_or_reports_zero(self):
        _, rows = self.modules()
        lines = []
        with patch.object(rows, "install_fixture"), patch.object(rows, "snapshot", return_value=0), \
             patch.object(rows, "request", return_value=(201, {"status": "error"})) as request:
            result = rows.run(None, "container", Path("test-data"), "/data", 0, "", "change", lines.append)
        self.assertEqual(result, "open")
        self.assertEqual([call.args[2:4] for call in request.call_args_list], [("POST", rows.ROUTE)])
        self.assertEqual(lines, ["removal-evidence variant=change result=OPEN reason=not-connected"])

    def test_incomplete_removals_never_publish_or_count_as_measured(self):
        fixture, rows = self.modules()
        for stopped_at in (2, 5):
            for variant, expected_tally in (("change", (0, 1, 0)), ("release", (0, 0, 1))):
                with self.subTest(removal=stopped_at, variant=variant):
                    server = fixture.Process(42, 1, 42, "S", 100)
                    helper = fixture.Process(43, 42, 42, "S", 101)
                    attempts, lines = [], []

                    def request(port, token, method, path, body, timeout):
                        attempts.append((method, path))
                        if method == "POST":
                            return 201, {"id": "proof-removal", "status": "connected", "tool_count": 1}
                        if len(attempts) == 2 * stopped_at:
                            if stopped_at == 2:
                                return 500, None
                            raise TimeoutError("no removal response")
                        return 200, {"id": "proof-removal", "status": "removed"}

                    with patch.object(rows, "install_fixture"), \
                         patch.object(rows, "snapshot", side_effect=(2, (server, helper), (None, None))) as probe, \
                         patch.object(rows, "request", request), \
                         patch.object(rows.time, "monotonic_ns", side_effect=(0, 10_000_000)):
                        verdict = rows.run(None, "container", Path("test-data"), "/data", 0, "",
                                           variant, lines.append)
                    self.assertEqual(rows.tally(variant, verdict), expected_tally,
                                     "an earlier successful removal must not certify an incomplete row")
                    self.assertEqual(verdict, "open")
                    self.assertEqual(attempts, [("POST", "/api/v1/mcp-servers"),
                                                ("DELETE", "/api/v1/mcp-servers/proof-removal")] * stopped_at)
                    self.assertEqual([call.args[-1] for call in probe.call_args_list], ["count", "before", "after"])
                    self.assertEqual(lines, [f"removal-evidence variant={variant} result=OPEN reason=remove-unconfirmed"])


if __name__ == "__main__":
    unittest.main()
