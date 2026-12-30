package gateway

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/stretchr/testify/require"
)

// FR-16, row 23: adding one legitimate built-in memory must not turn off
// dangling-owner validation for any other item. Control and negatives use
// independently encoded checked payloads, not an exporter that may omit them.
func TestBuiltInMemoryFormat4StillRejectsOtherMissingOwners(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	mia := builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst)
	const wsID = "ordinary-workspace"
	ws := b8WorkspaceElement(t, wsID, "Ordinary workspace", nil)
	work := b8WorkElement(wsID, map[string][]byte{"observations.txt": []byte("Weather is clear.\n")})
	workWrongOwner := work
	workWrongOwner.Element.Owner = "agent:" + builtInMiaID

	t.Run("valid_memory_and_normal_workspace_owner", func(t *testing.T) {
		p := builtInUpload(t, s, builtInBundle(t, 4, mia, ws, work))
		require.Equal(t, 4, p.Manifest.FormatVersion)
	})
	for _, tc := range []struct {
		name string
		bad  b8BundleElement
	}{
		{"made_up_owner", builtInMemoryElement("not-a-shipped-agent", "Not shipped", builtInSecond)},
		{"missing_own_agent", builtInMemoryElement(specSourceID, "Own agent missing from archive", builtInSecond)},
		{"memory_off_shipped_agent", builtInMemoryElement(string(coreagent.IDJudge), "Memory of Judge", builtInSecond)},
		{"built_in_owner_of_non_memory", workWrongOwner},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := builtInBundle(t, 4, mia, ws, tc.bad)
			got := builtInPostUpload(t, s, archive)
			er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "manifest_mismatch")
			require.NotNil(t, er.Details)
			require.Equal(t, "dangling_owner", (*er.Details)["reason"])
			require.Equal(t, tc.bad.Element.Owner, (*er.Details)["ref"])
			require.Equal(t, tc.bad.Element.Type+":"+tc.bad.Element.SourceID, (*er.Details)["element"])
		})
	}
}

// FR-17, row 24. The baseline reader must not be used to interpret the writer's
// archive header here: version and exact memory payload are inspected directly.
func TestBuiltInMemoryFormat4OnlyWhenCarried(t *testing.T) {
	s := newExportMemoryServer(t)
	s.seedAgent(t, specSourceID, "Own writer", "")
	own := exportMemoryArchiveNote("agent", specSourceID, builtInFirst)
	ownBytes := seedExportMemoryNote(t, builtInRoom(s, specSourceID), specSourceID, builtInFirst)
	without, raw := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	require.Equal(t, 3, without.FormatVersion)
	require.Equal(t, map[string][]byte{own: ownBytes}, exportMemoryArchiveFiles(raw))

	builtInSeedAgent(t, s, builtInMiaID, builtInSecond)
	mia := exportMemoryArchiveNote("agent", builtInMiaID, builtInSecond)
	archive := s.download(t, s.review(t, exportMemoryEverything()))
	with, raw := builtInInspectDownload(t, archive)
	require.Contains(t, raw, mia, "before testing version 4, prove this backup actually carries built-in memory")
	require.Equal(t, 4, with.FormatVersion)
	require.NotContains(t, raw, agentRecordPath(builtInMiaID))
	require.Len(t, exportMemoryArchiveFiles(raw), 2)

	createWorkspaceViaAPI(t, s.api, "Workspace for non-memory parts", "")
	req := exportMemoryEverything()
	req.Types = exportMemoryTypes("knowledge", "files")
	omitted, raw := builtInInspectDownload(t, s.download(t, s.review(t, req)))
	require.Equal(t, 3, omitted.FormatVersion, "installed built-ins do not alone trigger format 4")
	require.Empty(t, exportMemoryArchiveFiles(raw))
	require.Contains(t, raw, agentRecordPath(specSourceID), "the no-memory backup is not empty")
}

func TestBuiltInMemoryReaderAccepts4AndRefuses5(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	fixture := builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst)
	t.Run("4_is_accepted", func(t *testing.T) {
		p := builtInUpload(t, s, builtInBundle(t, 4, fixture))
		require.Equal(t, 4, p.Manifest.FormatVersion)
		require.Equal(t, map[string]int{"agent_memory": 1}, p.Manifest.Counts)
	})
	t.Run("5_is_too_new", func(t *testing.T) {
		got := builtInPostUpload(t, s, builtInBundle(t, 5, fixture))
		// The HTTP machine code is what selects the fixed B1 user message;
		// wording of the internal detail is not the screen's error copy.
		requirePackageStatus(t, got, http.StatusUnprocessableEntity, "package_too_new")
	})

	// Only format 4 may omit a built-in memory owner, and an ordinary
	// agent's memory still needs its owner even in format 4.
	for _, tc := range []struct {
		name    string
		version int
		memory  b8BundleElement
	}{
		{"4_rejects_memory_with_missing_ordinary_owner", 4, builtInMemoryElement(specSourceID, "Memory of own writer", builtInFirst)},
		{"3_rejects_mia_memory_without_mia", 3, fixture},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := builtInPostUpload(t, s, builtInBundle(t, tc.version, tc.memory))
			er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "manifest_mismatch")
			require.NotNil(t, er.Details)
			require.Equal(t, "dangling_owner", (*er.Details)["reason"])
			require.Equal(t, tc.memory.Element.Owner, (*er.Details)["ref"])
			require.Equal(t, tc.memory.Element.Ref, (*er.Details)["element"])
		})
	}
}

