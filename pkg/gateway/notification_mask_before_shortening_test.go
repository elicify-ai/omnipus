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
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// s2Secret is DS-SEC row 15's registered value: 15 characters, no known key
// prefix, shorter than M6's 24 — so ONLY the registered-value rules (M1/M2)
// can mask it, which is what makes the test die exactly when masking stops
// seeing the complete text.
const s2Secret = "AbC123xyz987Qwe"

// s2SecretWindows returns every substring of four or more characters of the
// secret — the DS-SEC fragment oracle ("no substring of 4 or more
// characters of the value appears"). Fixed per R5-QA-1 (security-lead round
// 5): the old loop bounded starts by `i+4 <= n` while slicing `r[i:i+n]`,
// so at each length it enumerated only the leading windows and MISSED the
// suffix ones — a leak like `[redacted]7Qwe` passed the oracle.
func s2SecretWindows(secret string) []string {
	r := []rune(secret)
	var out []string
	for n := 4; n <= len(r); n++ {
		for i := 0; i+n <= len(r); i++ {
			out = append(out, string(r[i:i+n]))
		}
	}
	return out
}

// s2SurvivingSecretWindows returns the windows of four or more characters of
// the secret that survive in text — the pure half of the fragment oracle, so
// tests can prove the oracle itself flags a shape without a test exiting
// (R5-QA-1's negative control).
func s2SurvivingSecretWindows(text, secret string) []string {
	var out []string
	for _, w := range s2SecretWindows(secret) {
		if strings.Contains(text, w) {
			out = append(out, w)
		}
	}
	return out
}

// s2AssertNoSecretWindow fails as soon as any fragment of the secret of four
// or more characters survives in text.
func s2AssertNoSecretWindow(t *testing.T, text, secret, where string) {
	t.Helper()
	for _, w := range s2SurvivingSecretWindows(text, secret) {
		require.Fail(t, "a fragment of the registered secret survives",
			"%s: window %q survived — §15.1: the complete external text must be masked BEFORE the producer shortens it (S2/F2)", where, w)
	}
}

// TestS2SecretWindows_CoverEverySubstringAndFlagSuffixLeaks_R5QA1 — the
// R5-QA-1 negative control: the fragment oracle must enumerate EVERY
// substring of four or more characters (including the suffix windows the old
// loop missed) and must therefore flag `[redacted]7Qwe`. This row tests the
// helper, not the product: it is green by construction on any cut and stays
// as the guard that keeps the oracle's strength claim true.
func TestS2SecretWindows_CoverEverySubstringAndFlagSuffixLeaks_R5QA1(t *testing.T) {
	windows := s2SecretWindows(s2Secret)
	runes := []rune(s2Secret)
	for n := 4; n <= len(runes); n++ {
		for i := 0; i+n <= len(runes); i++ {
			require.Contains(t, windows, string(runes[i:i+n]),
				"R5-QA-1: the fragment oracle enumerates every ≥4-rune substring (missed window at offset %d, length %d)", i, n)
		}
	}
	// The leak shape the old helper missed: the masked marker followed by the
	// secret's final four characters. The oracle must flag it.
	require.NotEmpty(t, s2SurvivingSecretWindows("[redacted]"+string(runes[len(runes)-4:]), s2Secret),
		"R5-QA-1: the fragment oracle fails on `[redacted]7Qwe` — the suffix window must be enumerated and matched")
	// And the whole-secret control stays quiet on a properly masked body.
	require.Empty(t, s2SurvivingSecretWindows("[redacted]", s2Secret),
		"the fragment oracle must not flag the marker alone")
}

