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
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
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
	onNotice     func()            // optional hook run after each notice is recorded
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
	closeLoopAndStoreAtCleanup(t, nil, unified)
	return h, lifecycle, unified
}

func (h *a6RowsHarness) boot() {
	h.t.Helper()
	if err := h.bootCtx(context.Background()); err != nil {
		h.t.Fatalf("boot sweep (SteerBootRecovery.Run) returned an error: %v", err)
	}
}

// bootCtx runs one boot sweep and returns the sweep's own error to the caller.
func (h *a6RowsHarness) bootCtx(ctx context.Context) error {
	h.t.Helper()
	lifecycle := session.NewLifecycleStore(h.lifecycleDir)
	unified, err := session.NewUnifiedStore(h.unifiedDir)
	if err != nil {
		h.t.Fatalf("reopen UnifiedStore: %v", err)
	}
	closeLoopAndStoreAtCleanup(h.t, nil, unified)
	var classifier steer.RecordClassifier = NewSteerRecordClassifier(lifecycle, unified)
	if h.forceClass != nil {
		c := *h.forceClass
		c.real = classifier
		classifier = c
	}
	r := &SteerBootRecovery{
		Lifecycle: lifecycle, Sessions: unified,
		Inbox:      session.NewMessageInboxStore(h.inboxDir),
		Classifier: classifier,
		OperatorNotice: func(m string) {
			h.notices = append(h.notices, m)
			if h.onNotice != nil {
				h.onNotice()
			}
		},
	}
	return r.Run(ctx)
}

// a6RequireNoOtherNotice is the shared "no other notice" assertion (R5 round 4,
// same rule as A7): every notice an operator received must be one the test
// expects, i.e. name the session and carry every needle. Anything else, from
// any code path of the sweep (including its end-of-sweep tail), fails the test.
func a6RequireNoOtherNotice(t *testing.T, notices []string, id string, needles ...string) {
	t.Helper()
	for _, m := range notices {
		ok := strings.Contains(m, id)
		for _, needle := range needles {
			ok = ok && strings.Contains(m, needle)
		}
		if !ok {
			t.Errorf("unexpected notice that is not the expected refusal of %s (%q): %q (all: %q)", id, needles, m, notices)
		}
	}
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

// TestA6Rows2181_RefusalKindIsNoticedOnceAcrossTwoBoots is the CA (a) row: for
// each refusal kind named in the commit message, two boots give exactly one
// notice. The real classifier makes the session fall in the named class
// (fixtures follow the steer_classify_test.go rows 4/5/6/7/8).
func TestA6Rows2181_RefusalKindIsNoticedOnceAcrossTwoBoots(t *testing.T) {
	type kind struct {
		name  string
		build func(t *testing.T, h *a6RowsHarness, l *session.LifecycleStore, u *session.UnifiedStore) (id string, needles []string)
	}
	kinds := []kind{
		{name: "invalid_edge", build: func(t *testing.T, _ *a6RowsHarness, l *session.LifecycleStore, u *session.UnifiedStore) (string, []string) {
			return a6RowsInvalidEdge(t, l, u), []string{"classification invalid_edge"}
		}},
		{name: "legacy_delegate", build: func(t *testing.T, _ *a6RowsHarness, l *session.LifecycleStore, u *session.UnifiedStore) (string, []string) {
			steerer := newMetaSession(t, u, session.SessionTypeChat, "")
			child := newMetaSession(t, u, session.SessionTypeDelegate, steerer)
			// A delegate-typed record with no Origin and no SteeredBy: written before ADR-091.
			if err := l.Persist(&session.LifecycleRecord{
				SessionID: child, State: session.LifecycleRunning, Generation: 1,
				OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: "worker",
			}); err != nil {
				t.Fatalf("Persist: %v", err)
			}
			return child, []string{"classification legacy_delegate"}
		}},
		{name: "damaged_child_no_record", build: func(t *testing.T, _ *a6RowsHarness, _ *session.LifecycleStore, u *session.UnifiedStore) (string, []string) {
			steerer := newMetaSession(t, u, session.SessionTypeChat, "")
			// Meta names a parent, deliberately NO lifecycle record.
			return newMetaSession(t, u, session.SessionTypeDelegate, steerer), []string{"classification damaged_child"}
		}},
		{name: "damaged_child_edge_lost", build: func(t *testing.T, _ *a6RowsHarness, l *session.LifecycleStore, u *session.UnifiedStore) (string, []string) {
			steerer := newMetaSession(t, u, session.SessionTypeChat, "")
			child := newMetaSession(t, u, session.SessionTypeDelegate, steerer)
			if err := l.Persist(&session.LifecycleRecord{
				SessionID: child, State: session.LifecycleRunning, Generation: 1,
				OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: "worker",
				Origin: &session.Origin{Kind: session.OriginKindDelegate, CallID: "call-1"},
			}); err != nil {
				t.Fatalf("Persist: %v", err)
			}
			return child, []string{"classification damaged_child"}
		}},
		{name: "unreadable_class_returned_by_classifier", build: func(t *testing.T, h *a6RowsHarness, _ *session.LifecycleStore, u *session.UnifiedStore) (string, []string) {
			// The refused branch lists steer.ClassUnreadable. A classifier that
			// answers (unreadable, nil) must therefore be noticed once.
			id := newMetaSession(t, u, session.SessionTypeChat, "")
			h.forceClass = &a6RowsClassifier{id: id, class: steer.ClassUnreadable}
			return id, []string{"classification unreadable"}
		}},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			h, lifecycle, unified := newA6RowsHarness(t)
			id, needles := k.build(t, h, lifecycle, unified)
			h.boot()
			if got := h.count(id, needles...); got != 1 {
				t.Fatalf("BLOCKED: first boot gave %d %q notices for %s, want 1 (notices: %v)", got, needles, id, h.notices)
			}
			h.boot()
			if got := h.count(id, needles...); got != 1 {
				t.Errorf("%s: notices after two boots = %d, want 1 (one notice, then stop; notices: %v)", k.name, got, h.notices)
			}
			a6RequireNoOtherNotice(t, h.notices, id, needles...)
		})
	}
}

