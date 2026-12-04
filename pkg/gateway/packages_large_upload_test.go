package gateway

// packages_large_upload_test.go — LJT-11 (large files LJ-13, LJ-18, DLJ-6,
// DLJ-20, CA ruling 49): the upload route stages through omnpkg.StageUpload.
// The package is copied to the staging folder and unpacked into payload/;
// an element of a type this install does not import is never written; a
// disk-ledger refusal is 507 insufficient_disk with nothing copied and the
// staging released.

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestPackagesLargeUploadStagesOnDisk(t *testing.T) {
	t.Run("unpacks_the_package_and_never_writes_an_unregistered_kind", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		installRosterReload(t, api, nil)
		ws := createWorkspaceViaAPI(t, api, "Research", "notes")
		manifest, parts := s1bMixedParts(t, "future-widget", 2, true)
		pkg := s1bArchive(t, manifest, parts)
		_, inputFiles := decodePackageBytes(t, pkg)
		require.Equal(t, []byte(s1bOpaqueBody), inputFiles[s1bOpaquePath], "the unregistered element's file is in the upload")

		prev := stageUpload(t, api, pkg)
		dir := filepath.Join(api.homePath, "backups", ".staging", prev.StagingId)
		staged, err := os.ReadFile(filepath.Join(dir, omnpkg.StagedPackageName))
		require.NoError(t, err)
		require.Equal(t, pkg, staged, "the body is staged as sent")
		payload := filepath.Join(dir, omnpkg.StagedPayloadDir)
		el, ok := omnpkg.AgentElement(manifest)
		require.True(t, ok)
		for _, f := range el.Files {
			_, serr := os.Stat(filepath.Join(payload, filepath.FromSlash(f)))
			require.NoError(t, serr, "the agent's file %s is unpacked", f)
		}
		_, err = os.Lstat(filepath.Join(payload, filepath.FromSlash(s1bOpaquePath)))
		require.ErrorIs(t, err, os.ErrNotExist, "CA ruling 49: an unregistered kind's entry never appears on disk")

		got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
		require.Equal(t, http.StatusOK, got.Code, "the bundle applies; body=%s", got.Body)
		require.Len(t, decodeResult(t, got.Body).Created, 1)
		s1bRequireNoOpaquePayload(t, api.homePath)
	})

	t.Run("a_ledger_refusal_is_507_with_nothing_copied", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		pkg := validMainPackage(t)
		t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
			return int64(len(pkg)) + omnpkg.LedgerMarginBytes - 1, nil
		}))
		got, n := importViaRouteLimit(t, api, bytes.NewReader(pkg), int64(len(pkg)))
		er := requirePackageStatus(t, got, http.StatusInsufficientStorage, omnpkg.CodeInsufficientDisk)
		require.NotNil(t, er.Details)
		require.Equal(t, strconv.FormatInt(int64(len(pkg))+omnpkg.LedgerMarginBytes, 10), (*er.Details)["needed_bytes"])
		require.Zero(t, n, "no byte of the body is read")
		_, err := os.Stat(filepath.Join(api.homePath, "backups", ".staging"))
		require.ErrorIs(t, err, os.ErrNotExist, "the refused upload keeps no staging folder")
	})
	t.Run("a_registered_kind_with_a_bad_layout_is_refused_at_upload", func(t *testing.T) {
		// LJ-13: the upload runs every registered kind's checks on the
		// unpacked files (checkKindsOnDisk). The fixture the S1b unknown rows
		// used before skill was registered: its skills/writing/SKILL.md is
		// outside the skill layout, so the skill kind refuses it.
		api := packageAPI(t)
		before := snapshotHome(t, api.homePath)
		manifest, parts := s1bMixedParts(t, "skill", 1, false)
		got := callPackageImport(t, api, s1bArchive(t, manifest, parts))
		er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, omnpkg.CodeInvalidElement)
		require.NotNil(t, er.Details, "body=%s", got.Body)
		require.Equal(t, "skill", (*er.Details)["element_type"], "body=%s", got.Body)
		require.Equal(t, "writing", (*er.Details)["element"], "body=%s", got.Body)
		require.Equal(t, "file_layout", (*er.Details)["reason"], "body=%s", got.Body)
		require.Equal(t, s1bOpaquePath, (*er.Details)["file"], "body=%s", got.Body)
		require.Empty(t, packageStagingIDs(t, api.homePath), "the refused upload releases its staging")
		requireHomeUnchangedExcept(t, before, snapshotHome(t, api.homePath))
	})
}
