"""P8 §3.4/§8.3 T-RT-10: real probe and copied fixture interpreter.

No distribution imports are faked. Passing identity is not full readiness:
format generation may subsequently report missing libraries in this tiny fixture.
The native archive's all-format success is separately required by T-PK-2/RT-11.
"""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import venv


ROOT = Path(__file__).resolve().parents[2]
PROBE = ROOT / "pkg/documentruntime/probe/omnipus_document_probe/__main__.py"
# H1 ruling + founder Q28 A, 2026-12-06 10:28Z. Independent command oracle.
PUBLISHED_PROBE_COMMAND = "python -P -s -m omnipus_document_probe --format all"


class P8DocumentProbeIdentity(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temporary = tempfile.TemporaryDirectory(prefix="p8-probe-")
        cls.addClassCleanup(cls.temporary.cleanup)
        cls.work = Path(cls.temporary.name).resolve()
        cls.packaged = cls.work / "fixture-documents"
        # Copy, never a symlink back to a host executable. No pip/network needed.
        venv.EnvBuilder(with_pip=False, symlinks=False).create(cls.packaged)
        cls.python = cls.packaged / ("Scripts/python.exe" if os.name == "nt" else "bin/python3")
        instrument = subprocess.run(
            [str(cls.python), "-I", "-c", "import sys; print(sys.executable)"],
            capture_output=True, text=True, check=True, timeout=30,
        )
        actual = Path(instrument.stdout.strip()).resolve()
        if not actual.is_relative_to(cls.packaged):
            raise AssertionError("fixture interpreter must actually resolve inside the component root")
        cls.prefix = cls.work / ("a" * 40)
        cls.prefix.mkdir()
        cls.manifest_path = cls.prefix / "manifest.json"
        cls.module_root = cls.prefix / "lib" / "python"
        shutil.copytree(PROBE.parent, cls.module_root / "omnipus_document_probe")
        cls.cwd = cls.work / "workspace"
        cls.cwd.mkdir()
        # A relative/cwd lookup must not accidentally satisfy the installed
        # module contract. Only the prefix manifest written below is valid.
        (cls.cwd / "manifest.json").write_text("not the installed manifest", encoding="utf-8")

    def probe_process(self, interpreter=None, *, module_root=None, module_name=None, extra_args=(), **changes):
        manifest = {
            "revision": self.prefix.name,
            "python": str(self.python.resolve()),
            "python_trust": "packaged",
            "python_root": str(self.packaged),
            "packaged_fingerprint": "b" * 64,
            "node": "",
            "python_requirements": [],
            "assets": [],
            "platforms": ["darwin", "linux", "windows"],
        }
        manifest.update(changes)
        self.manifest_path.write_text(json.dumps(manifest), encoding="utf-8")
        argv = PUBLISHED_PROBE_COMMAND.split()
        argv[0] = str(interpreter or self.python)
        if module_name is not None:
            argv[argv.index("-m") + 1] = module_name
        argv.extend(extra_args)
        env = {k: v for k, v in os.environ.items() if not k.upper().startswith("PYTHON")}
        env["PYTHONPATH"] = str(module_root or self.module_root)
        return subprocess.run(
            argv, cwd=self.cwd, env=env, capture_output=True, text=True, timeout=60,
        )

    def run_probe(self, interpreter=None, **changes):
        proc = self.probe_process(interpreter, **changes)
        self.assertIn(
            proc.returncode, [0, 1],
            "H1 installed -m probe must not require a --manifest operand: " + proc.stderr,
        )
        report = json.loads(proc.stdout)
        return proc.returncode, report

    def test_T_RT_10_matching_packaged_python_and_empty_node_reach_all_formats(self):
        _, report = self.run_probe()
        self.assertNotIn("component", report, "matching packaged Python and no Node must pass identity, not full dependency readiness")
        self.assertEqual(["docx", "xlsx", "pptx", "pdf"], [r["format"] for r in report["results"]])

    def test_T_RT_10_unrelated_host_interpreter_fails_python(self):
        code, report = self.run_probe(interpreter=Path(sys.executable).resolve())
        self.assertEqual(1, code)
        self.assertIs(report["ok"], False)
        self.assertEqual("python", report["component"])
        self.assertTrue(report["detail"], "identity failure must explain the refusal")

    def test_T_RT_10_interpreter_inside_root_but_not_named_python_is_rejected(self):
        code, report = self.run_probe(python=str(self.packaged / "bin/not-this-python"))
        self.assertEqual(1, code)
        self.assertEqual("python", report["component"], "root membership alone is not exact interpreter identity")

    def test_T_RT_10_named_missing_node_still_fails_node(self):
        code, report = self.run_probe(node=str(self.prefix / "bin/missing-node"))
        self.assertEqual(1, code)
        self.assertIs(report["ok"], False)
        self.assertEqual("node", report["component"])
        self.assertIn("missing", report["detail"].lower())

    def test_T_RT_10_wrong_packaged_root_is_rejected(self):
        other = self.work / "unrelated-component"
        other.mkdir()
        code, report = self.run_probe(python_root=str(other))
        self.assertEqual(1, code)
        self.assertEqual("python", report["component"])

    def test_T_RT_10_installed_module_finds_manifest_without_flag_from_other_cwd(self):
        _, report = self.run_probe()
        self.assertNotEqual(self.cwd, self.prefix)
        self.assertNotEqual(self.cwd, self.module_root)
        self.assertNotIn("component", report, "manifest must come from the installed module, not cwd or argv")
        self.assertEqual(["docx", "xlsx", "pptx", "pdf"], [r["format"] for r in report["results"]])

    def test_T_RT_10_copy_outside_each_required_layout_parent_fails_manifest(self):
        # Ruling decision 1 requires all three parent names, not merely a
        # manifest at parents[3]. Each copy still has a valid prefix manifest.
        for parts in [
            ("not-lib", "python", "omnipus_document_probe"),
            ("lib", "not-python", "omnipus_document_probe"),
            ("lib", "python", "not_omnipus_document_probe"),
        ]:
            with self.subTest(parents=parts):
                module = self.prefix.joinpath(*parts)
                shutil.copytree(PROBE.parent, module)
                code, report = self.run_probe(module_root=module.parent, module_name=module.name)
                self.assertEqual(1, code)
                self.assertIs(report["ok"], False)
                self.assertIn("component", report, "invalid installed layout must report a manifest refusal, not format results")
                self.assertEqual("manifest", report["component"])
                self.assertTrue(report["detail"], "invalid installed layout must explain the manifest refusal")

    def test_T_RT_10_explicit_manifest_argument_is_rejected_by_argparse(self):
        proc = self.probe_process(extra_args=["--manifest", str(self.manifest_path)])
        self.assertEqual(2, proc.returncode, "H1 forbids selecting a manifest via argv: " + proc.stdout + proc.stderr)
        self.assertIn("unrecognized arguments: --manifest", proc.stderr)

    def test_T_RT_10_revision_mismatch_still_fails_manifest(self):
        code, report = self.run_probe(revision="b" * 40)
        self.assertEqual(1, code)
        self.assertIs(report["ok"], False)
        self.assertEqual("manifest", report["component"])
        self.assertEqual("revision/prefix mismatch", report["detail"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
