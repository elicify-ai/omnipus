//go:build linux || darwin

package gateway

// D3-6/F06/B3S-14 define executable-bit acceptance on Linux and macOS.
// This row has no Windows permission-bit promise; portable lookup rows are
// in packages_r13_disk_executables_test.go, without a platform constraint.

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestR13Gateway_RealSkillImportRestoresOnlyListedExecutableModes(t *testing.T) {
	const slug = "r13-executable"
	const prefix = "omnipus/skills/" + slug + "/"
	md := []byte("---\nname: r13-executable\ndescription: Tests package executable modes without running scripts.\n---\n# Executable fixture\n")
	run := []byte("#!/bin/sh\nprintf 'synthetic listed script\\n'\n")
	other := []byte("#!/bin/sh\nprintf 'synthetic unlisted script\\n'\n")
	notes := []byte("synthetic non-executable notes\n")
	f := newB8GatewayFixture(t, false)
	bundle := r13ExecutableBundle(t, b8BundleElement{
		Element: omnpkg.ManifestElement{Type: "skill", SourceID: slug, Name: slug, Executable: []string{prefix + "scripts/run.sh"}},
		Files: map[string][]byte{
			prefix + "SKILL.md":         md,
			prefix + "scripts/run.sh":   run,
			prefix + "scripts/other.sh": other,
			prefix + "notes.md":         notes,
		},
	})
	// The independent tar helper emits every file0644. The only source for
	// the installed executable bit is the literal manifest list, not the tar.
	b8UploadBundle(t, f, bundle)
	preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
	require.Equal(t, "add", string(b8Row(t, preview.Items, "skill:"+slug).Action))
	applied := b8Apply(t, f, f.first, "new", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, applied.Code, "real gateway apply with real DiskPayloadSource; body=%s", applied.Body)
	root := filepath.Join(f.api.homePath, "skills", slug)
	for _, tc := range []struct {
		name string
		body []byte
		mode os.FileMode
	}{
		{"scripts/run.sh", run, 0o755},
		{"scripts/other.sh", other, 0o644},
		{"notes.md", notes, 0o644},
		{"SKILL.md", md, 0o644},
	} {
		path := filepath.Join(root, filepath.FromSlash(tc.name))
		require.Equal(t, tc.body, fileBytes(t, path), "literal supplied bytes survive the real skills pipeline: %s", tc.name)
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.True(t, info.Mode().IsRegular())
		require.Equal(t, tc.mode, info.Mode().Perm(), "D3-6: listed0755, all other supplied files0644: %s", tc.name)
	}
}
