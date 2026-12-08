package omnpkg_test

// B5-19 / DB5-3 oracle: note values travel only in the disclosed payload.
// This helper fakes only Host services. The registered kind, archive/upload,
// disk payload, receipt store, journal writer and item loop are production code.
// The Linux driver owns the open watchers; this helper must compile on all OSes.

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const (
	b5hSourceID  = "writer"
	b5hTargetID  = "local-writer"
	b5hOwnerRef  = "agent:writer"
	b5hMemoryRef = "agent_memory:agent:writer"
	b5hPrefix    = "omnipus/memory/agent/writer/"
)

var b5hCanaries = []string{
	"CANARY_NOTE_BODY", "CANARY_NOTE_TITLE", "CANARY_CONF", "CANARY_RETRO",
	"CANARY_INDEX", "CANARY_COUNTERS", "CANARY_CRED_VAULT", "CANARY_STRUCTURED_CONFIG",
	"CANARY_SOUL_SIBLING", "CANARY_OUTSIDE",
}

// b5hEvidence deliberately retains fixtures and receipts. No TempDir cleanup:
// the dispatch requires even scratch evidence to stay for independent CHECK.
func b5hEvidence(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(".", "b5h-evidence-")
	require.NoError(t, err)
	dir, err = filepath.Abs(dir)
	require.NoError(t, err)
	t.Logf("retained B5-19 evidence: %s", dir)
	return dir
}

