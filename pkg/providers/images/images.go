// Package images calls the providers that create and change pictures. It is
// separate from the chat factory in pkg/providers, which must not name
// providers.
package images

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Request is one picture to create or, with Images, to change. The caller has
// already checked every field and filled in the defaults (FR-01, FR-19).
type Request struct {
	Prompt  string
	Images  []Input // starting pictures, in the person's order; empty = create
	Shape   string  // "square", "landscape" or "portrait"
	Quality string  // "low", "medium" or "high"
	Model   string  // the model id as stored in the setting
	CallID  string  // the tool call's id, for the log only; never sent (FR-18)
}

type pictureCheckKey struct{}

// WithPictureCheck puts the caller's own full check of the picture on the
// context of a Create call. The connection runs it once, on a picture that
// passed its own checks, and before the line that ends the call is logged.
// Its error makes the answer one without a usable picture; the text of the
// error goes into that line, so it must hold nothing of the picture.
func WithPictureCheck(ctx context.Context, check func(picture []byte) error) context.Context {
	return context.WithValue(ctx, pictureCheckKey{}, check)
}

func pictureCheck(ctx context.Context) func([]byte) error {
	check, _ := ctx.Value(pictureCheckKey{}).(func([]byte) error)
	return check
}

type stopAcceptedKey struct{}

// WithStopAccepted puts on the context of a Create call how the connection
// learns that the person's Stop was accepted. The caller's ctx ends only at
// the hard cut, a few seconds later; a request that is already under way runs
// until then (FR-37), but none is sent any more once accepted reports true
// (FR-16). nil is the same as no function.
func WithStopAccepted(ctx context.Context, accepted func() bool) context.Context {
	if accepted == nil {
		return ctx
	}
	return context.WithValue(ctx, stopAcceptedKey{}, accepted)
}

func stopAccepted(ctx context.Context) bool {
	accepted, _ := ctx.Value(stopAcceptedKey{}).(func() bool)
	return accepted != nil && accepted()
}

type sendAdmissionKey struct{}

// WithSendAdmission puts on the context of a Create call the decision between
// sending and Stop: admit runs start and reports true, or reports false when
// Stop was accepted, and no Stop is accepted between its check and start. The
// connection asks when it is ready to write the request. start only changes
// memory. Without it the connection asks the function of WithStopAccepted,
// which leaves that gap open. nil is the same as no function.
func WithSendAdmission(ctx context.Context, admit func(start func()) bool) context.Context {
	if admit == nil {
		return ctx
	}
	return context.WithValue(ctx, sendAdmissionKey{}, admit)
}

func sendAdmission(ctx context.Context) func(start func()) bool {
	if admit, ok := ctx.Value(sendAdmissionKey{}).(func(start func()) bool); ok {
		return admit
	}
	return func(start func()) bool {
		if stopAccepted(ctx) {
			return false
		}
		start()
		return true
	}
}

// Input is one starting picture. It has no file name or path, so neither can
// reach the provider.
type Input struct {
	Data     []byte // the file's bytes, unchanged
	MIMEType string // from the content: "image/png", "image/jpeg" or "image/webp"
}

// Usage holds the token numbers the provider reported. nil means not reported;
// a missing number is never estimated or set to 0 (FR-17, FR-39).
type Usage struct {
	Input  *int
	Output *int
	Total  *int
}

// Result is all that is kept of a provider's answer (FR-17).
type Result struct {
	Data  []byte // the picture's bytes, already decoded from the answer
	Usage Usage
}

// Caller makes pictures through one connection.
type Caller interface {
	// Create sends at most one picture request and never repeats it (FR-14).
	// A failure is an *Error, with two exceptions. An error from the last check
	// before sending (FR-16) comes back unchanged. Stop, which is a canceled
	// ctx, gives an error that matches context.Canceled if the complete answer
	// was not read yet; if it was, the picture comes back even after Stop
	// (FR-37). The time limit of 11 minutes is not Stop: it is CaseTimeout
	// (FR-15).
	Create(ctx context.Context, r Request) (Result, error)
}

// FailureKind says why no picture was made. The values are those of `kind` in
// the spec's "Error lines"; the link shown to the person depends on it (FR-34).
type FailureKind string

// The seven kinds.
const (
	KindNotSetUp          FailureKind = "not_set_up"
	KindSignInAgain       FailureKind = "sign_in_again"
	KindNoCredit          FailureKind = "no_credit"
	KindPlanUsedUp        FailureKind = "plan_used_up"
	KindRefused           FailureKind = "refused"
	KindConnectionDropped FailureKind = "connection_dropped"
	KindOther             FailureKind = "other"
)

