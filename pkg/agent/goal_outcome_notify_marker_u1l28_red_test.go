// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// U1L-28 RED (epic #1604 notifications): a session goal's notification-centre
// entry body must show "[redacted]" where a registered credential value was —
// notifications spec §15.1 rules M1/M2 (the whole registered value, also
// whitespace-split, → "[redacted]"), applied to every notification title/body
// before persistence by the router (§8.2 step 5), with the goal_reached /
// goal_given_up body being the goal text (§13.6). Today
// pkg/agent/goal_outcome.go::recordGoalOutcome runs the goal text through
// filterWakeText first, and pkg/config/security.go::sensitiveReplacementPairs
// rewrites the value to "[FILTERED]" — the log filter's marker — before the
// notification masker (pkg/logger/mask.go::MaskSecretTextOrFailure) ever sees
// the text, so the wrong marker is stored. This test drives the real path:
//
//	goal record → recordGoalOutcome → filterWakeText → notify hook
//	  → notifications.Store.Notify (the §8.2 producer path, maskEventText)
//	  → the stored entry, read back from the store
//
// The secret is a synthetic 16-character value registered through the
// product's boot setter (config.RegisterSensitiveValues — credential boot
// order: RegisterSensitiveValues before Start; it publishes both the log
// replacer and the notification masker's M1/M2 set from one value list).
// Never a real secret.
package agent

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// u1l28Secret is the synthetic registered credential value under test. Every
// 4-character window mixes letter cases and digits so no window can occur in
// ordinary prose, a timestamp or an id: the no-fragment sweep below cannot
// fire by accident.
const u1l28Secret = "qx7V2mZk91PrW4td"

// TestGoalOutcomeNotify_U1L28_BodyShowsRedactedMarkerForRegisteredValue pins
// the stored centre-entry body marker for both outcome kinds that produce an
// entry. Expected today (pre-fix): RED on the "[redacted]" equality and on the
// "no [FILTERED]" assertion for both kinds. The no-fragment sweep must stay
// green: a fragment of the value in the stored body would be a leak — a
// different and more severe finding than this marker defect — and the test
// stops on it.
func TestGoalOutcomeNotify_U1L28_BodyShowsRedactedMarkerForRegisteredValue(t *testing.T) {
	t.Run("goal_reached met ending", func(t *testing.T) {
		u1l28OutcomeBodyMarker(t, generated.GoalOutcomeEndingMet,
			notifications.TypeGoalReached, "Goal reached in an untitled chat")
	})
	t.Run("goal_given_up rounds_exhausted ending", func(t *testing.T) {
		u1l28OutcomeBodyMarker(t, generated.GoalOutcomeEndingRoundsExhausted,
			notifications.TypeGoalGivenUp, "Goal given up in an untitled chat")
	})
}

