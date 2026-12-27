package browser

// parity_s021_rows_test.go — the added scenarios of the long-pages group:
// S-021.7 (a password field reads as eight dots, whatever its length) and
// S-021.8 (an agent whose own limit for results is 10,000 characters reads
// /rows part by part, get text and snapshot). Oracles: FR-041's sentence
// "browser_get_text shows a password field as eight dots, whatever its
// length", FR-029's rule that a smaller agent limit makes the part shorter
// and names the from, and FR-021's rule that reading all parts in a row
// gives the whole text — never the read code's own behaviour.
//
// Planted mistake per row is named above each test.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S021_7_PasswordFieldReadsAsEightDots: five characters typed,
// then twenty — get text of the password field shows eight dots BOTH times,
// never the value (FR-041); the name typed on /form ("Anna") IS in the
// snapshot, because the snapshot returns field values as today.
//
// Planted mistake: one dot per character (a length leak), the real value in
// the result, or a snapshot that hides ordinary field values too.
func TestParity_S021_7_PasswordFieldReadsAsEightDots(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	t.Run("five characters", func(t *testing.T) {
		parityNavigate(t, registry, srv.MainURL("/login"))
		res := parityExec(t, registry, "browser_type",
			map[string]any{"selector": "#password", "text": "abcde"})
		require.False(t, res.IsError, "typing the short password must succeed; got: %s", res.ForLLM)

		res = parityExec(t, registry, "browser_get_text",
			map[string]any{"selector": "#password"})
		require.False(t, res.IsError, "reading the password field must succeed; got: %s", res.ForLLM)
		require.Equal(t, "••••••••", decodeJSON(t, res.ForLLM)["text"],
			"a password field reads as eight dots, whatever its length (FR-041)")
		require.NotContains(t, res.ForLLM, "abcde",
			"the value must not appear in the result (FR-041)")
	})

	t.Run("twenty characters", func(t *testing.T) {
		parityNavigate(t, registry, srv.MainURL("/login"))
		res := parityExec(t, registry, "browser_type",
			map[string]any{"selector": "#password", "text": "abcdefghijklmnopqrst"})
		require.False(t, res.IsError, "typing the long password must succeed; got: %s", res.ForLLM)

		res = parityExec(t, registry, "browser_get_text",
			map[string]any{"selector": "#password"})
		require.False(t, res.IsError, "reading the password field must succeed; got: %s", res.ForLLM)
		require.Equal(t, "••••••••", decodeJSON(t, res.ForLLM)["text"],
			"the dots are the same eight, whatever the length (FR-041)")
		require.NotContains(t, res.ForLLM, "abcdefghijklmnopqrst",
			"the value must not appear in the result (FR-041)")
	})

	t.Run("the snapshot still shows ordinary values", func(t *testing.T) {
		parityNavigate(t, registry, srv.MainURL("/form"))
		res := parityExec(t, registry, "browser_type",
			map[string]any{"selector": "#f-name", "text": "Anna"})
		require.False(t, res.IsError, "typing the name must succeed; got: %s", res.ForLLM)

		res = parityExec(t, registry, "browser_snapshot", map[string]any{})
		require.False(t, res.IsError, "the snapshot must succeed; got: %s", res.ForLLM)
		require.Contains(t, res.ForLLM, "Anna",
			"the snapshot returns field values by default (FR-041)")
	})
}

