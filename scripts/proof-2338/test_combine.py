"""The combined verdict over the complete row table, the handoff between the
jobs, the project rows, and what is left of a connected server. No Docker and
no gateway: the workflow's own shell and the real process probe run locally."""

from contextlib import redirect_stdout
import io
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import textwrap
from types import SimpleNamespace
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import combine
import connected
import removal_rows
import run as driver

WORKFLOW = HERE.parents[1] / ".github/workflows/proof-2338-docker.yml"
SHAS = driver.pinned_commits()
TABLE = driver.expected_rows()
JOBS = {
    "release-enforce": "proof-release-enforce", "release-default": "proof-release-default",
    "openat2": "proof-release-openat2", "heavy-enforce": "proof-heavy-enforce",
    "heavy-default": "proof-heavy-default", "heavy-extra": "proof-heavy-extra",
    "ports": "proof-release-ports",
}


def scratch():
    base = os.environ.get("PROOF2338_SELFTEST_HOME")
    if base:
        Path(base).mkdir(parents=True, exist_ok=True)
    return Path(tempfile.mkdtemp(prefix="combine-", dir=base))


def line(lane, label, states=None, drop=(), **change):
    """A complete healthy line of one job; states overrides single rows."""
    image = combine.LANES[lane]
    rows = [(name, (states or {}).get(name, gap)) for name, gap in TABLE[lane].items() if name not in drop]
    fields = {
        "passed": len(rows), "not_judged": 0, "rows": rows,
        "failed": sum(state == combine.FAILED for _name, state in rows),
        "off_red": sum(state == combine.CONTROL_RED for _name, state in rows),
        "judged": {"git", "npm", "python"} if image == "heavy" else {"git"},
    }
    if label == "changed" and lane in combine.COVERED_BY:
        fields.update(rows=[], covered_by=combine.COVERED_BY[lane])
    fields.update(change)
    return combine.format_result(image, label, SHAS[label], role=lane, **fields)


def verdict(**replace):
    """replace maps lane__label (dashes as underscores) to a line."""
    results = []
    for lane in combine.LANES:
        for label in combine.LABELS:
            key = lane.replace("-", "_") + "__" + label
            results.append((lane, label, replace.pop(key, None) if key in replace else line(lane, label)))
    if replace:
        raise AssertionError("unknown job " + str(replace))
    ok, _reason, lines = combine.review(results, TABLE, SHAS)
    return ok, lines


