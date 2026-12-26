// CLI failure classification for out-of-credit and rate-limit wording
// (docs/internal/specs/external-helpers-parity-1969-spec.md, FR-C4).
//
// The five provider billing phrases classify as the out-of-credit variant
// (code external_cli_upstream_refused, variant out_of_credit). The wording
// "quota exceeded" stays a rate limit: the same code, not that variant.
// The provider billing-phrase list stays exactly those five phrases, and
// "quota exceeded" is not billing evidence. Billing is classified before
// rate limit.
//
// Codex 0.179.0 out-of-credit sentences classify as that same variant.
// The groups are usage limit, workspace out of credits, spend cap, and the
// whole sentence "Quota exceeded. Check your plan and billing details."
// A line that starts with "rate limit exceeded: " and any other
// "quota exceeded" text stay rate limits.
//
// Matching is by contains, ignoring letter case, so text before or after
// the phrase still matches.
//
// The Codex sentences are the public source of Codex 0.179.0, tag
// rust-v0.179.0, commit def35dcf1e9d26e96d542cbe87d9db15d088cb6b, file
// codex-rs/protocol/src/error.rs:
// https://raw.githubusercontent.com/openai/codex/rust-v0.179.0/codex-rs/protocol/src/error.rs
// The apostrophe in the usage-limit sentences is U+2019, written in Go as \u2019.
// Placeholder text in square brackets stands in for values that source
// interpolates (limit name, promo text, a retry timestamp, and the detail
// on the rate-limit line). The fixed words around each placeholder are the
// source text.

package agent

import (
	"sort"
	"testing"
)

// cliBillingPhrasesDocumented lists the five existing provider billing phrases
// (the mirror's own literals). The control row asserts the code list keeps
// exactly this set.
var cliBillingPhrasesDocumented = []string{
	"payment required",
	"insufficient credits",
	"insufficient balance",
	"credit balance is too low",
	"credit balance too low",
}

// quotaExceededMessage is the rate-limit control message the spec pins
// ("provider-mirror 'quota exceeded' message"; FR-C4's
// "a CLI 'quota exceeded' string").
const quotaExceededMessage = "quota exceeded"

// codexBillingExpectOutOfCredit: a billing refusal is the out-of-credit variant
// (CodeExternalCLIUpstreamRefused + cliVariantOutOfCredit), not the generic
// failure and not the rate-limit sentence.
func codexBillingExpectOutOfCredit(t *testing.T, message string, got cliFailure) {
	t.Helper()
	if got.code != CodeExternalCLIUpstreamRefused || got.variant != cliVariantOutOfCredit {
		t.Fatalf(
			"%q must classify as the out-of-credit VARIANT (code %s + variant %q), got code=%s variant=%q — not the generic and not the rate-limit sentence",
			message, CodeExternalCLIUpstreamRefused, cliVariantOutOfCredit, got.code, got.variant)
	}
}

// codexBillingExpectRateLimit: a rate-limit wording stays the rate-limit kind.
// Same code as a billing refusal (CodeExternalCLIUpstreamRefused) and not
// the out-of-credit variant. An empty variant is that rate-limit sentence.
// Classifying the wording as out of credit fails this test.
func codexBillingExpectRateLimit(t *testing.T, message string, got cliFailure) {
	t.Helper()
	if got.code != CodeExternalCLIUpstreamRefused || got.variant != "" {
		t.Fatalf(
			"%q must stay the RATE-LIMIT kind (code %s — same code as billing — with the default rate-limit sentence, NOT the %q variant), got code=%s variant=%q",
			message, CodeExternalCLIUpstreamRefused, cliVariantOutOfCredit, got.code, got.variant)
	}
}

// Every documented billing phrase classifies as the out-of-credit variant,
// not the generic failure and not the rate-limit sentence.
func TestCLIBillingPhrasesClassifyOutOfCredit(t *testing.T) {
	for _, phrase := range cliBillingPhrasesDocumented {
		t.Run(phrase, func(t *testing.T) {
			got := classifyCLIFailure(phrase, "")
			codexBillingExpectOutOfCredit(t, phrase, got)
		})
	}
}

// The documented rate-limit wording "quota exceeded" stays the rate-limit
// kind (same code as the billing rows, not the out-of-credit variant),
// including when the text comes from a CLI.
func TestCLIQuotaExceededStaysRateLimited(t *testing.T) {
	got := classifyCLIFailure(quotaExceededMessage, "")
	codexBillingExpectRateLimit(t, quotaExceededMessage, got)
}

