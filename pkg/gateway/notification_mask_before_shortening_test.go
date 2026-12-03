// notification_mask_before_shortening_test.go — brief-17 RED for security
// finding S2 (security-lead round-1 F2): truncating before masking exposes
// registered-secret fragments. The producers shorten external text
// (approval command summary, goal-pause reason, goal-outcome text) BEFORE
// the router's masking pass sees it, so a registered secret that straddles
// the shortening boundary is cut into an unrecognisable fragment that is
// saved and delivered.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §15.1: the masking contract applies "in this order, before persistence
//     and before the wire" — M1 (registered values) must see the COMPLETE
//     external text. The security closure requirement states it directly:
//     mask the complete external text before shortening, while retaining the
//     final masking boundary before persistence and delivery.
//   - §15.1 D81 (the same order principle for provider responses): masking
//     runs over the whole text before any selection or line-taking — a
//     registered value split by the application itself is masked whole.
//   - This is NOT the accepted D82 limit: the full registered secret was
//     available to the producer; the application removed the information
//     needed to recognise it.
//   - Fragment oracle (DS-SEC row 15's strength): no substring of 4 or more
//     characters of the secret survives on any carrier; `[redacted]` does.
//
// The producers are driven as production drives them (gateway_boot.go wires
// these exact functions), through the real handler, agent loop, notification
// store, masker, emitter, tap and WS forwarder connection. The only fixture
// is the event text itself.
package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// s2Secret is DS-SEC row 15's registered value: 15 characters, no known key
// prefix, shorter than M6's 24 — so ONLY the registered-value rules (M1/M2)
// can mask it, which is what makes the test die exactly when masking stops
// seeing the complete text.
const s2Secret = "AbC123xyz987Qwe"

// s2SecretWindows returns every substring of four or more characters of the
// secret — the DS-SEC fragment oracle ("no substring of 4 or more
// characters of the value appears").
func s2SecretWindows(secret string) []string {
	r := []rune(secret)
	var out []string
	for n := len(r); n >= 4; n-- {
		for i := 0; i+4 <= n; i++ {
			out = append(out, string(r[i:i+n]))
		}
	}
	return out
}

// s2AssertNoSecretWindow fails as soon as any fragment of the secret of four
// or more characters survives in text.
func s2AssertNoSecretWindow(t *testing.T, text, secret, where string) {
	t.Helper()
	for _, w := range s2SecretWindows(secret) {
		require.NotContains(t, text, w,
			"%s: a fragment of the registered secret survives (window %q) — §15.1: the complete external text must be masked BEFORE the producer shortens it (S2/F2)", where, w)
	}
}

// s2Fixture is one real producer stack: real config (with the secret
// registered through the real boot step, ADR-004 step 6), real agent loop,
// real handler with the notification store wired, a real owner-stamped chat
// session (§8.1 R1) and the recipient's own WS connection carrying the
// delivered frames.
type s2Fixture struct {
	cfg    *config.Config
	al     *agent.AgentLoop
	h      *WSHandler
	store  *notifications.Store
	sess   string
	frames chan []byte
}

func s2NewFixture(t *testing.T, kinds ...string) *s2Fixture {
	t.Helper()
	cfg := producersConfig()
	cfg.RegisterSensitiveValues([]string{s2Secret})
	t.Cleanup(func() {
		logger.SetSensitiveMaskValues(nil)
		logger.SetSensitiveValueReplacer(nil)
	})
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, producersIdleProvider{})
	h := newWSHandler(msgBus, al, "")
	store := notifications.NewStore(t.TempDir())
	h.notifStore = store
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "fixture: the chat session must be created")
	owner := "dana"
	require.NoError(t, al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{Owner: &owner}),
		"fixture: stamp the session owner (§8.1 R1)")
	producersEnable(t, store, "dana", kinds...)
	producersEnable(t, store, "bob", kinds...)
	wc, frames := makeForwarderTestConn(256)
	wc.userID = "dana"
	al.SetEventSyncTap(func(event agent.Event) { forwardStopTestEvent(h, wc, event) })
	return &s2Fixture{cfg: cfg, al: al, h: h, store: store, sess: meta.ID, frames: frames}
}

