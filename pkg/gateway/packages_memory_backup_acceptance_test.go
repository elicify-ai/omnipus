package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

var memoryBackupReadReason = regexp.MustCompile(`(?i)\b(read\w*|list\w*|access\w*)\b`)

func memoryBackupSummaryPath(ws, id string) string {
	return "omnipus/memory/workspace/" + ws + "/carry-forward/" + id + ".md"
}

func seedMemoryBackupWorkspace(t *testing.T, s exportMemoryServer, id, name string) memrooms.Room {
	t.Helper()
	require.NoError(t, workspace.SaveRecord(s.api.homePath, workspace.Workspace{ID: id, Name: name, Status: "active"}))
	reviewWriteFile(t, filepath.Join(workspace.WorkspaceDir(s.api.homePath, id), "AGENT.md"), "Record the observations.\n")
	return memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, id)
}

func seedMemoryBackupSummary(t *testing.T, room memrooms.Room, id, body string) {
	t.Helper()
	reviewWriteFile(t, filepath.Join(room.Root, "carry-forward", id+".md"), body)
}

func memoryBackupHeldReview(t *testing.T, s exportMemoryServer, plan gen.PackageExportPlan) gen.PackageExportPlan {
	t.Helper()
	got := s.call(t, http.MethodGet, "/api/v1/packages/export/plan/"+plan.PlanId.String(), "", nil)
	require.Equal(t, http.StatusOK, got.Code, "read the Download step's review; body=%s", got.Body)
	var reviewed gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &reviewed))
	require.Equal(t, plan.PlanId, reviewed.PlanId)
	return reviewed
}

// FR-1/10/16/18: the summary is the workspace's only memory, not a work file or a knowledge note.
func TestMemoryBackupSummaryOnlyTracksMemoryNotOtherParts(t *testing.T) {
	for _, part := range []struct {
		name, relative, body string
		kept, without        gen.PackageExportPlanRequestTypes
	}{
		{"work_files", "observations.txt", "Work file only.\n", "files", "knowledge"},
		{"knowledge", "knowledge/Observatory.md", "Knowledge note only.\n", "knowledge", "files"},
	} {
		t.Run(part.name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			const ws, label = "summary-only-backup", "Summary-only observatory"
			const summary = "Mia remembers the blue dome.\n"
			room := seedMemoryBackupWorkspace(t, s, ws, label)
			seedMemoryBackupSummary(t, room, builtInMiaID, summary)
			work := workspace.WorkDir(s.api.homePath, ws)
			reviewWriteFile(t, filepath.Join(work, filepath.FromSlash(part.relative)), part.body)
			if part.kept == "knowledge" {
				require.NoError(t, os.MkdirAll(filepath.Join(work, "knowledge", knowledge.MarkerDirName), 0o700))
			}
			catalog, raw := s.catalog(t)
			root := exportMemoryRoot(t, catalog, "workspace", ws)
			t.Run("overview_memory_row", func(t *testing.T) {
				expectExportMemoryRow(t, catalog, "workspace:"+ws, "Shared memory", true)
				requireMemoryBackupEverythingOnly(t, raw, "agent_memory:workspace:"+ws)
			})
			for _, tc := range []struct {
				name                string
				types               *[]gen.PackageExportPlanRequestTypes
				pick, summary, part bool
				version             int
			}{
				{"all", nil, false, true, true, 4},
				{"without_other_part", exportMemoryTypes("memory", part.without), false, true, false, 4},
				{"without_memory", exportMemoryTypes(part.kept), false, false, true, 3},
				{"chosen", exportMemoryTypes("memory", part.kept), true, false, true, 3},
			} {
				t.Run(tc.name, func(t *testing.T) {
					req := exportMemoryEverything()
					req.Types = tc.types
					if tc.pick {
						req.Scope, req.Roots = "pick", &[]gen.PackageElementRef{root}
					}
					archive := s.download(t, s.review(t, req))
					m, files := builtInInspectDownload(t, archive)
					require.Equal(t, tc.version, m.FormatVersion)
					require.Contains(t, files, "omnipus/workspaces/"+ws+"/workspace.json")
					wantMemory := map[string][]byte{}
					if tc.summary {
						wantMemory[memoryBackupSummaryPath(ws, builtInMiaID)] = []byte(summary)
					}
					require.Equal(t, wantMemory, exportMemoryArchiveFiles(files))
					path := "omnipus/workspaces/" + ws + "/work/" + part.relative
					if tc.part {
						require.Equal(t, 1, m.Counts[part.name])
						require.Equal(t, part.body, string(files[path]))
					} else {
						require.NotContains(t, m.Counts, part.name)
						if part.kept == "files" {
							require.NotContains(t, files, path)
						}
					}
					if tc.name == "all" {
						// Bootstrap the restore fixture outside the source home so
						// its default workspace cannot enter subsequent backups.
						t.Setenv("OMNIPUS_HOME", t.TempDir())
						dest := newExportMemoryServer(t)
						builtInSeedAgent(t, dest, builtInMiaID)
						builtInUpload(t, dest, archive)
					}
				})
			}
		})
	}
}

