package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-3, row 16: one workspace cannot list its knowledge, but this must not
// impair the neighboring workspace. A stale/forced request must still refuse.
func TestExportMemoryReview_UnreadableKnowledgeCanBeLeftOutButNotSilentlySkipped(t *testing.T) {
	s := newExportMemoryServer(t)
	healthy := seedExportMemoryBackup(t, s)
	const badID, badTitle = "blocked-workspace", "Blocked observatory"
	require.NoError(t, workspace.SaveRecord(s.api.homePath, workspace.Workspace{ID: badID, Name: badTitle, Status: "active"}))
	reviewWriteFile(t, filepath.Join(workspace.WorkspaceDir(s.api.homePath, badID), "AGENT.md"), "Usable workspace instructions.\n")
	work := workspace.WorkDir(s.api.homePath, badID)
	const obstructingBytes = "Synthetic file obstructing the workspace's work directory."
	reviewWriteFile(t, work, obstructingBytes)
	_, err := os.ReadDir(work)
	require.Error(t, err, "fixture: listing even as root cannot read a file as a directory")

	catalog, _ := s.catalog(t)
	root := exportMemoryRoot(t, catalog, "workspace", badID)
	t.Run("catalog", func(t *testing.T) {
		var unavailable, healthyBases int
		for _, row := range catalog.Items {
			if row.Kind != "knowledge" {
				continue
			}
			if row.Owner != nil && *row.Owner == "workspace:"+badID {
				unavailable++
				assert.Equal(t, "Knowledge bases of "+badTitle, row.Name)
				assert.False(t, row.Exportable)
				if assert.NotNil(t, row.Reason, "name the knowledge read problem before download") {
					assert.Equal(t, "The knowledge bases of this workspace could not be read, so they can't be exported now.", *row.Reason,
						"the catalog names the knowledge read problem in full, with no invented cause")
				}
			} else if row.Exportable {
				healthyBases++
			}
		}
		assert.Equal(t, 1, unavailable, "one named placeholder row for the one unreadable workspace")
		assert.Equal(t, 1, healthyBases, "the other workspace's knowledge remains offered")
	})
	t.Run("still_requested", func(t *testing.T) {
		request := gen.PackageExportPlanRequest{
			Scope: "workspace", AgentIds: []string{}, Roots: &[]gen.PackageElementRef{root}, Types: exportMemoryTypes("knowledge"),
		}
		got := s.call(t, http.MethodPost, "/api/v1/packages/export/plan", "application/json", b8JSON(t, request))
		er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "workspace_not_exportable")
		require.NotNil(t, er.Details, "the refusal carries the file/read check, not an unexplained failure")
		assert.Equal(t, "unreadable", (*er.Details)["check"], "the selected knowledge tree cannot be listed")
	})
	t.Run("backup", func(t *testing.T) {
		request := exportMemoryEverything()
		// The same obstructed work root also makes its work-files row unavailable.
		// The panel excludes both bad rows without dropping either workspace.
		request.Exclude = exportMemoryUnavailable(catalog, "knowledge", "work_files")
		plan := s.review(t, request)
		_, files := decodePackageBytes(t, s.download(t, plan))
		assert.Contains(t, files, "omnipus/workspaces/"+badID+"/workspace.json", "the otherwise usable workspace still travels")
		assert.Equal(t, exportMemoryKB, string(files[healthy.workPrefix+"knowledge/Observatory.md"]))
		assert.Equal(t, exportMemoryWork, string(files[healthy.workPrefix+"field-draft.txt"]))
		assert.Equal(t, healthy.memory, exportMemoryArchiveFiles(files))
		for name, data := range files {
			assert.NotContains(t, string(data), obstructingBytes, "unreadable work-root contents must not travel via %s", name)
		}
		const blockedRef = "knowledge:" + badID + "/"
		var matched []int
		for i := range plan.LeftOut {
			row := plan.LeftOut[i]
			if row.Ref != nil && *row.Ref == blockedRef {
				matched = append(matched, i)
			}
		}
		require.Len(t, matched, 1, "exactly one Left out omission for the blocked knowledge item")
		row := plan.LeftOut[matched[0]]
		assert.Equal(t, "knowledge", row.Type)
		assert.Equal(t, "unreadable", row.Reason,
			"#1094 FR-5: unavailable knowledge carries the export's unreadable classification, not a user choice or generic omission")
		require.NotNil(t, row.Items, "the omission names the blocked knowledge item")
		assert.Equal(t, []string{"Knowledge bases of " + badTitle}, *row.Items)
		// #1094 FR-5: unavailable knowledge is named with its real cause,
		// never as something the person chose not to include.
		text := exportMemoryLeftOutText(row.Message, row.Items)
		assert.Equal(t, "The knowledge bases of this workspace could not be read, so they can't be exported now.", row.Message,
			"the left-out row must state the complete knowledge read failure itself, not a generic, opt-out or invented cause")
		assert.NotRegexp(t, `(?i)(you chose|chose not to include|opted to leave out)`, text,
			"the left-out row must never tell the person they chose not to include unreadable knowledge")
	})
}

