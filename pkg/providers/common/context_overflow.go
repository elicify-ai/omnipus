package common

import "strings"

// context_overflow.go — "the conversation is too long for the model", shared
// by the stream error kind table (StreamProviderError.Kind) and the user's
// message (pkg/agent translate_error CodeContextTooLong), so a context
// overflow reported inside a 200 stream is recovered by shortening the
// conversation, exactly like the same overflow sent as an HTTP 400.

// contextOverflowCodes are the structured codes for a context overflow.
var contextOverflowCodes = map[string]bool{
	"context_length_exceeded": true,
	"context_window_exceeded": true,
}

// contextOverflowSubstrings match a context-overflow message as whole words
// (containsPhrase), so an identifier that contains one
// (lookup_context_length_exceeded, a function name) is never an overflow —
// the same identifier rule as the content-policy vocabulary.
var contextOverflowSubstrings = []string{
	"context length exceeded",
	"context window exceeded",
	"context_length_exceeded",
	"context_window_exceeded",
	"maximum context length",
	"too many tokens",
	"prompt is too long",
}

// IsContextOverflowCode reports whether a structured error code is a context
// overflow code.
func IsContextOverflowCode(code string) bool {
	return contextOverflowCodes[strings.ToLower(strings.TrimSpace(code))]
}

// IsContextOverflowMessage reports whether text names a context overflow.
func IsContextOverflowMessage(text string) bool {
	lower := strings.ToLower(text)
	for _, s := range contextOverflowSubstrings {
		if containsPhrase(lower, s) {
			return true
		}
	}
	return false
}
