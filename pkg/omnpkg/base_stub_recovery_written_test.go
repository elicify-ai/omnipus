package omnpkg_test

// CA ruling 93 piece (d): spec-base.md S8 P1/P2/P4, W2-W6, U1/U2d,
// S9 J2/J3, line 755 and BASE DONE item 4 (811). Oracles were recorded first
// in /workspace/logs/1094/b5-tests-fix/base-done/no-agent/written-recovery-plan.md.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const baseRecoveryType = "base_recovery_leaf"

type baseRecoveryProbe struct {
	mu     sync.Mutex
	calls  []string
	checks int
}

type baseRecoveryKind struct{ probe *baseRecoveryProbe }

func (baseRecoveryKind) Info() omnpkg.KindInfo {
	return omnpkg.KindInfo{Type: baseRecoveryType, Schema: 1, Prefix: "omnipus/base-recovery/", Order: 10, WritePhase: 10, PublishPhase: 20}
}
func (baseRecoveryKind) Catalog(omnpkg.Host) ([]omnpkg.CatalogItem, error) { return nil, nil }
func (baseRecoveryKind) Dependencies(omnpkg.Host, []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (baseRecoveryKind) Owned(omnpkg.Host, omnpkg.ElementRef, []string) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (baseRecoveryKind) Collect(context.Context, omnpkg.Host, []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	return omnpkg.KindCapture{}, errors.New("unexpected recovery Collect")
}
func (baseRecoveryKind) Check(omnpkg.ManifestElement, *omnpkg.Manifest, omnpkg.PayloadSource) error {
	return errors.New("unexpected recovery Check")
}
func (baseRecoveryKind) Plan(context.Context, omnpkg.Host, []omnpkg.ManifestElement, omnpkg.PayloadSource, bool) (omnpkg.KindPlan, error) {
	return omnpkg.KindPlan{}, errors.New("unexpected recovery Plan")
}
func (baseRecoveryKind) Write(context.Context, omnpkg.Host, *omnpkg.JournalItem, omnpkg.PayloadSource) error {
	return errors.New("unexpected recovery Write")
}
func (baseRecoveryKind) Publish(context.Context, omnpkg.Host, *omnpkg.JournalItem) error {
	return errors.New("unexpected recovery Publish")
}

func baseRecoveryHash(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
func baseRecoveryPath(h omnpkg.Host, target string) string {
	return filepath.Join(h.Home(), "base-recovery-live", target)
}
func baseRecoveryPart(target string) string { return "fixture:" + target }

func baseRecoveryReadPrivate(h omnpkg.Host, name string) ([]byte, error) {
	r, err := h.Run().Private.Open(name)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(r)
	return raw, errors.Join(readErr, r.Close())
}

func baseRecoveryDelete(h omnpkg.Host, it omnpkg.JournalItem, target string) error {
	path := baseRecoveryPath(h, target)
	if guard := h.Run().Guard; guard != nil {
		live := omnpkg.UndoParts{}
		raw, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			live[baseRecoveryPart(target)] = baseRecoveryHash(raw)
		}
		if err := omnpkg.CheckUndoParts(guard.Approved, guard.Marks, live, []string{baseRecoveryPart(target)}); err != nil {
			return err
		}
		if err := guard.Mark(map[string]string{baseRecoveryPart(target): omnpkg.UndoEndAbsent}); err != nil {
			return err
		}
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// One store inverse, not a recovery implementation. Selection, reverse order,
// policy, guard, already-settled decisions and durable progress are the engine's.
func (k baseRecoveryKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	k.probe.mu.Lock()
	defer k.probe.mu.Unlock()
	k.probe.calls = append(k.probe.calls, fmt.Sprintf("%s/%d:%s:%s:guard=%t", it.Target, it.Phase, h.Run().Op, h.Run().UndoPolicy, h.Run().Guard != nil))
	if it.State != "written" && it.State != "published" && it.State != "applying" {
		return fmt.Errorf("inverse dispatched for non-owned state %s", it.State)
	}
	if it.State == "applying" {
		raw, err := os.ReadFile(baseRecoveryPath(h, it.Target))
		if err != nil {
			return err
		}
		if it.Action != "add" || it.Identity == "" || !strings.HasPrefix(string(raw), it.Identity+"\n") {
			it.State, it.KeptReason = "kept", "unverified_item"
			return h.Checkpoint(&it)
		}
	}
	if it.Action == "replace" {
		before, err := baseRecoveryReadPrivate(h, it.Before)
		if err != nil {
			return err
		}
		if err := os.WriteFile(baseRecoveryPath(h, it.Target), before, 0o600); err != nil {
			return err
		}
	} else if it.Action == "merge" {
		log := h.Run().Receipts(&it)
		done, err := log.Completed()
		if err != nil {
			return err
		}
		for _, name := range done {
			if err := baseRecoveryDelete(h, it, it.Target+"-"+name); err != nil {
				return err
			}
		}
		// The fixture knows r may have been created before its done checkpoint.
		// Use the existing production collector, never invent a log encoding.
		if _, err := os.Stat(baseRecoveryPath(h, it.Target+"-r")); err == nil {
			if keepErr := h.Run().KeepUnverified("r"); keepErr != nil {
				return keepErr
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if err := baseRecoveryDelete(h, it, it.Target); err != nil {
		return err
	}
	it.State = "undone"
	return h.Checkpoint(&it)
}

func (baseRecoveryKind) Present(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	_, err := os.Stat(baseRecoveryPath(h, it.Target))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
func (k baseRecoveryKind) Changed(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	k.probe.checks++
	raw, err := os.ReadFile(baseRecoveryPath(h, it.Target))
	parts := omnpkg.UndoParts{}
	if err == nil {
		parts[baseRecoveryPart(it.Target)] = baseRecoveryHash(raw)
	}
	return baseRecoveryHash(raw) != it.WrittenFingerprint, "changed_since_import", parts, err
}

func baseRecoveryItem(id, state string, phase int) omnpkg.JournalItem {
	return omnpkg.JournalItem{Ref: baseRecoveryType + ":" + id, Kind: baseRecoveryType, Target: id, Action: "add", State: state, Phase: phase,
		Identity: "minted-" + id, Fingerprint: baseRecoveryHash([]byte("imported " + id)), WrittenFingerprint: baseRecoveryHash([]byte("imported " + id))}
}

func TestBaseStubKindEndToEndRecoveryWritten(t *testing.T) {
	t.Logf("execution: HEAVY_SLOT=%s; pre-fix base=b2d192619c12f03ac8c2183d5bffba171c9b3da5; CA 93 piece d", os.Getenv("HEAVY_SLOT"))
	for _, name := range []string{
		"W2_written_and_published_reverse_order", "W2_applying_minted_marker", "W2_applying_markerless_preserved",
		"W3_written_replace_restores_before_image", "W4_rolling_back_all_present_is_not_completion", "W4_edited_E1_add_still_removed",
		"W5_done_only_merge_preserves_collision_and_unrecorded", "W6_person_decisions_and_progress_survive", "unknown_kind_is_rollback_incomplete",
	} {
		t.Run(name, func(t *testing.T) { baseRecoveryWrittenCase(t, name) })
	}
}

func baseRecoveryWrittenCase(t *testing.T, name string) {
	probe := &baseRecoveryProbe{}
	omnpkg.BaseStubKindsForTest(t, baseRecoveryKind{probe: probe})
	h := newFakeHost(t)
	base := t.TempDir()
	const id = "base-written-crash"
	dir := filepath.Join(base, id)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, private.Close()) })
	h.Run().Private, h.Run().Op = private, omnpkg.RunOpRecover
	h.Run().UndoPolicy = omnpkg.UndoAutomatic
	j := omnpkg.JournalFile{Version: 2, State: omnpkg.JournalStarted, StagingID: id, UndoPolicy: "automatic", Items: []omnpkg.JournalItem{
		baseRecoveryItem("one", "written", 10), baseRecoveryItem("two", "published", 20),
	}}
	files := map[string]string{"one": "imported one", "two": "imported two"}
	wantFiles := map[string]string{}
	wantCalls := []string{"two/20:recover:automatic:guard=false", "one/10:recover:automatic:guard=false"}
	switch name {
	case "W2_applying_minted_marker":
		j.Items = j.Items[:1]
		j.Items[0].State, j.Items[0].WrittenFingerprint = "applying", ""
		files = map[string]string{"one": "minted-one\nimported one"}
		wantCalls = []string{"one/10:recover:automatic:guard=false"}
	case "W2_applying_markerless_preserved":
		j.Items = j.Items[:1]
		j.Items[0].State, j.Items[0].Identity, j.Items[0].WrittenFingerprint = "applying", "", ""
		files, wantFiles = map[string]string{"one": "other writer's identical content"}, map[string]string{"one": "other writer's identical content"}
		wantCalls = []string{"one/10:recover:automatic:guard=false"}
	case "W3_written_replace_restores_before_image":
		j.Items = j.Items[:1]
		j.Items[0].Action, j.Items[0].Identity, j.Items[0].Before = "replace", "", "base-before"
		files, wantFiles = map[string]string{"one": "edited after E1"}, map[string]string{"one": "exact original\n"}
		w, beforeErr := private.Create("base-before")
		require.NoError(t, beforeErr)
		_, beforeErr = w.Write([]byte("exact original\n"))
		require.NoError(t, errors.Join(beforeErr, w.Close()))
		wantCalls = []string{"one/10:recover:automatic:guard=false"}
	case "W4_rolling_back_all_present_is_not_completion":
		j.State = omnpkg.JournalRollingBack
	case "W4_edited_E1_add_still_removed":
		j.State = omnpkg.JournalRollingBack
		files["one"] = "person edited after the recorded operation returned"
	case "W5_done_only_merge_preserves_collision_and_unrecorded":
		j.Items = j.Items[:1]
		j.Items[0].Action, j.Items[0].Receipts = "merge", "base-receipts"
		log := h.Run().Receipts(&j.Items[0])
		require.NoError(t, log.Plan([]string{"p", "q", "r"}))
		require.NoError(t, log.Done([]string{"q"}))
		files = map[string]string{"one-p": "person's p", "one-q": "import's q", "one-r": "unrecorded r"}
		wantFiles = map[string]string{"one-p": "person's p", "one-r": "unrecorded r"}
		wantCalls = []string{"one/10:recover:automatic:guard=false"}
	case "W6_person_decisions_and_progress_survive":
		j.State, j.UndoPolicy, h.Run().UndoPolicy = omnpkg.JournalRollingBack, "person", "person"
		j.Items[0].State, j.Items[0].KeptReason = "kept", "holds_changed_item"
		j.Items[1].State, j.Items[1].Owner, j.Items[1].KeptReason = "kept", j.Items[0].Ref, "changed_since_import"
		remaining := baseRecoveryItem("three", "written", 30)
		remaining.Approved = omnpkg.UndoParts{baseRecoveryPart("three"): baseRecoveryHash([]byte("imported three"))}
		j.Items = append(j.Items, remaining, baseRecoveryItem("four", "undone", 40))
		j.UndoMarks = omnpkg.UndoMarks{baseRecoveryPart("four"): {""}}
		files = map[string]string{"one": "imported one", "two": "edited child", "three": "imported three"}
		wantFiles = map[string]string{"one": "imported one", "two": "edited child"}
		wantCalls = []string{"three/30:recover:person:guard=true"}
	case "unknown_kind_is_rollback_incomplete":
		j.Items = j.Items[:1]
		j.Items[0].Kind, j.Items[0].Ref = "base_missing_kind", "base_missing_kind:one"
		files, wantFiles, wantCalls = map[string]string{"one": "imported one"}, map[string]string{"one": "imported one"}, nil
	}
	require.NoError(t, os.MkdirAll(filepath.Join(h.Home(), "base-recovery-live"), 0o700))
	for target, body := range files {
		require.NoError(t, os.WriteFile(baseRecoveryPath(h, target), []byte(body), 0o600))
	}
	require.Empty(t, j.IDs())
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	reopened, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, j, reopened, "instrument control: exact durable crash snapshot")
	ops := &baseGateNoAgentRecoveryOps{fakeHost: h}
	report := omnpkg.RecoverImports(context.Background(), base, ops)
	if name == "unknown_kind_is_rollback_incomplete" {
		require.Equal(t, []string{id}, report.Failed)
		require.Empty(t, report.RolledBack)
		require.NotEmpty(t, report.Errors)
		persisted, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, omnpkg.JournalRollbackIncomplete, persisted.State)
	} else {
		if len(report.Failed) != 0 || len(report.Errors) != 0 {
			t.Fatalf("BLOCKED: kind startup inverse not implemented — required by spec-base.md:467–478,516,755,811; case=%s want RolledBack=[%s] Failed=[] Errors=[]; got RolledBack=%v Failed=%v Errors=%v inverse_calls=%v", name, id, report.RolledBack, report.Failed, report.Errors, probe.calls)
		}
		require.Equal(t, []string{id}, report.RolledBack)
		require.Empty(t, report.Finished, "started/rolling_back never infers completion")
	}
	require.Equal(t, wantCalls, probe.calls, "reverse order and persisted policy; skipped settled/kept items")
	require.Zero(t, probe.checks, "W6: recovery never reclassifies persisted person decisions")
	require.Empty(t, ops.calls, "item-only recovery never invokes agent operations")
	baseRecoveryAssertFiles(t, h, wantFiles)
	if name != "unknown_kind_is_rollback_incomplete" {
		again := omnpkg.RecoverImports(context.Background(), base, ops)
		require.Empty(t, again.Errors)
		require.Empty(t, again.Failed)
		require.Empty(t, again.RolledBack)
		require.Empty(t, again.Finished)
		require.Equal(t, wantCalls, probe.calls, "W6 idempotence: no inverse repeated")
		baseRecoveryAssertFiles(t, h, wantFiles)
	}
}

func baseRecoveryAssertFiles(t *testing.T, h omnpkg.Host, want map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(h.Home(), "base-recovery-live"))
	require.NoError(t, err)
	got := map[string]string{}
	for _, entry := range entries {
		raw, err := os.ReadFile(baseRecoveryPath(h, entry.Name()))
		require.NoError(t, err)
		got[entry.Name()] = string(raw)
	}
	require.Equal(t, want, got, "all and only the spec-owned effects reversed; exact bytes retained/restored")
}
