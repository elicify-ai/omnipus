// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// validate_probe_url_pattern_test.go — tests for the probe-address pattern
// guard (CodeQL alerts fixed, #2029 follow-up).
//
// postProbe bounds the probe address with probeAddressPattern BEFORE any
// request is built: an absolute http/https address whose authority names a
// host and carries no userinfo, with no control characters anywhere.
// validateProbeURL stays behind it as the precise authority (url.Parse) that
// names the exact refusal reason for the shapes the pattern lets through.
//
// The operator may configure ANY http/https host — the URL bounds are the
// request-construction guard, the SSRF control is the checker's SafeClient —
// so the pattern's accept-set must COVER the validator's accept-set: every
// address validateProbeURL accepts must also pass the pattern, or a
// configured address that probed fine yesterday would turn into a refusal.
// That coverage direction is asserted as a deterministic sweep; the reverse
// direction is deliberately NOT asserted, because url.Parse refuses shapes a
// textual pattern cannot mirror (an authority that fails host parsing) and
// both still end in the same refusal.
//
// Oracle: the R1/R2 bounds from the spec (http/https only, host present, no
// userinfo, no control characters) and the coverage invariant — never the
// implementation's own verdicts.

package providers

import (
	"context"
	"math/rand"
	"strings"
	"testing"
	"unicode"
)

// TestProbeAddressPattern_MatchesTheSpecBounds pins the pattern against the
// spec-decidable rows: each verdict follows from the R1/R2 bounds plus
// url.Parse's documented behavior (the scheme is lowercased by Parse, so an
// uppercase scheme is still the http scheme).
func TestProbeAddressPattern_MatchesTheSpecBounds(t *testing.T) {
	cases := []struct {
		name   string
		url    string
		accept bool
	}{
		// Accept — the operator may configure any http/https host.
		{name: "http_path", url: "http://example.invalid/v1/chat/completions", accept: true},
		{name: "https_path", url: "https://api.example.com/v1", accept: true},
		{name: "uppercase_scheme_and_host", url: "HTTP://Example.Invalid:8443/v1", accept: true},
		{name: "loopback_port", url: "https://localhost:5000/v1", accept: true},
		{name: "ipv4_loopback", url: "http://127.0.0.1:19000/v1", accept: true},
		{name: "ipv6_literal", url: "http://[::1]:19000/v1/messages", accept: true},
		// A link-local or internal host is an SSRF-checker question, not a
		// URL-bounds question: the address is well-formed and must pass the
		// pattern, exactly as it passes the validator today.
		{name: "link_local_host", url: "http://169.254.169.254/latest/meta-data", accept: true},
		{name: "host_no_path", url: "http://h:8080", accept: true},
		{name: "punycode_host", url: "https://xn--nicode-2ya.example/v1", accept: true},
		{name: "space_query_fragment", url: "http://h/x y?q=1#frag", accept: true},
		// Reject — each row breaks exactly one spec bound.
		{name: "scheme_ftp", url: "ftp://example.invalid/v1", accept: false},
		{name: "scheme_file", url: "file:///etc/omnipus/providers.json", accept: false},
		{name: "empty_host", url: "http:///v1", accept: false},
		{name: "userinfo", url: "http://user:pass@example.invalid/v1", accept: false},
		{name: "control_newline", url: "http://example.invalid/v1\r\nX-Injected: 1", accept: false},
		{name: "control_nul", url: "http://example.invalid/v1\x00", accept: false},
		{name: "control_del", url: "http://example.invalid/v1\x7f", accept: false},
		{name: "leading_space_no_scheme", url: " http://example.invalid/v1", accept: false},
	}
	accepted := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			validatorErr := validateProbeURL(tc.url)
			patternOK := probeAddressPattern.MatchString(tc.url)
			if (validatorErr == nil) != tc.accept {
				t.Fatalf("guard: validateProbeURL(%q) verdict %v does not match the spec bound (accept=%v)", tc.url, validatorErr, tc.accept)
			}
			if patternOK != tc.accept {
				t.Fatalf("the pattern guard must %s the address, MatchString=%v (validator: %v)", verbFor(tc.accept), patternOK, validatorErr)
			}
			if tc.accept {
				accepted++
			}
		})
	}
	// Instrument check: the table must actually exercise the accept space,
	// not only refusals — a pattern that refuses everything would pass a
	// rejection-only table.
	if accepted < 8 {
		t.Fatalf("instrument check: only %d accept rows ran; the table cannot prove the accept-set", accepted)
	}
}

func verbFor(accept bool) string {
	if accept {
		return "accept"
	}
	return "refuse"
}

