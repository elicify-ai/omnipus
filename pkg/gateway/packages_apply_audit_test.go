package gateway

// packages_apply_audit_test.go — epic #1094, security review condition 2
// (/workspace/logs/1094/security/password-removal-review.md sections 4-5):
// every apply outcome writes exactly one package_import audit entry naming the
// actor, the operation (staging_id), the mode, the affected items and the
// result, and no secret value. Success and the two rollback outcomes were
// audited already; a refused apply (nothing written) wrote none.
//
// Oracle: the review's field list (actor, operation ID, mode, affected items,
// result; never secret values). Item refs are "<type>:<source id>" (base S2),
// joined in manifest order. A refusal's reason is the error code the answer
// carries, or internal_error for a 500 without a code. Each entry's field set
// is pinned exactly, so no extra field (a path, a message, a value) can carry
// anything else.

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// applyAuditEntries returns the package_import entries of the real audit log.
func applyAuditEntries(t *testing.T, home string) []audit.Entry {
	t.Helper()
	var out []audit.Entry
	for _, e := range readPackageAuditEntries(t, home) {
		if op, _ := e.Details["operation"].(string); op == "import" {
			out = append(out, e)
		}
	}
	return out
}

func auditDetailKeys(details map[string]any) []string {
	keys := make([]string, 0, len(details))
	for k := range details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// requireOneApplyEntry asserts exactly one package_import entry with exactly
// the given detail keys and returns it.
func requireOneApplyEntry(t *testing.T, home string, keys ...string) audit.Entry {
	t.Helper()
	entries := applyAuditEntries(t, home)
	require.Len(t, entries, 1, "each apply outcome writes exactly one package_import entry; got %v", entries)
	e := entries[0]
	require.Equal(t, auditSorted(append([]string{"operation"}, keys...)...), auditDetailKeys(e.Details),
		"the entry carries exactly the outcome fields and nothing else")
	require.Equal(t, envTokenUser.Username, e.User, "the actor is the authenticated principal")
	return e
}

// requireOneRefusedApplyAudit asserts that a refused apply added exactly one
// audit line, the package_import entry of the refusal (security review
// condition 2): outcome refused, the refusal code as reason, no agent.
func requireOneRefusedApplyAudit(t *testing.T, home string, linesBefore int, reason string) {
	t.Helper()
	require.Len(t, auditJSONLLines(t, home), linesBefore+1, "a refused apply writes exactly one audit entry")
	entries := applyAuditEntries(t, home)
	require.Len(t, entries, 1, "the one new entry is the package_import entry of the refusal")
	require.Equal(t, "refused", entries[0].Details["outcome"])
	require.Equal(t, reason, entries[0].Details["reason"])
	require.Empty(t, entries[0].AgentID, "nothing was created")
}

func auditSorted(in ...string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func auditAnswerCode(t *testing.T, got packageHTTP) string {
	t.Helper()
	return packageErrCode(decodePackageErr(t, got.Body))
}

func TestPackageApplyAuditEveryOutcome(t *testing.T) {
	refusedKeys := []string{"outcome", "staging_id", "mode", "reason"}

	// B8R-03/D8-4 replace the retired mode-unavailable refusal; the exact
	// refused audit field set and no-agent invariant are unchanged.
	t.Run("refused_plan_digest_required", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		ws := createWorkspaceViaAPI(t, api, "Destination", "")
		prev := b2Preview(t, api, "Agent 1")
		got := callPackageApply(t, api, prev.StagingId, applyBody("replace", ws))
		requirePackageStatus(t, got, http.StatusBadRequest, "plan_digest_required")
		e := requireOneApplyEntry(t, api.homePath, refusedKeys...)
		require.Equal(t, "refused", e.Details["outcome"])
		require.Equal(t, prev.StagingId, e.Details["staging_id"])
		require.Equal(t, "replace", e.Details["mode"])
		require.Equal(t, auditAnswerCode(t, got), e.Details["reason"])
		require.Empty(t, e.AgentID, "nothing was created")
	})

	t.Run("refused_staging_not_found", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		ws := createWorkspaceViaAPI(t, api, "Destination", "")
		missing := "6b1f8a2e-4c3d-4e5f-8a9b-0c1d2e3f4a5b"
		got := callPackageApply(t, api, missing, b2ApplyBody(t, ws))
		requirePackageStatus(t, got, http.StatusNotFound, "staging_not_found")
		e := requireOneApplyEntry(t, api.homePath, refusedKeys...)
		require.Equal(t, "refused", e.Details["outcome"])
		require.Equal(t, missing, e.Details["staging_id"])
		require.Equal(t, "new", e.Details["mode"])
		require.Equal(t, auditAnswerCode(t, got), e.Details["reason"])
	})

	t.Run("refused_workspace_not_found_in_prepare", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		prev := b2Preview(t, api, "Agent 1")
		got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, "no-such-workspace"))
		requirePackageStatus(t, got, http.StatusNotFound, "workspace_not_found")
		e := requireOneApplyEntry(t, api.homePath, refusedKeys...)
		require.Equal(t, "refused", e.Details["outcome"])
		require.Equal(t, prev.StagingId, e.Details["staging_id"])
		require.Equal(t, auditAnswerCode(t, got), e.Details["reason"])
		b2RequireStagingReady(t, api, prev.StagingId)
	})

	t.Run("refused_first_agent_not_creatable", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		packageT5.Reload = func() (bool, error) { return true, nil }
		cfg := api.agentLoop.GetConfig()
		delete(cfg.Sandbox.ToolPolicies, coverageToolT)
		seedListedAgent(t, api, config.AgentConfig{ID: coverageGapAgentA, Name: "CeilingA", Type: "custom"})
		ws := createWorkspaceViaAPI(t, api, "Destination", "")
		prev := b2Preview(t, api, "Agent 1", "Agent 2")
		got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
		requirePackageStatus(t, got, http.StatusUnprocessableEntity, "element_not_creatable")
		e := requireOneApplyEntry(t, api.homePath, append(refusedKeys, "items")...)
		require.Equal(t, "refused", e.Details["outcome"])
		require.Equal(t, "element_not_creatable", e.Details["reason"])
		require.Equal(t, "agent:b2-source-00,agent:b2-source-01", e.Details["items"])
		require.Empty(t, e.AgentID, "nothing was created")
	})

	t.Run("refused_journal_write_fails", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		ws := createWorkspaceViaAPI(t, api, "Destination", "")
		prev := b2Preview(t, api, "Agent 1")
		// A directory at the journal path: the atomic journal write cannot
		// rename onto it (E1, nothing written yet).
		require.NoError(t, os.MkdirAll(b2JournalPath(api.homePath, prev.StagingId), 0o700))
		got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
		require.Equal(t, http.StatusInternalServerError, got.Code, "body=%s", got.Body)
		e := requireOneApplyEntry(t, api.homePath, append(refusedKeys, "items")...)
		require.Equal(t, "refused", e.Details["outcome"])
		require.Equal(t, "internal_error", e.Details["reason"])
		require.Equal(t, "agent:b2-source-00", e.Details["items"])
	})

	t.Run("success_names_mode_and_items", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		packageT5.Reload = func() (bool, error) { return true, nil }
		ws := createWorkspaceViaAPI(t, api, "Destination", "")
		prev := b2Preview(t, api, "Agent 1", "Agent 2")
		got := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws))
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		e := requireOneApplyEntry(t, api.homePath, "outcome", "package_sha256", "staging_id", "workspace_id",
			"activation", "agent_count", "mode", "items")
		require.Equal(t, "success", e.Details["outcome"])
		require.Equal(t, "new", e.Details["mode"])
		require.Equal(t, "agent:b2-source-00,agent:b2-source-01", e.Details["items"])
	})

	t.Run("rolled_back_names_mode_and_items", func(t *testing.T) {
		r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 1})
		requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
		e := requireOneApplyEntry(t, r.api.homePath, "outcome", "staging_id", "workspace_id", "agent_count",
			"removed_with_work", "mode", "items")
		require.Equal(t, "rolled_back", e.Details["outcome"])
		require.Equal(t, "new", e.Details["mode"])
		require.Equal(t, "agent:b2-source-00,agent:b2-source-01", e.Details["items"])
	})

	t.Run("rollback_incomplete_names_mode_and_items", func(t *testing.T) {
		r, entries := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			b2ForeignFile(t, b2SummaryPath(r.api.homePath, r.ws, id)+"/blocked.md", "a blocked summary file")
		})
		requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rollback_incomplete")
		var imports []b2AuditEntry
		for _, e := range *entries {
			if e.kind == "import" {
				imports = append(imports, e)
			}
		}
		require.Len(t, imports, 1, "exactly one package_import entry")
		keys := make([]string, 0, len(imports[0].fields))
		for k := range imports[0].fields {
			keys = append(keys, k)
		}
		require.Equal(t, auditSorted("outcome", "staging_id", "workspace_id", "agent_count", "failed_step",
			"removed_with_work", "mode", "items"), auditSorted(keys...))
		require.Equal(t, "rollback_incomplete", imports[0].fields["outcome"])
		require.Equal(t, "new", imports[0].fields["mode"])
		require.Equal(t, "agent:b2-source-00,agent:b2-source-01", imports[0].fields["items"])
	})

	t.Run("audit_off_refusal_answers_the_same_and_writes_nothing", func(t *testing.T) {
		// Use the same real gateway home/config fixture without first creating
		// an audit logger. Off is an input, never a cleanup of evidence.
		api := newTestRestAPIWithHome(t)
		t.Setenv("OMNIPUS_BEARER_TOKEN", packageTestBearer)
		t.Setenv("OMNIPUS_HOME", api.homePath)
		require.Empty(t, repairAndValidateToolPolicyCoverage(api.agentLoop.GetConfig()))
		usePackageSeams(t)
		setPackageAuditLog(t, api, false)
		api.auditor = nil
		// Fresh synthetic home: never delete an audit file to manufacture the
		// off state. Its absence is established before exercising the route.
		require.NoFileExists(t, filepath.Join(api.homePath, "system", "audit.jsonl"))
		require.Nil(t, api.packageAuditLogger(), "fixture: no audit logger")
		ws := createWorkspaceViaAPI(t, api, "Destination", "")
		prev := b2Preview(t, api, "Agent 1")
		got := callPackageApply(t, api, prev.StagingId, applyBody("replace", ws))
		requirePackageStatus(t, got, http.StatusBadRequest, "plan_digest_required")
		require.NoFileExists(t, filepath.Join(api.homePath, "system", "audit.jsonl"), "audit off writes no entry")
		b2RequireStagingReady(t, api, prev.StagingId)
	})
}

