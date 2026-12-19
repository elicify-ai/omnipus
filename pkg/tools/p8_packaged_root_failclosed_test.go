//go:build darwin || linux

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/stretchr/testify/require"
)

// p8RootFailClosedLayer builds the document layer packagedInterpreterRuns
// reads: the packaged runtime's root as given, and its bin with the fake
// interpreter, so the composed child PATH finds `python` there first.
func p8RootFailClosedLayer(t *testing.T, root, bin string) documentEnvLayer {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	layout, err := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "mia")
	require.NoError(t, err)
	layout.Packaged = documentruntime.PackagedRuntime{Root: root, Bin: bin, Python: filepath.Join(bin, "python")}
	return documentEnvLayer{layout: layout, ok: true}
}

// TestP8PackagedRootMustFullyResolve pins the fail-closed root contract of
// packagedInterpreterRuns (security-lead F1 on ce6a8f225): the probe
// exemption holds only when the packaged root fully resolves as an existing
// path. A root that cannot be fully resolved answers no, even when the
// realpath helper's lexical clean or missing-path walk-up would rebuild a
// path that contains the interpreter. The root vanishing between checks is
// a race no existing seam can force; the missing-component row is the case
// that reaches the helper and that the helper alone would accept.
func TestP8PackagedRootMustFullyResolve(t *testing.T) {
	realRoot := func(t *testing.T) (string, string) {
		t.Helper()
		root, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		bin := filepath.Join(root, "bin")
		writeFakeManagedPython(t, bin)
		return root, bin
	}

	t.Run("existing_root_answers_yes", func(t *testing.T) {
		root, bin := realRoot(t)
		doc := p8RootFailClosedLayer(t, root, bin)
		require.True(t, packagedInterpreterRuns("python", doc, environmentsetup.RuntimeEnv{}),
			"instrument: an existing, fully resolved root containing the interpreter keeps the exemption")
	})

	t.Run("symlinked_root_to_existing_root_answers_yes", func(t *testing.T) {
		root, bin := realRoot(t)
		link := filepath.Join(t.TempDir(), "root-link")
		require.NoError(t, os.Symlink(root, link))
		doc := p8RootFailClosedLayer(t, link, bin)
		require.True(t, packagedInterpreterRuns("python", doc, environmentsetup.RuntimeEnv{}),
			"a root reached through a stable symlink fully resolves, as with a direct EvalSymlinks")
	})

	t.Run("root_with_missing_component_answers_no", func(t *testing.T) {
		root, bin := realRoot(t)
		// Lexically this cleans to root, which contains the interpreter, but
		// "missing" does not exist, so the root cannot be fully resolved.
		unresolvable := root + string(filepath.Separator) + "missing" + string(filepath.Separator) + ".."
		_, statErr := os.Stat(unresolvable)
		require.ErrorIs(t, statErr, os.ErrNotExist, "instrument: the given root does not exist as a path")
		cleaned, err := resolvePathAgainstExistingAncestor(unresolvable)
		require.NoError(t, err)
		require.Equal(t, root, cleaned, "instrument: the helper alone rebuilds the root that contains the interpreter")
		doc := p8RootFailClosedLayer(t, unresolvable, bin)
		require.False(t, packagedInterpreterRuns("python", doc, environmentsetup.RuntimeEnv{}),
			"a root that cannot be fully resolved must not keep the probe exemption")
	})

	t.Run("missing_root_answers_no", func(t *testing.T) {
		_, bin := realRoot(t)
		missing := filepath.Join(t.TempDir(), "removed-root")
		doc := p8RootFailClosedLayer(t, missing, bin)
		require.False(t, packagedInterpreterRuns("python", doc, environmentsetup.RuntimeEnv{}),
			"a missing root must not keep the probe exemption")
	})

	t.Run("dangling_symlink_root_answers_no", func(t *testing.T) {
		_, bin := realRoot(t)
		link := filepath.Join(t.TempDir(), "dangling-root")
		require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "gone"), link))
		doc := p8RootFailClosedLayer(t, link, bin)
		require.False(t, packagedInterpreterRuns("python", doc, environmentsetup.RuntimeEnv{}),
			"a root whose symlink target is gone must not keep the probe exemption")
	})
}
