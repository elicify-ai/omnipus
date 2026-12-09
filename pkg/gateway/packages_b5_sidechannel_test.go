package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

var b5GatewayCanaries = []string{"CANARY_NOTE_TITLE", "CANARY_NOTE_BODY", "CANARY_CONF", "CANARY_RETRO", "CANARY_SUMMARY"}

func b5GatewayClean(t *testing.T, channel string, raw []byte) {
	t.Helper()
	for _, canary := range b5GatewayCanaries {
		require.False(t, bytes.Contains(raw, []byte(canary)), "B5-19: private text leaked through %s: %s", channel, canary)
		control := append(append([]byte(nil), raw...), []byte(canary)...)
		require.True(t, bytes.Contains(control, []byte(canary)), "same scanner detects intentional %s leak", channel)
	}
}

func b5GatewayMemoryElement(invalid bool) b8BundleElement {
	prefix := "omnipus/memory/workspace/b5-studio/"
	note := func(id string) []byte {
		raw := "---\nid: " + id + "\ntitle: CANARY_NOTE_TITLE\ntype: fact\ntags: []\nconfidence: CANARY_CONF\nstatus: active\nsupersedes: \"\"\nauthor: source\nborn_in: source-chat\n---\n\nCANARY_NOTE_BODY\n"
		if invalid && id == "a" {
			raw = strings.Replace(raw, "id: a\n", "", 1)
		}
		return []byte(raw)
	}
	return b8BundleElement{Element: omnpkg.ManifestElement{Type: omnpkg.ElementTypeAgentMemory, SourceID: "workspace:b5-studio", Owner: "workspace:b5-studio", Name: "B8 destination"}, Files: map[string][]byte{
		prefix + "memories/a.md": note("a"), prefix + "memories/b.md": note("b"),
		prefix + "carry-forward/" + specSourceID + ".md": []byte("CANARY_SUMMARY\n"),
	}}
}

func b5GatewayAgentRetro() b8BundleElement {
	owner := "agent:" + specSourceID
	return b8BundleElement{Element: omnpkg.ManifestElement{Type: omnpkg.ElementTypeAgentMemory, SourceID: owner, Owner: owner, Name: "Imported Writer"}, Files: map[string][]byte{
		"omnipus/memory/agent/" + specSourceID + "/retros/2026-12-05/day_retro.md": []byte("CANARY_RETRO\n"),
	}}
}

// A filesystem fault at the real memory Write boundary, not a fake memory
// implementation. Preserve both optional interfaces for actual result/Undo.
type b5GatewayLaterNoteFault struct {
	omnpkg.ItemKind
	omnpkg.ChangeChecker
	omnpkg.ResultReporter
	t           *testing.T
	room        string
	observed    *int
	journalPath func() string
}

func (k b5GatewayLaterNoteFault) Write(ctx context.Context, h omnpkg.Host, it *omnpkg.JournalItem, payload omnpkg.PayloadSource) error {
	require.Equal(k.t, omnpkg.RunOpApply, h.Run().Op)
	require.Equal(k.t, omnpkg.ItemStateApplying, it.State)
	if it.Ref != "agent_memory:workspace:b5-studio" {
		return k.ItemKind.Write(ctx, h, it, payload)
	}
	*k.observed++
	foreign := filepath.Join(k.room, "memories", fmt.Sprintf(".import-%s-2.tmp", it.Identity))
	b6Write(k.t, foreign, []byte("another writer owns this temporary\n"))
	err := k.ItemKind.Write(ctx, h, it, payload)
	require.Error(k.t, err, "real second-note exclusive create must fail")
	require.Contains(k.t, string(fileBytes(k.t, filepath.Join(k.room, "memories", "a.md"))), "CANARY_NOTE_BODY", "first real note linked before later-note fault")
	done, readErr := h.Run().Receipts(it).Completed()
	require.NoError(k.t, readErr)
	require.Equal(k.t, []string{"memories/a.md", "refused:" + filepath.Base(foreign)}, done, "real durable ownership evidence, never manufactured receipts")
	// CA184: the real journal exists here; complete automatic rollback
	// retires it before the HTTP answer (CA182). Keep the same leak detector.
	b5GatewayClean(k.t, "actual pre-retirement journal", fileBytes(k.t, k.journalPath()))
	return err
}

