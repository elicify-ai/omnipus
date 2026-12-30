package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-5: Download names request exclusions; the bundle counts them by kind and reason.
func TestFullBackupKeepsUserExcludedIdentitiesOnlyInDownload(t *testing.T) {
	t.Run("actual_download_and_import", func(t *testing.T) {
		s := newExportMemoryServer(t)
		const (
			keepName = "Retained Celadon Control"
			keepWS   = "retained-celadon-workspace"
			omitWS   = "xenon-obsidian-ws-41"
			omitA    = "d1ae6ab0-898f-46a1-809b-642b60b1ed47"
			omitS    = "quartz-aurora-skill-42"
			omitS2   = "jade-aurora-skill-44"
			omitKB   = "VeridianArchiveQ948"
			refusedA = "bad043a1-afe1-4a05-8a11-e50f973c037f"
		)
		chosen := []struct{ kind, id, label string }{
			{"workspace", omitWS, "Obsidian Quasar Station"},
			{"agent", omitA, "Argent Cassowary Writer"},
			{"skill", omitS, omitS},
			{"skill", omitS2, omitS2},
			{"knowledge", keepWS + "/" + omitKB, omitKB},
			{"agent_memory", "agent:mia", "Memory of Mia"},
		}
		const refusedName = "Cinnabar Meridian Writer"
		const refusedRef = "agent:" + refusedA
		builtInNote := exportMemoryFact{"iridium-mistral-note-43", "An unusual iridium note body Q821.\n"}
		s.seedAgent(t, specSourceID, keepName, "")
		seedMemoryBackupWorkspace(t, s, keepWS, "Retained Celadon Workspace")
		seedMemoryBackupWorkspace(t, s, omitWS, chosen[0].label)
		s.seedAgent(t, omitA, chosen[1].label, "")
		refusedHome := s.seedAgent(t, refusedA, refusedName, "")
		reviewWriteFile(t, filepath.Join(refusedHome, "SOUL.md"), " \n")
		builtInSeedAgent(t, s, builtInMiaID, builtInNote)
		for _, slug := range []string{omitS, omitS2} {
			reviewWriteFile(t, filepath.Join(s.api.homePath, "skills", slug, "SKILL.md"),
				"---\nname: "+slug+"\ndescription: Check the notes.\n---\nCheck the notes.\n")
		}
		work := workspace.WorkDir(s.api.homePath, keepWS)
		// A marked base with no Work files isolates the base identity. Other Work files still travel.
		require.NoError(t, os.MkdirAll(filepath.Join(work, omitKB, knowledge.MarkerDirName), 0o700))
		const retainedWork = "Retained separate work-file payload Q839.\n"
		reviewWriteFile(t, filepath.Join(work, "retained.txt"), retainedWork)

		catalog, _ := s.catalog(t)
		automatic := exportMemoryUnavailable(catalog, "agent")
		require.NotNil(t, automatic, "the catalog must flag the automatically refused agent")
		require.Equal(t, []gen.PackageElementRef{{Type: "agent", Id: refusedA}}, *automatic)
		selectAll := exportMemoryEverything()
		selectAll.Exclude = automatic
		control, included := builtInInspectDownload(t, s.download(t, s.review(t, selectAll)))
		require.Contains(t, included, exportMemoryArchiveNote("agent", "mia", builtInNote), "fixture memory travels before being unticked")
		controlRefs := make([]string, 0, len(control.Elements))
		for _, item := range control.Elements {
			controlRefs = append(controlRefs, item.Ref)
		}

		excludes := make([]gen.PackageElementRef, 0, len(chosen)+len(*automatic))
		for _, item := range chosen {
			require.Contains(t, controlRefs, item.kind+":"+item.id, "the item would otherwise travel")
			excludes = append(excludes, exportMemoryRoot(t, catalog, item.kind, item.id))
		}
		excludes = append(excludes, *automatic...)
		selectAll.Exclude = &excludes
		held := memoryBackupHeldReview(t, s, s.review(t, selectAll))
		for _, item := range chosen {
			requireMemoryBackupOmission(t, held, item.kind+":"+item.id, item.label, true)
		}
		var refusals int
		var refusedReason string
		for _, row := range held.LeftOut {
			if row.Ref != nil && *row.Ref == refusedRef {
				refusals++
				assert.Contains(t, exportMemoryLeftOutText(row.Message, row.Items), refusedName)
				assert.NotEqual(t, "excluded_by_user", row.Reason)
				assert.Regexp(t, `(?i)\bprompt\b`, row.Message)
				refusedReason = row.Reason
			}
		}
		require.Equal(t, 1, refusals, "Download names the automatic refusal and its reason once")

		archive := s.download(t, held)
		plainTar := strings.ToLower(string(decompressZstd(t, archive)))
		require.Contains(t, plainTar, strings.ToLower(keepName), "the scan sees the retained agent's actual record")
		require.Contains(t, plainTar, strings.ToLower(retainedWork), "the scan sees retained Work file bytes as well as records")
		tokens := make([]string, 0, 7+3*len(chosen))
		tokens = append(tokens, "Mia", builtInNote.id, strings.TrimSpace(builtInNote.body), omitKB, refusedName, refusedA, refusedRef)
		for _, item := range chosen {
			tokens = append(tokens, item.label, item.id, item.kind+":"+item.id)
		}
		for _, token := range tokens {
			assert.False(t, strings.Contains(plainTar, strings.ToLower(token)), "omitted identity %q leaked into a tar header or entry", token)
		}
		rawManifest, _ := decodePackageBytes(t, archive)
		requireBackupReviewOmissionSummary(t, rawManifest, refusedReason)

		dest, ws := emptyExportMemoryDestination(t, s)
		upload := builtInUpload(t, dest, archive)
		p := builtInReplan(t, dest, upload.StagingId, "new")
		assert.Regexp(t, `(?i)\b(left out|omitted|not (?:carried|included|in (?:this|the) (?:file|bundle)))\b`,
			strings.Join(builtInPreviewLines(p), "\n"), "the actual import plan acknowledges omissions")
		previewText := strings.ToLower(string(b8JSON(t, p)))
		for _, token := range tokens {
			assert.False(t, strings.Contains(previewText, strings.ToLower(token)), "the plan must not identify an omitted item: %q", token)
		}
		assert.Equal(t, "add", string(b8Row(t, p.Items, "agent:"+specSourceID).Action))
		result := builtInApply(t, dest, p, "new", &ws)
		var added bool
		for _, row := range result.Created {
			if row.Type == "agent" && row.SourceId == specSourceID && row.Name == keepName {
				added = true
			}
		}
		require.True(t, added, "the kept agent actually imports")
	})

	t.Run("legacy_named_omission_still_imports", func(t *testing.T) {
		const label = "Legacy Imported Control"
		item := builtInOwnAgentElement(t, specSourceID, label)
		manifest, _ := decodePackageBytes(t, builtInBundle(t, 3, item))
		manifest["left_out"] = []omnpkg.LeftOutItem{{
			Type: "agent", Reason: "excluded_by_user", SourceID: "abf8d5fa-69b2-45f1-b231-ac464832a766",
			Ref: "agent:abf8d5fa-69b2-45f1-b231-ac464832a766", Items: []string{"Legacy Named Omission"},
			Message: "You chose not to include this item.",
		}}
		archive := zstdTar(t, []tarPart{
			{name: omnpkg.ManifestEntry, body: b8JSON(t, manifest)},
			{name: agentRecordPath(specSourceID), body: item.Files[agentRecordPath(specSourceID)]},
			{name: agentSoulPath(specSourceID), body: item.Files[agentSoulPath(specSourceID)]},
		})
		dest, ws := emptyExportMemoryDestination(t, exportMemoryServer{})
		upload := builtInUpload(t, dest, archive)
		p := builtInReplan(t, dest, upload.StagingId, "new")
		require.Equal(t, "add", string(b8Row(t, p.Items, "agent:"+specSourceID).Action))
		importedExportMemoryAgent(t, builtInApply(t, dest, p, "new", &ws), label)
	})
}