// s2EntryFor reads the recipient's stored entry for one kind + coalesce key.
func s2EntryFor(t *testing.T, f *s2Fixture, user, kind, key string) notifications.Notification {
	t.Helper()
	var found notifications.Notification
	require.Eventually(t, func() bool {
		for _, e := range producersEntryFor(t, f.store, user) {
			if e.Type == kind && e.CoalesceKey == key {
				found = e
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "the producer stored the centre entry")
	return found
}

// s2WaitCreatedFrame drains the connection until the entry's created frame
// arrives (§8.2 step 7) and returns it.
func s2WaitCreatedFrame(t *testing.T, f *s2Fixture, entryID string) generated.NotificationCreatedFrame {
	t.Helper()
	var found *generated.NotificationCreatedFrame
	require.Eventually(t, func() bool {
		for {
			select {
			case raw := <-f.frames:
				var head struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(raw, &head) != nil {
					continue
				}
				if head.Type != string(generated.WsFrameTypeNotificationCreated) {
					continue
				}
				var fr generated.NotificationCreatedFrame
				if json.Unmarshal(raw, &fr) != nil {
					continue
				}
				if fr.Notification.Id == entryID {
					found = &fr
					return true
				}
				continue
			default:
			}
			return false
		}
	}, 5*time.Second, 10*time.Millisecond,
		"§8.2 step 7: the stored entry's created frame reaches the recipient's connection")
	return *found
}

// s2AssertEntryAndFrame runs the fragment oracle on both carriers of one
// producer's output: the persisted entry (title and body) and the delivered
// created frame. wantMasked also requires the `[redacted]` replacement.
func s2AssertEntryAndFrame(t *testing.T, f *s2Fixture, kind, key, secret string, wantMasked bool) notifications.Notification {
	t.Helper()
	entry := s2EntryFor(t, f, "dana", kind, key)
	s2AssertNoSecretWindow(t, entry.Title, secret, kind+" persisted title")
	s2AssertNoSecretWindow(t, entry.Body, secret, kind+" persisted body")
	if wantMasked {
		require.Contains(t, entry.Body, "[redacted]",
			"§15.1: the masked value's replacement is present in the persisted body")
	}
	frame := s2WaitCreatedFrame(t, f, entry.ID)
	require.Equal(t, entry.ID, frame.Notification.Id,
		"the frame carries the stored entry, not a rebuilt one")
	s2AssertNoSecretWindow(t, frame.Notification.Title, secret, kind+" delivered title")
	if frame.Notification.Body != nil {
		s2AssertNoSecretWindow(t, *frame.Notification.Body, secret, kind+" delivered body")
	}
	if wantMasked && frame.Notification.Body != nil {
		require.Contains(t, *frame.Notification.Body, "[redacted]",
			"§15.1: the delivered frame carries the masked text")
	}
	return entry
}

// TestProducersMaskRegisteredSecretBeforeShortening_S2 — the three landing-1
// producers that shorten external text, each with a registered secret
// straddling its shortening boundary, plus an ordinary-text control proving
// masking touched nothing else.
func TestProducersMaskRegisteredSecretBeforeShortening_S2(t *testing.T) {
	const boundaryFill = "x" // repeated to push the secret across the boundary

	t.Run("approval_command_summary", func(t *testing.T) {
		f := s2NewFixture(t, "approval_requested")
		// 109 fill runes + one space + the 15-char secret: the command
		// summary's shortening boundary cuts INSIDE the secret, so the
		// unmasked pipeline hands the masker a fragment (S2's own fixture).
		cmd := strings.Repeat(boundaryFill, 109) + " " + s2Secret
		entry := &approvalEntry{
			ApprovalID: "appr_s2_command",
			ToolCallID: "call_s2_command",
			ToolName:   "bash",
			Args:       map[string]any{"command": cmd},
			AgentID:    "mia",
			SessionID:  f.sess,
		}
		f.h.notifyApprovalRequested(entry, approvalContext{RootSessionID: f.sess, WorkspaceID: "ws-s2"})
		s2AssertEntryAndFrame(t, f, notifications.TypeApprovalRequested, "approval:appr_s2_command", s2Secret, true)

		// Ordinary-text control: the same shape without the secret. The
		// head words must survive unchanged and no replacement may appear —
		// masking recognised no shape in ordinary text (§15.1 D82's flip
		// side) and shortening still applied.
		ctrl := &approvalEntry{
			ApprovalID: "appr_s2_ctrl",
			ToolCallID: "call_s2_ctrl",
			ToolName:   "bash",
			Args:       map[string]any{"command": "monthly deploy summary " + strings.Repeat(boundaryFill, 109)},
			AgentID:    "mia",
			SessionID:  f.sess,
		}
		f.h.notifyApprovalRequested(ctrl, approvalContext{RootSessionID: f.sess, WorkspaceID: "ws-s2"})
		ctrlEntry := s2EntryFor(t, f, "dana", notifications.TypeApprovalRequested, "approval:appr_s2_ctrl")
		require.Contains(t, ctrlEntry.Body, "monthly deploy summary",
			"the ordinary-text control passes through masking unchanged")
		require.NotContains(t, ctrlEntry.Body, "[redacted]",
			"the control contains no masking replacement")
	})

	t.Run("goal_paused_reason", func(t *testing.T) {
		f := s2NewFixture(t, "goal_paused")
		paused := goalPausedNotifier(f.store, f.al, func() *config.Config { return f.cfg })
		paused(agent.GoalPausedEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_paused",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			Owner:     "dana",
			Reason:    strings.Repeat(boundaryFill, 150) + " " + s2Secret,
		})
		s2AssertEntryAndFrame(t, f, notifications.TypeGoalPaused, "goal_paused:goal_s2_paused", s2Secret, true)

		paused(agent.GoalPausedEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_paused_ctrl",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			Owner:     "dana",
			Reason:    "monthly deploy summary " + strings.Repeat(boundaryFill, 150),
		})
		ctrl := s2EntryFor(t, f, "dana", notifications.TypeGoalPaused, "goal_paused:goal_s2_paused_ctrl")
		require.Contains(t, ctrl.Body, "monthly deploy summary",
			"the ordinary-text control passes through masking unchanged")
		require.NotContains(t, ctrl.Body, "[redacted]",
			"the control contains no masking replacement")
	})

	t.Run("goal_outcome_text", func(t *testing.T) {
		f := s2NewFixture(t, "goal_reached")
		outcome := goalOutcomeNotifier(f.store, f.al, func() *config.Config { return f.cfg }, f.al.ResolveSessionStore)
		outcome(agent.GoalOutcomeEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_outcome",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			GoalText:  strings.Repeat(boundaryFill, 150) + " " + s2Secret,
			Ending:    generated.GoalOutcomeEndingMet,
		})
		s2AssertEntryAndFrame(t, f, notifications.TypeGoalReached, "goal:goal_s2_outcome", s2Secret, true)

		outcome(agent.GoalOutcomeEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_outcome_ctrl",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			GoalText:  "monthly deploy summary " + strings.Repeat(boundaryFill, 150),
			Ending:    generated.GoalOutcomeEndingMet,
		})
		ctrl := s2EntryFor(t, f, "dana", notifications.TypeGoalReached, "goal:goal_s2_outcome_ctrl")
		require.Contains(t, ctrl.Body, "monthly deploy summary",
			"the ordinary-text control passes through masking unchanged")
		require.NotContains(t, ctrl.Body, "[redacted]",
			"the control contains no masking replacement")
	})
}

// TestRegisteredSplitLine_MaskedThroughRealProducer_Row15 — DS-SEC row 15 /
// D81: a registered value split by a line break is masked whole (M2), driven
// through a real landing-1 producer (the task producer, as §8.1 wires it).
// The oracle is row 15's: no substring of 4 or more characters of the value
// on the entry or the delivered frame, and `[redacted]` present. The broader
// six-surface T-51 campaign stays a separate, explicit campaign.
func TestRegisteredSplitLine_MaskedThroughRealProducer_Row15(t *testing.T) {
	f := s2NewFixture(t, "task_failed")
	hook := taskNotifier(f.store, f.al, func() *config.Config { return f.cfg })
	hook(agent.TaskNotificationEvent{
		Kind:        generated.NotificationKindTaskFailed,
		TaskID:      "task-row15",
		TaskTitle:   "nightly report\nAbC123x\nyz987Qwe\nfor staging",
		WorkspaceID: "ws-row15",
		Cause:       "the split-line run failed:\nAbC123x\nyz987Qwe\nremained in the response",
		AgentID:     "mia",
	})
	s2AssertEntryAndFrame(t, f, notifications.TypeTaskFailed, "task:task-row15", s2Secret, true)
}
