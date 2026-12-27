//go:build !windows

package agent

// Issue #1979: the notice about a helper's copy stays exempt from the limit of
// 10 messages a minute when the boot pass sends it again after a restart. With
// the helper's 10 used up in the new process, the notice still arrives, once,
// whether the copy was kept or removed.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestNoticeLimit1979_SentAgainAfterARestartWithTheMinuteUsedUp(t *testing.T) {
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
			r.release()
			notice1979ParentInput(t, r) // the helper's run has ended
			notice := notice1979Text(t, r.al, r.parent, r.child)
			if !strings.Contains(notice, words) {
				t.Fatalf("setup: the notice %q does not say %q", notice, words)
			}

			home := r.al.GetConfig().Agents.Defaults.Home
			restart := rerRestartLoop(t, home)
			epochs := session.NewBootEpochStore(filepath.Join(home, "boot_epoch"))
			if _, err := epochs.Mint(); err != nil {
				t.Fatalf("restart: boot epoch: %v", err)
			}
			restart.SetBootEpochStore(epochs)
			// As when the gateway stopped before the notice was saved.
			inbox := session.NewMessageInboxStore(t.TempDir())
			restart.SetSessionMessagingStores(inbox, restart.GetSessionLifecycleStore())

			first := time.Now()
			for i := 1; i <= 10; i++ {
				message := limit1979Progress(t, r, fmt.Sprintf("limit1979-later-%02d", i))
				if _, err := inbox.Append(r.parent, message); err != nil {
					t.Fatalf("setup: message %d of the helper after the restart: %v", i, err)
				}
			}
			if _, err := inbox.Append(r.parent, limit1979Progress(t, r, "limit1979-later-11")); !errors.Is(err, session.ErrInboxRateLimited) {
				t.Fatalf("setup: an 11th message of the helper within the minute: %v, want %v", err, session.ErrInboxRateLimited)
			}

			var mu sync.Mutex
			var told []string
			recovery := &SteerBootRecovery{
				Lifecycle: restart.GetSessionLifecycleStore(), Sessions: restart.GetSessionStore(),
				Inbox: inbox, BootEpoch: epochs,
				Classifier: NewSteerRecordClassifier(restart.GetSessionLifecycleStore(), restart.GetSessionStore()),
				Deliverer:  restart.getUpwardDeliverer(),
				OperatorNotice: func(message string) {
					mu.Lock()
					defer mu.Unlock()
					told = append(told, message)
				},
			}
			done := make(chan error, 1)
			go func() { done <- recovery.Run(context.Background()) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("restart: boot recovery: %v", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("restart: boot recovery did not return within 30 s")
			}

			noticeID := isolationNoticeID(r.child.id, r.child.generation)
			named := notice1979Carriers(t, restart, r.parent, r.child, words)
			if since := time.Since(first); since >= time.Minute {
				t.Fatalf("setup: the boot pass took %s, longer than the minute the 10 messages count in", since)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(named, []string{noticeID}) {
				t.Fatalf("after the restart the parent's saved messages that say %q: %q, want exactly %q; reported to the operator: %q", words, named, noticeID, told)
			}
			if again := notice1979Text(t, restart, r.parent, r.child); again != notice {
				t.Errorf("the notice sent after the restart = %q, want the same %q", again, notice)
			}
		})
	}
}
