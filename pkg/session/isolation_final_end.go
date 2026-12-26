package session

// isolation_final_end.go: the texts of the continuation refusals for a
// delegated helper whose isolated copy is gone (#1979, spec "Continuation and
// revival refusals (C-1…C-3, S-1)", FR-015). One builder, so the agent loop's
// shared revival point and the delegate tool's finished-helper redirect branch
// cannot drift apart.

import (
	"fmt"
	"strings"
)

// FinalEndRefusal describes why a helper cannot be continued: its copy was
// removed at a clean final end (C texts), or only part of it is left (S-1).
// It is nil for every other session, isolated or not.
type FinalEndRefusal struct { // not-wire-format: server-only refusal text builder, never serialized
	SessionID string
	// Outcome is "done" or "failed" for a removed copy; empty for S-1.
	Outcome string
	// Folder is the path of the folder a partly removed copy left behind
	// (S-1); empty for a removed copy.
	Folder string
	partly bool
}

// FinalEndRefusalFor returns the refusal for rec, or nil when rec can be
// continued as far as its copy is concerned: a never-isolated session, or one
// whose copy is intact or not created yet.
func FinalEndRefusalFor(rec *LifecycleRecord) *FinalEndRefusal {
	if rec == nil {
		return nil
	}
	if m := rec.IsolationCopyRemoved; m != nil {
		outcome := "failed"
		if m.Outcome == LifecycleCompleted {
			outcome = "done"
		}
		return &FinalEndRefusal{SessionID: rec.SessionID, Outcome: outcome}
	}
	if c := rec.Isolation; c.Survivor() {
		return &FinalEndRefusal{SessionID: rec.SessionID, Folder: c.Path, partly: true}
	}
	return nil
}

// ToolText is the refusal a delegate action shows, without the
// "delegate: <action>: " prefix the tool adds: C-1 for resume and redirect,
// C-2 for steer and respond, S-1 for every action.
func (r *FinalEndRefusal) ToolText(action string) string {
	if r.partly {
		return fmt.Sprintf("session %s keeps only part of its isolated copy (folder %s), so there is nothing to continue in. "+
			"Remove that folder when you no longer need it; a new delegation starts a fresh copy.", r.SessionID, r.Folder)
	}
	advice := "delegate the work again (with isolation, if you want a new copy)."
	switch strings.TrimSpace(action) {
	case "steer", "respond":
		advice = "steer a working helper instead, or delegate new work (with isolation, if you want a new copy)."
	}
	return fmt.Sprintf("session %s finished %s with no changes, so its isolated copy was removed at that final end. "+
		"A final end is final — %s", r.SessionID, r.Outcome, advice)
}

// PersonLine is the chat line a person sees when a direct message cannot wake
// the helper (C-3, or the S-1 person line).
func (r *FinalEndRefusal) PersonLine() string {
	if r.partly {
		return fmt.Sprintf("I can't wake this helper: only part of its isolated copy is left (folder %s), so there is nothing to continue in. "+
			"Remove that folder when you no longer need it; a new delegation starts a fresh copy.", r.Folder)
	}
	return fmt.Sprintf("I can't wake this helper: it finished %s with no changes, so its isolated copy was removed at that final end. "+
		"A final end is final — delegate new work instead (with isolation, if you want a new copy).", r.Outcome)
}
