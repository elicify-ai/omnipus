package gateway

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func memoryRestoreSummaryElement(ws, name string, owners ...string) b8BundleElement {
	owner := "workspace:" + ws
	out := b8BundleElement{Element: omnpkg.ManifestElement{
		Type: "agent_memory", Schema: 1, Ref: "agent_memory:" + owner,
		SourceID: owner, Owner: owner, Name: name,
	}, Files: make(map[string][]byte, len(owners))}
	for _, id := range owners {
		out.Files[memoryBackupSummaryPath(ws, id)] = []byte("Observatory summary from " + id + ".\n")
	}
	return out
}

// FR-16/21: a summary-only package still lets the person review each built-in's contribution.
func TestMemoryRestoreNamesWorkspaceSummaryTrustBeforeReplaceAndMerge(t *testing.T) {
	const ws, short = "restored-observatory", "Observatory Atlas"
	// B6W-08 permits at most 200 bytes. Use that boundary and keep a
	// distinctive tail so the test still detects a missing display trim.
	const maxWorkspaceNameBytes = 200
	const tail = "far-end-marker"
	long := short + " " + strings.Repeat("x", maxWorkspaceNameBytes-len(short)-1-len(tail)) + tail
	require.Len(t, long, maxWorkspaceNameBytes)
	for _, tc := range []struct {
		name, label       string
		ids, builtInNames []string
	}{
		{"mia_and_ordinary_control", short, []string{"mia", specSourceID}, []string{"Mia"}},
		{"mia_and_jim", short, []string{"mia", "jim", specSourceID}, []string{"Mia", "Jim"}},
		{"long_workspace_name", long, []string{"mia"}, []string{"Mia"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			builtInSeedAgent(t, s, builtInJimID)
			inputs := []b8BundleElement{b8WorkspaceElement(t, ws, tc.label, []string{specSourceID}),
				builtInOwnAgentElement(t, specSourceID, "Ordinary Summary Writer"),
				memoryRestoreSummaryElement(ws, tc.label, tc.ids...)}
			upload := builtInUpload(t, s, builtInBundle(t, 4, inputs...))
			t.Run("upload_preview", func(t *testing.T) {
				for _, name := range tc.builtInNames {
					builtInRequireLine(t, builtInPreviewLines(upload), "Add as new leaves out the named built-in summary",
						regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`), regexp.MustCompile(`(?i)\bsummar(?:y|ies)\b`),
						regexp.MustCompile(`(?i)\bAdd as new\b`), regexp.MustCompile(`(?i)\b(left out|leaves? out|not imported|does not import|won.t import|not added)\b`))
				}
			})
			for _, mode := range []string{"replace", "merge"} {
				t.Run(mode, func(t *testing.T) {
					p := builtInReplan(t, s, upload.StagingId, mode)
					requireMemoryRestoreSummaryTrust(t, p, short, tc.label, tc.builtInNames)
				})
			}
		})
	}
}

func requireMemoryRestoreSummaryTrust(t *testing.T, p gen.PackageImportPreview, prefix, full string, agents []string) {
	t.Helper()
	var trust []string
	for _, w := range p.Warnings {
		if w.Code == "builtin_memory_added" {
			trust = append(trust, exportMemoryLeftOutText(w.Message, w.Items))
		}
	}
	if p.Disclosures != nil {
		for _, d := range *p.Disclosures {
			if d.Code == "builtin_memory_added" {
				trust = append(trust, exportMemoryLeftOutText(d.Message, d.Items))
			}
		}
	}
	for _, line := range trust {
		require.Contains(t, line, "Import only files you trust.")
		require.NotContains(t, line, "Ordinary Summary Writer")
	}
	require.Len(t, trust, len(agents), "one trust line per built-in and none for the ordinary agent: %q", trust)
	for _, name := range agents {
		matches := 0
		for _, line := range trust {
			if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(line) {
				continue
			}
			matches++
			require.Contains(t, line, prefix, "name the workspace on the same line")
			if full != prefix {
				require.NotContains(t, line, full)
				require.NotContains(t, line, "far-end-marker", "the original long label is shortened")
			}
		}
		require.Equal(t, 1, matches, "exactly one summary trust line for %s", name)
	}
}

// FR-16/17: workspace summaries cannot borrow the format-4 exception from an arbitrary agent ID.
func TestMemoryRestoreSummaryOwnerAndVersionAreChecked(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	const ws = "independent-summary-fixture"
	workspace := b8WorkspaceElement(t, ws, "Independent summary fixture", nil)
	for _, tc := range []struct {
		name, id string
		version  int
	}{
		{"format_4_mia", "mia", 4},
		{"format_4_judge", "judge", 4},
		{"format_4_unknown", "unknown-summary-agent", 4},
		{"format_3_mia", "mia", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := builtInBundle(t, tc.version, workspace, memoryRestoreSummaryElement(ws, "Shared memory", tc.id))
			if tc.name == "format_4_mia" {
				p := builtInUpload(t, s, archive)
				require.Equal(t, 4, p.Manifest.FormatVersion)
				return
			}
			before, _ := s.catalog(t)
			room := builtInRoom(s, builtInMiaID)
			beforeNotes := builtInRoomBytes(t, room)
			er := requirePackageStatus(t, builtInPostUpload(t, s, archive), http.StatusUnprocessableEntity, "invalid_element")
			require.NotNil(t, er.Details)
			require.Equal(t, "agent_not_in_bundle", (*er.Details)["reason"])
			after, _ := s.catalog(t)
			require.ElementsMatch(t, before.Items, after.Items, "a refused summary does not import the workspace or any other item")
			require.Equal(t, beforeNotes, builtInRoomBytes(t, room), "a refused summary does not change Mia's notes")
		})
	}
}

// FR-21: the live memory reader sees canonical provenance; narrative text is unchanged.
func TestMemoryRestoreNormalizesOriginWithoutTouchingTheBody(t *testing.T) {
	for _, tc := range []struct{ name, newline, author, body, wantAuthor string }{
		{"leading_space", "\n", " author: source-name\n", "Observatory alpha.\n", "imported"},
		{"space_before_colon", "\n", "author : source-name\n", "Observatory beta.\n", "imported"},
		{"crlf_with_body_author", "\r\n", "author: source-name\n", "Observatory gamma.\r\nauthor: quoted in this note\r\n", "imported"},
		{"author_missing", "\n", "", "Observatory delta.\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			fact := exportMemoryFact{"origin-fixture", tc.body}
			element := builtInMemoryElement(builtInMiaID, "Memory of Mia", fact)
			header := "---\nid: origin-fixture\ntitle: Observatory\ntype: fact\ntags: []\nconfidence: 0\nstatus: active\nsupersedes: \"\"\n" + tc.author + "born_in: source-session\n---\n\n"
			raw := strings.ReplaceAll(header, "\n", tc.newline) + tc.body
			element.Files[exportMemoryArchiveNote("agent", builtInMiaID, fact)] = []byte(raw)
			wantBody := tc.body
			if tc.newline == "\r\n" {
				sourceDir := t.TempDir()
				reviewWriteFile(t, filepath.Join(sourceDir, fact.id+".md"), raw)
				source, err := memrooms.ReadMemoryFile(sourceDir, fact.id)
				require.NoError(t, err)
				require.Equal(t, "source-name", source.Frontmatter.Author)
				wantBody = source.Body
			}
			p := builtInUpload(t, s, builtInBundle(t, 4, element))
			builtInApply(t, s, builtInReplan(t, s, p.StagingId, "merge"), "merge", nil)
			room := builtInRoom(s, builtInMiaID)
			note, err := memrooms.ReadMemoryFile(room.MemoriesDir, fact.id)
			require.NoError(t, err)
			require.Equal(t, tc.wantAuthor, note.Frontmatter.Author)
			require.Empty(t, note.Frontmatter.BornIn)
			require.Equal(t, wantBody, note.Body, "the app reads the same narrative after import")
			if tc.newline == "\r\n" {
				stored := fileBytes(t, filepath.Join(room.MemoriesDir, fact.id+".md"))
				_, body, ok := bytes.Cut(stored, []byte("\r\n---\r\n\r\n"))
				require.True(t, ok, "the stored note keeps the CRLF closing fence and blank separator")
				require.Equal(t, []byte(tc.body), body, "the bytes after the closing fence and separator are unchanged")
			}
		})
	}
}

func TestMemoryRestoreDuplicateOriginCannotSurviveTheLiveReader(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	fact := exportMemoryFact{"duplicate-origin", "A preserved observatory note.\n"}
	el := builtInMemoryElement("mia", "Memory of Mia", fact)
	path := exportMemoryArchiveNote("agent", "mia", fact)
	el.Files[path] = bytes.Replace(el.Files[path], []byte("born_in: \"\"\n"),
		[]byte("born_in: first-session\nauthor: second-author\nborn_in: second-session\n"), 1)
	require.Equal(t, 2, bytes.Count(el.Files[path], []byte("\nauthor:")))
	require.Equal(t, 2, bytes.Count(el.Files[path], []byte("\nborn_in:")))
	post := builtInPostUpload(t, s, builtInBundle(t, 4, el))
	if post.Code == http.StatusUnprocessableEntity {
		require.Contains(t, decodePackageErr(t, post.Body).Error, fact.id, "a refusal names the note")
		return
	}
	require.Equal(t, http.StatusCreated, post.Code, "stage the note or refuse it by name: %s", post.Body)
	var p gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(post.Body, &p))
	require.NotEmpty(t, p.StagingId)
	p = builtInReplan(t, s, p.StagingId, "merge")
	applied := builtInPostApply(t, s, p, "merge", nil)
	if applied.Code == http.StatusUnprocessableEntity {
		require.Contains(t, decodePackageErr(t, applied.Body).Error, fact.id, "a refusal names the note")
		return
	}
	require.Equal(t, http.StatusOK, applied.Code, "restore the note or refuse it by name: %s", applied.Body)
	stored, err := memrooms.ReadMemoryFile(builtInRoom(s, builtInMiaID).MemoriesDir, fact.id)
	require.NoError(t, err)
	require.Equal(t, "imported", stored.Frontmatter.Author)
	require.Empty(t, stored.Frontmatter.BornIn)
	require.Equal(t, fact.body, stored.Body)
}

func TestMemoryRestoreOrdinarySourceAuthorDoesNotSurviveUnmapped(t *testing.T) {
	s := newExportMemoryServer(t)
	ws := createWorkspaceViaAPI(t, s.api, "Origin destination", "")
	const name = "Origin fixture writer"
	fact := exportMemoryFact{"ordinary-origin", "An ordinary writer recorded the route.\n"}
	el := builtInMemoryElement(specSourceID, "Agent memory", fact)
	path := exportMemoryArchiveNote("agent", specSourceID, fact)
	el.Files[path] = bytes.Replace(el.Files[path], []byte("author: original-author\n"), []byte("author: "+specSourceID+"\n"), 1)
	require.Contains(t, string(el.Files[path]), "author: "+specSourceID+"\n")
	result := s.restore(t, ws, builtInBundle(t, 3, builtInOwnAgentElement(t, specSourceID, name), el))
	id := importedExportMemoryAgent(t, result, name)
	note, err := memrooms.ReadMemoryFile(builtInRoom(s, id).MemoriesDir, fact.id)
	require.NoError(t, err)
	require.Contains(t, []string{"imported", id}, note.Frontmatter.Author, "only the import marker or the mapped destination ID is valid")
	require.Equal(t, fact.body, note.Body)
}

func memoryRestorePrompt(t *testing.T, s exportMemoryServer, id, name string) string {
	t.Helper()
	t.Setenv(config.EnvHome, s.api.homePath)
	builder := agent.NewContextBuilder(filepath.Join(s.api.homePath, "agents", id)).WithAgentInfo(id, name)
	defer builder.Memory().Close()
	return builder.BuildSystemPrompt()
}

func requireMemoryRestorePromptOrder(t *testing.T, prompt string, newestFirst ...exportMemoryFact) {
	t.Helper()
	last := -1
	for _, f := range newestFirst {
		marker := strings.TrimSpace(f.body)
		require.Equal(t, 1, strings.Count(prompt, marker), "the actual prompt contains %s once", f.id)
		i := strings.Index(prompt, marker)
		require.Greater(t, i, last, "%s appears in prompt order", f.id)
		last = i
	}
}

func seedMemoryRestoreOrderedNotes(t *testing.T, s exportMemoryServer, id string) []exportMemoryFact {
	t.Helper()
	notes := []exportMemoryFact{{"local-zulu", "Local log: amber gate at dawn.\n"},
		{"local-alpha", "Local log: beryl bell at noon.\n"}, {"local-mike", "Local log: cobalt lamp at dusk.\n"}}
	room := builtInRoom(s, id)
	for i, f := range notes {
		seedExportMemoryNote(t, room, id, f)
		stamp := time.Date(2026, 12, 20, i, 0, 0, 0, time.UTC)
		require.NoError(t, os.Chtimes(filepath.Join(room.MemoriesDir, f.id+".md"), stamp, stamp))
	}
	return notes
}

func TestMemoryRestoreKeepsMiasOwnNotesInHerActualPrompt(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	own := seedMemoryRestoreOrderedNotes(t, s, builtInMiaID)
	requireMemoryRestorePromptOrder(t, memoryRestorePrompt(t, s, builtInMiaID, "Mia"), own[2], own[1], own[0])
	const importedCount = 25
	incoming := make([]exportMemoryFact, 0, importedCount)
	for i := 1; i <= importedCount; i++ {
		incoming = append(incoming, exportMemoryFact{fmt.Sprintf("restored-%02d", i), fmt.Sprintf("Source observation number %02d.\n", i)})
	}
	p := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement(builtInMiaID, "Memory of Mia", incoming...)))
	builtInApply(t, s, builtInReplan(t, s, p.StagingId, "merge"), "merge", nil)
	room := builtInRoom(s, builtInMiaID)
	builtInRequireNotes(t, room, append(own, incoming...)...)
	oldest, err := os.Stat(filepath.Join(room.MemoriesDir, own[0].id+".md"))
	require.NoError(t, err)
	for _, note := range incoming {
		file, err := os.Stat(filepath.Join(room.MemoriesDir, note.id+".md"))
		require.NoError(t, err)
		require.True(t, file.ModTime().Before(oldest.ModTime()), "imported note %s is older than Mia's own notes", note.id)
	}
	prompt := memoryRestorePrompt(t, s, builtInMiaID, "Mia")
	requireMemoryRestorePromptOrder(t, prompt, own[2], own[1], own[0])
	require.Contains(t, prompt, "Source observation number ", "the prompt does not suppress all imported notes")
}

func TestMemoryRestoreFutureSourceTimestampCannotOutrankMiasNotes(t *testing.T) {
	source := newExportMemoryServer(t)
	builtInSeedAgent(t, source, builtInMiaID, builtInFirst)
	future := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(builtInRoom(source, builtInMiaID).MemoriesDir, builtInFirst.id+".md")
	require.NoError(t, os.Chtimes(path, future, future))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, future, info.ModTime().UTC(), "fixture uses an actual future timestamp")
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	archive = memoryRestoreArchiveWithNoteTimestamp(t, archive, exportMemoryArchiveNote("agent", "mia", builtInFirst), future)
	dest := newExportMemoryServer(t)
	builtInSeedAgent(t, dest, builtInMiaID)
	own := seedMemoryRestoreOrderedNotes(t, dest, builtInMiaID)
	p := builtInUpload(t, dest, archive)
	builtInApply(t, dest, builtInReplan(t, dest, p.StagingId, "merge"), "merge", nil)
	requireMemoryRestorePromptOrder(t, memoryRestorePrompt(t, dest, builtInMiaID, "Mia"), own[2], own[1], own[0], builtInFirst)
}

func memoryRestoreArchiveWithNoteTimestamp(t *testing.T, archive []byte, notePath string, stamp time.Time) []byte {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(decompressZstd(t, archive)))
	var out bytes.Buffer
	compressor, err := zstd.NewWriter(&out, zstd.WithWindowSize(1<<20))
	require.NoError(t, err)
	writer := tar.NewWriter(compressor)
	changed := 0
	for {
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if h.Name == notePath {
			h.ModTime = stamp
			changed++
		}
		require.NoError(t, writer.WriteHeader(h))
		_, err = io.Copy(writer, reader)
		require.NoError(t, err)
	}
	require.Equal(t, 1, changed, "one real tar entry carries the future timestamp without changing note bytes")
	require.NoError(t, writer.Close())
	require.NoError(t, compressor.Close())
	return out.Bytes()
}

func TestMemoryRestoreOrdinaryBackupPreservesPromptNoteOrder(t *testing.T) {
	source := newExportMemoryServer(t)
	const name = "Ordinary timeline writer"
	source.seedAgent(t, specSourceID, name, "")
	notes := seedMemoryRestoreOrderedNotes(t, source, specSourceID)
	requireMemoryRestorePromptOrder(t, memoryRestorePrompt(t, source, specSourceID, name), notes[2], notes[1], notes[0])
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	dest, ws := emptyExportMemoryDestination(t, source)
	result := dest.restore(t, ws, archive)
	id := importedExportMemoryAgent(t, result, name)
	builtInRequireNotes(t, builtInRoom(dest, id), notes...)
	requireMemoryRestorePromptOrder(t, memoryRestorePrompt(t, dest, id, name), notes[2], notes[1], notes[0])
}

// FR-21: the digest covers the notes that Merge says it will add.
func TestMemoryRestoreMergeRequiresNewConsentWhenCollisionDisappears(t *testing.T) {
	s := newExportMemoryServer(t)
	local := exportMemoryFact{builtInFirst.id, "A different locally written note.\n"}
	builtInSeedAgent(t, s, builtInMiaID, local)
	room := builtInRoom(s, builtInMiaID)
	p := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement("mia", "Memory of Mia", builtInFirst)))
	old := builtInReplan(t, s, p.StagingId, "merge")
	builtInRequireLine(t, builtInPreviewLines(old), "Merge identifies the note already present, or explicitly says there is nothing to add", builtInNoChanges)
	path := filepath.Join(room.MemoriesDir, local.id+".md")
	require.NoError(t, os.Rename(path, path+".held"))
	got := builtInPostApply(t, s, old, "merge", nil)
	er := requirePackageStatus(t, got, http.StatusConflict, "plan_digest_mismatch")
	require.Regexp(t, `(?i)\bchanged\b`, er.Error, "explain why the old confirmation no longer applies")
	require.Regexp(t, `(?i)\b(review the new plan|review (the plan )?again|a new review is (needed|required))\b`, er.Error, "ask the person to review a fresh plan, not just report a change")
	require.NotContains(t, er.Error, "plan_digest_mismatch")
	builtInRequireNotes(t, room)
	fresh := builtInReplan(t, s, p.StagingId, "merge")
	require.NotEqual(t, *old.PlanDigest, *fresh.PlanDigest)
	builtInRequireLine(t, builtInPreviewLines(fresh), "the fresh confirmation names exactly one note to be added",
		regexp.MustCompile(`\bMia\b`), regexp.MustCompile(`\b1 note\b`), regexp.MustCompile(`(?i)\b(add\w*|import\w*)\b`))
	builtInApply(t, s, fresh, "merge", nil)
	builtInRequireNotes(t, room, builtInFirst)
}

func TestMemoryRestoreMergeConsentChangesOnlyForThePlannedFilenames(t *testing.T) {
	for _, sameName := range []bool{false, true} {
		name := "unrelated_filename_does_not_invalidate"
		if sameName {
			name = "planned_filename_appears_and_invalidates"
		}
		t.Run(name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			room := builtInRoom(s, builtInMiaID)
			upload := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement("mia", "Memory of Mia", builtInFirst)))
			p := builtInReplan(t, s, upload.StagingId, "merge")
			local := builtInExisting
			if sameName {
				local = exportMemoryFact{builtInFirst.id, "A note written locally after the first confirmation.\n"}
			}
			seedExportMemoryNote(t, room, builtInMiaID, local)
			if sameName {
				requirePackageStatus(t, builtInPostApply(t, s, p, "merge", nil), http.StatusConflict, "plan_digest_mismatch")
				builtInRequireNotes(t, room, local)
			} else {
				builtInApply(t, s, p, "merge", nil)
				builtInRequireNotes(t, room, local, builtInFirst)
			}
		})
	}
}

// FR-16/17: local memory settings and target presence do not change whether a shipped owner's archive can be read.
func TestMemoryRestoreFormat4ReadsMiaWithLocalMemoryOffOrTargetAbsent(t *testing.T) {
	mia := builtInMemoryElement("mia", "Memory of Mia", builtInFirst)
	for _, hasMia := range []bool{false, true} {
		name := "target_absent"
		if hasMia {
			name = "local_memory_off"
		}
		t.Run(name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			if hasMia {
				seeded := false
				for _, a := range builtInSeededRoster(t) {
					if a.ID == "mia" {
						off := false
						a.MemoryEnabled = &off
						require.False(t, a.MemoryEnabledEffective())
						seedListedAgent(t, s.api, a)
						seeded = true
					}
				}
				require.True(t, seeded, "the destination has Mia with memory switched off")
			}
			p := builtInUpload(t, s, builtInBundle(t, 4, mia))
			require.Equal(t, 4, p.Manifest.FormatVersion)
		})
	}
	t.Run("unknown_missing_owner", func(t *testing.T) {
		s := newExportMemoryServer(t)
		unknown := builtInMemoryElement("made-up", "Unknown", builtInSecond)
		er := requirePackageStatus(t, builtInPostUpload(t, s, builtInBundle(t, 4, unknown)), http.StatusUnprocessableEntity, "manifest_mismatch")
		require.NotNil(t, er.Details)
		require.Equal(t, "dangling_owner", (*er.Details)["reason"])
		require.Equal(t, "agent:made-up", (*er.Details)["ref"])
	})
}

// FR-19/22: editing the last note keeps the whole owner group; Undo still names the other owner it changed.
func TestMemoryRestoreUndoLastNoteEditKeepsMiaAndNamesRemovedJim(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID)
	last := exportMemoryFact{"z-last-log", "Last observation before edit.\n"}
	var notes []exportMemoryFact
	for i := 1; i <= 20; i++ {
		notes = append(notes, exportMemoryFact{fmt.Sprintf("observation-%02d", i), fmt.Sprintf("Unedited observation %02d.\n", i)})
	}
	notes = append(notes, last)
	p := builtInUpload(t, s, builtInBundle(t, 4,
		builtInMemoryElement("mia", "Memory of Mia", notes...),
		builtInMemoryElement("jim", "Memory of Jim", builtInFirst)))
	builtInApply(t, s, builtInReplan(t, s, p.StagingId, "merge"), "merge", nil)
	m, j := builtInRoom(s, builtInMiaID), builtInRoom(s, builtInJimID)
	builtInRequireNotes(t, m, notes...)
	builtInRequireNotes(t, j, builtInFirst)
	file, err := memrooms.ReadMemoryFile(m.MemoriesDir, last.id)
	require.NoError(t, err)
	file.Body = "The last observation was corrected by Mia.\n"
	require.NoError(t, memrooms.WriteMemoryFile(m.MemoriesDir, file))
	before := builtInRoomBytes(t, m)
	u := builtInUndo(t, s, p.StagingId)
	require.Len(t, before, 21)
	require.Equal(t, before, builtInRoomBytes(t, m), "all 21 notes stay, including the last edited note")
	builtInRequireNotes(t, j)
	require.Len(t, u.KeptItems, 1)
	require.Equal(t, builtInMiaRef, u.KeptItems[0].Ref)
	require.Equal(t, "Memory of Mia", u.KeptItems[0].Name)
	require.Equal(t, "changed_since_import", string(u.KeptItems[0].Reason))
	require.Len(t, u.RemovedItems, 1)
	require.Equal(t, builtInJimRef, u.RemovedItems[0].Ref)
	require.Equal(t, "Memory of Jim", u.RemovedItems[0].Name)
}

func TestMemoryRestoreUndoNamesBothRemovedBuiltInMemories(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID)
	p := builtInUpload(t, s, builtInBundle(t, 4,
		builtInMemoryElement("mia", "Memory of Mia", builtInFirst),
		builtInMemoryElement("jim", "Memory of Jim", builtInSecond)))
	builtInApply(t, s, builtInReplan(t, s, p.StagingId, "merge"), "merge", nil)
	builtInRequireNotes(t, builtInRoom(s, builtInMiaID), builtInFirst)
	builtInRequireNotes(t, builtInRoom(s, builtInJimID), builtInSecond)
	u := builtInUndo(t, s, p.StagingId)
	require.Empty(t, u.KeptItems)
	require.Len(t, u.RemovedItems, 2)
	require.Equal(t, "Memory of Mia", b8Row(t, &u.RemovedItems, builtInMiaRef).Name)
	require.Equal(t, "Memory of Jim", b8Row(t, &u.RemovedItems, builtInJimRef).Name)
	builtInRequireNotes(t, builtInRoom(s, builtInMiaID))
	builtInRequireNotes(t, builtInRoom(s, builtInJimID))
}

func requireMemoryRestoreNoTargetWorkspace(t *testing.T, p gen.PackageImportPreview) {
	t.Helper()
	require.NotNil(t, p.NeedsTargetWorkspace, "the preview explicitly tells Confirm whether it needs a workspace")
	require.False(t, *p.NeedsTargetWorkspace)
}

func TestMemoryRestoreNeedsNoActiveWorkspaceForMia(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		withWorkspace, writer bool
	}{
		{"only_memory", false, false},
		{"bundled_workspace_and_memory", true, false},
		{"bundled_workspace_owns_custom_agent", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			catalog, _ := s.catalog(t)
			for _, item := range catalog.Items {
				require.NotEqual(t, "workspace", item.Kind, "no active workspace exists before the upload")
			}
			inputs := []b8BundleElement{builtInMemoryElement("mia", "Memory of Mia", builtInFirst)}
			if tc.withWorkspace {
				var members []string
				if tc.writer {
					members = []string{specSourceID}
					inputs = append(inputs, builtInOwnAgentElement(t, specSourceID, "Bundled observatory writer"))
				}
				inputs = append(inputs, b8WorkspaceElement(t, "aboard-observatory", "Aboard Observatory", members))
			}
			upload := builtInUpload(t, s, builtInBundle(t, 4, inputs...))
			if tc.writer {
				require.Nil(t, upload.NeedsTargetWorkspace, "the first preview of a bundle with agents has not planned workspaces yet")
			} else {
				requireMemoryRestoreNoTargetWorkspace(t, upload)
			}
			p := builtInReplan(t, s, upload.StagingId, "merge")
			requireMemoryRestoreNoTargetWorkspace(t, p)
			result := builtInApply(t, s, p, "merge", nil)
			builtInRequireNotes(t, builtInRoom(s, builtInMiaID), builtInFirst)
			if tc.withWorkspace {
				row := b8Row(t, result.Items, "workspace:aboard-observatory")
				require.Equal(t, "Aboard Observatory", row.Name)
				if tc.writer {
					importedExportMemoryAgent(t, result, "Bundled observatory writer")
					require.NotNil(t, row.NewId)
					require.Equal(t, *row.NewId, result.Created[0].WorkspaceId)
				}
			} else {
				require.Empty(t, result.Created)
			}
		})
	}
}

// FR-19/22: a memory-only file cannot be applied without its named built-in target.
func TestMemoryRestoreMissingMiaOnlyFileIsRefusedByName(t *testing.T) {
	for _, mode := range []string{"new", "replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			s := newExportMemoryServer(t)
			p := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement("mia", "Memory of Mia", builtInFirst)))
			if mode != "new" {
				p = builtInReplan(t, s, p.StagingId, mode)
				if p.Items != nil {
					require.Empty(t, *p.Items, "no applicable rows when the only owner is absent")
				}
				require.Len(t, p.Warnings, 1, "there is one reason the only item cannot be imported")
			}
			name := regexp.MustCompile(`\bMia\b`)
			builtInRequireLine(t, builtInPreviewLines(p), "confirmation explains that Mia is missing", name, builtInMissing)
			if mode == "new" {
				builtInRequireLine(t, builtInPreviewLines(p), "Add as new explains the actual reason Mia's memory is left out",
					regexp.MustCompile(`\bleft out because Mia (?:is not|isn['’]t) on this install\b`))
			}
			got := builtInPostApply(t, s, p, mode, nil)
			refusal := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "no_supported_element")
			builtInRequireLine(t, []string{refusal.Error}, "the server refusal names the missing Mia", name, builtInMissing)
			require.Equal(t, "staging", string(builtInState(t, s, p.StagingId).State))
			require.NoDirExists(t, builtInRoom(s, builtInMiaID).MemoriesDir)
		})
	}
}

// FR-20: a mixed file's first preview explains why Mia is left out without blocking the writer.
func TestMemoryRestoreMixedUploadExplainsMissingMiaInAddAsNew(t *testing.T) {
	s := newExportMemoryServer(t)
	ws := createWorkspaceViaAPI(t, s.api, "Mixed backup destination", "")
	const writer = "Mixed backup writer"
	archive := builtInBundle(t, 4, builtInOwnAgentElement(t, specSourceID, writer),
		builtInMemoryElement("mia", "Memory of Mia", builtInFirst))
	p := builtInUpload(t, s, archive)
	require.Len(t, p.WillAdd, 1, "the first preview still offers to add the writer")
	require.Equal(t, writer, p.WillAdd[0].ProposedName)
	assert.Regexp(t, `\bleft out because Mia (?:is not|isn['’]t) on this install\b`, strings.Join(builtInPreviewLines(p), "\n"),
		"the first preview says why another mode cannot restore the missing agent's memory either")
	importedExportMemoryAgent(t, builtInApply(t, s, p, "new", &ws), writer)
	require.NoDirExists(t, builtInRoom(s, builtInMiaID).MemoriesDir)
}

// FR-20: a failed presence check is not evidence that Mia is absent.
func TestMemoryRestoreAddAsNewExplainsAndLogsFailedBuiltInLookup(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	_, _, err := packageAgentRecordAt(s.api.homePath, builtInMiaID)
	require.NoError(t, err, "Mia's real stored record is initially readable")
	archive := builtInBundle(t, 4, builtInMemoryElement("mia", "Memory of Mia", builtInFirst))
	record := filepath.Join(s.api.homePath, "entities", "agents", "mia.json")
	const malformed = "{"
	reviewWriteFile(t, record, malformed)
	_, _, err = packageAgentRecordAt(s.api.homePath, builtInMiaID)
	var parseErr *json.SyntaxError
	require.ErrorAs(t, err, &parseErr, "the fixture breaks lookup rather than removing the agent")

	logPath := filepath.Join(t.TempDir(), "gateway.log")
	level := logger.GetLevel()
	require.NoError(t, logger.EnableFileLogging(logPath))
	logger.SetLevel(logger.WARN)
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })
	p := builtInUpload(t, s, archive)
	builtInRequireLine(t, builtInPreviewLines(p), "Add as new names Mia and says another mode may leave out her memory too",
		regexp.MustCompile(`\bMemory of Mia\b`), regexp.MustCompile(`\bleft out with Add as new\b`),
		regexp.MustCompile(`(?i)\b(?:could not|couldn.t) check whether Mia is on this install\b`),
		regexp.MustCompile(`\bReplace or Merge may leave (?:this|it) out too\b`))
	require.NotNil(t, p.Items)
	assert.Empty(t, *p.Items, "no memory rows can be applied in Add as new")
	assert.NoDirExists(t, builtInRoom(s, builtInMiaID).MemoriesDir)
	assert.Equal(t, malformed, string(fileBytes(t, record)), "the failed check does not rewrite the record")

	var diagnostics []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(fileBytes(t, logPath))), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		message, _ := entry["message"].(string)
		if strings.Contains(message, "check whether a built-in agent") {
			diagnostics = append(diagnostics, entry)
		}
	}
	require.Len(t, diagnostics, 1, "one causal diagnostic for one failed built-in lookup")
	require.Equal(t, builtInMiaID, diagnostics[0]["agent_id"])
	require.Contains(t, fmt.Sprint(diagnostics[0]["error"]), parseErr.Error(), "log the lookup's actual cause")
}

