// notification_retention_on_write_test.go — brief-17 RED for security
// finding S4 (security-lead round-1 F4): ordinary mutations skip the
// required age-retention sweep.
//
// Oracle (notifications spec, frozen at 8c23aef87, §8.5 Retention):
//   - "Sweep at start-up, every 6 h, and on every write to that recipient's
//     file; the sweep removes everything due for a recipient in one store
//     change and sends all its ids" — a write is mark-read, mark-all-read,
//     delete, clear and resolve alike. An entry with created_at_ms ≥ 30 days
//     old is deleted on the next write, waiting entries included.
//   - The removal reaches the client like every store change (§8.2 step 7,
//     §7.2): the recipient's own connection receives the removal frame
//     (notification_deleted for one id, notification_cleared for several).
//   - Frames report SAVED changes only (§8.2: "It returns the frames to
//     deliver for every change that was saved"): when persistence fails, no
//     removal and no change frame may escape, and nothing is removed.
//
// The mutations run through the REAL REST dispatchers
// (HandleNotifications/notificationMutation) that a browser drives; the
// resolve trigger runs through the real store Resolve + delivery path the
// approval/question producers call. Ageing is a fixture: the entry's
// created_at_ms is rewritten in the recipient's §15.2 file — the same file
// the sweep reads.
package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// s4Fixture is one real centre stack: real agent loop (the push emitter),
// real handler with the tap forwarding to the recipient's own connection,
// real store and the real REST dispatchers over it.
type s4Fixture struct {
	api    *restAPI
	al     *agent.AgentLoop
	store  *notifications.Store
	dir    string
	frames chan []byte
	acc    s4FrameAccumulator
	nextID int
}

func s4NewFixture(t *testing.T) *s4Fixture {
	t.Helper()
	cfg := producersConfig()
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, producersIdleProvider{})
	h := newWSHandler(msgBus, al, "")
	dir := t.TempDir()
	store := notifications.NewStore(dir)
	api := &restAPI{agentLoop: al, homePath: dir, notifStore: store}
	wc, frames := makeForwarderTestConn(256)
	wc.userID = "dana"
	al.SetEventSyncTap(func(event agent.Event) { forwardStopTestEvent(h, wc, event) })
	return &s4Fixture{api: api, al: al, store: store, dir: dir, frames: frames}
}

// s4Create stores one entry through the real store write.
func (f *s4Fixture) s4Create(t *testing.T, title, key string) notifications.Notification {
	t.Helper()
	f.nextID++
	n, err := f.store.Create(notifications.Notification{
		Recipient:   "dana",
		Type:        notifications.TypeScheduleFailed,
		Title:       title,
		Severity:    notifications.SeverityError,
		CoalesceKey: key,
	})
	require.NoError(t, err, "fixture: the entry is stored")
	return n
}

// s4AgeEntry rewrites the entry's created_at_ms to 31 days ago in the
// recipient's §15.2 file — past §8.5's 30-day age rule. The file is patched
// as generic JSON so the fixture depends on no internal document struct.
func (f *s4Fixture) s4AgeEntry(t *testing.T, id string) {
	t.Helper()
	sum := sha256.Sum256([]byte("dana"))
	file := filepath.Join(f.dir, "u_"+hex.EncodeToString(sum[:])+".json")
	raw, err := os.ReadFile(file)
	require.NoError(t, err, "fixture: the recipient file exists")
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "fixture: the recipient file decodes")
	items, ok := doc["items"].([]any)
	require.True(t, ok, "fixture: the recipient file holds items")
	patched := false
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if m["id"] == id {
			ms, ok := m["created_at_ms"].(float64)
			require.True(t, ok, "fixture: created_at_ms is numeric")
			m["created_at_ms"] = int64(ms) - (31 * 24 * time.Hour).Milliseconds()
			patched = true
		}
	}
	require.True(t, patched, "fixture: the entry to age is in the recipient file")
	raw, err = json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, raw, 0o600), "fixture: the aged file is saved")
}

// s4List reads the recipient's list through the real REST dispatcher.
func s4List(t *testing.T, f *s4Fixture) generated.NotificationList {
	t.Helper()
	resp := notifRESTRequest(t, f.api, http.MethodGet, "/api/v1/notifications", nil)
	require.Equal(t, http.StatusOK, resp.Code, "the list endpoint answers")
	var list generated.NotificationList
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &list))
	return list
}

