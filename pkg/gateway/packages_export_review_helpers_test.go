package gateway

// Export-review fixtures use the real gateway, kinds and on-disk stores.
// No capture, resolver or plan-builder seam is installed.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	reviewAlphaID = "review-alpha"
	reviewZuluID  = "review-zulu"
	reviewSkill   = "review-notes"
	reviewServer  = "review-server"
	reviewWS      = "review-workspace"
	reviewAgents  = `{"scope":"agents","agent_ids":["review-zulu","review-alpha"]}`
	reviewMixed   = `{"scope":"pick","roots":[{"type":"workspace","id":"review-workspace"}],"types":["knowledge","files"]}`
	reviewWork    = "A work file.\n"
	reviewNote    = "# A knowledge note\n\nReview fixture.\n"
)

func reviewWriteFile(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func reviewFixture(t *testing.T, withWorkspace bool) *restAPI {
	t.Helper()
	api := packageAPI(t)
	// Reverse input/name order and shared dependencies exercise S5 R2/R6.
	for _, a := range []struct{ id, name string }{{reviewZuluID, "Zulu"}, {reviewAlphaID, "alpha"}} {
		seedListedAgent(t, api, config.AgentConfig{
			ID: a.id, Name: a.name, Type: "custom", Skills: []string{reviewSkill},
			Model: &config.AgentModelConfig{Primary: "m-1", Provider: "openrouter"},
			Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
				Servers: []config.AgentMCPServerBinding{{ID: reviewServer}},
			}},
		})
	}
	reviewWriteFile(t, filepath.Join(api.homePath, "skills", reviewSkill, "SKILL.md"),
		"---\nname: "+reviewSkill+"\ndescription: Review fixture notes.\n---\n# Notes\n\nWrite notes.\n")
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{
		reviewServer: {Type: "http", URL: "https://review.invalid/mcp", Enabled: false,
			HeaderRefs: map[string]string{"Authorization": "synthetic-review-header-ref"}},
	}
	if withWorkspace {
		require.NoError(t, workspace.SaveRecord(api.homePath, workspace.Workspace{
			ID: reviewWS, Name: "Review workspace", Status: "active",
			CoreTeam: []string{reviewZuluID, reviewAlphaID},
		}))
		reviewWriteFile(t, filepath.Join(workspace.WorkspaceDir(api.homePath, reviewWS), "AGENT.md"), "Workspace instructions.\n")
		work := workspace.WorkDir(api.homePath, reviewWS)
		reviewWriteFile(t, filepath.Join(work, "note.txt"), reviewWork)
		reviewWriteFile(t, filepath.Join(work, "kb", "Note.md"), reviewNote)
		require.NoError(t, os.MkdirAll(filepath.Join(work, "kb", knowledge.MarkerDirName), 0o700))
	}
	return api
}

func reviewCreate(t *testing.T, api *restAPI, body string) (gen.PackageExportPlan, packageHTTP) {
	t.Helper()
	got := callPackagePlanCreate(t, api, body)
	if got.Code == http.StatusNotImplemented {
		t.Fatalf("BLOCKED: export review capture not implemented — required by base S5 and CA ruling 126; body=%s", got.Body)
	}
	require.Equal(t, http.StatusCreated, got.Code, "POST review is 201; body=%s", got.Body)
	var p gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &p))
	require.NotNil(t, p.Items, "CA 126: items is written for every successful review")
	require.NotNil(t, p.SizeEstimateBytes, "CA 73: size estimate is written")
	require.NotContains(t, planMap(t, got.Body), "entry_count", "CA 126: omitted in landing 1, not zero or null")
	return p, got
}

func reviewReadback(t *testing.T, api *restAPI, p gen.PackageExportPlan, created packageHTTP) {
	t.Helper()
	read := callPackagePlanRead(t, api, p.PlanId.String())
	require.Equal(t, http.StatusOK, read.Code, "GET review is 200; body=%s", read.Body)
	require.JSONEq(t, string(created.Body), string(read.Body), "POST and GET return the identical review")
}

func reviewRefs(p gen.PackageExportPlan) []string {
	refs := make([]string, 0, len(*p.Items))
	for _, r := range *p.Items {
		refs = append(refs, r.Ref)
	}
	return refs
}

func reviewStrings(p *[]string) []string {
	if p == nil {
		return []string{}
	}
	return *p
}

func reviewRow(t *testing.T, p gen.PackageExportPlan, ref string) gen.PackageItemRow {
	t.Helper()
	for _, r := range *p.Items {
		if r.Ref == ref {
			return r
		}
	}
	t.Fatalf("CA 126: missing review row %q in %v", ref, reviewRefs(p))
	return gen.PackageItemRow{}
}

func reviewSizeSum(t *testing.T, p gen.PackageExportPlan) int64 {
	t.Helper()
	var total int64
	for _, r := range *p.Items {
		require.NotNil(t, r.Bytes, "review row %s has bytes", r.Ref)
		require.Greater(t, *r.Bytes, int64(0), "nonempty fixture row %s has positive bytes", r.Ref)
		total += *r.Bytes
	}
	require.Equal(t, total, *p.SizeEstimateBytes, "CA 73: sum items, not elements; no manifest/tar overhead")
	return total
}

func reviewListing(t *testing.T, home string) []string {
	t.Helper()
	out := []string{}
	require.NoError(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		out = append(out, fmt.Sprintf("%s|%s", filepath.ToSlash(rel), d.Type()))
		return nil
	}))
	return out
}
