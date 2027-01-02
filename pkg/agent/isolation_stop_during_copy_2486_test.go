// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #2486 / #1979: the second of the two fixed stop-during-creation texts.
// docs/internal/specs/delegation-isolated-workspace-spec.md, "A Stop that
// lands while the copy is being created" and FR-030: when the unfinished copy
// stays (here: the clean-up fails), the notice names the folder that remains
// and claims no clean state. The first text is covered by
// TestIsolationAdmission1979_StopCancelsACopyStepThatHangs.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestIsolationStopDuringCopy2486_CopyThatStaysIsNamed(t *testing.T) {
	f := newIso1979Fixture(t)
	wireSteerCompletionDeps(t, f.al)
	wakes := observeU1ParentNoticeWakes(t, f.al, f.steerer)

	type made struct {
		dir, commit string
		err         error
	}
	entered := make(chan made, 1)
	isolationCreateCopy = func(ctx context.Context, repoDir, copyDir, branch, base string) error {
		m := made{dir: copyDir}
		m.commit, m.err = stop2486UnfinishedCopy(ctx, repoDir, copyDir, branch, base)
		entered <- m
		if m.err != nil {
			return m.err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	t.Cleanup(func() { isolationCreateCopy = gitevidence.CreateChildCopy })

	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	type reply struct {
		result steer.DispatchResult
		err    error
	}
	dispatched := make(chan reply, 1)
	go func() {
		dr, dErr := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
		dispatched <- reply{dr, dErr}
	}()
	var copied made
	select {
	case copied = <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("the copy step never started")
	}
	if copied.err != nil || copied.dir != copyDir {
		t.Fatalf("setup: unfinished copy at %q, %v; want %q", copied.dir, copied.err, copyDir)
	}
	if _, stopErr := NewSteerCanceller(f.al.GetSessionLifecycleStore()).StopTurns(context.Background(), res.SessionID, w1hOwner("iso-2486-owner"), false, f.al.SteerGenerationCancel); stopErr != nil {
		t.Fatalf("StopTurns: %v", stopErr)
	}
	select {
	case got := <-dispatched:
		if got.err != nil || got.result.State != steer.DispatchRunning {
			t.Errorf("Dispatch = %+v, %v; want an admitted first copy to answer running", got.result, got.err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the admitted first copy never answered")
	}
	starts2486WaitLegacyRuns(t, f.al)
	if !w1hWaitFor(t, 10*time.Second, "stopped", func() bool {
		return f.record(t, res.SessionID).State == session.LifecycleStopped
	}) {
		t.Fatalf("state = %s, want stopped", f.record(t, res.SessionID).State)
	}

	// The spec's second fixed text, with the folder that stays.
	want := "The helper was stopped while its isolated copy was being created; part of the copy remains at " + copyDir + "."
	rec := f.record(t, res.SessionID)
	if rec.Isolation == nil || rec.Isolation.Bound() {
		t.Fatalf("isolation = %+v, want an unbound request", rec.Isolation)
	}
	if rec.Isolation.AdmissionOutcome != want {
		t.Errorf("AdmissionOutcome = %q\nwant %q", rec.Isolation.AdmissionOutcome, want) // assert:outcome
	}

	// A reader learns the text through the parent's status of the helper.
	status := delegateToolFor(t, f.al).Execute(
		tools.WithTranscriptSessionID(context.Background(), f.steerer),
		map[string]any{"action": "status", "session_id": res.SessionID})
	if status.IsError || !strings.HasPrefix(status.ForLLM, "stopped") || !strings.Contains(status.ForLLM, "; "+want) {
		t.Errorf("status (error=%t) = %q\nwant a stopped helper with %q", status.IsError, status.ForLLM, want) // assert:status
	}

	if info, statErr := os.Lstat(copyDir); statErr != nil || !info.IsDir() {
		t.Errorf("the copy folder must stay where the notice says: %v", statErr) // assert:folder
	} else if head := iso1979Git(t, copyDir, "rev-parse", "HEAD"); head != copied.commit {
		t.Errorf("copy HEAD = %s, want its own commit %s", head, copied.commit)
	}
	iso1979SlotFree(t, f, res.SessionID)
	if n, q := f.al.steerAdmission().activeCount(), f.al.steerAdmission().queueLen(); n != 0 || q != 0 {
		t.Errorf("places taken = %d, queued = %d; want 0 and 0", n, q)
	}
	if turns := f.provider.seen(); len(turns) != 0 {
		t.Errorf("the helper reached the model %d times, want never", len(turns))
	}
	starts2486CheckQuietStop(t, f.al, f.steerer, res.SessionID, wakes)
}

// stop2486UnfinishedCopy makes a real copy that carries a commit of its own
// and then makes its clean-up fail: the copies folder becomes a link to the
// same folder, and the real clean-up never removes through a link. This needs
// no permission change, so it behaves the same for root. It returns errors
// instead of failing the test because it runs off the test goroutine.
func stop2486UnfinishedCopy(ctx context.Context, repoDir, copyDir, branch, base string) (string, error) {
	if err := gitevidence.CreateChildCopy(ctx, repoDir, copyDir, branch, base); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(copyDir, "own.txt"), []byte("own work\n"), 0o600); err != nil {
		return "", err
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "own work"}} {
		if out, err := iso1979GitErr(copyDir, args...); err != nil {
			return "", fmt.Errorf("git %v: %w: %s", args, err, out)
		}
	}
	head, err := iso1979GitErr(copyDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(head)
	if commit == base {
		return "", errors.New("the copy has no commit of its own")
	}
	// probe:cleanup-fault-begin
	copies := filepath.Dir(copyDir)
	if err := os.Rename(copies, copies+".real"); err != nil {
		return "", err
	}
	if err := os.Symlink(copies+".real", copies); err != nil {
		return "", err
	}
	// probe:cleanup-fault-end
	return commit, nil
}
