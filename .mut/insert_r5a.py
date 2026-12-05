import pathlib
root = pathlib.Path(__file__).resolve().parent.parent
p = root / 'src/components/library/mark-ask/markAskWorkspace.test.ts'
s = p.read_text()
imp = "import { useConnectionStore } from '@/store/connection'\n"
assert s.count(imp) == 1
s = s.replace(imp, imp + "import { useUiStore } from '@/store/ui'\nimport { ASKS_IN_TWO_WORKSPACES_TEXT } from '@/lib/asserted-workspace-refusal'\n")
anchor = "  // ── Hole c2 (mutation run r4-2054-mut-c2.log)"
assert s.count(anchor) == 1
rows = (root / '.mut/rows-r5a.ts.txt').read_text()
s = s.replace(anchor, rows + anchor)
p.write_text(s)
print('ok')
