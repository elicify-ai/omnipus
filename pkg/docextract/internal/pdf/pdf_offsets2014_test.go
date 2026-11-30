package pdf

// Issue #2014 (follow-up to PR #1984): the remaining integer narrowing in
// object-stream and xref-stream offsets.
//
//  1. read.go resolve / lex.go seekForward: first + off is used as a stream
//     position unchecked. A negative First, a negative header-pair offset,
//     or a sum that overflows int64 (wrapping negative) must be rejected
//     before the position is narrowed to int: a negative position panics
//     the buffer arithmetic, and on 32-bit builds a negative or wrapped
//     sum aliases a valid position once narrowed. Rejection means the
//     object does not resolve (resolve returns a null), never a wrong
//     object and never a runtime panic.
//  2. read.go readXrefStreamData: a xref stream field is up to 8 bytes
//     wide (maxXrefFieldWidth), so a type 1 byte offset or a type 2
//     in-stream offset above MaxInt64 becomes negative as int64. Such a
//     row is malformed and is skipped like a row of unknown type.
//  3. Boundary values sit next to the limits: 4294967294 and 4294967296
//     for stream numbers, 8-byte field widths, and the offset sign
//     boundary (MaxInt64 accepted, MaxInt64+1 rejected).
//
// Expected values come from the issue and from type-range arithmetic
// (MaxInt64 = 9223372036854775807, 2^63 = 9223372036854775808,
// 2^32 = 4294967296), never from observed parser output.

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// offsets2014Resolve resolves ptr, turning any escaping panic into an
// error, so a test can demand "no panic and a null".
func offsets2014Resolve(r *Reader, ptr objptr) (v Value, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return r.resolve(objptr{}, ptr), nil
}

// offsets2014Doc builds the same one-page document as codeqlObjStmDoc, with
// the object stream's /First, the header pair offset and the xref /W field
// widths under the test's control.
//
// The object stream holds two entries: object 7 (an unused dict, never
// referenced) and the font as object 5. With the default fields the header
// is "7 0 5 16 " (9 bytes), /First is 9, and the font sits at position
// 9 + 15 + 1 = 25, so the valid pair (First 9, offset 16) seeks exactly to
// it: the arithmetic of every override below is checked against that.
type offsets2014Doc struct {
	n            string  // the object stream's /N
	fontHeaderID string  // the id the object stream header gives the font; "" = "5"
	first        string  // the object stream's /First as lexed; "" = len(header)
	fontOff      string  // the header pair offset of the font as lexed; "" = len(other)+1
	w2, w3       int     // /W[1] and /W[2] widths in bytes; 0 = 5 and 3
	pagesOff     *uint64 // f2 of object 2's (pages) type 1 row; nil = the real offset
	pagesGen     uint64  // f3 of object 2's type 1 row (the generation)
	fontStream   uint64  // f2 of the font's type 2 row (the object stream number)
	fontIndex    *uint64 // f3 of the font's type 2 row (in-stream offset); nil = 1
}

func (d offsets2014Doc) w2Width() int {
	if d.w2 == 0 {
		return 5
	}
	return d.w2
}

func (d offsets2014Doc) w3Width() int {
	if d.w3 == 0 {
		return 3
	}
	return d.w3
}