func requireMemoryBackupEverythingOnly(t *testing.T, raw []byte, ref string) {
	t.Helper()
	// Assert the new wire flag directly, including when a reader predates the optional field.
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc))
	var items []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(doc["items"], &items))
	matches := 0
	for _, row := range items {
		var actualRef string
		require.NoError(t, json.Unmarshal(row["ref"], &actualRef))
		if actualRef == ref {
			matches++
			require.Equal(t, "true", string(row["everything_only"]), "the summary-only row is only offered for Everything")
		}
	}
	require.Equal(t, 1, matches)
}

// FR-5: the omitted owner is disclosed before downloading, not anywhere in the file.
func TestMemoryBackupOmittedOwnerNameAbsentFromEntireArchive(t *testing.T) {
	for _, kind := range []string{"agent", "workspace"} {
		t.Run(kind, func(t *testing.T) {
			s := newExportMemoryServer(t)
			const omitted, retained = "ExcludedQuartzCanary", "RetainedBerylControl"
			const ws = "omitted-observatory"
			const keptID = "70c1f524-69ab-4c93-b4dc-3ce48f1ae3db"
			s.seedAgent(t, keptID, retained, "")
			id := specSourceID
			if kind == "workspace" {
				id = ws
				room := seedMemoryBackupWorkspace(t, s, ws, omitted)
				seedExportMemoryNote(t, room, keptID, exportMemoryFact{"excluded-note", omitted + " note.\n"})
			} else {
				home := s.seedAgent(t, id, omitted, "")
				seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(home), id, exportMemoryFact{"excluded-note", omitted + " note.\n"})
			}
			catalog, _ := s.catalog(t)
			req := exportMemoryEverything()
			req.Exclude = &[]gen.PackageElementRef{exportMemoryRoot(t, catalog, kind, id)}
			held := memoryBackupHeldReview(t, s, s.review(t, req))
			requireMemoryBackupOmission(t, held, kind+":"+id, omitted, true)
			archive := s.download(t, held)
			_, files := builtInInspectDownload(t, archive)
			require.Contains(t, string(files[agentRecordPath(keptID)]), retained)
			plainTar := string(decompressZstd(t, archive))
			require.Contains(t, plainTar, retained, "control: this scan includes actual unpacked content")
			require.NotContains(t, plainTar, omitted, "inspect the whole tar, including headers, manifest, and every payload")
		})
	}
}

const (
	memoryBackupNeutralOmission  = "Not included in this file."
	memoryBackupManifestOmission = "Some memory is not in this file."
)