// The provider billing-phrase list keeps exactly the five documented
// phrases. Adding other wording to that list fails this test. Each phrase
// is still billing evidence on the native path, and the rate-limit boundary
// wording is not billing evidence.
func TestCLIBillingPhrasesPreserveNativeClassification(t *testing.T) {
	// The list is not extended: exactly five entries.
	if len(billingPhrases) != len(cliBillingPhrasesDocumented) {
		t.Fatalf(
			"the provider-mirrored billingPhrases list must keep exactly its %d documented native-agent phrases (the CLI programs get their own table), got %d entries: %v",
			len(cliBillingPhrasesDocumented), len(billingPhrases), billingPhrases)
	}
	// Same set (order is not the documented contract; membership is).
	gotSorted := append([]string(nil), billingPhrases...)
	sort.Strings(gotSorted)
	wantSorted := append([]string(nil), cliBillingPhrasesDocumented...)
	sort.Strings(wantSorted)
	for i := range gotSorted {
		if gotSorted[i] != wantSorted[i] {
			t.Fatalf(
				"billingPhrases must be exactly the documented five-phrase set %v, got %v",
				wantSorted, gotSorted)
		}
	}
	// The native-agent classification of the five phrases is unchanged: each
	// is still billing evidence (status-free phrase scan, no envelope needed).
	for _, phrase := range billingPhrases {
		if !isBillingEvidence(phrase, 0) {
			t.Fatalf(
				"the native billing classification of %q must be unchanged — isBillingEvidence(%q, 0) = false, want true",
				phrase, phrase)
		}
	}
	// Boundary: the rate-limit wording is NOT billing evidence, so the mirror
	// keeps billing and genuine rate limiting distinct.
	if isBillingEvidence(quotaExceededMessage, 0) {
		t.Fatalf(
			"%q must NOT read as billing evidence (provider-mirror boundary: it stays the rate-limit sentence), got true",
			quotaExceededMessage)
	}
	// Sanity on the classifier entry used above: the constants the rows pin
	// are the code's own, spelled out once so a rename fails here first.
	if CodeExternalCLIUpstreamRefused != "external_cli_upstream_refused" || cliVariantOutOfCredit != "out_of_credit" {
		t.Fatalf(
			"unexpected constant shapes: code=%s variant=%s (expected external_cli_upstream_refused / out_of_credit)",
			CodeExternalCLIUpstreamRefused, cliVariantOutOfCredit)
	}
}

// codexBillingOutOfCreditRows: Codex 0.179.0 out-of-credit sentences, one row
// per rendered ending in codex-rs/protocol/src/error.rs lines 896-1002
// (UsageLimitReachedError's Display) plus the whole-sentence QuotaExceeded
// of line 253. Source: public source of Codex 0.179.0, tag rust-v0.179.0,
// commit def35dcf1e9d26e96d542cbe87d9db15d088cb6b. The apostrophe in the
// usage-limit sentences is U+2019, written as \u2019.
//
// Bracketed stand-ins, one per placeholder that source interpolates:
//   - [model name]         = {limit_name} (error.rs:911)
//   - [dynamic promo copy] = {promo_message} (error.rs:952); the fixed
//     prefix and suffix around it are the source text
//   - [time]               = the retry timestamp of format_retry_timestamp
//     (same-day shape "%-I:%M %p", error.rs:1025-1040)
//
// The suffixes are the retry helpers with resets_at=None:
// " or try again later." (error.rs:1017-1023) and
// " Try again later." (error.rs:1011-1016).
var codexBillingOutOfCreditRows = []struct{ name, text string }{
	// error.rs:903-913 — the limit_name branch; suffix retry_suffix_after_or.
	{name: "usage limit: for [model name] (error.rs:911)",
		text: "You\u2019ve hit your usage limit for [model name]. Switch to another model now, or try again later."},
	// error.rs:949-954 — the promo_message branch; {promo_message} is dynamic
	// API copy, stand-in marked; suffix retry_suffix_after_or.
	{name: "usage limit: [dynamic promo copy] (error.rs:952)",
		text: "You\u2019ve hit your usage limit. [dynamic promo copy], or try again later."},
	// error.rs:958-961 — KnownPlan::Plus; suffix retry_suffix_after_or.
	{name: "usage limit: Upgrade to Pro (error.rs:959)",
		text: "You\u2019ve hit your usage limit. Upgrade to Pro (https://chatgpt.com/explore/pro), visit https://chatgpt.com/settings/usage to purchase more credits or try again later."},
	// error.rs:977-982 — the team/business plan set; suffix retry_suffix_after_or.
	{name: "usage limit: request to your admin (error.rs:979)",
		text: "You\u2019ve hit your usage limit. To get more access now, send a request to your admin or try again later."},
	// error.rs:983-988 — KnownPlan::Free | Go; suffix retry_suffix_after_or.
	{name: "usage limit: Upgrade to Plus (error.rs:985)",
		text: "You\u2019ve hit your usage limit. Upgrade to Plus to continue using Codex (https://chatgpt.com/explore/plus), or try again later."},
	// error.rs:989-994 — Pro | ProLite | ProMax; suffix retry_suffix_after_or.
	{name: "usage limit: Visit usage settings (error.rs:991)",
		text: "You\u2019ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again later."},
	// error.rs:995-1000 (Enterprise/Edu set) and 1001-1006 (Unknown/None) both
	// render this bare ending; suffix retry_suffix (None).
	{name: "usage limit: bare, try again later (error.rs:998,1002)",
		text: "You\u2019ve hit your usage limit. Try again later."},
	// The same bare ending with a reset time: retry_suffix(Some) = " Try again
	// at {formatted}." (error.rs:1011-1016); [time] is the stand-in for
	// format_retry_timestamp's same-day "%-I:%M %p" shape (error.rs:1025-1040).
	{name: "usage limit: bare, try again at [time] (error.rs:1002)",
		text: "You\u2019ve hit your usage limit. Try again at [time]."},
	// error.rs:918-923 — WorkspaceOwnerCreditsDepleted.
	{name: "workspace credits: owner (error.rs:921)",
		text: "Your workspace is out of credits. Add credits to continue."},
	// error.rs:924-929 — WorkspaceMemberCreditsDepleted.
	{name: "workspace credits: member (error.rs:927)",
		text: "Your workspace is out of credits. Ask your workspace owner to refill in order to continue."},
	// error.rs:930-935 — WorkspaceOwnerUsageLimitReached.
	{name: "spend cap: owner (error.rs:933)",
		text: "You hit your spend cap set in your workspace. Increase your spend cap to continue."},
	// error.rs:936-941 — WorkspaceMemberUsageLimitReached.
	{name: "spend cap: member (error.rs:939)",
		text: "You hit your spend cap set by the owner of your workspace. Ask an owner to increase your spend cap to continue."},
	// error.rs:253 — QuotaExceeded's whole #[error(...)] sentence; per FR-C4 it
	// is out of credit ONLY as this complete sentence, never as a bare
	// "quota exceeded" prefix.
	{name: "quota sentence (error.rs:253)",
		text: "Quota exceeded. Check your plan and billing details."},
	// Text after the phrase still matches. The extra sentence has no
	// rate-limit or billing wording of its own.
	{name: "usage limit: text after the phrase",
		text: "You\u2019ve hit your usage limit. Your plan resets soon. (some details)"},
	// Text before the phrase still matches. The prefix is the driver's
	// exit-status line and stderr wrapper in front of the quota sentence.
	{name: "quota sentence: text before the phrase",
		text: "codex exited: exit status 1\nstderr:\nQuota exceeded. Check your plan and billing details."},
	// The same exit-status and stderr prefix in front of the usage-limit,
	// workspace-credit, and spend-cap phrases. The spend-cap phrase is not a
	// whole sentence, so that row adds a short tail (" for this week.") with
	// no billing phrase and no rate-limit phrase.
	{name: "usage limit: text before the phrase",
		text: "codex exited: exit status 1\nstderr:\nYou\u2019ve hit your usage limit. Try again later."},
	{name: "workspace credits: text before the phrase",
		text: "codex exited: exit status 1\nstderr:\nYour workspace is out of credits."},
	{name: "spend cap: text before the phrase",
		text: "codex exited: exit status 1\nstderr:\nYou hit your spend cap set for this week."},
}

