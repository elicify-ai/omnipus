#!/usr/bin/env python3
"""Case V tests; only the Docker subprocess boundary is replaced."""

import json
from pathlib import Path
from subprocess import CompletedProcess, run
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import volume_rows as volume

DATA = "/home/omnipus/.omnipus"
FIX = b"RUN install -d -o omnipus -g omnipus -m 0700 /home/omnipus/.omnipus\n"
HEALTHY = {"sandbox": {"mode": "enforce", "applied": True, "landlock_enforced": True,
                       "backend": "landlock-v6"}}
REFUSAL = f"Error: creating log directory: mkdir {DATA}/logs: permission denied\n"
ID1, ID2 = "a" * 64, "b" * 64
FIXED, BEFORE = "sha256:" + "1" * 64, "sha256:" + "2" * 64


def result(text="", rc=0, stderr=""):
    return CompletedProcess([], rc, text, stderr)


class Engine:
    """Replay Docker responses and preserve an exact call history."""

    def __init__(self, *answers):
        self.answers = list(answers)
        self.calls = []

    def __call__(self, args, timeout):
        self.calls.append(args)
        if not self.answers:
            raise AssertionError(f"unexpected Docker command: {args}")
        return self.answers.pop(0)


def state(status="running", code=0, oom=False, error=""):
    return result(json.dumps({"Status": status, "ExitCode": code, "OOMKilled": oom, "Error": error}))


def http(payload=HEALTHY, code=200):
    return result(f"{json.dumps(payload)}\n{code:03}")


