//go:build goolm && stdjson

package tools

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/skills"
)

const (
	skillPagingSlug2505      = "paging-garden-fixture"
	skillPagingReader2505    = "garden-reader"
	skillPagingEndNotice2505 = "End of skill."
)

func TestSkillPagingEdges2505(t *testing.T) {
	t.Run("RejectsInvalidOffsets", func(t *testing.T) {
		// The schema specifies a nonnegative integer and requires a name.
		// Characterization test for the exact validation wording only.
		const invalidNumber = "Skill: use a whole-number character offset of zero or greater."
		for _, tc := range []struct {
			label string
			args  map[string]any
			want  string
		}{
			{"NegativeInteger", map[string]any{"name": skillPagingSlug2505, "offset": float64(-1)}, invalidNumber},
			{"Fraction", map[string]any{"name": skillPagingSlug2505, "offset": 1.5}, invalidNumber},
			{"MissingName", map[string]any{"query": "garden pots", "offset": float64(1)}, "Skill: an offset requires the skill's exact slug in 'name'."},
		} {
			t.Run(tc.label, func(t *testing.T) {
				tool, ctx := newSkillPagingFixture2505(t, "Label the clay pots.")
				result := tool.Execute(ctx, tc.args)
				require.NotNil(t, result, "invalid offset must return a tool error")
				require.True(t, result.IsError, "invalid offset was accepted: %q", result.ForLLM)
				require.Equal(t, tc.want, result.ForLLM, "reject this offset for the specific validation reason")
			})
		}
	})

	t.Run("ReturnsOnlyEndNoticeAtBodyEnd", func(t *testing.T) {
		const body = "Label the café pots and water the 茶 plants."
		tool, ctx := newSkillPagingFixture2505(t, body)
		offset := utf8.RuneCountInString(body)
		result := tool.Execute(ctx, map[string]any{"name": skillPagingSlug2505, "offset": float64(offset)})
		require.NotNil(t, result, "exact body end must return a terminal result")
		require.False(t, result.IsError, "exact body end must be valid: %q", result.ForLLM)
		require.Equal(t, skillPagingEndNotice2505, result.ForLLM, "terminal result must have no instructions or continuation")
		require.Empty(t, result.ForUser, "terminal result must not carry a second text payload")
	})

	t.Run("DeniesContinuationForAnUngrantedCaller", func(t *testing.T) {
		const line = "Stack the blue garden pots."
		const firstPageTextLimit = 64 // Fits the opening line, not the whole fixture.
		body := strings.Repeat(line+"\n", 20) + "Put the watering can on the shelf."
		tool, ctx := newSkillPagingFixture2505(t, body)
		ctx = WithTextLimits(ctx, TextLimits{Text: firstPageTextLimit})
		first := tool.Execute(ctx, map[string]any{"name": skillPagingSlug2505})
		require.NotNil(t, first, "authorized caller must receive a first page")
		require.False(t, first.IsError, "normal grant must allow initial load: %q", first.ForLLM)
		notice, page, ok := strings.Cut(first.ForLLM, "\n")
		require.True(t, ok, "first page must carry a continuation notice above its instructions")
		require.True(t, strings.HasPrefix(page, line+"\n"), "first page must start with the fixture instructions after the notice")
		// Characterization of the notice syntax, used only to drive the next call.
		match := regexp.MustCompile(` and offset ([0-9]+)\.$`).FindStringSubmatch(notice)
		require.Len(t, match, 2, "first page must name a next character offset: %q", notice)
		next, err := strconv.Atoi(match[1])
		require.NoError(t, err, "continuation offset must parse as an integer")
		require.Greater(t, next, 0, "first page's continuation must advance")
		require.Less(t, next, utf8.RuneCountInString(body), "continuation must point to a real remaining portion")

		other := WithAgentID(ctx, "garden-observer") // No grant for this independent caller.
		denied := tool.Execute(other, map[string]any{"name": skillPagingSlug2505, "offset": float64(next)})
		require.NotNil(t, denied, "ungranted caller must receive a denial result")
		require.True(t, denied.IsError, "the first caller's grant must not authorize this continuation")
		// FR-021 specifies permission_denied and naming the skill. Exact prose
		// is characterization; the closed envelope rules out instruction text.
		require.JSONEq(t, `{
			"error":"permission_denied",
			"tool":"Skill",
			"message":"You are not granted the \"paging-garden-fixture\" skill.",
			"reason":"skill not granted to this agent",
			"permanent":true
		}`, denied.ForLLM, "continuation must return only the named-skill denial")
		require.Empty(t, denied.ForUser, "denied continuation must not return user-facing instruction text")
		require.Empty(t, denied.Hint, "denied continuation must not return a secondary text hint")
		require.NoError(t, denied.Err, "denial is carried only by the tool error envelope")
	})

	t.Run("DirectUnicodeJumpReturnsExactRemainingBytes", func(t *testing.T) {
		const tail = "Étagère: set out 茶 cups.\n\nFold the linen by the café tray."
		// Plenty of mixed-width text before the cut; it would need multiple
		// pages at this call's limit. No earlier call provides the offset.
		prefix := strings.Repeat("Sort café cups, then label 茶 jars. ", 512)
		tool, ctx := newSkillPagingFixture2505(t, prefix+tail)
		ctx = WithTextLimits(ctx, TextLimits{Text: utf8.RuneCountInString(tail)})
		offset := utf8.RuneCountInString(prefix)
		result := tool.Execute(ctx, map[string]any{"name": skillPagingSlug2505, "offset": float64(offset)})
		require.NotNil(t, result, "direct jump must return a result on its first call")
		require.False(t, result.IsError, "direct jump from a valid character offset failed: %q", result.ForLLM)
		// Remove only the terminal framing, never trim or normalize body bytes.
		instructions, terminal := strings.CutSuffix(result.ForLLM, "\n"+skillPagingEndNotice2505)
		require.True(t, terminal, "the complete suffix must end without another continuation")
		require.Equal(t, tail, instructions, "direct jump at Unicode character %d must return the exact fixture suffix bytes", offset)
	})

	t.Run("RejectsLimitBelowMinimumEnvelope", func(t *testing.T) {
		tool, ctx := newSkillPagingFixture2505(t, "Put the watering can under the bench.")
		// One character is positive (zero means unlimited) and cannot hold
		// even a paging notice, let alone notice plus instruction text.
		ctx = WithTextLimits(ctx, TextLimits{Message: 1})
		result := tool.Execute(ctx, map[string]any{"name": skillPagingSlug2505})
		require.NotNil(t, result, "an unserviceable limit must return a tool error")
		require.True(t, result.IsError, "must refuse a result limit below the minimum envelope")
		// Characterization test for exact cannot-fit wording only.
		require.Equal(t, "Skill: the result limit is too small to return a part. Increase the tool result limit or use a model with a larger context window.",
			result.ForLLM, "cannot-fit error must contain no partial instructions")
		require.Empty(t, result.ForUser, "cannot-fit error must not carry a second text payload")
		require.Empty(t, result.Hint, "cannot-fit error must not carry a secondary text hint")
		require.NoError(t, result.Err, "cannot-fit failure is carried only by the tool error envelope")
	})
}

