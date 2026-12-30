package gateway

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-5, row 4: a memory omission accurately reflects the resulting bundle,
// including a workspace with no selected agents (not an agent-only branch).
func TestExportMemoryReview_OmissionMatchesBundleForAgentAndAgentlessWorkspace(t *testing.T) {
	for _, ownerKind := range []string{"agent", "workspace"} {
		t.Run(ownerKind, func(t *testing.T) {
			s := newExportMemoryServer(t)
			selection := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{}}
			var id string
			var want []byte
			if ownerKind == "agent" {
				id = specSourceID
				home := s.seedAgent(t, id, "Pick this writer", "")
				want = seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(home), id, exportMemoryFactOne)
				catalog, _ := s.catalog(t)
				root := exportMemoryRoot(t, catalog, "agent", id)
				selection.AgentIds = []string{root.Id}
				selection.Types = exportMemoryTypes("memory")
			} else {
				id = createWorkspaceViaAPI(t, s.api, "Workspace with no agents", "")
				want = seedExportMemoryNote(t, memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, id), specSourceID, exportMemoryFactOne)
				catalog, _ := s.catalog(t)
				root := exportMemoryRoot(t, catalog, "workspace", id)
				selection.Roots = &[]gen.PackageElementRef{root}
				selection.Types = exportMemoryTypes("memory")
			}

			t.Run("included", func(t *testing.T) {
				plan := s.review(t, selection)
				_, files := decodePackageBytes(t, s.download(t, plan))
				assert.Equal(t, map[string][]byte{exportMemoryArchiveNote(ownerKind, id, exportMemoryFactOne): want},
					exportMemoryArchiveFiles(files), "chosen memory belongs in the downloaded file")
				assert.Empty(t, exportMemoryOmissionText(plan), "do not say memory is left out when it was selected and travels")
			})
			t.Run("omitted", func(t *testing.T) {
				selection.Types = exportMemoryTypes()
				plan := s.review(t, selection)
				_, files := decodePackageBytes(t, s.download(t, plan))
				assert.Empty(t, exportMemoryArchiveFiles(files), "unselected memory must not travel")
				text := exportMemoryOmissionText(plan)
				require.Len(t, text, 1, "Left out of the file must explain the omitted %s memory", ownerKind)
				assert.NotEmpty(t, strings.TrimSpace(text[0]), "the omission must give a person a reason")
			})
		})
	}
}

// FR-5, row 5: accepting one memory must not hide another owner's omission.
func TestExportMemoryReview_OneOfTwoOmissionsNamesOnlyExcludedOwner(t *testing.T) {
	s := newExportMemoryServer(t)
	const keptID = "670461cc-15de-4e8d-90f4-847eb5d78efb"
	const excludedName, keptName = "Amber Writer", "Violet Writer"
	excludedHome := s.seedAgent(t, specSourceID, excludedName, "")
	keptHome := s.seedAgent(t, keptID, keptName, "")
	seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(excludedHome), specSourceID, exportMemoryFactOne)
	want := seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(keptHome), keptID, exportMemoryFactTwo)
	catalog, _ := s.catalog(t)
	first := exportMemoryRoot(t, catalog, "agent", specSourceID)
	second := exportMemoryRoot(t, catalog, "agent", keptID)
	// The qualified owned ID is defined by B5-01. Use the contract even if the
	// pre-repair list omits the row, so this test isolates the omission report.
	req := gen.PackageExportPlanRequest{
		Scope: "pick", AgentIds: []string{first.Id, second.Id}, Types: exportMemoryTypes("memory"),
		Exclude: &[]gen.PackageElementRef{{Type: "agent_memory", Id: "agent:" + first.Id}},
	}
	plan := s.review(t, req)
	_, files := decodePackageBytes(t, s.download(t, plan))
	assert.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", keptID, exportMemoryFactTwo): want},
		exportMemoryArchiveFiles(files), "only the other writer's memory travels")
	text := exportMemoryOmissionText(plan)
	require.Len(t, text, 1, "review must report the one memory excluded by choice")
	assert.Contains(t, text[0], excludedName, "name the owner of the memory left out; an opaque ref alone is not enough")
	assert.NotContains(t, text[0], keptName, "do not name the owner whose memory is included")
}

func exportMemoryOmissionText(plan gen.PackageExportPlan) []string {
	var text []string
	for _, row := range plan.LeftOut {
		if row.Type == "agent_memory" {
			words := row.Message
			if row.Items != nil {
				words += " " + strings.Join(*row.Items, " ")
			}
			text = append(text, words)
		}
	}
	return text
}

// FR-4, server half of row 9: preflight advertises the same prompt problem as
// direct export, and a bad agent cannot spoil a real backup of good items.
func TestExportMemoryReview_BlankPromptIsMarkedAndOtherAgentsStillExport(t *testing.T) {
	s := newExportMemoryServer(t)
	const goodID = "670461cc-15de-4e8d-90f4-847eb5d78efb"
	const badName = "Writer without a prompt"
	bad := s.seedAgent(t, specSourceID, badName, "")
	good := s.seedAgent(t, goodID, "Ready writer", "")
	reviewWriteFile(t, filepath.Join(bad, "SOUL.md"), "  \n\t")
	want := seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(good), goodID, exportMemoryFactOne)

	picked := gen.PackageExportPlanRequest{Scope: "agents", AgentIds: []string{specSourceID}}
	got := s.call(t, http.MethodPost, "/api/v1/packages/export/plan", "application/json", b8JSON(t, picked))
	requirePackageStatus(t, got, http.StatusUnprocessableEntity, "agent_prompt_missing")

	catalog, _ := s.catalog(t)
	exportMemoryRoot(t, catalog, "agent", goodID)
	t.Run("catalog", func(t *testing.T) {
		matches := 0
		for _, row := range catalog.Items {
			if row.Ref == "agent:"+specSourceID {
				matches++
				assert.Equal(t, badName, row.Name)
				assert.False(t, row.Exportable, "a promptless agent must be marked unavailable before export")
				if assert.NotNil(t, row.Reason, "the list explains the prompt refusal") {
					assert.Regexp(t, `(?i)\b((no|missing|blank|empty)\s+(agent\s+)?prompt|prompt\b.*\b(missing|blank|empty))\b`,
						*row.Reason, "the reason says the agent's prompt is missing or empty")
				}
			}
		}
		assert.Equal(t, 1, matches, "do not hide the unavailable own agent")
	})
	t.Run("backup", func(t *testing.T) {
		request := exportMemoryEverything()
		request.Exclude = exportMemoryUnavailable(catalog, "agent")
		plan := s.review(t, request)
		_, files := decodePackageBytes(t, s.download(t, plan))
		require.Contains(t, files, agentSoulPath(goodID), "the eligible agent still exports")
		require.NotContains(t, files, agentSoulPath(specSourceID), "the unavailable agent's prompt does not export")
		require.NotContains(t, files, agentRecordPath(specSourceID), "the unavailable agent's record does not export")
		require.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", goodID, exportMemoryFactOne): want}, exportMemoryArchiveFiles(files))
	})
}