func b5hPut(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(raw)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func b5hRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

func b5hLeaks(raw []byte) []string {
	var found []string
	for _, canary := range b5hCanaries {
		if strings.Contains(string(raw), canary) {
			found = append(found, canary)
		}
	}
	return found
}

func b5hClean(t *testing.T, label string, raw []byte) {
	t.Helper()
	if found := b5hLeaks(raw); len(found) != 0 {
		t.Errorf("B5-19: %s leaked %v; want no canary values outside payload", label, found)
	}
}

// Every channel is scanned without filtering/redacting and saved independently.
// Nonempty/shape assertions in the driver prevent absent output passing as safe.
func b5hSample(t *testing.T, dir, label string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	require.NoError(t, b5hPut(filepath.Join(dir, "channels", label+".json"), raw))
	b5hClean(t, label, raw)
}

func b5hErrorSample(t *testing.T, dir, label string, err error) {
	t.Helper()
	require.Error(t, err, "negative path must actually produce an error")
	b5hSample(t, dir, label, err.Error())
	// Error() need not expose all fields; scan the typed error as well.
	b5hSample(t, dir, label+"-fields", err)
}

// Only the documented B5-15 author/born_in lines differ on import. The malformed
// confidence still travels (DB5-2 row 9); its value must never reach a log.
func b5hNote(id, author, bornIn string) []byte {
	return []byte("---\nid: " + id + "\ntitle: CANARY_NOTE_TITLE\ntype: fact\ntags: []\n" +
		"confidence: CANARY_CONF\nstatus: active\nsupersedes: \"\"\nauthor: " + author +
		"\nborn_in: " + bornIn + "\n---\n\nCANARY_NOTE_BODY " + id + "\n")
}

type b5hHost struct {
	*fakeHost
	dir         string
	journal     omnpkg.JournalFile
	snapshotN   int
	snapshotDir string
}

var _ omnpkg.Host = (*b5hHost)(nil)

func b5hNewHost(t *testing.T, dir string) *b5hHost {
	t.Helper()
	home := filepath.Join(dir, "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	staging := filepath.Join(home, "backups", ".staging", "b5h-import")
	store, err := omnpkg.OpenDirStore(filepath.Join(staging, "private"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	return &b5hHost{
		fakeHost: &fakeHost{
			HomeDir: home, ActorName: "b5h-person", Config: &config.Config{},
			Records: map[string][]byte{}, HomeDirs: map[string]string{},
			BuiltinSkill: map[string]bool{}, CoreAgents: map[string]bool{}, WS: &fakeWorkspaces{},
			RunCtx:            &omnpkg.RunContext{Private: store, Targets: fakeTargets{}},
			ConfigPersistence: omnpkg.PersistenceDone,
		},
		dir: staging, snapshotDir: filepath.Join(dir, "journal-history"),
		journal: omnpkg.JournalFile{Version: omnpkg.JournalVersionItems,
			State: omnpkg.JournalStarted, StagingID: "b5h-import", Mode: "merge", UndoPolicy: omnpkg.UndoAutomatic},
	}
}

func (h *b5hHost) Checkpoint(it *omnpkg.JournalItem) error {
	for i := range h.journal.Items {
		if h.journal.Items[i].Ref == it.Ref && h.journal.Items[i].Phase == it.Phase {
			h.journal.Items[i] = *it
			return h.persist()
		}
	}
	h.journal.Items = append(h.journal.Items, *it)
	return h.persist()
}

func (h *b5hHost) saveItems(items []omnpkg.JournalItem) error {
	h.journal.Items = append([]omnpkg.JournalItem(nil), items...)
	return h.persist()
}

func (h *b5hHost) persist() error {
	if err := omnpkg.WriteJournal(h.dir, h.journal); err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(h.dir, omnpkg.JournalName))
	if err != nil {
		return err
	}
	h.snapshotN++
	return b5hPut(filepath.Join(h.snapshotDir, fmt.Sprintf("journal-%06d.json", h.snapshotN)), raw)
}

func (h *b5hHost) checkJournal(t *testing.T, phase string) {
	t.Helper()
	require.Positive(t, h.snapshotN, "a real journal must have been written")
	got, err := omnpkg.ReadJournal(h.dir)
	require.NoError(t, err)
	require.Equal(t, h.journal, got, "reopened production journal matches last durable checkpoint")
	for n := 1; n <= h.snapshotN; n++ {
		raw := b5hRead(t, filepath.Join(h.snapshotDir, fmt.Sprintf("journal-%06d.json", n)))
		require.NotEmpty(t, raw)
		b5hClean(t, phase+" journal checkpoint", raw)
	}
	// Receipt files are real and may grow independently of journal checkpoints.
	names, err := h.Run().Private.List("")
	require.NoError(t, err)
	require.NotEmpty(t, names, "real memory receipts must exist")
	for _, name := range names {
		r, err := h.Run().Private.Open(name)
		require.NoError(t, err)
		raw, readErr := io.ReadAll(r)
		closeErr := r.Close()
		require.NoError(t, readErr)
		require.NoError(t, closeErr)
		b5hClean(t, phase+" receipt "+name, raw)
	}
}

func b5hSeedAgent(t *testing.T, h *b5hHost, id string) string {
	t.Helper()
	home := filepath.Join(h.Home(), "agents", id)
	h.HomeDirs[id] = home
	h.Records[id] = []byte(`{"id":"` + id + `","name":"Writer","type":"custom"}`)
	require.NoError(t, b5hPut(filepath.Join(home, "SOUL.md"), []byte("Write useful notes.\n")))
	return filepath.Join(home, ".omnipus")
}

// Same production logger/file sink and slog bridge as the gateway. The control
// is a different file, not a filter removing canary lines from product output.
func b5hLogs(t *testing.T, dir string) func(string) {
	t.Helper()
	oldLevel, oldSlog := logger.GetLevel(), slog.Default()
	oldWriter, oldFlags, oldPrefix := log.Writer(), log.Flags(), log.Prefix()
	logger.SetLevel(logger.DEBUG)
	slog.SetDefault(slog.New(logger.NewSlogHandler()))
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(oldLevel)
		slog.SetDefault(oldSlog)
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
		log.SetPrefix(oldPrefix)
	})
	control := filepath.Join(dir, "logs", "positive-control.log")
	require.NoError(t, logger.EnableFileLogging(control))
	for _, canary := range b5hCanaries {
		logger.WarnCF("b5h-instrument", "native control", map[string]any{"value": canary})
		slog.Warn("slog control", "value", canary)
	}
	captured := b5hRead(t, control)
	for _, canary := range b5hCanaries {
		require.Equal(t, 2, strings.Count(string(captured), canary), "native and slog controls both detected")
	}
	path := filepath.Join(dir, "logs", "product.log")
	require.NoError(t, logger.EnableFileLogging(path))
	check := func(phase string) {
		// A safe test-only marker proves the live sink still receives output.
		logger.DebugCF("b5h-instrument", "phase captured", map[string]any{"phase": phase})
		raw := b5hRead(t, path)
		require.Contains(t, string(raw), `"phase":"`+phase+`"`)
		b5hClean(t, phase+" captured native/slog output", raw)
	}
	t.Cleanup(func() { check("final") })
	return check
}
