package gateway

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestCascade_PartialReported_FrameAndChannel(t *testing.T) {
	// Reconciled to landing 2's D68 (brief 18 item 2): stop_notice is
	// removed from the centre (§6, §16, C3/N13), and the PARTIAL Stop
	// outcome — one of the §13.2 Stop outcome classes — becomes a Warning
	// system line in the chat where Stop was pressed (§11.2's row: text is
	// the §13.2 Stop-line sentence; "the line exists only in the chat where
	// Stop was pressed"). ADR-091 WP-D's "exactly one line on the
	// originating channel: 'stopped 3 of 5; 2 unreachable'" is superseded:
	// the originating chat now gets the frozen §13.2 partial sentence, and
	// the old centre summary text survives only in the REST delete guard
	// (cancelIncompleteSubtreeSummary, pinned below by
	// TestCancelIncompleteSubtreeSummary_CoversStillRunningNodes).
	// The cancel-stage facts stay on the session hub, and the notice must
	// never replay as a terminal chat error.
	f := newStopHelperApprovalFixture(t)
	h, wc := f.h, f.wc
	// I-b hub binding (the real browser connection that opened the Stop
	// chat): under D68 the line goes through the chat's session hub only,
	// so the fixture's connection must be bound to it to receive the line —
	// an unbound tab correctly receives nothing.
	bindTestConnToSession(h, "root", "root", wc)
	report := steer.CancelReport{
		Reached:                []string{"root", "a", "c"},
		Unreachable:            []steer.UnreachableSession{{ID: "b", Reason: "unreadable"}, {ID: "d", Reason: "missing edge"}},
		SkippedNewerGeneration: []string{"revived"},
		SkippedTerminal:        []string{"done"},
	}

	h.sendCancelReportFrame(wc, "root", "detached", report)
	h.sendCancelPartialNotice(wc, "root", report)

	// Stage facts are numbered once in the session journal. The notice must
	// never replay as a terminal error against a later chat turn.
	hub := h.hubs.lookup("root")
	if hub == nil {
		t.Fatal("the Stop report must be published through the session hub")
	}
	if got := len(journalFramesOfType(t, hub, "cancel_stage")); got != 1 {
		t.Fatalf("journaled cancel_stage frames = %d, want 1", got)
	}
	if got := len(journalFramesOfType(t, hub, "error")); got != 0 {
		t.Fatalf("terminal chat errors for an operational notice = %d, want 0", got)
	}
	// D68: the centre stores nothing for a Stop outcome — the own-action
	// rule (D31) made visible; stop_notice left the centre in landing 2.
	stored, err := h.notifStore.ListForUser(wc.userID)
	if err != nil || len(stored) != 0 {
		t.Fatalf("centre entries for the partial Stop outcome = %+v, error = %v; §6/§16/D68: stop_notice is removed from the centre", stored, err)
	}

	if len(wc.sendCh) != 2 {
		t.Fatalf("frames sent = %d, want report + exactly one system line", len(wc.sendCh))
	}
	// Unreachable is decoded into an inline id/reason-tagged struct, not
	// steer.UnreachableSession directly: that internal domain type is never
	// itself a wire type (CLAUDE.md contract-first rule) — production code
	// (sendCancelReportFrame) explicitly converts each entry into this same
	// tagged shape before marshaling, so the test decodes the real wire
	// format instead of relying on encoding/json's case-insensitive
	// fallback matching against an untagged struct.
	var frame struct {
		Type        string   `json:"type"`
		SessionID   string   `json:"session_id"`
		Stage       string   `json:"stage"`
		Reached     []string `json:"reached"`
		Unreachable []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"unreachable"`
		SkippedNewerGeneration []string `json:"skipped_newer_generation"`
		SkippedTerminal        []string `json:"skipped_terminal"`
		Partial                bool     `json:"partial"`
	}
	if err := json.Unmarshal(<-wc.sendCh, &frame); err != nil {
		t.Fatalf("decode cancel report: %v", err)
	}
	if frame.Type != "cancel_stage" || frame.SessionID != "root" || frame.Stage != "detached" || !frame.Partial {
		t.Fatalf("cancel report envelope = %+v", frame)
	}
	if !slices.Equal(frame.Reached, report.Reached) || !slices.Equal(frame.SkippedNewerGeneration, report.SkippedNewerGeneration) || !slices.Equal(frame.SkippedTerminal, report.SkippedTerminal) {
		t.Fatalf("cancel report lists = %+v", frame)
	}
	if len(frame.Unreachable) != 2 || frame.Unreachable[0].ID != "b" || frame.Unreachable[1].ID != "d" {
		t.Fatalf("unreachable = %+v", frame.Unreachable)
	}

	// The second frame is the D68 system line: the §11.2 shape (warning,
	// min_level normal, no action) targeted at the chat where Stop was
	// pressed, carrying the frozen §13.2 `partial` sentence — the exact
	// wording is fixed by the spec, not read off the producer.
	line := <-wc.sendCh
	assertStopSystemLine(t, line, "root", "cascade partial")
	var frameLine struct {
		Line struct {
			Text string `json:"text"`
		} `json:"line"`
	}
	if err := json.Unmarshal(line, &frameLine); err != nil {
		t.Fatalf("decode partial system line: %v", err)
	}
	// The fixture reaches 3 and loses 2, so the partial class fires. The
	// line names the partial FAILURE only; "revived" sits in
	// skipped_newer_generation on the frame above (asserted there) and is
	// deliberately absent from the sentence, because a revival that landed
	// after the Stop is a correct outcome, not something the cascade failed
	// to do (ADR-091 D8, "the later instruction wins"). The superseded
	// centre summary text must not come back on this surface.
	if frameLine.Line.Text != stopLinePartial {
		t.Fatalf("partial system line = %q, want the frozen §13.2 partial sentence %q", frameLine.Line.Text, stopLinePartial)
	}
}

// TestCascade_SkippedNewerGenerationAloneIsNotPartial pins WP-D US-1/AS-9,
// whose entire stated outcome is "the registry refuses it, B's generation-2
// turn keeps running, and the report lists B under SkippedNewerGeneration" —
// no `partial: true` and no line on the originating channel. Every `partial`
// sentence in the spec (FR-D-001, US-1/AS-4, the "Partial reported" check,
// the BDD scenario, the integration-boundary table) names the unreachable
// branch and only that.
func TestCascade_SkippedNewerGenerationAloneIsNotPartial(t *testing.T) {
	h := makeMinimalHandler()
	wc, _ := makeForwarderTestConn(4)
	report := steer.CancelReport{
		Reached:                []string{"root", "a"},
		SkippedNewerGeneration: []string{"revived"},
		SkippedTerminal:        []string{"done"},
	}

	h.sendCancelReportFrame(wc, "root", "detached", report)
	h.sendCancelPartialNotice(wc, "root", report)

	if len(wc.sendCh) != 1 {
		t.Fatalf("frames sent = %d, want the report frame and NO partial notice", len(wc.sendCh))
	}
	var frame struct {
		Partial                bool     `json:"partial"`
		SkippedNewerGeneration []string `json:"skipped_newer_generation"`
	}
	if err := json.Unmarshal(<-wc.sendCh, &frame); err != nil {
		t.Fatalf("decode cancel report: %v", err)
	}
	if frame.Partial {
		t.Fatal("partial = true for a cascade that reached everything it was allowed to touch; " +
			"a session the cascade correctly left alone because a newer generation took over is not a partial Stop")
	}
	// The fact is still on the wire — partial:false hides nothing.
	if !slices.Equal(frame.SkippedNewerGeneration, []string{"revived"}) {
		t.Fatalf("skipped_newer_generation = %v, want [revived]", frame.SkippedNewerGeneration)
	}
	if got := cancelPartialSummary(report); got != "" {
		t.Fatalf("partial summary = %q, want empty — there was no partial failure to report", got)
	}
}

func TestCancelPartialSummary_CompleteReportHasNoNotice(t *testing.T) {
	report := steer.CancelReport{Reached: []string{"root", "child"}}
	if got := cancelPartialSummary(report); got != "" {
		t.Fatalf("complete report summary = %q, want empty", got)
	}
}

// TestCancelIncompleteSubtreeSummary_CoversStillRunningNodes guards the OTHER
// question — "could anything under this node still be running?" — which the
// REST delete guard (rest_sessions.go::deleteSession) asks before it destroys
// session data. That guard refuses on unreachable OR skipped-newer-generation
// and puts this string in its 500 body, so a skipped-only cascade must still
// yield a non-empty reason even though it is not `partial`.
func TestCancelIncompleteSubtreeSummary_CoversStillRunningNodes(t *testing.T) {
	clean := steer.CancelReport{Reached: []string{"root", "child"}}
	if got := cancelIncompleteSubtreeSummary(clean); got != "" {
		t.Fatalf("clean cascade summary = %q, want empty", got)
	}

	skippedOnly := steer.CancelReport{
		Reached:                []string{"root", "a"},
		SkippedNewerGeneration: []string{"revived"},
	}
	if got := cancelIncompleteSubtreeSummary(skippedOnly); got == "" {
		t.Fatal("skipped-only cascade summary is empty — the delete refusal would 500 with no reason")
	} else if !strings.Contains(got, "1 already advanced to a newer generation and are still running") {
		t.Fatalf("skipped-only cascade summary = %q, want it to name the still-running count", got)
	}

	both := steer.CancelReport{
		Reached:                []string{"root", "a", "c"},
		Unreachable:            []steer.UnreachableSession{{ID: "b", Reason: "unreadable"}, {ID: "d", Reason: "missing edge"}},
		SkippedNewerGeneration: []string{"revived"},
	}
	const want = "stopped 3 of 5; 2 unreachable; 1 already advanced to a newer generation and are still running"
	if got := cancelIncompleteSubtreeSummary(both); got != want {
		t.Fatalf("combined summary = %q, want %q", got, want)
	}
}
