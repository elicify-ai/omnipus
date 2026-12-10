//go:build goolm && stdjson

package gateway

// #1094 founder Q4 / CA237, CodeQL 3417, 3418, 3430 and 3431.
// Oracle from the RED brief: retain the exact message and keys, with no raw
// LF/CR in any attribute. Capture raw records, not an already-escaped sink.
// Serial only: the existing package seams and slog capture are process-global.

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func codeQL1094ExportAPI(t *testing.T) *restAPI {
	t.Helper()
	usePackageSeams(t)
	// Preserve the real home as evidence, using the existing security fixture.
	api := packageSecurityAPI(t)
	seedListedAgent(t, api, config.AgentConfig{ID: specSourceID, Name: "Log safety control", Type: "custom"})
	// Valid IDs cannot carry LF/CR through the real resolver. The injected
	// process-edge errors below carry both instead; no validator is bypassed.
	return api
}

func TestCodeQL1094_ExportAuditFailureLogEscaped(t *testing.T) {
	api := codeQL1094ExportAPI(t)
	const faultText = "audit-1094\nsecond\rthird"
	audits := 0
	packageT5.AuditWrite = func(operation string, fields map[string]string) error {
		audits++
		require.Equal(t, "export", operation, "the fault must be the export audit, not setup")
		require.NotEmpty(t, fields["package_sha256"], "the real bundle must be finished before its audit fails")
		return errors.New(faultText)
	}

	logs := captureRedactionSlog(t)
	got := callPackageExport(t, api, `{"agent_ids":["`+specSourceID+`"]}`)
	require.Equal(t, 1, audits, "the real export reached the failing audit sink once")
	requirePackageStatus(t, got, http.StatusInternalServerError, "audit_failed")
	require.Empty(t, got.Hdr.Get("Content-Disposition"), "an unaudited bundle must not be downloaded")
	require.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream")
	record := codeQL2051RequireEscapedRecord(t, logs,
		"packages: export refused because the audit write failed", []string{"agent_ids", "error"})
	require.Contains(t, record.attrs["agent_ids"], specSourceID, "selected agent remains identifiable")
	require.Equal(t, `audit-1094\nsecond\rthird`, record.attrs["error"], "escape both breaks without dropping diagnostic text")
	codeQL2051RequireNoRawBreaks(t, logs)
}

// codeQL1094BodyFailure replaces only the HTTP transport write. Deadline
// capabilities remain real so the production long-operation wrapper can run.
type codeQL1094BodyFailure struct {
	*packageDeadlineRecorder
	err        error
	writeCalls int
}

func (w *codeQL1094BodyFailure) Write([]byte) (int, error) {
	w.writeCalls++
	return 0, w.err
}

func TestCodeQL1094_ExportBodyFailureLogEscaped(t *testing.T) {
	api := codeQL1094ExportAPI(t)
	audits := 0
	packageT5.AuditWrite = func(operation string, fields map[string]string) error {
		audits++
		require.Equal(t, "export", operation)
		require.NotEmpty(t, fields["package_sha256"])
		return nil
	}
	w := &codeQL1094BodyFailure{
		packageDeadlineRecorder: newPackageDeadlineRecorder(),
		err:                     errors.New("body-1094\nsecond\rthird"),
	}
	r := packageAuthRequest(t, http.MethodPost, "/api/v1/packages/export",
		strings.NewReader(`{"agent_ids":["`+specSourceID+`"]}`))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(putConfigSnapshot(r.Context(), api.agentLoop.GetConfig()))

	logs := captureRedactionSlog(t) // Enabled includes Debug: a filtered record must fail, not pass.
	packageRouteMux(t, api).ServeHTTP(w, r)

	require.Equal(t, 1, audits, "audit succeeded before the real bundle stream")
	require.Equal(t, http.StatusOK, w.Code, "streaming starts only after successful capture and audit")
	require.NotEmpty(t, w.Header().Get("Content-Disposition"), "this is a bundle write, not an error-body write")
	require.Positive(t, w.writeCalls, "the actual HTTP body write hit the transport fault")
	require.Zero(t, w.Body.Len(), "the failing transport delivered no body bytes")
	record := codeQL2051RequireEscapedRecord(t, logs,
		"packages: write export body failed", []string{"agent_ids", "error"})
	require.Contains(t, record.attrs["agent_ids"], specSourceID)
	require.Equal(t, `body-1094\nsecond\rthird`, record.attrs["error"], "escape both breaks without dropping diagnostic text")
	codeQL2051RequireNoRawBreaks(t, logs)
}