func (d offsets2014Doc) build() []byte {
	const font = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	const other = "<< /Unused 1 >>"
	headerID := d.fontHeaderID
	if headerID == "" {
		headerID = "5"
	}
	fontOff := d.fontOff
	if fontOff == "" {
		fontOff = strconv.Itoa(len(other) + 1)
	}
	header := fmt.Sprintf("7 0 %s %s ", headerID, fontOff)
	objstm := header + other + " " + font
	first := d.first
	if first == "" {
		first = strconv.Itoa(len(header))
	}
	bodies := map[int]string{
		1: "<< /Type /Catalog /Pages 2 0 R >>",
		2: "<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		3: "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		4: fix6Stream("", []byte("BT /F1 12 Tf (objstm) Tj ET")),
		6: fmt.Sprintf("<< /Type /ObjStm /N %s /First %s /Length %d >>\nstream\n%s\nendstream", d.n, first, len(objstm), objstm),
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.5\n")
	offs := map[int]int{}
	for _, id := range []int{1, 2, 3, 4, 6} {
		offs[id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, bodies[id])
	}
	const xrefObj = 8
	offs[xrefObj] = buf.Len()
	w2, w3 := d.w2Width(), d.w3Width()
	row := func(typ byte, f2, f3 uint64) []byte {
		b := []byte{typ}
		for i := w2 - 1; i >= 0; i-- {
			b = append(b, byte(f2>>(8*uint(i))))
		}
		for i := w3 - 1; i >= 0; i-- {
			b = append(b, byte(f3>>(8*uint(i))))
		}
		return b
	}
	rows := row(0, 0, 0xFFFF)
	for id := 1; id <= xrefObj; id++ {
		switch id {
		case 2:
			off := uint64(offs[id])
			if d.pagesOff != nil {
				off = *d.pagesOff
			}
			rows = append(rows, row(1, off, d.pagesGen)...)
		case 5:
			idx := uint64(1)
			if d.fontIndex != nil {
				idx = *d.fontIndex
			}
			strm := d.fontStream
			if strm == 0 {
				strm = 6 // the default: the font lives in object stream 6
			}
			rows = append(rows, row(2, strm, idx)...)
		case 7:
			rows = append(rows, row(2, 6, 0)...)
		default:
			rows = append(rows, row(1, uint64(offs[id]), 0)...)
		}
	}
	fmt.Fprintf(&buf, "%d 0 obj\n<< /Type /XRef /Size %d /W [1 %d %d] /Length %d /Root 1 0 R >>\nstream\n%s\nendstream\nendobj\n",
		xrefObj, xrefObj+1, w2, w3, len(rows), rows)
	fmt.Fprintf(&buf, "startxref\n%d\n%%%%EOF\n", offs[xrefObj])
	return buf.Bytes()
}

// offsets2014MustNotResolve asserts the rejection oracle of this issue: the
// object resolves to a null, with no escaping panic (no runtime index panic
// from a negative seek position, no wrong object).
func offsets2014MustNotResolve(t *testing.T, r *Reader, ptr objptr, what string) {
	t.Helper()
	v, err := offsets2014Resolve(r, ptr)
	if err != nil {
		t.Fatalf("%s must be rejected as a null without a panic, got %v", what, err)
	}
	if v.Kind() != Null {
		t.Fatalf("%s must not resolve, got kind %v", what, v.Kind())
	}
}

// read.go resolve (issue #2014 item 1, negative /First): a negative First
// never names a position. With offset 16 a First of -1000000 sums negative
// (a runtime index panic in the buffer arithmetic before the fix); with
// offset 33 it sums to exactly the font position 25, so before the fix the
// object resolved to whatever that aliased position held — the wrong-object
// read the issue describes.
func TestOffset2014_ObjectStreamNegativeFirstRejected(t *testing.T) {
	t.Run("control: First 9 resolves the font end to end", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2"}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("control must open: %v", err)
		}
		if text, err := codeqlText(r); err != nil || strings.TrimSpace(text) != "objstm" {
			t.Fatalf("control text=%q err=%v, want %q", text, err, "objstm")
		}
		if v, err := offsets2014Resolve(r, objptr{5, 0}); err != nil || v.Kind() != Dict {
			t.Fatalf("control: object 5 must resolve to the font dict, got kind %v err=%v", v.Kind(), err)
		}
	})
	for _, tc := range []struct{ first, off string }{
		{"-1000000", "16"}, // First negative, sum negative
		{"-8", "33"},       // First negative, sum aliases the font position 25
	} {
		t.Run("First "+tc.first+" offset "+tc.off, func(t *testing.T) {
			r, err := codeqlOpen(offsets2014Doc{n: "2", first: tc.first, fontOff: tc.off}.build(), codeqlLim)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			offsets2014MustNotResolve(t, r, objptr{5, 0}, fmt.Sprintf("object stream First %s offset %s", tc.first, tc.off))
		})
	}
	t.Run("boundary: First 0 keeps the existing missing-First path", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", first: "0"}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if _, err := offsets2014Resolve(r, objptr{5, 0}); err == nil || !strings.Contains(err.Error(), "missing First") {
			t.Fatalf("First 0 must keep the missing-First path, got %v", err)
		}
	})
}

