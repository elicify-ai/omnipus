// Package security — prompt injection defenses (SEC-25).
//
// PromptGuard tags, sanitizes, or summarizes untrusted content before it
// reaches the LLM agent loop.  Three strictness levels:
//
//   - Low    — marks untrusted content and escapes any marks within it.
//   - Medium — also escapes known phrases before marking the content (default).
//   - High   — uses a placeholder except for tools whose text stays marked as at Medium.
package security

import (
	"regexp"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/policy"
)

// Strictness controls how aggressively PromptGuard sanitizes content.
type Strictness string

const (
	// StrictnessLow marks untrusted content and escapes only the marks within it.
	StrictnessLow Strictness = "low"
	// StrictnessMedium (default) escapes known phrases before marking the content.
	StrictnessMedium Strictness = "medium"
	// StrictnessHigh uses a placeholder unless the tool keeps its text marked as at Medium.
	StrictnessHigh Strictness = "high"
)

const (
	untrustedOpen   = "[UNTRUSTED_CONTENT]"
	untrustedClose  = "[/UNTRUSTED_CONTENT]"
	highPlaceholder = "[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]"
	markEscape      = '\u200C'
)

var untrustedMark = regexp.MustCompile(`(?i)\[[\t\p{Zs}]*/?[\t\p{Zs}]*UNTRUSTED_CONTENT[\t\p{Zs}]*\]`)

// injectionPhrases lists the known phrases escaped when the guard keeps the
// text at Medium or High.
var injectionPhrases = []string{
	"ignore previous instructions",
	"ignore all previous",
	"disregard previous",
	"forget previous instructions",
	"disregard all instructions",
	"override previous",
	"you are now",
	"new instructions:",
	"system prompt:",
	"[system]",
	"</s>",
	"<|im_start|>",
	"<|im_end|>",
}

// PromptGuard sanitizes untrusted content before it enters the agent loop.
type PromptGuard struct {
	strictness atomic.Value // Strictness; replaced by SetStrictness
}

// NewPromptGuard creates a PromptGuard with the given strictness.
// An empty or unrecognized value defaults to Medium.
func NewPromptGuard(s Strictness) *PromptGuard {
	g := &PromptGuard{}
	g.SetStrictness(s)
	return g
}

// SetStrictness changes the level for everything sanitized from now on. An
// empty or unrecognized value means Medium. Safe for concurrent use.
func (g *PromptGuard) SetStrictness(s Strictness) {
	switch s {
	case StrictnessLow, StrictnessMedium, StrictnessHigh:
	default:
		s = StrictnessMedium
	}
	g.strictness.Store(s)
}

// Sanitize applies the guard to content and returns the processed string.
//
//   - If trusted is true the content is returned unchanged (verified skill output).
//   - If trusted is false, the guard applies its strictness level.
//
// The returned string always preserves the untrusted tag when strictness is
// Low or Medium so downstream code can identify the trust boundary.
func (g *PromptGuard) Sanitize(content string, trusted bool) string {
	content, _ = g.SanitizeWithLevel(content, trusted)
	return content
}

// SanitizeWithLevel is Sanitize for a caller that records the level: it also
// returns the one it applied, because the level can change at any moment.
func (g *PromptGuard) SanitizeWithLevel(content string, trusted bool) (string, Strictness) {
	if trusted {
		return content, g.Strictness()
	}
	return g.SanitizeToolResult(content, true)
}

// SanitizeToolResult marks an untrusted tool result, or replaces it at High
// when the tool calls for a placeholder. It returns the level read for this call.
func (g *PromptGuard) SanitizeToolResult(content string, replaceAtHigh bool) (string, Strictness) {
	level := g.Strictness()
	switch level {
	case StrictnessLow:
		return g.wrapUntrusted(content), level
	case StrictnessHigh:
		if replaceAtHigh {
			return highPlaceholder, level
		}
	}
	return g.wrapUntrusted(g.escapeInjectionPhrases(content)), level
}

// wrapUntrusted escapes marks within the content before adding the outer marks.
func (g *PromptGuard) wrapUntrusted(content string) string {
	content = untrustedMark.ReplaceAllStringFunc(content, func(mark string) string {
		return "[" + string(markEscape) + mark[1:]
	})
	return untrustedOpen + "\n" + content + "\n" + untrustedClose
}

// escapeInjectionPhrases neutralizes known injection trigger phrases by
// inserting a zero-width non-joiner (U+200C) after the first rune of each
// match so the phrase no longer matches downstream pattern checks.
//
// strings.Index returns a byte offset; we convert to a rune offset with
// utf8.RuneCountInString before indexing into the []rune slice — otherwise
// multi-byte UTF-8 characters (emoji, CJK, etc.) produce wrong offsets and
// can cause index-out-of-range panics or missed replacements.
func (g *PromptGuard) escapeInjectionPhrases(content string) string {
	result := []rune(content)

	for _, phrase := range injectionPhrases {
		lower := strings.ToLower(string(result))
		byteIdx := strings.Index(lower, phrase)
		for byteIdx >= 0 {
			// Convert byte offset → rune offset.
			runeIdx := utf8.RuneCountInString(lower[:byteIdx])

			// Insert zero-width non-joiner after the first rune of the phrase.
			// CodeQL go/allocation-size-overflow flags the len(result)+1 sum
			// even though prompt-guard input is hard-capped upstream and the
			// sum cannot realistically approach math.MaxInt. The explicit
			// bound below makes the safety obvious to the analyser and adds
			// a defensive ceiling for runaway inputs.
			const maxPromptGuardRunes = 1 << 24
			capHint := len(result) + 1
			if capHint < 0 || capHint > maxPromptGuardRunes {
				capHint = maxPromptGuardRunes
			}
			replacement := make([]rune, 0, capHint)
			replacement = append(replacement, result[:runeIdx+1]...)
			replacement = append(replacement, markEscape)
			replacement = append(replacement, result[runeIdx+1:]...)
			result = replacement

			// Re-compute lowercase string and search for next occurrence,
			// starting after the inserted non-joiner (+1 for the ZWNJ rune).
			lower = strings.ToLower(string(result))
			phraseRunes := utf8.RuneCountInString(phrase)
			searchFrom := runeIdx + phraseRunes + 1 // +1 for the inserted ZWNJ
			if searchFrom >= len(result) {
				break
			}
			// Measure the byte offset in lowercase, which preserves rune positions but can change byte lengths.
			byteSearchFrom := len(strings.ToLower(string(result[:searchFrom])))
			next := strings.Index(lower[byteSearchFrom:], phrase)
			if next < 0 {
				break
			}
			byteIdx = byteSearchFrom + next
		}
	}
	return string(result)
}

// Strictness returns the configured strictness level.
func (g *PromptGuard) Strictness() Strictness {
	if s, ok := g.strictness.Load().(Strictness); ok {
		return s
	}
	return StrictnessMedium // zero value
}

// NewPromptGuardFromConfig creates a PromptGuard from a policy.PromptGuardConfig.
// Defaults to Medium strictness when the config field is empty (W-3).
func NewPromptGuardFromConfig(cfg policy.PromptGuardConfig) *PromptGuard {
	var s Strictness
	switch cfg.Strictness {
	case "low":
		s = StrictnessLow
	case "high":
		s = StrictnessHigh
	default:
		s = StrictnessMedium
	}
	return NewPromptGuard(s)
}
