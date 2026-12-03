"""Builds the Excel preview fixtures for Office preview redesign #2054 (part X).

Run with a Python that has openpyxl, pillow and msoffcrypto-tool:

    python make_xlsx_fixtures.py <out-dir>

Every file is deterministic except the encrypted one (the cipher salt is random).
What each file holds, cell by cell, is listed in fixtures.json, written next to them.
"""

import io
import json
import re
import sys
import zipfile
from pathlib import Path

import openpyxl
from openpyxl.chart import BarChart, LineChart, Reference
from openpyxl.drawing.image import Image as XlImage
from openpyxl.formatting.rule import (
    CellIsRule,
    ColorScale,
    ColorScaleRule,
    DataBarRule,
    FormatObject,
    IconSetRule,
    Rule,
)
from openpyxl.styles import Font, PatternFill
from openpyxl.styles.colors import Color
from openpyxl.styles.differential import DifferentialStyle
from openpyxl.workbook.defined_name import DefinedName

OUT = Path(sys.argv[1] if len(sys.argv) > 1 else ".")
OUT.mkdir(parents=True, exist_ok=True)
# The manifest note. It lives here, not in fixtures.json, so regenerating keeps it.
README = (
    "Manifest for the XLSX preview fixtures (Office preview redesign #2054, part X), written "
    "by make_xlsx_fixtures.py from the README constant at its top: edit the note there, not "
    "here. It records what each workbook holds, cell by cell. It pins no checksums, and no "
    "test reads this file: the tests restate the values they need in their "
    "own comments. Workbooks present in this folder are committed; entries whose kind starts "
    "with 'generated on demand' are not stored. Build those with make_xlsx_fixtures.py (needs "
    "openpyxl, pillow, msoffcrypto-tool); big-60k.xlsx is built only with --big. The "
    "60,000-row check (xlsxPrepare.test.ts) does not use big-60k.xlsx: it builds its workbook "
    "in-process with xlsxTestBytes.ts (sparseRuleSpec). encrypted.xlsx differs on every run "
    "(random cipher salt)."
)
MANIFEST: dict = {"_readme": README}

# Fixed document times so the zips are byte-stable between runs.
import datetime as _dt

_FIXED = _dt.datetime(2026, 12, 3, 12, 0, 0)


def save(wb: openpyxl.Workbook, name: str) -> bytes:
    wb.properties.created = _FIXED
    wb.properties.modified = _FIXED
    buf = io.BytesIO()
    wb.save(buf)
    data = buf.getvalue()
    return data


def rewrite_zip(data: bytes, edits: dict) -> bytes:
    """Return a copy of the zip with some entries' text rewritten by callables."""
    src = zipfile.ZipFile(io.BytesIO(data))
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as dst:
        for info in src.infolist():
            body = src.read(info.filename)
            if info.filename in edits:
                body = edits[info.filename](body.decode("utf-8")).encode("utf-8")
            zi = zipfile.ZipInfo(info.filename, date_time=(2026, 12, 3, 12, 0, 0))
            zi.compress_type = zipfile.ZIP_DEFLATED
            dst.writestr(zi, body)
    return out.getvalue()


def write(name: str, data: bytes, about: dict) -> None:
    (OUT / name).write_bytes(data)
    MANIFEST[name] = about


# ---------------------------------------------------------------- agent-formulas
# An agent-written workbook: formulas only, no stored results (openpyxl writes <v/>).
wb = openpyxl.Workbook()
ws = wb.active
ws.title = "Sales"
ws.append(["Region", "Q1", "Q2", "Q3", "Q4", "Total"])
rows = [
    ("North", 10, 20, 30, 40),
    ("South", 5, 15, 25, 35),
    ("East", 1, 2, 3, 4),
    ("West", 7, 8, 9, 10),
    ("Central", 2, 4, 6, 8),
    ("Online", 100, 200, 300, 400),
    ("Retail", 3, 3, 3, 3),
    ("Export", 50, 0, 50, 0),
    ("Other", 1, 1, 1, 1),
]
for i, (region, *q) in enumerate(rows, start=2):
    ws.append([region, *q, f"=SUM(B{i}:E{i})"])
