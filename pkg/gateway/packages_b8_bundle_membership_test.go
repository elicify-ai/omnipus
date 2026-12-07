package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const b8SecondSource = "92929292-9292-4292-8292-929292929292"
const b8SecondLive = "82828282-8282-4282-8282-828282828282"

// CA161 QA R1–R4: use the real workspace kind and its TargetLookup. No hand-
// assembled JoinTargets map. Replan has no destination parameter; the selected
// destination is supplied only at Apply. Mixed R3c is the documented split.
func TestB8AgentKind_BundleWorkspaceAndDestinationSplit(t *testing.T) {
	cases := []struct {
		name            string
		members         []string
		hasWorkspace    bool
		wantW, wantDest []string
	}{
		{"both_listed", []string{specSourceID, b8SecondSource}, true, []string{b8LiveAgentID, b8SecondLive}, nil},
		{"only_A_listed", []string{specSourceID}, true, []string{b8LiveAgentID}, []string{b8SecondLive}},
		{"none_listed", nil, false, nil, []string{b8LiveAgentID, b8SecondLive}},
	}
	for _, mode := range []string{"replace", "merge"} {
		for _, policy := range []string{"automatic", "person"} {
			for _, tc := range cases {
				t.Run(mode+"/"+policy+"/"+tc.name, func(t *testing.T) {
					f := newB8GatewayFixture(t, true)
					seedListedAgent(t, f.api, config.AgentConfig{ID: b8SecondLive, Name: "Reviewer", Type: config.AgentTypeCustom, Description: "local reviewer"})
					var extra []b8BundleElement
					var bundleWS string
					var beforeTeam []string
					if tc.hasWorkspace {
						bundleWS = createWorkspaceViaAPI(t, f.api, "Bundle team", "")
						before := b8LoadTeam(t, f.api.homePath, bundleWS)
						beforeTeam = append([]string(nil), before...)
						extra = append(extra, b8WorkspaceElement(t, "bundle-w", "Bundle team", tc.members))
					}
					b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID, b8SecondSource}, []string{"Writer", "Reviewer"}, extra...))
					preview := b8Preview(t, b8Replan(t, f, f.first, mode, nil))
					require.NotNil(t, preview.NeedsTargetWorkspace)
					require.Equal(t, len(tc.wantDest) > 0, *preview.NeedsTargetWorkspace, "R4: only unlisted agents need a destination; all-listed false kills joinsDestination-always-true")
					for ref, want := range map[string]string{"agent:" + specSourceID: b8LiveAgentID, "agent:" + b8SecondSource: b8SecondLive} {
						row := b8Row(t, preview.Items, ref)
						require.Equal(t, mode, string(row.Action))
						require.NotNil(t, row.TargetId)
						require.Equal(t, want, *row.TargetId)
					}
					got := b8Apply(t, f, f.first, mode, preview.PlanDigest, nil)
					require.Equal(t, http.StatusOK, got.Code, "real agent+workspace Apply; body=%s", got.Body)
					require.Empty(t, decodeApplyResult(t, got).Created, "existing agents do not get new IDs")
					require.ElementsMatch(t, tc.wantDest, b8LoadTeam(t, f.api.homePath, f.ws), "only unlisted existing IDs join the selected destination")
					if tc.hasWorkspace {
						require.ElementsMatch(t, tc.wantW, b8LoadTeam(t, f.api.homePath, bundleWS), "workspace team resolves bundle refs to the existing agent IDs")
					}
					dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
					journal, err := omnpkg.ReadJournal(dir)
					require.NoError(t, err)
					b8AssertDestinationJoinItems(t, dir, journal, tc.wantDest, f.ws)
					if policy == "person" {
						undo := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
						require.Equal(t, http.StatusOK, undo.Code, "real person Undo; body=%s", undo.Body)
					} else {
						// Durable reverse intent is recovery INPUT after a real Apply;
						// this does not claim to simulate a process crash window.
						journal.State, journal.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoAutomatic
						require.NoError(t, omnpkg.WriteJournal(dir, journal))
						require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
					}
					require.Empty(t, b8LoadTeam(t, f.api.homePath, f.ws), "Undo leaves every destination membership actually added")
					if tc.hasWorkspace {
						require.ElementsMatch(t, beforeTeam, b8LoadTeam(t, f.api.homePath, bundleWS), "R1: workspace inverse restores the exact pre-import team")
					}
				})
			}
		}
	}
}

func b8LoadTeam(t *testing.T, home, id string) []string {
	t.Helper()
	w, err := workspace.LoadRecord(home, id)
	require.NoError(t, err)
	return w.CoreTeam
}

func b8AssertDestinationJoinItems(t *testing.T, dir string, journal omnpkg.JournalFile, want []string, destination string) {
	t.Helper()
	private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
	require.NoError(t, err)
	defer private.Close()
	run := &omnpkg.RunContext{Private: private}
	var got []string
	for _, item := range journal.Items {
		if item.Kind != "agent" || item.Phase != omnpkg.PhaseAgentsJoined {
			continue
		}
		got = append(got, item.Target)
		done, receiptErr := run.Receipts(&item).Completed()
		require.NoError(t, receiptErr)
		require.Equal(t, []string{"team:" + destination}, done, "R2: exact proof names only the chosen destination")
	}
	require.ElementsMatch(t, want, got, "R1: no agent-kind phase40 item for any agent named by bundle workspace")
}

// R4's no-bundle control also asserts the raw HTTP boolean, avoiding a helper
// that might manufacture a default value when the server omits the field.
func TestB8AgentKind_ReplanNoBundleAndNoDestinationNeedsWorkspace(t *testing.T) {
	f := newB8GatewayFixture(t, true)
	got := b8Replan(t, f, f.first, "replace", nil)
	preview, row := b8AgentRow(t, got)
	require.Equal(t, "replace", string(row.Action))
	require.NotNil(t, preview.NeedsTargetWorkspace)
	require.True(t, *preview.NeedsTargetWorkspace, "unlisted replaced agent needs the Apply destination")
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(got.Body, &raw))
	require.Equal(t, "true", string(raw["needs_target_workspace"]))
}
