// Omnipus — reading links and tags around code blocks: which lines open and
// close a block. A line that opens a block with backticks has no further
// backtick behind the marks (with tildes that is allowed), and a line that
// closes a block has nothing but spaces and tabs, and the line ending, behind
// the marks (CommonMark, section "Fenced code blocks"; ruling of the Chief
// Architect, 2 Jan 2027).
//
// The notes are the ones the rename reads in
// pkg/knowledge/rename_fence_lines_test.go.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package propindex

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/records"
)

func TestFenceLines_LinksAndTagsOutsideCodeAreFound(t *testing.T) {
	cases := []struct {
		name  string
		links []string // display texts of the links in running text
		tags  []string
	}{
		{"closes-on-the-same-line", []string{"live", "live two"}, []string{"green", "blue"}},
		{"text-behind-closing-backticks", []string{"live"}, []string{"green"}},
		{"text-behind-closing-tildes", []string{"live"}, []string{"green"}},
		{"backtick-behind-opening-tildes", []string{"live"}, []string{"green"}},
		{"spaces-behind-closing-marks", []string{"live", "live two"}, []string{"green", "blue"}},
		{"tabs-behind-closing-marks", []string{"live", "live two"}, []string{"green", "blue"}},
		{"windows-line-endings-behind-closing-marks", []string{"live", "live two"}, []string{"green", "blue"}},
		{"no-break-space-behind-closing-marks", []string{"live", "live two"}, []string{"green", "blue"}},
		{"ideographic-space-behind-closing-marks", []string{"live", "live two"}, []string{"green", "blue"}},
		{"no-break-space-before-windows-line-ending", []string{"live"}, []string{"green"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("..", "..", "knowledge", "testdata", "link-fences", tc.name+".md"))
			if err != nil {
				t.Fatalf("reading the note: %v", err)
			}
			var links []string
			for _, l := range ExtractLinks(src) {
				links = append(links, l.Display)
			}
			if !slices.Equal(links, tc.links) {
				t.Errorf("links shown as %q, want %q", links, tc.links)
			}
			var tags []string
			for _, row := range ExtractTags(records.ParseRecord("note.md", src), src) {
				tags = append(tags, row.Tag)
			}
			if !slices.Equal(tags, tc.tags) {
				t.Errorf("tags %q, want %q", tags, tc.tags)
			}
		})
	}
}

// TestByteOrderMark_SearchReadsTheFirstLine: the invisible mark at the start
// of a note does not hide a code block on the first line, nor a link there.
func TestByteOrderMark_SearchReadsTheFirstLine(t *testing.T) {
	const mark = "\xEF\xBB\xBF"
	for name, src := range map[string]string{
		"code block with backticks": mark + "```\n[[A]]\n```\n[[B]]\n",
		"code block with tildes":    mark + "~~~\n[[A]]\n~~~\n[[B]]\n",
		"link on the first line":    mark + "[[B]] starts the note.\n",
	} {
		t.Run(name, func(t *testing.T) {
			var targets []string
			for _, l := range ExtractLinks([]byte(src)) {
				targets = append(targets, l.Target)
			}
			if !slices.Equal(targets, []string{"B"}) {
				t.Errorf("links to %q, want only B", targets)
			}
		})
	}
}