ws["A11"] = "Total"
for col in "BCDEF":
    ws[f"{col}11"] = f"=SUM({col}2:{col}10)"
# Chain: H2 = B2*2, I2 = H2+1 (I2 needs H2 first).
ws["H1"] = "Chain"
ws["H2"] = "=B2*2"
ws["I2"] = "=H2+1"
# Cycle: H4 = I4, I4 = H4.
ws["H4"] = "=I4"
ws["I4"] = "=H4"
# Unsupported function, external reference, fetch-capable function.
ws["H6"] = "=XLOOKUP(\"North\",A2:A10,F2:F10)"
ws["H7"] = "=[1]Sheet1!A1"
ws["H8"] = "=WEBSERVICE(\"https://attacker.example/x\")"
# Whole-column range bounded by the used range.
ws["H10"] = "=SUM(B:B)"
# Volatile functions.
ws["H12"] = "=NOW()"
ws["H13"] = "=TODAY()"
ws["H14"] = "=RAND()"
# Cross-sheet reference and a defined name.
ws["H16"] = "='Other Data'!B2*2"
ws["H17"] = "=F11*TaxRate"
# A parse error in one cell does not stop the file.
ws["H18"] = "=SUM(B2:"
# Text and logic.
ws["H19"] = "=IF(F11>1000,\"big\",\"small\")"
ws["H20"] = "=CONCATENATE(A2,\"-\",A3)"
other = wb.create_sheet("Other Data")
other["A1"] = "Rate"
other["B2"] = 21
wb.defined_names["TaxRate"] = DefinedName("TaxRate", attr_text="'Other Data'!$B$2")
sum_q = [sum(r[c] for r in rows) for c in range(1, 5)]
totals = [sum(r[1:]) for r in rows]
write(
    "agent-formulas.xlsx",
    save(wb, "agent-formulas.xlsx"),
    {
        "kind": "agent-written, no stored results",
        "sheets": ["Sales", "Other Data"],
        "expect": {
            "Sales!F2": totals[0],
            "Sales!F10": totals[8],
            "Sales!B11": sum_q[0],
            "Sales!C11": sum_q[1],
            "Sales!D11": sum_q[2],
            "Sales!E11": sum_q[3],
            "Sales!F11": sum(totals),
            "Sales!H2": 20,
            "Sales!I2": 21,
            "Sales!H10": sum_q[0] * 2,  # B:B includes the B11 total itself
            "Sales!H16": 42,
            "Sales!H17": sum(totals) * 21,
            "Sales!H19": "big" if sum(totals) > 1000 else "small",
            "Sales!H20": "North-South",
        },
        "formulaText": {
            "Sales!H4": "=I4",
            "Sales!I4": "=H4",
            "Sales!H6": "=XLOOKUP(\"North\",A2:A10,F2:F10)",
            "Sales!H7": "=[1]Sheet1!A1",
            "Sales!H8": "=WEBSERVICE(\"https://attacker.example/x\")",
            "Sales!H18": "=SUM(B2:",
        },
        "volatile": ["Sales!H12", "Sales!H13", "Sales!H14"],
    },
)

# ---------------------------------------------------------------- stored-results
# Same shape, but every formula carries a stored result, as Excel saves it. F11's
# stored result is deliberately not the sum (999), so a test can prove nothing was
# recalculated. Column G uses an Excel shared formula (t="shared") with stored
# results; column J uses a shared formula WITHOUT stored results.
wb = openpyxl.Workbook()
ws = wb.active
ws.title = "Sales"
ws.append(["Region", "Q1", "Q2", "Q3", "Q4", "Total", "Double", "", "", "Triple"])
for i, (region, *q) in enumerate(rows, start=2):
    ws.append([region, *q, f"=SUM(B{i}:E{i})"])
