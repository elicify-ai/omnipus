package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const b8ProbeType = "b8-future-widget"

// A deliberately unknown product kind at the documented ItemKind boundary.
// The planner, phase loop, journal, recovery and person-undo engine stay real.
// This fake does not stand in for the agent, skill or workspace stores.
func init() { omnpkg.RegisterKind(newB8ProbeKind()) }

type b8ProbeKind struct{ *gwLoopKind }

func newB8ProbeKind() *b8ProbeKind {
	base := newGWLoopKind(10)
	base.info = omnpkg.KindInfo{Type: b8ProbeType, Schema: 1, Prefix: "omnipus/b8-probe/", MaxFileBytes: 1024, Order: 950, WritePhase: 10, PublishPhase: 10, LabelOne: "test widget", LabelMany: "test widgets"}
	return &b8ProbeKind{gwLoopKind: base}
}

var b8ProbeLock sync.Mutex

func b8ProbePath(home, target string) string { return filepath.Join(home, "b8-probe", target) }
func b8ProbePart(target string) string       { return b8ProbeType + ":" + target + "/record" }

func (k *b8ProbeKind) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, _ bool) (omnpkg.KindPlan, error) {
	var kp omnpkg.KindPlan
	for _, el := range els {
		action := h.Run().Mode
		if action == "" || action == "new" {
			action = "add"
		}
		ref := b8ProbeType + ":" + el.SourceID
		kp.Items = append(kp.Items, omnpkg.JournalItem{Ref: ref, Kind: b8ProbeType, Target: el.SourceID, Action: action, State: omnpkg.ItemStatePlanned, TargetRevision: sha256hex([]byte("before")), Phase: 10})
		kp.Rows = append(kp.Rows, omnpkg.ItemRow{Ref: ref, Kind: b8ProbeType, SourceID: el.SourceID, Name: el.Name, Action: action, TargetID: el.SourceID, TargetName: el.Name})
	}
	return kp, nil
}

func (k *b8ProbeKind) Write(_ context.Context, h omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	b8ProbeLock.Lock()
	defer b8ProbeLock.Unlock()
	path := b8ProbePath(h.Home(), it.Target)
	before, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	it.Before = "b8-probe-before-" + it.Target
	w, err := h.Run().Private.Create(it.Before)
	if err != nil {
		return err
	}
	_, writeErr := w.Write(before)
	closeErr := w.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if err := h.Checkpoint(it); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte("imported"), 0o600); err != nil {
		return err
	}
	it.WrittenFingerprint = sha256hex([]byte("imported"))
	it.State = omnpkg.ItemStateWritten
	return h.Checkpoint(it)
}

func (*b8ProbeKind) Publish(context.Context, omnpkg.Host, *omnpkg.JournalItem) error { return nil }

// not-wire-format: durable observations made by the test kind, not HTTP data.
type b8ProbeObservation struct {
	Target       string           `json:"Target"`
	Policy       string           `json:"Policy"`
	JournalState string           `json:"JournalState"`
	Approved     omnpkg.UndoParts `json:"Approved"`
	Marks        omnpkg.UndoMarks `json:"Marks"`
	GuardPresent bool             `json:"GuardPresent"`
}

