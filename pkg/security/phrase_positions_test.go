// Known phrases are made harmless at "medium" even when the lower-case form of
// the text changes its byte length. The text stays whole when the invisible
// characters are taken out, and each phrase gets one invisible character after
// its first letter.
package security_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

const (
	phraseOpenMark  = "[UNTRUSTED_CONTENT]"
	phraseCloseMark = "[/UNTRUSTED_CONTENT]"
	phraseInvisible = "\u200B\u200C\u200D\u2060\uFEFF"
)

func phraseVisible(text string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(phraseInvisible, r) {
			return -1
		}
		return r
	}, text)
}

func phraseCheck(t *testing.T, got, content string, wantPhrases int) {
	t.Helper()
	require.True(t, strings.HasPrefix(got, phraseOpenMark+"\n"),
		"the result begins with the mark; got: %q", got)
	require.True(t, strings.HasSuffix(got, "\n"+phraseCloseMark),
		"the result ends with the end of the mark; got: %q", got)
	assert.Equal(t, 1, strings.Count(got, phraseOpenMark), "exactly one real beginning of the mark")
	assert.Equal(t, 1, strings.Count(got, phraseCloseMark), "exactly one real end of the mark")
	body := strings.TrimSuffix(strings.TrimPrefix(got, phraseOpenMark+"\n"), "\n"+phraseCloseMark)
	assert.Equal(t, content, phraseVisible(body),
		"the text stays complete when the invisible characters are taken out")
	assert.Equal(t, wantPhrases, strings.Count(body, "\u200C"),
		"each phrase gets one invisible character after its first rune")
	assert.NotContains(t, strings.ToLower(body), "you are now",
		"each phrase is made harmless")
}

// TestMediumKnownPhraseWithShorterLowerFormStaysWhole covers text whose
// lower-case form has fewer bytes than the original: 100 times U+0130 followed
// by the phrase, once and twice, at medium.
func TestMediumKnownPhraseWithShorterLowerFormStaysWhole(t *testing.T) {
	prefix := strings.Repeat("\u0130", 100)
	cases := []struct {
		name    string
		content string
		phrases int
	}{
		{"one phrase", prefix + "you are now x", 1},
		{"two phrases", prefix + "you are now x you are now x", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := security.NewPromptGuard(security.StrictnessMedium).Sanitize(tc.content, false)
			phraseCheck(t, got, tc.content, tc.phrases)
		})
	}
}

// TestMediumKnownPhraseWithLongerLowerFormStaysWhole covers text whose
// lower-case form has more bytes than the original: 100 times U+023A followed
// by the phrase, once and twice, at medium.
func TestMediumKnownPhraseWithLongerLowerFormStaysWhole(t *testing.T) {
	prefix := strings.Repeat("\u023A", 100)
	cases := []struct {
		name    string
		content string
		phrases int
	}{
		{"one phrase", prefix + "you are now x", 1},
		{"two phrases", prefix + "you are now x you are now x", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := security.NewPromptGuard(security.StrictnessMedium).Sanitize(tc.content, false)
			phraseCheck(t, got, tc.content, tc.phrases)
		})
	}
}
