// stop_notice_consumer_test.go — the landing-1 Stop-outcome contract (CA
// ruling 2026-12-02 on D68; spec §1.6 Out, a194b2d98: stop_notice keeps
// working as today until landing 2 removes it together with its §11.2 system
// line).
//
// The previous version of this file pinned the D68 removal. The pairing with
// tests/e2e/fixtures/stop-notice-frames.json is re-established here (L5, commissioned
// by team-lead 2026-12-05 after the landing-1 test-integrity audit): this test is the
// fixture's one generator — every scenario's SPA input is what the real producer just
// produced (volatile ids/timestamps/revisions canonicalized), written under
// UPDATE_STOP_NOTICE_INPUTS=1 and asserted with JSONEq on every run, so the vitest
// fixture cannot drift from Go output.
//
// What is pinned now, all through the real producers and the real router:
// every stop outcome that today produces a notice — an approved outcome, the
// partial/failure notice, a settlement failure, a latch expiry with a
// session — becomes a stop_notice centre entry for the person who pressed
// Stop only, carried as one notification_created frame that opens the chat,
// never as a terminal chat error and never with a pop-up. A latch expiry
// with NO session cannot open a chat (§7.6: chat needs session_id), so it
// stores nothing and pushes nothing; CA ruling 2026-12-02 14:13Z (recorded
// b639524) ACCEPTED that shape for landing 1 with one guard — publishStopNotice
// must log an ERROR naming the recipient and the stop class, pinned by
// stop_notice_empty_session_test.go. An approved
// outcome that stopped nothing, and a notice with no authenticated
// recipient, produce nothing, as today. The real_turn_error_control case
// keeps its error frame: a real turn failure is terminal and unrelated to
// stop outcomes; it proves the frame drain of this fixture sees frames at
// all, so the count/absence asserts cannot pass on a broken instrument.

package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// TestStopOutcomes_ReachTheirPersonThroughTheCentre drives the real
// stop-outcome producers and asserts the landing-1 contract: the notice
// reaches its person as a stop_notice centre entry, non-terminal, without a
// pop-up.
//
// W-A (AUDIT-a480cff47.md): the fixture pairing below is input pairing, not a
// behaviour oracle — with UPDATE_STOP_NOTICE_INPUTS=1 the file is rewritten
// from whatever the producer emits. The literals in stopNoticeFrozenOutcomes
// are the anti-circularity oracle: the frozen per-scenario severity, title and
// body from the BASE release fixture (tests/e2e/fixtures/stop-notice-frames.json
// at release 53824dc2cf643519297decc309967f4f0ef002d9 — the "as today" record
// of CA ruling 2026-12-02 12:05Z, decisions/2026-11-30-ca-1604-brief-spec-check.md:59
// "severity/text/coalesce key as today"), never read from producer output, and
// asserted in BOTH modes so a regeneration cannot wash out a changed string.
var stopNoticeFrozenOutcomes = map[string][]struct {
	Severity string
	Title    string
	Body     string
}{
	"approved": {{"warning", "Some requests were already approved",
		"Stop did not withdraw 1 already-approved tool request(s). Those actions may already have run."}},
	"latch_expired": {{"warning", "Stop did not take effect",
		"Cancel request did not take effect: no matching operation was found before the request timed out. If something is still running, try Stop again."}},
	"partial_and_failure": {
		{"warning", "Stop was incomplete", "stopped 1 of 2; 1 unreachable"},
		{"error", "Stop could not be completed", "cancel failed: the Stop request could not be completed. Details are in the server log."},
	},
	"settlement_failure": {{"error", "Stop could not finish",
		"Stop could not finish; required storage or notice publication failed. Retry after storage is repaired."}},
}

