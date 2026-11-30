//go:build goolm && stdjson

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// TestConfigWrite_CommitPoint, the pkg/gateway half (spec row 74; Skills & Tools
// C-19, W-01; revision 8 W6-01, revision 9 R7-01 and W7-01, revision 10 W8-01). The
// pkg/config half (UpdateConfigFile, CreateConfigFileIfAbsent and the load) is
// pkg/config/config_commit_point_red_test.go. This half drives the writers of the
// gateway through the three fileutil seams, each fault firing once:
//
//   - PATCH /security/permissions (this file),
//   - the system tool set_config, which saves through Deps.WithConfigOperation
//     (this file),
//   - PATCH /mcp-servers/{id}, changing an environment secret and header secrets
//     (config_commit_point_mcp_red_test.go),
//   - POST /mcp-servers, losing the name-collision check inside the config.json
//     lock (config_commit_point_mcp_red_test.go).
//
// Oracles, all from spec line 439 (Commit point): a fault before the rename is not
// saved, so the settings page answers 500 "Not saved: the settings file could not be
// written.", the stored bytes are unchanged and Deps.WithConfigOperation rolls back.
// A fault after the rename, or at the release of the lock after the rename, is saved:
// the change is stored and live, the error is logged at Error, nothing is rolled
// back, and the answer is 200 (or 503 when the change was saved but not applied).
// The credential rules of the MCP rows are spec lines 464 and 466 and the revision
// notes of W6-01, R7-01, W7-01 and W8-01.
//
// What the rows do not cover, and why:
//   - A 503 for a change that was saved but not applied: the start of these rows is
//     a partial gateway with no reload pipeline, which counts as applied, so the
//     rows accept 200 or 503 as the spec words it and never see a 503.
//   - Locks that cannot be taken, through these handlers: the pkg/config half owns
//     it (a not-saved answer is the same path as a fault before the rename).
//   - The genuine last-trigger Q-UPG1 refusal through PATCH /mcp-servers: it is
//     uwRowRefusedWritesNoSecretFirst of test 70 (no credential write is attempted,
//     both stored values read back unchanged); POST has no reachable Q-UPG1 case
//     and none is stubbed (revision 10, W8-01).
//   - Where the failed-restore sentence of PATCH /mcp-servers appears (Q-RESTORE-ANSWER):
//     spec line 464 says the failure is reported as today, row 74 says the answer
//     says it. The row accepts an Error line or the answer, never the word restored,
//     and logs which place carried it (observed on 2026-11-30: the Error line only;
//     the 500 answer is the fixed server-failure text).
//   - The status of a POST that did not save, or that lost the name check inside the
//     lock: the spec names none, so the rows assert that it is not a success and log
//     the status they saw (observed: 500 and 409).
//
// Mutation targets for CHECK (one narrow row each, one mutant at a time):
//   - rest_config.go::commitConfigUpdate returns the error of a committed write, or
//     the writer treats an error that wraps fileutil.ErrAfterCommit as not committed:
//     the after-the-rename and lock-release rows turn red;
//   - pkg/sysagent/tools/config_operation.go::Deps.WithConfigOperation keeps the
//     change of a refused save, or rolls back a committed one: the set_config rows;
//   - rest_mcp.go::patchMCPServer stops restoring the header snapshots, restores them
//     after a committed save, or restores the environment values too: the PATCH rows;
//   - the failed restore reported as a restore: the failed-restore row;
//   - rest_mcp.go::addMCPServer stores the credentials before the in-lock name check:
//     the collision row.
func TestConfigWrite_CommitPoint(t *testing.T) {
	t.Run("instrument_the_credential_store_writes_through_the_write_seam", cpInstrumentStoreSeam)
	t.Run("instrument_the_error_reader_returns_only_error_lines_after_its_mark", cpInstrumentErrorReader)
	t.Run("instrument_the_faults_fire_once_and_only_on_their_own_file", cpInstrumentFaults)
	t.Run("w01_permissions_control_saves_one_change_with_one_write", cpRowPermissionsControl)
	t.Run("w01_permissions_fault_before_the_rename_is_not_saved", cpRowPermissionsBeforeRename)
	t.Run("w01_permissions_fault_after_the_rename_is_saved", cpRowPermissionsAfterRename)
	t.Run("w01_permissions_fault_at_lock_release_is_saved", cpRowPermissionsUnlock)
	t.Run("w01_set_config_control_saves_and_installs_the_change", cpRowSetConfigControl)
	t.Run("w01_set_config_fault_before_the_rename_rolls_back", cpRowSetConfigBeforeRename)
	t.Run("w01_set_config_fault_after_the_rename_keeps_the_change", cpRowSetConfigAfterRename)
	t.Run("w01_set_config_fault_at_lock_release_keeps_the_change", cpRowSetConfigUnlock)
	cpMCPRows(t)
}