class CombinedVerdict(unittest.TestCase):
    def assertRed(self, result, expected):
        self.assertEqual(result[0], False)
        self.assertIn("combined-red " + expected, result[1])

    def test_a_complete_healthy_run_is_green_and_silent(self):
        self.assertEqual(verdict(), (True, []))

    def test_overwritten_half_is_red_and_named(self):
        """Run 52161020702: one side took the other's place."""
        today = line("heavy-extra", "today")
        result = verdict(heavy_extra__changed=today)
        self.assertRed(result, "reason=result-of-another-job job=heavy-extra label=changed differs=label")
        self.assertRed(verdict(heavy_extra__changed=""),
                       "reason=job-result-missing job=heavy-extra label=changed")

    def test_every_missing_job_and_side_is_red_and_named(self):
        for lane in combine.LANES:
            for label in combine.LABELS:
                with self.subTest(job=lane, label=label):
                    result = verdict(**{lane.replace("-", "_") + "__" + label: ""})
                    self.assertRed(result, f"reason=job-result-missing job={lane} label={label}")

    def test_every_required_row_is_missed_by_name_on_each_side_and_on_both(self):
        for lane in combine.LANES:
            key = lane.replace("-", "_") + "__"
            for row in TABLE[lane]:
                for labels in (("today",), ("changed",), combine.LABELS):
                    if "changed" in labels and lane in combine.COVERED_BY:
                        continue
                    with self.subTest(job=lane, row=row, labels=labels):
                        result = verdict(**{key + label: line(lane, label, drop=(row,)) for label in labels})
                        for label in labels:
                            self.assertRed(result, f"reason=row-missing job={lane} label={label} row={row}")

    def test_a_required_row_must_be_judged_and_a_gap_must_be_on_both_sides(self):
        for lane in ("release-enforce", "heavy-enforce", "heavy-extra", "openat2", "ports"):
            key = lane.replace("-", "_") + "__"
            for row, gap in TABLE[lane].items():
                with self.subTest(job=lane, row=row):
                    if gap:
                        self.assertRed(verdict(**{key + "changed": line(lane, "changed", {row: False})}),
                                       f"reason=row-judged-on-one-side-only job={lane} row={row}")
                    else:
                        both = {key + label: line(lane, label, {row: True}) for label in combine.LABELS}
                        self.assertRed(verdict(**both),
                                       f"reason=row-not-judged job={lane} label=changed row={row}")

    def test_today_reds_are_printed_and_do_not_decide(self):
        ok, lines = verdict(heavy_extra__today=line("heavy-extra", "today", {"dev-server": combine.FAILED}),
                            heavy_default__today=line("heavy-default", "today",
                                                      {"tmp-pip-venv": combine.CONTROL_RED}))
        self.assertEqual((ok, lines), (True, [
            "combined-comparison job=heavy-default label=today row=tmp-pip-venv result=red",
            "combined-comparison job=heavy-extra label=today row=dev-server result=red"]))

    def test_changed_reds_say_whether_today_was_green(self):
        for state, reason in ((combine.FAILED, "changed-row-red"), (combine.CONTROL_RED, "changed-control-red")):
            changed = line("heavy-extra", "changed", {"dev-server": state})
            with self.subTest(state=state):
                self.assertRed(verdict(heavy_extra__changed=changed),
                               f"reason={reason} job=heavy-extra row=dev-server today=green")
                both = verdict(heavy_extra__changed=changed,
                               heavy_extra__today=line("heavy-extra", "today", {"dev-server": combine.FAILED}))
                self.assertRed(both, f"reason={reason} job=heavy-extra row=dev-server today=red")

    def test_an_uncovered_default_job_unnamed_red_void_and_wrong_commit_are_red(self):
        for expected, replace in (
            ("reason=job-without-rows job=release-default label=changed",
             {"release_default__changed": line("release-default", "changed", covered_by="")}),
            ("reason=job-without-rows job=heavy-extra label=today",
             {"heavy_extra__today": line("heavy-extra", "today", rows=[])}),
            ("reason=changed-red-without-a-name job=ports counted=1 named=0",
             {"ports__changed": line("ports", "changed", failed=1)}),
            ("reason=job-void job=openat2 label=today", {"openat2__today": line("openat2", "today", void=True)}),
            ("reason=wrong-commit job=ports label=today",
             {"ports__today": line("ports", "today").replace(SHAS["today"], "c" * 40)}),
            ("reason=row-missing job=heavy-default label=changed row=echo",
             {"heavy_enforce__changed": line("heavy-enforce", "changed", drop=("echo",))}),
        ):
            with self.subTest(expected=expected):
                self.assertRed(verdict(**replace), expected)

    def test_missing_program_in_the_changed_image_is_red_even_if_missing_today(self):
        both = {"release_enforce__" + label: line("release-enforce", label, {"git-own-workdir": True})
                for label in combine.LABELS}
        self.assertRed(verdict(**both), "reason=row-not-judged job=release-enforce label=changed row=git-own-workdir")

    def test_both_wrong_refusals_and_recorded_rows_reach_the_result_line(self):
        def compare(name, off, enforce):
            with redirect_stdout(io.StringIO()):
                return driver.reconcile("heavy", {name: off}, {name: enforce})[-1]
        good = {"ok": True, "expected": "x", "seen": "path-guard-refused"}
        bad = dict(good, ok=False)
        self.assertEqual(compare("tmp-direct", good, bad), [("tmp-direct", combine.FAILED)])
        self.assertEqual(compare("tmp-direct", bad, bad), [("tmp-direct", combine.CONTROL_RED)])
        self.assertEqual(compare("tmp-pip-plain", dict(good, recorded=True), good),
                         [("tmp-pip-plain", combine.RECORDED)])
        self.assertEqual(compare("tmp-pip-plain", dict(good, recorded=True, seen="other"), dict(bad, seen="other")),
                         [("tmp-pip-plain", combine.FAILED)])