// TestA6Rows2181_UnreadableMarkerNoticesAgainAndWarns is CA (b), first path:
// after the first boot's notice, the saved marker becomes unreadable. The
// commit claims the notice then happens again and the fault is logged at Warn.
func TestA6Rows2181_UnreadableMarkerNoticesAgainAndWarns(t *testing.T) {
	h, lifecycle, unified := newA6RowsHarness(t)
	id := a6RowsInvalidEdge(t, lifecycle, unified)
	readWarn := captureLogFile(t, logger.WARN) // only WARN and above reach this log
	h.boot()
	if got := h.count(id, "classification invalid_edge"); got != 1 {
		t.Fatalf("BLOCKED: first boot gave %d notices, want 1 (notices: %v)", got, h.notices)
	}
	if strings.Contains(readWarn(), id) {
		t.Fatalf("BLOCKED: the healthy first boot already logged at WARN about %s:\n%s", id, readWarn())
	}
	marker := filepath.Join(lifecycle.Dir(), "boot-refusal-notices", id)
	if err := os.Chmod(marker, 0o000); err != nil {
		t.Fatalf("BLOCKED: no marker at %s to make unreadable (the notice was not saved as claimed): %v", marker, err)
	}
	t.Cleanup(func() { _ = os.Chmod(marker, 0o600) })
	if _, err := os.ReadFile(marker); err == nil {
		t.Fatalf("BLOCKED: marker still readable (running as root?)")
	}
	h.boot()
	if got := h.count(id, "classification invalid_edge"); got != 2 {
		t.Errorf("unreadable marker: notices after two boots = %d, want 2 (an unreadable marker means the notice happens again; notices: %v)", got, h.notices)
	}
	a6RequireNoOtherNotice(t, h.notices, id, "classification invalid_edge")
	if log := readWarn(); !strings.Contains(log, id) {
		t.Errorf("unreadable marker was not logged at WARN or above (no WARN-level line names %s):\n%q", id, log)
	}
}

