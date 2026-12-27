package agent

// revive_final_end.go: the refusal the shared revival point gives a helper
// whose isolated copy is gone (#1979, spec "Continuation and revival refusals
// (C-1…C-3, S-1)", FR-015, CA ruling Q2 A). steering.go::reviveStoppedSessionWith
// is the one place that decides it, so every revival path — delegate resume,
// steer and respond, the waiting redirect and a person's direct message —
// refuses the same way; each surface renders its own text.

import (
	"github.com/elicify-ai/omnipus/pkg/session"
)

// finalEndRefusalError is the shared revival point's refusal. Error() is the
// resume-shaped text (C-1 or S-1) without a tool prefix, which the waiting
// redirect reports as its cause; RefusalTextFor gives each delegate action its
// own text and PersonLine the chat line. It matches errHelperFinalEnd, so the
// waiting redirect's report drops its retry advice (steer_redirect.go).
type finalEndRefusalError struct {
	refusal *session.FinalEndRefusal
}

// finalEndRevivalRefusal returns the refusal for rec, or nil when its copy
// does not stand in the way (a never-isolated session, or an intact copy).
func finalEndRevivalRefusal(rec *session.LifecycleRecord) error {
	r := session.FinalEndRefusalFor(rec)
	if r == nil {
		return nil
	}
	return &finalEndRefusalError{refusal: r}
}

func (e *finalEndRefusalError) Error() string { return e.refusal.ToolText("resume") }

// Is makes the refusal match errHelperFinalEnd.
func (e *finalEndRefusalError) Is(target error) bool { return target == errHelperFinalEnd }

// RefusalText is the Omnipus-authored sentence, publishable as written
// (pkg/tools.refusalTexter).
func (e *finalEndRefusalError) RefusalText() string { return e.Error() }

// RefusalTextFor is the text for one delegate action, without its
// "delegate: <action>: " prefix (pkg/tools.reviveFailure).
func (e *finalEndRefusalError) RefusalTextFor(action string) string {
	return e.refusal.ToolText(action)
}

// PersonLine is the chat line for a person's direct message (C-3 or S-1).
func (e *finalEndRefusalError) PersonLine() string { return e.refusal.PersonLine() }