// codexBillingRateLimitControls: rate-limit wordings from the same Codex source.
// They stay the rate-limit sentence (CodeExternalCLIUpstreamRefused,
// variant "").
var codexBillingRateLimitControls = []struct{ name, text string }{
	// error.rs:163 — #[error("rate limit exceeded: {0}")] (RateLimitExceeded);
	// the pinned shape is the "rate limit exceeded: " prefix, [upstream
	// detail] is the stand-in for the {0} variable the upstream fills.
	{name: "rate limit exceeded prefix (error.rs:163 shape)",
		text: "rate limit exceeded: [upstream detail]"},
	// FR-C4: any OTHER "quota exceeded" text stays a rate limit — only the
	// complete line-253 sentence is out of credit. The "quota exceeded" member
	// of rateLimitSubstrings (translate_error.go:654) must keep matching this.
	{name: "quota exceeded, other text",
		text: "quota exceeded for this minute"},
}

// Every Codex 0.179.0 out-of-credit sentence classifies as the
// out-of-credit variant: CodeExternalCLIUpstreamRefused +
// cliVariantOutOfCredit.
func TestCodexBillingMessagesClassifyOutOfCredit(t *testing.T) {
	for _, row := range codexBillingOutOfCreditRows {
		t.Run(row.name, func(t *testing.T) {
			got := classifyCLIFailure(row.text, "")
			codexBillingExpectOutOfCredit(t, row.text, got)
		})
	}
}

// The rate-limit wordings from the same Codex source stay the rate-limit
// kind: same code as billing, not the out-of-credit variant. The whole
// sentence "Quota exceeded. Check your plan and billing details." does not
// swallow other "quota exceeded" text.
func TestCodexRateLimitMessagesStayRateLimited(t *testing.T) {
	for _, row := range codexBillingRateLimitControls {
		t.Run(row.name, func(t *testing.T) {
			got := classifyCLIFailure(row.text, "")
			codexBillingExpectRateLimit(t, row.text, got)
		})
	}
}