func TestStopOutcomes_ReachTheirPersonThroughTheCentre(t *testing.T) {
	// L5: the SPA fixture is assembled from exactly these producer runs, in
	// this scenario set. latch_no_session is excluded: it stores and pushes
	// nothing (CA 14:20Z), and the fixture intentionally carries no such key.
	fixtureScenarios := map[string]bool{
		"approved": true, "partial_and_failure": true, "settlement_failure": true,
		"latch_expired": true, "approved_zero": true, "no_recipient": true,
		"real_turn_error_control": true,
	}
	inputs := stopNoticeConsumerInputs{
		OwnerSessionID: "stop-notice-owner",
		Cases:          make(map[string]json.RawMessage),
	}
	cases := []struct {
		name     string
		want     int  // notification_created frames and stored entries
		terminal bool // control case: a real turn error keeps its error frame
		trigger  func(*testing.T, *stopHelperApprovalFixture, string)
	}{
		{"approved", 1, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		{"partial_and_failure", 2, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
				Reached: []string{owner}, Unreachable: []steer.UnreachableSession{{ID: "unreachable-helper", Reason: "saved data is unreadable"}},
			})
			// Actual generic-failure handler, not a copied error fixture. Only
			// the temporary target journal is made unreadable, then restored.
			journal := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), owner+".jsonl")
			backup := journal + ".notice-test-backup"
			require.NoError(t, os.Rename(journal, backup))
			require.NoError(t, os.Mkdir(journal, 0o700))
			t.Cleanup(func() { require.NoError(t, os.Remove(journal)); require.NoError(t, os.Rename(backup, journal)) })
			f.h.handleCancel(f.wc, owner)
		}},
		{"settlement_failure", 1, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnStopSettled(owner, errors.New("injected storage failure"))
		}},
		{"latch_expired", 1, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		// §7.6: a stop notice with no session cannot open a chat — nothing
		// stored, nothing pushed. CA ruling 14:13Z accepted this shape for
		// landing 1; its ERROR-log guard is pinned by
		// stop_notice_empty_session_test.go.
		{"latch_no_session", 0, false, func(t *testing.T, f *stopHelperApprovalFixture, _ string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		{"approved_zero", 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{})
		}},
		{"no_recipient", 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.wc.userID = ""
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		// Control: a real turn error must still produce its terminal error
		// frame — proves the frame drain of THIS fixture sees frames at all, so
		// the count asserts above cannot pass on a broken instrument.
		{"real_turn_error_control", 1, true, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			sendConnGenFrame(f.wc, "error", generated.ErrorFrame{Type: "error", SessionId: &owner, Message: "A real turn failed."})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			f.h.notifStore = notifications.NewStore(t.TempDir())
			owner := f.newChat(t)
			forward := &eventForwardState{h: f.h, wc: f.wc}
			// Only the socket edge is synchronous in this fixture. Both the
			// event producer and recipient-filtering serializer are production.
			f.al.SetEventSyncTap(func(event agent.Event) {
				f.h.hubSyncTap(event)
				if event.Kind == agent.EventKindNotification {
					forward.onNotification(event)
				}
			})
			tc.trigger(t, f, owner)
			frames := drainStopNoticeInputs(t, f)
			require.Len(t, frames, tc.want, "stop outcome %q: the notice count is today's", tc.name)
			if tc.terminal {
				require.Len(t, frames, 1, "control: the real turn error frame must arrive")
				var errFrame genericWSTestFrame
				errRaw, errOk := frames[0].([]byte)
				require.True(t, errOk, "control: the error frame arrives as raw JSON bytes")
				require.NoError(t, json.Unmarshal(errRaw, &errFrame))
				assert.Equal(t, "error", errFrame.Type,
					"control: a real turn failure keeps its terminal error frame")
			}
			for i, raw := range frames {
				if tc.terminal {
					continue // the control case's error frame is asserted above
				}
				var notice generated.NotificationCreatedFrame
				noticeRaw, noticeOk := raw.([]byte)
				require.True(t, noticeOk, "stop outcome %q frame %d: the carrier arrives as raw JSON bytes", tc.name, i)
				require.NoError(t, json.Unmarshal(noticeRaw, &notice),
					"stop outcome %q frame %d: every stop notice rides the notification_created carrier", tc.name, i)
				assert.Equal(t, "notification_created", notice.Type,
					"§7.2: the carrier is notification_created, never a terminal chat error")
				// §7.2 (spec line 605): the frame types are "none
				// session-sequenced" — a centre notice rides the person's own
				// connection without acquiring a session-hub sequence.
				var wireFrame map[string]any
				require.NoError(t, json.Unmarshal(noticeRaw, &wireFrame),
					"stop outcome %q frame %d: the carrier decodes for the wire check", tc.name, i)
				assert.Nil(t, wireFrame["seq"],
					"§7.2 line 605: a global notification must not acquire a session-hub sequence")
				require.NotNil(t, notice.Notification, "the frame carries the entry")
				assert.Equal(t, "stop_notice", notice.Notification.Type,
					"§1.6 Out: the Stop outcome is a stop_notice entry until landing 2")
				assert.Equal(t, "system_wide", notice.Notification.Category,
					"the restored producer routes it as a system_wide entry")
				assert.False(t, notice.Popup,
					"the Stop notice has no pop-up (fixed switches, DefaultPopup false)")
				require.NotNil(t, notice.Notification.Target.SessionId)
				assert.Equal(t, owner, *notice.Notification.Target.SessionId,
					"the notice opens the chat it concerns")
				// W-A: the frozen "as today" record — severity and title, and
				// the body the same ruling fixes ("text as today") — asserted
				// per frame in BOTH modes, never read from the producer.
				if frozen, ok := stopNoticeFrozenOutcomes[tc.name]; ok {
					require.Less(t, i, len(frozen),
						"stop outcome %q frame %d: more frames than the frozen record describes", tc.name, i)
					require.NotNil(t, notice.Notification.Body,
						"stop outcome %q frame %d: the frozen record fixes a non-empty body", tc.name, i)
					assert.Equal(t, frozen[i].Severity, notice.Notification.Severity,
						"stop outcome %q frame %d: severity must equal the frozen as-today record", tc.name, i)
					assert.Equal(t, frozen[i].Title, notice.Notification.Title,
						"stop outcome %q frame %d: title must equal the frozen as-today record", tc.name, i)
					assert.Equal(t, frozen[i].Body, *notice.Notification.Body,
						"stop outcome %q frame %d: body must equal the frozen as-today record", tc.name, i)
				}
			}

			// The same notices are durable centre entries for the person who
			// pressed Stop — nobody else. The control case stores nothing: a
			// real turn error is not a centre event.
			if !tc.terminal {
				stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
				require.NoError(t, err)
				assert.Len(t, stored, tc.want,
					"stop outcome %q: the notice survives a centre reload for its person", tc.name)
				api := &restAPI{notifStore: f.h.notifStore}
				response := httptest.NewRecorder()
				api.handleListNotifications(response, &config.UserConfig{Username: "stop-helper-owner"})
				require.Equal(t, 200, response.Code)
				assert.Contains(t, response.Body.String(), `"items"`,
					"the list projects the WP-0 NotificationList shape")
			}

			// L5 pairing: record exactly what the real producer produced for
			// this scenario, canonicalized the way the fixture canonicalizes
			// volatile values, so the vitest suite consumes producer truth,
			// never a hand-maintained copy.
			if fixtureScenarios[tc.name] {
				paired := make([]any, 0, len(frames))
				ids := make(map[string]string)
				for _, raw := range frames {
					noticeRaw, ok := raw.([]byte)
					require.True(t, ok, "fixture scenario %q: frames drain as raw JSON bytes", tc.name)
					var frame map[string]any
					require.NoError(t, json.Unmarshal(noticeRaw, &frame),
						"fixture scenario %q: frame decodes", tc.name)
					canonicalizeStopNoticeInput(frame, owner, tc.name, ids)
					paired = append(paired, frame)
				}
				var err error
				inputs.Cases[tc.name], err = json.Marshal(paired)
				require.NoError(t, err)
			}
		})
	}
	// L5: the vitest fixture must equal this producer output (volatile values
	// canonicalized). UPDATE_STOP_NOTICE_INPUTS=1 regenerates it after an
	// intentional producer-shape change; every plain run asserts the pairing
	// so the SPA input cannot drift from Go output. This is input pairing,
	// not the behavioral oracle.
	encoded, err := json.MarshalIndent(inputs, "", "  ")
	require.NoError(t, err)
	fixturePath := filepath.Join("..", "..", "tests", "e2e", "fixtures", "stop-notice-frames.json")
	if os.Getenv("UPDATE_STOP_NOTICE_INPUTS") == "1" {
		require.NoError(t, os.WriteFile(fixturePath, append(encoded, '\n'), 0o600))
	}
	fixture, err := os.ReadFile(fixturePath)
	require.NoError(t, err)
	assert.JSONEq(t, string(encoded), string(fixture), "SPA test INPUTS must stay paired with actual producers; this is not the behavioral oracle")
}

