package logger

import (
	"strings"
	"testing"
)

// Notifications spec §15.1 rule M2 and §13.3 row 15: a registered value split
// by a line break or a tab is masked, also when the break is written as an
// escape (\n, \r, \t or their \u00XX spellings), including with several
// backslashes (text nested in JSON). SC-006: no piece of four or more
// characters of the split value may remain.
//
// Synthetic value only; it matches no other masking rule, so only M2 can
// remove it. Not parallel: the registered value set is process-wide.

const (
	splitValue     = "Zq7wPlum-Ridge"
	splitValueHead = "Zq7wPl"
	splitValueTail = "um-Ridge"
)

// splitPieceLeft returns the first piece of four characters of splitValue that
// still appears in s, or "" when none does.
func splitPieceLeft(s string) string {
	for i := 0; i+4 <= len(splitValue); i++ {
		if piece := splitValue[i : i+4]; strings.Contains(s, piece) {
			return piece
		}
	}
	return ""
}

func TestMaskSecretText_ValueSplitByWrittenEscapeIsRedacted(t *testing.T) {
	t.Cleanup(SetSensitiveMaskValues([]string{splitValue}))

	cases := []struct{ name, separator string }{
		{name: "real line break (instrument: M2 already covers it)", separator: "\n"},
		{name: "written newline", separator: `\n`},
		{name: "written carriage return", separator: `\r`},
		{name: "written tab", separator: `\t`},
		{name: "written unicode newline", separator: `\u000a`},
		{name: "written unicode carriage return", separator: `\u000d`},
		{name: "written unicode tab", separator: `\u0009`},
		{name: "nested newline with several backslashes", separator: `\\\\n`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := `{"error":"` + splitValueHead + tc.separator + splitValueTail + `"}`

			got, ok := MaskSecretText(input)

			if !ok {
				t.Fatal("MaskSecretText reported a masking failure")
			}
			if piece := splitPieceLeft(got); piece != "" {
				t.Errorf("SC-006: piece %q of the split value survived in %q", piece, got)
			}
			if want := `{"error":"[redacted]"}`; got != want {
				t.Errorf("MaskSecretText(%q) = %q, want %q", input, got, want)
			}
		})
	}
}

func TestMaskSecretText_WrittenEscapesWithoutRegisteredValueUnchanged(t *testing.T) {
	t.Cleanup(SetSensitiveMaskValues([]string{splitValue}))
	input := `{"error":"first line\nsecond line\r\tthird\u000a\u000d\u0009 and \\\\n too"}`

	got, ok := MaskSecretText(input)

	if !ok {
		t.Fatal("MaskSecretText reported a masking failure")
	}
	if got != input {
		t.Errorf("MaskSecretText changed ordinary text:\n got %q\nwant %q", got, input)
	}
}
