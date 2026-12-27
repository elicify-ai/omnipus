"""Proof image-handoff self-test. Requires only Python and Bash, not Docker.

The archive name and identity are a single handoff: a name must survive save,
and every load must compare the full id before exporting it to the row runner.
These tests execute the workflow's shell, replacing only the Docker process.
They do not certify Docker itself or any product row. Scratch files are kept.
"""

import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/proof-2338-docker.yml"
IMAGE_ID = "sha256:" + "a" * 64
OTHER_ID = "sha256:" + "b" * 64
LOAD_JOBS = {
    "proof-release-enforce": "release",
    "proof-release-default": "release",
    "proof-release-openat2": "release",
    "proof-release-ports": "release",
    "proof-heavy-enforce": "heavy",
    "proof-heavy-default": "heavy",
    "proof-heavy-extra": "heavy",
}

# A command-edge stand-in. Its archive deliberately omits RepoTags for an
# id-only save. No real Docker executable or image is used by this test.
DOCKER_STAND_IN = '''import json, os, sys
from pathlib import Path
args = sys.argv[1:]
with open("docker-calls.jsonl", "a") as log:
    log.write(json.dumps(args) + "\\n")
ref = os.environ["TEST_IMAGE_REF"]
ident = os.environ["TEST_IMAGE_ID"]
state = Path("loaded.json")
if args[:1] == ["build"]:
    pass
elif args[:1] == ["save"]:
    name = args[1]
    tags = [ref] if name == ref else []
    Path(args[args.index("-o") + 1]).write_text(json.dumps({"Id": ident, "RepoTags": tags}))
elif args[:1] == ["load"]:
    archive = Path(args[args.index("-i") + 1])
    state.write_text(archive.read_text())
elif args[:2] == ["image", "inspect"]:
    if args[-1] != ref:
        sys.exit(19)
    if os.environ.get("TEST_REQUIRE_LOAD") == "yes":
        loaded = json.loads(state.read_text())
        if ref not in loaded["RepoTags"]:
            sys.exit(19)
    print(os.environ.get("TEST_INSPECT_ID", ident))
elif args[:2] == ["image", "ls"]:
    tags = json.loads(state.read_text())["RepoTags"] if state.exists() else [ref]
    for tag in tags:
        print(ident[7:19] + " " + tag if "{{.ID}}" in args[-1] else tag)
else:
    sys.exit(19)
'''


def job_text(name):
    """Select a job and its steps, not comments or another job's commands."""
    text = WORKFLOW.read_text(encoding="utf-8")
    match = re.search(r"^  " + re.escape(name) + r":\s*$", text, re.MULTILINE)
    if match is None:
        raise AssertionError("workflow job missing: " + name)
    following = text[match.end():]
    end = re.search(r"^  [A-Za-z0-9_-]+:\s*$", following, re.MULTILINE)
    return following[:end.start()] if end else following


def steps(name):
    return re.split(r"^      - ", job_text(name), flags=re.MULTILINE)[1:]


def named_step(job, name):
    found = [step for step in steps(job) if step.splitlines()[0] == "name: " + name]
    if len(found) != 1:
        raise AssertionError("workflow step missing or duplicated: " + job + "/" + name)
    return found[0]


def shell(step):
    found = re.search(r"^        run: (.+)$", step, re.MULTILINE)
    if found is None:
        raise AssertionError("workflow run command missing")
    value = found.group(1)
    if value != "|":
        return value + "\n"
    body = []
    for line in step[found.end():].splitlines()[1:]:
        if line and not line.startswith("          "):
            break
        body.append(line)
    return textwrap.dedent("\n".join(body)) + "\n"


def cache_paths(step):
    found = re.search(r"^          path: (.+)$", step, re.MULTILINE)
    if found is None:
        raise AssertionError("cache path missing")
    if found.group(1) != "|":
        return {found.group(1)}
    paths = []
    for line in step[found.end():].splitlines()[1:]:
        if not line.startswith("            "):
            break
        paths.append(line.strip())
    return set(paths)