// s4HasEntry reports whether id is still stored.
func s4HasEntry(list generated.NotificationList, id string) bool {
	for _, it := range list.Items {
		if it.Id == id {
			return true
		}
	}
	return false
}

// s4FrameAccumulator collects every frame the recipient's connection
// received, split by frame type.
type s4FrameAccumulator struct {
	mu      sync.Mutex
	created []generated.NotificationCreatedFrame
	changed []generated.NotificationChangedFrame
	deleted []generated.NotificationDeletedFrame
	cleared []generated.NotificationClearedFrame
}

func (acc *s4FrameAccumulator) drain(ch chan []byte) {
	acc.mu.Lock()
	defer acc.mu.Unlock()
	for {
		select {
		case raw := <-ch:
			var head struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &head) != nil {
				continue
			}
			switch head.Type {
			case string(generated.WsFrameTypeNotificationCreated):
				var fr generated.NotificationCreatedFrame
				if json.Unmarshal(raw, &fr) == nil {
					acc.created = append(acc.created, fr)
				}
			case string(generated.WsFrameTypeNotificationChanged):
				var fr generated.NotificationChangedFrame
				if json.Unmarshal(raw, &fr) == nil {
					acc.changed = append(acc.changed, fr)
				}
			case string(generated.WsFrameTypeNotificationDeleted):
				var fr generated.NotificationDeletedFrame
				if json.Unmarshal(raw, &fr) == nil {
					acc.deleted = append(acc.deleted, fr)
				}
			case string(generated.WsFrameTypeNotificationCleared):
				var fr generated.NotificationClearedFrame
				if json.Unmarshal(raw, &fr) == nil {
					acc.cleared = append(acc.cleared, fr)
				}
			}
		default:
			return
		}
	}
}

// removalFor reports whether some removal frame announced id.
func (acc *s4FrameAccumulator) removalFor(id string) bool {
	acc.mu.Lock()
	defer acc.mu.Unlock()
	for _, fr := range acc.deleted {
		if fr.Id == id {
			return true
		}
	}
	for _, fr := range acc.cleared {
		for _, cid := range fr.ClearedIds {
			if cid == id {
				return true
			}
		}
	}
	return false
}

func (acc *s4FrameAccumulator) changedFor(id string) bool {
	acc.mu.Lock()
	defer acc.mu.Unlock()
	for _, fr := range acc.changed {
		if fr.Notification.Id == id {
			return true
		}
	}
	return false
}

// s4WaitRemoval polls until a removal frame announced id (§8.2 step 7/§7.2).
func s4WaitRemoval(t *testing.T, f *s4Fixture, id, what string) {
	t.Helper()
	require.Eventually(t, func() bool {
		f.acc.drain(f.frames)
		return f.acc.removalFor(id)
	}, 5*time.Second, 10*time.Millisecond,
		"§8.5/§7.2: the sweep's removal of %s reaches the recipient's connection as a removal frame", what)
}

