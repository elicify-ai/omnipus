package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oracle: CA ruling 114 + BE1 shape approved by lead (5 Dec).
// CA: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md::114.
// Shape: /workspace/logs/1094/b5-tests-fix/brief-worker22-undo-audit-names.md.
// The field spelling/format is the lead-approved developer shape, not CA text:
// credentials_deleted = sorted comma-joined Done names, absent when empty.
// The real automatic rollback and audit sink are the unit; no Host/store or
// audit seam is replaced. A durable written connector is fixture input, not
// a test-authored deletion receipt. Recovery is excluded by the lead because
// the current boot assembly cannot delete connector credentials.
func TestB6UndoCredentialAuditRuling114(t *testing.T) {
	for _, row := range []struct {
		name  string
		owned []string
		keep  string
		state string
		want  string
	}{
		{"one_deleted_name_never_value", []string{"mcp_hostaudit_ALPHA"}, "", omnpkg.ItemStateWritten, "mcp_hostaudit_ALPHA"},
		{"two_deleted_names_sorted_comma_joined", []string{"mcp_hostaudit_ZULU", "mcp_hostaudit_ALPHA"}, "", omnpkg.ItemStateWritten, "mcp_hostaudit_ALPHA,mcp_hostaudit_ZULU"},
		{"nothing_deleted_omits_key", nil, "", omnpkg.ItemStatePlanned, ""},
		{"in_use_name_kept_only_unused_name_listed", []string{"mcp_hostaudit_KEEP", "mcp_hostaudit_ALPHA"}, "mcp_hostaudit_KEEP", omnpkg.ItemStateWritten, "mcp_hostaudit_ALPHA"},
	} {
		t.Run(row.name, func(t *testing.T) {
			// oracle: CA ruling 114 + BE1 shape approved by lead.
			f, run, values := newB6UndoAuditFixture(t, row.owned, row.keep, row.state)
			if row.state == omnpkg.ItemStateWritten {
				b6UndoAuditRequireBuiltHost(t, f)
			}
			if row.keep != "" {
				used, err := f.host.CredentialInUse(row.keep)
				require.NoError(t, err, "B4C-29 fixture: actual use check must work")
				require.True(t, used, "B4C-29 fixture: retained name has an independent live voice reference")
			}
			w := httptest.NewRecorder()
			run.undo(w, errors.New("synthetic failure after connector phase and before commit"), -1, nil)
			require.Equal(t, http.StatusInternalServerError, w.Code, "automatic rollback produces its real failure answer")
			er := decodePackageErr(t, w.Body.Bytes())
			require.Equal(t, omnpkg.CodeImportRolledBack, packageErrCode(er), "fixture must finish actual Undo, not merely audit an incomplete attempt")

			remaining := []string{"host_fixture_control"}
			if row.keep != "" {
				remaining = append(remaining, row.keep)
			}
			b6Ruling113CredentialRemainder(t, f, remaining, values)
			_, serverLeft := b6LiveDiskConfig(t, f).Tools.MCP.Servers["hostaudit"]
			assert.False(t, serverLeft, "fixture: automatic connector Undo settled the imported config entry")
			entries := readPackageAuditEntries(t, f.api.homePath)
			var imports []audit.Entry
			for _, entry := range entries {
				if entry.Event == audit.EventPackageImport {
					imports = append(imports, entry)
				}
			}
			require.Len(t, imports, 1, "CA114 instrument: exactly one real package.import rollback entry must exist before testing its details")
			entry := imports[0]
			require.Equal(t, run.stagingID, entry.Details["staging_id"], "CA114 instrument: entry belongs to this actual Undo")
			require.Equal(t, "rolled_back", entry.Details["outcome"], "CA114 instrument: this is completed automatic rollback, not forward import")
			if row.want == "" {
				_, present := entry.Details["credentials_deleted"]
				assert.False(t, present, "oracle: CA ruling 114 + BE1 shape approved by lead: nothing deleted means key absent, not an empty string")
			} else {
				assert.Equal(t, row.want, entry.Details["credentials_deleted"], "oracle: CA ruling 114 + BE1 shape approved by lead: exact sorted comma-joined deleted names, never retained names")
			}
			rawAudit := b6HostRead(t, filepath.Join(f.api.homePath, "system", "audit.jsonl"))
			for name, value := range values {
				assert.NotContains(t, string(rawAudit), value, "CA114: no credential value anywhere in audit bytes (synthetic name %s)", name)
			}
		})
	}
}

