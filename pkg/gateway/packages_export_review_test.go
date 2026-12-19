package gateway

// Epic #1094 export REVIEW, not import or memory. Oracles: spec-base S5 R2–R6,
// PackageExportPlan/PackageItemRow contracts, CA rulings 73 and 126, B3S-05,
// B4C-05/06 and B6's three-kind table. Expected values are fixture/spec-derived.

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExportReview_AllKindsInResolvedOrderAndElementsOnlyAgents(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		workspace  bool
	}{
		{"review_root_kinds", reviewAgents, false},
		{"review_workspace_owned_kinds", reviewMixed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := reviewFixture(t, tc.workspace)
			p, raw := reviewCreate(t, api, tc.body)
			want := []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID, "skill:" + reviewSkill, "connector:" + reviewServer}
			if tc.workspace {
				want = append(want, "workspace:"+reviewWS, "work_files:"+reviewWS+"/work", "knowledge:"+reviewWS+"/kb")
			}
			require.Equal(t, want, reviewRefs(p), "S5 R6: every kind, agents first; owned parts immediately after owner")
			ids := []string{}
			for _, el := range p.Elements {
				assert.Equal(t, "agent", el.Type, "non-agent %s must appear only in items", el.SourceId)
				ids = append(ids, el.SourceId)
			}
			require.Equal(t, []string{reviewAlphaID, reviewZuluID}, ids, "elements contains exactly the agents in case-insensitive name order")
			reviewReadback(t, api, p, raw)
		})
	}
}

func TestExportReview_RowsCarryKindOwnerSizeFileCountAndEdges(t *testing.T) {
	api := reviewFixture(t, true)
	p, _ := reviewCreate(t, api, reviewMixed)
	// File counts come from the fixture: each agent has agent.json + SOUL.md;
	// workspace has workspace.json + AGENT.md + delegation.json; knowledge has
	// one kb.json descriptor (its note travels once, in the two work files).
	for _, want := range []struct {
		kind, id, label, owner string
		files                  int
	}{
		{"agent", reviewAlphaID, "Agents", "", 2},
		{"agent", reviewZuluID, "Agents", "", 2},
		{"skill", reviewSkill, "Skills", "", 1},
		{"connector", reviewServer, "MCP servers", "", 1},
		{"workspace", reviewWS, "Workspaces", "", 3},
		{"work_files", reviewWS + "/work", "Work files", "workspace:" + reviewWS, 2},
		{"knowledge", reviewWS + "/kb", "Knowledge", "workspace:" + reviewWS, 1},
	} {
		r := reviewRow(t, p, want.kind+":"+want.id)
		assert.Equal(t, want.kind, r.Kind, "%s kind", r.Ref)
		assert.Equal(t, want.id, r.SourceId, "%s source_id is this install's ID", r.Ref)
		assert.Equal(t, want.label, r.KindLabel, "%s uses its plural group label", r.Ref)
		assert.Equal(t, "export", string(r.Action), "%s review action", r.Ref)
		owner := ""
		if r.Owner != nil {
			owner = *r.Owner
		}
		assert.Equal(t, want.owner, owner, "%s owner (top-level is empty)", r.Ref)
		if assert.NotNil(t, r.Bytes, "%s bytes", r.Ref) {
			assert.Greater(t, *r.Bytes, int64(0), "%s nonempty fixture bytes", r.Ref)
		}
		if assert.NotNil(t, r.FileCount, "%s file_count, including descriptor files", r.Ref) {
			assert.Equal(t, want.files, *r.FileCount, "%s file_count", r.Ref)
		}
		needs := []string{}
		switch want.kind {
		case "agent":
			needs = []string{"skill:" + reviewSkill, "connector:" + reviewServer}
			assert.Equal(t, []string{"workspace:" + reviewWS}, reviewStrings(r.RequiredBy), "%s pulled in by workspace", r.Ref)
		case "workspace":
			needs = []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID}
		case "skill", "connector":
			assert.ElementsMatch(t, []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID}, reviewStrings(r.RequiredBy), "%s has both referrers, once each", r.Ref)
		}
		assert.ElementsMatch(t, needs, reviewStrings(r.Requires), "%s exact included dependency set", r.Ref)
	}
}