func requireBackupReviewOmissionSummary(t *testing.T, manifest map[string]any, refusedReason string) {
	t.Helper()
	rows, ok := manifest["left_out"].([]any)
	require.True(t, ok, "the file must retain an omission summary")
	require.NotEmpty(t, refusedReason)
	const one = "1 item is not in this file."
	want := map[[2]string]string{
		{"workspace", "excluded_by_user"}:    one,
		{"agent", "excluded_by_user"}:        one,
		{"skill", "excluded_by_user"}:        "2 items are not in this file.",
		{"knowledge", "excluded_by_user"}:    one,
		{"agent_memory", "excluded_by_user"}: "Some memory is not in this file.",
		{"agent", refusedReason}:             one,
	}
	got := make(map[[2]string]string, len(want))
	for _, raw := range rows {
		row, isObject := raw.(map[string]any)
		require.True(t, isObject)
		kind, _ := row["type"].(string)
		reason, _ := row["reason"].(string)
		key := [2]string{kind, reason}
		if _, excluded := want[key]; !excluded {
			continue // Parts left out for other reasons retain their landed representation.
		}
		require.Len(t, row, 3, "a request exclusion contains only kind, reason and a neutral sentence: %v", key)
		message, isText := row["message"].(string)
		require.True(t, isText, "the count is in the sentence, not in a separate field: %v", key)
		require.NotContains(t, got, key, "one aggregate row per kind and reason")
		got[key] = message
	}
	require.Equal(t, want, got, "the file describes the request exclusions by kind and reason without names")
}