ws["A11"] = "Total"
ws["F11"] = "=SUM(F2:F10)"
ws["K2"] = "=TODAY()"
data = save(wb, "stored-results.xlsx")


def add_stored(xml: str) -> str:
    # openpyxl writes an empty result as <v></v> (3.1.5) or <v /> (older); use one form.
    xml = xml.replace("<v></v>", "<v />")
    # Stored result for each F-row total (correct) and F11 (deliberately wrong).
    for i, t in enumerate(totals, start=2):
        xml = xml.replace(f'<c r="F{i}"><f>SUM(B{i}:E{i})</f><v /></c>', f'<c r="F{i}"><f>SUM(B{i}:E{i})</f><v>{t}</v></c>')
    xml = xml.replace('<c r="F11"><f>SUM(F2:F10)</f><v /></c>', '<c r="F11"><f>SUM(F2:F10)</f><v>999</v></c>')
    # A volatile function with a stored result keeps that result.
    today = '<c r="K2"><f>TODAY()</f><v /></c>'
    assert today in xml
    xml = xml.replace(today, "")
    # Shared formulas: G2:G10 = B*2 with stored results; J2:J10 = B*3 without.
    def shared(row: int) -> str:
        b = rows[row - 2][1]
        g = (
            f'<c r="G{row}"><f t="shared" ref="G2:G10" si="0">B2*2</f><v>{b * 2}</v></c>'
            if row == 2
            else f'<c r="G{row}"><f t="shared" si="0" /><v>{b * 2}</v></c>'
        )
        j = (
            f'<c r="J{row}"><f t="shared" ref="J2:J10" si="1">B2*3</f><v /></c>'
            if row == 2
            else f'<c r="J{row}"><f t="shared" si="1" /><v /></c>'
        )
        return g + j

    def per_row(m: re.Match) -> str:
        row = int(m.group(1))
        body = m.group(2)
        if 2 <= row <= 10:
            body = body + shared(row)
        if row == 2:
            body = body + '<c r="K2"><f>TODAY()</f><v>46000</v></c>'
        return f'<row r="{row}">{body}</row>'

    xml = re.sub(r'<row r="(\d+)">(.*?)</row>', per_row, xml)
    return xml


write(
    "stored-results.xlsx",
    rewrite_zip(data, {"xl/worksheets/sheet1.xml": add_stored}),
    {
        "kind": "generated on demand by make_xlsx_fixtures.py (not stored in the repo): formulas with stored results (Excel-saved shape), plus shared formulas",
        "stored": {f"Sales!F{i}": t for i, t in enumerate(totals, start=2)} | {"Sales!F11": 999, "Sales!K2": 46000},
        "sharedStored": {f"Sales!G{i}": rows[i - 2][1] * 2 for i in range(2, 11)},
        "sharedNoStoredExpect": {f"Sales!J{i}": rows[i - 2][1] * 3 for i in range(2, 11)},
    },
)

# ---------------------------------------------------------------- colour-rules
wb = openpyxl.Workbook()
ws = wb.active
ws.title = "Scores"
values = [0, 25, 50, 75, 100]
for i, v in enumerate(values, start=1):
    ws[f"A{i}"] = v  # 3-colour scale, rgb stops
    ws[f"B{i}"] = v  # 2-colour scale, theme colours with tint
    ws[f"C{i}"] = v  # cellIs rules
    ws[f"E{i}"] = v  # data bar (not drawn)
    ws[f"F{i}"] = v  # icon set (not drawn)
    ws[f"G{i}"] = v  # top10 (not drawn)