func TestExportReview_SizeEstimateSumsItemsNotElements(t *testing.T) {
	api := reviewFixture(t, true)
	p, _ := reviewCreate(t, api, reviewMixed)
	require.Len(t, *p.Items, 7, "fixture exercises all six non-memory kinds and two agents")
	total := reviewSizeSum(t, p)
	var agents int64
	for _, el := range p.Elements {
		agents += el.Bytes
	}
	require.Greater(t, total, agents, "CA 73: positive non-agent contribution prevents an elements-only false green")
	work := reviewRow(t, p, "work_files:"+reviewWS+"/work")
	require.NotNil(t, work.Bytes)
	require.Equal(t, int64(len(reviewWork)+len(reviewNote)), *work.Bytes, "work bytes come from the two literal fixture bodies; marker directory contributes no bytes")
}

func TestExportReview_ExcludedDependenciesLeaveNoRowEdgeOrSize(t *testing.T) {
	for _, tc := range []struct{ kind, id string }{{"skill", reviewSkill}, {"connector", reviewServer}} {
		t.Run("review_"+tc.kind, func(t *testing.T) {
			api := reviewFixture(t, false)
			before, _ := reviewCreate(t, api, reviewAgents)
			excluded := tc.kind + ":" + tc.id
			r := reviewRow(t, before, excluded)
			require.NotNil(t, r.Bytes)
			require.Greater(t, *r.Bytes, int64(0), "nonzero excluded item is a size-sum control")
			body := `{"scope":"agents","agent_ids":["review-zulu","review-alpha"],"exclude":[{"type":"` + tc.kind + `","id":"` + tc.id + `"}]}`
			p, _ := reviewCreate(t, api, body)
			want := append(make([]string, 0, 3), "agent:"+reviewAlphaID, "agent:"+reviewZuluID)
			remaining := "connector:" + reviewServer
			if tc.kind == "connector" {
				remaining = "skill:" + reviewSkill
			}
			want = append(want, remaining)
			require.Equal(t, want, reviewRefs(p), "only the excluded dependency disappears")
			left := []string{}
			for _, row := range p.LeftOut {
				if row.Reason == "excluded_by_user" {
					require.NotNil(t, row.Ref, "S5 R5 names every excluded item")
					left = append(left, *row.Ref)
				}
			}
			require.Equal(t, []string{excluded}, left, "exact excluded_by_user ref")
			for _, row := range *p.Items {
				assert.NotContains(t, reviewStrings(row.Requires), excluded, "%s must not retain an excluded dependency", row.Ref)
				if row.Kind == "agent" {
					assert.Equal(t, []string{remaining}, reviewStrings(row.Requires), "%s keeps its other dependency", row.Ref)
				}
			}
			reviewSizeSum(t, p)
		})
	}
}

func TestExportReview_PostAndGetWriteNothingUnderHome(t *testing.T) {
	api := reviewFixture(t, true)
	paths := reviewListing(t, api.homePath)
	contents := snapshotHome(t, api.homePath)
	p, raw := reviewCreate(t, api, reviewMixed)
	assert.Equal(t, paths, reviewListing(t, api.homePath), "POST must not create even an empty directory or agent lock")
	assert.Equal(t, contents, snapshotHome(t, api.homePath), "POST changes no file bytes or mtime, including config and audit")
	reviewReadback(t, api, p, raw)
	assert.Equal(t, paths, reviewListing(t, api.homePath), "GET must not create files, directories or agent locks")
	assert.Equal(t, contents, snapshotHome(t, api.homePath), "GET changes no file bytes or mtime")
}

func TestExportReview_HomeInstrumentDetectsAnAddedAgentLock(t *testing.T) {
	// Positive control is a separate folder, never a planted product write.
	home := t.TempDir()
	paths, contents := reviewListing(t, home), snapshotHome(t, home)
	reviewWriteFile(t, filepath.Join(home, "entities", "agents", "control.lock"), "")
	require.NotEqual(t, paths, reviewListing(t, home), "listing detects a zero-byte sidecar and its directories")
	require.NotEqual(t, contents, snapshotHome(t, home), "content snapshot detects the zero-byte sidecar too")
}

