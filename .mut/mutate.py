"""Timing-check mutations for #2054 item 3. usage: python3 -I .mut/mutate.py <id>|list"""
import sys

FF = 'src/components/library/preview/xlsxFormulaFill.ts'
PR = 'src/components/library/preview/xlsxPrepare.ts'

M = {
    'F-noclamp': ('formula ranges are NOT clamped to the used range: SUM(B:B) / SUM(B1:I1048576) read the full 1,048,576-row space', [
        (FF, '    const lastRow = Math.min(ref.to.row, sheet.input.usedRows)\n', '    const lastRow = ref.to.row\n'),
    ]),
    'P-rectangle': ('prepare walks the full rectangle: every row is visited to column 16,384 (XFD), not only its present cells', [
        (PR, '    for (let ci = 0; ci < row.length; ci++) {\n      if (late()) return null\n',
             '    for (let ci = 0; ci < 16_384; ci++) {\n      if (late()) return null\n'),
    ]),
    'P-nocap': ('the blank cap is ignored: every blank in the rule is walked and added, and no blanks notice', [
        (PR, '          if (++blanks > MAX_COLOURED_BLANKS) {', '          if (++blanks > Number.MAX_SAFE_INTEGER) {'),
    ]),
    'P-nocap-keepnotice': ('the blank cap still raises the notice, but the walk does not stop: every blank is walked and added', [
        (PR, '      for (let r = a.r1; r <= Math.min(a.r2, usedRows) && !blanksLeftOut; r++) {',
             '      for (let r = a.r1; r <= Math.min(a.r2, usedRows); r++) {'),
        (PR, '          if (++blanks > MAX_COLOURED_BLANKS) {\n            blanksLeftOut = true\n            break\n          }\n',
             '          if (++blanks > MAX_COLOURED_BLANKS) blanksLeftOut = true\n'),
    ]),
}

if __name__ == '__main__':
    mid = sys.argv[1]
    if mid == 'list':
        print(' '.join(M)); sys.exit(0)
    desc, edits = M[mid]
    for path, old, new in edits:
        s = open(path, encoding='utf-8').read()
        if s.count(old) != 1:
            print(f'MUTATION-APPLY-FAILED {mid}: {path} has {s.count(old)} matches', flush=True); sys.exit(3)
        open(path, 'w', encoding='utf-8').write(s.replace(old, new))
    print(f'mutation {mid}: {desc}', flush=True)