// The fixture supplies an installed entry and per-caller grant lists. The
// production shelf resolver enforces the grant before the real file loader
// reads the body; the adapter translates its decision into the tool outcome.
func newSkillPagingFixture2505(t *testing.T, body string) (*SkillTool, context.Context) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), skillPagingSlug2505)
	require.NoError(t, os.Mkdir(dir, 0o700), "create skill fixture directory")
	path := filepath.Join(dir, "SKILL.md")
	const description = "Ordinary garden instructions"
	source := "---\nname: " + skillPagingSlug2505 + "\ndescription: " + description + "\n---\n\n" + body
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600), "write skill fixture")
	installed := []skills.SkillInfo{{ID: skillPagingSlug2505, Name: skillPagingSlug2505, Path: path, Source: "global", Description: description}}
	grants := map[string][]string{skillPagingReader2505: {skillPagingSlug2505}}
	tool := NewSkillTool(5) // Same search cap as the neighboring paging test.
	tool.SetResolver(func(ctx context.Context, name string) SkillLoadOutcome {
		if name != skillPagingSlug2505 {
			return SkillLoadOutcome{Status: SkillLoadNotFound}
		}
		allowed := grants[ToolAgentID(ctx)]
		resolved, ok, collision := skills.ResolveSkillName(installed, func(slug string) bool {
			return slices.Contains(allowed, slug)
		}, nil, name)
		require.Nil(t, collision, "single installed skill fixture must not have a name collision")
		if !ok {
			return SkillLoadOutcome{Status: SkillLoadDenied}
		}
		text, read := skills.LoadSkillFile(resolved.Path)
		require.True(t, read, "granted fixture instructions must be readable")
		return SkillLoadOutcome{Status: SkillLoadLoaded, Content: text, CanonicalSlug: resolved.Slug}
	}, nil, nil)
	return tool, WithAgentID(context.Background(), skillPagingReader2505)
}
