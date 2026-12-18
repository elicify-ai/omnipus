//go:build goolm && stdjson

package gateway

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Test 74, the MCP rows (Skills & Tools spec row 74, revision 8 W6-01, revision 9
// R7-01 and W7-01, revision 10 W8-01; spec lines 439, 464 and 466). Each row is a
// real PATCH or POST of /mcp-servers on the real handlers, with the credential
// store the start opened, and every credential write is seen through the one
// fileutil write seam (config_commit_point_kit_red_test.go).
//
// Oracles:
//   - a save that did not commit leaves config.json as it was and answers 500;
//     what the credential store holds afterwards is the spec's own list: PATCH
//     restores its header snapshots only, a PATCH environment value and a POST
//     value stay as written, and a failed header restore is reported as failed,
//     never as restored (line 464);
//   - a secret-only change needs no rename; a lock release error after it is
//     saved, answered as success and never rolled back (line 439, W7-01);
//   - a POST that loses the name check inside the lock has written and deleted
//     no credential, and the winning server's credentials read back unchanged
//     (revision 10, W8-01).
//
// What the rows do not assert, because the spec states no value:
//   - the sentence of a PATCH /mcp-servers answer: the sentence the spec names for
//     a save that did not commit is the settings page's (lines 353, 2841, 2967 and
//     2985), so these rows assert the status only;
//   - the status of a POST that did not save, and of one that lost the name check:
//     the rows assert only that it is not a success;
//   - the 503 of a saved-not-applied answer: the start has no reload pipeline.
//
// Not covered here: the Q-UPG1 refusal through PATCH. Row 74 says "the Q-UPG1
// refusal case is withdrawn" (founder decision Q39 A, 2026-11-30, with the start-up
// upgrade), so no row stubs it; POST never had a reachable one.
//
// Mutation targets for CHECK, one narrow row each:
//   - rest_mcp.go::patchMCPServer restores header snapshots after a committed save
//     (the after-the-rename and unlock rows), restores environment values too, or
//     deletes a name that did not exist before (the headers-only row);
//   - the failed restore appended to the error as "restored" (the failed-restore row);
//   - rest_mcp.go::addMCPServer stores before the name check or cleans up names it
//     did not write (the collision row), or deletes its values on a failed save
//     (the POST fault row);
//   - config.BeforeRename not run for an unchanged document (the secret-only rows).

const (
	cpOldEnv        = "cp-old-env-secret"
	cpOldHeader     = "cp-old-header-secret"
	cpNewEnv        = "cp-new-env-secret"
	cpNewHeader     = "cp-new-header-secret"
	cpExtraEnvKey   = "NEWKEY"
	cpExtraEnv      = "cp-new-extra-env-secret"
	cpOtherWriter   = "cp-other-writer-"
	cpMayDiffer     = "a stored header secret may now differ from before this request"
	cpMCPPostServer = "fresh"
	cpMCPRaceServer = "racing"
)

// The bodies of the PATCH requests. The first stores both old values and writes
// the reference names; the second changes both values and nothing else; the
// third also adds an environment name, so the document changes.
const (
	cpMCPSeedBody   = `{"env":{"API_KEY":"` + cpOldEnv + `"},"headers":{"Authorization":"` + cpOldHeader + `"}}`
	cpMCPSecretOnly = `{"env":{"API_KEY":"` + cpNewEnv + `"},"headers":{"Authorization":"` + cpNewHeader + `"}}`
	cpMCPWithNewKey = `{"env":{"API_KEY":"` + cpNewEnv + `","` + cpExtraEnvKey + `":"` + cpExtraEnv + `"},` +
		`"headers":{"Authorization":"` + cpNewHeader + `"}}`
)

// cpEnvCred and cpHeaderCred are the credential names of a server's secrets, in
// the pattern of uwEnvCredName and uwHeaderCredName.
func cpEnvCred(server, key string) string     { return "mcp_" + server + "_" + key }
func cpHeaderCred(server, name string) string { return "mcp_" + server + "_header_" + name }

func (f *cpFix) patchMCP(body string) *httptest.ResponseRecorder {
	handler := f.st.api.configSnapshotMiddleware(http.HandlerFunc(f.st.api.HandleMCPServers))
	return nsCall(handler.ServeHTTP, http.MethodPatch, "/api/v1/mcp-servers/"+nsServer, body)
}

func (f *cpFix) postMCP(body string) *httptest.ResponseRecorder {
	handler := f.st.api.configSnapshotMiddleware(http.HandlerFunc(f.st.api.HandleMCPServers))
	return nsCall(handler.ServeHTTP, http.MethodPost, "/api/v1/mcp-servers", body)
}

func cpPostBody(name, env, header string) string {
	return fmt.Sprintf(`{"name":%q,"transport":"stdio","command":"omnipus-cp-no-such-server",`+
		`"env":{"API_KEY":%q},"headers":{"Authorization":%q}}`, name, env, header)
}

// cpOldValues are the two secrets the seeding PATCH stores.
func cpOldValues() map[string]string {
	return map[string]string{uwEnvCredName: cpOldEnv, uwHeaderCredName: cpOldHeader}
}

// cpSeedMCP is a settled start whose server github holds the old values: the first
// PATCH stores both secrets and writes the two reference names, the form every
// later PATCH of the rows reads back. A failure here is the fixture's.
func cpSeedMCP(t *testing.T) *cpFix {
	t.Helper()
	f := cpStart(t, nil)
	w := f.patchMCP(cpMCPSeedBody)
	require.Equal(t, http.StatusOK, w.Code, "fixture: the seeding PATCH is saved; body %s", w.Body.String())
	require.Equal(t, cpOldValues(), f.readCreds(t, uwEnvCredName, uwHeaderCredName),
		"fixture (instrument): the seeding PATCH stored both old values")
	doc := dwDecode(t, f.stored(t))
	env, _ := dwAt(doc, "tools", "mcp", "servers", nsServer, "env_refs", "API_KEY")
	header, _ := dwAt(doc, "tools", "mcp", "servers", nsServer, "header_refs", "Authorization")
	require.Equal(t, uwEnvCredName, env, "fixture (instrument): the seeding PATCH wrote the environment reference")
	require.Equal(t, uwHeaderCredName, header, "fixture (instrument): the seeding PATCH wrote the header reference")
	return f
}

func cpMCPRows(t *testing.T) {
	t.Run("w6_01_mcp_patch_control_stores_both_secrets_and_writes_the_config", cpRowMCPPatchControl)
	t.Run("w6_01_mcp_patch_step_failing_after_the_first_credential_write_is_not_saved", cpRowMCPPatchStepFails)
	t.Run("w6_01_mcp_patch_fault_after_the_rename_keeps_values_and_config", cpRowMCPPatchAfterRename)
	t.Run("w6_01_mcp_patch_failed_header_restore_says_the_secret_may_differ", cpRowMCPPatchRestoreFails)
	t.Run("w6_01_mcp_patch_secret_only_change_needs_no_rename", cpRowMCPPatchSecretOnly)
	t.Run("w7_01_mcp_patch_secret_only_change_then_unlock_fault_is_saved", cpRowMCPPatchSecretOnlyUnlock)
	t.Run("r7_01_mcp_patch_fault_before_the_rename_restores_headers_only", cpRowMCPPatchHeadersOnly)
	t.Run("w8_01_mcp_post_control_stores_both_secrets_and_adds_the_server", cpRowMCPPostControl)
	t.Run("w8_01_mcp_post_losing_the_locked_name_check_touches_no_credential", cpRowMCPPostCollision)
	t.Run("r7_01_mcp_post_fault_before_the_rename_keeps_its_own_values_as_written", cpRowMCPPostFaultOwnValues)
	t.Run("r7_01_mcp_post_fault_before_the_rename_keeps_what_another_request_stored", cpRowMCPPostFault)
}

// cpRowMCPPatchControl: success, both secrets stored and config.json written, with
// reference names only (no secret value reaches the file).
func cpRowMCPPatchControl(t *testing.T) {
	const why = "W6-01 PATCH /mcp-servers/{id}, success"
	f := cpStart(t, nil)
	before := f.stored(t)
	mark := f.hook.mark()
	w := f.patchMCP(cpMCPSeedBody)
	require.Equal(t, http.StatusOK, w.Code, "%s: an ordinary change is saved; body %s", why, w.Body.String())
	assert.Equal(t, cpOldValues(), f.readCreds(t, uwEnvCredName, uwHeaderCredName), "%s: both secrets are stored", why)
	cfg, creds := f.hook.since(mark)
	assert.Len(t, cfg, 1, "%s: config.json is written once", why)
	assert.NotEmpty(t, creds, "%s: instrument, the credential writes of the request pass the seam", why)
	after := f.stored(t)
	assert.False(t, bytes.Equal(before, after), "%s: config.json is written", why)
	assert.NotContains(t, string(after), cpOldEnv, "%s: the environment secret is not stored in config.json", why)
	assert.NotContains(t, string(after), cpOldHeader, "%s: the header secret is not stored in config.json", why)
	doc := dwDecode(t, after)
	env, _ := dwAt(doc, "tools", "mcp", "servers", nsServer, "env_refs", "API_KEY")
	header, _ := dwAt(doc, "tools", "mcp", "servers", nsServer, "header_refs", "Authorization")
	assert.Equal(t, uwEnvCredName, env, "%s: config.json names the environment secret", why)
	assert.Equal(t, uwHeaderCredName, header, "%s: config.json names the header secret", why)
}

// cpRowMCPPatchStepFails: revision 8, a step failing after the first credential
// write. The environment secret is written first, the header secret second, and
// that second write fails. Not saved: 500, config.json unchanged and never
// written, the environment value stays as written (not restored, as today), and
// the header holds the old value the failing write did not change.
func cpRowMCPPatchStepFails(t *testing.T) {
	const why = "W6-01 PATCH /mcp-servers/{id}, a step failing after the first credential write"
	f := cpSeedMCP(t)
	before := f.stored(t)
	f.hook.FailCredentialWrites(func(ordinal int, _ bool) error {
		if ordinal == 2 {
			return errCPCredential
		}
		return nil
	})
	mark := f.hook.mark()
	logs := f.markLogs(t)
	w := f.patchMCP(cpMCPSecretOnly)
	assert.Equal(t, http.StatusInternalServerError, w.Code, "%s: line 439, not saved, the PATCH answers 500; body %s", why, w.Body.String())
	cfg, creds := f.hook.since(mark)
	assert.GreaterOrEqual(t, len(creds), 2, "%s: instrument, the step wrote the environment value and then tried the header value", why)
	assert.Empty(t, cfg, "%s: line 464, a step error means not saved: the write of config.json is never reached", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: not saved, the stored bytes are unchanged", why)
	got := f.readCreds(t, uwEnvCredName, uwHeaderCredName)
	assert.Equal(t, cpNewEnv, got[uwEnvCredName], "%s: line 464, a PATCH environment value is not restored, as today", why)
	assert.Equal(t, cpOldHeader, got[uwHeaderCredName], "%s: the header write that failed changed nothing", why)
	cpRequireErrorLine(t, f.errorLines(t, logs), errCPCredential, why)
}

// cpRowMCPPatchAfterRename: revision 8, an after-commit fault. The change adds an
// environment name, so a rename happens and then fails. Saved: no restore, the new
// values and the new config.json stay, the error is logged at Error.
func cpRowMCPPatchAfterRename(t *testing.T) {
	const why = "W6-01 PATCH /mcp-servers/{id}, a fault after the rename"
	f := cpSeedMCP(t)
	before := f.stored(t)
	logs := f.markLogs(t)
	fired := cpFailAfterRename(t, f.cfgPath, errCPAfterRename)
	w := f.patchMCP(cpMCPWithNewKey)
	t.Logf("observation: PATCH /mcp-servers answered %d after a fault after the rename (the spec allows 200, or 503 when saved but not applied)", w.Code)
	assert.Contains(t, []int{http.StatusOK, http.StatusServiceUnavailable}, w.Code,
		"%s: line 439, saved: 200, or 503 when saved but not applied; body %s", why, w.Body.String())
	cpDiffOnly(t, before, f.stored(t), "tools.mcp.servers."+nsServer+".env_refs."+cpExtraEnvKey, why)
	assert.Equal(t, map[string]string{uwEnvCredName: cpNewEnv, uwHeaderCredName: cpNewHeader, cpEnvCred(nsServer, cpExtraEnvKey): cpExtraEnv},
		f.readCreds(t, uwEnvCredName, uwHeaderCredName, cpEnvCred(nsServer, cpExtraEnvKey)),
		"%s: line 439 and 464, nothing is restored, the new values stay", why)
	cpRequireErrorLine(t, f.errorLines(t, logs), errCPAfterRename, why)
	assert.True(t, fired.Load(), "%s: instrument, the injected fault fired", why)
}

// cpRowMCPPatchRestoreFails: revision 8, the header restore itself failing. The
// write of config.json fails before the rename, so the handler restores the header
// snapshots, and every credential write after that failure fails. The spec says a
// stored header secret may now differ from before the request, never that it was
// restored (line 464); today the sentence reaches the Error log and the answer
// carries the fixed server-failure text, so the row accepts either place.
func cpRowMCPPatchRestoreFails(t *testing.T) {
	const why = "W6-01 PATCH /mcp-servers/{id}, the header restore itself failing"
	f := cpSeedMCP(t)
	before := f.stored(t)
	f.hook.FailNextConfigWrite(errCPBeforeRename, nil)
	f.hook.FailCredentialWrites(func(_ int, configFailed bool) error {
		if configFailed {
			return errCPRestore
		}
		return nil
	})
	logs := f.markLogs(t)
	w := f.patchMCP(cpMCPWithNewKey)
	assert.Equal(t, http.StatusInternalServerError, w.Code, "%s: line 439, not saved, the PATCH answers 500; body %s", why, w.Body.String())
	assert.True(t, f.hook.failed(), "%s: instrument, the write of config.json was failed", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: not saved, the stored bytes are unchanged", why)
	lines := f.errorLines(t, logs)
	cpRequireErrorLine(t, lines, errCPRestore, why)
	answer := strings.ToLower(w.Body.String())
	t.Logf("observation (Q-RESTORE-ANSWER): the sentence is in the answer: %v; in an Error line: %v; the answer body: %s",
		strings.Contains(answer, cpMayDiffer), len(cpLinesContaining(lines, cpMayDiffer)) > 0, w.Body.String())
	assert.True(t, strings.Contains(answer, cpMayDiffer) || len(cpLinesContaining(lines, cpMayDiffer)) > 0,
		"%s: line 464, a failed restore is reported as today: %s. Neither the answer nor an Error line says so.\nanswer: %s\nError lines:\n%s",
		why, cpMayDiffer, w.Body.String(), strings.Join(lines, "\n"))
	restored := regexp.MustCompile(`\brestored\b`)
	assert.False(t, restored.MatchString(answer), "%s: line 464, never reported as restored; the answer says %s", why, w.Body.String())
	for _, line := range lines {
		assert.False(t, restored.MatchString(line), "%s: line 464, never reported as restored; an Error line says %s", why, line)
	}
	assert.Equal(t, cpNewHeader, f.readCreds(t, uwHeaderCredName)[uwHeaderCredName],
		"%s: instrument, the restore failed, so the header still holds the value this request wrote", why)
}

// cpRowMCPPatchSecretOnly: revision 8, a secret-only change with byte-identical
// config. No rename (the document needed no write), the new values are stored and
// the answer is a success.
func cpRowMCPPatchSecretOnly(t *testing.T) {
	const why = "W6-01 PATCH /mcp-servers/{id}, a secret-only change"
	f := cpSeedMCP(t)
	before := f.stored(t)
	mark := f.hook.mark()
	w := f.patchMCP(cpMCPSecretOnly)
	require.Equal(t, http.StatusOK, w.Code, "%s: the change is saved; body %s", why, w.Body.String())
	cfg, creds := f.hook.since(mark)
	assert.Empty(t, cfg, "%s: line 439, the document needed no write, so no rename", why)
	assert.NotEmpty(t, creds, "%s: instrument, the credential writes of the request pass the seam", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: config.json is byte-identical", why)
	assert.Equal(t, map[string]string{uwEnvCredName: cpNewEnv, uwHeaderCredName: cpNewHeader},
		f.readCreds(t, uwEnvCredName, uwHeaderCredName), "%s: both new values are stored", why)
}

// cpRowMCPPatchSecretOnlyUnlock: revision 9, W7-01. The same secret-only change,
// and then the release of config.json's lock fails. Saved, logged at Error,
// answered as success, never rolled back.
func cpRowMCPPatchSecretOnlyUnlock(t *testing.T) {
	const why = "W7-01 PATCH /mcp-servers/{id}, a secret-only change followed by a lock release error"
	f := cpSeedMCP(t)
	before := f.stored(t)
	logs := f.markLogs(t)
	fired := f.failUnlock(t, errCPUnlock)
	mark := f.hook.mark()
	w := f.patchMCP(cpMCPSecretOnly)
	assert.Equal(t, http.StatusOK, w.Code, "%s: line 439, saved and answered as success; body %s", why, w.Body.String())
	assert.True(t, fired.Load(), "%s: instrument, the injected fault fired", why)
	cfg, _ := f.hook.since(mark)
	assert.Empty(t, cfg, "%s: no rename", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: config.json is byte-identical", why)
	assert.Equal(t, map[string]string{uwEnvCredName: cpNewEnv, uwHeaderCredName: cpNewHeader},
		f.readCreds(t, uwEnvCredName, uwHeaderCredName),
		"%s: line 439, never rolled back: both new values are stored", why)
	cpRequireErrorLine(t, f.errorLines(t, logs), errCPUnlock, why)
}

// cpRowMCPPatchHeadersOnly: revision 9, a fault before the rename restores headers
// only. While the write fails, another request stores a newer value under the
// environment name and under an environment name that did not exist before. Both
// survive (an environment value is not restored and nothing is deleted), and the
// header is restored to its old value.
func cpRowMCPPatchHeadersOnly(t *testing.T) {
	const why = "R7-01 PATCH /mcp-servers/{id}, a fault before the rename"
	f := cpSeedMCP(t)
	before := f.stored(t)
	extra := cpEnvCred(nsServer, cpExtraEnvKey)
	other := map[string]string{uwEnvCredName: cpOtherWriter + "env", extra: cpOtherWriter + "new-name"}
	f.hook.FailNextConfigWrite(errCPBeforeRename, func() {
		for name, value := range other {
			if err := f.store.Set(name, value); err != nil {
				t.Errorf("fixture: the other request could not store %s: %v", name, err)
			}
		}
	})
	w := f.patchMCP(cpMCPWithNewKey)
	assert.Equal(t, http.StatusInternalServerError, w.Code, "%s: line 439, not saved, the PATCH answers 500; body %s", why, w.Body.String())
	assert.True(t, f.hook.failed(), "%s: instrument, the write of config.json was failed", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: not saved, the stored bytes are unchanged", why)
	got := f.readCreds(t, uwEnvCredName, extra, uwHeaderCredName)
	assert.Equal(t, other[uwEnvCredName], got[uwEnvCredName],
		"%s: revision 9, an environment value another request stored meanwhile survives: it is not restored", why)
	assert.Equal(t, other[extra], got[extra],
		"%s: revision 9, a value another request stored under a name that did not exist before survives: nothing is deleted", why)
	assert.Equal(t, cpOldHeader, got[uwHeaderCredName], "%s: the header snapshot is restored, the one restore the PATCH has today", why)
}

// cpRowMCPPostControl is the control of the two POST rows: a POST that saves
// stores its secrets through the seam and adds the server with reference names.
func cpRowMCPPostControl(t *testing.T) {
	const why = "W8-01 POST /mcp-servers, success"
	f := cpStart(t, nil)
	envCred, headerCred := cpEnvCred(cpMCPPostServer, "API_KEY"), cpHeaderCred(cpMCPPostServer, "Authorization")
	mark := f.hook.mark()
	w := f.postMCP(cpPostBody(cpMCPPostServer, cpOldEnv, cpOldHeader))
	t.Logf("observation: POST /mcp-servers answered %d for a saved server (the contract names 200, the handler answers jsonCreated)", w.Code)
	require.True(t, w.Code >= 200 && w.Code < 300, "%s: a new server is added; status %d, body %s", why, w.Code, w.Body.String())
	cfg, creds := f.hook.since(mark)
	assert.Len(t, cfg, 1, "%s: config.json is written once", why)
	assert.NotEmpty(t, creds, "%s: instrument, the credential writes of the request pass the seam", why)
	assert.Equal(t, map[string]string{envCred: cpOldEnv, headerCred: cpOldHeader}, f.readCreds(t, envCred, headerCred),
		"%s: both secrets are stored", why)
	stored := f.stored(t)
	assert.NotContains(t, string(stored), cpOldEnv, "%s: the environment secret is not stored in config.json", why)
	assert.NotContains(t, string(stored), cpOldHeader, "%s: the header secret is not stored in config.json", why)
	server, _ := dwAt(dwDecode(t, stored), "tools", "mcp", "servers", cpMCPPostServer)
	assert.NotNil(t, server, "%s: config.json holds the new server", why)
}

// cpRowMCPPostCollision: revision 10, W8-01. A server of the same name is added to
// config.json by another writer after this POST's own check against the running
// config, so the check inside the lock finds it. The POST wrote no credential and
// deleted none, and the winner's credentials read back unchanged.
func cpRowMCPPostCollision(t *testing.T) {
	const why = "W8-01 POST /mcp-servers, losing the name check inside the lock"
	f := cpStart(t, nil)
	winnerEnv, winnerHeader := cpEnvCred(cpMCPRaceServer, "API_KEY"), cpHeaderCred(cpMCPRaceServer, "Authorization")
	winner := map[string]any{
		"enabled": true, "type": "stdio", "command": "omnipus-cp-winner",
		"env_refs":    map[string]any{"API_KEY": winnerEnv},
		"header_refs": map[string]any{"Authorization": winnerHeader},
	}
	_, err := config.UpdateConfigFile(f.cfgPath, dwsSetPath(winner, "tools", "mcp", "servers", cpMCPRaceServer))
	require.NoError(t, err, "fixture: the winner is added to config.json")
	seeded := map[string]string{winnerEnv: cpOtherWriter + "winner-env", winnerHeader: cpOtherWriter + "winner-header"}
	for name, value := range seeded {
		require.NoError(t, f.store.Set(name, value), "fixture: store the winner's credential %s", name)
	}
	_, live := f.st.rc.agentLoop.MCPServersSnapshot()[cpMCPRaceServer]
	require.False(t, live, "fixture (instrument): the running config does not know the winner, so the handler's own early check passes and the check inside the lock decides")
	before := f.stored(t)
	mark := f.hook.mark()
	unlocks := cpCountUnlocks(t, f.cfgPath)
	w := f.postMCP(cpPostBody(cpMCPRaceServer, cpOldEnv, cpOldHeader))
	t.Logf("observation: POST /mcp-servers answered %d after losing the name check inside the lock (the spec names no status); body %s", w.Code, w.Body.String())
	assert.GreaterOrEqual(t, unlocks.Load(), int32(1),
		"%s: instrument, the POST took the writer lock of config.json, so the name check that answered is the one inside it and not the early one", why)
	assert.True(t, w.Code >= 400, "%s: the POST lost the name check and is not a success; status %d, body %s", why, w.Code, w.Body.String())
	cfg, creds := f.hook.since(mark)
	assert.Empty(t, creds, "%s: revision 10, zero credential writes and zero deletes: a collision found before the step wrote nothing and deletes nothing", why)
	assert.Empty(t, cfg, "%s: no write of config.json", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: config.json is unchanged", why)
	assert.Equal(t, seeded, f.readCreds(t, winnerEnv, winnerHeader), "%s: the winning server's credential values read back unchanged", why)
}

// cpRowMCPPostFault: revision 9, a POST value stays as written. The write of
// config.json fails before the rename, and while it fails another request stores a
// value under each of the POST's credential names (names that did not exist before
// the POST). Both survive: the POST restores nothing and deletes nothing.
func cpRowMCPPostFault(t *testing.T) {
	const why = "R7-01 POST /mcp-servers, a fault before the rename"
	f := cpStart(t, nil)
	envCred, headerCred := cpEnvCred(cpMCPPostServer, "API_KEY"), cpHeaderCred(cpMCPPostServer, "Authorization")
	other := map[string]string{envCred: cpOtherWriter + "env", headerCred: cpOtherWriter + "header"}
	before := f.stored(t)
	f.hook.FailNextConfigWrite(errCPBeforeRename, func() {
		for name, value := range other {
			if err := f.store.Set(name, value); err != nil {
				t.Errorf("fixture: the other request could not store %s: %v", name, err)
			}
		}
	})
	w := f.postMCP(cpPostBody(cpMCPPostServer, cpOldEnv, cpOldHeader))
	assert.True(t, w.Code >= 400, "%s: line 439, not saved, the POST is not a success; status %d, body %s", why, w.Code, w.Body.String())
	assert.True(t, f.hook.failed(), "%s: instrument, the write of config.json was failed", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: not saved, the stored bytes are unchanged", why)
	assert.Equal(t, other, f.readCreds(t, envCred, headerCred),
		"%s: revision 9, a POST value stays as written: what another request stored meanwhile survives, and nothing is deleted", why)
}

// cpRowMCPPostFaultOwnValues: line 464, PATCH environment values and POST are not
// restored, as today. With no other request involved, a POST whose write of
// config.json fails before the rename leaves the values it stored where it stored
// them, and the file unchanged.
func cpRowMCPPostFaultOwnValues(t *testing.T) {
	const why = "R7-01 POST /mcp-servers, a fault before the rename and no other request"
	f := cpStart(t, nil)
	envCred, headerCred := cpEnvCred(cpMCPPostServer, "API_KEY"), cpHeaderCred(cpMCPPostServer, "Authorization")
	before := f.stored(t)
	f.hook.FailNextConfigWrite(errCPBeforeRename, nil)
	w := f.postMCP(cpPostBody(cpMCPPostServer, cpOldEnv, cpOldHeader))
	t.Logf("observation: POST /mcp-servers answered %d for a save that did not commit; body %s", w.Code, w.Body.String())
	assert.True(t, w.Code >= 400, "%s: line 439, not saved, the POST is not a success; status %d, body %s", why, w.Code, w.Body.String())
	assert.True(t, f.hook.failed(), "%s: instrument, the write of config.json was failed", why)
	assert.True(t, bytes.Equal(before, f.stored(t)), "%s: not saved, the stored bytes are unchanged", why)
	assert.Equal(t, map[string]string{envCred: cpOldEnv, headerCred: cpOldHeader}, f.readCreds(t, envCred, headerCred),
		"%s: line 464, a POST is not restored, as today: the values it stored stay as written", why)
}