// ---------------------------------------------------------------------------
// Instrument rows: the kit sees what the rows below need it to see.

// cpInstrumentStoreSeam answers whether a write of the credential store passes the
// write seam. If it does not, a credential-store write fault cannot be injected
// without a production hook, and the MCP rows say so loudly.
func cpInstrumentStoreSeam(t *testing.T) {
	f := cpStart(t, nil)
	mark := f.hook.mark()
	require.NoError(t, f.store.Set("cp_instrument_value", "cp-instrument-first"), "fixture: the store takes a value")
	cfg, creds := f.hook.since(mark)
	if len(creds) == 0 {
		t.Fatal("BLOCKED: a write of the credential store does not pass fileutil.SetWriteFaultForTest, so no credential-store write fault can be injected - required by spec row 74, revision 8 (W6-01), the step that fails after the first credential write")
	}
	assert.Empty(t, cfg, "instrument: a credential write is not a write of config.json")
	assert.Len(t, creds, 1, "instrument: one Set is one write of credentials.json")

	f.hook.FailCredentialWrites(func(ordinal int, _ bool) error {
		if ordinal == 1 {
			return errCPCredential
		}
		return nil
	})
	err := f.store.Set("cp_instrument_value", "cp-instrument-second")
	require.Error(t, err, "instrument: the injected fault reaches the caller of Set")
	assert.Contains(t, err.Error(), errCPCredential.Error(), "instrument: the caller sees the injected text")
	require.NoError(t, f.store.Set("cp_instrument_value", "cp-instrument-third"), "instrument: only the first write after the call fails")
	assert.Equal(t, map[string]string{"cp_instrument_value": "cp-instrument-third"},
		uwReadCredentials(t, f.store, "cp_instrument_value"),
		"instrument: the failed write changed nothing and the later one stored its value")

	// A delete is a write of credentials.json too, so a row below that sees no
	// credential write has also seen no delete.
	mark = f.hook.mark()
	require.NoError(t, f.store.Delete("cp_instrument_value"), "fixture: the store deletes a value")
	_, creds = f.hook.since(mark)
	assert.Len(t, creds, 1, "instrument: one Delete is one write of credentials.json, so a row that sees none saw no delete")
}

// cpInstrumentErrorReader shows that the reader of Error lines returns a line
// written after its mark, and neither a line written before it nor a Warn line.
func cpInstrumentErrorReader(t *testing.T) {
	f := cpStart(t, nil)
	slog.Error("cp instrument: a line before the mark", "error", errors.New("cp-reader-before-the-mark"))
	mark := f.markLogs(t)
	slog.Warn("cp instrument: a Warn line after the mark", "error", errors.New("cp-reader-warn-line"))
	slog.Error("cp instrument: an Error line after the mark", "error", errors.New("cp-reader-after-the-mark"))
	lines := f.errorLines(t, mark)
	assert.NotEmpty(t, cpLinesWith(lines, errors.New("cp-reader-after-the-mark")),
		"instrument: the reader returns an Error line written after its mark; it returned %v", lines)
	assert.Empty(t, cpLinesWith(lines, errors.New("cp-reader-before-the-mark")),
		"instrument: a line written before the mark is not returned")
	assert.Empty(t, cpLinesWith(lines, errors.New("cp-reader-warn-line")),
		"instrument: a Warn line is not an Error line")
}

