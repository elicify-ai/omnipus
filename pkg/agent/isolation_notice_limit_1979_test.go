//go:build !windows

package agent

// Issue #1979: a helper may send its parent 10 messages a minute. The notice
// about its copy is exempt from that limit, and only that notice. With the 10
// used up, the notice still reaches the parent, once per copy, whether the copy
// is kept or removed.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// limit1979Progress is a progress report of the helper's current round.
func limit1979Progress(t *testing.T, r *notice1979Rig, id string) generated.SessionMessage {
	t.Helper()
	generation := r.child.generation
	var message generated.SessionMessage
	if err := message.FromSessionMessageProgress(generated.SessionMessageProgress{
		MessageId: id, SessionId: r.child.id, ParentSessionId: &r.parent, CreatedAt: time.Now().UTC(), Depth: 1,
		Direction: "child_to_parent", Generation: &generation, Kind: "progress", Text: "one more step",
		SenderIdentity: r.agentID, UntrustedOrigin: true,
	}); err != nil {
		t.Fatalf("setup: progress report %s: %v", id, err)
	}
	return message
}

// limit1979Error is an ordinary, non-fatal error message of the helper.
func limit1979Error(t *testing.T, r *notice1979Rig, id string) generated.SessionMessage {
	t.Helper()
	var message generated.SessionMessage
	if err := message.FromSessionMessageError(generated.SessionMessageError{
		MessageId: id, SessionId: r.child.id, CreatedAt: time.Now().UTC(), Depth: 1,
		SenderIdentity: r.agentID, Direction: generated.SessionMessageErrorDirectionChildToParent,
		Fatal: false, Text: "the build step failed",
	}); err != nil {
		t.Fatalf("setup: error message %s: %v", id, err)
	}
	return message
}

func TestNoticeLimit1979_ArrivesOnceAfterTheHelperUsedUpItsMessages(t *testing.T) {
	for _, c := range []struct {
		name string
		kept bool // the helper changed its copy, so the copy stays
	}{
		{"kept copy", true},
		{"removed copy", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newNotice1979Rig(t, false, nil)
			if c.kept {
				efCommitInCopy(t, r.copyDir)
			}
			// Words only the notice about this copy says.
			words := r.copyDir
			if !c.kept {
				words = "left work/proj unchanged, so its isolated copy was removed."
			}
			inbox := r.al.GetMessageInboxStore()

			first := time.Now()
			for i := 1; i <= 10; i++ {
				notice1979Progress(t, r, fmt.Sprintf("limit1979-%02d", i), fmt.Sprintf("step %d done", i))
			}
			if _, err := inbox.Append(r.parent, limit1979Progress(t, r, "limit1979-11")); !errors.Is(err, session.ErrInboxRateLimited) {
				t.Fatalf("setup: an 11th message of the helper within the minute: %v, want %v", err, session.ErrInboxRateLimited)
			}

			r.release()
			input := notice1979ParentInput(t, r)
			if _, err := os.Lstat(r.copyDir); (err == nil) != c.kept {
				t.Fatalf("setup: copy folder present = %v (%v), want %v", err == nil, err, c.kept)
			}

			noticeID := isolationNoticeID(r.child.id, r.child.generation)
			named := notice1979Carriers(t, r.al, r.parent, r.child, words)

			// What follows only means something while the minute is not over.
			for _, probe := range []struct {
				what    string
				message generated.SessionMessage
			}{
				{"a progress report", limit1979Progress(t, r, "limit1979-12")},
				{"an ordinary error message", limit1979Error(t, r, "limit1979-13")},
			} {
				if _, err := inbox.Append(r.parent, probe.message); !errors.Is(err, session.ErrInboxRateLimited) {
					t.Errorf("%s of the helper after the notice: %v, want %v (only the notice about the copy is exempt)",
						probe.what, err, session.ErrInboxRateLimited)
				}
			}
			if since := time.Since(first); since >= time.Minute {
				t.Fatalf("setup: the run end took %s, longer than the minute the 10 messages count in", since)
			}

			if !slices.Equal(named, []string{noticeID}) {
				t.Fatalf("the parent's saved messages that say %q: %q, want exactly %q: the 10 messages the helper used up must not stop the notice about its copy", words, named, noticeID)
			}
			var notice string
			for _, message := range parentInbox1979(t, r.al, r.parent, r.child.id) {
				if messageIDOf(message) == noticeID {
					v, err := message.AsSessionMessageError()
					if err != nil {
						t.Fatalf("setup: read the notice %s: %v", noticeID, err)
					}
					notice = v.Text
				}
			}
			if n := strings.Count(input, notice); notice == "" || n != 1 {
				t.Errorf("the parent's next input carries the notice %d times, want 1; notice %q; input:\n%s", n, notice, input)
			}

			// Sending it again, as a repeated delivery does, adds nothing.
			rec := wake1979Record(t, r.al, r.child.id)
			if err := deliverIsolationNotice(context.Background(), r.al.getUpwardDeliverer(), rec, notice); err != nil {
				t.Errorf("sending the notice about the copy again: %v", err)
			}
			if again := notice1979Carriers(t, r.al, r.parent, r.child, words); !slices.Equal(again, []string{noticeID}) {
				t.Errorf("after the notice was sent again, the messages that say %q are %q, want exactly %q", words, again, noticeID)
			}
		})
	}
}