class Rows(unittest.TestCase):
    def setUp(self):
        self.lane = volume.VolumeProof("proof-2338-v-fixture")

    def drive(self, engine, function, *args):
        with patch.object(volume.driver, "docker", engine):
            value = function(*args)
        self.assertEqual(engine.answers, [], "expected Docker observations were not consumed")
        return value

    def test_isolated_workflow_invocation_reaches_pin_preflight(self):
        root = Path(__file__).resolve().parents[2]
        # A regular file is not a git checkout, so this cannot start Docker.
        observed = run([sys.executable, "-BI", "scripts/proof-2338/volume_rows.py",
                        "--repo", str(Path(__file__).resolve()), "--scratch", "unused-case-V"],
                       cwd=root, capture_output=True, text=True, timeout=15)
        self.assertEqual(observed.returncode, 3, observed.stderr)
        self.assertEqual(observed.stderr, "")
        self.assertEqual(observed.stdout.splitlines(), [
            "CASE V named-volume not-judged", "CASE V no-volume not-judged",
            "CASE V volume-before not-judged", "CASE V not-judged"])

    def test_named_volume_is_healthy_on_all_boots_and_keeps_same_file(self):
        marker = self.lane.label
        meta = "1000 700\n"
        base = (result(self.lane.label + "-fixed\n"), result(ID1 + "\n"), state(), http(), result(meta))
        for name, read in (("unchanged", marker), ("changed", "different"), ("absent", None)):
            with self.subTest(name=name):
                engine = Engine(*base, result(), result(marker), result(), state(), http(), result(marker),
                                result(), result(ID2), state(), http(), result(meta),
                                result(read) if read is not None else result(rc=1))
                self.assertEqual(self.drive(engine, self.lane.named_volume, FIXED),
                                 "PASS" if name == "unchanged" else "FAIL")
                starts = [cmd for cmd in engine.calls if cmd[0] == "run"]
                self.assertEqual(len(starts), 2)
                mount = f"type=volume,source={marker}-fixed,target={DATA}"
                self.assertEqual([cmd[cmd.index("--mount") + 1] for cmd in starts], [mount, mount])
                self.assertEqual([cmd for cmd in engine.calls if cmd[0] in {"restart", "rm"}],
                                 [["restart", "-t", "10", ID1], ["rm", "-f", ID1]])
                self.assertNotIn("--user", next(cmd for cmd in engine.calls if "write" in cmd))

    def test_named_volume_rejects_wrong_owner_or_mode(self):
        for meta in ("0 700\n", "1000 755\n", "1000 0700 extra\n"):
            with self.subTest(meta=meta):
                engine = Engine(result(self.lane.label + "-fixed"), result(ID1), state(), http(), result(meta))
                self.assertEqual(self.drive(engine, self.lane.named_volume, FIXED), "FAIL")

    def test_no_volume_uses_image_defaults_and_needs_active_enforce(self):
        for patch_fields, expected in (({}, "PASS"), ({"mode": "permissive"}, "FAIL"),
                                       ({"backend": "fallback"}, "FAIL"), ({"applied": False}, "FAIL"),
                                       ({"landlock_enforced": False}, "FAIL")):
            with self.subTest(patch_fields=patch_fields):
                # Monotonic fixes the poll at one probe, then expires it.
                clock = [0, 0, 61] if patch_fields else [0, 0]
                fixture = {"sandbox": {**HEALTHY["sandbox"], **patch_fields}}
                engine = Engine(result(ID1), state(), http(fixture))
                with patch.object(volume.time, "monotonic", side_effect=clock), patch.object(volume.time, "sleep"):
                    self.assertEqual(self.drive(engine, self.lane.no_volume, FIXED), expected)
                self.assertEqual(engine.calls[0], ["run", "-d", "--name", self.lane.label + "-anonymous", FIXED])
        engine = Engine(result(ID1), state("exited", 1))
        self.assertEqual(self.drive(engine, self.lane.no_volume, FIXED), "FAIL")

    def test_volume_before_needs_two_specific_exits(self):
        good_exit = [state("exited", 1), result(stderr=REFUSAL)]
        prefix = [result(self.lane.label + "-before"), result(ID1), *good_exit, result(ID2)]
        for answers, expected in ((good_exit, "PASS"), ([state(), http({})], "FAIL"),
                                  ([state("exited", 1), result(stderr="other: permission denied")], "FAIL"),
                                  ([state("exited", 0)], "FAIL"), ([state("exited", 1, oom=True)], "FAIL"),
                                  ([state("exited", 1, error="engine error")], "FAIL"),
                                  ([state("exited", 1), result(rc=1, stderr=REFUSAL)], "FAIL")):
            with self.subTest(answers=answers):
                engine = Engine(*prefix, *answers)
                self.assertEqual(self.drive(engine, self.lane.volume_before, BEFORE), expected)
                starts = [cmd for cmd in engine.calls if cmd[0] == "run"]
                self.assertIn(f"type=volume,source={self.lane.label}-before,target={DATA}", starts[0])
                self.assertEqual(starts[1], ["run", "-d", "--name", self.lane.label + "-before-anonymous", BEFORE])
        engine = Engine(result(self.lane.label + "-before"), result(rc=125), result(ID2), *good_exit)
        self.assertEqual(self.drive(engine, self.lane.volume_before, BEFORE), "FAIL")

    def test_before_dockerfile_removes_only_the_exact_unique_line(self):
        context = b"FROM example\n" + FIX + b"USER omnipus\nVOLUME /home/omnipus/.omnipus\n"
        self.assertEqual(volume.without_volume_fix(context), context.replace(FIX, b""))
        for wrong in (context.replace(FIX, b""), context + FIX, context.replace(FIX, b"# " + FIX),
                      context.replace(b"0700", b"0755")):
            with self.subTest(wrong=wrong):
                self.assertIsNone(volume.without_volume_fix(wrong))

    def test_only_all_three_passing_rows_pass_the_lane(self):
        good = {"named-volume": "PASS", "no-volume": "PASS", "volume-before": "PASS"}
        self.assertEqual(volume.overall(good), "PASS")
        for name in good:
            with self.subTest(name=name):
                self.assertEqual(volume.overall({**good, name: "FAIL"}), "FAIL")
                self.assertEqual(volume.overall({**good, name: "not-judged"}), "not-judged")
                self.assertEqual(volume.overall({k: v for k, v in good.items() if k != name}), "not-judged")


if __name__ == "__main__":
    unittest.main()