class Handoff(unittest.TestCase):
    """The names in the workflow, and its shell run as it stands."""

    @classmethod
    def setUpClass(cls):
        cls.text = WORKFLOW.read_text(encoding="utf-8")

    def job(self, name):
        return re.split(r"^  [a-z0-9-]+:\n", self.text.split(f"\n  {name}:\n", 1)[1], flags=re.MULTILINE)[0]

    def test_each_side_of_each_job_has_its_own_output_and_the_verdict_reads_all(self):
        verdict_job = self.job("verdict")
        needs = re.search(r"needs: \[(.+)\]", verdict_job).group(1).split(", ")
        for lane, name in JOBS.items():
            with self.subTest(job=lane):
                body = self.job(name)
                self.assertIn(name, needs)
                for label in combine.LABELS:
                    self.assertEqual(body.count(f"      result_line_{label}: "
                                                f"${{{{ steps.run.outputs.result_line_{label} }}}}\n"), 1)
                self.assertIn('echo "result_line_${{ matrix.label }}=${line}" >> "$GITHUB_OUTPUT"', body)
                self.assertIn(f"--image-kind {combine.LANES[lane]} --passes {lane.split('-')[-1]} ", body)
                pair = " ".join(f'"${{{{ needs.{name}.outputs.result_line_{label} }}}}"' for label in combine.LABELS)
                self.assertIn(f"--result {lane} {pair}", verdict_job)
        self.assertNotRegex(self.text, r"(?m)^      result_line: ")
        self.assertNotIn("upload-artifact@", self.text)

    def hand_over(self, name, label, printed, code):
        """Run one job's step with a stand-in for sudo; return exit and output file."""
        folder = scratch()
        (folder / "sudo").write_text("#!/bin/sh\ncat \"$PRINTED\"\nexit $CODE\n")
        (folder / "sudo").chmod(0o755)
        (folder / "printed").write_text(printed)
        (folder / "github-output").touch()
        step = self.job(name).split("      - name: Run the proof (scripted model)\n", 1)[1]
        shell = textwrap.dedent(step.split("        run: |\n", 1)[1])
        shell = shell.replace("${{ matrix.label }}", label).replace("${{ matrix.sha }}", SHAS[label])
        env = dict(os.environ, PATH=f"{folder}{os.pathsep}{os.environ['PATH']}", RUNNER_TEMP=str(folder),
                   GITHUB_OUTPUT=str(folder / "github-output"), PRINTED=str(folder / "printed"), CODE=str(code),
                   IMAGE_ID="x")
        done = subprocess.run(["bash", "-e", "-o", "pipefail", "-c", shell], env=env, capture_output=True,
                              text=True, timeout=20)
        return done.returncode, dict(entry.split("=", 1) for entry in
                                     (folder / "github-output").read_text().splitlines())

    def test_red_job_still_hands_over_its_line_and_only_a_fixed_line(self):
        for lane, name in JOBS.items():
            for label in combine.LABELS:
                with self.subTest(job=lane, label=label):
                    wanted = line(lane, label)
                    self.assertEqual(self.hand_over(name, label, "noise\n" + wanted + "\n", 1),
                                     (1, {"result_line_" + label: wanted}))
        for printed in ("", "RESULT image=heavy $(id) failed=0\n"):
            self.assertEqual(self.hand_over(JOBS["ports"], "today", printed, 3), (3, {"result_line_today": ""}))

    def test_command_line_names_reds_and_growth_and_exits_red(self):
        def call(extra, sizes):
            args = []
            for lane in combine.LANES:
                args += ["--result", lane, line(lane, "today"), extra.get(lane, line(lane, "changed"))]
            for size in sizes:
                args += ["--size", size]
            return subprocess.run([sys.executable, "-BI", str(HERE / "run.py"), "--combine", *args],
                                  capture_output=True, text=True, timeout=60)
        sizes = [f"image-size image={image} label={label} bytes={number}" for image, label, number in (
            ("release", "today", 1000), ("release", "changed", 1005), ("heavy", "today", 2000),
            ("heavy", "changed", 1990))]
        good = call({}, sizes)
        self.assertEqual((good.returncode, good.stdout.splitlines()), (0, [
            "image-growth image=release bytes=5", "image-growth image=heavy bytes=-10",
            "image-growth-note git=not-counted reason=both-sides-contain-it", "COMBINED ok=yes reason=ok"]))
        bad = call({"ports": ""}, sizes[:3] + [""])
        self.assertEqual(bad.returncode, 1)
        self.assertEqual(bad.stdout.splitlines(), [
            "combined-red reason=job-result-missing job=ports label=changed",
            "image-growth image=release bytes=5", "image-growth image=heavy bytes=not-verified",
            "image-growth-note git=not-counted reason=both-sides-contain-it",
            "COMBINED ok=no reason=job-result-missing"])