// FR-5: the named Download row for unticked memory uses a neutral sentence.
func TestMemoryBackupNamesReadableOmissionWithoutAttributingAChoice(t *testing.T) {
	s := newExportMemoryServer(t)
	const owner = "Readable Cedar Writer"
	home := s.seedAgent(t, specSourceID, owner, "")
	note := exportMemoryFact{"readable-observation", "Readable memory control.\n"}
	want := seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(home), specSourceID, note)
	path := exportMemoryArchiveNote("agent", specSourceID, note)
	with := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{specSourceID}, Types: exportMemoryTypes("memory")}
	_, included := builtInInspectDownload(t, s.download(t, s.review(t, with)))
	require.Equal(t, want, included[path], "the omitted memory was healthy and would travel if requested")

	// Pick retains the agent, but unticking its only memory leaves no included parts.
	without := gen.PackageExportPlanRequest{
		Scope: "pick", AgentIds: []string{specSourceID}, Roots: &[]gen.PackageElementRef{}, Types: exportMemoryTypes(),
		Exclude: &[]gen.PackageElementRef{{Type: "agent_memory", Id: "agent:" + specSourceID}},
	}
	held := memoryBackupHeldReview(t, s, s.review(t, without))
	var matching []string
	for _, row := range held.LeftOut {
		if row.Type == "agent_memory" && row.Ref != nil && *row.Ref == "agent_memory:agent:"+specSourceID {
			require.Equal(t, memoryBackupNeutralOmission, row.Message, "the Download text does not attribute the omission to a person")
			matching = append(matching, exportMemoryLeftOutText(row.Message, row.Items))
		}
	}
	require.Len(t, matching, 1, "one readable omitted memory is named on Download")
	require.Contains(t, matching[0], owner)
	_, files := builtInInspectDownload(t, s.download(t, held))
	require.Empty(t, exportMemoryArchiveFiles(files), "no memory path is in the downloaded file")
	require.Contains(t, string(files[agentRecordPath(specSourceID)]), owner, "the own agent itself was selected")
}

// FR-5: Download identifies an omitted memory, but the saved file does not.
func TestMemoryBackupManifestOmitsNamesFromMemoryOmissionRows(t *testing.T) {
	s := newExportMemoryServer(t)
	const control = "RetainedBerylWriter"
	s.seedAgent(t, specSourceID, control, "")
	builtInSeedAgent(t, s, builtInMiaID, builtInFirst)
	path := exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst)
	_, included := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	require.Contains(t, included, path, "Mia's note would otherwise travel")

	req := exportMemoryEverything()
	req.Exclude = &[]gen.PackageElementRef{{Type: "agent_memory", Id: "agent:mia"}}
	held := memoryBackupHeldReview(t, s, s.review(t, req))
	requireMemoryBackupOmission(t, held, "agent_memory:agent:mia", "Mia", true)
	archive := s.download(t, held)
	rawManifest, files := decodePackageBytes(t, archive)
	require.NotContains(t, files, path)
	rows, ok := rawManifest["left_out"].([]any)
	require.True(t, ok, "the archived manifest records items left out")
	memoryRows := 0
	for _, entry := range rows {
		row, ok := entry.(map[string]any)
		require.True(t, ok)
		if row["type"] != "agent_memory" {
			continue
		}
		memoryRows++
		require.NotContains(t, row, "items", "an archived memory omission has no names list, not even an empty field")
		require.Equal(t, memoryBackupManifestOmission, row["message"])
	}
	require.Positive(t, memoryRows, "the neutral memory-omission row is present")
	plainTar := string(decompressZstd(t, archive))
	require.Contains(t, plainTar, control, "the whole-file scan sees a retained name")
	require.NotContains(t, plainTar, "Mia", "no omitted name in any archive payload or header")
}

func requireMemoryBackupOmission(t *testing.T, held gen.PackageExportPlan, ref, name string, byChoice bool) {
	t.Helper()
	var texts []string
	for _, row := range held.LeftOut {
		if row.Ref == nil || *row.Ref != ref {
			continue
		}
		texts = append(texts, exportMemoryLeftOutText(row.Message, row.Items))
		if byChoice {
			require.Equal(t, "excluded_by_user", row.Reason)
		} else {
			require.NotEqual(t, "excluded_by_user", row.Reason)
			require.Regexp(t, memoryBackupReadReason, row.Message)
			require.NotContains(t, strings.ToLower(row.Message), "you chose not to include")
		}
	}
	require.Len(t, texts, 1, "one named omission for %s", ref)
	require.Contains(t, texts[0], name)
}

