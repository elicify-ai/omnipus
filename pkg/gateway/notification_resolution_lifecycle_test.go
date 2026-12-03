// notification_resolution_lifecycle_test.go — brief-15 test T3 (gate round-1
// finding F3, spec test row T-25): "handled anywhere = resolved everywhere".
// A pending approval or question is created through the REAL registry/sink
// (the approval registry and its listener, the ask-user registry with the
// real gateway card sink), driven to a terminal state through its REAL
// resolution cause — approve, deny, timeout, Stop; answer, cancel — and the
// SAME stored centre entry must become read and resolved, with the resolved
// notification frame reaching the recipient's own connection. A request
// finished after its entry was deleted must not resurrect it.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §6 resolve triggers: S-10/S-12/S-13 — an approval's or question's entry
//     resolves when the request reaches any terminal state; a resolved entry
//     is read (§7.1: resolved_at_ms set, read true) and its changed frame
//     goes to the recipient's connections (§8.2 step 7).
//   - §8.1: the producers own both halves — the pending entry
//     (broadcastToolApprovalRequired → notifyApprovalRequested; the card sink
//     → notifyQuestionCard) and the resolution
//     (broadcastToolApprovalResolved → resolveApprovalNotification;
//     notifyQuestionCard on any terminal status).
//   - §8.4/§8.5: resolution mutates the stored entry; nothing recreates a
//     deleted one.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// t3EntryByKey reads the recipient's stored entry for one coalesce key.
func t3EntryByKey(t *testing.T, store *notifications.Store, user, kind, key string) (notifications.Notification, bool) {
	t.Helper()
	for _, e := range producersEntryFor(t, store, user) {
		if e.Type == kind && e.CoalesceKey == key {
			return e, true
		}
	}
	return notifications.Notification{}, false
}

// t3DrainNotificationFrames reads everything the connection buffered and
// splits the centre frames from anything else.
func t3DrainNotificationFrames(t *testing.T, f *stopHelperApprovalFixture) ([]generated.NotificationCreatedFrame, []generated.NotificationChangedFrame) {
	t.Helper()
	var created []generated.NotificationCreatedFrame
	var changed []generated.NotificationChangedFrame
	for {
		select {
		case raw := <-f.wc.sendCh:
			var head struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(raw, &head), "every frame carries its type")
			switch head.Type {
			case string(generated.WsFrameTypeNotificationCreated):
				var fr generated.NotificationCreatedFrame
				require.NoError(t, json.Unmarshal(raw, &fr))
				created = append(created, fr)
			case string(generated.WsFrameTypeNotificationChanged):
				var fr generated.NotificationChangedFrame
				require.NoError(t, json.Unmarshal(raw, &fr))
				changed = append(changed, fr)
			}
			continue
		default:
		}
		return created, changed
	}
}

