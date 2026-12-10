package gateway

// POST export review binding, epic #1094. Oracles: PackageExportRequest.plan_id,
// ErrorResponse.code, spec-base BASE-24/26 and B4C-05/06/08. Shape means refs,
// owners, requires, left-out and secret names, NOT contents or sizes.
// The production implementation predates these tests; historical RED and the
// independent test-integrity audit remain separate evidence, not claimed here.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const planIDLateServer = "later-server"

// B4 connector field table: bundle IDs are c + first 16 hex of SHA-256(name),
// unlike review/catalog refs, which use the configured server name. Derive
// the expected ref from that rule, never the product's ConnectorSourceID.
func planIDConnectorRef(name string) string {
	return "connector:c" + sha256hex([]byte(name))[:16]
}

func planIDBody(t *testing.T, selection, id string) string {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(selection), &body))
	body["plan_id"] = id
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	return string(raw)
}

func planIDFixture(t *testing.T) *restAPI {
	t.Helper()
	api := reviewFixture(t, false)
	server := api.agentLoop.GetConfig().Tools.MCP.Servers[reviewServer]
	// The connector field table carries HTTP headers, never stdio-only env.
	// Keep the unused env as a control: it must not add connector_env metadata.
	server.EnvRefs = map[string]string{"API_TOKEN": "synthetic-plan-env-ref"}
	server.HeaderRefs["API_TOKEN"] = "synthetic-plan-header-ref"
	api.agentLoop.GetConfig().Tools.MCP.Servers[reviewServer] = server
	return api
}

// Change a stored agent's dependency, not its prompt: BASE-24 excludes content
// changes from staleness. The fixture follows seedListedAgent's two-store setup.
func planIDAddDependency(t *testing.T, api *restAPI) {
	t.Helper()
	cfg := api.agentLoop.GetConfig()
	cfg.Tools.MCP.Servers[planIDLateServer] = config.MCPServerConfig{
		Type: "http", URL: "https://later.invalid/mcp", Enabled: false,
	}
	found := false
	for i := range cfg.Agents.List {
		a := &cfg.Agents.List[i]
		if a.ID != reviewAlphaID {
			continue
		}
		a.Tools.MCP.Servers = append(a.Tools.MCP.Servers, config.AgentMCPServerBinding{ID: planIDLateServer})
		raw, err := json.Marshal(a)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "entities", "agents", a.ID+".json"), raw, 0o600))
		found = true
	}
	require.True(t, found, "the included alpha agent must receive the new dependency")
}

func planIDSecrets() []any {
	// B4C-05: exact names, kind and owner from this fixture, never stored refs.
	return []any{
		map[string]any{"name": "API_TOKEN", "kind": "connector_header", "used_by": reviewServer, "used_by_ref": "connector:" + reviewServer},
		map[string]any{"name": "Authorization", "kind": "connector_header", "used_by": reviewServer, "used_by_ref": "connector:" + reviewServer},
	}
}

func planIDAuditText(t *testing.T, home string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "system", "audit.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	require.NoError(t, err, "an unreadable audit log must not look like no audit entry")
	return string(raw)
}

func planIDRequireStale(t *testing.T, got packageHTTP) {
	t.Helper()
	er := requirePackageStatus(t, got, http.StatusConflict, "plan_stale")
	require.Equal(t, "plan_stale", packageErrCode(er), "one stale code for unknown, expired and changed plans")
	require.Equal(t, "", got.Hdr.Get("Content-Disposition"), "a stale refusal must not start a download")
	require.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream", "a stale refusal is JSON, never bundle bytes")
}

func planIDRequireDownload(t *testing.T, got packageHTTP, fileName string) {
	t.Helper()
	require.Equal(t, http.StatusOK, got.Code, "POST exports a downloadable bundle; body=%.300s", got.Body)
	require.Equal(t, "application/octet-stream", got.Hdr.Get("Content-Type"))
	require.Equal(t, `attachment; filename="`+fileName+`"`, got.Hdr.Get("Content-Disposition"), "download must keep the review's exact file_name")
	require.Equal(t, len(got.Body), parseContentLength(t, got.Hdr.Get("Content-Length")), "download length describes all received bundle bytes")
}