// s2AssertNoPartialMarker fails when text contains a "[" that does not begin
// the COMPLETE `[redacted]` marker. The fixture vocabulary has no brackets of
// its own, so this catches every truncated-marker shape a §13.6 cut can
// produce — "[redac…", "[redacted" with the closing bracket cut off — the
// defect the §13.6-bounded goal bodies must never show (test-side fix A,
// team-lead 2026-12-03).
func s2AssertNoPartialMarker(t *testing.T, text, where string) {
	t.Helper()
	for i := 0; i < len(text); i++ {
		if text[i] != '[' {
			continue
		}
		require.True(t, strings.HasPrefix(text[i:], "[redacted]"),
			"%s: a PARTIAL masking marker appears where the §13.6 bound cut the text — the marker must be shown whole or dropped whole (S2 fix A)", where)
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
		// §13.6 bounds the goal_paused body to the reason at 160 code points
		// (goalPausedReason truncates with a trailing …), and §15.1 requires
		// masking the COMPLETE reason BEFORE that bound applies. Two
		// geometries (test-side fix A — the old single 150-rune case masked
		// to 161 code points, where no whole marker can fit and the fixed
		// pipeline rightly drops it, making the old marker assertion
		// unsatisfiable):
		//
		//  1. marker fits — 148 fill runes + space + the 15-char secret:
		//     masking first yields 148+1+10 = 159 code points, INSIDE the
		//     bound, so the whole `[redacted]` marker must be present.
		//  2. marker would cross — 150 fill runes: masking first yields 161
		//     code points and the 160th-code-point cut falls inside the
		//     marker; the bounded body must then carry no PARTIAL marker and
		//     no ≥4-char secret fragment.
		//
		// Both are red on the unfixed base for the same right reason:
		// shortening first cuts INSIDE the raw secret (164/166 code points
		// of raw text vs the 160 bound), leaving a fragment the masker no
		// longer recognises.
		paused(agent.GoalPausedEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_paused",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			Owner:     "dana",
			Reason:    strings.Repeat(boundaryFill, 148) + " " + s2Secret,
		})
		fitsEntry := s2AssertEntryAndFrame(t, f, notifications.TypeGoalPaused, "goal_paused:goal_s2_paused", s2Secret, true)
		require.LessOrEqual(t, len([]rune(fitsEntry.Body)), 160,
			"§13.6: the goal_paused body stays inside the 160-code-point bound")

		paused(agent.GoalPausedEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_paused_bound",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			Owner:     "dana",
			Reason:    strings.Repeat(boundaryFill, 150) + " " + s2Secret,
		})
		bound := s2EntryFor(t, f, "dana", notifications.TypeGoalPaused, "goal_paused:goal_s2_paused_bound")
		s2AssertNoSecretWindow(t, bound.Title, s2Secret, "goal_paused bounded title")
		s2AssertNoSecretWindow(t, bound.Body, s2Secret, "goal_paused bounded body")
		s2AssertNoPartialMarker(t, bound.Body, "goal_paused bounded body")
		require.LessOrEqual(t, len([]rune(bound.Body)), 160,
			"§13.6: the bounded body stays inside the 160-code-point limit")
		boundFrame := s2WaitCreatedFrame(t, f, bound.ID)
		s2AssertNoSecretWindow(t, boundFrame.Notification.Title, s2Secret, "goal_paused bounded delivered title")
		if boundFrame.Notification.Body != nil {
			s2AssertNoSecretWindow(t, *boundFrame.Notification.Body, s2Secret, "goal_paused bounded delivered body")
			s2AssertNoPartialMarker(t, *boundFrame.Notification.Body, "goal_paused bounded delivered body")
		}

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
		// The goal_outcome body is the goal text bounded to ≤160 characters
		// (§13.6; goalOutcomeBodyMaxRunes) — the same two geometries as
		// goal_paused_reason above (test-side fix A).
		outcome(agent.GoalOutcomeEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_outcome",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			GoalText:  strings.Repeat(boundaryFill, 148) + " " + s2Secret,
			Ending:    generated.GoalOutcomeEndingMet,
		})
		fitsEntry := s2AssertEntryAndFrame(t, f, notifications.TypeGoalReached, "goal:goal_s2_outcome", s2Secret, true)
		require.LessOrEqual(t, len([]rune(fitsEntry.Body)), 160,
			"§13.6: the goal_outcome body stays inside the 160-character bound")

		outcome(agent.GoalOutcomeEvent{
			SessionID: f.sess,
			GoalID:    "goal_s2_outcome_bound",
			AgentID:   "mia",
			ChatTitle: "S2 chat",
			GoalText:  strings.Repeat(boundaryFill, 150) + " " + s2Secret,
			Ending:    generated.GoalOutcomeEndingMet,
		})
		bound := s2EntryFor(t, f, "dana", notifications.TypeGoalReached, "goal:goal_s2_outcome_bound")
		s2AssertNoSecretWindow(t, bound.Title, s2Secret, "goal_outcome bounded title")
		s2AssertNoSecretWindow(t, bound.Body, s2Secret, "goal_outcome bounded body")
		s2AssertNoPartialMarker(t, bound.Body, "goal_outcome bounded body")
		require.LessOrEqual(t, len([]rune(bound.Body)), 160,
			"§13.6: the bounded body stays inside the 160-character limit")
		boundFrame := s2WaitCreatedFrame(t, f, bound.ID)
		s2AssertNoSecretWindow(t, boundFrame.Notification.Title, s2Secret, "goal_outcome bounded delivered title")
		if boundFrame.Notification.Body != nil {
			s2AssertNoSecretWindow(t, *boundFrame.Notification.Body, s2Secret, "goal_outcome bounded delivered body")
			s2AssertNoPartialMarker(t, *boundFrame.Notification.Body, "goal_outcome bounded delivered body")
		}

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

