package pkgcmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
)

// terminalText is s as the command line prints it when s comes from a
// package file or from a gateway answer about one: such text is written by
// whoever made the file. Control characters go: a line break, a tab or a
// Unicode line separator becomes one space, so a name cannot start a line of
// its own, and the others (the escape character among them) are dropped.
// The characters that override or isolate the writing direction are dropped
// too, so a name cannot show its letters in another order. The readable
// rest stays: joiners inside emoji and scripts, and the plain direction
// marks.
func terminalText(s string) string {
	if !strings.ContainsFunc(s, terminalUnsafe) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case !terminalUnsafe(r):
			b.WriteRune(r)
		case r == '\n' || r == '\r' || r == '\t' || r == lineSeparator || r == paragraphSeparator:
			b.WriteByte(' ')
		}
	}
	return b.String()
}

const (
	lineSeparator      = '\u2028'
	paragraphSeparator = '\u2029'
)

// terminalUnsafe reports a character terminalText does not let through: the
// control characters (C0, DEL and C1), the two Unicode line breaks, and the
// direction embeddings and overrides (U+202A to U+202E) and isolates
// (U+2066 to U+2069).
func terminalUnsafe(r rune) bool {
	return unicode.IsControl(r) || r == lineSeparator || r == paragraphSeparator ||
		(r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

// terminalJSON is the JSON document raw with terminalText applied to every
// string in it, keys included; numbers keep their digits. A document that
// does not parse is returned unchanged with the error, for the caller's own
// handling of unreadable JSON.
func terminalJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return raw, err
	}
	out, err := json.Marshal(terminalValue(doc))
	if err != nil {
		return raw, err
	}
	return out, nil
}

// terminalValue is terminalText over a decoded JSON value.
func terminalValue(v any) any {
	switch t := v.(type) {
	case string:
		return terminalText(t)
	case []any:
		for i := range t {
			t[i] = terminalValue(t[i])
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[terminalText(k)] = terminalValue(e)
		}
		return out
	}
	return v
}