// t3WaitChangedFrame polls the connection until a notification_changed frame
// for entryID arrives.
func t3WaitChangedFrame(t *testing.T, f *stopHelperApprovalFixture, entryID string) generated.NotificationChangedFrame {
	t.Helper()
	var found *generated.NotificationChangedFrame
	require.Eventually(t, func() bool {
		_, changed := t3DrainNotificationFrames(t, f)
		for i := range changed {
			if changed[i].Notification.Id == entryID && changed[i].Change == notifications.ChangeResolved {
				found = &changed[i]
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond,
		"§8.2 step 7: the resolved entry's changed frame reaches the recipient's connections")
	return *found
}

// t3StartParentChat starts the parent chat through the REAL chat entry, so
// the session's Owner is stamped (websocket_chat.go's own MetaPatch) and the
// approval entry's R1 audience resolves to the fixture user.
func t3StartParentChat(t *testing.T, f *stopHelperApprovalFixture, task string) string {
	t.Helper()
	parent := f.newChat(t)
	// Stamp the owner exactly as the real chat-creation path stamps it
	// (websocket_chat.go: MetaPatch{Owner} from the authenticated wc.userID) —
	// the stamp lives on the create-session branch, so a pre-created fixture
	// session must carry it for the R1 audience to resolve.
	owner := f.wc.userID
	require.NoError(t, f.al.GetSessionStore().SetMeta(parent, session.MetaPatch{Owner: &owner}),
		"fixture: stamp the session owner the real chat-creation path stamps")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var runErr error
	f.h.msgBus.SetStreamDelegate(f.h)
	go func() {
		defer close(done)
		runErr = f.al.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
			require.True(t, runErr == nil || errors.Is(runErr, context.Canceled), "the human loop joins cleanup: %v", runErr)
		case <-time.After(cancelTestTurnStartDeadline):
			t.Error("the human loop did not join during cleanup")
		}
	})
	f.h.handleChatMessage(ctx, "t3-parent", parent, task, "mia", nil, "", testHarnessWorkspaceMembershipID, f.wc)
	return parent
}

// t3AssertPendingEntry pins the pending half: the real producer stored the
// entry, unread and unresolved, and its created frame reached the recipient.
func t3AssertPendingEntry(t *testing.T, f *stopHelperApprovalFixture, kind, key string) notifications.Notification {
	t.Helper()
	var pending notifications.Notification
	require.Eventually(t, func() bool {
		e, ok := t3EntryByKey(t, f.h.notifStore, f.wc.userID, kind, key)
		pending = e
		return ok
	}, 5*time.Second, 10*time.Millisecond,
		"§8.1: the real producer stored the pending centre entry for the owner")
	require.False(t, pending.Read, "a pending request's entry is unread")
	require.Zero(t, pending.ResolvedAtMs, "a pending request's entry is unresolved")
	require.Eventually(t, func() bool {
		created, _ := t3DrainNotificationFrames(t, f)
		for _, fr := range created {
			if fr.Notification.Id == pending.ID {
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond,
		"§8.2 step 7: the pending entry's created frame reaches the recipient's connection")
	return pending
}

// t3AssertResolvedEntry pins the resolved half: the SAME stored entry is read
// and resolved, and its changed frame carries the resolved state.
func t3AssertResolvedEntry(t *testing.T, f *stopHelperApprovalFixture, pending notifications.Notification) {
	t.Helper()
	require.Eventually(t, func() bool {
		e, ok := t3EntryByKey(t, f.h.notifStore, f.wc.userID, pending.Type, pending.CoalesceKey)
		return ok && e.ID == pending.ID && e.ResolvedAtMs != 0 && e.Read
	}, 5*time.Second, 10*time.Millisecond,
		"§6 resolve triggers: the SAME stored entry becomes read and resolved")
	frame := t3WaitChangedFrame(t, f, pending.ID)
	require.Equal(t, pending.ID, frame.Notification.Id)
	require.NotNil(t, frame.Notification.ResolvedAtMs,
		"§7.1: the resolved frame carries the entry's resolved timestamp")
	require.True(t, frame.Notification.Read, "§7.1: the resolved frame carries the entry read")
}

// TestApprovalNotification_ResolvedEverywhere_T3 — the four terminal causes
// of S-10, each through its real registry transition: the entry the producer
// stored at pending time is the entry that becomes read and resolved.
func TestApprovalNotification_ResolvedEverywhere_T3(t *testing.T) {
	cases := []struct {
		name  string
		want  ApprovalState
		setup func(t *testing.T, f *stopHelperApprovalFixture, parent string, entry *approvalEntry)
	}{
		{"approve", ApprovalStateApproved, func(t *testing.T, f *stopHelperApprovalFixture, _ string, entry *approvalEntry) {
			ok, _ := f.reg.resolve(entry.ApprovalID, ApprovalActionApprove, false)
			require.True(t, ok)
		}},
		{"deny", ApprovalStateDeniedUser, func(t *testing.T, f *stopHelperApprovalFixture, _ string, entry *approvalEntry) {
			ok, _ := f.reg.resolve(entry.ApprovalID, ApprovalActionDeny, false)
			require.True(t, ok)
		}},
		{"stop", ApprovalStateDeniedCancel, func(t *testing.T, f *stopHelperApprovalFixture, parent string, _ *approvalEntry) {
			f.h.handleCancel(f.wc, parent)
		}},
		{"timeout", ApprovalStateDeniedTimeout, func(t *testing.T, f *stopHelperApprovalFixture, _ string, entry *approvalEntry) {
			// CHECK round 3 + gate finding N4 together: this waits on the
			// REAL registry timer — the time.AfterFunc callback in
			// approvals.go, whose body is fireTimeout then notifyTimedOut.
			// Emptying or unwiring that callback (CHECK's mutation) leaves
			// the entry pending and fails here; driving the pair from the
			// test could not see that. The pending assertions above ran
			// inside the 15 s timer window armed by the swap below (the
			// original 120 ms raced them on loaded runners), and this
			// deadline comfortably exceeds the timer.
			require.Eventually(t, func() bool {
				return f.state(entry.ApprovalID) == ApprovalStateDeniedTimeout
			}, 60*time.Second, 100*time.Millisecond,
				"§6/S-10: the REAL registry timer resolves the request as denied_timeout")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			if tc.name == "timeout" {
				// A REAL per-test timeout: long enough that the pending
				// assertions below finish well inside the timer window on a
				// loaded runner (the original 120 ms raced them — gate
				// finding N4), short enough that the case genuinely waits
				// on the registry's time.AfterFunc callback (CHECK round 3:
				// a swapped-out timer left the proof hollow).
				short := newApprovalRegistryV2(64, 15*time.Second)
				short.terminalRetention = time.Hour
				short.setResolutionListener(f.h.broadcastToolApprovalResolved)
				f.h.approvalRegV2 = short
				f.al.SetToolApprover(newPolicyApproverAdapter(short, f.h))
				f.reg = short
			}
			parent := t3StartParentChat(t, f, "ASK:parent.txt")
			entry := f.awaitApproval(t, parent)
			key := "approval:" + entry.ApprovalID
			pending := t3AssertPendingEntry(t, f, notifications.TypeApprovalRequested, key)

			tc.setup(t, f, parent, entry)
			require.Equal(t, tc.want, f.state(entry.ApprovalID),
				"the real registry reached its terminal state")
			t3AssertResolvedEntry(t, f, pending)
		})
	}
}

// TestQuestionNotification_AnswerAndCancel_ResolveEntry_T3 — S-12/S-13
// through the real ask-user registry and the REAL gateway card sink: the
// question_asked entry created at pending is the entry the answer/cancel
// resolves.
func TestQuestionNotification_AnswerAndCancel_ResolveEntry_T3(t *testing.T) {
	cases := []struct {
		name   string
		finish func(t *testing.T, reg *askuser.Registry, set *askuser.PendingSet, sessionID string)
	}{
		{"answer", func(t *testing.T, reg *askuser.Registry, set *askuser.PendingSet, sessionID string) {
			require.NoError(t, reg.Submit(set.CardID, sessionID, "", []askuser.SubmittedAnswer{
				{Header: "Scope", Selected: []string{"All"}},
				{Header: "Deploy", Selected: []string{"Staging"}},
			}))
		}},
		{"cancel", func(t *testing.T, reg *askuser.Registry, set *askuser.PendingSet, sessionID string) {
			require.NoError(t, reg.CancelByUser(set.CardID, sessionID))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			// The card's transcript session with a stamped Owner, exactly as
			// the real chat path stamps one (websocket_chat.go), so the R1
			// audience resolves to the fixture user.
			store := f.al.GetSessionStore()
			meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			owner := f.wc.userID
			require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))

			set := askSetFixture()
			set.CardID = "ask_t3_" + tc.name
			set.TranscriptSessionID = meta.ID
			set.ChatID = meta.ID
			set.Status = askuser.StatusPending
			// The shared fixture's CreatedAt sits in the past, which would arm
			// the default-safe timer with a negative delay — it fires at once
			// and races the resolution below with its own card emissions.
			// Stamp now, as the real tool call does.
			set.CreatedAt = time.Now()
			askReg := askuser.NewRegistry(store, &askUserResumeDispatcher{msgBus: f.h.msgBus}, askuser.Options{Sink: &askUserCardSink{h: f.h}})
			t.Cleanup(askReg.Quiesce)
			require.NoError(t, askReg.CreatePending(set),
				"the real registry parks the question through the real sink")

			key := "ask:" + set.CardID
			pending := t3AssertPendingEntry(t, f, notifications.TypeQuestionAsked, key)

			tc.finish(t, askReg, set, meta.ID)
			t3AssertResolvedEntry(t, f, pending)
		})
	}
}

// TestNotificationResolution_DeleteFirst_NoResurrection_T3 — §8.4/§8.5: a
// request finished after its centre entry was deleted recreates nothing —
// neither on the approval leg nor on the question leg.
func TestNotificationResolution_DeleteFirst_NoResurrection_T3(t *testing.T) {
	t.Run("approval", func(t *testing.T) {
		f := newStopHelperApprovalFixture(t)
		parent := t3StartParentChat(t, f, "ASK:parent.txt")
		entry := f.awaitApproval(t, parent)
		key := "approval:" + entry.ApprovalID
		pending := t3AssertPendingEntry(t, f, notifications.TypeApprovalRequested, key)

		_, err := f.h.notifStore.Delete(f.wc.userID, pending.ID)
		require.NoError(t, err, "fixture: the recipient deleted the entry")
		_, stillThere := t3EntryByKey(t, f.h.notifStore, f.wc.userID, notifications.TypeApprovalRequested, key)
		require.False(t, stillThere, "fixture: the entry is really gone")

		ok, _ := f.reg.resolve(entry.ApprovalID, ApprovalActionApprove, false)
		require.True(t, ok)
		require.Equal(t, ApprovalStateApproved, f.state(entry.ApprovalID),
			"the request finishes normally")
		require.Never(t, func() bool {
			_, back := t3EntryByKey(t, f.h.notifStore, f.wc.userID, notifications.TypeApprovalRequested, key)
			return back
		}, 1500*time.Millisecond, 50*time.Millisecond,
			"§8.4: resolving a request whose entry was deleted resurrects nothing")
	})

	t.Run("question", func(t *testing.T) {
		f := newStopHelperApprovalFixture(t)
		store := f.al.GetSessionStore()
		meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		owner := f.wc.userID
		require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))

		set := askSetFixture()
		set.CardID = "ask_t3_deleted"
		set.TranscriptSessionID = meta.ID
		set.ChatID = meta.ID
		set.Status = askuser.StatusPending
		set.CreatedAt = time.Now()
		askReg := askuser.NewRegistry(store, &askUserResumeDispatcher{msgBus: f.h.msgBus}, askuser.Options{Sink: &askUserCardSink{h: f.h}})
		t.Cleanup(askReg.Quiesce)
		require.NoError(t, askReg.CreatePending(set))

		key := "ask:" + set.CardID
		pending := t3AssertPendingEntry(t, f, notifications.TypeQuestionAsked, key)
		_, err = f.h.notifStore.Delete(f.wc.userID, pending.ID)
		require.NoError(t, err)

		require.NoError(t, askReg.Submit(set.CardID, meta.ID, "", []askuser.SubmittedAnswer{
			{Header: "Scope", Selected: []string{"All"}},
			{Header: "Deploy", Selected: []string{"Staging"}},
		}))
		require.Never(t, func() bool {
			_, back := t3EntryByKey(t, f.h.notifStore, f.wc.userID, notifications.TypeQuestionAsked, key)
			return back
		}, 1500*time.Millisecond, 50*time.Millisecond,
			"§8.4: answering a question whose entry was deleted resurrects nothing")
	})
}
