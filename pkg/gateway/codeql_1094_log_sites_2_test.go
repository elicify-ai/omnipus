//go:build goolm && stdjson

package gateway

// Round-2 oracle: retain each current message and complete key set, preserve
// diagnostic text, and escape both LF and CR before the raw slog record.
// Real upload/apply/kinds/journal paths run; only the existing filesystem write
// seam fails. Its diagnostic name comes from the real imported workspace, not
// an invented ID or a bypassed validator. Unmocked taint reachability remains
// an explicit OPEN in the private RED pack. Serial only: seams and slog are global.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	codeQL1094R2SourceID    = "log-round2-workspace"
	codeQL1094R2Ref         = "workspace:" + codeQL1094R2SourceID
	codeQL1094R2Name        = "Log round 2\nsecond\rthird"
	codeQL1094R2EscapedName = `Log round 2\nsecond\rthird`
)

func codeQL1094R2WorkspaceImport(t *testing.T) (*restAPI, gen.PackageImportPreview, string) {
	t.Helper()
	usePackageSeams(t)
	api := packageSecurityAPI(t) // Preserve the fixture home; no deletion cleanup.
	packageT5.Reload = func() (bool, error) { return true, nil }
	destination := createWorkspaceViaAPI(t, api, "Log round 2 destination", "")
	bundle := b8ExtendedBundle(t, nil, nil,
		b8WorkspaceElement(t, codeQL1094R2SourceID, codeQL1094R2Name, []string{}))
	got := callPackageImport(t, api, bundle)
	require.Equal(t, http.StatusCreated, got.Code, "the real upload must accept the display name; body=%s", got.Body)
	var preview gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &preview))
	require.NotEmpty(t, preview.StagingId)
	require.Equal(t, codeQL1094R2Ref, b8Row(t, preview.Items, codeQL1094R2Ref).Ref,
		"the real planner must retain the chosen workspace, not refuse setup")
	body, err := json.Marshal(gen.PackageImportApplyRequest{
		Mode: gen.PackageImportApplyRequestMode("new"), WorkspaceId: &destination,
	})
	require.NoError(t, err)
	return api, preview, string(body)
}

func TestCodeQL1094R2_ImportUndoLogEscaped(t *testing.T) {
	api, preview, body := codeQL1094R2WorkspaceImport(t)
	journalDir := filepath.Join(api.packageStagingBase(), preview.StagingId)
	faults := 0
	var failedPath string
	var rolledBack *omnpkg.JournalFile
	// A completed automatic undo retires its staging folder. Its STRICT
	// journal writer calls SyncDir after renaming, not the non-strict writer's
	// after-rename seam. Observe that real journal before normal retirement.
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != journalDir {
			return nil
		}
		saved, err := omnpkg.ReadJournal(journalDir)
		require.NoError(t, err, "observe the real journal after its atomic rename")
		if saved.State == omnpkg.JournalRolledBack {
			rolledBack = &saved
		}
		return nil
	}))
	t.Cleanup(fileutil.SetWriteFaultForTest(func(path string, data []byte) error {
		if filepath.Dir(path) != filepath.Join(api.homePath, "workspaces") || filepath.Ext(path) != ".json" || faults != 0 {
			return nil
		}
		var written workspace.Workspace
		require.NoError(t, json.Unmarshal(data, &written), "fault must intercept a real workspace record write")
		require.Equal(t, codeQL1094R2Name, written.Name, "the diagnostic carrier must come from the uploaded package")
		faults++
		failedPath = path
		return fmt.Errorf("codeql1094R2 workspace record failure: %s", written.Name)
	}))

	logs := captureRedactionSlog(t)
	got := callPackageApply(t, api, preview.StagingId, body)
	require.Equal(t, 1, faults, "the real phase-30 record write must reach the filesystem fault once")
	requirePackageStatus(t, got, http.StatusInternalServerError, "import_rolled_back")
	require.NotNil(t, rolledBack, "the real automatic undo must write its completed journal before retirement")
	require.Equal(t, omnpkg.JournalRolledBack, rolledBack.State)
	require.Empty(t, rolledBack.AgentIDs, "this legal workspace-only import must not invent agents")

	const message = "packages: import failed before the commit point; undoing it"
	keys := []string{"agent_ids", "error", "staging_id"}
	record := codeQL1618SingleRecord(t, logs, message)
	require.Equal(t, keys, codeQL2051SortedKeys(record.attrs))
	require.Equal(t, preview.StagingId, record.attrs["staging_id"], "the generated staging ID stays unchanged")
	// The error is the sole package-tainted attribute. Check both controls
	// independently before the whole-record helper so LF cannot hide CR.
	assert.NotContains(t, record.attrs["error"], "\n", "error must not carry a raw line break")
	assert.NotContains(t, record.attrs["error"], "\r", "error must not carry a raw carriage return")
	// Characterization of the existing wrappers, required by the preservation
	// brief; the escaped name is a literal oracle, never safeLogString output.
	assert.Equal(t, fmt.Sprintf("omnpkg: write %s: fileutil: write %q: codeql1094R2 workspace record failure: %s",
		codeQL1094R2Ref, failedPath, codeQL1094R2EscapedName), record.attrs["error"],
		"retain the complete step diagnostic, escaping only the injected breaks")
	codeQL2051RequireEscapedRecord(t, logs, message, keys)
	codeQL2051RequireNoRawBreaks(t, logs)
}