func planIDRequireAudit(t *testing.T, api *restAPI, got packageHTTP, id string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(planIDAuditText(t, api.homePath)), "\n")
	require.Len(t, lines, 1, "exactly one real audit entry for the export")
	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry), "audit entry is structured JSON")
	want := map[string]any{"operation": "export", "package_sha256": sha256hex(got.Body)}
	if id != "" {
		want["plan_id"] = id
	}
	require.Equal(t, want, entry["details"], "audit uses the exact plan_id field, not planId/review_id or an unrelated handle")
}

func planIDRequireFixtureShape(t *testing.T, manifest map[string]any, late bool) {
	t.Helper()
	require.Equal(t, "omnpkg", manifest["format"])
	require.Equal(t, float64(3), manifest["format_version"], "B4C-08: connector bundles use format 3")
	require.Equal(t, "agents", manifest["scope"])
	require.Equal(t, false, manifest["includes_sessions"])
	want := map[string]string{
		"agent:" + reviewAlphaID: "agent", "agent:" + reviewZuluID: "agent",
		"skill:" + reviewSkill: "skill", planIDConnectorRef(reviewServer): "connector",
	}
	connectors := float64(1)
	if late {
		want[planIDConnectorRef(planIDLateServer)] = "connector"
		connectors++
	}
	require.Equal(t, map[string]any{"agent": float64(2), "skill": float64(1), "connector": connectors}, manifest["counts"], "exact included kinds and counts")
	elements, ok := manifest["elements"].([]any)
	require.True(t, ok, "manifest elements is an array")
	gotKinds := map[string]string{}
	for _, value := range elements {
		el, object := value.(map[string]any)
		require.True(t, object, "each manifest element is an object")
		ref, refOK := el["ref"].(string)
		require.True(t, refOK, "format 3 element carries its ref")
		kind, kindOK := el["type"].(string)
		require.True(t, kindOK, "%s carries its kind", ref)
		require.NotContains(t, gotKinds, ref, "no duplicate manifest ref")
		gotKinds[ref] = kind
		sourceID, sourceOK := el["source_id"].(string)
		require.True(t, sourceOK, "%s carries its source_id", ref)
		require.Equal(t, kind+":"+sourceID, ref, "ref and source_id agree")
		if owner, present := el["owner"]; present {
			require.Equal(t, "", owner, "%s is top-level, never owned", ref)
		}
		wantEdges := []string{}
		if kind == "agent" {
			wantEdges = []string{"skill:" + reviewSkill, planIDConnectorRef(reviewServer)}
			if late && ref == "agent:"+reviewAlphaID {
				wantEdges = append(wantEdges, planIDConnectorRef(planIDLateServer))
			}
		}
		gotEdges := []string{}
		if rawEdges, present := el["requires"]; present {
			edges, array := rawEdges.([]any)
			require.True(t, array, "%s requires is an array", ref)
			for _, edge := range edges {
				text, isString := edge.(string)
				require.True(t, isString, "%s requires holds refs", ref)
				gotEdges = append(gotEdges, text)
			}
		}
		require.ElementsMatch(t, wantEdges, gotEdges, "%s exact dependency set", ref)
	}
	require.Equal(t, want, gotKinds, "no missing or additional kind/ref in the real bundle")
	require.ElementsMatch(t, planIDSecrets(), manifest["needs_secrets"], "exact names-only secret requirements from fixture inputs")
}

// The capture takes immortal sidecar locks (ADR-054 D3, entity.Store.lockPath).
// They are infrastructure, not exported/user data. All pre-existing file bytes
// and mtimes must remain identical, and no new file except these locks is legal.
func planIDRequireCaptureNoProductWrites(t *testing.T, api *restAPI, before map[string]string) {
	t.Helper()
	after := snapshotHome(t, api.homePath)
	for path, stamp := range before {
		require.Equal(t, stamp, after[path], "stale export changed existing file %s", path)
	}
	for path := range after {
		if _, present := before[path]; present {
			continue
		}
		require.Contains(t, []string{
			filepath.Join("entities", "agents", reviewAlphaID+".lock"),
			filepath.Join("entities", "agents", reviewZuluID+".lock"),
		}, path, "stale capture wrote a file other than an agent's required sidecar lock")
		raw, err := os.ReadFile(filepath.Join(api.homePath, path))
		require.NoError(t, err)
		require.Equal(t, []byte{}, raw, "the sidecar lock contains no exported data")
	}
	entries, err := os.ReadDir(omnpkg.ExportsDir(api.homePath))
	require.NoError(t, err, "capture reached the request-scoped exports folder")
	require.Empty(t, entries, "stale capture left no bundle, partial file, private capture or run folder")
}

