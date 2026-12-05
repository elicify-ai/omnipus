//go:build linux

package agent

// #1968 FIX6 (SEC2-1, SEC2-2, G2-1) at chat inspection: the same overflowing
// integers and unmetered-work shapes as the docextract probes, reaching the
// parser through chatPDF.inspect. Each probe is a disposable child process
// with an address-space ceiling, a start marker, a hard deadline and a
// TotalAlloc envelope; the child must also exit cleanly.

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type pdfFix6ChatKind struct {
	name     string
	mustStop bool // a complete text result is a missing meter
	control  bool
	want     []string
	deadline time.Duration
}

var pdfFix6ChatKinds = []pdfFix6ChatKind{
	{name: "control-three-pages", control: true, want: []string{"PAGE 1 text", "PAGE 2 text", "PAGE 3 text"}, deadline: 4 * time.Second},
	{name: "xref-table-overflow", deadline: 4 * time.Second},
	{name: "xref-stream-overflow", deadline: 4 * time.Second},
	{name: "cmap-bfchar-1<<62", deadline: 4 * time.Second},
	{name: "cmap-bfrange-1<<62", deadline: 4 * time.Second},
	{name: "cmap-bfrange-3n-wraps-to-2", deadline: 4 * time.Second},
	{name: "control-codespace", control: true, want: []string{strings.Repeat("A", 1024)}, deadline: 20 * time.Second},
	{name: "codespace-miss-1MiB", deadline: 8 * time.Second},
	{name: "control-filter-chain", control: true, want: []string{"hello"}, deadline: 20 * time.Second},
	{name: "filter-chain-whitespace", mustStop: true, deadline: 30 * time.Second},
}

func TestChatPDFFix6_HostileInspectionBounded(t *testing.T) {
	if spec := os.Getenv("PDF1968_FIX6_CHAT_CHILD"); spec != "" {
		pdfFix6ChatChild(t, spec)
		return
	}
	for _, k := range pdfFix6ChatKinds {
		t.Run(k.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fixture.pdf")
			if err := os.WriteFile(path, pdfFix6Fixture(t, k.name), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), k.deadline+10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChatPDFFix6_HostileInspectionBounded$", "-test.v", "-test.timeout="+(k.deadline+8*time.Second).String())
			cmd.Env = append(os.Environ(), "PDF1968_FIX6_CHAT_CHILD="+k.name+"|"+path, "GOTRACEBACK=none")
			out, err := cmd.CombinedOutput()
			if !bytes.Contains(out, []byte("PDF_FIX6_CHAT_STARTED")) {
				t.Fatalf("containment instrument never reached chat inspection: %v\n%s", err, pdfFix6Tail(out))
			}
			if err != nil {
				t.Fatalf("%s: chat inspection must end promptly with a notice or bounded text (child failed: %v)\n%s", k.name, err, pdfFix6Tail(out))
			}
		})
	}
}

// pdfFix6Tail keeps the head (the failure's own message) and the tail of child output.
func pdfFix6Tail(b []byte) string {
	if len(b) > 3000 {
		return string(b[:1500]) + "\n...\n" + string(b[len(b)-1500:])
	}
	return string(b)
}

func pdfFix6ChatChild(t *testing.T, spec string) {
	t.Helper()
	name, path, _ := strings.Cut(spec, "|")
	var kind pdfFix6ChatKind
	for _, k := range pdfFix6ChatKinds {
		if k.name == name {
			kind = k
		}
	}
	if kind.name == "" {
		t.Fatalf("unknown kind %q", name)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var limit unix.Rlimit
	if err = unix.Getrlimit(unix.RLIMIT_AS, &limit); err != nil {
		t.Fatal(err)
	}
	stat, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := strconv.ParseUint(strings.Fields(string(stat))[0], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	limit.Cur = min(limit.Cur, pages*uint64(os.Getpagesize())+uint64(2<<30))
	if err = unix.Setrlimit(unix.RLIMIT_AS, &limit); err != nil {
		t.Fatal(err)
	}
	c := &chatPDF{name: "fixture.pdf"}
	dataURL := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data)
	t.Log("PDF_FIX6_CHAT_STARTED", kind.name)
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	done := make(chan struct{})
	go func() { c.inspect(dataURL); close(done) }()
	select {
	case <-done:
		var after runtime.MemStats
		runtime.ReadMemStats(&after)
		// TotalAlloc counts churn, not retention: decoding up to the 1<<29
		// work budget legitimately cycles about that many bytes through the
		// filter readers, so a budget-bound kind gets the budget plus slack.
		ceiling := uint64(256 << 20)
		if kind.mustStop {
			ceiling = 1<<29 + 32<<20
		}
		if alloc := after.TotalAlloc - before.TotalAlloc; alloc > ceiling {
			t.Fatalf("%s: chat inspection allocated %d bytes, above the %d-byte envelope", kind.name, alloc, ceiling)
		}
		if strings.TrimSpace(c.injection) == "" {
			t.Fatal("FR-13: chat inspection silently omitted the PDF")
		}
		if len(c.injection) > 25<<20 {
			t.Fatalf("unbounded injection: %d", len(c.injection))
		}
		switch {
		case kind.control:
			if !c.hasText || strings.Contains(c.injection, "[truncated]") {
				t.Fatalf("control %s must show complete text: hasText=%t injection=%.120q", kind.name, c.hasText, c.injection)
			}
			at := 0
			for _, want := range kind.want {
				i := strings.Index(c.injection[at:], want)
				if i < 0 {
					t.Fatalf("control %s lost %.30q (in order): %.120q", kind.name, want, c.injection)
				}
				at += i + len(want)
			}
		case kind.mustStop:
			if c.hasText {
				t.Fatalf("%s: work beyond the parser budget must not be presented as extracted text: %.120q", kind.name, c.injection)
			}
		}
	case <-time.After(kind.deadline):
		t.Fatalf("%s: chat inspection did not stop within %s", kind.name, kind.deadline)
	}
}

// FIX6 fixture builders used only by this Linux-gated test live here, not in
// pdf_fix6_fixtures_test.go: outside linux that test is build-excluded and the
// unused pass would flag these as unreachable (issue #2108).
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