// FR-5: excluding a dependency still wins if the person also chose it on its own.
func TestBackupDoesNotNameADirectlyChosenSkillIfItIsExcluded(t *testing.T) {
	s := newExportMemoryServer(t)
	const (
		slug        = "quartz-overlap-study"
		ref         = "skill:" + slug
		description = "Check the notes."
		body        = "Keep this independent fixture."
	)
	seedListedAgent(t, s.api, config.AgentConfig{
		ID: specSourceID, Name: "Observatory Writer", Type: config.AgentTypeCustom, Skills: []string{slug},
	})
	reviewWriteFile(t, filepath.Join(s.api.homePath, "skills", slug, "SKILL.md"),
		"---\nname: "+slug+"\ndescription: "+description+"\n---\n"+body+"\n")
	pick := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{specSourceID}}
	dependency := s.review(t, pick)
	require.Contains(t, reviewRefs(dependency), ref, "the agent pulls in the skill even without a direct selection")
	pick.Roots = &[]gen.PackageElementRef{{Type: "skill", Id: slug}}
	included := s.download(t, s.review(t, pick))
	manifest, _ := builtInInspectDownload(t, included)
	require.NotNil(t, manifest.Selection)
	require.Equal(t, []string{ref}, manifest.Selection.Roots, "a skill that travels is named as a direct selection")
	includedTar := string(decompressZstd(t, included))
	require.Contains(t, includedTar, body, "the included control carries the skill body")
	require.Contains(t, includedTar, description, "the included control carries the skill description")

	pick.Exclude = pick.Roots
	held := memoryBackupHeldReview(t, s, s.review(t, pick))
	requireMemoryBackupOmission(t, held, ref, slug, true)
	archive := s.download(t, held)
	manifest, files := builtInInspectDownload(t, archive)
	require.Contains(t, files, agentRecordPath(specSourceID), "the agent still travels")
	require.NotNil(t, manifest.Selection)
	require.Empty(t, manifest.Selection.Roots, "an excluded root is not recorded as present")

	rawAgent := files[agentRecordPath(specSourceID)]
	var record map[string]any
	require.NoError(t, json.Unmarshal(rawAgent, &record))
	require.Equal(t, []any{slug}, record["skills"], "the agent's own skill list keeps the name for restore")
	require.Equal(t, 1, strings.Count(strings.ToLower(string(rawAgent)), slug), "no other field of the agent record names the skill")
	plainTar := strings.ToLower(string(decompressZstd(t, archive)))
	assert.Equal(t, 1, strings.Count(plainTar, slug), "the one name in the agent record is the only occurrence in all tar headers and entries")
	assert.NotContains(t, plainTar, strings.ToLower(description), "the excluded skill's description does not travel")
	assert.NotContains(t, plainTar, strings.ToLower(body), "the excluded skill's body does not travel")

	requireBackupSkillOmissionNotes(t, archive)
}

