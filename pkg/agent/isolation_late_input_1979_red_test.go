//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 and refusal C-3 (#1979),
// input that arrives when the helper's clean copy is being or has been removed.
//
//   - A person's message to a helper whose copy is marked for removal is
//     answered with the C-3 line on each branch of the helper's input path: a
//     helper running in Omnipus and a helper running an external program.
//     Nothing is queued or stored, and the program is not interrupted.
//   - A result of the helper's own sub-helper that arrives after the copy is
//     removed, fully or partly, is saved once: no new round starts, the
//     generation does not change, the removed folder is not created again and
//     nothing runs in what is left of it.
//
// The person cases set the removal mark while the helper is still running. The
// input path has no stop between its check of the running helper and the queue,
// so this stands for a message that passed that check just before the mark.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// isoInput1979Refused marks childID's copy as being removed, sends msg as a
// person's message to that helper and checks what the person reads and that
// nothing is queued or stored.
func isoInput1979Refused(t *testing.T, al *AgentLoop, childID string, msg bus.InboundMessage) {
	t.Helper()
	if got := al.steering.markCopyRemoval(childID, "done"); got != copyRemovalMarked {
		t.Fatalf("setup: the removal mark was not set (decision %d)", got)
	}
	defer al.steering.clearCopyRemoval(childID)
	if got := isoMark1979Chat(al, childID, msg)(); !got.refused || got.text != isoMark1979C3 {
		t.Errorf("refused = %v; the person reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, isoMark1979C3)
	}
	if held, queued := al.steering.finishingPending(childID), al.steering.lenScope(childID); held || queued != 0 {
		t.Errorf("the message is queued for the helper (held for the finishing run: %v, in the queue: %d); want nothing queued",
			held, queued)
	}
	entries, err := al.ResolveSessionStore(childID).ReadTranscript(childID)
	if err != nil {
		t.Fatalf("read the helper's conversation: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Content, isoMark1979Message) {
			t.Errorf("the refused message is stored in the helper's conversation (entry %s)", e.ID)
		}
	}
}

func TestIsolationPersonMessageOnEachHelperBranchReadsTheRemovalLine(t *testing.T) {
	t.Run("a helper running in Omnipus", func(t *testing.T) {
		f := newIsoLate1979(t)
		isoInput1979Refused(t, f.al, f.childID, isoMark1979Person(f.childID))
		f.provider.free()
		if !w1hWaitFor(t, isoLate1979Wait, "the helper's run ends", func() bool {
			return f.record(t).Terminal() && !isoHeld1979WindowOpen(f.al, f.childID)
		}) {
			t.Errorf("the helper's run did not end: %+v", f.record(t))
		}
	})

	// What this row proves: the line a person reads once the removal mark is
	// set, not how often a person meets it. On this branch the check that the
	// program is still running comes first and, when it is not, refuses as
	// having no live conversation before anything is queued. The C-3 line here
	// is a safety net for the short window between that check and the queueing;
	// the mark set while the program runs stands for that window.
	t.Run("a helper running an external program", func(t *testing.T) {
		f := newExtLockFixture(t)
		wireSteerCompletionDeps(t, f.al)
		hold, inProgram, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
		var holdOnce, inOnce sync.Once
		end := func() { holdOnce.Do(func() { close(hold) }) }
		t.Cleanup(end) // runs before the loop closes
		efInstallDriver(t, "claude-code", func(ctx context.Context, _ string) {
			inOnce.Do(func() { close(inProgram) })
			select {
			case <-ctx.Done():
				select {
				case cancelled <- struct{}{}:
				default:
				}
			case <-hold:
			}
		})
		agentID := f.agentForCLI("claude-code")
		res := f.launch(t, agentID, true)
		if dr := f.dispatch(t, res.SessionID, res.Generation); dr.State != steer.DispatchRunning {
			t.Fatalf("setup: Dispatch state = %q, want running", dr.State)
		}
		select {
		case <-inProgram:
		case <-time.After(30 * time.Second):
			t.Fatal("setup: the external program never started")
		}
		msg := isoMark1979Person(res.SessionID)
		msg.Metadata = map[string]string{"agent_id": agentID, "workspace_id": extLockWSID}
		isoInput1979Refused(t, f.al, res.SessionID, msg)
		select {
		case <-cancelled:
			t.Error("the refused message interrupted the running program")
		case <-time.After(500 * time.Millisecond):
		}
		end()
		efWait(t, "the program's final end", 40*time.Second, func() bool {
			return f.record(t, res.SessionID).Terminal()
		})
	})
}

// isoInput1979Result is the sub-helper's result text.
const isoInput1979Result = "sub-helper result 1979"

// isoInput1979Folder lists what is left of the copy, nil when the folder is gone.
func isoInput1979Folder(t *testing.T, dir string) []string {
	t.Helper()
	var left []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		left = append(left, fmt.Sprintf("%s %s %d %d",
			strings.TrimPrefix(path, dir), info.Mode(), info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if errors.Is(err, os.ErrNotExist) && len(left) == 0 {
		return nil
	}
	if err != nil {
		t.Fatalf("list the helper's copy folder: %v", err)
	}
	return left
}

// isoInput1979SavedOnce checks that the helper's chat, as a person sees it, has
// one row with the result, and that its input is saved once: waiting, or placed
// in its history. The waiting input is private and not a row of that chat.
func isoInput1979SavedOnce(t *testing.T, al *AgentLoop, childID, when string) {
	t.Helper()
	store := al.GetSessionStore()
	pending, err := store.PendingChatInputs(context.Background(), childID)
	if err != nil {
		t.Fatalf("%s: read the waiting inputs: %v", when, err)
	}
	view, err := store.ReadTranscriptView(childID)
	if err != nil {
		t.Fatalf("%s: read the helper's chat: %v", when, err)
	}
	var rows []string
	waiting, placed := 0, 0
	for _, e := range view.Entries {
		if strings.Contains(e.Content, isoInput1979Result) {
			rows = append(rows, e.ID)
		}
	}
	for _, e := range pending {
		if strings.Contains(e.Content, isoInput1979Result) {
			waiting++
		}
	}
	for _, m := range al.ResolveSessionStore(childID).GetHistory(childID) {
		placed += strings.Count(m.Content, isoInput1979Result)
	}
	if len(rows) != 1 || waiting+placed != 1 {
		t.Errorf("%s: chat rows with the result = %q, inputs waiting = %d, placed in history = %d; "+
			"want one row and one input", when, rows, waiting, placed)
	}
}

// isoInput1979HandWakes gives every published wake of childID to the entry the
// session worker uses, as the running loop does, and returns how many.
func isoInput1979HandWakes(t *testing.T, h *isoHeld1979Removed) (handed int) {
	t.Helper()
	for len(h.al.bus.InboundChan()) > 0 {
		msg := <-h.al.bus.InboundChan()
		if msg.AsyncTranscriptSessionID != h.childID {
			continue
		}
		handed++
		done := make(chan error, 1)
		go func() {
			_, _, err := h.al.processMessage(context.Background(), msg)
			done <- err
		}()
		select {
		case err := <-done:
			t.Logf("the wake handler returned: %v", err)
		case <-time.After(10 * time.Second):
			t.Log("the wake handler waits for the held hand-back")
			h.release()
			select {
			case err := <-done:
				t.Logf("the wake handler returned: %v", err)
			case <-time.After(isoLate1979Wait):
				t.Fatal("the wake handler did not return")
			}
		}
	}
	return handed
}

// isoInput1979SubResult delivers a sub-helper's result through WakeSession after
// the helper's copy is removed, fully or partly. closed delivers it after the
// finishing run closed, otherwise while the final hand-back is held.
func isoInput1979SubResult(t *testing.T, partly, closed bool) {
	t.Helper()
	h := isoHeld1979Hold(t, partly)
	if closed {
		h.release()
		if !w1hWaitFor(t, isoLate1979Wait, "the hand-back is delivered and the finishing run closes", func() bool {
			results, _ := h.told(t)
			return len(results) > 0 && !isoHeld1979WindowOpen(h.al, h.childID)
		}) {
			t.Fatalf("setup: the finishing run did not end: %+v", h.record(t))
		}
	}
	left := isoInput1979Folder(t, h.copyDir)
	if partly == (left == nil) {
		t.Fatalf("setup: the copy folder holds %q", left)
	}

	const messageID = "sub-helper-1979-late"
	msg := isoHeld1979SubMessage(t, messageID)
	if appended, err := h.al.GetMessageInboxStore().Append(h.childID, msg); err != nil || !appended.Accepted {
		t.Fatalf("setup: store the result in the helper's inbox: %+v, %v", appended, err)
	}
	res, err := h.al.WakeSession(context.Background(), h.childID, "finished", messageID, deliverySummary(msg))
	t.Logf("WakeSession: outcome=%v disposition=%q err=%v", res.Outcome, res.Disposition, err)
	handed := isoInput1979HandWakes(t, h)
	if res.Disposition == "published_idle_wake" && handed == 0 {
		t.Fatal("setup: the published wake was not found, so nothing was tried")
	}
	isoHeld1979NothingFollows(t, h.isoLate1979)
	isoInput1979SavedOnce(t, h.al, h.childID, "after the wake was handled")

	h.deliveredOnce(t)
	isoInput1979SavedOnce(t, h.al, h.childID, "after the hand-back")
	if after := isoInput1979Folder(t, h.copyDir); !slices.Equal(after, left) {
		t.Errorf("the copy folder changed: it holds %q, before the result %q", after, left)
	}
}

func TestIsolationSubHelperResultAfterTheRemovalIsSavedOnce(t *testing.T) {
	t.Run("copy removed, hand-back held", func(t *testing.T) { isoInput1979SubResult(t, false, false) })
	t.Run("copy removed, finishing run closed", func(t *testing.T) { isoInput1979SubResult(t, false, true) })
	t.Run("copy partly removed, hand-back held", func(t *testing.T) { isoInput1979SubResult(t, true, false) })
	t.Run("copy partly removed, finishing run closed", func(t *testing.T) { isoInput1979SubResult(t, true, true) })
}
