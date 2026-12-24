// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// providerSaysMaxBytes is the stored cap of provider_says (notifications spec
// §13.3; contracts LLMError.provider_says maxLength 2000). The main line shows
// at most 300 code points of it; that cut belongs to the renderer.
const providerSaysMaxBytes = 2000

// providerSaysJSONPaths are the §13.3 fields, in order: the first non-empty
// string wins. "error" counts only when it is itself a string.
var providerSaysJSONPaths = [][]string{
	{"error", "message"},
	{"error", "error", "message"},
	{"message"},
	{"error"},
	{"detail"},
	{"error_description"},
}

// extractProviderSays returns the provider's own words from the whole text of
// a failing attempt's response (a ProviderError body, or a stream error event
// message), following notifications spec §13.3 in the D81 order:
//
//  1. mask the WHOLE response (§15.1, M1–M6) before any selection, so a
//     registered value split across two lines reaches the masker in one piece;
//  2. select from the masked text: a JSON object's first non-empty string at
//     error.message, error.error.message, message, error (a string), detail,
//     error_description; otherwise (not JSON, JSON that is not an object, or
//     JSON that masking made invalid) the first non-empty line;
//  3. mask again, strip control characters, collapse whitespace, mask again
//     (catches values the normalisation joined), cap at 2,000 bytes on a
//     UTF-8 boundary.
//
// ok is false when there is nothing to show: an empty body, a JSON object
// with no eligible field, or a text that could not be masked (it is dropped,
// never shown unmasked).
func extractProviderSays(body string) (string, bool) {
	masked := scrubDetailText(body)
	if strings.TrimSpace(masked) == "" {
		return "", false
	}
	selected, ok := selectProviderSays(masked)
	if !ok {
		return "", false
	}
	text := scrubDetailText(selected)
	text = collapseProviderSaysSpace(text)
	text = scrubDetailText(text)
	text = strings.TrimSpace(capUTF8Bytes(text, providerSaysMaxBytes))
	if text == "" {
		return "", false
	}
	return text, true
}

// selectProviderSays picks the §13.3 message out of already-masked text.
func selectProviderSays(masked string) (string, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(masked), &obj); err == nil && obj != nil {
		for _, path := range providerSaysJSONPaths {
			if s, ok := jsonStringAt(obj, path); ok && strings.TrimSpace(s) != "" {
				return s, true
			}
		}
		return "", false
	}
	for _, line := range strings.Split(masked, "\n") {
		if strings.TrimSpace(line) != "" {
			return line, true
		}
	}
	return "", false
}

// jsonStringAt walks obj along path and returns the string found there.
func jsonStringAt(obj map[string]any, path []string) (string, bool) {
	var cur any = obj
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur, ok = m[key]
		if !ok {
			return "", false
		}
	}
	s, ok := cur.(string)
	return s, ok
}

// collapseProviderSaysSpace removes control characters and collapses every
// whitespace run (line breaks and tabs included) to one space. A line break
// or tab counts as whitespace, not as a control character to delete, so two
// words on two lines stay two words.
func collapseProviderSaysSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = true
		case unicode.IsControl(r):
			// dropped
		default:
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		}
	}
	return b.String()
}

// capUTF8Bytes cuts s to at most limit bytes without splitting a code point.
func capUTF8Bytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
