package images

import (
	"fmt"
	"strings"
	"testing"
)

// #2310, S-16 and the 17:59Z ruling: the Error lines table, not kindOfCase,
// supplies the expected kind. Only cases the Caller can cause are listed.
func TestLaneC2310FailureKindsMatchErrorLines(t *testing.T) {
	for _, tc := range []struct {
		failure FailureCase
		kind    FailureKind
	}{
		{CaseProviderRemoved, "not_set_up"}, {CaseOwnAddress, "not_set_up"},
		{CaseSignedOut, "sign_in_again"}, {CaseSignInEnded, "sign_in_again"},
		{CaseKeyRejected, "sign_in_again"}, {CaseOutOfCredit, "no_credit"},
		{CasePlanUsedUp, "plan_used_up"}, {CaseContentRules, "refused"},
		{CaseNotReached, "connection_dropped"}, {CaseDropped, "connection_dropped"},
		{CaseTimeout, "connection_dropped"}, {CaseTooManyRequests, "other"},
		{CaseProviderError, "other"}, {CaseNoUsablePicture, "other"},
	} {
		t.Run(string(tc.failure), func(t *testing.T) {
			if got := NewError(tc.failure, 0, "").Kind(); got != tc.kind {
				t.Errorf("Kind() for %q = %q, want %q", tc.failure, got, tc.kind)
			}
		})
	}
}

// #2310, T-21: the Error contract is an exact case, including on Go-syntax
// formatting. The log-only accessor retains harmless text and masks before
// cutting (start a made-up key two runes short of the cut).
func TestLaneC2310ErrorTextIsLogOnlyAndMaskedBeforeCut(t *testing.T) {
	const marker = "SECRET-TEXT"
	const limit = 300 // FR-18, measured in characters, not bytes.
	prefix := marker + strings.Repeat("é", limit-len(marker)-3) + " "
	for _, tc := range []struct{ name, providerText, logText string }{
		{"marker", marker, marker},
		{"key crosses cut", prefix + "sk-proj-made-up-lane-c-key tail", prefix + "[r"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := NewError(CaseProviderError, 500, tc.providerText)
			if got := err.Error(); got != "provider_error" {
				t.Errorf("Error() = %q, want only provider_error", got)
			}
			if got := fmt.Sprintf("%#v", err); got != "provider_error" {
				t.Errorf("Go syntax = %q, want only provider_error", got)
			}
			if got := err.ProviderTextForLog(); got != tc.logText {
				t.Errorf("log-only text = %q, want %q", got, tc.logText)
			}
			if err.Status != 500 {
				t.Errorf("log-only HTTP status = %d, want 500", err.Status)
			}
		})
	}
}
