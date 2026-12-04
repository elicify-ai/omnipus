package agent

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// providerSaysMaxBytes caps provider_says (notifications spec §13.3, the
// contract's maxLength).
const providerSaysMaxBytes = 2000

// providerSaysFields is the §13.3 selection order over a JSON object body.
var providerSaysFields = [][]string{
	{"error", "message"},
	{"error", "error", "message"},
	{"message"},
	{"error"},
	{"detail"},
	{"error_description"},
}

// extractProviderSays returns the provider's own words for a failed call
// (notifications spec §13.3, D81), or ok=false when the response carries
// none. Order: mask the whole response, select (a JSON object's fields in
// providerSaysFields order; otherwise the first non-empty line), mask,
// strip control characters, collapse whitespace, mask again, cap at
// providerSaysMaxBytes on a UTF-8 boundary. Masking the whole response first
// keeps a credential split across lines whole for the masker.
func extractProviderSays(body string) (says string, ok bool) {
	masked := scrubDetailText(body)
	if strings.TrimSpace(masked) == "" {
		return "", false
	}
	selected, found := selectProviderSays(masked)
	if !found {
		return "", false
	}
	text := collapseProviderSays(stripControlChars(scrubDetailText(selected)))
	text = capUTF8(scrubDetailText(text), providerSaysMaxBytes)
	if text == "" {
		return "", false
	}
	return text, true
}

// selectProviderSays picks the message: a JSON object yields only its named
// fields (an object with none yields nothing); any other body yields its
// first non-empty line.
func selectProviderSays(body string) (string, bool) {
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			for _, path := range providerSaysFields {
				if v, ok := jsonStringAt(obj, path); ok && strings.TrimSpace(v) != "" {
					return v, true
				}
			}
			return "", false
		}
	}
	for _, line := range strings.Split(trimmed, "\n") {
		if strings.TrimSpace(line) != "" {
			return line, true
		}
	}
	return "", false
}

func jsonStringAt(obj map[string]any, path []string) (string, bool) {
	var cur any = obj
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur = m[key]
	}
	s, ok := cur.(string)
	return s, ok
}

// ansiEscape matches an ANSI CSI escape sequence (colour codes and the like).
var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// stripControlChars removes ANSI escape sequences and control characters,
// and keeps whitespace for collapseProviderSays.
func stripControlChars(s string) string {
	s = ansiEscape.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func collapseProviderSays(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// capUTF8 cuts s to at most limit bytes without splitting a character.
func capUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
