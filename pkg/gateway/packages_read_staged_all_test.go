package gateway

// packages_read_staged_all_test.go — readStagedPackageAll, the staged
// package reader of the kinds loop (epic #1094 landing 1, BE1's Renames
// merge hand-over (d)): the same reading and checks as the landed
// readStagedPackage, every element of every kind in manifest order, and an
// open payload source over the checked payload.

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestReadStagedPackageAll(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	installRosterReload(t, api, nil)
	manifest, parts := s1bMixedParts(t, "future-widget", 1, true)
	prev := stageUpload(t, api, s1bArchive(t, manifest, parts))
	dir, err := api.packageRegistry().Dir(prev.StagingId)
	require.NoError(t, err)
	path := filepath.Join(dir, packageFileInStaging)

	m, all, payload, src, err := readStagedPackageAll(path)
	require.NoError(t, err)
	require.NotNil(t, src)
	t.Cleanup(func() { require.NoError(t, src.Close()) })

	t.Run("every element of every kind in manifest order", func(t *testing.T) {
		require.Len(t, all, 2, "the unknown element and the agent")
		require.Equal(t, "future-widget", all[0].Type, "the unknown element comes first in this bundle")
		require.Equal(t, omnpkg.ElementTypeAgent, all[1].Type)
		require.Equal(t, specSourceID, all[1].SourceID)
	})

	t.Run("the same reading as the landed reader", func(t *testing.T) {
		m2, agents, payload2, err := readStagedPackage(path)
		require.NoError(t, err)
		require.Equal(t, m2, m, "the same manifest")
		require.Equal(t, payload2, payload, "the same agent files")
		require.Equal(t, agents, omnpkg.AgentElements(m), "the agent elements are the caller's AgentElements(m)")
	})

	t.Run("the source is open over the checked payload", func(t *testing.T) {
		require.NotEmpty(t, all[1].Files)
		name := all[1].Files[0]
		r, err := src.Open(name)
		require.NoError(t, err)
		body, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		require.Equal(t, payload[name], body, "the source reads the staged agent file")
	})

	t.Run("a missing package is an error and no source", func(t *testing.T) {
		m, all, payload, src, err := readStagedPackageAll(filepath.Join(t.TempDir(), packageFileInStaging))
		require.Error(t, err)
		require.Nil(t, m)
		require.Nil(t, all)
		require.Nil(t, payload)
		require.Nil(t, src)
	})
}
