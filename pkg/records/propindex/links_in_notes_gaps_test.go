// Omnipus — gap tests for reading links and masking in notes: a backslash
// before an embed marker, an escaped display bar in a table embed, a longer
// backtick run that does not close a shorter span, and masking that keeps
// line breaks. Expected values come from the brief and the user guide, not
// from the current implementation's answers.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package propindex

import (
	"strings"
	"testing"
)

// TestEscapedEmbedMarkerIsNotALink: an odd number of backslashes before an
// embed marker makes only the `!` plain text, so the link after it is an
// ordinary link and not an embed; an even number leaves it an embed.
func TestEscapedEmbedMarkerIsNotALink(t *testing.T) {
	t.Run("backslash before an embed marker leaves an ordinary link", func(t *testing.T) {
		links := ExtractLinks([]byte("\\![[Off Embed]]\n"))
		assertLinkShapes(t, "backslash before embed marker", links, []linkShape{
			{Elem: 0, Target: "Off Embed", Heading: "", Display: "", Embed: false},
		})
	})

	t.Run("escaped backslash before an embed marker stays an embed", func(t *testing.T) {
		links := ExtractLinks([]byte("\\\\![[On Embed]]\n"))
		assertLinkShapes(t, "escaped backslash before embed marker", links, []linkShape{
			{Elem: 0, Target: "On Embed", Heading: "", Display: "", Embed: true},
		})
	})
}

// TestEmbedTableEscapedPipe: in a table cell the escaped display bar of an
// embed is not part of the target or heading, and the link stays an embed.
// Raw keeps the spelling as written.
func TestEmbedTableEscapedPipe(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		target  string
		heading string
		display string
	}{
		{
			name:    "name",
			input:   "![[Lantern\\|shown]]",
			target:  "Lantern",
			heading: "",
			display: "shown",
		},
		{
			name:    "folder path",
			input:   "![[garden/beds/Lantern\\|shown]]",
			target:  "garden/beds/Lantern",
			heading: "",
			display: "shown",
		},
		{
			name:    "name and heading",
			input:   "![[Lantern#Part\\|shown]]",
			target:  "Lantern",
			heading: "Part",
			display: "shown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "| " + tc.input + " |\n"
			links := ExtractLinks([]byte(src))
			assertLinkShapes(t, tc.name, links, []linkShape{
				{Elem: 0, Target: tc.target, Heading: tc.heading, Display: tc.display, Embed: true},
			})
			if links[0].Raw != tc.input {
				t.Errorf("Raw = %q, want %q (the spelling as written)", links[0].Raw, tc.input)
			}
		})
	}
}

// TestLongerBacktickRunDoesNotCloseShorterSpan: a code span is closed only by
// a run of the same length. A longer run does not close a shorter opening
// run, so the link and tag after the shorter run stay visible.
func TestLongerBacktickRunDoesNotCloseShorterSpan(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "single backtick opened, longer run follows",
			src:  "`open [[Lantern]] #green ```\n",
		},
		{
			name: "double backtick opened, longer run follows",
			src:  "``open [[Lantern]] #green ```\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			links := ExtractLinks([]byte(tc.src))
			assertLinkShapes(t, tc.name, links, []linkShape{
				{Elem: 0, Target: "Lantern", Heading: "", Display: "", Embed: false},
			})
			assertTagsExact(t, tc.name, tc.src, []TagRow{
				{Elem: 0, Tag: "green"},
			})
		})
	}
}

// TestMaskedBodyKeepsNewlinesAndOffsets: masking replaces characters and
// never deletes them. Every line break stays at its position and an inline
// code span crossing a line break is blanked on each line separately.
func TestMaskedBodyKeepsNewlinesAndOffsets(t *testing.T) {
	t.Run("inline span over two lines", func(t *testing.T) {
		const src = "start `code\nmore` end\n\n[[Lantern]] #green\n"
		const want = "start      \n      end\n\n[[Lantern]] #green\n"
		got := maskedBody([]byte(src))
		if len(got) != len(src) {
			t.Fatalf("masked length = %d, want %d (masking replaces, never deletes): masked %q",
				len(got), len(src), got)
		}
		if strings.Count(got, "\n") != strings.Count(src, "\n") {
			t.Fatalf("masked newline count = %d, want %d (each line break stays in place): masked %q",
				strings.Count(got, "\n"), strings.Count(src, "\n"), got)
		}
		if got != want {
			t.Fatalf("maskedBody = %q, want %q", got, want)
		}
	})

	t.Run("fenced block with blank lines", func(t *testing.T) {
		const src = "```\n[[Hidden]]\n\n[[Hidden2]]\n```\n\n[[Visible]]\n"
		const want = "\n\n\n\n\n\n[[Visible]]\n"
		got := maskedBody([]byte(src))
		if strings.Count(got, "\n") != strings.Count(src, "\n") {
			t.Fatalf("masked newline count = %d, want %d (each line break stays in place): masked %q",
				strings.Count(got, "\n"), strings.Count(src, "\n"), got)
		}
		if got != want {
			t.Fatalf("maskedBody = %q, want %q", got, want)
		}
	})
}
