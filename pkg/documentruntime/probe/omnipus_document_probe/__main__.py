import argparse, hashlib, importlib, importlib.metadata, json, os, pathlib, shutil, subprocess, sys, tempfile, zipfile

FORMATS=("docx","xlsx","pptx","pdf")
IMPORTS={"docx":"docx","xlsx":"openpyxl","pptx":"pptx","pdf":"reportlab"}
DISTS={"docx":"python-docx","xlsx":"openpyxl","pptx":"python-pptx","pdf":"reportlab"}

def result(name, ok, detail): return {"format":name,"ok":ok,"detail":detail}
def fail(component, detail): print(json.dumps({"ok":False,"component":component,"detail":detail},ensure_ascii=False)); return 1

def check_version(actual, constraint):
    if not constraint: return True
    return actual == constraint.removeprefix("==")

def validate_asset(prefix, item):
    path=(prefix/item["path"]).resolve()
    if prefix not in path.parents: raise ValueError("asset escapes prefix")
    return hashlib.sha256(path.read_bytes()).hexdigest()==item["sha256"]

def generate(fmt, out):
    if fmt=="docx":
        from docx import Document
        d=Document(); d.add_heading("Résumé 東京",0); d.add_paragraph("Page one"); d.add_page_break(); d.add_paragraph("Page two"); d.save(out)
    elif fmt=="xlsx":
        from openpyxl import Workbook, load_workbook
        w=Workbook(); w.active["A1"]="Résumé 東京"; w.create_sheet("Deux")["A1"]="second"; w.save(out); load_workbook(out,read_only=True).close()
    elif fmt=="pptx":
        from pptx import Presentation
        p=Presentation(); s=p.slides.add_slide(p.slide_layouts[1]); s.shapes.title.text="Résumé 東京"; p.slides.add_slide(p.slide_layouts[6]); p.save(out)
    else:
        from reportlab.pdfgen.canvas import Canvas
        c=Canvas(str(out)); c.drawString(72,720,"Resume Tokyo"); c.showPage(); c.drawString(72,720,"Page two"); c.save()

def validate(fmt,path):
    data=path.read_bytes()
    if fmt=="pdf":
        from pypdf import PdfReader
        return data.startswith(b"%PDF-") and len(PdfReader(str(path)).pages)>=2
    with zipfile.ZipFile(path) as z:
        names=set(z.namelist())
        required={"docx":"word/document.xml","xlsx":"xl/workbook.xml","pptx":"ppt/presentation.xml"}[fmt]
        return required in names and z.testzip() is None

def python_identity_problem(manifest, prefix):
    """Packaged trust (P8 SEC-P8-6): the running interpreter must be exactly the
    manifest's verified interpreter, inside the recorded component root. Root
    membership alone is not identity. Otherwise the managed-prefix rule holds."""
    running=pathlib.Path(sys.executable).resolve()
    if manifest.get("python_trust")=="packaged":
        root=manifest.get("python_root",""); named=manifest.get("python","")
        if not root or not named: return "packaged interpreter identity is incomplete in the manifest"
        root=pathlib.Path(root).resolve()
        if running!=pathlib.Path(named).resolve(): return f"interpreter {running} is not the packaged interpreter {named}"
        if root not in running.parents: return f"interpreter {running} resolves outside the packaged root {root}"
        return ""
    if prefix not in running.parents: return "interpreter resolves outside versioned prefix"
    return ""

def check_node(named, prefix):
    """An empty manifest node means none is shipped or required (Q1=A); a
    named node must exist and resolve inside the versioned prefix."""
    if not named: return ""
    node=pathlib.Path(named)
    if not node.is_file(): return f"missing {node}"
    try:
        node_path=subprocess.run([str(node),"-p","process.execPath"],check=True,capture_output=True,text=True,timeout=60).stdout.strip()
        if prefix not in pathlib.Path(node_path).resolve().parents: return "runtime resolves outside versioned prefix"
    except Exception as e: return str(e)
    return ""

def installed_manifest_path():
    """The manifest of the prefix this probe is installed in (P8 H1 ruling D):
    <prefix>/lib/python/omnipus_document_probe/__main__.py -> <prefix>/manifest.json.
    No caller selects a manifest; a copy outside that layout has none."""
    here=pathlib.Path(__file__).resolve()
    package,python_dir,lib=here.parents[0],here.parents[1],here.parents[2]
    if (package.name,python_dir.name,lib.name)!=("omnipus_document_probe","python","lib"):
        return None,f"probe is not installed under <prefix>/lib/python/omnipus_document_probe: {package}"
    return here.parents[3]/"manifest.json",""

def main():
    ap=argparse.ArgumentParser(); ap.add_argument("--format",choices=("all",)+FORMATS,default="all"); ns=ap.parse_args()
    manifest_path,problem=installed_manifest_path()
    if problem: return fail("manifest",problem)
    prefix=manifest_path.parent
    try: manifest=json.loads(manifest_path.read_text())
    except Exception as e: return fail("manifest",str(e))
    if manifest.get("revision") != prefix.name: return fail("manifest","revision/prefix mismatch")
    platform_name="windows" if sys.platform.startswith("win") else "darwin" if sys.platform=="darwin" else "linux" if sys.platform.startswith("linux") else sys.platform
    if platform_name not in manifest.get("platforms",[]): return fail("platform",f"unsupported {platform_name}")
    identity=python_identity_problem(manifest,prefix)
    if identity: return fail("python",identity)
    for req in manifest.get("python_requirements",[]):
        try: importlib.import_module(req["import"]); actual=importlib.metadata.version(req.get("distribution",req["import"]))
        except Exception as e: return fail(req.get("import","python"),str(e))
        if not check_version(actual,req.get("version","")): return fail(req["import"],f"version {actual} does not satisfy {req['version']}")
    node_problem=check_node(manifest.get("node",""),prefix)
    if node_problem: return fail("node",node_problem)
    for asset in manifest.get("assets",[]):
        try:
            if not validate_asset(prefix,asset): return fail(asset["path"],"checksum mismatch")
        except Exception as e: return fail(asset.get("path","asset"),str(e))
    requested=FORMATS if ns.format=="all" else (ns.format,); results=[]
    with tempfile.TemporaryDirectory(prefix="omnipus-document-probe-",dir=os.getcwd()) as td:
        for fmt in requested:
            try:
                out=pathlib.Path(td)/("probe."+fmt); generate(fmt,out); ok=validate(fmt,out); results.append(result(fmt,ok,"generated and independently validated" if ok else "validation failed"))
            except Exception as e: results.append(result(fmt,False,str(e)))
    ok=all(r["ok"] for r in results); print(json.dumps({"ok":ok,"results":results},ensure_ascii=False)); return 0 if ok else 1

if __name__=="__main__": raise SystemExit(main())
