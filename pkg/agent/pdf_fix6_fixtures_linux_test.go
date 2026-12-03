//go:build linux

package agent

// #1968 FIX6 hostile resource fixtures, used only by the Linux resource test
// (pdf_fix6_resources_linux_test.go). They carry its build tag so a non-Linux
// build does not compile them as unused code.

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"fmt"
	"strings"
	"testing"
)

// pdfFix6Identity maps every code to the same code point.
const pdfFix6Identity = pdfFix6CodespaceAll + "1 beginbfrange\n<00> <FF> <0000>\nendbfrange\n"

// pdfFix6XrefTableOverflow: one xref subsection starting at MaxInt64 with one
// syntactically valid entry (start+count wraps negative in int64).
func pdfFix6XrefTableOverflow() []byte {
	head := "%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"
	return []byte(head + fmt.Sprintf("xref\n9223372036854775807 1\n0000000009 00000 n \ntrailer\n<< /Size 3 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(head)))
}

// pdfFix6XrefStreamOverflow: /Size 2, /Index [MaxInt64 1], ordinary /W and one
// complete 3-byte row.
func pdfFix6XrefStreamOverflow() []byte {
	head := "%PDF-1.5\n"
	return []byte(fmt.Sprintf("%s1 0 obj\n<< /Type /XRef /Size 2 /Index [9223372036854775807 1] /W [1 1 1] /Length 3 /Root 2 0 R >>\nstream\n\x01\x09\x00\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", head, len(head)))
}

// pdfFix6CmapOverflow: a ToUnicode program whose count is hostile, with no
// pairs on the operand stack. program is the cmap text after the codespace.
func pdfFix6CmapOverflow(program string) []byte {
	return pdfFix6Doc(pdfFix6CodespaceAll+program, [][]byte{[]byte("BT /F1 12 Tf (AAAA) Tj ET")}, "")
}

func pdfFix6CodespaceTU(misses int, hit bool) string {
	var b strings.Builder
	n := misses
	if hit {
		n++
	}
	fmt.Fprintf(&b, "%d begincodespacerange\n", n)
	for i := 0; i < misses; i++ {
		b.WriteString("<01> <01>\n")
	}
	if hit {
		b.WriteString("<41> <41>\n")
	}
	b.WriteString("endcodespacerange\n1 beginbfchar\n<41> <0041>\nendbfchar\n")
	return b.String()
}

// pdfFix6A85Chain is a content stream for /Filter [/FlateDecode /ASCII85Decode]:
// inflating yields lead whitespace bytes then the ASCII85 text of body.
func pdfFix6A85Chain(t *testing.T, lead int, body string) []byte {
	t.Helper()
	var z bytes.Buffer
	w, err := zlib.NewWriterLevel(&z, zlib.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte{' '}, 1<<20)
	for left := lead; left > 0; {
		n := min(left, len(chunk))
		if _, err := w.Write(chunk[:n]); err != nil {
			t.Fatal(err)
		}
		left -= n
	}
	enc := make([]byte, ascii85.MaxEncodedLen(len(body)))
	enc = enc[:ascii85.Encode(enc, []byte(body))]
	if _, err := w.Write(enc); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return z.Bytes()
}

// pdfFix6Fixture returns the PDF for a named resource kind. Kinds prefixed
// "control-" are valid documents next to the hostile ones.
func pdfFix6Fixture(t *testing.T, kind string) []byte {
	t.Helper()
	switch kind {
	case "control-three-pages":
		return pdfFix6ThreePageControl()
	case "xref-table-overflow":
		return pdfFix6XrefTableOverflow()
	case "xref-stream-overflow":
		return pdfFix6XrefStreamOverflow()
	case "cmap-bfchar-1<<62":
		return pdfFix6CmapOverflow("4611686018427387904 beginbfchar\nendbfchar\n")
	case "cmap-bfrange-1<<62":
		return pdfFix6CmapOverflow("4611686018427387904 beginbfrange\nendbfrange\n")
	case "cmap-bfrange-3n-wraps-to-2":
		// 3 * 6148914691236517206 = 2^64 + 2: the product wraps to 2, which
		// an overflowing admission check compares as "fits two operands".
		return pdfFix6CmapOverflow("6148914691236517206 beginbfrange\n<41> <42>\nendbfrange\n")
	case "control-codespace":
		return pdfFix6Doc(pdfFix6CodespaceTU(30000, true), [][]byte{[]byte("BT /F1 12 Tf (" + strings.Repeat("A", 1024) + ") Tj ET")}, "")
	case "codespace-miss-1MiB":
		return pdfFix6Doc(pdfFix6CodespaceTU(30000, false), [][]byte{[]byte("BT /F1 12 Tf (" + strings.Repeat("A", 1<<20) + ") Tj ET")}, "")
	case "control-filter-chain":
		return pdfFix6Doc(pdfFix6Identity, [][]byte{pdfFix6A85Chain(t, 1<<20, "BT /F1 12 Tf (hello) Tj ET")}, "/Filter [/FlateDecode /ASCII85Decode]")
	case "filter-chain-whitespace":
		// Inflates to pdfWorkBudget + 64 MiB of spaces (over the work budget)
		// and decodes to nothing: the final output is empty.
		return pdfFix6Doc(pdfFix6Identity, [][]byte{pdfFix6A85Chain(t, (1<<29)+64<<20, "BT /F1 12 Tf (hello) Tj ET")}, "/Filter [/FlateDecode /ASCII85Decode]")
	}
	t.Fatalf("unknown fix6 fixture %q", kind)
	return nil
}