// oracle: CA114 + lead-approved real-path prerequisite handling. A missing
// implementation is fatal and visible, never skipped or replaced by a fake.
// Calls are harmless controls: no-op mutation, disabled MCP, unused name and
// empty deletion. No completed-deletion evidence is fabricated here.
func b6UndoAuditRequireBuiltHost(t *testing.T, f *b6LiveHostFixture) {
	t.Helper()
	var missing []string
	check := func(method string, err error) {
		t.Helper()
		var pe *omnpkg.PackageError
		if errors.As(err, &pe) && pe.Code == omnpkg.CodeNotBuilt {
			missing = append(missing, method)
			return
		}
		require.NoError(t, err, "real prerequisite %s must work before the audit behavior is exercised", method)
	}
	written, err := f.host.UpdateConfig(func(*config.Config) error { return nil })
	check("packageHost.UpdateConfig", err)
	check("packageHost.ReconcileMCP", f.host.ReconcileMCP())
	used, err := f.host.CredentialInUse("host_fixture_control")
	check("packageHost.CredentialInUse", err)
	empty, err := f.host.DeleteCredentials(nil)
	check("packageHost.DeleteCredentials", err)
	if len(missing) > 0 {
		t.Fatalf("BLOCKED: %s not implemented — required by CA ruling 114 + BE1 shape approved by lead", strings.Join(missing, ", "))
	}
	require.Equal(t, omnpkg.PersistenceDone, written.Persistence, "real prerequisite: no-op config callback reached a successful writer")
	require.False(t, used, "B4C-29 fixture: unused control name is stored but has no config reference")
	require.Equal(t, omnpkg.PersistenceNone, empty.Persistence, "CA113 prerequisite: empty deletion writes nothing")
}

// oracle: CA114 unit boundary. Seed actual import-owned pending names, never
// a list of allegedly completed deletions; only real Undo may produce that.
func newB6UndoAuditFixture(t *testing.T, names []string, kept, state string) (*b6LiveHostFixture, *packageApplyRun, map[string]string) {
	t.Helper()
	usePackageSeams(t)
	f := newB6LiveHostFixture(t)
	t.Setenv(config.EnvHome, f.api.homePath)
	wirePackageAuditLogger(t, f.api)
	cfg := f.api.agentLoop.GetConfig()
	cfg.Tools.MCP.Enabled = false
	cfg.Tools.MCP.Discovery.Enabled = false
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{}
	f.api.agentLoop.SetCentralMCPRegistries(tools.NewMCPRegistry(), tools.NewBuiltinRegistry())
	values := map[string]string{"host_fixture_control": "synthetic-control-value"}
	pending := make([]string, 0, len(names))
	if len(names) == 0 {
		pending = nil // Preserve the original nil value through the journal's omitempty round-trip.
	}
	refs := map[string]string{}
	for _, name := range names {
		value := "synthetic-undo-audit-value-for-" + name
		values[name] = value
		require.NoError(t, f.api.credStore.Set(name, value), "CA114 fixture: store actual synthetic import-owned credential")
		pending = append(pending, "cred:"+name) // Existing connector journal pending-name format, not a deletion receipt.
		refs[name] = name
	}
	if state == omnpkg.ItemStateWritten {
		cfg.Tools.MCP.Servers["hostaudit"] = config.MCPServerConfig{Enabled: false, Type: "http", URL: "https://synthetic.invalid/hostaudit", HeaderRefs: refs}
	}
	if kept != "" {
		cfg.Voice.GroqAPIKeyRef = kept // Independent non-MCP reference survives connector removal (B4C-29).
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err, "fixture: encode real live config")
	require.NoError(t, os.WriteFile(f.api.configPath(), raw, 0o600), "fixture: real config writer input")
	beforeNames := make([]string, 0, len(names)+1)
	beforeNames = append(beforeNames, "host_fixture_control")
	beforeNames = append(beforeNames, names...)
	b6Ruling113CredentialRemainder(t, f, beforeNames, values)
	reg := f.api.packageRegistry()
	id, err := reg.Reserve()
	require.NoError(t, err, "fixture: reserve actual staging")
	require.NoError(t, reg.MarkReady(id), "fixture: actual ready state")
	require.NoError(t, reg.BeginApply(id), "fixture: actual applying state")
	dir, err := reg.Dir(id)
	require.NoError(t, err, "fixture: resolve actual registered staging directory")
	private, err := omnpkg.OpenDirStore(filepath.Join(dir, omnpkg.StagingPrivateDir))
	require.NoError(t, err, "fixture: actual private store")
	item := omnpkg.JournalItem{Ref: "connector:hostaudit", Kind: "connector", Target: "hostaudit", Action: omnpkg.ItemActionAdd,
		State: state, Phase: omnpkg.PhaseBeforeAgents, Pending: pending}
	plan := &omnpkg.ImportPlan{Items: []omnpkg.JournalItem{item}}
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	// oracle: task 3 fixture-only constructor reconciliation; the actor and
	// every RunContext input and all retained Undo/audit assertions are unchanged.
	host := f.api.newPackageHost("alice", &omnpkg.RunContext{Op: omnpkg.RunOpApply, Mode: "new", UndoPolicy: omnpkg.UndoAutomatic, Private: private, Targets: plan})
	f.host = host
	kinds := &packageKinds{plan: plan, host: host, private: private}
	run := &packageApplyRun{a: f.api, stagingID: id, stagingDir: dir, actor: "alice", mode: "new", ctx: packageCtx(t), kinds: kinds, jstate: omnpkg.JournalStarted}
	t.Cleanup(run.close)
	kinds.start(nil, nil, func() error { return run.journal(run.jstate) })
	require.NoError(t, run.journal(omnpkg.JournalStarted), "fixture: durable imported connector state before synthetic failure")
	journal, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "fixture: read back actual journal before Undo")
	require.Equal(t, []omnpkg.JournalItem{item}, journal.Items, "fixture: only actual owned pending names are seeded")
	return f, run, values
}
