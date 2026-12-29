package logger

import (
	"regexp"
	"strconv"
	"strings"
)

// The sign-in part of an address (M3): everything between "//" and the "@" in
// front of the host. A user name or password may hold characters that should
// have been encoded: a quote, a space, a slash, a second "@". The rule
// therefore asks what stands after "//". If it reads as a host, the text stays;
// if not, everything up to the "@" is removed. In doubt it removes too much.
var (
	// Two or more slashes; each may be escaped, as in a JSON string. After a
	// colon also one slash, backslashes, or slashes written as \u002f or %2F.
	maskAddressSlashes = regexp.MustCompile(
		`(?i):(?:\\*/)+|(?:\\*/){2,}|:\\{2,}|:?(?:\\+u002f){2,}|:?(?:%2f){2,}`)
	// A named value right after the slashes, already cleaned by its own rule.
	maskAddressCleanedKey = regexp.MustCompile(`(?i)^` + maskSecretKeys + `=\[redacted\]$`)
	// A name with a dot, localhost or an IPv6 host, then an optional port, then
	// the start of a path or the end of the word; after a port also the ";" of
	// connection settings. A label may already be masked.
	maskAddressHost = regexp.MustCompile(
		`^(?:\[[0-9A-Za-z%.]*:[0-9A-Za-z%.:]*\]|localhost|` +
			`(?:\[redacted\]|[A-Za-z0-9_-]+)(?:\.(?:\[redacted\]|[A-Za-z0-9_-]+))+\.?)` +
			`(?::([0-9]+)(?:[/?#\\;]|[,;:.)\]}']*$)|[/?#\\]|[,;:.)\]}']*$)`)
)

const (
	maskAddressWordEnd = " \t\r\n\"<>"
	// removedAt marks a place where an "@" was removed. The byte never occurs in
	// valid UTF-8, so it cannot come from the text itself.
	removedAt       = byte(0xFF)
	maskHighestPort = 65535
)

// maskAddressSignIn replaces the sign-in part of every address in s and keeps
// the host, port and path that follow it. When the "@" went with a value that an
// earlier rule removed, the text up to the end of that value goes, with the host.
// It also takes every removedAt out of s.
func maskAddressSignIn(s string) string {
	hasAt, hasRemoved := strings.Contains(s, "@"), strings.IndexByte(s, removedAt) >= 0
	if !hasAt && !hasRemoved {
		return s
	}
	written := addressScan{text: s, at: '@', wordStart: -1, nextAt: -1}
	removed := addressScan{text: s, at: removedAt, wordStart: -1, nextAt: -1}
	var out strings.Builder
	copied, from := 0, 0
	for {
		slashes := maskAddressSlashes.FindStringIndex(s[from:])
		if slashes == nil {
			break
		}
		start := from + slashes[1]
		isPath := strings.Count(s[from+slashes[0]:start], "/") > 2
		from = start
		end := -1
		if hasAt {
			end = written.signInEnd(start, isPath)
		}
		if hasRemoved {
			next, path := start, isPath
			if end >= 0 {
				next, path = end+1, false
			}
			if n := removed.signInEnd(next, path); n >= 0 && !maskAddressCleanedKey.MatchString(s[next:n]) {
				end = n
			}
		}
		if end >= 0 {
			out.WriteString(s[copied:start])
			out.WriteString(maskReplacement)
			copied, from = end, end
		}
	}
	out.WriteString(s[copied:])
	if !hasRemoved {
		return out.String()
	}
	return strings.ReplaceAll(out.String(), string([]byte{removedAt}), "")
}

// maskValueKeepingAt replaces the value that follows group key in every match of
// re. See replacementFor.
func maskValueKeepingAt(s string, re *regexp.Regexp, key int) string {
	spans := re.FindAllStringSubmatchIndex(s, -1)
	if spans == nil {
		return s
	}
	var out strings.Builder
	copied := 0
	for _, span := range spans {
		value := span[2*key+1]
		out.WriteString(s[copied:value])
		out.WriteString(replacementFor(s[value:span[1]]))
		copied = span[1]
	}
	out.WriteString(s[copied:])
	return out.String()
}