// FR-21/22: a destination folder that cannot hold notes is not a same-name note collision.
func TestMemoryRestoreBlockedMiaFolderNamedInPreviewAndResult(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID)
	path := builtInRoom(s, builtInMiaID).MemoriesDir
	const blockedBytes = "This local file occupies Mia's memory folder path.\n"
	reviewWriteFile(t, path, blockedBytes)
	upload := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement("mia", "Memory of Mia", builtInFirst),
		builtInMemoryElement("jim", "Memory of Jim", builtInSecond)))
	p := builtInReplan(t, s, upload.StagingId, "merge")
	requireMemoryRestoreBlockedFolder(t, builtInPreviewLines(p), b8Row(t, p.Items, builtInMiaRef))
	previewCodes := make([]string, 0, len(p.Warnings))
	for _, w := range p.Warnings {
		previewCodes = append(previewCodes, w.Code)
	}
	require.Contains(t, previewCodes, "memory_folder_blocked")
	result := builtInApply(t, s, p, "merge", nil)
	requireMemoryRestoreBlockedFolder(t, builtInResultLines(result), b8Row(t, result.Items, builtInMiaRef))
	resultCodes := make([]string, 0, len(result.Warnings))
	for _, w := range result.Warnings {
		resultCodes = append(resultCodes, w.Code)
	}
	require.Contains(t, resultCodes, "memory_folder_blocked")
	require.Equal(t, blockedBytes, string(fileBytes(t, path)))
	builtInRequireNotes(t, builtInRoom(s, builtInJimID), builtInSecond)
}

