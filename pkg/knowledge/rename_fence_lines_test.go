// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// rename_fence_lines_test.go — which lines open and close a code block, as
// CommonMark (section "Fenced code blocks") and the ruling of the Chief
// Architect (2 Jan 2027) define it: a line that opens a block with backticks
// has no further backtick behind the marks (with tildes that is allowed), and
// a line that closes a block has nothing but spaces and tabs (and the line
// ending, also a Windows one) behind the marks. A no-break space or an
// ideographic space is not one of them.
//
// The notes in testdata/link-fences are also read by the search side
// (pkg/records/propindex/links_fence_lines_test.go). A link shown as "live"
// is in running text and is renamed; a link shown as "code" is inside a code
// block and stays as written.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRename_LinesThatOpenAndCloseACodeBlock(t *testing.T) {
	for _, name := range []string{
		"closes-on-the-same-line",
		"text-behind-closing-backticks",
		"text-behind-closing-tildes",
		"backtick-behind-opening-tildes",
		"spaces-behind-closing-marks",
		"tabs-behind-closing-marks",
		"windows-line-endings-behind-closing-marks",
		"no-break-space-behind-closing-marks",
		"ideographic-space-behind-closing-marks",
		"no-break-space-before-windows-line-ending",
	} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("testdata", "link-fences", name+".md"))
			require.NoError(t, err)
			want := strings.ReplaceAll(string(src), "[[Old|live", "[[New|live")
			require.NotEqual(t, string(src), want, "the note must hold a link that a rename changes")

			dir, root := a2Collection(t, map[string]string{
				"Old.md":   "# Old\n",
				"links.md": string(src),
			})
			_, err = a2Renamer(t, root).Rename(RenameRequest{From: "Old.md", To: "New.md"})
			require.NoError(t, err)
			assert.Equal(t, want, a2Read(t, dir, "links.md"))
		})
	}
}
