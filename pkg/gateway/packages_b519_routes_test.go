package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB519GatewayMemorySideChannels(t *testing.T) {
	t.Run("disclosed_payload_survives_without_metadata_audit_or_log_leaks", func(t *testing.T) {
		usePackageSeams(t)
		f := b519Fixture(t)
		f.export(t)
		f.upload(t)
		// Real replan route as well as the upload's provisional preview.
		got := b519Call(t, f.target, http.MethodPost, "/api/v1/packages/import/"+f.preview.StagingId+"/preview",
			[]byte(`{"mode":"new","decisions":[]}`))
		f.response(t, "replan", got)
		if assert.Equal(t, http.StatusOK, got.Code, "B5-13/base 2.3 real preview; body=%s", got.Body) {
			var preview gen.PackageImportPreview
			require.NoError(t, json.Unmarshal(got.Body, &preview))
			b519Rows(t, "replan preview", preview.Items, f, "add")
		}
		applied, paths := b519Apply(t, f, false)
		require.Equal(t, http.StatusOK, applied.Code, "B5-19 actual import; body=%s", applied.Body)
		var result gen.PackageImportResult
		require.NoError(t, json.Unmarshal(applied.Body, &result))
		b519Rows(t, "apply result", result.Items, f, "add")
		j := f.journal(t, "committed", "done")
		after := f.imported(t, j)
		sort.Strings(paths)
		sort.Strings(after)
		require.Equal(t, paths, after, "the same four canary-bearing files survive publication")
		read := b519Call(t, f.target, http.MethodGet, "/api/v1/packages/import/"+f.preview.StagingId, nil)
		f.response(t, "result-readback", read)
		require.Equal(t, http.StatusOK, read.Code)
		var state gen.PackageImportState
		require.NoError(t, json.Unmarshal(read.Body, &state))
		require.Equal(t, "committed", string(state.State))
		require.NotNil(t, state.Result, "real committed result is served after a reload")
		b519Rows(t, "result readback", state.Result.Items, f, "add")
		f.audit(t, f.target, "import", "success", "committed")
		f.logs("apply-result-complete")
	})

	t.Run("fault_after_real_memory_write_keeps_rollback_answers_and_audit_value_free", func(t *testing.T) {
		usePackageSeams(t)
		f := b519Fixture(t)
		f.export(t)
		f.upload(t)
		// FinishApply retires an automatic rollback's journal. Observe its
		// real durable rolled_back checkpoint at the existing clock seam,
		// just before retention, returning the actual time unchanged.
		captured := false
		packageT5.Now = func() time.Time {
			now := time.Now()
			path := b2JournalPath(f.target.homePath, f.preview.StagingId)
			raw, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				return now // Before the real gateway has written E1.
			}
			require.NoError(t, err)
			var j omnpkg.JournalFile
			require.NoError(t, json.Unmarshal(raw, &j))
			if j.State == omnpkg.JournalRolledBack && !captured {
				captured = true
				f.journal(t, "rolled-back-before-retirement", "rolled_back")
			}
			return now
		}
		got, paths := b519Apply(t, f, true)
		er := requirePackageStatus(t, got, http.StatusInternalServerError, "import_rolled_back")
		require.NotNil(t, er.Details)
		var details gen.PackageImportUndoneDetails
		require.NoError(t, json.Unmarshal(b519JSON(t, *er.Details), &details))
		reason, failed := "step_failed", "agent:"+b519Writer
		require.Equal(t, &reason, details.Reason)
		require.Equal(t, &failed, details.FailedRef, "the injected fault is publication, AFTER both owners' memory writes")
		assert.NotNil(t, details.RemovedItems, "B5-S-20/base: real removed memory rows are part of the undone answer")
		if details.RemovedItems != nil {
			refs := make([]string, 0, len(f.refs()))
			for _, row := range *details.RemovedItems {
				if row.Kind == "agent_memory" {
					refs = append(refs, row.Ref)
					owner := strings.TrimPrefix(row.Ref, "agent_memory:")
					assert.Equal(t, &owner, row.Owner, "undone memory row retains its owner")
				}
			}
			sort.Strings(refs)
			assert.Equal(t, f.refs(), refs, "the answer observes the memory that was actually undone")
		}
		for _, path := range paths {
			_, err := os.Lstat(path)
			require.ErrorIs(t, err, os.ErrNotExist, "real rollback removes its imported payload, not just its rows")
		}
		require.True(t, captured, "B5-19 rollback journal was scanned before real retention, not replaced by a synthetic journal")
		f.audit(t, f.target, "import", "rolled_back", "rolled-back")
		f.logs("rollback-complete")
	})

	t.Run("invalid_note_422_carries_identity_not_malformed_field_secrets", func(t *testing.T) {
		usePackageSeams(t)
		f := b519Fixture(t)
		f.export(t)
		f.target = b519API(t, filepath.Join(f.dir, "target"))
		path := "omnipus/memory/agent/" + b519Writer + "/memories/n1.md"
		bad := b519InvalidNote(t, f, path)
		got := callPackageImport(t, f.target, bad)
		f.response(t, "invalid-note", got)
		er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "invalid_element")
		require.NotNil(t, er.Details)
		require.Equal(t, "agent_memory", (*er.Details)["element_type"], "B5-11 typed memory refusal")
		require.Equal(t, "agent_memory:agent:"+b519Writer, (*er.Details)["element"])
		require.Equal(t, path, (*er.Details)["file"])
		f.audit(t, f.target, "upload", "", "invalid-note")
		f.logs("invalid-note-complete")
	})
}