// TestRetention_SweepRunsOnEveryWrite_S4 — §8.5's sweep-on-every-write rule,
// one aged entry and one current entry per row, the write driven the way a
// browser drives it.
func TestRetention_SweepRunsOnEveryWrite_S4(t *testing.T) {
	t.Run("mark_one_read_sweeps_aged", func(t *testing.T) {
		f := s4NewFixture(t)
		a := f.s4Create(t, `Scheduled task "Nightly report" failed A`, "s4-a1")
		b := f.s4Create(t, `Scheduled task "Nightly report" failed B`, "s4-b1")
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x1")
		f.s4AgeEntry(t, x.ID)

		resp := notifRESTRequest(t, f.api, http.MethodPost, "/api/v1/notifications/"+b.ID+"/read", nil)
		require.Equal(t, http.StatusNoContent, resp.Code, "the mark-read write succeeds")

		list := s4List(t, f)
		require.False(t, s4HasEntry(list, x.ID),
			"§8.5: the write to the recipient's file sweeps the 30-day-old entry — S4/F4: it is still stored")
		require.True(t, s4HasEntry(list, a.ID), "the untouched current entry stays")
		reads := 0
		for _, it := range list.Items {
			if it.Id == b.ID {
				require.True(t, it.Read, "the marked entry is read")
			}
			if it.Read {
				reads++
			}
		}
		require.Equal(t, 1, reads, "only the marked entry is read")
		s4WaitRemoval(t, f, x.ID, "the aged entry")
	})

	t.Run("mark_all_read_sweeps_aged", func(t *testing.T) {
		f := s4NewFixture(t)
		f.s4Create(t, `Scheduled task "Nightly report" failed A`, "s4-a2")
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x2")
		f.s4AgeEntry(t, x.ID)

		resp := notifRESTRequest(t, f.api, http.MethodPost, "/api/v1/notifications/read-all", nil)
		require.Equal(t, http.StatusNoContent, resp.Code, "the mark-all-read write succeeds")

		list := s4List(t, f)
		require.False(t, s4HasEntry(list, x.ID),
			"§8.5: mark-all-read is a write to the recipient's file and sweeps the aged entry — S4/F4: it is still stored")
		s4WaitRemoval(t, f, x.ID, "the aged entry")
	})

	t.Run("delete_another_sweeps_aged", func(t *testing.T) {
		f := s4NewFixture(t)
		a := f.s4Create(t, `Scheduled task "Nightly report" failed A`, "s4-a3")
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x3")
		f.s4AgeEntry(t, x.ID)

		resp := notifRESTRequest(t, f.api, http.MethodDelete, "/api/v1/notifications/"+a.ID, nil)
		require.Equal(t, http.StatusNoContent, resp.Code, "the delete write succeeds")

		list := s4List(t, f)
		require.False(t, s4HasEntry(list, a.ID), "the deleted entry is gone")
		require.False(t, s4HasEntry(list, x.ID),
			"§8.5: the delete write sweeps the aged entry — S4/F4: it is still stored")
		s4WaitRemoval(t, f, x.ID, "the aged entry")
		s4WaitRemoval(t, f, a.ID, "the deleted entry")
	})

	t.Run("clear_with_only_expired_entries", func(t *testing.T) {
		// Durability row: a Clear over a file whose every entry is expired
		// removes them all and announces every id.
		f := s4NewFixture(t)
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x4")
		y := f.s4Create(t, `Scheduled task "Nightly report" failed Y`, "s4-y4")
		f.s4AgeEntry(t, x.ID)
		f.s4AgeEntry(t, y.ID)

		resp := notifRESTRequest(t, f.api, http.MethodDelete, "/api/v1/notifications", nil)
		require.Equal(t, http.StatusNoContent, resp.Code, "the clear succeeds")

		list := s4List(t, f)
		require.Empty(t, list.Items, "§8.5: the file holds nothing after the clear")
		s4WaitRemoval(t, f, x.ID, "expired entry X")
		s4WaitRemoval(t, f, y.ID, "expired entry Y")
	})

	t.Run("clear_with_mixed_expired_and_current", func(t *testing.T) {
		// Durability row: mixed file — the aged entry and the current entry
		// are both removed and both announced.
		f := s4NewFixture(t)
		b := f.s4Create(t, `Scheduled task "Nightly report" failed B`, "s4-b5")
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x5")
		f.s4AgeEntry(t, x.ID)

		resp := notifRESTRequest(t, f.api, http.MethodDelete, "/api/v1/notifications", nil)
		require.Equal(t, http.StatusNoContent, resp.Code, "the clear succeeds")

		list := s4List(t, f)
		require.Empty(t, list.Items, "§8.5: the file holds nothing after the clear")
		s4WaitRemoval(t, f, x.ID, "expired entry X")
		s4WaitRemoval(t, f, b.ID, "current entry B")
	})

	t.Run("resolve_sweeps_aged", func(t *testing.T) {
		f := s4NewFixture(t)
		aged, err := f.store.Create(notifications.Notification{
			Recipient:   "dana",
			Type:        notifications.TypeApprovalRequested,
			Title:       "Mia is waiting for your approval",
			Body:        "bash: deploy.sh in staging chat",
			Severity:    notifications.SeverityNeedsYou,
			CoalesceKey: "approval:s4-aged",
		})
		require.NoError(t, err, "fixture: the aged approval entry is stored")
		f.s4AgeEntry(t, aged.ID)

		// The resolution path the real producers call
		// (resolveApprovalNotification / notifyQuestionCard): the write must
		// sweep first, so the aged entry is removed and announced — never
		// resolved and re-sent.
		deliverNotifications(f.al, f.store.Resolve(notifications.TypeApprovalRequested, "approval:s4-aged"))

		list := s4List(t, f)
		require.False(t, s4HasEntry(list, aged.ID),
			"§8.5: the resolve write sweeps the aged entry — S4/F4: it is resolved and kept instead")
		f.acc.drain(f.frames)
		require.False(t, f.acc.changedFor(aged.ID),
			"§8.5: the aged entry is removed, not resolved and re-sent as a changed frame")
		s4WaitRemoval(t, f, aged.ID, "the aged approval entry")
	})

	t.Run("delete_a_swept_id_succeeds_with_only_the_sweeps_frame", func(t *testing.T) {
		// §8.5 delete one, gate finding N3: an id the age sweep removed in the
		// same change counts as deleted — the call succeeds (204, never a 404
		// for an entry the same store change removed), the ONLY removal frame
		// the client sees is the sweep's own, and nothing is lost: the entry
		// is gone from the list.
		f := s4NewFixture(t)
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x7")
		f.s4AgeEntry(t, x.ID)

		resp := notifRESTRequest(t, f.api, http.MethodDelete, "/api/v1/notifications/"+x.ID, nil)
		require.Equal(t, http.StatusNoContent, resp.Code,
			"§8.5: deleting an entry the age sweep just removed succeeds")

		list := s4List(t, f)
		require.False(t, s4HasEntry(list, x.ID),
			"the removed entry is gone — the sweep's removal is not lost when the delete rides it")
		sweptRemovals := func() int {
			f.acc.drain(f.frames)
			f.acc.mu.Lock()
			defer f.acc.mu.Unlock()
			n := 0
			for _, fr := range f.acc.deleted {
				if fr.Id == x.ID {
					n++
				}
			}
			for _, fr := range f.acc.cleared {
				for _, cid := range fr.ClearedIds {
					if cid == x.ID {
						n++
					}
				}
			}
			return n
		}
		require.Eventually(t, func() bool { return sweptRemovals() == 1 },
			5*time.Second, 10*time.Millisecond,
			"§8.5: exactly one removal frame announces the id — the sweep's own; the delete adds no second removal and sends no error")
	})

	t.Run("mark_read_of_an_expired_entry_saves_the_sweep", func(t *testing.T) {
		// Architect gate M1 (§8.5 Age): the sweep runs before every store
		// change and removes everything due in ONE store change, so a
		// mark-read whose target the sweep just removed still saves that
		// sweep and sends its removal frame — the entry counts as removed,
		// the way deleteOne and Resolve already treat a swept id (N3).
		// Today Store.markRead returns ErrNotFound for the just-swept
		// target, mutate saves nothing, REST answers 404, and the row and
		// badge stay until the timed sweep.
		//
		// Status code (team-lead Q1 = A, written down 2026-12-03 in
		// docs/internal/specs/notifications-spec.md §8.5, developer commit
		// da1f1613e, spec sentence corrected per architect brief 27):
		// "Deleting, resolving or marking read an entry that the same
		// write's age sweep removes counts as that write: the sweep is
		// saved and its removal frame is sent (notification_deleted for
		// one entry, notification_cleared for several, §8.3). Delete and
		// mark read answer 204, not 404; mark read sends no read change
		// for the removed entry."
		f := s4NewFixture(t)
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x8")
		f.s4AgeEntry(t, x.ID)

		resp := notifRESTRequest(t, f.api, http.MethodPost, "/api/v1/notifications/"+x.ID+"/read", nil)
		require.Equal(t, http.StatusNoContent, resp.Code,
			"§8.5 (2026-12-03): acting on an entry the sweep removes counts as that write — mark-read answers 204, never a 404 for an entry the same store change removed (M1: got %d)", resp.Code)

		// §8.5: the sweep is saved — gone from the next list and from the
		// file itself, not merely unserved.
		list := s4List(t, f)
		require.False(t, s4HasEntry(list, x.ID),
			"§8.5: the mark-read's sweep of the aged entry is saved — M1: it is still stored, the row and badge stay until the timed sweep")
		sum := sha256.Sum256([]byte("dana"))
		file := filepath.Join(f.dir, "u_"+hex.EncodeToString(sum[:])+".json")
		raw, err := os.ReadFile(file)
		require.NoError(t, err, "§8.5: the recipient file reads back")
		var doc struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		require.NoError(t, json.Unmarshal(raw, &doc), "the recipient file decodes")
		for _, it := range doc.Items {
			require.NotEqual(t, x.ID, it.ID,
				"§8.5: the swept entry is gone from the file itself, not only from the list")
		}

		// And the removal reaches the recipient's connection (§8.5/§7.2).
		s4WaitRemoval(t, f, x.ID, "the aged entry swept by the mark-read")

		// §8.3 lifecycle: "deleted | user, or sweep of one item |
		// notification_deleted; cleared | user Clear all, or a sweep of
		// several | notification_cleared" — this sweep removed exactly one
		// entry, so it is announced as notification_deleted, never as the
		// several-ids cleared frame (architect brief 27).
		f.acc.drain(f.frames)
		f.acc.mu.Lock()
		deleted, cleared := false, false
		for _, fr := range f.acc.deleted {
			if fr.Id == x.ID {
				deleted = true
			}
		}
		for _, fr := range f.acc.cleared {
			for _, cid := range fr.ClearedIds {
				if cid == x.ID {
					cleared = true
				}
			}
		}
		f.acc.mu.Unlock()
		require.True(t, deleted,
			"§8.3: a sweep of one item announces notification_deleted (M1: no deleted frame for %s)", x.ID)
		require.False(t, cleared,
			"§8.3: notification_cleared is for a sweep of several — one swept entry is never announced as cleared")
	})

	t.Run("save_failure_delivers_nothing", func(t *testing.T) {
		// Ordering guard: a mutation whose persistence fails removes
		// nothing and delivers no frame — neither its own change nor a
		// sweep removal (§8.2: frames report saved changes only).
		f := s4NewFixture(t)
		b := f.s4Create(t, `Scheduled task "Nightly report" failed B`, "s4-b6")
		x := f.s4Create(t, `Scheduled task "Nightly report" failed X`, "s4-x6")
		f.s4AgeEntry(t, x.ID)

		// N6: the chmod premise is a file-permission fact — 0o550 yields a
		// real EACCES only for a non-root writer (root bypasses file
		// permissions), so as root the premise cannot be built and the
		// fixture refuses to pretend (team-lead-accepted exception; CI runs
		// non-root). The mode is restored in t.Cleanup so a failed assertion
		// mid-subtest cannot leave the directory unwritable for the run.
		if os.Geteuid() == 0 {
			t.Skip("fixture premise (0o550 makes the store directory unwritable) does not hold for root")
		}
		require.NoError(t, os.Chmod(f.dir, 0o550), "fixture: the store directory is made unwritable")
		t.Cleanup(func() { _ = os.Chmod(f.dir, 0o700) })
		resp := notifRESTRequest(t, f.api, http.MethodPost, "/api/v1/notifications/"+b.ID+"/read", nil)
		require.Equal(t, http.StatusInternalServerError, resp.Code,
			"the mutation reports the failed persistence")
		require.Never(t, func() bool {
			f.acc.drain(f.frames)
			f.acc.mu.Lock()
			defer f.acc.mu.Unlock()
			return len(f.acc.created)+len(f.acc.changed)+len(f.acc.deleted)+len(f.acc.cleared) > 0
		}, 500*time.Millisecond, 50*time.Millisecond,
			"§8.2: no frame escapes a write that never persisted — no removal, no change")
		require.NoError(t, os.Chmod(f.dir, 0o700), "fixture: the store directory is writable again")

		list := s4List(t, f)
		require.True(t, s4HasEntry(list, x.ID),
			"nothing was removed before the failed persistence — the aged entry is still stored for the next successful write or sweep")
		for _, it := range list.Items {
			if it.Id == b.ID {
				require.False(t, it.Read, "the failed write changed nothing")
			}
		}
	})
}
