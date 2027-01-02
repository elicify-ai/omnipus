// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// header_byte_order_mark_readers_test.go — two more readers of the header of a
// note that starts with the invisible UTF-8 byte order mark: replace_body
// leaves the header alone and replaces only text below it, and knowledge_read
// shows the properties and the body separately, as for a note without the
// mark.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplaceBody_NoteWithAByteOrderMarkKeepsItsHeader(t *testing.T) {
	const head = "\xEF\xBB\xBF---\ntitle: Deal\nnote: \"## Pricing\"\n---\n\nBody text.\n\n"
	const tail = "\n\nOld.\n"

	out, err := ReplaceBodyByAnchor("x.md", "## Pricing", "## Prices")([]byte(head + "## Pricing" + tail))

	require.NoError(t, err, "the words in the header are not text, so there is exactly one match")
	assert.Equal(t, head+"## Prices"+tail, string(out))
}

func TestReadTool_NoteWithAByteOrderMarkShowsHeaderAndBodySeparately(t *testing.T) {
	root := t.TempDir()
	readFixtureVault(t, root)
	const note = "---\ntype: deal\nstatus: won\nsegment: vendor\n---\nOnly this is the text.\n"
	for name, content := range map[string]string{"Plain.md": note, "Marked.md": "\xEF\xBB\xBF" + note} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "Deals", name), []byte(content), 0o600))
	}
	ctx, deps := readCtxAndDeps(t, root)
	read := func(args map[string]any) string {
		res := NewReadTool(deps).Execute(ctx, args)
		require.False(t, res.IsError, "unexpected error: %s", resultText(res))
		return resultText(res)
	}
	frontmatterLine := func(out string) string {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "FRONTMATTER") {
				return line
			}
		}
		return ""
	}

	plain := read(map[string]any{"path": "Deals/Plain.md"})
	marked := read(map[string]any{"path": "Deals/Marked.md"})
	require.True(t, strings.HasPrefix(frontmatterLine(plain), "FRONTMATTER (3"), "the note without the mark: %s", plain)
	assert.Equal(t, frontmatterLine(plain), frontmatterLine(marked), "%s", marked)
	assert.Contains(t, marked, "TYPE: deal")

	body := read(map[string]any{"path": "Deals/Marked.md", "include": []any{"body"}})
	assert.Contains(t, body, "Only this is the text.")
	assert.NotContains(t, body, "status: won", "the header is not part of the text")
	assert.NotContains(t, body, "---\ntype: deal", "the header is not part of the text")
}
