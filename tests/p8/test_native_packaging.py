"""P8 §3.1/§7/§8.3 T-PK-2: smoke a real native documents component.

OMNIPUS_P8_DOCUMENTS_ROOT is a test-only fixture input, not a product setting.
No download/build/host-Python fallback. Missing candidate or lock fails loudly.
The archive must be built by WP-2 on every native runner; a Mac smoke is not
four-platform release certification or proof the workflow called this test.
"""
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import subprocess
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[2]
PINS = {"python-docx": "1.2.0", "openpyxl": "3.1.5", "python-pptx": "1.0.2", "reportlab": "5.0.1", "pypdf": "6.19.0"}


def candidate(test):
    goos = {"Darwin": "darwin", "Linux": "linux", "Windows": "windows"}[platform.system()]
    arch = {"x86_64": "amd64", "AMD64": "amd64", "arm64": "arm64", "aarch64": "arm64"}[platform.machine()]
    path = Path(os.environ.get("OMNIPUS_P8_DOCUMENTS_ROOT", str(ROOT / "build" / "components" / f"{goos}_{arch}" / "documents"))).resolve()
    test.assertTrue((path / "bin/python3").is_file(), f"BLOCKED: native documents Python missing at {path} — required by P8 T-PK-2")
    return path


class P8NativePackaging(unittest.TestCase):
    def test_T_PK_2_lock_pins_every_distribution_with_sha256(self):
        lock = ROOT / "scripts/office-pack/documents-requirements.lock"
        self.assertTrue(lock.is_file(), "BLOCKED: hashed documents lock not implemented — required by P8 §3.1 / T-PK-2")
        logical = lock.read_text().replace("\\\n", " ").splitlines()
        found = {}
        for line in logical:
            line = line.split("#", 1)[0].strip()
            if not line or line.startswith("--"):
                continue
            match = re.match(r"^([A-Za-z0-9_.-]+)==([^\s;]+)(.*)$", line)
            self.assertIsNotNone(match, f"every direct/transitive dependency must be exactly pinned: {line}")
            name, version, options = match.groups()
            hashes = re.findall(r"--hash=sha256:([0-9a-f]{64})(?=\s|$)", options)
            self.assertGreaterEqual(len(hashes), 1, f"unhashed distribution must not ship: {name}")
            key = re.sub(r"[-_.]+", "-", name).lower()
            self.assertNotIn(key, found, f"duplicate/ambiguous pin: {name}")
            found[key] = version
        for distribution, version in PINS.items():
            self.assertEqual(version, found.get(distribution), f"design §2 pin for {distribution}")

    def test_T_PK_2_bundle_manifest_fingerprints_all_payload_and_contains_font_and_licenses(self):
        root = candidate(self)
        manifest = json.loads((root / "manifest.json").read_text())
        for key, value in {"schema": 1, "component": "documents", "executable": "bin/python3", "trust": "packaged"}.items():
            self.assertEqual(value, manifest[key], key)
        self.assertTrue(manifest["version"], "component identifies the release version")
        payload = {}
        for path in root.rglob("*"):
            if path.is_symlink():
                self.assertTrue(path.resolve().is_relative_to(root), f"component symlink escapes: {path}")
            elif path.is_file() and path != root / "manifest.json":
                # A manifest cannot hash itself. Existing component manifests
                # fingerprint every regular payload file, not their own bytes.
                payload[path.relative_to(root).as_posix()] = hashlib.sha256(path.read_bytes()).hexdigest()
        self.assertEqual(payload, manifest["files"], "missing/unverified payload file")
        lines = "".join(f"{name} {payload[name]}\n" for name in sorted(payload))
        self.assertEqual(hashlib.sha256(lines.encode()).hexdigest(), manifest["file_list_sha256"])
        for executable in ("python", "python3"):
            path = root / "bin" / executable
            self.assertTrue(path.is_file(), f"missing bin/{executable}")
            self.assertTrue(path.resolve().is_relative_to(root), f"bin/{executable} must not point to host Python")
            self.assertTrue(os.access(path, os.X_OK), f"bin/{executable} is not executable")
        fonts = [p for p in (root / "fonts").rglob("*") if p.suffix.lower() in {".ttf", ".otf", ".ttc"}]
        self.assertGreaterEqual(len(fonts), 3, "one bundled family needs regular/bold/italic")
        licenses = [p for p in (root / "licenses").rglob("*") if p.is_file()]
        self.assertGreaterEqual(len(licenses), len(PINS) + 2, "at least five distributions, Python and font need license evidence; transitive licenses also required")
        for path in licenses:
            self.assertGreater(path.stat().st_size, 0, f"empty license: {path}")

    def test_T_PK_2_native_python_imports_exact_versions_and_generates_all_four_formats(self):
        root = candidate(self)
        smoke = r'''
import importlib.metadata as metadata, json, pathlib, sys
import docx, openpyxl, pptx, reportlab, pypdf
from reportlab.pdfbase import pdfmetrics
from reportlab.pdfbase.ttfonts import TTFont
from reportlab.pdfgen import canvas
out, root = map(pathlib.Path, sys.argv[1:])
d = docx.Document(); d.add_paragraph('P8 document'); d.save(out/'smoke.docx')
w = openpyxl.Workbook(); w.active['A1'] = 'P8 workbook'; w.save(out/'smoke.xlsx')
p = pptx.Presentation(); p.slides.add_slide(p.slide_layouts[6]); p.save(out/'smoke.pptx')
font = sorted(p for p in (root/'fonts').rglob('*') if p.suffix.lower() in {'.ttf', '.otf', '.ttc'})[0]
pdfmetrics.registerFont(TTFont('P8Bundled', str(font)))
c = canvas.Canvas(str(out/'smoke.pdf')); c.setFont('P8Bundled', 12); c.drawString(20, 40, 'P8 Unicode: zażółć'); c.save()
assert len(pypdf.PdfReader(out/'smoke.pdf').pages) == 1
print(json.dumps({'python': str(pathlib.Path(sys.executable).resolve()), 'versions': {name: metadata.version(name) for name in ['python-docx','openpyxl','python-pptx','reportlab','pypdf']}}))
'''
        with tempfile.TemporaryDirectory(prefix="p8-native-smoke-") as out:
            proc = subprocess.run([str(root / "bin/python3"), "-I", "-c", smoke, out, str(root)], cwd=ROOT, capture_output=True, text=True, timeout=90)
            self.assertEqual(0, proc.returncode, f"native smoke failed: {proc.stdout}\n{proc.stderr}")
            report = json.loads(proc.stdout)
            self.assertEqual(str((root / "bin/python3").resolve()), report["python"])
            self.assertEqual(PINS, report["versions"])
            folder = Path(out)
            self.assertEqual(["smoke.docx", "smoke.pdf", "smoke.pptx", "smoke.xlsx"], sorted(p.name for p in folder.iterdir()))
            for name, member in {"smoke.docx": "word/document.xml", "smoke.xlsx": "xl/workbook.xml", "smoke.pptx": "ppt/presentation.xml"}.items():
                with zipfile.ZipFile(folder / name) as archive:
                    self.assertIn(member, archive.namelist())
                    self.assertGreater(len(archive.read(member)), 0)
            self.assertTrue((folder / "smoke.pdf").read_bytes().startswith(b"%PDF-"))

    def test_T_PK_2_packaged_pip_rejects_unhashed_and_source_only_inputs_offline(self):
        root = candidate(self)
        # This is a pip toolchain control for the design's mandatory flags,
        # not evidence the production builder passes them (CI must verify that).
        with tempfile.TemporaryDirectory(prefix="p8-wheel-control-") as tmp:
            folder = Path(tmp)
            wheel = folder / "p8_fixture-0.0.1-py3-none-any.whl"
            with zipfile.ZipFile(wheel, "w") as archive:
                archive.writestr("p8_fixture/__init__.py", "")
                archive.writestr("p8_fixture-0.0.1.dist-info/METADATA", "Metadata-Version: 2.1\nName: p8-fixture\nVersion: 0.0.1\n")
                archive.writestr("p8_fixture-0.0.1.dist-info/WHEEL", "Wheel-Version: 1.0\nGenerator: P8 fixture\nRoot-Is-Purelib: true\nTag: py3-none-any\n")
                archive.writestr("p8_fixture-0.0.1.dist-info/RECORD", "")
            digest = hashlib.sha256(wheel.read_bytes()).hexdigest()
            lock = folder / "requirements.txt"
            common = [str(root / "bin/python3"), "-I", "-m", "pip", "download", "--disable-pip-version-check", "--no-deps", "--no-index", "--only-binary=:all:", "--require-hashes", "--find-links", str(folder), "--dest", str(folder / "download"), "-r", str(lock)]
            lock.write_text(f"p8-fixture==0.0.1 --hash=sha256:{digest}\n")
            positive = subprocess.run(common, cwd=ROOT, capture_output=True, text=True, timeout=30)
            self.assertEqual(0, positive.returncode, f"pip instrument must accept a hashed wheel: {positive.stdout}\n{positive.stderr}")
            (folder / "download" / wheel.name).unlink()
            lock.write_text("p8-fixture==0.0.1\n")
            unhashed = subprocess.run(common, cwd=ROOT, capture_output=True, text=True, timeout=30)
            self.assertNotEqual(0, unhashed.returncode)
            self.assertIn("hash", (unhashed.stdout + unhashed.stderr).lower())
            wheel.unlink()
            # An inert source-only candidate must not be built or executed.
            (folder / "p8_fixture-0.0.1.tar.gz").write_bytes(b"source-only-must-never-be-opened")
            lock.write_text(f"p8-fixture==0.0.1 --hash=sha256:{digest}\n")
            source = subprocess.run(common, cwd=ROOT, capture_output=True, text=True, timeout=30)
            self.assertNotEqual(0, source.returncode)
            self.assertIn("no matching distribution", (source.stdout + source.stderr).lower())


if __name__ == "__main__":
    unittest.main(verbosity=2)