// Observation/fault injection at the existing publication seam leaves real
// memory Write/Undo and the file audit logger intact. Reload alone is stubbed
// at the live-service boundary: this is not a recall/UAT claim.
func b519Apply(t *testing.T, f *b519Flow, failPublish bool) (packageHTTP, []string) {
	t.Helper()
	require.Nil(t, packageT5.Kinds, "the registered production memory kind is real")
	require.Nil(t, packageT5.AuditWrite, "actual audit writes must not be mocked")
	packageT5.Reload = func() (bool, error) { return true, nil }
	calls := 0
	var paths []string
	packageT5.PublishRename = func(_, _ string) error {
		calls++
		j := f.journal(t, "before-publication", "started")
		paths = f.imported(t, j)
		f.logs("after-memory-before-publication")
		if failPublish {
			return errors.New("b519 injected publication fault after memory write")
		}
		return nil
	}
	destination := createWorkspaceViaAPI(t, f.target, "Destination", "")
	got := callPackageApply(t, f.target, f.preview.StagingId, b2ApplyBody(t, destination))
	f.response(t, "apply", got)
	require.Equal(t, 1, calls, "one real publication reaches the seam AFTER all four memory payload files exist")
	return got, paths
}

func b519InvalidNote(t *testing.T, f *b519Flow, path string) []byte {
	t.Helper()
	// Independently rebuild the transport envelope. Deliberately change only
	// the required id, preserving title/body/unknown-key/confidence canaries.
	parts := append([]tarPart(nil), f.parts...)
	bad := bytes.Replace(f.payload[path], []byte("id: n1\n"), []byte("id: CANARY_INVALID_ID\n"), 1)
	require.NotEqual(t, f.payload[path], bad, "invalid-note fixture really changes the id")
	require.Contains(t, b519Leaks(bad), "CANARY_INVALID_ID", "negative control: the malformed value is in the submitted payload")
	files, ok := f.manifest["files"].(map[string]any)
	require.True(t, ok)
	files[path] = map[string]any{"sha256": sha256hex(bad), "size": len(bad)}
	for i := range parts {
		if parts[i].name == path {
			parts[i].body = bad
		}
	}
	elements, ok := f.manifest["elements"].([]any)
	require.True(t, ok)
	for _, value := range elements {
		el, ok := value.(map[string]any)
		require.True(t, ok)
		if el["ref"] == "agent_memory:agent:"+b519Writer {
			var size int
			for name, raw := range f.payload {
				if strings.HasPrefix(name, "omnipus/memory/agent/"+b519Writer+"/") {
					if name == path {
						raw = bad
					}
					size += len(raw)
				}
			}
			el["bytes"] = size
		}
	}
	body := b2GatewayRender(t, parts, f.manifest)
	b519Put(t, filepath.Join(f.dir, "invalid-note.omnpkg"), body)
	return body
}

func TestB519CanaryScannerPositiveControl(t *testing.T) {
	for _, canary := range b519Canaries {
		require.Equal(t, []string{canary}, b519Leaks(b519JSON(t, map[string]string{"accidental_free_text": canary})),
			"same exact scanner used for real side channels must detect %s", canary)
	}
	require.Equal(t, []string{}, b519Leaks([]byte(`{"name":"Memory","notes":1,"file_count":2,"bytes":300}`)))
}
