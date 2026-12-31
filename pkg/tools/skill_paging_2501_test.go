//go:build goolm && stdjson

package tools

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// The resolver is the input boundary for
// this tool test: the real on-disk resolution and provider send are tested
// separately in the agent package. Here the real schema and Execute own paging.
func TestSkillPartsReassembleByCharacterOffset(t *testing.T) {
	const slug, size, requestedOffset = "paging-fixture", 150_000, 62_000
	// Interleave multibyte characters with ASCII to expose byte-indexed paging
	// while keeping the skill below the 256 KB skill file limit. Place distinct
	// emoji on both sides of the illustrative 62,000 cut as well.
	runes := make([]rune, 0, size)
	for i := 0; len(runes) < size; i++ {
		// Numbered blocks distinguish a dropped block from a repeated one.
		runes = append(runes, []rune(fmt.Sprintf("instruction-%06d/🧭/café/—/🙂;", i))...)
	}
	runes = runes[:size]
	copy(runes[requestedOffset-2:], []rune("¿🦊🌋é"))
	body := string(runes)

	tool := NewSkillTool(5)
	tool.SetResolver(func(_ context.Context, name string) SkillLoadOutcome {
		if name != slug {
			return SkillLoadOutcome{Status: SkillLoadNotFound}
		}
		return SkillLoadOutcome{Status: SkillLoadLoaded, Content: body, CanonicalSlug: slug}
	}, nil, nil)
	// Set the result ceiling, not the next offset. The tool
	// decides how to reserve space for both notices.
	const capChars = 64_000
	ctx := WithTextLimits(context.Background(), TextLimits{Text: capChars, Message: capChars})
	first := tool.Execute(ctx, map[string]any{"name": slug})
	zero := tool.Execute(ctx, map[string]any{"name": slug, "offset": float64(0)})
	probe := tool.Execute(ctx, map[string]any{"name": slug, "offset": float64(requestedOffset)})
	beyond := tool.Execute(ctx, map[string]any{"name": slug, "offset": float64(size + 1)})
	for _, row := range []struct {
		offset string
		result *ToolResult
	}{{"omitted", first}, {"0", zero}, {"62000", probe}, {"150001", beyond}} {
		require.NotNil(t, row.result, "Skill returned no result for offset %s", row.offset)
		t.Logf("offset=%s is_error=%t result_chars=%d exactly_full_source=%t same_as_omitted=%t starts=%.22q",
			row.offset, row.result.IsError, utf8.RuneCountInString(row.result.ForLLM), row.result.ForLLM == body,
			row.result.ForLLM == first.ForLLM, row.result.ForLLM)
	}
	props, ok := tool.Parameters()["properties"].(map[string]any)
	require.True(t, ok, "fixture: Skill has a model-facing parameter schema")
	if _, exists := props["offset"]; !exists {
		t.Fatal("BLOCKED: Skill character offset not implemented — long skills must be readable in parts; see the offset responses above")
	}
	require.NotContains(t, props, "length", "Skill accepts a character offset but no length input")
	require.False(t, first.IsError, "first page of an installed skill must succeed")
	require.True(t, first.ForLLM == zero.ForLLM && !zero.IsError, "omitted offset and explicit zero must return the same first part")
	if !beyond.IsError || !strings.Contains(beyond.ForLLM, strconv.Itoa(size)) {
		t.Errorf("Offset %d must return a plain error with the skill length %d; error=%t response starts %.70q", size+1, size, beyond.IsError, beyond.ForLLM)
	}

	partLine := regexp.MustCompile(`^Part of this skill: characters ([0-9]+) to ([0-9]+) of ([0-9]+)\. Read the rest before you start: Skill with name "paging-fixture" and offset ([0-9]+)\.$`)
	var assembled strings.Builder
	result := first
	for offset := 0; offset < size; {
		require.False(t, result.IsError, "part at offset %d should succeed: %.100q", offset, result.ForLLM)
		require.True(t, utf8.ValidString(result.ForLLM), "part at offset %d split a UTF-8 character", offset)
		require.LessOrEqual(t, utf8.RuneCountInString(result.ForLLM), capChars, "part at offset %d exceeded the call's result limit", offset)
		lines := strings.Split(strings.TrimSpace(result.ForLLM), "\n")
		require.GreaterOrEqual(t, len(lines), 2, "part at offset %d has no paging notice", offset)
		if m := partLine.FindStringSubmatch(lines[0]); m != nil {
			require.Equal(t, lines[0], lines[len(lines)-1], "non-final part at %d must repeat its continuation at the bottom", offset)
			require.Equal(t, strconv.Itoa(offset), m[1], "part starts at the requested character offset")
			require.Equal(t, strconv.Itoa(size), m[3], "notice reports the total in characters, not bytes")
			next, err := strconv.Atoi(m[4])
			require.NoError(t, err)
			require.Greater(t, next, offset, "continuation must advance")
			require.Less(t, next, size, "a non-final part must leave characters to read")
			require.Equal(t, strconv.Itoa(next-1), m[2], "inclusive end is one character before next offset")
			require.NotNil(t, result.CutText, "non-final part identifies its self-managed cut")
			require.True(t, result.CutText.Cut, "non-final part must keep the agent from cutting a hole in it")
			chunk := strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
			require.True(t, chunk == string(runes[offset:next]), "part %d..%d is not the exact source slice (got %d characters)", offset, next-1, utf8.RuneCountInString(chunk))
			assembled.WriteString(chunk)
			offset = next
			result = tool.Execute(ctx, map[string]any{"name": slug, "offset": float64(offset)})
			continue
		}
		// The last part must announce the end without requiring exact wording.
		var finalBody strings.Builder
		endNotice := false
		for _, line := range lines {
			lower := strings.ToLower(line)
			if strings.Contains(lower, "end") && strings.Contains(lower, "skill") {
				endNotice = true
			} else {
				finalBody.WriteString(line)
			}
		}
		require.True(t, endNotice, "last part at offset %d must identify the end of the skill", offset)
		require.True(t, finalBody.String() == string(runes[offset:]), "last part at offset %d must equal the remaining source characters", offset)
		assembled.WriteString(finalBody.String())
		break
	}
	require.True(t, assembled.String() == body, "concatenated parts must reproduce all %d characters exactly, including punctuation and emoji", size)
}