func TestExportReview_InvalidSelectionHasCodeAndReason(t *testing.T) {
	for _, tc := range []struct{ name, body, reason string }{
		{"review_empty_agents", `{"scope":"agents","agent_ids":[]}`, "no_roots"},
		{"review_empty_pick", `{"scope":"pick","roots":[]}`, "no_roots"},
		{"review_unknown_ref", `{"scope":"pick","roots":[{"type":"not_a_registered_kind","id":"missing"}]}`, "root_type_not_exportable"},
		{"review_unknown_scope", `{"scope":"not_a_scope","agent_ids":["` + specSourceID + `"]}`, ""},
		{"review_scope_roots_mismatch", `{"scope":"everything","agent_ids":["review-alpha"]}`, "scope_roots_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			code := "export_selection_invalid"
			if tc.name == "review_unknown_scope" {
				b1SeedMainWriter(t, api, specSourceID, "Writer")
				code = ""
			}
			er := requirePackageStatus(t, callPackagePlanCreate(t, api, tc.body), http.StatusBadRequest, code)
			if tc.reason != "" {
				require.Equal(t, tc.reason, packageDetail(er, "reason"), "S5 exact refusal reason")
			} else {
				// CA ruling 129: unknown scope is a field shape error, not a selection refusal.
				require.Equal(t, "scope", packageErrField(er), "unknown scope names the exact invalid field")
				require.NotEqual(t, "export_selection_invalid", packageErrCode(er), "shape errors must not carry the selection refusal code")
			}
		})
	}
}

func TestExportReview_SecretsAndConnectorDisclosureFollowCaptureAndExclusion(t *testing.T) {
	for _, exclude := range []bool{false, true} {
		name := "review_connector_included"
		body := reviewAgents
		if exclude {
			name = "review_connector_excluded"
			body = `{"scope":"agents","agent_ids":["review-zulu","review-alpha"],"exclude":[{"type":"connector","id":"review-server"}]}`
		}
		t.Run(name, func(t *testing.T) {
			api := reviewFixture(t, false)
			p, raw := reviewCreate(t, api, body)
			codes := make([]string, 0, len(p.Disclosures))
			for _, d := range p.Disclosures {
				codes = append(codes, d.Code)
				if d.Code == "connector_address_check" {
					require.Equal(t, []string{reviewServer}, reviewStrings(d.Items), "B4C-06: exactly the captured connector name, never a stored ref/value")
				}
			}
			if exclude {
				require.Empty(t, p.NeedsSecrets, "excluded connector contributes no secret requirement")
				require.Equal(t, []string{"free_text_copied"}, codes, "excluded connector contributes no address-check disclosure")
			} else {
				require.Len(t, p.NeedsSecrets, 1, "shared connector contributes one header name, not one per agent")
				s := p.NeedsSecrets[0]
				require.Equal(t, "Authorization", s.Name)
				require.Equal(t, "connector_header", s.Kind)
				require.Equal(t, reviewServer, s.UsedBy)
				require.NotNil(t, s.UsedByRef)
				require.Equal(t, "connector:"+reviewServer, *s.UsedByRef)
				require.ElementsMatch(t, []string{"free_text_copied", "connector_address_check"}, codes, "contract plus B4C-06 disclosure codes")
				r := reviewRow(t, p, "connector:"+reviewServer)
				require.Equal(t, []string{"Authorization"}, reviewStrings(r.SecretNames))
				require.NotNil(t, r.AddressCheck)
				require.True(t, *r.AddressCheck, "URL-bearing connector carries the address-check flag")
			}
			// Manifest has needs_secrets, not disclosures. Pin the nonempty
			// independent oracle above, then compare the real capture outputs.
			exported := callPackageExport(t, api, body)
			require.Equal(t, http.StatusOK, exported.Code, "real export of identical selection; body=%s", exported.Body)
			manifest, _ := decodePackageBytes(t, exported.Body)
			var names []any
			if value, ok := manifest["needs_secrets"]; ok {
				require.NoError(t, json.Unmarshal(mustReviewJSON(t, value), &names))
			}
			if exclude {
				require.Empty(t, names, "real export also has no excluded-connector secret")
			} else {
				require.Equal(t, planMap(t, raw.Body)["needs_secrets"], manifest["needs_secrets"], "same capture, exact names-only secret rows")
			}
		})
	}
}

func mustReviewJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}