// cpInstrumentFaults shows that each fault fires once, only on its own file, and
// reaches the caller with its text; the writes store the bytes they were given.
func cpInstrumentFaults(t *testing.T) {
	f := cpStart(t, nil)
	cfg := f.stored(t)
	afterRename := cpFailAfterRename(t, f.cfgPath, errCPAfterRename)
	require.NoError(t, f.store.Set("cp_instrument_value", "cp-instrument-other-file"),
		"instrument: a write of another file does not fire the fault of config.json")
	assert.False(t, afterRename.Load(), "instrument: the fault of config.json did not fire on another file")
	err := fileutil.WriteFileAtomic(f.cfgPath, cfg, 0o600)
	require.ErrorIs(t, err, fileutil.ErrAfterCommit, "instrument: the fault after the rename is an after-commit error")
	assert.Contains(t, err.Error(), errCPAfterRename.Error(), "instrument: the error carries the injected text")
	assert.True(t, afterRename.Load(), "instrument: the fault fired on config.json")
	assert.NoError(t, fileutil.WriteFileAtomic(f.cfgPath, cfg, 0o600), "instrument: the fault fires once")
	assert.True(t, bytes.Equal(cfg, f.stored(t)), "instrument: the writes stored the bytes they were given")

	unlock := cpFailUnlock(t, f.cfgPath, errCPUnlock)
	lock := fileutil.SidecarLockPath(f.cfgPath)
	err = fileutil.WithFlock(lock, func() error { return nil })
	require.Error(t, err, "instrument: the fault at the release of the lock reaches the caller")
	assert.Contains(t, err.Error(), errCPUnlock.Error(), "instrument: the error carries the injected text")
	assert.True(t, unlock.Load(), "instrument: the fault fired at the release of config.json's lock")
	assert.NoError(t, fileutil.WithFlock(lock, func() error { return nil }), "instrument: the fault fires once")

	// The variant the rows use waits for the write: a release before any write
	// passes, the first release after a rename fails.
	gated := f.failUnlock(t, errCPUnlock)
	require.NoError(t, fileutil.WithFlock(lock, func() error { return nil }), "instrument: a release before any write passes")
	assert.False(t, gated.Load(), "instrument: the fault of the rows did not fire before a write")
	require.NoError(t, fileutil.WriteFileAtomic(f.cfgPath, cfg, 0o600), "fixture: a write of config.json")
	err = fileutil.WithFlock(lock, func() error { return nil })
	require.Error(t, err, "instrument: the first release after a rename fails")
	assert.Contains(t, err.Error(), errCPUnlock.Error(), "instrument: the error carries the injected text")
	assert.True(t, gated.Load(), "instrument: the fault of the rows fired")
	assert.NoError(t, fileutil.WithFlock(lock, func() error { return nil }), "instrument: and only once")
}

// ---------------------------------------------------------------------------
// PATCH /security/permissions.

const (
	cpSkill        = "alpha" // an installed user skill of nsSeedUserContent
	cpPermSentence = "Not saved: the settings file could not be written."
)

// cpPermissionLevel is the global level the settings page shows for the skill.
func cpPermissionLevel(t *testing.T, f *cpFix) string {
	t.Helper()
	return string(uwPermissions(t, f.st.api).SkillPolicies[cpSkill])
}

// cpOtherLevel is a level that differs from the one the page shows.
func cpOtherLevel(current string) string {
	if current == "allow" {
		return "deny"
	}
	return "allow"
}

func (f *cpFix) patchPermissions(level string) *httptest.ResponseRecorder {
	return nsPatch(f.st.api, `{"skill_policies":{"`+cpSkill+`":"`+level+`"}}`)
}

// cpErrorText is the text of an error answer.
func cpErrorText(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "the answer is an error object: %s", w.Body.String())
	return body.Error
}