func (*b8ProbeKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	b8ProbeLock.Lock()
	defer b8ProbeLock.Unlock()
	dir := filepath.Join(h.Home(), "backups", ".staging", it.Identity)
	// Identity carries the synthetic staging ID only in recovery fixtures.
	// For apply fixtures the actual private file is sufficient; an observation
	// file is never treated as proof the production loop wrote a target.
	if it.Identity != "" {
		j, err := omnpkg.ReadJournal(dir)
		if err != nil {
			return err
		}
		obs := b8ProbeObservation{Target: it.Target, Policy: h.Run().UndoPolicy, JournalState: string(j.State), Marks: j.UndoMarks, GuardPresent: h.Run().Guard != nil}
		for _, saved := range j.Items {
			if saved.Ref == it.Ref {
				obs.Approved = saved.Approved
			}
		}
		log, err := os.OpenFile(filepath.Join(h.Home(), "b8-probe", "observed-"+it.Target), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		writeErr := json.NewEncoder(log).Encode(obs)
		if err := errors.Join(writeErr, log.Close()); err != nil {
			return err
		}
	}
	if raw, err := os.ReadFile(filepath.Join(h.Home(), "b8-probe", "pause")); err == nil && string(raw) == it.Target {
		return errors.New("b8 test: inverse interrupted before mutation")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	r, err := h.Run().Private.Open(it.Before)
	if err != nil {
		return err
	}
	before, readErr := io.ReadAll(r)
	closeErr := r.Close()
	if joinedErr := errors.Join(readErr, closeErr); joinedErr != nil {
		return joinedErr
	}
	live, err := os.ReadFile(b8ProbePath(h.Home(), it.Target))
	if err != nil {
		return err
	}
	if guard := h.Run().Guard; guard != nil {
		part := b8ProbePart(it.Target)
		if err := omnpkg.CheckUndoParts(guard.Approved, guard.Marks, omnpkg.UndoParts{part: sha256hex(live)}, nil); err != nil {
			return err
		}
		if err := guard.Mark(map[string]string{part: sha256hex(before)}); err != nil {
			return err
		}
	}
	return os.WriteFile(b8ProbePath(h.Home(), it.Target), before, 0o600)
}

func (*b8ProbeKind) Present(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	raw, err := os.ReadFile(b8ProbePath(h.Home(), it.Target))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(h.Home(), "b8-probe", "present-"+it.Target), []byte(it.Action), 0o600); err != nil {
		return false, err
	}
	if it.Action == "merge" && it.State == omnpkg.ItemStateUnchanged {
		return true, nil
	}
	if it.State != omnpkg.ItemStateWritten && it.State != omnpkg.ItemStatePublished {
		return false, nil
	}
	return sha256hex(raw) == it.WrittenFingerprint, nil
}

func (*b8ProbeKind) Changed(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	raw, err := os.ReadFile(b8ProbePath(h.Home(), it.Target))
	if err != nil {
		return false, "", nil, err
	}
	parts := omnpkg.UndoParts{b8ProbePart(it.Target): sha256hex(raw)}
	return sha256hex(raw) != it.WrittenFingerprint, "changed_since_import", parts, nil
}

// b8SeedProbeJournal is only durable INPUT to the real gateway recovery.
// It does not fake a completed Apply or claim store-return ownership.
func b8SeedProbeJournal(t *testing.T, api *restAPI, state omnpkg.JournalState, policy string, completed int) (string, omnpkg.JournalFile) {
	t.Helper()
	const id = "b8-probe-recovery"
	dir := filepath.Join(api.homePath, "backups", ".staging", id)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "private"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(api.homePath, "b8-probe"), 0o700))
	j := omnpkg.JournalFile{Version: 2, StagingID: id, Mode: "replace", State: state, UndoPolicy: policy, UndoMarks: omnpkg.UndoMarks{}}
	for i := 0; i < 3; i++ {
		target := fmt.Sprintf("w%d", i)
		it := omnpkg.JournalItem{Ref: b8ProbeType + ":" + target, Kind: b8ProbeType, Target: target, Identity: id, Action: "replace", State: omnpkg.ItemStateWritten, Before: "b8-probe-before-" + target, WrittenFingerprint: sha256hex([]byte("imported")), Phase: 10}
		if policy == "person" {
			it.Approved = omnpkg.UndoParts{b8ProbePart(target): sha256hex([]byte("imported"))}
		}
		body := "imported"
		if i >= 3-completed {
			it.State = omnpkg.ItemStateUndone
			body = "before"
			if policy == "person" {
				j.UndoMarks[b8ProbePart(target)] = []string{sha256hex([]byte("before"))}
			}
		}
		require.NoError(t, os.WriteFile(b8ProbePath(api.homePath, target), []byte(body), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "private", it.Before), []byte("before"), 0o600))
		j.Items = append(j.Items, it)
	}
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	return dir, j
}