// TestProbeAddressPattern_CoversEveryAddressTheValidatorAccepts is the
// coverage invariant: for deterministic pseudo-random address-shaped
// candidates (scheme × authority × rest, plus hostile mutations), an address
// validateProbeURL accepts must also pass probeAddressPattern. The sweep
// must actually produce accepted addresses — an empty accept space proves
// nothing, which is why bare random strings are not used (they almost never
// land in the accept region at all).
func TestProbeAddressPattern_CoversEveryAddressTheValidatorAccepts(t *testing.T) {
	schemes := []string{"http", "https", "HTTP", "HtTpS", "ftp", "file", "", "gopher"}
	authorities := []string{
		"example.invalid", "h", "127.0.0.1", "[::1]", "h:8080", "user:pass@h",
		"", "h p", "[badipv6", "h.", "xn--nicode-2ya.example", "169.254.169.254",
		"h/path", "h?q", "h#f", "h\x00",
	}
	rests := []string{
		"", "/v1", "/v1/chat/completions", "?q=1", "#frag", "/x y", "/\r\nX",
		"\x00", "/\x7f", "/path%20x", " /trail", "/", "?", "#", "/a?b#c",
	}
	rng := rand.New(rand.NewSource(20261204))
	accepted := 0
	const samples = 4000
	for i := 0; i < samples; i++ {
		s := schemes[rng.Intn(len(schemes))] + "://" +
			authorities[rng.Intn(len(authorities))] +
			rests[rng.Intn(len(rests))]
		switch rng.Intn(8) {
		case 0: // leading junk breaks the scheme
			s = " " + s
		case 1: // injected control character
			s = s + "\r\n"
		case 2: // injected DEL
			s = s + "\x7f"
		}
		if validateProbeURL(s) != nil {
			continue
		}
		accepted++
		if !probeAddressPattern.MatchString(s) {
			t.Fatalf("coverage gap: validateProbeURL accepts %q but probeAddressPattern refuses it", s)
		}
	}
	if accepted < 20 {
		t.Fatalf("instrument check: the sweep accepted only %d of %d samples; it cannot prove coverage", accepted, samples)
	}
}

// TestProbeAddressPattern_ControlCharacterBoundsMatchTheValidator checks the
// pattern states the control-character bound over runes exactly the way
// validateProbeURL states it (any r < 0x20 or DEL, nothing else): U+0085
// (NEL) is a Unicode control character but not one under the bounds, so both
// must accept it, while the run below 0x20 stays refused by both.
func TestProbeAddressPattern_ControlCharacterBoundsMatchTheValidator(t *testing.T) {
	if err := validateProbeURL("http://h/\u0085x"); err != nil {
		t.Fatalf("guard: the validator accepts U+0085 (NEL is not in the r<0x20 set), got %v", err)
	}
	if !probeAddressPattern.MatchString("http://h/\u0085x") {
		t.Fatalf("the pattern must accept what the validator accepts: an address carrying U+0085 is not a control character under the bounds")
	}
	// Instrument check: U+0085 IS a Unicode control character (Cc) — the row
	// above is genuinely tricky, not a trivially clean address.
	if !unicode.IsControl('\u0085') {
		t.Fatalf("instrument check: U+0085 stopped being a Unicode control character; this test's premise needs revisiting")
	}
	// The real control run below 0x20 must stay refused by both.
	for _, r := range []rune{0x01, 0x09, 0x0a, 0x0d, 0x1f} {
		s := "http://h/" + string(r)
		if err := validateProbeURL(s); err == nil {
			t.Fatalf("guard: the validator must refuse r=U+%04X", r)
		}
		if probeAddressPattern.MatchString(s) {
			t.Fatalf("the pattern must refuse r=U+%04X", r)
		}
	}
}

// TestPostProbe_PatternGuardRefusesBeforeAnyRequest pins the guard itself:
// a probe address the pattern refuses answers the pattern's fixed
// construction-failure text (not the validator's reason), sends ZERO
// requests, and never reaches the transport.
func TestPostProbe_PatternGuardRefusesBeforeAnyRequest(t *testing.T) {
	tr := &probeCountingTransport{}
	ans := postProbe(context.Background(), "ftp://example.invalid/v1/chat/completions", nil, `{"model":"probe-model"}`, probeBoundedChecker{tr})

	if ans.outcome != OutcomeUnreachable {
		t.Fatalf("a pattern-refused address must answer unreachable, got %s (raw=%q)", ans.outcome, ans.raw)
	}
	if want := "request construction: " + errProbeAddressOutsideBounds.Error(); ans.raw != want {
		t.Fatalf("the pattern guard must refuse with its own fixed text before the validator runs, raw=%q want=%q", ans.raw, want)
	}
	if n := tr.dispatched(); n != 0 {
		t.Fatalf("a pattern-refused address must dispatch ZERO requests; the transport saw %d", n)
	}
	// The fixed text must stay free of operator-supplied values and of the
	// model-not-found markers the fall-through logic keys on.
	if strings.Contains(strings.ToLower(errProbeAddressOutsideBounds.Error()), "model") {
		t.Fatalf("the guard's fixed text must not collide with the model-not-found markers: %q", errProbeAddressOutsideBounds.Error())
	}
}