// FR-16: an explicit built-in omission covers both storage locations.
func TestMemoryBackupExcludesOneBuiltInsNotesAndSummaries(t *testing.T) {
	s := newExportMemoryServer(t)
	const ws, secondWS = "selective-summaries", "second-selective-summaries"
	const miaSummary, jimSummary = "Mia counted six stars.\n", "Jim drew the western ridge.\n"
	const miaSecondSummary, jimSecondSummary = "Mia marked the second observatory.\n", "Jim noted the new waypoint.\n"
	room := seedMemoryBackupWorkspace(t, s, ws, "Selective summaries")
	otherRoom := seedMemoryBackupWorkspace(t, s, secondWS, "Second selective summaries")
	builtInSeedAgent(t, s, builtInMiaID, builtInFirst)
	builtInSeedAgent(t, s, builtInJimID, builtInSecond)
	seedMemoryBackupSummary(t, room, builtInMiaID, miaSummary)
	seedMemoryBackupSummary(t, room, builtInJimID, jimSummary)
	seedMemoryBackupSummary(t, otherRoom, builtInMiaID, miaSecondSummary)
	seedMemoryBackupSummary(t, otherRoom, builtInJimID, jimSecondSummary)
	miaPath := exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst)
	jimPath := exportMemoryArchiveNote("agent", builtInJimID, builtInSecond)
	miaBytes := fileBytes(t, filepath.Join(builtInRoom(s, builtInMiaID).MemoriesDir, builtInFirst.id+".md"))
	jimBytes := fileBytes(t, filepath.Join(builtInRoom(s, builtInJimID).MemoriesDir, builtInSecond.id+".md"))
	miaCF, jimCF := memoryBackupSummaryPath(ws, builtInMiaID), memoryBackupSummaryPath(ws, builtInJimID)
	_, all := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	require.Equal(t, map[string][]byte{
		miaPath: miaBytes, jimPath: jimBytes, miaCF: []byte(miaSummary), jimCF: []byte(jimSummary),
		memoryBackupSummaryPath(secondWS, "mia"): []byte(miaSecondSummary),
		memoryBackupSummaryPath(secondWS, "jim"): []byte(jimSecondSummary),
	}, exportMemoryArchiveFiles(all))
	req := exportMemoryEverything()
	req.Exclude = &[]gen.PackageElementRef{{Type: "agent_memory", Id: "agent:mia"}}
	_, files := builtInInspectDownload(t, s.download(t, s.review(t, req)))
	require.Equal(t, map[string][]byte{jimPath: jimBytes, jimCF: []byte(jimSummary),
		memoryBackupSummaryPath(secondWS, "jim"): []byte(jimSecondSummary)}, exportMemoryArchiveFiles(files))
}

// FR-11/22: a choice made against the overview is still binding when a room recovers.
func TestMemoryBackupHonorsUnavailableMiaExclusionAfterRecovery(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID, builtInSecond)
	room := builtInRoom(s, builtInMiaID)
	reviewWriteFile(t, room.MemoriesDir, "Temporarily not a directory.\n")
	catalog, _ := s.catalog(t)
	builtInCatalogMemory(t, catalog, builtInMiaID, "Memory of Mia", false)
	excluded := exportMemoryUnavailable(catalog, "agent_memory")
	require.NotNil(t, excluded)
	require.Equal(t, []gen.PackageElementRef{{Type: "agent_memory", Id: "agent:mia"}}, *excluded)
	require.NoError(t, os.Rename(room.MemoriesDir, room.MemoriesDir+".held"))
	seedExportMemoryNote(t, room, builtInMiaID, builtInFirst)
	_, all := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	require.Contains(t, all, exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst), "without the held exclusion the recovered note would travel")
	req := exportMemoryEverything()
	req.Exclude = excluded
	_, files := builtInInspectDownload(t, s.download(t, s.review(t, req)))
	jimBytes := fileBytes(t, filepath.Join(builtInRoom(s, builtInJimID).MemoriesDir, builtInSecond.id+".md"))
	require.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", builtInJimID, builtInSecond): jimBytes}, exportMemoryArchiveFiles(files))
}