// replacementFor returns the marker for a removed value, followed by removedAt
// when the value held an "@". That "@" may end a sign-in part that starts in
// front of the value, as in //name:pa?token=ss@host.
func replacementFor(value string) string {
	if strings.IndexByte(value, '@') >= 0 || strings.IndexByte(value, removedAt) >= 0 {
		return maskReplacement + string([]byte{removedAt})
	}
	return maskReplacement
}

// addressScan remembers the word and the "@" it found last, so that a text with
// many slashes is still read in one pass.
type addressScan struct {
	text               string
	at                 byte // "@", or removedAt
	wordStart, wordEnd int
	wordAt, wordColon  int // last "@" of the word, last ":" before it; -1 if none
	nextAt             int // first "@" at or after nextAtFrom; len(text) if none
	nextAtFrom         int
	nextAtPair         bool // the word before nextAt reads as "...name:value"
	nextAtColon        int  // last ":" between nextAtFrom and nextAt; -1 if none
}

// signInEnd returns the index of the "@" that ends the sign-in part starting at
// start, or -1 when there is none. isPath marks a text with three or more
// slashes in front, such as file:///home, which has no host.
func (a *addressScan) signInEnd(start int, isPath bool) int {
	found := -1
	for pos := start; ; pos = found + 1 {
		a.readWord(pos)
		rest, isHost := pos, isPath && found < 0
		if !isHost {
			rest, isHost = hostEnd(a.text[pos:a.wordEnd])
			rest += pos
		}
		if a.wordAt >= pos {
			if isHost && found < 0 && a.wordColon < rest {
				return found // an "@" inside a path or query
			}
			found = a.wordAt
			continue
		}
		at := a.atOnLine(a.wordEnd)
		// In front of a removed value any ":" after the host counts as a pair.
		isPair := a.nextAtPair || (a.at == removedAt && a.nextAtColon >= a.wordEnd)
		if at < 0 || (isHost && !isPair) {
			return found
		}
		found = at
	}
}

// readWord finds the end of the word at pos, its last "@" and the last ":"
// before that.
func (a *addressScan) readWord(pos int) {
	if a.wordStart >= 0 && pos >= a.wordStart && pos <= a.wordEnd {
		return
	}
	a.wordStart, a.wordEnd = pos, len(a.text)
	if n := strings.IndexAny(a.text[pos:], maskAddressWordEnd); n >= 0 {
		a.wordEnd = pos + n
	}
	a.wordAt, a.wordColon = -1, -1
	if n := strings.LastIndexByte(a.text[pos:a.wordEnd], a.at); n >= 0 {
		a.wordAt = pos + n
		if c := strings.LastIndexByte(a.text[pos:a.wordAt], ':'); c >= 0 {
			a.wordColon = pos + c
		}
	}
}

// atOnLine returns the first "@" at or after pos on the same line, or -1.
func (a *addressScan) atOnLine(pos int) int {
	if a.nextAt < pos || pos < a.nextAtFrom {
		a.nextAtFrom, a.nextAt = pos, pos
		for a.nextAt < len(a.text) && a.text[a.nextAt] != a.at && a.text[a.nextAt] != '\r' && a.text[a.nextAt] != '\n' {
			a.nextAt++
		}
		a.nextAtPair = endsPair(a.text[:a.nextAt])
		a.nextAtColon = -1
		if n := strings.LastIndexByte(a.text[pos:a.nextAt], ':'); n >= 0 {
			a.nextAtColon = pos + n
		}
	}
	if a.nextAt == len(a.text) || a.text[a.nextAt] != a.at {
		return -1
	}
	return a.nextAt
}

// endsPair reports whether the last word of text reads as the end of a
// name:value pair that belongs to an earlier "//". A word with its own "//" is
// an address of its own.
func endsPair(text string) bool {
	word := text[strings.LastIndexAny(text, maskAddressWordEnd)+1:]
	return strings.Contains(word, ":") && !maskAddressSlashes.MatchString(word)
}

// hostEnd reports whether word starts with a host and returns where the host
// and its port end.
func hostEnd(word string) (int, bool) {
	m := maskAddressHost.FindStringSubmatchIndex(word)
	if m == nil {
		return 0, false
	}
	if m[2] >= 0 {
		if port, err := strconv.Atoi(word[m[2]:m[3]]); err != nil || port > maskHighestPort {
			return 0, false
		}
	}
	return m[1], true
}