// TestA6Rows2181_MarkerWriteFailureIsLoggedAndNoticeRepeatsNextBoot is CA (b),
// second path: the marker cannot be written (its folder is read-only). The
// commit claims the failure is logged at Warn (not dropped) and the notice
// repeats on the next boot.
func TestA6Rows2181_MarkerWriteFailureIsLoggedAndNoticeRepeatsNextBoot(t *testing.T) {
	h, lifecycle, unified := newA6RowsHarness(t)
	id := a6RowsInvalidEdge(t, lifecycle, unified)
	dir := filepath.Join(lifecycle.Dir(), "boot-refusal-notices")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	probe := filepath.Join(dir, "probe")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err == nil {
		t.Fatalf("BLOCKED: the marker folder is still writable (running as root?)")
	}
	readWarn := captureLogFile(t, logger.WARN)
	h.boot()
	if got := h.count(id, "classification invalid_edge"); got != 1 {
		t.Fatalf("BLOCKED: first boot gave %d notices, want 1 (notices: %v)", got, h.notices)
	}
	log1 := readWarn()
	if !strings.Contains(log1, id) {
		t.Errorf("the marker write failure was dropped: no WARN-or-above line names %s after the first boot:\n%q", id, log1)
	}
	h.boot()
	if got := h.count(id, "classification invalid_edge"); got != 2 {
		t.Errorf("marker not saved: notices after two boots = %d, want 2 (the notice repeats next boot; notices: %v)", got, h.notices)
	}
	a6RequireNoOtherNotice(t, h.notices, id, "classification invalid_edge")
}

// TestA6Rows2181_BootErrorAndExpectedNoticeTogetherWithNoUnrelatedNotice is the
// R5 O4 row: one boot in which Run RETURNS AN ERROR and the expected refusal
// notice is delivered together, and in which ANY other notice fails the test.
// Two invalid_edge sessions exist; the first notice cancels the boot's context,
// so the sweep returns context.Canceled at the next session (an error return
// after a notice, a path no other row exercises). Exactly one notice must
// exist, and it must be the invalid_edge refusal of one of the two sessions.
func TestA6Rows2181_BootErrorAndExpectedNoticeTogetherWithNoUnrelatedNotice(t *testing.T) {
	h, lifecycle, unified := newA6RowsHarness(t)
	idA := a6RowsInvalidEdge(t, lifecycle, unified)
	idB := a6RowsInvalidEdge(t, lifecycle, unified)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.onNotice = cancel
	err := h.bootCtx(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("BLOCKED: the boot sweep returned %v, want context.Canceled (the error half of the row)", err)
	}
	if len(h.notices) != 1 {
		t.Fatalf("want exactly 1 notice in the boot that returned an error, got %d: %v", len(h.notices), h.notices)
	}
	// Whole-line equality (R5 round 4, same pattern as A7 F3): the notice is
	// exactly the refusal line for one of the two sessions, no prefix, no suffix.
	lineA := "session " + idA + " refused at boot: classification invalid_edge"
	lineB := "session " + idB + " refused at boot: classification invalid_edge"
	n := h.notices[0]
	if n != lineA && n != lineB {
		t.Errorf("the one notice is not exactly %q or %q: %q", lineA, lineB, n)
	}
	// Phase 2 (R5 round 4): the cancelled boot returns before the sweep's
	// end-of-sweep tail, so a second, COMPLETED boot with no error must tell the
	// owner about the other session only, and nothing else (a late unrelated
	// notice from the tail fails here).
	if err := h.bootCtx(context.Background()); err != nil {
		t.Fatalf("BLOCKED: the completed second boot returned an error: %v", err)
	}
	got := append([]string(nil), h.notices...)
	sort.Strings(got)
	want := []string{lineA, lineB}
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("after the completed second boot want exactly the two lines %q (one per session, equal word for word) and none other, got %q", want, got)
	}
}