// FailureCase says which row of the spec's "Error lines" applies, so that the
// person gets exactly that row's sentence (FR-34). Only the rows a Caller can
// cause are here; the tool has the rows of its own checks and of saving.
type FailureCase string

const (
	// Found by the last check before sending (FR-16). Nothing was sent.
	CaseProviderRemoved FailureCase = "provider_removed"
	CaseOwnAddress      FailureCase = "own_address"
	CaseSignedOut       FailureCase = "signed_out" // no sign-in or key stored

	// The ChatGPT sign-in is stored but no longer works.
	CaseSignInEnded FailureCase = "sign_in_ended"

	// Only if the provider's answer says so; otherwise CaseProviderError.
	CaseKeyRejected     FailureCase = "key_rejected"
	CaseOutOfCredit     FailureCase = "out_of_credit"
	CasePlanUsedUp      FailureCase = "plan_used_up"
	CaseContentRules    FailureCase = "content_rules"
	CaseTooManyRequests FailureCase = "too_many_requests"

	// CaseNotReached needs certainty that nothing was sent: address not found,
	// or connection never opened. It then wins over every case below, also at
	// a timeout.
	CaseNotReached FailureCase = "not_reached"
	CaseDropped    FailureCase = "dropped" // while or after sending, or the read of the answer broke off
	CaseTimeout    FailureCase = "timeout" // the time limit of FR-15

	CaseProviderError   FailureCase = "provider_error"    // any other error answer
	CaseNoUsablePicture FailureCase = "no_usable_picture" // no usable picture in the answer (FR-17, FR-22)
)

// kindOfCase is the only place that ties a case to its kind.
var kindOfCase = map[FailureCase]FailureKind{
	CaseProviderRemoved: KindNotSetUp,
	CaseOwnAddress:      KindNotSetUp,
	CaseSignedOut:       KindSignInAgain,
	CaseSignInEnded:     KindSignInAgain,
	CaseKeyRejected:     KindSignInAgain,
	CaseOutOfCredit:     KindNoCredit,
	CasePlanUsedUp:      KindPlanUsedUp,
	CaseContentRules:    KindRefused,
	CaseNotReached:      KindConnectionDropped,
	CaseDropped:         KindConnectionDropped,
	CaseTimeout:         KindConnectionDropped,
	CaseTooManyRequests: KindOther,
	CaseProviderError:   KindOther,
	CaseNoUsablePicture: KindOther,
}

// maxProviderTextRunes is the most provider error text the log may hold (FR-18).
const maxProviderTextRunes = 300

// Error is the failure of a picture request.
type Error struct {
	Case   FailureCase
	Status int // the answer's HTTP status, for the log; 0 = no answer

	// providerText is unexported so that it leaves only through
	// ProviderTextForLog.
	providerText string

	// form says how a complete answer differed from the expected form. It is for
	// the log and holds only our own words, never content of the answer.
	form string
}

func (e *Error) withForm(form string) *Error {
	e.form = form
	return e
}

// NewError builds an Error. providerText is the provider's own error text, or
// "" if there is none. Pass it uncut: it is cleaned of secrets first and
// shortened after, so that no part of a key survives at the cut (FR-18).
func NewError(c FailureCase, status int, providerText string) *Error {
	clean, failure := logger.MaskSecretTextOrFailure(providerText)
	if failure != nil {
		clean = failure.Error() // never the text itself; the log then says why it is missing
	}
	if r := []rune(clean); len(r) > maxProviderTextRunes {
		clean = string(r[:maxProviderTextRunes])
	}
	return &Error{Case: c, Status: status, providerText: clean}
}

// Kind returns the kind that belongs to the case; an unknown case is KindOther.
func (e *Error) Kind() FailureKind {
	if k, ok := kindOfCase[e.Case]; ok {
		return k
	}
	return KindOther
}

// Error returns only the case, never the provider's text or the status (FR-18).
func (e *Error) Error() string { return string(e.Case) }

// GoString keeps the provider's text out of %#v (FR-18).
func (e *Error) GoString() string { return e.Error() }

// ProviderTextForLog returns the provider's error text, cleaned and shortened.
// It is for the log only, never for the chat or a model (FR-18).
func (e *Error) ProviderTextForLog() string {
	return e.providerText
}