func TestCodeQL1094R2_KindPostCommitLogEscaped(t *testing.T) {
	api, preview, body := codeQL1094R2WorkspaceImport(t)
	journalDir := filepath.Join(api.packageStagingBase(), preview.StagingId)
	faults := 0
	var target string
	// The strict journal writer has already renamed the real bytes when the
	// directory-sync seam runs. Select only its committed baseline checkpoint.
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != journalDir || faults != 0 {
			return nil
		}
		pending, err := omnpkg.ReadJournal(journalDir)
		require.NoError(t, err, "fault selection reads the real journal after its rename")
		if pending.State != omnpkg.JournalCommitted {
			return nil
		}
		for _, item := range pending.Items {
			if item.Ref != codeQL1094R2Ref || len(item.Baseline) == 0 {
				continue
			}
			stored, err := workspace.ReadState(api.homePath, item.Target)
			require.NoError(t, err, "the workspace must really be stored before its baseline write fails")
			require.Equal(t, codeQL1094R2Name, stored.Workspace.Name,
				"the diagnostic carrier must come from the real imported record")
			target = item.Target
			faults++
			return fmt.Errorf("codeql1094R2 baseline storage failure: %s", stored.Workspace.Name)
		}
		return nil
	}))

	logs := captureRedactionSlog(t)
	got := callPackageApply(t, api, preview.StagingId, body)
	require.Equal(t, 1, faults, "the real committed baseline must hit the filesystem fault once")
	require.Equal(t, http.StatusOK, got.Code, "a failed finishing step must keep the committed import; body=%s", got.Body)
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	require.Empty(t, result.Created, "workspace-only import creates no agent")
	require.Equal(t, codeQL1094R2Ref, b8Row(t, result.Items, codeQL1094R2Ref).Ref)
	stored, err := workspace.ReadState(api.homePath, target)
	require.NoError(t, err, "the failure must not undo the committed workspace")
	require.Equal(t, codeQL1094R2Name, stored.Workspace.Name, "log escaping must never change stored user text")
	journal, err := omnpkg.ReadJournal(journalDir)
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalDone, journal.State, "later journal writes stay real after the one-shot fault")

	const message = "packages: a kind step after the commit point failed"
	keys := []string{"error", "staging_id"}
	record := codeQL1618SingleRecord(t, logs, message)
	require.Equal(t, keys, codeQL2051SortedKeys(record.attrs))
	require.Equal(t, preview.StagingId, record.attrs["staging_id"])
	assert.NotContains(t, record.attrs["error"], "\n", "error must not carry a raw line break")
	assert.NotContains(t, record.attrs["error"], "\r", "error must not carry a raw carriage return")
	// Characterization of the existing wrappers, separate from the independent
	// no-raw-controls oracle: retain all diagnostic content, not a constant.
	assert.Equal(t, fmt.Sprintf("omnpkg: checkpoint baseline: omnpkg: write journal: fileutil: sync dir %q: codeql1094R2 baseline storage failure: %s",
		journalDir, codeQL1094R2EscapedName), record.attrs["error"])
	codeQL2051RequireEscapedRecord(t, logs, message, keys)
	codeQL2051RequireNoRawBreaks(t, logs)
}
