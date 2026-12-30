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

const (
	filterFixtureSlug = "paging-filter-fixture"
	replacedMarker    = "[FILTERED]"
)

var firstPageNotice = regexp.MustCompile(`^Part of this skill: characters ([0-9]+) to ([0-9]+) of ([0-9]+)\. Read the rest before you start: Skill with name "paging-filter-fixture" and offset ([0-9]+)\.$`)

// numberedOrdinaryText builds short numbered blocks so a missing or a repeated
// part of the text would show.
func numberedOrdinaryText(first, count int) string {
	var b strings.Builder
	for i := first; i < first+count; i++ {
		b.WriteString(fmt.Sprintf("step %04d: ordinary numbered text; ", i))
	}
	return b.String()
}

// replacementValue returns a 200-character value built from numbered groups
// whose 8-character sections are all different.
func replacementValue() string {
	var b strings.Builder
	for i := 0; i < 25; i++ {
		b.WriteString(fmt.Sprintf("q%03d-%03d", i, i+300))
	}
	return b.String()
}

// firstPageBody strips the repeated continuation notice from a first page and
// returns the text between the notices with the next position and total.
func firstPageBody(t *testing.T, text string) (body string, next, total int) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	require.GreaterOrEqual(t, len(lines), 3, "first page has a notice above and below its text: %.120q", text)
	require.Equal(t, lines[0], lines[len(lines)-1], "first page repeats its notice at the bottom")
	m := firstPageNotice.FindStringSubmatch(lines[0])
	require.NotNil(t, m, "first page notice: %.160q", lines[0])
	var err error
	next, err = strconv.Atoi(m[4])
	require.NoError(t, err)
	total, err = strconv.Atoi(m[3])
	require.NoError(t, err)
	require.Equal(t, "0", m[1], "first page starts at character 0")
	require.Equal(t, strconv.Itoa(next-1), m[2], "inclusive end is one character before next")
	return strings.Join(lines[1:len(lines)-1], "\n"), next, total
}

// lastPageBody removes the closing end notice from a last page.
func lastPageBody(t *testing.T, text string) string {
	t.Helper()
	var body strings.Builder
	endNotice := false
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "end") && strings.Contains(lower, "skill") {
			endNotice = true
			continue
		}
		body.WriteString(line)
	}
	require.True(t, endNotice, "last page must announce the end of the skill: %.120q", text)
	return body.String()
}

// A value that gets replaced is filtered before the text is cut into pages,
// so no page carries a piece of it, even when the cut falls inside it.
func TestSkillPagingFiltersWholeValueBeforeCut(t *testing.T) {
	value := replacementValue()
	require.Equal(t, 200, utf8.RuneCountInString(value), "fixture: the value is 200 characters")
	before := numberedOrdinaryText(0, 40)
	after := numberedOrdinaryText(40, 12)
	content := before + value + after
	expected := before + replacedMarker + after
	expectedRunes := []rune(expected)

	// The first page ends at the Text limit; the value lies around that cut.
	start := utf8.RuneCountInString(before)
	end := start + utf8.RuneCountInString(value)
	textCap := start + 120
	messageCap := textCap + 600

	tool := NewSkillTool(5)
	tool.SetResolver(func(_ context.Context, name string) SkillLoadOutcome {
		if name != filterFixtureSlug {
			return SkillLoadOutcome{Status: SkillLoadNotFound}
		}
		return SkillLoadOutcome{Status: SkillLoadLoaded, Content: content, CanonicalSlug: name}
	}, nil, nil)
	filterCalls, filterHits := 0, 0
	tool.SetInstructionFilter(func(text string) string {
		filterCalls++
		filterHits += strings.Count(text, value)
		return strings.ReplaceAll(text, value, replacedMarker)
	})
	ctx := WithTextLimits(context.Background(), TextLimits{Text: textCap, Message: messageCap})

	first := tool.Execute(ctx, map[string]any{"name": filterFixtureSlug})
	require.NotNil(t, first)
	require.False(t, first.IsError, "first page must succeed: %.120q", first.ForLLM)
	page1, next, total := firstPageBody(t, first.ForLLM)
	t.Logf("start=%d next=%d end=%d", start, next, end)

	// The cut the first page reports lies inside the value.
	require.Less(t, start, next, "the cut must fall after the start of the value")
	require.Less(t, next, end, "the cut must fall before the end of the value")
	require.GreaterOrEqual(t, next, start+len(replacedMarker), "the replacement must be complete before the cut")
	require.Equal(t, textCap, next, "first page ends exactly at the Text limit")
	require.Equal(t, len(expectedRunes), total, "notice reports the length of the filtered text")
	require.Equal(t, 1, strings.Count(page1, replacedMarker), "first page shows the replacement exactly once, in full")

	second := tool.Execute(ctx, map[string]any{"name": filterFixtureSlug, "offset": float64(next)})
	require.NotNil(t, second)
	require.False(t, second.IsError, "second page must succeed: %.120q", second.ForLLM)
	page2 := lastPageBody(t, second.ForLLM)

	require.GreaterOrEqual(t, filterCalls, 1, "the filter runs on the page request")
	require.Equal(t, filterCalls, filterHits, "every filter call sees the whole value once")
	require.Equal(t, string(expectedRunes[:next]), page1, "first page is the filtered text up to the reported next position")
	require.Equal(t, string(expectedRunes[next:]), page2, "second page continues exactly where the first page ended")
	require.True(t, page1+page2 == expected, "both page bodies together must equal the filtered text exactly: got %d characters, want %d", len(page1)+len(page2), len(expected))

	seen := make(map[string]struct{})
	for i := 0; i+8 <= len(value); i++ {
		section := value[i : i+8]
		require.NotContains(t, before+after, section, "fixture: section %q appears in the ordinary text", section)
		seen[section] = struct{}{}
	}
	require.Len(t, seen, 193, "fixture: the value has 193 different 8-character sections")
	hits := 0
	for section := range seen {
		if strings.Contains(page1, section) || strings.Contains(page2, section) {
			hits++
		}
	}
	require.Equal(t, 0, hits, "no 8-character section of the value may appear in any page")
}
