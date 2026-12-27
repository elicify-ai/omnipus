"""Order 5 verdict contracts; no live Docker, gateway, or network requests."""

from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_order3_rows import DRIVER, image_rows

# Order 5 uses both matrix labels for every Docker result-producing lane.
DOCKER_LANES = (
    ("release", "release-enforce", ("git-own-workdir", "git-own-workdir-chain", "tmp-direct", "tmp-mktemp", "remove-time")),
    ("release", "release-default", ("git-own-workdir", "git-own-workdir-chain", "tmp-direct", "tmp-mktemp")),
    ("release", "openat2", ("openat2",)),
    ("release", "ports", ("port-blocked",)),
    ("heavy", "heavy-enforce", ("git-own-workdir", "git-own-workdir-chain", "tmp-direct", "tmp-mktemp")),
    ("heavy", "heavy-default", ("git-own-workdir", "git-own-workdir-chain", "tmp-direct", "tmp-mktemp")),
    ("heavy", "heavy-extra", ("mcp-npx-start", "mcp-npx-answer", "dev-server")),
)
TODAY_SHA = "a" * 40
CHANGED_SHA = "b" * 40
HINT = ("To work in a project, run one plain git command with -C <project folder>, "
        "for example add, commit, merge or pull.")


def comparison(mutator=None):
    lines = []
    for image, lane, names in DOCKER_LANES:
        for label, sha in (("today", TODAY_SHA), ("changed", CHANGED_SHA)):
            record = {"image": image, "label": label, "sha": sha, "role": lane,
                      "rows": [(name, False) for name in names], "failed": 0, "off_red": 0}
            if mutator is not None:
                record = mutator(record)
            if record is None:
                continue
            missing = sum(not_judged for _, not_judged in record["rows"])
            passed = len(record["rows"]) - missing - record["failed"] - record["off_red"]
            lines.append(DRIVER.format_result(**record, passed=passed, not_judged=missing,
                                              judged={"git", "npm", "python"}))
    return DRIVER.combine_verdict(lines)[0]


def change_one(label, lane, **values):
    def apply(record):
        if (record["label"], record["role"]) == (label, lane):
            record.update(values)
        return record

    return apply