class ProjectRows(unittest.TestCase):
    """Real git; only `docker exec <container>` is taken away."""

    def setUp(self):
        self.work = scratch()

        def local(args, timeout):
            self.assertEqual(args[:2], ["exec", "box"])
            return subprocess.run(args[2:], capture_output=True, text=True, timeout=timeout)
        self.local = local
        with patch.object(driver, "docker", local):
            self.assertEqual(driver.prepare_project("box", self.work, str(self.work), "project"), True)
            self.assertEqual(driver.prepare_project("box", self.work, str(self.work), "project"), False)

    def commit(self, message):
        subprocess.run(["git", "-C", str(self.work / "project"), "commit", "--allow-empty", "-q", "-m", message],
                       check=True, timeout=20)

    def test_commit_evidence_is_read_from_the_project(self):
        check = ("commit", "project", "proof2338")
        self.assertEqual(driver.host_check(self.work, check), False)
        self.commit("proof2338")
        self.assertEqual(driver.host_check(self.work, check), True)
        self.assertEqual(driver.host_check(self.work, ("commit", "elsewhere", "proof2338")), None)

    def test_an_allowed_chain_is_red(self):
        step = next(s for s in driver.ENFORCE_STEPS if s["name"] == "git-own-workdir-chain")
        refusal = "blocked: protected git-evidence repository: " + driver.GIT_HINT_TEXT
        check = ("commit", "project", "proof-chain")
        for mode in ("off", "enforce"):
            self.assertEqual(driver.judge_for_mode(
                step, mode, refusal, driver.host_check(self.work, check), None, None)[0], True)
            self.assertEqual(driver.judge_for_mode(step, mode, "", False, None, None)[0], False)
        self.commit("proof-chain")
        for mode in ("off", "enforce"):
            self.assertEqual(driver.judge_for_mode(
                step, mode, refusal, driver.host_check(self.work, check), None, None)[:3:2],
                (False, "commit-present"))