// u1l28OutcomeBodyMarker drives one goal ending through the real agent
// outcome path and asserts the stored entry body marker. The outcome→kind
// mapping and the body slot replay the production receiver's contract
// (pkg/gateway/goal_pause_notify.go::goalOutcomeNotifier: met → goal_reached,
// rounds_exhausted → goal_given_up, body = the goal text): pkg/gateway cannot
// be imported here (it imports pkg/agent), so the hook builds the router
// event itself. The masking the stored body receives is still the production
// masker — pkg/notifications/router.go::maskEventText, the last writer of a
// stored body, calls the same pkg/logger MaskSecretTextOrFailure the gateway
// producer and the router share.
func u1l28OutcomeBodyMarker(
	t *testing.T, ending generated.GoalOutcomeEnding, wantKind string, wantTitle string,
) {
	t.Helper()

	// §13.6: the body is the goal text. 54 runes — far below both truncation
	// caps on this path (the 1 MiB filterWakeText bound and the 160-rune
	// goalOutcomeBodyMaxRunes), so no cut can split or hide the value.
	prompt := "Rotate the deploy key " + u1l28Secret + " before Monday."
	// §15.1 M1/M2 + §13.6: the value, whole, reads as "[redacted]"; the rest
	// of the goal text is preserved verbatim.
	wantBody := "Rotate the deploy key [redacted] before Monday."

	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, func(cfg *config.Config) {
		// The shipped Tools defaults (pkg/config/defaults.go::defaultToolsConfig:
		// FilterSensitiveData true, FilterMinLength 8) — a bare config literal
		// carries the zero value, and with filtering off this test would pass
		// for the wrong reason (the raw value would reach the router masker).
		cfg.Tools.FilterSensitiveData = true
		cfg.Tools.FilterMinLength = 8
		// The product's own boot registration (credential boot order:
		// RegisterSensitiveValues before Start) on the config this loop will
		// hold, before the loop is constructed.
		cfg.RegisterSensitiveValues([]string{u1l28Secret})
	})
	// Restore the process-wide masking set this registration published.
	t.Cleanup(func() { al.GetConfig().RegisterSensitiveValues(nil) })

	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "native-agent")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// The §8.2 receiver boundary: a real per-test notification store; the
	// recipient follows rule R1 (the goal session's owner, readable).
	centre := notifications.NewStore(filepath.Join(t.TempDir(), "notifications"))
	const recipient = "u1l28-recipient"
	// The goal kinds ship notify-off in the catalogue (§6 rows: DefaultNotify
	// false); the account that received the U1L-28 entry has the switch on.
	// Turn it on for the recipient through the preferences API (§9.1), the
	// setup step every notification-producer fixture applies.
	on := true
	if _, uerr := centre.UpdatePreferences(recipient, notifications.PreferencesUpdate{
		BaseRevision: centre.Preferences(recipient).Revision,
		Global:       map[string]notifications.SwitchPatch{wantKind: {Notify: &on}},
	}, func(string) bool { return true }); uerr != nil {
		t.Fatalf("setup: the notify switch must turn on for %s: %v", recipient, uerr)
	}
	al.SetGoalOutcomeHook(func(ev GoalOutcomeEvent) {
		deliveries := centre.Notify(notifications.Event{
			Kind:        wantKind,
			Title:       wantTitle,
			Body:        strings.TrimSpace(ev.GoalText),
			Target:      notifications.Target{Screen: notifications.ScreenChat, SessionID: ev.SessionID},
			CoalesceKey: "goal:" + ev.GoalID,
			AgentID:     ev.AgentID,
			Audience: notifications.Audience{
				Scope: notifications.AudienceSession, Owner: recipient, OwnerReadable: true,
			},
		})
		if len(deliveries) == 0 {
			t.Errorf("hook: Store.Notify stored nothing for kind %q — harness precondition broken", wantKind)
		}
	})

	rec := &goal.Goal{GoalID: "u1l28-" + wantKind, Prompt: prompt, Round: 2, MaxRounds: 3}
	err = al.recordGoalOutcome(al.GetSessionStore(), meta.ID, rec, time.Now().UTC(), goalOutcomeInput{
		ending:     ending,
		roundsUsed: 2,
		maxRounds:  3,
		agentID:    "native-agent",
	})
	if err != nil {
		t.Fatalf("recordGoalOutcome: %v", err)
	}

	// The stored entry, read back from the store — not the in-memory frame.
	stored, err := centre.ReadAll(recipient)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("centre entries = %d, want exactly 1 (one producer call, §8.2)", len(stored))
	}
	entry := stored[0].Item
	if entry == nil {
		t.Fatal("stored entry carries no item")
	}
	if entry.Type != wantKind {
		t.Fatalf("stored entry type = %q, want %q", entry.Type, wantKind)
	}
	body := entry.Body

	// Leak guard, checked first: any fragment of the value of 4 or more
	// characters in the stored body is a secret leak, not this finding —
	// stop the run if it ever fires.
	for n := 4; n <= len(u1l28Secret); n++ {
		for i := 0; i+n <= len(u1l28Secret); i++ {
			if frag := u1l28Secret[i : i+n]; strings.Contains(body, frag) {
				t.Fatalf("LEAK: stored body contains a %d-character fragment of the registered value (%q) — stop and report; this is not the marker defect", n, frag)
			}
		}
	}

	// §15.1 M1/M2 + §8.2 step 5 + §13.6: the whole value reads as "[redacted]".
	if body != wantBody {
		t.Errorf("stored %s body = %q, want %q (§15.1 M1: the registered value becomes [redacted] in notification text; §13.6: body = the goal text)",
			wantKind, body, wantBody)
	}
	// The log filter's marker must not survive into a centre entry.
	if strings.Contains(body, "[FILTERED]") {
		t.Errorf("stored %s body contains [FILTERED] — the agent filter's marker; §15.1 M1/M2 require [redacted]", wantKind)
	}
}