func TestPackagesExportPlanID_UnknownRefusesBeforeWritesOrAudit(t *testing.T) {
	api := packageAPI(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	plan, _ := reviewCreate(t, api, selection)
	const unknown = "483920a8-6074-47e1-a59f-59b82e7997c0"
	require.NotEqual(t, plan.PlanId.String(), unknown, "unknown UUID is not the held valid plan")
	before, paths := snapshotHome(t, api.homePath), reviewListing(t, api.homePath)
	auditBefore := planIDAuditText(t, api.homePath)
	require.Empty(t, auditBefore, "fixture review itself has no audit event")
	got := callPackageExport(t, api, planIDBody(t, selection, unknown))
	planIDRequireStale(t, got)
	require.Equal(t, before, snapshotHome(t, api.homePath), "unknown plan writes no file")
	require.Equal(t, paths, reviewListing(t, api.homePath), "unknown plan creates no file or directory")
	require.Equal(t, auditBefore, planIDAuditText(t, api.homePath), "unknown plan writes no audit entry")

	// Same selection/auth with a real plan: control that the route, bundle
	// decoder and real audit reader can see a successful export.
	valid := callPackageExport(t, api, planIDBody(t, selection, plan.PlanId.String()))
	planIDRequireDownload(t, valid, "Writer.omnpkg")
	manifest, files := decodePackageBytes(t, valid.Body)
	require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
	require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
	planIDRequireAudit(t, api, valid, plan.PlanId.String())
}

func TestPackagesExportPlanID_ExpiryBoundaryUsesPlanClock(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset time.Duration
		stale  bool
	}{
		{"one_nanosecond_before_expiry_downloads", -time.Nanosecond, false},
		{"at_expiry_refuses", 0, true},
		{"one_nanosecond_after_expiry_refuses", time.Nanosecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := newB1Clock()
			b1UseClock(t, clk)
			api := packageAPI(t)
			b1SeedMainWriter(t, api, specSourceID, "Writer")
			selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
			plan, _ := reviewCreate(t, api, selection)
			require.Equal(t, clk.Now(), plan.CreatedAt)
			require.Equal(t, clk.Now().Add(30*time.Minute), plan.ExpiresAt, "contract TTL is exactly 30 minutes")
			clk.Set(plan.ExpiresAt.Add(tc.offset))
			before, paths := snapshotHome(t, api.homePath), reviewListing(t, api.homePath)
			auditBefore := planIDAuditText(t, api.homePath)
			require.Empty(t, auditBefore)
			got := callPackageExport(t, api, planIDBody(t, selection, plan.PlanId.String()))
			if tc.stale {
				planIDRequireStale(t, got)
				require.Equal(t, before, snapshotHome(t, api.homePath), "expired plan writes no file")
				require.Equal(t, paths, reviewListing(t, api.homePath), "expired plan creates no file or directory")
				require.Equal(t, auditBefore, planIDAuditText(t, api.homePath), "expired plan writes no audit entry")
			} else {
				planIDRequireDownload(t, got, plan.FileName)
				manifest, files := decodePackageBytes(t, got.Body)
				require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
				require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
				planIDRequireAudit(t, api, got, plan.PlanId.String())
			}
		})
	}
}

func TestPackagesExportPlanID_ChangedCaptureRefusesBeforeBundleOrAudit(t *testing.T) {
	for _, change := range []string{"included_agent_gains_dependency", "same_connector_gains_secret_name"} {
		t.Run(change, func(t *testing.T) {
			api := planIDFixture(t)
			plan, raw := reviewCreate(t, api, reviewAgents)
			require.Equal(t, []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID, "skill:" + reviewSkill, "connector:" + reviewServer}, reviewRefs(plan))
			require.ElementsMatch(t, planIDSecrets(), planMap(t, raw.Body)["needs_secrets"])
			if change == "included_agent_gains_dependency" {
				planIDAddDependency(t, api)
			} else {
				server := api.agentLoop.GetConfig().Tools.MCP.Servers[reviewServer]
				server.HeaderRefs["X-Later-Token"] = "synthetic-later-header-ref"
				api.agentLoop.GetConfig().Tools.MCP.Servers[reviewServer] = server
			}
			before := snapshotHome(t, api.homePath)
			auditBefore := planIDAuditText(t, api.homePath)
			require.Empty(t, auditBefore)
			got := callPackageExport(t, api, planIDBody(t, reviewAgents, plan.PlanId.String()))
			planIDRequireStale(t, got)
			planIDRequireCaptureNoProductWrites(t, api, before)
			require.Equal(t, auditBefore, planIDAuditText(t, api.homePath), "digest mismatch writes no audit entry")
			reviewReadback(t, api, plan, raw)
		})
	}
}

