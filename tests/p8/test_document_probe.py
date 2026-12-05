"""P8 §3.4/§8.3 T-RT-10: real probe and copied fixture interpreter.

No distribution imports are faked. Passing identity is not full readiness:
format generation may subsequently report missing libraries in this tiny fixture.
The native archive's all-format success is separately required by T-PK-2/RT-11.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import venv


ROOT = Path(__file__).resolve().parents[2]
PROBE = ROOT / "pkg/documentruntime/probe/omnipus_document_probe/__main__.py"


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

    def run_probe(self, interpreter=None, **changes):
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
        proc = subprocess.run(
            [str(interpreter or self.python), "-I", str(PROBE), "--manifest", str(self.manifest_path), "--format", "all"],
            cwd=self.work, capture_output=True, text=True, timeout=60,
        )
        self.assertIn(proc.returncode, [0, 1], proc.stderr)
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


if __name__ == "__main__":
    unittest.main(verbosity=2)