// cpRowPermissionsControl is the control of the three rows below: the same request
// without a fault is saved by one write of config.json and nothing else.
func cpRowPermissionsControl(t *testing.T) {
	const why = "W-01 PATCH /security/permissions, control"
	f := cpStart(t, nil)
	before := f.stored(t)
	target := cpOtherLevel(cpPermissionLevel(t, f))
	mark := f.hook.mark()
	w := f.patchPermissions(target)
	require.Equal(t, http.StatusOK, w.Code, "%s: an ordinary change is saved; body %s", why, w.Body.String())
	cfg, creds := f.hook.since(mark)
	assert.Len(t, cfg, 1, "%s: the change is one write of config.json", why)
	assert.Empty(t, creds, "%s: the page writes no credential", why)
	cpDiffOnly(t, before, f.stored(t), "sandbox.skill_policies."+cpSkill, why)
	assert.Equal(t, target, cpPermissionLevel(t, f), "%s: the page shows the saved value", why)
}

// cpRowPermissionsBeforeRename: spec line 439, committed false with an error, not
// saved: the page answers 500 with the not-saved sentence, the stored file is
// unchanged and the page still shows the stored value.
func cpRowPermissionsBeforeRename(t *testing.T) {
	const why = "W-01 PATCH /security/permissions, fault before the rename"
	f := cpStart(t, nil)
	before := f.stored(t)
	was := cpPermissionLevel(t, f)
	f.hook.FailNextConfigWrite(errCPBeforeRename, nil)
	w := f.patchPermissions(cpOtherLevel(was))
	assert.Equal(t, http.StatusInternalServerError, w.Code, "%s: line 439, not saved, the page answers 500; body %s", why, w.Body.String())
	assert.Equal(t, cpPermSentence, cpErrorText(t, w), "%s: line 439, the answer is the not-saved sentence", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: line 439, the stored bytes are unchanged", why)
	assert.Equal(t, was, cpPermissionLevel(t, f), "%s: the page still shows the stored value", why)
	assert.True(t, f.hook.failed(), "%s: instrument, the injected fault fired", why)
}

// cpPermissionsCommitted is the shared body of the two saved rows: the change is
// stored and shown, the error is logged at Error, the answer is 200 or 503.
func cpPermissionsCommitted(t *testing.T, why string, inject func(f *cpFix) *atomic.Bool, cause error) {
	t.Helper()
	f := cpStart(t, nil)
	before := f.stored(t)
	target := cpOtherLevel(cpPermissionLevel(t, f))
	logs := f.markLogs(t)
	fired := inject(f)
	w := f.patchPermissions(target)
	t.Logf("observation: the page answered %d (the spec allows 200, or 503 when saved but not applied)", w.Code)
	assert.Contains(t, []int{http.StatusOK, http.StatusServiceUnavailable}, w.Code,
		"%s: line 439, saved: the page answers 200, or 503 when the change was saved but not applied; body %s", why, w.Body.String())
	cpDiffOnly(t, before, f.stored(t), "sandbox.skill_policies."+cpSkill, why)
	assert.Equal(t, target, cpPermissionLevel(t, f), "%s: line 439, the saved value is live, the page shows it", why)
	cpRequireErrorLine(t, f.errorLines(t, logs), cause, why)
	assert.True(t, fired.Load(), "%s: instrument, the injected fault fired", why)
}

func cpRowPermissionsAfterRename(t *testing.T) {
	cpPermissionsCommitted(t, "W-01 PATCH /security/permissions, fault after the rename",
		func(f *cpFix) *atomic.Bool { return cpFailAfterRename(t, f.cfgPath, errCPAfterRename) }, errCPAfterRename)
}

func cpRowPermissionsUnlock(t *testing.T) {
	cpPermissionsCommitted(t, "W-01 PATCH /security/permissions, fault at the release of the lock",
		func(f *cpFix) *atomic.Bool { return f.failUnlock(t, errCPUnlock) }, errCPUnlock)
}

// ---------------------------------------------------------------------------
// set_config through Deps.WithConfigOperation.

// cpMaxResults is the leaf the rows save: its stored value is 7 and the call sets 11.
const (
	cpMaxResultsLeaf = "tools.web.duckduckgo.max_results"
	cpMaxResultsOld  = 7
	cpMaxResultsNew  = 11
)

func cpLiveMaxResults(f *cpFix) int {
	return f.st.rc.agentLoop.GetConfig().Tools.Web.DuckDuckGo.MaxResults
}

// cpSetMaxResults is the real set_config tool saving the leaf.
func cpSetMaxResults(t *testing.T, f *cpFix) bool {
	t.Helper()
	res := dwxSet(t, f.dwsFixture, dwsMaxResultsKey, float64(cpMaxResultsNew))
	return res.IsError
}

func cpRowSetConfigControl(t *testing.T) {
	const why = "W-01 set_config, control"
	f := cpStart(t, nil)
	before := f.stored(t)
	require.Equal(t, cpMaxResultsOld, cpLiveMaxResults(f), "fixture (instrument): the live config holds the stored value")
	mark := f.hook.mark()
	require.False(t, cpSetMaxResults(t, f), "%s: an ordinary save is not refused", why)
	cfg, _ := f.hook.since(mark)
	assert.NotEmpty(t, cfg, "%s: the save writes config.json", why)
	cpDiffOnly(t, before, f.stored(t), cpMaxResultsLeaf, why)
	assert.Equal(t, "11", dwsMaxResults(dwDecode(t, f.stored(t))), "%s: the file holds the saved value", why)
	assert.Equal(t, cpMaxResultsNew, cpLiveMaxResults(f), "%s: the live config holds the saved value", why)
}

// cpRowSetConfigBeforeRename: spec line 439, not saved, Deps.WithConfigOperation
// rolls back: the call is an error, the file is unchanged and the live config
// still holds the value it held before the call.
func cpRowSetConfigBeforeRename(t *testing.T) {
	const why = "W-01 set_config, fault before the rename"
	f := cpStart(t, nil)
	before := f.stored(t)
	f.hook.FailNextConfigWrite(errCPBeforeRename, nil)
	assert.True(t, cpSetMaxResults(t, f), "%s: line 439, not saved, the call answers an error", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: line 439, the stored bytes are unchanged", why)
	assert.Equal(t, cpMaxResultsOld, cpLiveMaxResults(f), "%s: line 439, Deps.WithConfigOperation rolled back, the live config keeps the stored value", why)
	assert.True(t, f.hook.failed(), "%s: instrument, the injected fault fired", why)
}

// cpSetConfigCommitted is the shared body of the two saved rows: no error answer,
// the change stored and live, an Error line, nothing rolled back.
func cpSetConfigCommitted(t *testing.T, why string, inject func(f *cpFix) *atomic.Bool, cause error) {
	t.Helper()
	f := cpStart(t, nil)
	before := f.stored(t)
	logs := f.markLogs(t)
	fired := inject(f)
	assert.False(t, cpSetMaxResults(t, f), "%s: line 439, saved, the caller applies the change as saved and answers success", why)
	cpDiffOnly(t, before, f.stored(t), cpMaxResultsLeaf, why)
	assert.Equal(t, "11", dwsMaxResults(dwDecode(t, f.stored(t))), "%s: line 439, the new bytes are stored", why)
	assert.Equal(t, cpMaxResultsNew, cpLiveMaxResults(f), "%s: line 439, nothing is rolled back, the live config holds the saved value", why)
	cpRequireErrorLine(t, f.errorLines(t, logs), cause, why)
	assert.True(t, fired.Load(), "%s: instrument, the injected fault fired", why)
}

func cpRowSetConfigAfterRename(t *testing.T) {
	cpSetConfigCommitted(t, "W-01 set_config, fault after the rename",
		func(f *cpFix) *atomic.Bool { return cpFailAfterRename(t, f.cfgPath, errCPAfterRename) }, errCPAfterRename)
}

func cpRowSetConfigUnlock(t *testing.T) {
	cpSetConfigCommitted(t, "W-01 set_config, fault at the release of the lock",
		func(f *cpFix) *atomic.Bool { return f.failUnlock(t, errCPUnlock) }, errCPUnlock)
}