func TestMemoryBackupIncludesSeventeenFullSizeNotes(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	room := builtInRoom(s, builtInMiaID)
	const noteCount, noteSize = 17, 512 * 1024
	want := make(map[string][]byte, noteCount)
	for i := 1; i <= noteCount; i++ {
		fact := exportMemoryFact{fmt.Sprintf("observation-%02d", i), fmt.Sprintf("Observation %02d.\n", i)}
		headerAndBody := seedExportMemoryNote(t, room, builtInMiaID, fact)
		require.Less(t, len(headerAndBody), noteSize)
		fact.body = strings.Repeat(string(rune('a'+i)), noteSize-len(headerAndBody)) + fact.body
		raw := seedExportMemoryNote(t, room, builtInMiaID, fact)
		require.Len(t, raw, noteSize, "the limit applies to total file bytes")
		parsed, err := memrooms.ReadMemoryFile(room.MemoriesDir, fact.id)
		require.NoError(t, err)
		require.Equal(t, fact.body, parsed.Body, "each input is a valid note")
		want[exportMemoryArchiveNote("agent", builtInMiaID, fact)] = raw
	}
	_, files := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	got := exportMemoryArchiveFiles(files)
	require.Len(t, got, noteCount)
	for path, raw := range want {
		require.Equal(t, len(raw), len(got[path]), "file %s length", path)
		require.True(t, string(raw) == string(got[path]), "file %s must travel byte for byte", path)
	}
	t.Run("malformed_note_left_out", func(t *testing.T) {
		bad := exportMemoryFact{id: "bad-observation"}
		reviewWriteFile(t, filepath.Join(room.MemoriesDir, bad.id+".md"), "No memory header.\n")
		_, err := memrooms.ReadMemoryFile(room.MemoriesDir, bad.id)
		require.Error(t, err, "the extra note is not valid")
		held := memoryBackupHeldReview(t, s, s.review(t, exportMemoryEverything()))
		var reasons []string
		for _, row := range held.LeftOut {
			if row.Type == "agent_memory" {
				reasons = append(reasons, row.Reason)
			}
		}
		require.Contains(t, reasons, "wrong_format", "the malformed note is left out as a format error")
		_, files := builtInInspectDownload(t, s.download(t, held))
		require.NotContains(t, files, exportMemoryArchiveNote("agent", "mia", bad))
		valid := exportMemoryArchiveFiles(files)
		require.Len(t, valid, noteCount)
		for path, raw := range want {
			require.True(t, string(raw) == string(valid[path]), "valid file %s still travels unchanged", path)
		}
	})
}

// FR-13: the first Mia note changes what the person agreed to download.
func TestMemoryBackupFirstMiaNoteInvalidatesHeldDownload(t *testing.T) {
	s := newExportMemoryServer(t)
	s.seedAgent(t, specSourceID, "Other backup content", "")
	builtInSeedAgent(t, s, builtInMiaID)
	req := exportMemoryEverything()
	held := memoryBackupHeldReview(t, s, s.review(t, req))
	require.NotContains(t, string(b8JSON(t, held)), "memory_copied")
	seedExportMemoryNote(t, builtInRoom(s, builtInMiaID), builtInMiaID, builtInFirst)
	got := s.call(t, http.MethodGet, "/api/v1/packages/export/plan/"+held.PlanId.String()+"/file", "", nil)
	requirePackageStatus(t, got, http.StatusConflict, "plan_stale")
	require.Empty(t, got.Hdr.Get("Content-Disposition"))
	fresh := memoryBackupHeldReview(t, s, s.review(t, req))
	require.Contains(t, string(b8JSON(t, fresh)), "memory_copied")
	_, files := builtInInspectDownload(t, s.download(t, fresh))
	require.Contains(t, files, exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst))
}