ws["A6"] = "n/a"  # non-numeric inside the scale range
ws["D1"] = "=SUM(A1:A5)"  # formula feeding a rule (250, no stored result)
ws["D2"] = 10
ws.conditional_formatting.add(
    "A1:A6",
    ColorScaleRule(
        start_type="min", start_color="FFF8696B",
        mid_type="percentile", mid_value=50, mid_color="FFFFEB84",
        end_type="max", end_color="FF63BE7B",
    ),
)
ws.conditional_formatting.add(
    "B1:B5",
    Rule(
        type="colorScale",
        colorScale=ColorScale(
            cfvo=[FormatObject(type="num", val=0), FormatObject(type="num", val=100)],
            color=[Color(theme=4, tint=0.7999816888943144), Color(indexed=10)],
        ),
    ),
)
red_fill = PatternFill(start_color="FFFFC7CE", end_color="FFFFC7CE", fill_type="solid")
green_fill = PatternFill(start_color="FFC6EFCE", end_color="FFC6EFCE", fill_type="solid")
amber_fill = PatternFill(start_color="FFFFEB9C", end_color="FFFFEB9C", fill_type="solid")
# Priority 1 (added first): >= 75 green, stopIfTrue. Priority 2: > 50 amber. Priority 3: < 25 red with dark-red font.
ws.conditional_formatting.add("C1:C5", CellIsRule(operator="greaterThanOrEqual", formula=["75"], fill=green_fill, stopIfTrue=True))
ws.conditional_formatting.add("C1:C5", CellIsRule(operator="greaterThan", formula=["50"], fill=amber_fill))
ws.conditional_formatting.add("C1:C5", CellIsRule(operator="lessThan", formula=["25"], fill=red_fill, font=Font(color="FF9C0006")))
# A cellIs rule comparing a calculated formula cell against another cell.
ws.conditional_formatting.add("D1", CellIsRule(operator="greaterThan", formula=["$D$2"], fill=green_fill))
ws.conditional_formatting.add("E1:E5", DataBarRule(start_type="min", end_type="max", color="FF638EC6"))
ws.conditional_formatting.add("F1:F5", IconSetRule("3Arrows", "percent", [0, 33, 67]))
ws.conditional_formatting.add("G1:G5", Rule(type="top10", rank=2, dxf=DifferentialStyle(fill=red_fill)))
write(
    "colour-rules.xlsx",
    save(wb, "colour-rules.xlsx"),
    {
        "kind": "conditional formatting: colour scales, cellIs, and kinds that are not drawn",
        "colourScale3": {"range": "Scores!A1:A6", "min": "F8696B", "mid": "FFEB84", "max": "63BE7B", "nonNumeric": "Scores!A6"},
        "colourScale2": {"range": "Scores!B1:B5", "from": {"theme": 4, "tint": 0.7999816888943144}, "to": {"indexed": 10}},
        "cellIs": {
            "Scores!C1": {"fill": "FFC7CE", "font": "9C0006"},
            "Scores!C2": None,
            "Scores!C3": None,
            "Scores!C4": {"fill": "C6EFCE"},
            "Scores!C5": {"fill": "C6EFCE"},
            "Scores!D1": {"fill": "C6EFCE"},
        },
        "notDrawn": ["Scores!E1:E5 dataBar", "Scores!F1:F5 iconSet", "Scores!G1:G5 top10"],
    },
)

# ---------------------------------------------------------------- charts
wb = openpyxl.Workbook()
ws = wb.active
ws.title = "Sales"
ws.append(["Month", "Units"])
for m, u in [("Jan", 10), ("Feb", 30), ("Mar", 20)]:
    ws.append([m, u])
chart = BarChart()
chart.add_data(Reference(ws, min_col=2, min_row=1, max_row=4), titles_from_data=True)
ws.add_chart(chart, "D2")
costs = wb.create_sheet("Costs")
costs.append(["Month", "Cost"])
for m, c in [("Jan", 5), ("Feb", 6), ("Mar", 7)]:
    costs.append([m, c])
c1 = LineChart()
c1.add_data(Reference(costs, min_col=2, min_row=1, max_row=4), titles_from_data=True)
costs.add_chart(c1, "D2")
c2 = BarChart()
c2.add_data(Reference(costs, min_col=2, min_row=1, max_row=4), titles_from_data=True)
costs.add_chart(c2, "D20")
pics = wb.create_sheet("Pictures")
pics["A1"] = "A picture, not a chart"
from PIL import Image as PILImage