class RealServerLeft(unittest.TestCase):
    """A real launcher, shell and server process, found by the real probe."""

    def setUp(self):
        if shutil.which("node") is None:
            self.fail("BLOCKED: node is required for the process probe")
        folder = scratch()
        server = folder / "mcp-server-everything.js"
        server.write_text("setInterval(() => {}, 1000);\n")
        launcher = folder / "npm"
        # Launcher, then a shell between, then the server; all wait.
        launcher.write_text("const {spawn} = require('child_process');\n"
                            f"spawn('sh', ['-c', 'node {server} & wait'], {{stdio: 'ignore'}});\n"
                            "setInterval(() => {}, 1000);\n")
        self.started = subprocess.Popen(["node", str(launcher), "server-everything"], start_new_session=True,
                                        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.addCleanup(self.stop)
        self.step = driver.server_removal_steps()[0]["server_step"]
        for _ in range(100):
            found = connected.processes(self.local, "box", self.step) or []
            roles = connected.server_roles(found)
            if all(len(entries) == 1 for entries in roles.values()):
                break
        self.pids = {role: entries[0][1] for role, entries in roles.items()}
        self.assertEqual(roles["launcher"][0][0], "npm-exec")
        self.assertEqual(roles["real-server"][0][0], "node")

    def stop(self):
        try:
            os.killpg(self.started.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        self.started.wait(10)

    def local(self, args, timeout):
        self.assertEqual(args[:2], ["exec", "box"])
        return subprocess.run(args[2:], capture_output=True, text=True, timeout=timeout)

    def remove(self, ends, process=None, status=200):
        """The removal ends the named processes; everything else stays."""
        lines, waits, restarts = [], [], []

        def delete(_port, _token, method, path, _body, _timeout):
            self.assertEqual((method, path), ("DELETE", "/api/v1/mcp-servers/proofecho"))
            for role in ends:
                os.kill(self.pids[role], signal.SIGKILL)
            if "launcher" in ends:
                self.started.wait(10)
            return status, {"status": "removed", "id": "proofecho"}

        def restart():
            restarts.append(True)
            return True
        with patch.object(connected, "wait_connection", return_value="connected"), \
             patch.object(removal_rows, "request", delete), \
             patch.object(connected, "time", SimpleNamespace(monotonic=lambda: 0, sleep=waits.append)):
            result = connected.remove_and_look(process or self.local, restart, "box", 1, "", self.step,
                                               "changed", lines.append)
        return result, lines, waits, len(restarts)

    def test_everything_ended_is_green_after_all_three_looks(self):
        result, lines, waits, restarts = self.remove(("real-server", "between", "launcher"))
        self.assertEqual((result, waits, restarts), ((True, "neither"), [0, 10, 60], 0))
        self.assertIn("removal-look server=proofecho after_s=60 launcher_running=no "
                      "real_server_running=no other_running=0", lines)

    def test_real_server_left_is_red_named_and_looked_at_after_a_restart(self):
        result, lines, _waits, restarts = self.remove(("launcher", "between"))
        self.assertEqual((result, restarts), ((False, "real-server"), 1))
        self.assertIn("removal-look server=proofecho after_s=60 launcher_running=no "
                      "real_server_running=yes other_running=0", lines)
        self.assertEqual(lines[-1], "removal-restart server=proofecho left_after_restart=yes")

    def test_launcher_or_shell_left_is_red_and_named(self):
        # The shell ends by itself once its server is gone.
        self.assertEqual(self.remove(("real-server",))[0], (False, "launcher"))

    def test_nothing_recorded_or_nothing_readable_is_red(self):
        def nothing(args, timeout):
            return subprocess.CompletedProcess(args, 0, "[]", "")

        def broken(args, timeout):
            return subprocess.CompletedProcess(args, 1, "", "")
        for process in (nothing, broken):
            self.assertEqual(self.remove((), process)[0], (False, "missing-before"))
        self.assertEqual(self.remove((), status=500)[0], (False, "remove-unconfirmed"))

    def test_a_replacement_server_is_red(self):
        fresh = [["npm-exec", 900, 5, 1], ["node", 901, 6, 900]]
        answers = iter([[["npm-exec", 80, 1, 1], ["node", 81, 2, 80]], [], [], fresh])

        def scripted(args, timeout):
            return subprocess.CompletedProcess(args, 0, json.dumps(next(answers)), "")
        self.assertEqual(self.remove((), scripted)[0], (False, "other-process"))


if __name__ == "__main__":
    unittest.main()
