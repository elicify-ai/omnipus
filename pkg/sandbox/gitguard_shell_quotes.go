package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

// Placeholders for a space and a tab inside a quoted word while a script is
// split into words.
const (
	quotedSpaceMark = "\x00"
	quotedTabMark   = "\x01"
)

// forEachQuoted calls f with the byte offsets of the opening and closing quote
// of every balanced pair of single or double quotes in script, left to right.
// An unbalanced quote ends the walk; unbalanced reports its offset, or -1.
// Like every check in this file it reads the script text, not a shell
// (LIM-02): a backslash before a quote is not treated as an escape.
func forEachQuoted(script string, f func(open, closing int)) (unbalanced int) {
	for i := 0; i < len(script); i++ {
		c := script[i]
		if c != '\'' && c != '"' {
			continue
		}
		end := strings.IndexByte(script[i+1:], c)
		if end < 0 {
			return i
		}
		f(i, i+1+end)
		i += end + 1
	}
	return -1
}

// maskQuotedText returns script with every byte inside a balanced pair of
// quotes, and everything after an unbalanced quote, replaced by "_". The
// result has the same length, so an offset found in it is an offset in
// script. Text a quote encloses is data to the shell's command line, not a
// command or an option of one.
func maskQuotedText(script string) string {
	b := []byte(script)
	unbalanced := forEachQuoted(script, func(open, closing int) {
		for k := open + 1; k < closing; k++ {
			b[k] = '_'
		}
	})
	if unbalanced >= 0 {
		for k := unbalanced + 1; k < len(b); k++ {
			b[k] = '_'
		}
	}
	return string(b)
}

// quotedValueSyntax lists the characters that make a quoted word more than a
// plain name to this check: a line break (a comment could have opened the
// quote), a command separator, a redirection, an expansion, a backslash, a
// comment sign or another quote.
const quotedValueSyntax = "\n\r;&|<>()$`\\#\"'"

// maskExistingQuotedPaths replaces each space and tab inside a quoted word
// with a placeholder when the whole word is an absolute path that names a
// folder or file that exists, so a split on blanks keeps it whole (a folder
// name with a space). Every other quoted word is left as it is, so its pieces
// are judged as before. A word holding any of quotedValueSyntax is always
// left as it is. unmaskQuotedBlanks undoes it for one word.
func maskExistingQuotedPaths(script, cwd string) string {
	b := []byte(script)
	forEachQuoted(script, func(open, closing int) {
		inner := script[open+1 : closing]
		if !strings.ContainsAny(inner, " \t") || strings.ContainsAny(inner, quotedValueSyntax) {
			return
		}
		if !filepath.IsAbs(inner) {
			return
		}
		if _, err := os.Lstat(resolvePathBestEffort(inner, cwd)); err != nil {
			return
		}
		for k := open + 1; k < closing; k++ {
			switch b[k] {
			case ' ':
				b[k] = quotedSpaceMark[0]
			case '\t':
				b[k] = quotedTabMark[0]
			}
		}
	})
	return string(b)
}

func unmaskQuotedBlanks(w string) string {
	return strings.NewReplacer(quotedSpaceMark, " ", quotedTabMark, "\t").Replace(w)
}