func TestPackagesExportPlanID_UnchangedDownloadsReviewedShapeNameAndAudit(t *testing.T) {
	clk := newB1Clock()
	clk.Set(time.Date(2026, 11, 21, 23, 59, 50, 0, time.UTC))
	b1UseClock(t, clk)
	api := planIDFixture(t)
	plan, raw := reviewCreate(t, api, reviewAgents)
	// Four top-level items, not two agents only; review's UTC date is held
	// across midnight while the plan remains within its 30-minute lifetime.
	require.Equal(t, "omnipus-4-items-2026-11-21.omnpkg", plan.FileName)
	require.Equal(t, []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID, "skill:" + reviewSkill, "connector:" + reviewServer}, reviewRefs(plan))
	require.ElementsMatch(t, planIDSecrets(), planMap(t, raw.Body)["needs_secrets"])
	clk.Set(clk.Now().Add(20 * time.Second))
	got := callPackageExport(t, api, planIDBody(t, reviewAgents, plan.PlanId.String()))
	planIDRequireDownload(t, got, plan.FileName)
	manifest, files := decodePackageBytes(t, got.Body)
	planIDRequireFixtureShape(t, manifest, false)
	require.Equal(t, planMap(t, raw.Body)["needs_secrets"], manifest["needs_secrets"], "review and export promise the same nonempty secret-name rows")
	for _, row := range *plan.Items {
		require.Contains(t, files, agentSoulPath(reviewAlphaID), "the real agent payload is downloadable")
		if row.Kind == "agent" {
			require.ElementsMatch(t, []string{"skill:" + reviewSkill, "connector:" + reviewServer}, reviewStrings(row.Requires), "%s review promises the fixture dependencies", row.Ref)
		}
	}
	planIDRequireAudit(t, api, got, plan.PlanId.String())
}

func TestPackagesExportPlanID_AbsentResolvesChangedSelectionAtExportTime(t *testing.T) {
	api := planIDFixture(t)
	plan, _ := reviewCreate(t, api, reviewAgents)
	require.Equal(t, []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID, "skill:" + reviewSkill, "connector:" + reviewServer}, reviewRefs(plan))
	planIDAddDependency(t, api)
	// Scope and plan_id are deliberately absent: PackageExportRequest defaults
	// to agents and BASE-24 requires a fresh resolution for the CLI transport.
	got := callPackageExport(t, api, `{"agent_ids":["review-zulu","review-alpha"]}`)
	require.Equal(t, http.StatusOK, got.Code, "no plan_id permits a changed selection; body=%.300s", got.Body)
	require.Equal(t, "application/octet-stream", got.Hdr.Get("Content-Type"))
	manifest, _ := decodePackageBytes(t, got.Body)
	planIDRequireFixtureShape(t, manifest, true)
	planIDRequireAudit(t, api, got, "")
}

func TestPackagesExportPlanID_ContentOnlyChangeStillDownloadsCurrentBytes(t *testing.T) {
	api := planIDFixture(t)
	plan, _ := reviewCreate(t, api, reviewAgents)
	const changedPrompt = "New prompt content has a different size but no dependency change.\n"
	reviewWriteFile(t, filepath.Join(api.homePath, "agents", reviewAlphaID, "SOUL.md"), changedPrompt)
	got := callPackageExport(t, api, planIDBody(t, reviewAgents, plan.PlanId.String()))
	planIDRequireDownload(t, got, plan.FileName)
	manifest, files := decodePackageBytes(t, got.Body)
	planIDRequireFixtureShape(t, manifest, false)
	require.Equal(t, []byte(changedPrompt), files[agentSoulPath(reviewAlphaID)], "BASE-24: content/size is not in the shape digest; export captures current bytes")
	planIDRequireAudit(t, api, got, plan.PlanId.String())
}