// read.go resolve (issue #2014 item 1, negative pair offset): a header pair
// offset below zero is rejected like a negative First. Offset -1000000 sums
// negative; offset -8 with First 33 sums to exactly the font position 25
// and must not alias it.
func TestOffset2014_ObjectStreamNegativePairOffsetRejected(t *testing.T) {
	for _, tc := range []struct{ first, off string }{
		{"", "-1000000"}, // sum negative
		{"33", "-8"},     // sum aliases the font position 25
	} {
		t.Run("First "+tc.first+" offset "+tc.off, func(t *testing.T) {
			r, err := codeqlOpen(offsets2014Doc{n: "2", first: tc.first, fontOff: tc.off}.build(), codeqlLim)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			offsets2014MustNotResolve(t, r, objptr{5, 0}, fmt.Sprintf("object stream First %s offset %s", tc.first, tc.off))
		})
	}
}

// read.go resolve (issue #2014 item 1, sum overflow): First + offset is
// checked before the position is used. MaxInt64 + 16 wraps to a negative
// int64 (a runtime index panic before the fix); First MaxInt64-16 with
// offset 16 sums to exactly MaxInt64, the sign boundary, and is accepted —
// it seeks to an empty rest-of-stream, so the object still resolves to
// nothing without a runtime panic.
func TestOffset2014_ObjectStreamOffsetOverflowRejected(t *testing.T) {
	t.Run("First MaxInt64 offset 16 overflows and is rejected", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", first: "9223372036854775807"}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		offsets2014MustNotResolve(t, r, objptr{5, 0}, "object stream First MaxInt64 offset 16")
	})
	t.Run("boundary: First MaxInt64-16 offset 16 sums to MaxInt64 and seeks empty", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", first: "9223372036854775791"}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		// The sum is accepted (no off-by-one in the overflow check): the
		// seek runs and ends at the empty rest-of-stream, so the resolution
		// ends in the reader's unexpected-value path. A rejected sum would
		// resolve to a null instead, and a wrapped one would be a runtime
		// panic.
		v, err := offsets2014Resolve(r, objptr{5, 0})
		if err == nil {
			t.Fatalf("sum MaxInt64 must be accepted and seek to the empty rest-of-stream, not rejected: got kind %v", v.Kind())
		}
		if strings.Contains(err.Error(), "panic: runtime error") {
			t.Fatalf("the accepted sum must seek to an empty rest-of-stream, not wrap negative: %v", err)
		}
	})
}

