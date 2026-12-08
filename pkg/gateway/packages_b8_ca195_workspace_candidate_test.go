package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA195 follow-up / B8R-03a / D8-3/D8-4: only a stored, matching workspace
// is a Replace candidate. Both signed-in production entry points must refuse
// a non-candidate before changing managed content, not fall back to Add.
func TestB8WorkspaceReplace_NonCandidateRefusedBeforeWrite(t *testing.T) {
	for _, entry := range []string{"replan", "apply"} {
		for _, targetCase := range []string{"matching_record_control", "different_name_record", "folder_without_record"} {
			t.Run(entry+"/"+targetCase, func(t *testing.T) {
				f := newB8GatewayFixture(t, false)
				candidate := createWorkspaceViaAPI(t, f.api, "Studio", "local Studio")
				require.NotEqual(t, f.ws, candidate, "candidate and destination are distinct")
				require.NoError(t, workspace.WriteInstructions(f.api.homePath, candidate, "local Studio instructions\n"))
				require.NoError(t, workspace.WriteInstructions(f.api.homePath, f.ws, "keep unrelated destination instructions\n"))
				bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"},
					b8WorkspaceElement(t, "studio", "Studio", []string{specSourceID}))
				b8UploadBundle(t, f, bundle)
				target := candidate
				switch targetCase {
				case "different_name_record":
					target = f.ws // stored name is B8 destination, not Studio
					require.FileExists(t, filepath.Join(f.api.homePath, "workspaces", target+".json"))
				case "folder_without_record":
					target = "here-studio"
					canary := filepath.Join(workspace.WorkspaceDir(f.api.homePath, target), ".omnipus", "memories", "n1.md")
					require.NoError(t, os.MkdirAll(filepath.Dir(canary), 0o700))
					require.NoError(t, os.WriteFile(canary, []byte("person's memory; a folder is not a candidate\n"), 0o600))
					require.FileExists(t, canary, "control: the recordless target really has a memory folder")
					require.NoFileExists(t, filepath.Join(f.api.homePath, "workspaces", target+".json"))
				}
				const ref = "workspace:studio"
				valid := []gen.PackageImportDecision{{Ref: ref, Action: "replace", TargetId: &candidate}}
				before := b2WriteImage(t, f.api.homePath)
				control := b8Preview(t, b8Replan(t, f, f.first, "replace", valid))
				row := b8Row(t, control.Items, ref)
				require.Equal(t, gen.PackageItemRowActionReplace, row.Action)
				require.NotNil(t, row.TargetId)
				require.Equal(t, candidate, *row.TargetId, "control: a real stored matching candidate is accepted")
				require.NotNil(t, control.PlanDigest)
				require.Equal(t, before, b2WriteImage(t, f.api.homePath), "valid replan itself is read-only on managed content")
				if targetCase == "matching_record_control" {
					if entry == "apply" {
						got := b8Apply(t, f, f.first, "replace", control.PlanDigest, valid)
						require.Equal(t, http.StatusOK, got.Code, "actual matching-target Apply; body=%s", got.Body)
						result := decodeApplyResult(t, got)
						applied := b8Row(t, result.Items, ref)
						require.Equal(t, gen.PackageItemRowActionReplace, applied.Action)
						require.NotNil(t, applied.TargetId)
						require.Equal(t, candidate, *applied.TargetId)
						require.Equal(t, "imported instructions\n", string(fileBytes(t, filepath.Join(workspace.WorkspaceDir(f.api.homePath, candidate), "AGENT.md"))), "control: Apply really replaced instructions, not an always-refusing route")
					}
					return
				}
				bad := []gen.PackageImportDecision{{Ref: ref, Action: "replace", TargetId: &target}}
				var got packageHTTP
				if entry == "replan" {
					got = b8Replan(t, f, f.first, "replace", bad)
				} else {
					got = b8Apply(t, f, f.first, "replace", control.PlanDigest, bad)
				}
				er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "target_not_allowed")
				require.NotNil(t, er.Details)
				require.Equal(t, "not_a_candidate", (*er.Details)["reason"])
				require.Equal(t, ref, (*er.Details)["ref"])
				require.Equal(t, target, (*er.Details)["target_id"])
				require.Equal(t, before, b2WriteImage(t, f.api.homePath), "non-candidate refusal precedes every managed agent/workspace write, including identical-byte rewrites")
				state, err := f.api.packageRegistry().State(f.id)
				require.NoError(t, err)
				require.Equal(t, omnpkg.StagingReady, state, "refusal leaves the upload usable")
			})
		}
	}
}
