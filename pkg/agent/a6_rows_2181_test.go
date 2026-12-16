// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// a6_rows_2181_test.go holds the per-kind and fault-path rows for epic #2181
// item A6 ("a session refused at boot is noticed once, not on every boot").
// Oracle: the Chief Architect ruling of 16 Dec 2026 06:45Z and the claims in
// the message of commit 01751293b, NOT the implementation's output:
//
//	(a) every refusal kind the commit names (invalid_edge, legacy delegate,
//	    damaged child, unreadable class): two boots, exactly one notice;
//	(b) an unreadable marker means the notice happens again; a marker that
//	    cannot be written is logged at WARN or above and the notice repeats on
//	    the next boot.
//
// A row that is RED is a finding, not a test defect: no production code was
// changed to write these (R2).
package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// a6RowsClassifier answers a fixed class (and error) for one session id and
// delegates every other id to the real classifier.
type a6RowsClassifier struct {
	real  steer.RecordClassifier
	id    string
	class steer.Class
}

func (c a6RowsClassifier) Classify(ctx context.Context, id string) (steer.Class, error) {
	if id == c.id {
		return c.class, nil
	}
	return c.real.Classify(ctx, id)
}

// a6RowsHarness holds the three store directories; every boot reopens the
// stores from them (nothing may live in memory between boots).
type a6RowsHarness struct {
	t            *testing.T
	lifecycleDir string
	unifiedDir   string
	inboxDir     string
	notices      []string
	forceClass   *a6RowsClassifier // optional stub for one id
}

func newA6RowsHarness(t *testing.T) (*a6RowsHarness, *session.LifecycleStore, *session.UnifiedStore) {
	t.Helper()
	h := &a6RowsHarness{
		t:            t,
		lifecycleDir: t.TempDir(),
		unifiedDir:   t.TempDir(),
		inboxDir:     filepath.Join(t.TempDir(), "session_messages"),
	}
	lifecycle := session.NewLifecycleStore(h.lifecycleDir)
	unified, err := session.NewUnifiedStore(h.unifiedDir)
	if err != nil {
		t.Fatalf("NewUnifiedStore: %v", err)
	}
	return h, lifecycle, unified
}

func (h *a6RowsHarness) boot() {
	h.t.Helper()
	lifecycle := session.NewLifecycleStore(h.lifecycleDir)
	unified, err := session.NewUnifiedStore(h.unifiedDir)
	if err != nil {
		h.t.Fatalf("reopen UnifiedStore: %v", err)
	}
	var classifier steer.RecordClassifier = NewSteerRecordClassifier(lifecycle, unified)
	if h.forceClass != nil {
		c := *h.forceClass
		c.real = classifier
		classifier = c
	}
	r := &SteerBootRecovery{
		Lifecycle: lifecycle, Sessions: unified,
		Inbox:          session.NewMessageInboxStore(h.inboxDir),
		Classifier:     classifier,
		OperatorNotice: func(m string) { h.notices = append(h.notices, m) },
	}
	_ = r.Run(context.Background())
}

// count is the number of notices that name the session and carry every needle.
func (h *a6RowsHarness) count(id string, needles ...string) int {
	n := 0
	for _, m := range h.notices {
		if !strings.Contains(m, id) {
			continue
		}
		all := true
		for _, needle := range needles {
			if !strings.Contains(m, needle) {
				all = false
			}
		}
		if all {
			n++
		}
	}
	return n
}

// a6RowsInvalidEdge builds the invalid_edge fixture (same shape as the
// existing TestHonest2181_A6_InvalidEdgeSessionIsNoticedOnceAcrossBoots).
func a6RowsInvalidEdge(t *testing.T, lifecycle *session.LifecycleStore, unified *session.UnifiedStore) string {
	t.Helper()
	steerer := newMetaSession(t, unified, session.SessionTypeChat, "")
	imposter := newMetaSession(t, unified, session.SessionTypeChat, "")
	child := newMetaSession(t, unified, session.SessionTypeDelegate, imposter)
	if err := lifecycle.Persist(&session.LifecycleRecord{
		SessionID: child, State: session.LifecycleFailed, FailedReason: "execution_error", Generation: 1,
		OwnerScopeKind: session.OwnerScopeParentSession, OwnerScopeID: steerer,
		WorkspaceID: "ws-1", AgentID: "worker",
		Origin:    &session.Origin{Kind: session.OriginKindDelegate, CallID: "call-1"},
		SteeredBy: &session.SteeredBy{SteeringSessionID: steerer, RootSessionID: steerer},
	}); err != nil {
		t.Fatalf("Persist: %v", err)
	}
	return child
}

// TestA6Rows2181_UnreadableLifecycleRecordIsNoticedOnceAcrossTwoBoots is the
// "unreadable" kind with a genuinely unreadable lifecycle record (file mode
// 000), the way the production classifier meets it. The commit message lists
// "unreadable class" among the kinds noticed once.
func TestA6Rows2181_UnreadableLifecycleRecordIsNoticedOnceAcrossTwoBoots(t *testing.T) {
	h, lifecycle, unified := newA6RowsHarness(t)
	id := newMetaSession(t, unified, session.SessionTypeDelegate, "")
	if err := lifecycle.Persist(&session.LifecycleRecord{
		SessionID: id, State: session.LifecycleRunning, Generation: 1,
		OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: "worker",
	}); err != nil {
		t.Fatalf("Persist: %v", err)
	}
	path := filepath.Join(lifecycle.Dir(), id+".jsonl")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if _, err := os.ReadFile(path); err == nil {
		t.Fatalf("BLOCKED: record file still readable (running as root?): the fixture cannot make the record unreadable")
	}
	h.boot()
	if got := h.count(id, "refused at boot"); got != 1 {
		t.Fatalf("BLOCKED: first boot gave %d refusal notices for the unreadable record, want 1 (notices: %v)", got, h.notices)
	}
	h.boot()
	if got := h.count(id, "refused at boot"); got != 1 {
		t.Errorf("unreadable record: notices after two boots = %d, want 1 (one notice, then stop; notices: %v)", got, h.notices)
	}
}