// TestRegisteredSplitLinePlanTitleMaskedOnAllTransitions_Row15Plan — the
// R5-ROW15-PLAN row (security-lead round 5): the row-15 split-line leak is
// not task-specific. planStateNotifier formats the plan title with %q BEFORE
// the router's masking pass, so a registered secret split across lines in a
// plan title is cut into unrecognisable fragments — Plan.normalize permits
// internal newlines, and the notifier is wired to every plan state change
// (gateway_boot.go::setupPlans).
//
// Oracle: the same §15.1 order as the task row — M1/M2 must see the COMPLETE
// title before the producer formats it; no substring of 4 or more characters
// of the secret may survive on the stored entry or the delivered frame, and
// `[redacted]` must be present. All three producing transitions are driven
// through the real producer function, exactly as gateway_boot wires it:
// start (StateRunning, no previous start), completion (StateDone) and
// failure (StateFailed with a non-user-stop reason).
func TestRegisteredSplitLinePlanTitleMaskedOnAllTransitions_Row15Plan(t *testing.T) {
	splitTitle := "nightly report\nAbC123x\nyz987Qwe\nfor staging"
	for _, tc := range []struct {
		name          string
		state         plan.State
		prevStartedAt string
		failedReason  plan.FailedReason
		kind          string
		key           string
	}{
		{"start", plan.StateRunning, "", "", notifications.TypeTaskStarted, ""},
		{"completion", plan.StateDone, "2026-12-02T00:00:00Z", "", notifications.TypeTaskFinished, "plan:plan-row15-completion"},
		{"failure", plan.StateFailed, "2026-12-02T00:00:00Z", plan.FailedReasonJudgeRoundsExhausted, notifications.TypeTaskFailed, "plan:plan-row15-failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := s2NewFixture(t, "task_started", "task_finished", "task_failed")
			notifier := planStateNotifier(f.store, f.al, func() *config.Config { return f.cfg })
			p := &plan.Plan{
				ID:           "plan-row15-" + tc.name,
				WorkspaceID:  "ws-row15-plan",
				Title:        splitTitle,
				OwnerAgentID: "mia",
				State:        tc.state,
				FailedReason: tc.failedReason,
			}
			notifier(p, tc.state, tc.prevStartedAt)
			// Plan notifications carry a TITLE only: §13.6 defines no body
			// for task started/finished (the grouped row's body column
			// belongs to task_failed) and planStateNotifier sets none. The
			// marker is therefore required in the persisted and delivered
			// TITLE; every fragment check stays on title and body
			// (team-lead test-side fix, 2026-12-03).
			entry := s2EntryFor(t, f, "dana", tc.kind, tc.key)
			s2AssertNoSecretWindow(t, entry.Title, s2Secret, tc.kind+" persisted title")
			s2AssertNoSecretWindow(t, entry.Body, s2Secret, tc.kind+" persisted body")
			require.Contains(t, entry.Title, "[redacted]",
				"§15.1: the masked title's replacement is present — plan notifications carry a title only")
			frame := s2WaitCreatedFrame(t, f, entry.ID)
			require.Equal(t, entry.ID, frame.Notification.Id,
				"the frame carries the stored entry, not a rebuilt one")
			s2AssertNoSecretWindow(t, frame.Notification.Title, s2Secret, tc.kind+" delivered title")
			require.Contains(t, frame.Notification.Title, "[redacted]",
				"§15.1: the delivered frame carries the masked title")
			if frame.Notification.Body != nil {
				s2AssertNoSecretWindow(t, *frame.Notification.Body, s2Secret, tc.kind+" delivered body")
			}
		})
	}
}
