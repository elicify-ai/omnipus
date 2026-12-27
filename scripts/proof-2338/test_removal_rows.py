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

    def test_changed_threshold_is_strict_and_release_is_observational(self):
        _, rows = self.modules()
        for ms, running, expected in ((0, 0, "pass"), (999, 0, "pass"), (1000, 0, "fail"),
                                      (1001, 0, "fail"), (20, 1, "fail"), (20, 2, "fail")):
            with self.subTest(ms=ms, running=running):
                self.assertEqual(rows.judge("change", ms, running), expected)
                self.assertEqual(rows.judge("release", ms, running), "observed")
        self.assertEqual(rows.tally("change", "open"), (0, 1, 0))
        self.assertEqual(rows.tally("release", "open"), (0, 0, 1))
        self.assertEqual(rows.tally("release", "observed"), (0, 0, 0))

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
                                                   ("release", 2200, "observed", True),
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
                            "before": (server, helper), "after": (None, helper._replace(state="Z"))}[mode]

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
                     patch.object(rows, "request", request), patch.object(rows.time, "monotonic_ns",
                                 side_effect=(0, elapsed * 1_000_000)):
                    result = rows.run(None, "container", Path("test-data"), "/data", 0, "", variant, lines.append)
                create = ("POST", "/api/v1/mcp-servers")
                delete = ("DELETE", "/api/v1/mcp-servers/proof-removal")
                self.assertEqual(events, [("proc", "count"), create, ("proc", "before"), delete,
                                          ("proc", "after")] + [create, delete] * 4 + [("proc", "count")])
                count_line = (f"case=ended-left variant={variant} before=2 after=7" if census else
                              f"removal-evidence variant={variant} result=OPEN reason=count-after")
                self.assertEqual(lines, [f"case=remove-time variant={variant} ms={elapsed} running_after=0",
                                         count_line])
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