// TestStopNotice_ReadThenSecondStopMakesNewUnreadEntry pins CA ruling
// 2026-12-02 12:33Z: stop_notice carries NO coalesce key. Every failed Stop
// makes its own new unread entry — also after the user read an earlier one
// (§8.3 coalescing is keyed on the producer-supplied key; the Stop producer
// supplies none, so every store write appends a fresh row).
func TestStopNotice_ReadThenSecondStopMakesNewUnreadEntry(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})
	hooks := f.h.buildCancelHooks(f.wc)
	latch := agent.CancelScope{SessionID: owner}

	hooks.OnLatchExpired(latch, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	require.Len(t, stored, 1, "fixture: the first latch expiry stores its entry")
	require.False(t, stored[0].Read, "fixture: the first entry arrives unread")
	first := stored[0]

	// The person reads the first notice in the centre.
	require.NoError(t, f.h.notifStore.MarkRead("stop-helper-owner", first.ID))

	hooks.OnLatchExpired(latch, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	after, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	require.Len(t, after, 2,
		"CA ruling 12:33Z: stop_notice has NO coalesce key — the second failed Stop appends its own entry instead of refreshing the read one in place")
	// ListForUser is newest-first: [0] is the second Stop, [1] the first.
	assert.NotEqual(t, first.ID, after[0].ID, "the second Stop is a NEW entry, never an in-place refresh of the read one")
	assert.False(t, after[0].Read, "the second failed Stop arrives unread")
	assert.True(t, after[1].Read, "the earlier entry keeps its read state")
	assert.Equal(t, first.ID, after[1].ID)
}

// TestStopNotice_SaveFailure_StaysSilent pins CA ruling 2026-12-02 12:33Z
// item 3 for this kind: a save failure keeps the §8.2 step-6 contract — one
// ERROR, no entry, no push. The centre must never tell a person about a
// notification nobody could persist (the generic router pin is
// pkg/notifications/router_test.go::TestRouter_PersistsOrFailsLoudly; this
// makes it concrete for the Stop producer).
func TestStopNotice_SaveFailure_StaysSilent(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	// Make every store WRITE fail deterministically while reads stay healthy:
	// a read-only root rejects Create's atomic temp-file write (EACCES), so
	// the router hits §8.2 step 6 exactly, and ListForUser stays a clean,
	// readable empty store. (A file-as-root also breaks reads with ENOTDIR,
	// which is not a failure mode §8.2 describes.)
	root := filepath.Join(t.TempDir(), "notifications")
	require.NoError(t, os.MkdirAll(root, 0o700))
	require.NoError(t, os.Chmod(root, 0o500))
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	f.h.notifStore = notifications.NewStore(root)
	owner := f.newChat(t)

	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})

	frames := drainStopNoticeInputs(t, f)
	assert.Empty(t, frames, "§8.2 step 6: a failed store write pushes NOTHING — no notification_created frame may fire")
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "§8.2 step 6: a failed store write leaves no entry")
}