// FR-5: there are no other memory rows to supply the omission reason.
func TestMemoryBackupWriterOmissionDistinguishesReadFailureFromChoice(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		name := "person_left_out_readable_memory"
		if blocked {
			name = "only_memory_unreadable"
		}
		t.Run(name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			room := memrooms.ResolveAgentPrivateRoom(s.seedAgent(t, specSourceID, "Writer", ""))
			if blocked {
				reviewWriteFile(t, room.MemoriesDir, "This is not a memory directory.\n")
			} else {
				seedExportMemoryNote(t, room, specSourceID, exportMemoryFactOne)
			}
			// Use agent_ids to select the agent; the exclusion applies only to its memory.
			req := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{specSourceID},
				Types: exportMemoryTypes("memory"), Exclude: &[]gen.PackageElementRef{{Type: "agent_memory", Id: "agent:" + specSourceID}}}
			held := memoryBackupHeldReview(t, s, s.review(t, req))
			requireMemoryBackupOmission(t, held, "agent_memory:agent:"+specSourceID, "Writer", !blocked)
			_, files := builtInInspectDownload(t, s.download(t, held))
			require.Contains(t, files, agentRecordPath(specSourceID))
			require.Empty(t, exportMemoryArchiveFiles(files))
		})
	}
}

// FR-3: the selected memory becomes unavailable before the initial Export request.
func TestMemoryBackupWriterReadFailureAfterChoosingHasPlainReason(t *testing.T) {
	s := newExportMemoryServer(t)
	room := memrooms.ResolveAgentPrivateRoom(s.seedAgent(t, specSourceID, "Cedar Writer", ""))
	seedExportMemoryNote(t, room, specSourceID, exportMemoryFactOne)
	catalog, _ := s.catalog(t)
	request := exportMemoryPick(t, catalog, specSourceID)
	require.NoError(t, os.Rename(room.MemoriesDir, room.MemoriesDir+".held"))
	reviewWriteFile(t, room.MemoriesDir, "This is not a memory directory.\n")
	got := s.call(t, http.MethodPost, "/api/v1/packages/export/plan", "application/json", b8JSON(t, request))
	er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "memory_not_exportable")
	require.Equal(t, "Cedar Writer’s memory folder could not be read. Check the permissions of the folder, or leave this memory out, and try again.", er.Error)
	require.NotContains(t, er.Error, "memory_not_exportable", "the message is for the person, the code is for software")
}

// FR-16: the acceptance roster is literal, rather than selected by the same default as the backup.
func TestMemoryBackupUsesTheSixSpecifiedMemoryEnabledBuiltIns(t *testing.T) {
	s := newExportMemoryServer(t)
	var enabled, disabled []string
	for _, a := range builtInSeededRoster(t) {
		// The shipped roster includes delegation-only and system agents;
		// the base chat-target predicate deliberately excludes them.
		id := coreagent.CoreAgentID(a.ID)
		if coreagent.ByID(id) == nil && coreagent.SystemAgentByID(id) == nil {
			continue
		}
		if a.MemoryEnabledEffective() {
			enabled = append(enabled, a.ID)
		} else {
			disabled = append(disabled, a.ID)
		}
		builtInSeedAgent(t, s, a.ID, builtInFirst)
	}
	require.ElementsMatch(t, []string{"mia", "jim", "omnipus", "worker", "planner", "researcher"}, enabled)
	require.ElementsMatch(t, []string{"judge", "plansupervisor"}, disabled)
	m, _ := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	owners := make([]string, 0, len(m.Elements))
	for _, e := range m.Elements {
		require.Equal(t, "agent_memory", e.Type)
		owners = append(owners, e.Owner)
	}
	require.ElementsMatch(t, []string{"agent:mia", "agent:jim", "agent:omnipus", "agent:worker", "agent:planner", "agent:researcher"}, owners)
}