func TestCodeQL1094_UndoIncompleteLogEscaped(t *testing.T) {
	usePackageSeams(t)
	api := packageSecurityAPI(t)
	const stagingID = "10941094-1094-4094-8094-109410941094"
	dir := filepath.Join(api.packageStagingBase(), stagingID)
	require.NoError(t, os.MkdirAll(dir, 0o700)) // Retain the journal as evidence; no cleanup.
	host := api.newPackageHost("codeql1094-user", &omnpkg.RunContext{Op: omnpkg.RunOpUndo, UndoPolicy: omnpkg.UndoPerson})
	u := &packageUndoRun{
		a: api, ctx: packageCtx(t), id: stagingID, dir: dir, actor: "codeql1094-user", host: host,
		j:    omnpkg.JournalFile{State: omnpkg.JournalRollingBack, StagingID: stagingID, Version: omnpkg.JournalVersionItems},
		loop: omnpkg.NewImportLoop(host, nil, nil, nil, nil),
	}
	// Not driven through HTTP: valid imported file/path names reject LF/CR,
	// and the existing write/audit seams cannot supply an arbitrary leftover
	// name. Supply the failed outcome at the narrow answer-method boundary,
	// not a mock rollback. Journal, audit and response code remain real.
	u.fail("skill", "skill:leftover-1094", specSourceID,
		errors.New("remove-1094\nsecond\rthird"), "skill:leftover-1094\nsecond\rthird")
	u.fail("skill", "skill:leftover-1094", specSourceID, errors.New("checkpoint-1094\nsecond\rthird"))

	logs := captureRedactionSlog(t)
	w := newPackageDeadlineRecorder()
	u.answerIncomplete(w, nil, nil)

	requirePackageStatus(t, packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()},
		http.StatusInternalServerError, "import_rollback_incomplete")
	journal, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "the incomplete answer must really persist its journal")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, journal.State)
	require.Equal(t, omnpkg.UndoPerson, journal.UndoPolicy)
	const message = "packages: import undo incomplete"
	record := codeQL1618SingleRecord(t, logs, message)
	keys := []string{"agent_id", "errors", "failed_step", "leftovers", "staging_id"}
	require.Equal(t, keys, codeQL2051SortedKeys(record.attrs))
	// Observe these non-alerted attributes too; the valid inputs remain exact
	// and cannot conceal raw breaks behind the two deliberately tainted fields.
	require.Equal(t, specSourceID, record.attrs["agent_id"])
	require.Equal(t, "skill", record.attrs["failed_step"])
	require.Equal(t, stagingID, record.attrs["staging_id"])

	for _, key := range []string{"leftovers", "errors"} {
		t.Run(key, func(t *testing.T) {
			// Check each alerted field independently before the whole-record
			// helper, so neither field's failure can hide the other's RED proof.
			assert.NotContains(t, record.attrs[key], "\n", "%s must not carry a raw line break", key)
			assert.NotContains(t, record.attrs[key], "\r", "%s must not carry a raw carriage return", key)
			codeQL2051RequireEscapedRecord(t, logs, message, keys)
			if key == "leftovers" {
				require.Contains(t, record.attrs[key], `skill:leftover-1094\nsecond\rthird`)
			} else {
				require.Equal(t, `remove-1094\nsecond\rthird\ncheckpoint-1094\nsecond\rthird`, record.attrs[key],
					"escape both injected failures and errors.Join's separator, preserving their order")
			}
		})
	}
	codeQL2051RequireNoRawBreaks(t, logs)
}
