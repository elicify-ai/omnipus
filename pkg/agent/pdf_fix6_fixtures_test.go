package agent

// #1968 FIX6 fixtures: PDFs built from literals with byte-accurate xref
// tables. Hostile shapes use the exact overflowing integers the security
// re-review named (not merely large /Size values).

import (
	"bytes"
	"fmt"
	"strings"
)

func pdfFix6Assemble(bodies []string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offs := make([]int, len(bodies))
	for i, b := range bodies {
		offs[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, b)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(bodies)+1)
	for _, o := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(bodies)+1, xref)
	return buf.Bytes()
}

func pdfFix6Stream(dictExtra string, data []byte) string {
	return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), dictExtra, data)
}

// pdfFix6Doc builds a document with one page per content. Font F1 carries the
// ToUnicode program tu (when non-empty; otherwise no /ToUnicode), font F2 is a
// plain Helvetica. contentDict is added to every content stream dictionary.
func pdfFix6Doc(tu string, contents [][]byte, contentDict string) []byte {
	font1 := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	tuStream := "<< >>"
	if tu != "" {
		font1 = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /ToUnicode 4 0 R >>"
		tuStream = pdfFix6Stream("", []byte(tu))
	}
	bodies := append(make([]string, 0, 5+2*len(contents)), "", "", font1, tuStream, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	kids := make([]string, 0, len(contents))
	for i, c := range contents {
		pageNum := 6 + 2*i
		kids = append(kids, fmt.Sprintf("%d 0 R", pageNum))
		bodies = append(bodies,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R /F2 5 0 R >> >> /Contents %d 0 R >>", pageNum+1),
			pdfFix6Stream(contentDict, c))
	}
	bodies[0] = "<< /Type /Catalog /Pages 2 0 R >>"
	bodies[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(contents), strings.Join(kids, " "))
	return pdfFix6Assemble(bodies)
}

const pdfFix6CodespaceAll = "1 begincodespacerange <00> <FF> endcodespacerange\n"

// pdfFix6MapA maps code 'A' to repl (hex, UTF-16BE).
func pdfFix6MapA(replHex string) string {
	return pdfFix6CodespaceAll + "1 beginbfchar\n<41> <" + replHex + ">\nendbfchar\n"
}

func pdfFix6ThreePageControl() []byte {
	cs := make([][]byte, 0, 3)
	for i := 1; i <= 3; i++ {
		cs = append(cs, []byte(fmt.Sprintf("BT /F2 12 Tf 72 720 Td (PAGE %d text) Tj ET", i)))
	}
	return pdfFix6Doc("", cs, "")
}