// FR-5, row 17: the same review the Download screen reads distinguishes
// unavailable items from an explicit user exclusion and names each item.
func TestExportMemoryReview_DownloadNamesUnavailableItemsWithRealReasons(t *testing.T) {
	s := newExportMemoryServer(t)
	const badMemoryID = "670461cc-15de-4e8d-90f4-847eb5d78efb"
	const omittedID = "8261fd37-4af4-47ab-8422-af4f1964a8cc"
	const promptName, memoryName, omittedName = "Amber Writer", "Cobalt Writer", "Violet Writer"
	bad := s.seedAgent(t, specSourceID, promptName, "")
	reviewWriteFile(t, filepath.Join(bad, "SOUL.md"), " \n")
	memoryOwner := s.seedAgent(t, badMemoryID, memoryName, "")
	const memoryObstructing = "Cannot be listed as a directory."
	reviewWriteFile(t, memrooms.ResolveAgentPrivateRoom(memoryOwner).MemoriesDir, memoryObstructing+"\n")
	s.seedAgent(t, omittedID, omittedName, "")

	catalog, _ := s.catalog(t)
	unreadableRows := exportMemoryRows(catalog, "agent:"+badMemoryID)
	require.Len(t, unreadableRows, 1, "the unreadable memory is still listed as one row")
	require.NotNil(t, unreadableRows[0].reason)
	assert.NotContains(t, *unreadableRows[0].reason, memoryObstructing,
		"#1094 FR-3 row 17: the decoded catalog reason must not carry the unreadable file's content")

	request := exportMemoryEverything()
	// Use the three documented ref shapes directly to isolate the server's
	// reason classification even on a baseline whose catalog hides the fault.
	request.Exclude = &[]gen.PackageElementRef{
		{Type: "agent", Id: specSourceID},
		{Type: "agent_memory", Id: "agent:" + badMemoryID},
		{Type: "agent", Id: omittedID},
	}
	plan := s.review(t, request)
	got := s.call(t, http.MethodGet, "/api/v1/packages/export/plan/"+plan.PlanId.String(), "", nil)
	require.Equal(t, http.StatusOK, got.Code, "Download must read the real held review; body=%s", got.Body)
	var reviewed gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &reviewed))
	require.Equal(t, plan.PlanId, reviewed.PlanId)
	_, files := decodePackageBytes(t, s.download(t, reviewed))
	require.Contains(t, files, agentRecordPath(badMemoryID), "a readable agent can travel without its unreadable memory")
	require.NotContains(t, files, agentRecordPath(specSourceID))
	require.NotContains(t, files, agentRecordPath(omittedID))
	require.Empty(t, exportMemoryArchiveFiles(files))

	for _, tc := range []struct{ name, ref, cause string }{
		{promptName, "agent:" + specSourceID, `(?i)\b((no|missing|blank|empty)\s+(agent\s+)?prompt|prompt\b.*\b(missing|blank|empty))\b`},
		{memoryName, "agent_memory:agent:" + badMemoryID, `(?i)\b(read\w*|list\w*|access\w*)\b`},
		{omittedName, "agent:" + omittedID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matched := 0
			for _, row := range reviewed.LeftOut {
				if row.Ref == nil || *row.Ref != tc.ref {
					continue
				}
				matched++
				assert.Contains(t, exportMemoryLeftOutText(row.Message, row.Items), tc.name, "Download needs the person's item name, not just its ref")
				if tc.cause == "" {
					assert.Equal(t, "excluded_by_user", row.Reason, "only the valid item was left out by choice")
				} else {
					assert.NotEqual(t, "excluded_by_user", row.Reason, "a real availability problem is not a user's choice")
					assert.Regexp(t, tc.cause, row.Message, "the server must explain the real reason")
					assert.NotContains(t, row.Message, memoryObstructing,
						"#1094 FR-3 row 17: the decoded Download message must not carry memory content")
					assert.NotContains(t, row.Reason, memoryObstructing,
						"#1094 FR-3 row 17: the decoded Download reason must not carry memory content")
				}
			}
			assert.Equal(t, 1, matched, "exactly one Download omission for %s", tc.ref)
		})
	}
}

func exportMemoryLeftOutText(message string, items *[]string) string {
	if items == nil {
		return message
	}
	return message + " " + strings.Join(*items, " ")
}