class ImageHandoff(unittest.TestCase):
    def fixture(self, kind, require_load=False):
        base = os.environ.get("PROOF2338_SELFTEST_HOME")
        if base:
            Path(base).mkdir(parents=True, exist_ok=True)
        folder = Path(tempfile.mkdtemp(prefix="image-handoff-", dir=base))
        bindir = folder / "bin"
        bindir.mkdir()
        docker = bindir / "docker"
        docker.write_text("#!" + sys.executable + " -I\n" + DOCKER_STAND_IN)
        docker.chmod(0o755)
        ref = "omnipus:fixture-amd64" if kind == "release" else "omnipus-heavy-proof:local"
        env_file = folder / "github-env"
        env_file.touch()
        env = dict(os.environ, PATH=str(bindir) + os.pathsep + os.environ["PATH"],
                   GITHUB_ENV=str(env_file), TEST_IMAGE_REF=ref, TEST_IMAGE_ID=IMAGE_ID,
                   TEST_REQUIRE_LOAD="yes" if require_load else "no")
        return folder, env, ref

    def run_step(self, command, folder, env):
        run = subprocess.run(["bash", "-c", command], cwd=folder, env=env,
                             capture_output=True, text=True, timeout=20)
        # Unique receipts for every invocation; never overwrite a failed run.
        log = folder / ("command-" + str(len(list(folder.glob("command-*.log")))) + ".log")
        with log.open("x", encoding="utf-8") as handle:
            handle.write(command + "\nexit=" + str(run.returncode) + "\n")
            handle.write(run.stdout + run.stderr)
        return run

    def load_fixture(self, job, scenario="match"):
        kind = LOAD_JOBS[job]
        folder, env, ref = self.fixture(kind, require_load=True)
        archive = folder / (kind + "-image.tar")
        archive.write_text(json.dumps({"Id": IMAGE_ID,
                                       "RepoTags": [] if scenario == "untagged" else [ref]}))
        (folder / (kind + "-image.ref")).write_text(ref + "\n")
        if scenario != "missing-id":
            saved = "invalid" if scenario == "malformed-id" else IMAGE_ID
            (folder / (kind + "-image.id")).write_text(saved + "\n")
        if scenario == "mismatch":
            env["TEST_INSPECT_ID"] = OTHER_ID
        command = shell(named_step(job, "Load the " + kind + " image"))
        return self.run_step(command, folder, env), folder

    def test_workflow_never_saves_an_image_by_id_only(self):
        commands = []
        for job in ("proof-release-build", "proof-heavy-build"):
            for step in steps(job):
                if "        run: " not in step:
                    continue
                for line in shell(step).splitlines():
                    if line.strip().startswith("docker save "):
                        tokens = shlex.split(line)
                        commands.append(tokens)
                        self.assertNotIn(tokens[2], ("$IMAGE_ID", "$image_id"),
                                         "save must name a tagged image, not its id: " + job)
        self.assertEqual(len(commands), 2, "both image saves must be checked")

    def test_both_builds_save_tag_full_id_and_reference(self):
        for kind in ("release", "heavy"):
            with self.subTest(image=kind):
                folder, env, ref = self.fixture(kind)
                names = (["Find the built amd64 image", "Save the release image for this run"]
                         if kind == "release" else ["Build the heavy image"])
                for name in names:
                    run = self.run_step(shell(named_step("proof-" + kind + "-build", name)),
                                        folder, env)
                    self.assertEqual(run.returncode, 0, "build/save shell must succeed")
                    for entry in Path(env["GITHUB_ENV"]).read_text().splitlines():
                        key, value = entry.split("=", 1)
                        env[key] = value
                archive = json.loads((folder / (kind + "-image.tar")).read_text())
                self.assertEqual(archive, {"Id": IMAGE_ID, "RepoTags": [ref]},
                                 "a save by id loses the tag")
                for suffix, expected in (("id", IMAGE_ID), ("ref", ref)):
                    receipt = folder / (kind + "-image." + suffix)
                    self.assertTrue(receipt.is_file(), "saved identity receipt missing: " + suffix)
                    self.assertEqual(receipt.read_text(), expected + "\n")

    def test_each_cache_transfers_archive_and_both_identity_receipts(self):
        for job, kind in LOAD_JOBS.items():
            with self.subTest(job=job):
                build = named_step("proof-" + kind + "-build",
                                   "Hand the " + kind + " image to the run jobs")
                restore = named_step(job, "Restore the " + kind + " image")
                expected = {kind + "-image." + suffix for suffix in ("tar", "id", "ref")}
                self.assertEqual(cache_paths(build), expected)
                self.assertEqual(cache_paths(restore), expected)
                for step in (build, restore):
                    key = re.findall(r"^          key: (.+)$", step, re.MULTILINE)
                    self.assertEqual(key, ["proof2338-" + kind + "-${{ matrix.sha }}-${{ github.run_id }}"])
                    self.assertNotIn("restore-keys:", step)

    def test_each_load_exports_the_matching_full_id(self):
        for job in LOAD_JOBS:
            with self.subTest(job=job):
                run, folder = self.load_fixture(job)
                self.assertEqual(run.returncode, 0, "matching image must load")
                self.assertEqual((folder / "github-env").read_text(), "IMAGE_ID=" + IMAGE_ID + "\n")

    def test_each_load_rejects_a_different_id_before_export(self):
        for job in LOAD_JOBS:
            with self.subTest(job=job):
                run, folder = self.load_fixture(job, "mismatch")
                self.assertEqual(run.returncode, 1, "different image id must fail")
                self.assertIn("::error::image id differs from saved id", run.stdout)
                self.assertEqual((folder / "github-env").read_text(), "")

    def test_each_load_rejects_a_missing_or_malformed_id(self):
        for job in LOAD_JOBS:
            for scenario in ("missing-id", "malformed-id"):
                with self.subTest(job=job, scenario=scenario):
                    run, folder = self.load_fixture(job, scenario)
                    self.assertEqual(run.returncode, 1, "a missing identity is not a match")
                    self.assertEqual((folder / "github-env").read_text(), "")

    def test_each_load_rejects_an_archive_without_the_tag(self):
        for job in LOAD_JOBS:
            with self.subTest(job=job):
                run, folder = self.load_fixture(job, "untagged")
                self.assertNotEqual(run.returncode, 0, "id-only archive cannot satisfy the named load")
                self.assertEqual((folder / "github-env").read_text(), "")

    def test_plan_runs_the_handoff_selftest_before_builds(self):
        command = shell(named_step("plan", "Check the image handoff"))
        self.assertEqual(command.strip(), "python3 -I tests/proof2338/test_image_handoff.py")


if __name__ == "__main__":
    unittest.main(verbosity=2)
