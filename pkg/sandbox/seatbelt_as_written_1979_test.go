// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A listed path is rendered as written; a path that is not listed is rendered
// with its links resolved. Refs #1979.
func TestRenderSeatbeltProfile_ListedPathIsRenderedAsWritten(t *testing.T) {
	root := t.TempDir()
	plainDir := filepath.Join(root, "plain-target", "sub")
	listedDir := filepath.Join(root, "listed-target", "sub")
	require.NoError(t, os.MkdirAll(plainDir, 0o755))
	require.NoError(t, os.MkdirAll(listedDir, 0o755))

	plainLink := filepath.Join(root, "plain-link")
	listedLink := filepath.Join(root, "listed-link")
	require.NoError(t, os.Symlink(filepath.Join(root, "plain-target"), plainLink))
	require.NoError(t, os.Symlink(filepath.Join(root, "listed-target"), listedLink))

	plain := filepath.Join(plainLink, "sub")
	// Written with a "." element and a trailing slash, so that the cleaning
	// shows in the result.
	listed := listedLink + "/./sub/"

	out, err := renderSeatbeltProfile(SandboxPolicy{
		FilesystemRules: []PathRule{
			{Path: plain, Access: AccessRead},
			{Path: listed, Access: AccessRead},
		},
		AsWrittenPaths: []string{listed},
	})
	require.NoError(t, err)
	block := policyBlock(t, out)

	// Where the two paths lead. The temporary folder can itself lie behind a
	// link, so these are resolved, not joined.
	plainResolved, err := filepath.EvalSymlinks(plainDir)
	require.NoError(t, err)
	listedResolved, err := filepath.EvalSymlinks(listedDir)
	require.NoError(t, err)

	// The listed path: cleaned, otherwise as written.
	listedAsWritten := filepath.Join(listedLink, "sub")
	assert.Contains(t, block, `(allow file-read* (subpath "`+listedAsWritten+`"))`,
		"a listed path is rendered as written")
	assert.NotContains(t, block, `"`+listedResolved+`"`,
		"a listed path is rendered as written, not as where its link leads")
	assert.NotContains(t, block, `(literal "`+listedLink+`")`,
		"a listed path is rendered as written, with no allow for a link on its way")

	// The path that is not listed: its link resolved.
	assert.Contains(t, block, `(allow file-read* (subpath "`+plainResolved+`"))`,
		"a path that is not listed is rendered with its link resolved")
	assert.NotContains(t, block, `(subpath "`+plain+`")`,
		"a path that is not listed is not rendered as written")
}
