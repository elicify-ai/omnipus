"""Order 3 proof contracts. No Docker or Omnipus process is started."""

from contextlib import redirect_stdout
import importlib.util
import io
import json
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("proof2338_driver", ROOT / "scripts/proof-2338/run.py")
DRIVER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(DRIVER)


def named_row(rows, name):
    found = [step for step in rows if step["name"] == name]
    if len(found) != 1:
        raise AssertionError(f"BLOCKED: {name} row not defined exactly once — required by Order 3")
    return found[0]


def image_rows(kind):
    return DRIVER.steps_for_image(DRIVER.ENFORCE_STEPS, DRIVER.image_layout(kind))


def recorded_bash_verdict(step, mode, text, git_inventory):
    """Supply the subprocess's transcript; leave matching and tallying real."""
    with redirect_stdout(io.StringIO()):
        root = Path(tempfile.mkdtemp(prefix="order3-git-", dir=os.environ.get("PROOF2338_SELFTEST_HOME")))
        transcript = root / "sessions" / "fixture" / "transcript.jsonl"
        transcript.parent.mkdir(parents=True)
        args = {"command": step["command"]}
        if step.get("bash_cwd"):
            args["cwd"] = step["bash_cwd"]
        messages = [
            {"role": "assistant", "tool_calls": [{"id": "git-fixture", "type": "function",
                "function": {"name": "bash", "arguments": json.dumps(args)}}]},
            {"role": "tool", "tool_call_id": "git-fixture", "content": text},
        ]

        def start_fixture(_container, _prompt, local_exec=None):
            transcript.write_text("\n".join(json.dumps({"model_message": msg}) for msg in messages) + "\n")
            return 0

        with patch.object(DRIVER, "exec_oneshot", side_effect=start_fixture):
            result = DRIVER.run_rows(mode, True, [step], None, root / "sessions", root, root,
                                     {"git": git_inventory}, image_kind="release")
    return result[:3]


class Order3Rows(unittest.TestCase):
    def test_published_git_requires_checked_command_and_counts_missing_as_failure(self):
        release = image_rows("release")
        heavy = image_rows("heavy")
        heavy_names = {step["name"] for step in heavy}
        published_git = [step for step in release if step["name"] not in heavy_names
                         and shlex.split(step.get("command") or "")[:1] == ["git"]]
        self.assertEqual(len(published_git), 1,
                         "BLOCKED: published Git row missing or duplicated — required by Order 3.1")
        step = published_git[0]
        working = subprocess.run(["git", "--version"], capture_output=True, text=True, check=True).stdout
        missing = subprocess.run(["/bin/bash", "-c", "PATH=/dev/null git --version"],
                                 capture_output=True, text=True)
        self.assertEqual(missing.returncode, 127, "missing-case fixture must really lack Git")
        for mode in ("off", "enforce"):
            for case, text, inventory, tally in (
                ("working", working, "yes", (1, 0, 0)),
                ("wrong-result", "not a Git result\n", "yes", (0, 1, 0)),
                ("missing", missing.stderr, "no", (0, 1, 0)),
            ):
                with self.subTest(mode=mode, case=case):
                    self.assertEqual(recorded_bash_verdict(step, mode, text, inventory), tally,
                                     "tally is (passed, failed, not judged)")

    def test_own_workdir_git_commits_one_project_with_independent_evidence(self):
        for kind in ("release", "heavy"):
            rows = image_rows(kind)
            step = named_row(rows, "git-own-workdir")
            named_row(rows, "git-own-mounted")
            for mode in ("off", "enforce"):
                for host_ok in (True, False):
                    with self.subTest(image=kind, mode=mode, host_ok=host_ok):
                        ok = DRIVER.judge_for_mode(step, mode, "[main abc1234] proof2338\n",
                                                   host_ok, None, None)[0]
                        self.assertEqual(ok, host_ok, "Bash output alone must not certify the commit")
            with self.subTest(image=kind, command="one-project-commit"):
                lexer = shlex.shlex(step["command"], posix=True, punctuation_chars=True)
                lexer.whitespace_split = True
                tokens = list(lexer)
                self.assertEqual(tokens[:2], ["git", "-C"], "Git must explicitly target a project")
                self.assertEqual(tokens[3:4], ["commit"], "the action must be a plain project commit")
                self.assertEqual(set(tokens) & {";", "&&", "||", "|", "(", ")", ">", "<"}, set(),
                                 "a command chain is not a supported work-folder Git command")
                self.assertEqual(step.get("bash_cwd") or "", "", "start in the workspace work folder")

    def test_direct_temp_row_requires_app_refusal_and_confirmed_absence_in_both_modes(self):
        step = named_row(DRIVER.tmp_step_list(), "tmp-direct")
        app_refusal = "Command blocked by safety guard (path outside working dir): fixture"
        pair = {}
        for mode in ("off", "enforce"):
            for case, text, absent, want in (
                ("app-refusal", app_refusal, True, True),
                ("file-present", app_refusal, False, False),
                ("file-unknown", app_refusal, None, False),
                ("os-denial", "Permission denied\n", True, False),
            ):
                with self.subTest(mode=mode, case=case):
                    ok, expected, seen, _ = DRIVER.judge_for_mode(step, mode, text, None, absent, None)
                    self.assertEqual(ok, want)
                    if case == "app-refusal":
                        self.assertEqual(seen, "path-guard-refused")
                        self.assertNotIn("kernel", expected)
            ok, expected, seen, _ = DRIVER.judge_for_mode(step, mode, app_refusal, None, True, None)
            pair[mode] = {"tmp-direct": {"ok": ok, "expected": expected, "seen": seen}}
        trace = io.StringIO()
        with redirect_stdout(trace):
            tally = DRIVER.reconcile("release", pair["off"], pair["enforce"])
        self.assertEqual(tally[:4], (1, 0, 0, 0), "matched app refusals form one passing row")
        self.assertNotIn("class=differs-as-expected", trace.getvalue(), "not kernel denial evidence")


if __name__ == "__main__":
    unittest.main()