// FR-22: two blocked built-ins each get a named warning, and a healthy one still imports.
func TestMemoryRestoreNamesEachBlockedBuiltInFolder(t *testing.T) {
	s := newExportMemoryServer(t)
	for _, id := range []string{"mia", "jim", "planner"} {
		builtInSeedAgent(t, s, id)
	}
	miaDir := builtInRoom(s, "mia").MemoriesDir
	jimDir := builtInRoom(s, "jim").MemoriesDir
	reviewWriteFile(t, miaDir, "Mia's local blocker.\n")
	reviewWriteFile(t, jimDir, "Jim's local blocker.\n")
	upload := builtInUpload(t, s, builtInBundle(t, 4,
		builtInMemoryElement("mia", "Memory of Mia", builtInFirst),
		builtInMemoryElement("jim", "Memory of Jim", builtInSecond),
		builtInMemoryElement("planner", "Memory of Planner", builtInFirst)))
	check := func(step string, lines []string, rows *[]gen.PackageItemRow) {
		t.Helper()
		var names []string
		for _, line := range lines {
			if !regexp.MustCompile(`(?i)\b(?:folder|directory)\b.*\bblocked\b`).MatchString(line) {
				continue
			}
			matches := regexp.MustCompile(`\b(?:Mia|Jim|Planner)\b`).FindAllString(line, -1)
			require.Len(t, matches, 1, "%s: each blocked line names only its own agent: %q", step, line)
			names = append(names, matches[0])
			require.NotContains(t, strings.ToLower(line), "already here")
		}
		require.ElementsMatch(t, []string{"Mia", "Jim"}, names, "%s: exactly one blocked line for each agent", step)
		for _, ref := range []string{builtInMiaRef, builtInJimRef} {
			row := b8Row(t, rows, ref)
			require.NotNil(t, row.Counts)
			require.Equal(t, 1, (*row.Counts)["blocked"], "%s: %s has one blocked file", step, ref)
			require.Zero(t, (*row.Counts)["kept"], "%s: %s has no same-name collision", step, ref)
		}
	}
	p := builtInReplan(t, s, upload.StagingId, "merge")
	check("preview", builtInPreviewLines(p), p.Items)
	result := builtInApply(t, s, p, "merge", nil)
	check("result", builtInResultLines(result), result.Items)
	require.Equal(t, "Mia's local blocker.\n", string(fileBytes(t, miaDir)))
	require.Equal(t, "Jim's local blocker.\n", string(fileBytes(t, jimDir)))
	builtInRequireNotes(t, builtInRoom(s, "planner"), builtInFirst)
}

func requireMemoryRestoreBlockedFolder(t *testing.T, lines []string, row gen.PackageItemRow) {
	t.Helper()
	require.NotNil(t, row.Counts)
	require.Equal(t, 1, (*row.Counts)["blocked"])
	require.Zero(t, (*row.Counts)["kept"], "a blocked folder is not a kept existing note")
	builtInRequireLine(t, lines, "name Mia's blocked memory folder",
		regexp.MustCompile(`\bMia\b`), regexp.MustCompile(`(?i)\b(folder|directory)\b`),
		regexp.MustCompile(`(?i)\b(block\w*|not (a directory|accessible|available)|cannot\b.*\b(read|write|open)|can.t\b.*\b(read|write|open))\b`))
	for _, line := range lines {
		if strings.Contains(line, "Mia") {
			require.NotContains(t, strings.ToLower(line), "already here")
		}
	}
}