// drainStopNoticeInputs collects every frame currently queued on the fixture's
// connection send channel.
func drainStopNoticeInputs(t *testing.T, f *stopHelperApprovalFixture) []any {
	t.Helper()
	frames := make([]any, 0)
	for {
		select {
		case raw := <-f.wc.sendCh:
			frames = append(frames, raw)
		default:
			return frames
		}
	}
}

// not-wire-format: test-input container only; each frame comes from the
// actual gateway producer. These are INPUTS to the SPA store tests, not
// expected UI-state values copied from implementation.
type stopNoticeConsumerInputs struct {
	OwnerSessionID string                     `json:"owner_session_id"`
	Cases          map[string]json.RawMessage `json:"cases"`
}

// canonicalizeStopNoticeInput normalizes only the volatile identity, time and
// store-revision values of a captured frame so the pairing compares the
// producer's classification, severity, body, target and carrier shape.
// Notification ids map to the fixture's per-scenario letter suffixes, the
// recipient's random session id maps to the fixture's fixed owner id, and
// created_at_ms pins to the fixture stamp. Store revisions are volatile
// plumbing (§8.4.1) whose value depends on the generating store's history, so
// they pin to 1; the SPA tests never assert them.
func canonicalizeStopNoticeInput(value any, owner, name string, ids map[string]string) {
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			canonicalizeStopNoticeInput(child, owner, name, ids)
		}
	case map[string]any:
		for key, child := range item {
			switch key {
			case "session_id":
				if child == owner {
					item[key] = "stop-notice-owner"
				}
			case "id":
				if id, ok := child.(string); ok {
					if _, exists := ids[id]; !exists {
						ids[id] = name + "-" + string(rune('a'+len(ids)))
					}
					item[key] = ids[id]
				}
			case "created_at_ms", "updated_at_ms":
				item[key] = float64(1792645200000)
			case "revision":
				if _, ok := child.(float64); ok {
					item[key] = float64(1)
				}
			default:
				canonicalizeStopNoticeInput(child, owner, name, ids)
			}
		}
	}
}