// FR-16/18, row 25; the screen consumes these facts. It must not infer the
// existence of built-in memory from the presence of its agent as a root.
func TestBuiltInMemoryOnlyEverythingCarriesItEvenWithoutOwnContent(t *testing.T) {
	t.Run("single_and_chosen_keep_only_selected_own_memory", func(t *testing.T) {
		s := newExportMemoryServer(t)
		builtInSeedAgent(t, s, builtInMiaID, builtInFirst)
		s.seedAgent(t, specSourceID, "Own writer with note", "")
		wantOwn := seedExportMemoryNote(t, builtInRoom(s, specSourceID), specSourceID, builtInSecond)
		for _, scope := range []gen.PackageExportPlanRequestScope{"agents", "pick"} {
			t.Run(string(scope), func(t *testing.T) {
				req := gen.PackageExportPlanRequest{Scope: scope, AgentIds: []string{specSourceID}, Types: exportMemoryTypes("memory")}
				m, files := builtInInspectDownload(t, s.download(t, s.review(t, req)))
				require.Equal(t, 3, m.FormatVersion)
				require.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", specSourceID, builtInSecond): wantOwn}, exportMemoryArchiveFiles(files))
				require.Contains(t, files, agentRecordPath(specSourceID))
				require.NotContains(t, files, agentRecordPath(builtInMiaID))
			})
		}
	})
	t.Run("catalog_and_backup_with_only_shipped_memory", func(t *testing.T) {
		s := newExportMemoryServer(t)
		builtInSeedAgent(t, s, builtInMiaID, builtInFirst)
		catalog, _ := s.catalog(t)
		builtInCatalogMemory(t, catalog, builtInMiaID, "Memory of Mia", true)
		plan := s.review(t, exportMemoryEverything())
		m, files := builtInInspectDownload(t, s.download(t, plan))
		require.Equal(t, 4, m.FormatVersion)
		require.Equal(t, map[string]int{"agent_memory": 1}, m.Counts, "only the memory, no agent or fabricated root")
		require.Len(t, m.Elements, 1)
		require.Equal(t, builtInMiaRef, m.Elements[0].Ref)
		require.Equal(t, "agent:"+builtInMiaID, m.Elements[0].Owner)
		path := exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst)
		require.Len(t, files, 1)
		require.Contains(t, files, path)
	})
}

func builtInCatalogMemory(t *testing.T, catalog gen.PackageCatalog, id, label string, offered bool) exportMemoryCatalogRow {
	t.Helper()
	owner := "agent:" + id
	for _, row := range catalog.Items {
		require.NotEqual(t, owner, row.Ref, "the built-in agent itself is never a root")
	}
	rows := exportMemoryRows(catalog, owner)
	require.Len(t, rows, 1, "one owned memory row for %s", id)
	row := rows[0]
	require.Equal(t, "agent_memory:"+owner, row.ref)
	require.Equal(t, owner, row.id)
	require.Equal(t, label, row.name)
	require.Equal(t, offered, row.exportable)
	return row
}