// Founder Q2 A (/workspace/omnipus-coordination/decisions/2026-12-04-founder-nine-topics-and-export-q1-q2.md),
// CA ruling 70: a committed import says when it was not audited. Audit off
// answers audit_off; audit on with a failed write answers audit_failed; audit
// on and written answers neither; never both. Every case is a 200 import.
func TestPackageApplyAudit_OffAndFailedNeverBoth(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, api *restAPI)
		want  string // the one audit warning code, or "" for none
	}{
		{"audit off", func(t *testing.T, api *restAPI) {
			setPackageAuditLog(t, api, false)
			api.auditor = nil
			removePackageAuditFiles(t, api.homePath)
		}, "audit_off"},
		{"audit on, the write fails", func(t *testing.T, _ *restAPI) {
			packageT5.AuditWrite = func(string, map[string]string) error { return errAuditFailed }
		}, "audit_failed"},
		{"audit on, written", func(*testing.T, *restAPI) {}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			packageT5.Reload = func() (bool, error) { return true, nil }
			tc.setup(t, api)
			ws := createWorkspaceViaAPI(t, api, "Research", "notes")
			prev := stageUpload(t, api, validMainPackage(t))
			got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
			require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
			var audits []string
			for _, code := range resultWarningCodes(decodeResult(t, got.Body)) {
				if code == "audit_off" || code == "audit_failed" {
					audits = append(audits, code)
				}
			}
			if tc.want == "" {
				require.Empty(t, audits, "an audited import carries no audit warning")
				return
			}
			require.Equal(t, []string{tc.want}, audits, "exactly one audit warning, never both")
		})
	}
}
