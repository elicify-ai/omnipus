//go:build goolm && stdjson

package agent

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestFixedSkillExplicitOffset2501(t *testing.T) {
	const (
		// Use the fixture's own page break as the offset, not a tool notice.
		requestedOffset = 2_048
		start           = "Open the café notebook.\n"
		endFirst        = "\nFinish the first row of labels.\n"
		wantNext        = "Start a new row for the blue swatches.\nReturn the notebook to the shelf."
	)
	wantFirst := start + strings.Repeat("界", requestedOffset-utf8.RuneCountInString(start+endFirst)) + endFirst
	source := wantFirst + wantNext
	require.Equal(t, requestedOffset, utf8.RuneCountInString(wantFirst), "fixture: page break is at the chosen character")
	require.Greater(t, len(wantFirst), requestedOffset, "fixture: the byte position must differ from the character offset")

	var first, next string
	p := &fixedSkillProvider2501{
		first: func(result string) (int, error) {
			body, ok := fixedSkillInstructions2501(result)
			if !ok {
				return 0, errors.New("offset zero did not return an instruction page")
			}
			first = body
			return requestedOffset, nil
		},
		next: func(_ int, result string) error {
			body, ok := fixedSkillInstructions2501(result)
			if !ok || !strings.HasSuffix(result, "\nEnd of skill.") {
				return errors.New("explicit nonzero offset did not return the final instruction page")
			}
			next = body
			return nil
		},
	}
	runFixedSkill2501(t, source, p, 3, func(cfg *config.Config) {
		cfg.Context.BuiltinSuccessCap = requestedOffset
	})

	require.True(t, next == wantNext, "page at the explicit nonzero offset must match the exact expected character range")
	require.True(t, first == wantFirst, "page at offset zero must end at the fixture's character break")
	require.True(t, first+next == source, "the two actual pages must reproduce the source exactly, with no gaps or repeats")
}