// s021PageParts reads a page part by part with the given limit, following
// the from each answer names, and returns the parts' texts. Each part is
// asserted to keep within the limit and to start exactly at the walked
// position — no gap and no character twice (FR-021).
func s021PageParts(t *testing.T, registry *tools.ToolRegistry, tool string,
	limits tools.TextLimits, readLimit int,
) []string {
	t.Helper()
	ctx := context.Background()
	if limits.Text > 0 || limits.Message > 0 {
		ctx = tools.WithTextLimits(ctx, limits)
	}

	var parts []string
	spanRe := regexp.MustCompile(`characters (\d+) to (\d+) of (\d+)`)
	goOnRe := regexp.MustCompile(`go on with from: (\d+)`)
	at := 0
	for round := 0; ; round++ {
		require.Less(t, round, 200, "the walk must end: a page of parts that never ends is a defect")
		args := map[string]any{"from": at}
		if tool == "browser_get_text" {
			// A read names its element; the snapshot takes no
			// element — it describes the whole page.
			args["selector"] = "body"
		}
		res := parityExecCtx(t, registry, tool, ctx, args)
		require.NotNil(t, res)
		require.False(t, res.IsError, "reading from %d must succeed; got: %s", at, res.ForLLM)

		// A read answers in JSON ({"part": ..., "text": ...}); the snapshot
		// answers in TEXT — the outline, and when cut one bracket line at the
		// end naming the part and the position to go on from (the
		// outline is not JSON). Both shapes name a cut with the same
		// "characters X to Y of Z" wording.
		var part, partName string
		if tool == "browser_get_text" {
			m := decodeJSON(t, res.ForLLM)
			partName, _ = m["part"].(string)
			part, _ = m["text"].(string)
		} else {
			text := res.ForLLM
			if idx := strings.LastIndex(text, "\n[characters "); idx >= 0 && strings.HasSuffix(text, "]") {
				partName = text[idx+2 : len(text)-1]
				text = text[:idx]
			}
			// A part that starts in the middle of a line begins with the mark
			// "...". The mark is not text of the page and doesn't count towards
			// the limit. No other part may begin with it.
			if at > 0 && !strings.HasSuffix(parts[len(parts)-1], "\n") {
				require.True(t, strings.HasPrefix(text, "..."),
					"the part from %d starts in the middle of a line and says so; got: %.80q", at, text)
				text = strings.TrimPrefix(text, "...")
			} else {
				require.False(t, strings.HasPrefix(text, "..."),
					"the part from %d starts a line, so it has no mark; got: %.80q", at, text)
			}
			part = text
		}
		if limits.Text > 0 {
			require.LessOrEqual(t, len([]rune(part)), readLimit,
				"every part keeps within the agent's own limit for results (FR-029)")
		}

		if partName != "" {
			span := spanRe.FindStringSubmatch(partName)
			require.NotNil(t, span,
				"a cut answer says which part it is; got: %q", partName)
			require.Equal(t, strconv.Itoa(at), span[1],
				"the part starts at the walked position — no gap, no character twice")
		}

		parts = append(parts, part)
		goOn := goOnRe.FindStringSubmatch(partName)
		if goOn == nil {
			break // the answer names no position to go on from: the end
		}
		next, err := strconv.Atoi(goOn[1])
		require.NoError(t, err)
		require.Greater(t, next, at, "the walk moves forward")
		at = next
	}
	return parts
}

// TestParity_S021_8_OwnResultLimit10000_PartsFit_AndTogetherEqualTheText: on
// /rows, an agent whose own limit for results is 10,000 characters reads the
// page again and again with the from each part names — get text and snapshot
// — and every part keeps within that limit, while all parts together equal
// the whole text exactly (spec S-021.8, FR-029: a smaller agent limit makes
// the part shorter, and the tool names the from that goes with it).
//
// Planted mistake: the tool ignores the agent's own limit (parts of the
// default size), a part that loses characters at the cut, or a walk that
// skips or repeats.
func TestParity_S021_8_OwnResultLimit10000_PartsFit_AndTogetherEqualTheText(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/rows"))

	needParam(t, registry, "browser_get_text", "from", "FR-021/S-021.8")
	needParam(t, registry, "browser_snapshot", "from", "FR-021/S-021.8")

	const ownLimit = 10000
	limits := tools.TextLimits{Text: ownLimit}

	t.Run("get text", func(t *testing.T) {
		want := parityPageText(t, registry)
		require.NotEmpty(t, want, "the page has text to read")
		var got strings.Builder
		for _, part := range s021PageParts(t, registry, "browser_get_text", limits, ownLimit) {
			got.WriteString(part)
		}
		require.Equal(t, want, got.String(),
			"all parts together equal the text exactly (spec S-021.8)")
	})

	t.Run("snapshot", func(t *testing.T) {
		// The whole description, read part by part at the tool's own default
		// size (no agent limit stamped) — the ground truth of what the
		// snapshot says about the page.
		want := strings.Join(s021PageParts(t, registry, "browser_snapshot", tools.TextLimits{}, 0), "")

		var got strings.Builder
		for _, part := range s021PageParts(t, registry, "browser_snapshot", limits, ownLimit) {
			got.WriteString(part)
		}
		require.Equal(t, want, got.String(),
			"all parts together equal the whole description exactly (spec S-021.8)")
	})
}