img_buf = io.BytesIO()
PILImage.new("RGB", (4, 4), (200, 30, 30)).save(img_buf, format="PNG")
img_buf.seek(0)
pics.add_image(XlImage(img_buf), "B2")
plain = wb.create_sheet("Plain")
plain["A1"] = "No drawing here"
write(
    "charts.xlsx",
    save(wb, "charts.xlsx"),
    {
        "kind": "charts on two sheets, a picture-only sheet, a plain sheet",
        "charts": {"Sales": {"count": 1, "anchors": ["D2"]}, "Costs": {"count": 2, "anchors": ["D2", "D20"]}},
        "noCharts": ["Pictures", "Plain"],
    },
)

# ---------------------------------------------------------------- data loss
# A workbook the reader opens but loses data from: cell A3 is rewritten to
# point at shared string 99, which does not exist (openpyxl writes text as
# inline strings, so the file has no shared-string table at all).
# javascript-excel reports INVALID_SHARED_STRING, a data-loss warning, and
# the cell reads as empty; the preview still shows the workbook, with the
# data-loss line first in its notice (Chief Architect ruling 4.2).
def build_data_loss() -> bytes:
    wb = openpyxl.Workbook()
    ws = wb.active
    ws.title = "Sheet1"
    ws.append(["Region", "Q1"])
    ws.append(["North", 10])
    ws.append(["South", 5])
    ws["C1"] = "=SUM(B2:B3)"
    data = save(wb, "data-loss.xlsx")

    def break_cell(xml: str) -> str:
        out, n = re.subn(r'<c r="A3" t="inlineStr"><is><t>South</t></is></c>', '<c r="A3" t="s"><v>99</v></c>', xml)
        if n != 1:
            raise SystemExit("data-loss.xlsx: cell A3 not written as expected")
        return out

    return rewrite_zip(data, {"xl/worksheets/sheet1.xml": break_cell})


write(
    "data-loss.xlsx",
    build_data_loss(),
    {
        "kind": "reader loses data: Sheet1!A3 points at shared string 99, which does not exist (INVALID_SHARED_STRING)",
        "dataLoss": {"code": "INVALID_SHARED_STRING", "cell": "Sheet1!A3", "noticeWords": "text"},
    },
)

# ---------------------------------------------------------------- broken inputs
write("empty.xlsx", b"", {"kind": "0 bytes"})
good = (OUT / "agent-formulas.xlsx").read_bytes()
write("truncated.xlsx", good[: len(good) // 2], {"kind": "zip cut in half"})
write("not-a-zip.xlsx", b"Region,Q1\nNorth,10\n", {"kind": "CSV text renamed to .xlsx"})

try:
    import msoffcrypto  # noqa: F401
    from msoffcrypto.format.ooxml import OOXMLFile

    enc = io.BytesIO()
    OOXMLFile(io.BytesIO(good)).encrypt("secret", enc)  # gitleaks:allow (fixture password, not a credential)
    write("encrypted.xlsx", enc.getvalue(), {"kind": "password-protected (password 'secret')"})
except Exception as exc:  # report, never hide
    print(f"encrypted.xlsx not built: {exc!r}", file=sys.stderr)
    sys.exit(1)

# ---------------------------------------------------------------- big (not committed)
if "--big" in sys.argv:
    wb = openpyxl.Workbook(write_only=True)
    ws = wb.create_sheet("Big")
    ws.append(["n", "double", "running"])
    for r in range(2, 60_002):
        ws.append([r, f"=A{r}*2", f"=SUM($A$2:A{r})" if r < 2000 else f"=B{r}+1"])
    write("big-60k.xlsx", save(wb, "big-60k.xlsx"), {"kind": "generated on demand by make_xlsx_fixtures.py --big (not stored in the repo): 60,000 rows of formulas, no stored results"})

(OUT / "fixtures.json").write_text(json.dumps(MANIFEST, indent=2, sort_keys=True) + "\n")
print("wrote", sorted(MANIFEST))