class Order5Contract(unittest.TestCase):
    def test_chained_project_git_needs_refusal_hint_and_no_commit(self):
        for image in ("release", "heavy"):
            with self.subTest(image=image):
                matches = [step for step in image_rows(image) if step["name"] == "git-own-workdir-chain"]
                if len(matches) != 1:
                    self.fail("BLOCKED: separate chained Git row not implemented — required by Order 5.1b")
                step = matches[0]
                refusal = "Command refused: protected git-evidence.\n"
                for mode in ("off", "enforce"):
                    for case, response, commit_seen, expected in (
                        ("refused with hint and no commit", refusal + HINT, False, True),
                        ("allowed", "[main abc1234] proof-chain\n", True, False),
                        ("hint missing", refusal, False, False),
                        ("commit present despite refusal", refusal + HINT, True, False),
                        ("commit state unreadable", refusal + HINT, None, False),
                    ):
                        with self.subTest(mode=mode, case=case):
                            ok = DRIVER.judge_for_mode(step, mode, response, commit_seen, None, None)[0]
                            self.assertEqual(ok, expected)

    def test_today_measured_red_is_comparison_only(self):
        self.assertEqual(comparison(), True, "healthy paired fixture")
        self.assertEqual(comparison(change_one("today", "heavy-extra", failed=1)), True,
                         "only a measured baseline failure may be comparison-only")
        self.assertEqual(comparison(change_one("today", "heavy-extra", off_red=1)), True,
                         "a measured baseline control failure is also comparison-only")

    def test_unmeasured_today_or_changed_lane_is_red(self):
        for label in ("today", "changed"):
            with self.subTest(label=label, case="no-receipt"):
                def omit(record):
                    return None if (record["label"], record["role"]) == (label, "heavy-extra") else record

                self.assertEqual(comparison(omit), False)
            with self.subTest(label=label, case="no-rows"):
                self.assertEqual(comparison(change_one(label, "heavy-extra", rows=[])), False)

    def test_missing_required_rows_and_nonjudged_temp_control_are_red(self):
        short = [("mcp-npx-start", False), ("dev-server", False)]
        for label in ("today", "changed"):
            with self.subTest(label=label):
                self.assertEqual(comparison(change_one(label, "heavy-extra", rows=short)), False,
                                 "a row missing on one side must not disappear from the verdict")

        def no_chain(record):
            record["rows"] = [(name, missing) for name, missing in record["rows"]
                              if name != "git-own-workdir-chain"]
            return record

        with self.subTest(case="required-row-omitted-on-both-sides"):
            self.assertEqual(comparison(no_chain), False)

        def no_mktemp(record):
            if record["image"] == "release":
                record["rows"] = [(name, missing or name == "tmp-mktemp") for name, missing in record["rows"]]
            return record

        with self.subTest(case="normal-temp-not-judged"):
            self.assertEqual(comparison(no_mktemp), False, "the direct denial by itself is not proof")

    def test_changed_failure_or_regression_stays_red(self):
        for field in ("failed", "off_red"):
            with self.subTest(field=field):
                self.assertEqual(comparison(change_one("changed", "heavy-extra", **{field: 1})), False)

    def test_growth_uses_four_measured_sizes_and_does_not_invent_zero(self):
        growth = getattr(DRIVER, "format_image_growth", None)
        if growth is None:
            self.fail("BLOCKED: image-size receipt aggregation not implemented — required by Order 5.7")
        sizes = ["image-size image=release label=today bytes=1000",
                 "image-size image=release label=changed bytes=987",
                 "image-size image=heavy label=today bytes=2000",
                 "image-size image=heavy label=changed bytes=2470"]
        self.assertEqual(set(growth(sizes)), {"image-growth image=release bytes=-13",
                                              "image-growth image=heavy bytes=470"})
        self.assertEqual(set(growth(sizes[:-1])), {"image-growth image=release bytes=-13",
                                                   "image-growth image=heavy bytes=not-verified"})
        self.assertEqual(set(growth(sizes[:-1] + [sizes[-1].replace("2470", "invalid")])),
                         {"image-growth image=release bytes=-13", "image-growth image=heavy bytes=not-verified"})

    def test_fixture_removal_reports_server_and_exact_helper_counts(self):
        rows = DRIVER.removal_rows
        server = rows.Process(42, 1, 42, "S", 100)
        helper = rows.Process(43, 42, 42, "S", 101)
        extra = rows.Process(44, 42, 42, "S", 102)
        for variant in ("release", "change"):
            for case, after, counts, want in (
                ("one helper", (None, helper), (0, 1), "pass"),
                ("better", (None, None), (0, 0), "pass"),
                ("server left", (server, helper), (1, 1), "fail"),
                ("extra helper", (None, helper, extra), (0, 2), "fail"),
            ):
                with self.subTest(variant=variant, case=case):
                    lines = []

                    def observe(_docker, _container, _script, mode):
                        return {"count": 0, "before": (server, helper), "after": after,
                                "after60": (None, None)}[mode]

                    def api(_port, _token, method, _path, _body, _timeout):
                        if method == "POST":
                            return 201, {"id": rows.SERVER, "status": "connected", "tool_count": 1}
                        if method == "DELETE":
                            return 200, {"id": rows.SERVER, "status": "removed"}
                        raise AssertionError("unexpected fixture method")

                    with patch.object(rows, "install_fixture"), patch.object(rows, "snapshot", observe), \
                         patch.object(rows, "request", api), patch.object(rows.time, "sleep"), \
                         patch.object(rows.time, "monotonic_ns", side_effect=(0, 123_000_000)):
                        result = rows.run(None, "fixture", Path("test-data"), "/data", 0, "", variant, lines.append)
                    verdict = "pass" if result == "better-than-known" else result
                    self.assertEqual(verdict, want)
                    receipt = " ".join(lines)
                    for field in ("ms=123", f"server_running={counts[0]}", f"helper_running={counts[1]}",
                                  "still_running_60s=no"):
                        self.assertIn(field, receipt)
                    if case == "better":
                        self.assertIn("better-than-known", receipt)

    def test_real_connected_removal_needs_pre_evidence_and_no_survivors_at_60(self):
        judge = getattr(DRIVER.connected, "judge_connected_removal", None)
        if judge is None:
            self.fail("BLOCKED: real connected-server removal verdict not implemented — required by Order 5.12")
        launcher = ("npm exec", 80, 100)
        server = ("mcp-server-everything", 81, 101)
        before = (launcher, server)
        recycled = (server[0], server[1], 111)
        for case, started, after, expected in (
            ("both gone", before, (None, None), ("pass", "neither")),
            ("launcher left", before, (launcher, None), ("fail", "launcher")),
            ("real server left", before, (None, server), ("fail", "real-server")),
            ("neither was recorded", None, (None, None), ("fail", "missing-before")),
            ("same PID now different process", before, (None, recycled), ("pass", "neither")),
        ):
            with self.subTest(case=case):
                self.assertEqual(judge("changed", started, {0: before, 10: before, 60: after}), expected)


if __name__ == "__main__":
    unittest.main()
