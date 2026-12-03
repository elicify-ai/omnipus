// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Untagged shared helpers for the Skills & Tools gateway test files. Both
// build modes must compile: several tagged (goolm,stdjson) RED files define
// helpers that untagged files use, which made the untagged build fail with
// undefined symbols. Each helper here was moved verbatim out of its tagged
// definer (named per symbol below); its closure is untagged-safe, so every
// build mode sees exactly one definition.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// legacySkillTrustPath is the retired /security/skill-trust route
// (moved from the tagged legacy_security_endpoints_retired_red_test.go, whose
// own table keeps using it; the untagged security_permissions_red_test.go
// asserts the 404 against the same string).
const legacySkillTrustPath = "/api/v1/security/skill-trust"

// postToolApprovalRaw is the shared POST /api/v1/tool-approvals/{id} helper
// (moved from the tagged skill_approval_actions_red_test.go; used by
// untagged rest_tool_registry_test.go and tool_approval_prefix_grant_test.go).
func postToolApprovalRaw(t *testing.T, api *restAPI, approvalID, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+approvalID, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = withAdminRole(r)
	w := httptest.NewRecorder()
	api.HandleToolApprovals(w, r)
	return w
}

// seedKeyValidationMounts establishes real workspace membership AND protected
// mounts. AgentConfig.Home is not mount authority. Host folders stay outside
// OMNIPUS_HOME, as required by CreateMount; deleting a workspace must never
// delete the mounted host folder. Every skill's frontmatter matches its slug.
// (Moved from the tagged skill_key_validation_writers_red_test.go; used by
// the untagged security_permissions_red_test.go.)
func seedKeyValidationMounts(t *testing.T, api *restAPI, agentID string) (w1, w2 string) {
	t.Helper()
	w1, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	w2, err = filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for _, row := range []struct{ id, slug, root string }{{"w1", "notes", w1}, {"w2", "todo", w2}} {
		dir := filepath.Join(row.root, ".claude", "skills", row.slug)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"),
			[]byte("---\nname: "+row.slug+"\ndescription: Project skill fixture "+row.slug+".\n---\n\nBody."), 0o644))
		members := []string{}
		if row.id == "w1" {
			members = []string{agentID}
		}
		require.NoError(t, workspace.SaveRecord(api.homePath, workspace.Workspace{ID: row.id, Name: row.id, Status: "active", CoreTeam: members}))
		_, err := workspace.EnsureWorkDir(api.homePath, row.id)
		require.NoError(t, err)
		_, warning, err := workspace.CreateMount(api.homePath, row.id, "project", row.root)
		require.NoError(t, err)
		require.Empty(t, warning)
		require.Equal(t, []string{row.root}, workspace.AllowedMountRoots(api.homePath, row.id))
	}
	return w1, w2
}

// fix1InventoryPolicyRows is the live-catalog inventory parser's policy row
// view (moved from the now-tagged default_tools_fix1_live_catalog_test.go;
// used by the untagged default_tools_fix1_worker_patch_test.go). The
// description shape is independently enforced by defaultToolsParseInventory
// and its cases.
func fix1InventoryPolicyRows(t *testing.T, raw string, identity map[string]any, expected []tools.Tool) map[string]string {
	t.Helper()
	return defaultToolsParseInventory(t, raw, identity, expected)
}

// wu3WiredAPI boots a permission-wired API and runs the production
// wireSystemTools on it (moved from the tagged wu3_real_registry_test.go;
// used by the untagged wu3_rest_name_limits_test.go). Only the model edge is
// a stub.
func wu3WiredAPI(t *testing.T, provider *testutil.ScenarioProvider) *restAPI {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	api := l1WU2WiredPermissionAPI(t)
	rc := &runContextWithOptions{
		homePath: api.homePath, configPath: api.configPath(), cfg: api.agentLoop.GetConfig(), agentLoop: api.agentLoop,
		runningServices: &services{restAPIRef: api}, centralMCPReg: tools.NewMCPRegistry(),
	}
	rc.wireSystemTools() // actual production wiring, including the shared-lock owner
	if provider != nil {
		clone, err := api.agentLoop.GetConfig().Clone()
		require.NoError(t, err)
		require.NoError(t, api.agentLoop.ReloadProviderAndConfig(context.Background(), provider, clone))
	}
	return api
}