// FR-16/18, row 26. Seed every real roster entry, even those with memory off,
// so their absence is tested. A future seeded entry with memory on contributes
// to the complete expected set without a test-author-maintained include list.
func TestBuiltInMemoryFollowsTheRealMemoryEnabledRoster(t *testing.T) {
	s := newExportMemoryServer(t)
	wantOwners := map[string]string{}
	wantFiles := map[string][]byte{}
	memoryOff := map[string]bool{}
	for _, a := range builtInSeededRoster(t) {
		seedListedAgent(t, s.api, a)
		raw := seedExportMemoryNote(t, builtInRoom(s, a.ID), a.ID, builtInFirst)
		if a.MemoryEnabledEffective() {
			wantOwners["agent:"+a.ID] = "Memory of " + a.Name
			wantFiles[exportMemoryArchiveNote("agent", a.ID, builtInFirst)] = raw
		} else {
			memoryOff[a.ID] = true
		}
	}
	require.Contains(t, memoryOff, string(coreagent.IDJudge), "spec's memory-off fixture is real")
	require.Contains(t, memoryOff, string(coreagent.IDPlanSupervisor), "spec's memory-off fixture is real")
	require.Contains(t, wantOwners, "agent:"+builtInMiaID, "a vacuous empty roster cannot pass")

	t.Run("complete_catalog", func(t *testing.T) {
		catalog, _ := s.catalog(t)
		expected := make([]string, 0, len(wantOwners))
		var actual []string
		for owner, label := range wantOwners {
			builtInCatalogMemory(t, catalog, strings.TrimPrefix(owner, "agent:"), label, true)
			expected = append(expected, owner)
		}
		for _, row := range catalog.Items {
			require.NotEqual(t, "agent", row.Kind, "no shipped agent record can be picked")
			if row.Kind == "agent_memory" {
				require.NotNil(t, row.Owner)
				actual = append(actual, *row.Owner)
			}
		}
		require.ElementsMatch(t, expected, actual, "all and only enabled built-ins have catalog rows")
	})
	t.Run("complete_archive", func(t *testing.T) {
		m, files := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
		require.Equal(t, 4, m.FormatVersion)
		require.Equal(t, map[string]int{"agent_memory": len(wantOwners)}, m.Counts)
		require.Len(t, m.Elements, len(wantOwners))
		require.Equal(t, wantFiles, exportMemoryArchiveFiles(files))
		owners := make([]string, 0, len(m.Elements))
		expected := make([]string, 0, len(wantOwners))
		for owner := range wantOwners {
			expected = append(expected, owner)
		}
		for _, el := range m.Elements {
			require.Equal(t, "agent_memory", el.Type)
			require.Equal(t, "agent_memory:"+el.Owner, el.Ref)
			owners = append(owners, el.Owner)
		}
		require.ElementsMatch(t, expected, owners)
	})
}

// FR-22, row 28. As in FR-3, the request excludes actual unavailable catalog
// rows. An unreadable built-in's memory cannot block healthy parts of a backup.
func TestBuiltInMemoryUnreadableMiaIsNamedAndOthersStillBackUp(t *testing.T) {
	s := newExportMemoryServer(t)
	logPath := b5GatewayLogCapture(t, s.api.homePath)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID, builtInSecond)
	s.seedAgent(t, specSourceID, "Healthy own writer", "")
	const canary = "Synthetic obstructing bytes, not a disclosure."
	const body = canary + "\n"
	broken := builtInRoom(s, builtInMiaID).MemoriesDir
	reviewWriteFile(t, broken, body)
	_, err := os.ReadDir(broken)
	require.Error(t, err, "fixture cannot be listed even under a privileged test process")
	catalog, raw := s.catalog(t)
	require.NotContains(t, string(raw), body, "raw response must not carry the file content")
	mia := builtInCatalogMemory(t, catalog, builtInMiaID, "Memory of Mia", false)
	require.NotNil(t, mia.reason, "unavailable is not an unexplained disabled row")
	readCause := regexp.MustCompile(`(?i)\b(read\w*|list\w*|access\w*)\b`)
	require.Regexp(t, readCause, *mia.reason)
	require.NotContains(t, *mia.reason, canary,
		"#1094 FR-3 row 28: the decoded catalog reason must not carry memory content")
	builtInCatalogMemory(t, catalog, builtInJimID, "Memory of Jim", true)

	req := exportMemoryEverything()
	req.Exclude = exportMemoryUnavailable(catalog, "agent_memory")
	require.NotNil(t, req.Exclude)
	require.Equal(t, []gen.PackageElementRef{{Type: "agent_memory", Id: "agent:" + builtInMiaID}}, *req.Exclude)
	p := s.review(t, req)
	_, files := builtInInspectDownload(t, s.download(t, p))
	require.Contains(t, files, agentRecordPath(specSourceID))
	memory := exportMemoryArchiveFiles(files)
	require.Len(t, memory, 1)
	require.Contains(t, memory, exportMemoryArchiveNote("agent", builtInJimID, builtInSecond))
	var omitted []string
	for _, line := range p.LeftOut {
		if line.Ref != nil && *line.Ref == builtInMiaRef {
			require.NotEqual(t, "excluded_by_user", line.Reason, "failure to read is not a user decision")
			require.NotContains(t, line.Message, canary,
				"#1094 FR-3 row 28: the decoded Download message must not carry memory content")
			require.NotContains(t, line.Reason, canary,
				"#1094 FR-3 row 28: the decoded Download reason must not carry memory content")
			omitted = append(omitted, exportMemoryLeftOutText(line.Message, line.Items))
		}
	}
	require.Len(t, omitted, 1)
	builtInRequireLine(t, omitted, "backup review names the unavailable memory and why", builtInMiaLabel, readCause)
	logged, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(logged), "B5_NATIVE_READER_CONTROL", "prove the log capture can see native logger output")
	require.Contains(t, string(logged), "B5_SLOG_READER_CONTROL", "prove the log capture can see slog output")
	require.NotContains(t, string(logged), canary,
		"#1094 FR-3 row 28: the decoded log must not carry memory content")
}