// FR-19/21: imported notes do not displace any of the agent's existing notes.
func TestMemoryRestoreKeepsFifteenOwnNotesInTwentyNotePrompt(t *testing.T) {
	const ownCount, incomingCount, promptLimit = 15, 40, 20
	source := newExportMemoryServer(t)
	t.Setenv("OMNIPUS_HOME", t.TempDir()) // isolate the target's bootstrap from the source
	dest := newExportMemoryServer(t)
	for _, s := range []exportMemoryServer{source, dest} {
		builtInSeedAgent(t, s, builtInMiaID)
	}
	older := seedBackupReviewPromptNotes(t, source, "incoming", incomingCount, time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC))
	// Default agent homes resolve through the process environment. Each
	// installation must use its own home at the HTTP boundary (FR-2/19).
	t.Setenv("OMNIPUS_HOME", source.api.homePath)
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	_, files := builtInInspectDownload(t, archive)
	wantMemory := make(map[string][]byte, len(older))
	for _, fact := range older {
		wantMemory[exportMemoryArchiveNote("agent", builtInMiaID, fact)] =
			fileBytes(t, filepath.Join(builtInRoom(source, builtInMiaID).MemoriesDir, fact.id+".md"))
	}
	require.Equal(t, wantMemory, exportMemoryArchiveFiles(files), "the backup carries all source notes before testing the restore")

	t.Setenv("OMNIPUS_HOME", dest.api.homePath)
	own := seedBackupReviewPromptNotes(t, dest, "local", ownCount, time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC))
	assertBackupReviewOwnPromptNotes(t, memoryRestorePrompt(t, dest, builtInMiaID, "Mia"), own)

	p := builtInUpload(t, dest, archive)
	builtInApply(t, dest, builtInReplan(t, dest, p.StagingId, "merge"), "merge", nil)
	builtInRequireNotes(t, builtInRoom(dest, builtInMiaID), append(own, older...)...)
	prompt := memoryRestorePrompt(t, dest, builtInMiaID, "Mia")
	assertBackupReviewOwnPromptNotes(t, prompt, own)
	var shownIncoming int
	for _, fact := range older {
		occurrences := strings.Count(prompt, strings.TrimSpace(fact.body))
		assert.LessOrEqual(t, occurrences, 1, "%s appears at most once", fact.id)
		shownIncoming += occurrences
	}
	assert.Equal(t, promptLimit-ownCount, shownIncoming, "imported notes fill only the five remaining prompt slots")
}

func seedBackupReviewPromptNotes(t *testing.T, s exportMemoryServer, group string, count int, start time.Time) []exportMemoryFact {
	t.Helper()
	room := builtInRoom(s, builtInMiaID)
	facts := make([]exportMemoryFact, 0, count)
	for i := 1; i <= count; i++ {
		f := exportMemoryFact{fmt.Sprintf("%s-log-%02d", group, i), fmt.Sprintf("Station log: %s observation %02d.\n", group, i)}
		seedExportMemoryNote(t, room, builtInMiaID, f)
		stamp := start.Add(time.Duration(i) * time.Second)
		require.NoError(t, os.Chtimes(filepath.Join(room.MemoriesDir, f.id+".md"), stamp, stamp))
		facts = append(facts, f)
	}
	return facts
}

func assertBackupReviewOwnPromptNotes(t *testing.T, prompt string, own []exportMemoryFact) {
	t.Helper()
	for _, fact := range own {
		assert.Equal(t, 1, strings.Count(prompt, strings.TrimSpace(fact.body)), "own note %s remains in the actual prompt", fact.id)
	}
}

func TestExportSizeRefusalNamesSelectionOrBundleLimit(t *testing.T) {
	t.Run("selection_limit", func(t *testing.T) {
		// B2A-07: the one-step route has its own 64 MiB cap. Distinct,
		// incompressible prompts and instructions cross it without crossing
		// the per-file cap or the app's bundle cap.
		api := packageAPI(t)
		const agents = 50
		ids := make([]string, 0, agents)
		for i := range agents {
			id := fmtB2AgentID(i)
			seedListedAgent(t, api, config.AgentConfig{ID: id, Name: fmt.Sprintf("Bulk Writer %02d", i), Type: config.AgentTypeCustom})
			home := filepath.Join(api.homePath, "agents", id)
			require.NoError(t, os.WriteFile(filepath.Join(home, "SOUL.md"), b2IncompressibleSeeded(700<<10, uint64(i)*2+1), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(home, "AGENT.md"), b2IncompressibleSeeded(700<<10, uint64(i)*2+2), 0o600))
			ids = append(ids, id)
		}
		er := requirePackageStatus(t, callPackageExport(t, api, b2PlanBody(ids...)),
			http.StatusUnprocessableEntity, "export_too_large")
		limit, advice, found := strings.Cut(er.Error, "; ")
		require.True(t, found, "the refusal identifies the limit separately from the workaround")
		assert.Equal(t, "the bundle would be larger than 64 MB, the most this export sends in one step", limit)
		assert.NotContains(t, limit, "8 GB")
		assert.Contains(t, advice, "Export & Import page")
		assert.Contains(t, advice, "up to 8 GB")
	})
	t.Run("bundle_limit", func(t *testing.T) {
		// DLJ-8: exercise the aggregate error writer without an 8 GiB archive.
		w := httptest.NewRecorder()
		writePackageError(w, packageErr(omnpkg.CodeExportTooLarge,
			"limit", "size", "limit_bytes", "8589934592", "count", "8589934593"), nil)
		er := requirePackageStatus(t, packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()},
			http.StatusUnprocessableEntity, "export_too_large")
		assert.Contains(t, er.Error, "8 GB")
		assert.NotContains(t, er.Error, "64 MB")
	})
}
