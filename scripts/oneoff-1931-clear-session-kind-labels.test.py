#!/usr/bin/env python3
"""#1931 T-30..T-34. Oracles: session-kind-vs-channel-spec DS-2/DS-5.

Real script and filesystem; only T-34's specified rename failure is injected.
GREEN and mutation proof are deferred to independent CHECK.
"""
import contextlib
import hashlib
import importlib.util
import io
import json
import os
import types
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

SCRIPT = Path(__file__).with_name("oneoff-1931-clear-session-kind-labels.py")
LABEL_COUNTS = {"main": 2, "scheduled": 1, "verifier": 1, "system": 1, "heartbeat": 1}
SELECTED = [f"s{i:02d}" for i in range(1, 7)]  # DS-2 rows 1..6, ascending byte order.


def snapshot(root):
    """Include directories, file hashes, bytes and modes: dry run must write nothing."""
    return {
        str(p.relative_to(root)): (
            stat.S_IMODE(p.stat().st_mode),
            (hashlib.sha256(p.read_bytes()).hexdigest(), p.read_bytes()) if p.is_file() else None,
        )
        for p in sorted(root.rglob("*"))
    }


class SessionKindLabels1931Test(unittest.TestCase):
    def setUp(self):
        self.assertTrue(SCRIPT.is_file(),
                        "BLOCKED: scripts/oneoff-1931-clear-session-kind-labels.py not implemented — required by FR-019")
        self.temp = tempfile.TemporaryDirectory(prefix="session-kind-1931-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.home = self.root / "home"
        self.backup = self.root / "backup"

    def seed(self, corrupt=True):
        sessions = self.home / "sessions"
        sessions.mkdir(parents=True)
        # Insertion order is deliberately not alphabetical (FR-021 keeps key order).
        rows = [
            ("main", "main"), ("scheduled", "scheduled"), ("verifier", "verifier"),
            ("task", "system"), ("heartbeat", "heartbeat"), ("chat", "main"),
            ("chat", "webchat"), ("channel", "telegram"), ("channel", "main"),
            ("main", "Main"), ("main", " main "), ("main", ""), ("scheduled", "mainx"),
        ]
        for i, (kind, channel) in enumerate(rows, 1):
            sid = f"s{i:02d}"
            directory = sessions / sid
            directory.mkdir()
            data = {"id": sid, "type": kind, "title": "漢字 & <tag>" if i == 4 else "kept",
                    "channel": channel, "owner": "owner-1931", "workspace_id": "ws-1931",
                    "agent_ids": ["mia"], "unknown_future_key": {"z": 1, "a": [False, None]}}
            if i == 8:
                data.update(peer_id="peer-9", instance_id="telegram.1")
            path = directory / "meta.json"
            # Noncanonical spacing exposes accidental rewrites of unselected files.
            path.write_text(json.dumps(data, ensure_ascii=False, separators=(", ", ": ")),
                            encoding="utf-8")
            path.chmod(0o640 if i % 2 else 0o600)
        if corrupt:
            (sessions / "s14").mkdir()
            (sessions / "s14" / "meta.json").write_bytes(b'{"type":"main","channel":')
        (sessions / "s15").mkdir()  # DS-2 row 15: no meta.json.
        (sessions / "README").write_text("not a session\n", encoding="utf-8")
        (self.home / "config.json").write_text('{"outside":"untouched"}\n', encoding="utf-8")
        (sessions / "s01" / "transcript.jsonl").write_text('history must not change\n', encoding="utf-8")

    def invoke(self, *args, uid=None):
        kwargs = {"user": uid, "group": uid, "extra_groups": []} if uid is not None else {}
        result = subprocess.run([sys.executable, "-I", str(SCRIPT), *map(str, args)],
                                capture_output=True, text=True, check=False, **kwargs)
        return result.returncode, result.stdout + result.stderr

    def assert_count(self, output, label, count):
        # FR-024 prescribes labels and counts, not punctuation or sentence order.
        pattern = rf"(?im)(?:\b{label}\b[^\d\n]*\b{count}\b|\b{count}\b[^\n]*\b{label}\b)"
        self.assertRegex(output, pattern, f"summary must report {label}={count}: {output!r}")

    def assert_summary(self, output, *, corrupt, changed, scanned=None, apply=False):
        self.assert_count(output, "scanned", (14 if corrupt else 13) if scanned is None else scanned)
        self.assertRegex(output.lower(), r"connector[^\n]*2|2[^\n]*connector")
        self.assertIn("changed" if apply else "would change", output.lower())
        for label, count in LABEL_COUNTS.items():
            self.assert_count(output, label, count if changed else 0)
        if corrupt:
            self.assertIn("s14", output, "FR-024: name the unparseable session")

    def originals(self):
        return {sid: (self.home / "sessions" / sid / "meta.json").read_bytes() for sid in SELECTED}

    def assert_complete_backup(self, backup, originals):
        want = {f"sessions/{sid}/meta.json" for sid in SELECTED} | {"manifest.txt"}
        self.assertEqual(want, {str(p.relative_to(backup)) for p in backup.rglob("*") if p.is_file()})
        manifest = (backup / "manifest.txt").read_text(encoding="utf-8")
        lines = [line for line in manifest.splitlines() if any(sid in line for sid in SELECTED)]
        self.assertEqual(SELECTED, [next(sid for sid in SELECTED if sid in line) for line in lines],
                         "FR-022: manifest lists every selected id in byte order")
        labels = ["main", "scheduled", "verifier", "system", "heartbeat", "main"]
        for sid, label in zip(SELECTED, labels):
            path = backup / "sessions" / sid / "meta.json"
            self.assertEqual(originals[sid], path.read_bytes(), f"backup bytes: {sid}")
            self.assertRegex(next(line for line in lines if sid in line), rf"\b{label}\b")

    def test_dry_run_writes_nothing(self):  # T-30, Sc 15 / DS-2 including empty store.
        for corrupt in (False, True):
            with self.subTest(corrupt=corrupt):
                self.seed(corrupt)
                before = snapshot(self.root)
                code, output = self.invoke("--home", self.home)
                self.assertEqual(1 if corrupt else 0, code, output)
                self.assert_summary(output, corrupt=corrupt, changed=True)
                self.assertEqual(before, snapshot(self.root), "FR-020: dry run writes no file or directory")
                shutil.rmtree(self.home)
        (self.home / "sessions").mkdir(parents=True)
        before = snapshot(self.root)
        code, output = self.invoke("--home", self.home)
        self.assertEqual(0, code, output)
        self.assert_count(output, "scanned", 0)
        self.assertIn("would change", output.lower())
        self.assertEqual(before, snapshot(self.root))

    def test_apply_backs_up_then_clears_only_legacy_labels(self):  # T-31, Sc 16 / DS-5 row 7.
        self.seed()
        self.backup.mkdir()  # Existing EMPTY folder is explicitly accepted.
        before = snapshot(self.home)
        originals = self.originals()
        code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", self.backup)
        self.assertEqual(1, code, "six changes must survive corrupt row 14: " + output)
        self.assert_summary(output, corrupt=True, changed=True, apply=True)
        self.assert_complete_backup(self.backup, originals)
        for rel, expected in before.items():
            path = self.home / rel
            sid = Path(rel).parent.name
            if Path(rel).name != "meta.json" or sid not in SELECTED:
                self.assertEqual(expected, snapshot(self.home)[rel], f"unselected changed: {rel}")
                continue
            old = json.loads(originals[sid])
            new = json.loads(path.read_bytes())
            old["channel"] = ""
            self.assertEqual(old, new, f"FR-021: only channel may change: {sid}")
            self.assertEqual(list(old), list(new), f"FR-021: key order: {sid}")
            want_bytes = (json.dumps(old, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
            self.assertEqual(want_bytes, path.read_bytes(), f"FR-023: exact UTF-8/indent/newline: {sid}")
            self.assertEqual(expected[0], stat.S_IMODE(path.stat().st_mode), f"live mode: {sid}")
            self.assertEqual(expected[0], stat.S_IMODE((self.backup / "sessions" / sid / "meta.json").stat().st_mode),
                             f"backup mode: {sid}")
        self.assertEqual(set(before), set(snapshot(self.home)), "no extra live/temp files")

    def test_second_run_is_noop(self):  # T-32, Sc 17 both homes.
        for corrupt in (True, False):
            with self.subTest(corrupt=corrupt):
                self.seed(corrupt)
                code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", self.backup)
                self.assertEqual(1 if corrupt else 0, code, output)
                second_backup = self.root / "second-backup"
                second_backup.mkdir()
                before = snapshot(self.root)
                for args in [("--home", self.home),
                             ("--home", self.home, "--apply", "--backup-dir", second_backup)]:
                    code, output = self.invoke(*args)
                    self.assertEqual(1 if corrupt else 0, code, output)
                    self.assert_summary(output, corrupt=corrupt, changed=False, apply="--apply" in args)
                    self.assertEqual(before, snapshot(self.root), "no new backup, manifest or changed byte")
                shutil.rmtree(self.home)
                shutil.rmtree(self.backup)
                second_backup.rmdir()

    def test_restore_from_backup_is_byte_identical(self):  # T-32, Sc 18 offline copy.
        self.seed()
        before = snapshot(self.home)
        code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", self.backup)
        self.assertEqual(1, code, output)
        self.assertTrue((self.backup / "manifest.txt").is_file(), "never restore an incomplete backup")
        shutil.copytree(self.backup / "sessions", self.home / "sessions", dirs_exist_ok=True,
                        copy_function=shutil.copy2)
        self.assertEqual(before, snapshot(self.home), "FR-027: restore every original byte and mode")

    def test_refusals_write_nothing(self):  # T-33, DS-5 rows 1..6.
        self.seed()
        occupied = self.root / "occupied"
        occupied.mkdir()
        (occupied / "sentinel").write_text("keep", encoding="utf-8")
        empty_home = self.root / "no-sessions"
        empty_home.mkdir()
        protected = self.root / "protected"
        protected.mkdir()
        protected.chmod(0o500)
        self.addCleanup(protected.chmod, 0o700)
        cases = [
            ("missing_home", ["--home", self.root / "missing"], None),
            ("missing_sessions", ["--home", empty_home], None),
            ("missing_backup_arg", ["--home", self.home, "--apply"], None),
            ("nonempty_backup", ["--home", self.home, "--apply", "--backup-dir", occupied], None),
            ("unwritable_backup", ["--home", self.home, "--apply", "--backup-dir", protected / "backup"],
             65534 if os.geteuid() == 0 else None),
            ("no_arguments", [], None),
        ]
        # A root runner bypasses chmod. Run only that permission case as nobody,
        # with readable live data, so the backup destination is the actual fault.
        if os.geteuid() == 0:
            self.root.chmod(0o755)
            for p in self.home.rglob("*"):
                p.chmod(0o755 if p.is_dir() else 0o644)
            self.home.chmod(0o755)
        for name, args, uid in cases:
            with self.subTest(name=name):
                if name == "unwritable_backup":
                    # Instrument control: this identity can execute the script
                    # and read all live data. Python's own exit-2 open error is
                    # not evidence that the script refused the backup folder.
                    probe_before = snapshot(self.root)
                    probe_code, probe_output = self.invoke("--home", self.home, uid=uid)
                    self.assertEqual(1, probe_code, probe_output)
                    self.assert_summary(probe_output, corrupt=True, changed=True)
                    self.assertEqual(probe_before, snapshot(self.root))
                before = snapshot(self.root)
                code, output = self.invoke(*args, uid=uid)
                self.assertEqual(2, code, output)
                self.assertNotIn("can't open file", output)
                self.assertEqual(before, snapshot(self.root), f"FR-024 refusal writes nothing: {name}")

    def test_apply_failure_part_way_then_rerun(self):  # T-34, Sc 23 / DS-5 8,9.
        self.seed(corrupt=False)
        before = snapshot(self.home)
        originals = self.originals()
        spec = importlib.util.spec_from_file_location("oneoff_1931_under_test", SCRIPT)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        real_replace = os.replace
        failed_path = self.home / "sessions" / SELECTED[1] / "meta.json"
        backup_complete_at_fault = []

        def fail_second(source, destination, *args, **kwargs):
            live_targets = {self.home / "sessions" / sid / "meta.json" for sid in SELECTED}
            if Path(destination) in live_targets:
                # Observe every live rename, including the first: ALL backups
                # and the complete-set manifest must precede any live rewrite.
                self.assert_complete_backup(self.backup, originals)
            if Path(destination) == failed_path:
                backup_complete_at_fault.append(True)
                raise OSError("injected second-session rename failure")
            return real_replace(source, destination, *args, **kwargs)

        captured = io.StringIO()
        with mock.patch.object(module.os, "replace", side_effect=fail_second):
            with contextlib.redirect_stdout(captured), contextlib.redirect_stderr(captured):
                code = module.main(["--home", str(self.home), "--apply", "--backup-dir", str(self.backup)])
        output = captured.getvalue()
        self.assertEqual([True], backup_complete_at_fault, "the exact second selected live rename must be attempted")
        self.assertEqual(3, code, output)
        self.assertIn(SELECTED[0], output)
        self.assertIn(SELECTED[1], output)
        self.assertIn("injected second-session rename failure", output)
        self.assertRegex(output.lower(), r"not attempted[^\d\n]*4|4[^\n]*not attempted")
        self.assertIn("Do not start the instance", output)
        self.assertIn("--apply", output)
        self.assertRegex(output.lower(), r"new empty backup folder")
        changed = json.loads((self.home / "sessions" / SELECTED[0] / "meta.json").read_bytes())
        expected = json.loads(originals[SELECTED[0]])
        expected["channel"] = ""
        self.assertEqual(expected, changed)
        for sid in SELECTED[1:]:
            self.assertEqual(originals[sid], (self.home / "sessions" / sid / "meta.json").read_bytes())
        self.assertEqual(set(before), set(snapshot(self.home)), "FR-030 removes the temporary file")
        self.assert_complete_backup(self.backup, originals)
        second = self.root / "backup-rerun"
        code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", second)
        self.assertEqual(0, code, output)
        self.assertFalse((second / "sessions" / SELECTED[0]).exists(), "already-cleaned session selected again")
        for sid in SELECTED:
            self.assertEqual("", json.loads((self.home / "sessions" / sid / "meta.json").read_bytes())["channel"])
        shutil.copytree(self.backup / "sessions", self.home / "sessions", dirs_exist_ok=True,
                        copy_function=shutil.copy2)
        self.assertEqual(before, snapshot(self.home), "FIRST complete backup restores pre-script state")

    # Code-review round (grill-code MIN-1..MIN-3); each test ships with its fix.

    def load_module(self):
        spec = importlib.util.spec_from_file_location("oneoff_1931_review", SCRIPT)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    def test_lone_surrogate_is_rewritten_with_value_kept(self):  # MIN-1
        self.seed(corrupt=False)
        path = self.home / "sessions" / "s20" / "meta.json"
        path.parent.mkdir()
        # Valid JSON whose string holds a lone surrogate: not encodable as UTF-8.
        path.write_bytes(b'{"id": "s20", "type": "main", "title": "a\\udc00b", "channel": "main"}')
        code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", self.backup)
        self.assertEqual(0, code, output)
        self.assertNotIn("Traceback", output)
        data = json.loads(path.read_bytes())
        self.assertEqual("", data["channel"])
        self.assertEqual("a\udc00b", data["title"], "the surrogate value is unchanged")
        self.assertIn(b"\\udc00", path.read_bytes(), "written back as the same escape")
        self.assertEqual(b'{"id": "s20", "type": "main", "title": "a\\udc00b", "channel": "main"}',
                         (self.backup / "sessions" / "s20" / "meta.json").read_bytes())

    def test_any_rewrite_failure_takes_exit_3(self):  # MIN-1: not only OSError
        self.seed(corrupt=False)
        originals = self.originals()
        module = self.load_module()
        real_replace = os.replace
        failed_path = self.home / "sessions" / SELECTED[1] / "meta.json"

        def fail_second(source, destination, *args, **kwargs):
            if Path(destination) == failed_path:
                raise ValueError("injected non-OSError failure")
            return real_replace(source, destination, *args, **kwargs)

        captured = io.StringIO()
        with mock.patch.object(module.os, "replace", side_effect=fail_second):
            with contextlib.redirect_stdout(captured), contextlib.redirect_stderr(captured):
                code = module.main(["--home", str(self.home), "--apply", "--backup-dir", str(self.backup)])
        output = captured.getvalue()
        self.assertEqual(3, code, output)
        self.assertIn("injected non-OSError failure", output)
        self.assertIn("Do not start the instance", output)
        for sid in SELECTED[1:]:
            self.assertEqual(originals[sid], (self.home / "sessions" / sid / "meta.json").read_bytes())
        self.assert_complete_backup(self.backup, originals)
        leftovers = [p for p in (self.home / "sessions").rglob(".meta.json.1931-*")]
        self.assertEqual([], leftovers, "temporary file removed")

    def test_apply_keeps_owner_and_refuses_another_user(self):  # MIN-2
        self.seed(corrupt=False)
        owners = {sid: (self.home / "sessions" / sid / "meta.json").stat() for sid in SELECTED}
        module = self.load_module()
        other = os.stat(self.home).st_uid + 1 or 1
        before = snapshot(self.root)
        captured = io.StringIO()
        with mock.patch.object(module.os, "geteuid", return_value=other):
            with contextlib.redirect_stdout(captured), contextlib.redirect_stderr(captured):
                refused = module.main(["--home", str(self.home), "--apply", "--backup-dir", str(self.backup)])
                dry = module.main(["--home", str(self.home)])
        self.assertEqual(2, refused, captured.getvalue())
        self.assertIn("instance user", captured.getvalue())
        self.assertEqual(0, dry, "a dry run reads only and is allowed for any user")
        self.assertEqual(before, snapshot(self.root), "refusal writes nothing")
        code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", self.backup)
        self.assertEqual(0, code, output)
        for sid, old in owners.items():
            for path in (self.home / "sessions" / sid / "meta.json",
                         self.backup / "sessions" / sid / "meta.json"):
                new = path.stat()
                self.assertEqual((old.st_uid, old.st_gid), (new.st_uid, new.st_gid), f"owner kept: {path}")

    def test_copy_owner_restores_the_original_owner_when_it_differs(self):  # MIN-2 (gate: no root needed)
        module = self.load_module()
        target = self.root / "owner-probe"
        target.write_text("x", encoding="utf-8")
        mine = os.lstat(target)
        original = types.SimpleNamespace(st_uid=mine.st_uid + 7, st_gid=mine.st_gid + 9)
        with mock.patch.object(module.os, "chown") as chown:
            module._copy_owner(str(target), original)
        chown.assert_called_once_with(str(target), original.st_uid, original.st_gid)
        same = types.SimpleNamespace(st_uid=mine.st_uid, st_gid=mine.st_gid)
        with mock.patch.object(module.os, "chown") as chown:
            module._copy_owner(str(target), same)
        chown.assert_not_called()

    def test_symlinked_meta_or_session_folder_is_refused(self):  # MIN-3
        self.seed(corrupt=False)
        outside = self.root / "outside"
        outside.mkdir()
        target_file = outside / "meta.json"
        target_file.write_text('{"type": "main", "channel": "main"}', encoding="utf-8")
        linked_dir = outside / "linked-session"
        linked_dir.mkdir()
        (linked_dir / "meta.json").write_text('{"type": "main", "channel": "main"}', encoding="utf-8")
        (self.home / "sessions" / "s21").mkdir()
        (self.home / "sessions" / "s21" / "meta.json").symlink_to(target_file)
        (self.home / "sessions" / "s22").symlink_to(linked_dir, target_is_directory=True)
        outside_before = snapshot(outside)
        originals = self.originals()
        code, output = self.invoke("--home", self.home, "--apply", "--backup-dir", self.backup)
        self.assertEqual(1, code, output)
        self.assertIn("s21", output)
        self.assertIn("s22", output)
        self.assertTrue((self.home / "sessions" / "s21" / "meta.json").is_symlink(), "symlink not replaced")
        self.assertTrue((self.home / "sessions" / "s22").is_symlink())
        self.assertEqual(outside_before, snapshot(outside), "symlink targets untouched")
        self.assertFalse((self.backup / "sessions" / "s21").exists())
        self.assertFalse((self.backup / "sessions" / "s22").exists())
        self.assert_complete_backup(self.backup, originals)


if __name__ == "__main__":
    unittest.main(verbosity=2)