func b5GatewayLogCapture(t *testing.T, home string) string {
	t.Helper()
	oldLevel, oldSlog := logger.GetLevel(), slog.Default()
	restoreConsole := logger.DisableConsole()
	t.Cleanup(func() {
		logger.DisableFileLogging()
		slog.SetDefault(oldSlog)
		logger.SetLevel(oldLevel)
		restoreConsole()
	})
	logger.SetLevel(logger.DEBUG)
	path := filepath.Join(home, "b5-logs", "gateway.log")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, logger.EnableFileLogging(path))
	installSlogBridge()
	logger.InfoC("b5-instrument", "B5_NATIVE_READER_CONTROL")
	slog.Info("B5_SLOG_READER_CONTROL")
	return path
}

// B5-19 / DB5-3: actual signed-in upload, preview, replan, Apply, readback,
// person Undo and later-note automatic rollback. Real memory kind, actual
// native+slog output, raw HTTP bodies, disk journal and package audit file.
// Whole-engine no-open proof stays in Linux TestB5HMemorySideChannels; a
// gateway is allowed to read config for its other real kinds.
func TestB5GatewayMemorySideChannels(t *testing.T) {
	for _, finish := range []string{"success_and_person_undo", "later_note_automatic_rollback", "invalid_upload"} {
		t.Run(finish, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			logPath := b5GatewayLogCapture(t, f.api.homePath)
			room := filepath.Join(f.api.homePath, "workspaces", f.ws, ".omnipus")
			observed := 0
			if finish == "later_note_automatic_rollback" {
				kind, ok := omnpkg.KindOf(omnpkg.ElementTypeAgentMemory)
				require.True(t, ok)
				checker, ok := kind.(omnpkg.ChangeChecker)
				require.True(t, ok)
				reporter, ok := kind.(omnpkg.ResultReporter)
				require.True(t, ok)
				all := append([]omnpkg.ItemKind(nil), omnpkg.Kinds()...)
				for i := range all {
					if all[i].Info().Type == omnpkg.ElementTypeAgentMemory {
						all[i] = b5GatewayLaterNoteFault{kind, checker, reporter, t, room, &observed, func() string {
							return b2JournalPath(f.api.homePath, f.id)
						}}
					}
				}
				packageT5.Kinds = all
			}
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"},
				b8WorkspaceElement(t, "b5-studio", "B8 destination", []string{}), b5GatewayMemoryElement(finish == "invalid_upload"), b5GatewayAgentRetro())
			for _, canary := range b5GatewayCanaries {
				found := false
				for _, element := range []b8BundleElement{b5GatewayMemoryElement(finish == "invalid_upload"), b5GatewayAgentRetro()} {
					for _, raw := range element.Files {
						found = found || bytes.Contains(raw, []byte(canary))
					}
				}
				require.True(t, found, "payload positive control for %s", canary)
			}
			upload := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)
			b5GatewayClean(t, "raw upload body", upload.Body)
			if finish == "invalid_upload" {
				er := requirePackageStatus(t, upload, http.StatusUnprocessableEntity, omnpkg.CodeInvalidElement)
				require.NotNil(t, er.Details)
				require.Equal(t, "agent_memory:workspace:b5-studio", (*er.Details)["element"])
				require.Equal(t, "omnipus/memory/workspace/b5-studio/memories/a.md", (*er.Details)["file"])
				b5GatewayCheckLogs(t, logPath)
				b5GatewayClean(t, "actual audit after upload refusal", []byte(readAudit(t, f.api.homePath)))
				return
			}
			require.Equal(t, http.StatusCreated, upload.Code, "real upload Check must accept malformed confidence; body=%s", upload.Body)
			var preview gen.PackageImportPreview
			require.NoError(t, json.Unmarshal(upload.Body, &preview))
			f.id = preview.StagingId
			replan := b8Replan(t, f, f.first, "merge", nil)
			b5GatewayClean(t, "raw replan body", replan.Body)
			preview = b8Preview(t, replan)
			row := b8Row(t, preview.Items, "agent_memory:workspace:b5-studio")
			require.NotNil(t, row.Counts)
			require.Equal(t, map[string]int{"notes": 2, "retrospectives": 0, "summaries": 1, "kept_yours": 0}, *row.Counts) // D5-1: workspace has no retrospectives
			apply := b8Apply(t, f, f.first, "merge", preview.PlanDigest, nil)
			b5GatewayClean(t, "raw apply success/error body", apply.Body)
			if finish == "later_note_automatic_rollback" {
				require.Equal(t, 1, observed, "the real memory writer reached the later-note fault")
				requirePackageStatus(t, apply, http.StatusInternalServerError, omnpkg.CodeImportRolledBack)
				require.NoFileExists(t, filepath.Join(room, "memories", "a.md"), "real automatic inverse removes the first owned note")
				require.NoFileExists(t, filepath.Join(room, "memories", "b.md"))
				require.NoDirExists(t, filepath.Dir(b2JournalPath(f.api.homePath, f.id)), "CA182: complete automatic rollback retires the staging folder")
			} else {
				require.Equal(t, http.StatusOK, apply.Code, "real apply; body=%s", apply.Body)
				for _, name := range []string{"a", "b"} {
					raw := string(fileBytes(t, filepath.Join(room, "memories", name+".md")))
					require.Contains(t, raw, "CANARY_NOTE_TITLE")
					require.Contains(t, raw, "CANARY_NOTE_BODY")
					require.Contains(t, raw, "CANARY_CONF")
				}
				result := decodeApplyResult(t, apply)
				require.Len(t, result.Created, 1)
				retro := filepath.Join(f.api.homePath, "agents", result.Created[0].NewId, ".omnipus", "retros", "2026-12-05", "day_retro.md")
				require.Equal(t, "CANARY_RETRO\n", string(fileBytes(t, retro)))
				summaries, err := os.ReadDir(filepath.Join(room, "carry-forward"))
				require.NoError(t, err)
				require.Len(t, summaries, 1)
				require.Equal(t, "CANARY_SUMMARY\n", string(fileBytes(t, filepath.Join(room, "carry-forward", summaries[0].Name()))))
				state := b8SessionCall(t, f.chain, f.first, http.MethodGet, "/api/v1/packages/import/"+f.id, "", nil)
				require.Equal(t, http.StatusOK, state.Code)
				b5GatewayClean(t, "raw committed-state body", state.Body)
				undo := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
				b5GatewayClean(t, "raw person-undo body", undo.Body)
				require.Equal(t, http.StatusOK, undo.Code, "real person Undo; body=%s", undo.Body)
				require.NoFileExists(t, filepath.Join(room, "memories", "a.md"))
				require.NoFileExists(t, filepath.Join(room, "memories", "b.md"))
				require.NoFileExists(t, filepath.Join(room, "carry-forward", summaries[0].Name()))
			}
			if finish != "later_note_automatic_rollback" {
				b5GatewayClean(t, "actual durable journal", fileBytes(t, b2JournalPath(f.api.homePath, f.id)))
			}
			b5GatewayClean(t, "actual package audit file", []byte(readAudit(t, f.api.homePath)))
			// CA183: operation=import includes both Apply and person Undo;
			// neither event may hide a missing or duplicated entry of the other.
			var imports, undos []audit.Entry
			for _, entry := range applyAuditEntries(t, f.api.homePath) {
				if entry.Details["request"] == "undo" {
					undos = append(undos, entry)
				} else {
					imports = append(imports, entry)
				}
			}
			require.Len(t, imports, 1, "actual import outcome, not a test-written audit entry")
			require.Equal(t, f.id, imports[0].Details["staging_id"])
			want := "success"
			if finish == "later_note_automatic_rollback" {
				want = "rolled_back"
			}
			require.Equal(t, want, imports[0].Details["outcome"])
			if finish == "success_and_person_undo" {
				require.Len(t, undos, 1, "CA183: the real person Undo has its own audit entry")
				require.Equal(t, "undo", undos[0].Details["request"])
				require.Equal(t, "undone", undos[0].Details["outcome"])
				require.Equal(t, f.id, undos[0].Details["staging_id"])
			} else {
				require.Len(t, undos, 0, "CA183: automatic rollback is not a person Undo request")
			}
			b5GatewayCheckLogs(t, logPath)
		})
	}
}

func b5GatewayCheckLogs(t *testing.T, path string) {
	t.Helper()
	raw := fileBytes(t, path)
	require.Contains(t, string(raw), "B5_NATIVE_READER_CONTROL")
	require.Contains(t, string(raw), "B5_SLOG_READER_CONTROL")
	b5GatewayClean(t, "native+slog file sink", raw)
}