// read.go readXrefStreamData (issue #2014 item 2, 8-byte fields): a type 1
// byte offset or a type 2 in-stream offset above MaxInt64 is negative as
// int64; such a row is malformed and is skipped like a row of unknown type.
func TestOffset2014_XrefStreamFieldAboveMaxInt64Rejected(t *testing.T) {
	t.Run("control: W [1 8 8] opens and extracts", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", w2: 8, w3: 8}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("8-byte fields are in range and must open: %v", err)
		}
		if text, err := codeqlText(r); err != nil || strings.TrimSpace(text) != "objstm" {
			t.Fatalf("control text=%q err=%v, want %q", text, err, "objstm")
		}
	})
	maxInt64 := uint64(9223372036854775807)
	maxInt64Plus1 := uint64(9223372036854775808)
	maxUint64 := uint64(18446744073709551615)
	t.Run("boundary: type 1 offset MaxInt64 is stored", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", w2: 8, pagesOff: &maxInt64}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if got := r.xref[2].ptr; got != (objptr{2, 0}) {
			t.Fatalf("offset MaxInt64 is in range and must be stored, got xref[2].ptr = %v", got)
		}
	})
	for _, off := range []uint64{maxInt64Plus1, maxUint64} {
		t.Run(fmt.Sprintf("type 1 offset %d is not stored", off), func(t *testing.T) {
			r, err := codeqlOpen(offsets2014Doc{n: "2", w2: 8, pagesOff: &off}.build(), codeqlLim)
			if err != nil {
				t.Fatalf("a malformed row is skipped like an unknown-type row, so the file still opens: %v", err)
			}
			if got := r.xref[2].ptr; got != (objptr{}) {
				t.Fatalf("offset %d must not be stored as int64 %d, got xref[2].ptr = %v", off, int64(off), got)
			}
			offsets2014MustNotResolve(t, r, objptr{2, 0}, fmt.Sprintf("object 2 with type 1 offset %d", off))
		})
	}
	t.Run("boundary: type 2 in-stream offset MaxInt64 is stored", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", w3: 8, fontIndex: &maxInt64}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if got := r.xref[5]; !got.inStream || got.offset != int64(maxInt64) {
			t.Fatalf("in-stream offset MaxInt64 is in range and must be stored, got xref[5] = %+v", got)
		}
	})
	t.Run("type 2 in-stream offset MaxInt64+1 is not stored", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", w3: 8, fontIndex: &maxInt64Plus1}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("a malformed row is skipped like an unknown-type row, so the file still opens: %v", err)
		}
		if got := r.xref[5]; got.inStream || got.ptr != (objptr{}) {
			t.Fatalf("in-stream offset %d must not be stored as int64 %d, got xref[5] = %+v", maxInt64Plus1, int64(maxInt64Plus1), got)
		}
		offsets2014MustNotResolve(t, r, objptr{5, 0}, "object 5 with in-stream offset MaxInt64+1")
	})
	t.Run("boundary: /W width 9 is rejected", func(t *testing.T) {
		_, err := codeqlOpen(offsets2014Doc{n: "2", w2: 9}.build(), codeqlLim)
		if err == nil || !strings.Contains(err.Error(), "invalid W array") {
			t.Fatalf("a /W field wider than maxXrefFieldWidth must be an invalid W array, got %v", err)
		}
	})
}

// read.go readXrefStreamData (issue #2014 item 3, boundaries next to the
// limits): a type 2 object stream number of 4294967294 (MaxUint32-1) is
// stored, 4294967296 (2^32) is not — the uint32 sign boundary.
func TestOffset2014_XrefStreamStreamNumberBoundary(t *testing.T) {
	t.Run("boundary: object stream 4294967294 is stored", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", fontStream: 4294967294}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if got := r.xref[5]; !got.inStream || got.stream != (objptr{4294967294, 0}) {
			t.Fatalf("stream number 4294967294 is in range and must be stored, got xref[5] = %+v", got)
		}
	})
	t.Run("boundary: object stream 4294967296 is not stored", func(t *testing.T) {
		r, err := codeqlOpen(offsets2014Doc{n: "2", fontStream: 4294967296}.build(), codeqlLim)
		if err != nil {
			t.Fatalf("a malformed row is skipped like an unknown-type row, so the file still opens: %v", err)
		}
		if got := r.xref[5]; got.inStream || got.ptr != (objptr{}) {
			t.Fatalf("stream number 4294967296 must not be stored, got xref[5] = %+v", got)
		}
		offsets2014MustNotResolve(t, r, objptr{5, 0}, "object 5 with stream number 4294967296")
	})
}
