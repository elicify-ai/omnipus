// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// validate_probe_url_check_test.go — RED tests for the probe-address bounds
// on the provider key check (#2029 fix, requirements R1 and R2).
//
// The probe address is assembled from the operator-supplied base URL, so
// postProbe must parse and bound it BEFORE anything is built or sent:
// http/https only, a host must be present, no userinfo, no control
// characters. A refused address returns the same answer as today's
// request-construction failure (unreachable, "request construction" detail)
// WITHOUT dispatching any request, and the probe's warning log carries a
// CLEANED address — never the raw operator-supplied string.
//
// Oracle: the two requirements above, not the implementation. The "no
// request" observable is the test transport's dispatch counter (a refused
// probe must never reach it) and, on the ValidateKey level, the stub
// server's request count. The log observable is a captured JSON slog
// buffer: no record value may carry the raw address or any control
// character.
//
// The valid rows are the R3 regression guard: a valid http and https probe
// address passes through to the stub server before AND after the fix, over
// the checker-provided client (the URLChecker/SafeClient path must stay).

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// probeStubBody is the valid completion JSON the stubs answer with, so a
// probe that REACHES the stub classifies valid.
const probeStubBody = `{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"h"},"finish_reason":"length"}]}`

// probeCountingTransport is the network layer a refused probe address must
// NEVER reach: it counts every request postProbe's client dispatches and
// answers none of them.
type probeCountingTransport struct {
	mu   sync.Mutex
	sent int
}

func (t *probeCountingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.sent++
	t.mu.Unlock()
	return nil, fmt.Errorf("probeCountingTransport: unexpected dispatch %s %s", req.Method, req.URL)
}

func (t *probeCountingTransport) dispatched() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sent
}

// probeBoundedChecker is a URLChecker whose SafeClient dials through a
// probeCountingTransport — the observable for "no request was sent".
type probeBoundedChecker struct {
	tr *probeCountingTransport
}

func (c probeBoundedChecker) CheckURL(context.Context, string) error { return nil }

func (c probeBoundedChecker) SafeClient() *http.Client {
	return &http.Client{Transport: c.tr}
}

// probeTrustingChecker is a URLChecker whose SafeClient is the test server's
// own client (it trusts the httptest TLS certificate), so the valid https
// row proves the checker-provided client path stays in use end to end.
type probeTrustingChecker struct {
	client *http.Client
}

func (c probeTrustingChecker) CheckURL(context.Context, string) error { return nil }

func (c probeTrustingChecker) SafeClient() *http.Client { return c.client }

// startProbeAnsweringStub starts a plain-http stub that counts every request
// it receives and answers 200 with probeStubBody. It backs the "the stub
// receives ZERO requests" assertions.
func startProbeAnsweringStub(t *testing.T) (url string, received *int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		count++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(probeStubBody))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if count != 0 {
			t.Errorf("the stub server received %d requests; a probe against a refused address must send none", count)
		}
	})
	received = &count
	return srv.URL, received
}

// hostPortOf strips the scheme from a stub URL so a table row can assemble a
// hostile-scheme or userinfo address aimed at the same listener.
func hostPortOf(srvURL string) string {
	return strings.TrimPrefix(srvURL, "http://")
}

// TestPostProbe_ValidHTTPAndHTTPSPassThrough is the R3 guard: a valid http
// and a valid https probe address pass through to the stub server and
// classify its answer — over the checker-provided client (NoopChecker for
// http; the test server's own client for https).
func TestPostProbe_ValidHTTPAndHTTPSPassThrough(t *testing.T) {
	cases := []struct {
		name string
		tls  bool
	}{
		{name: "http_noop_checker", tls: false},
		{name: "https_checker_client", tls: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			answerStub := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(probeStubBody))
			})
			var srv *httptest.Server
			if tc.tls {
				srv = httptest.NewTLSServer(answerStub)
			} else {
				srv = httptest.NewServer(answerStub)
			}
			defer srv.Close()

			var checker URLChecker = NoopChecker{}
			if tc.tls {
				checker = probeTrustingChecker{client: srv.Client()}
			}

			ans := postProbe(context.Background(), srv.URL+"/v1/chat/completions", nil, `{"model":"probe-model"}`, checker)
			if ans.outcome != OutcomeValid {
				t.Errorf("a valid probe address must pass through to the stub and classify valid, got %s (raw=%q)", ans.outcome, ans.raw)
			}
			if ans.status != http.StatusOK {
				t.Errorf("a passed-through probe must carry the stub's status, got %d", ans.status)
			}
		})
	}
}

// TestPostProbe_RefusesUnsafeProbeURLs is R2: each unsafe probe address is
// refused BEFORE any request — unreachable outcome, the same
// "request construction" answer as today's construction failure, and zero
// dispatches through the client's transport.
func TestPostProbe_RefusesUnsafeProbeURLs(t *testing.T) {
	srvURL, _ := startProbeAnsweringStub(t)
	cases := []struct {
		name string
		url  string
	}{
		{name: "scheme_ftp", url: "ftp://" + hostPortOf(srvURL) + "/v1/chat/completions"},
		{name: "scheme_file", url: "file:///etc/omnipus/providers.json"},
		{name: "empty_host", url: "http:///v1/chat/completions"},
		{name: "userinfo", url: "http://user:pass@" + hostPortOf(srvURL) + "/v1/chat/completions"},
		{name: "control_newline", url: "http://" + hostPortOf(srvURL) + "/v1/chat/completions\nX-Injected: 1"},
		{name: "control_cr_tab", url: "http://" + hostPortOf(srvURL) + "/v1/chat/completions\r\n\tX-Injected: 1"},
		{name: "control_nul", url: "http://" + hostPortOf(srvURL) + "/v1/chat/completions\x00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &probeCountingTransport{}
			ans := postProbe(context.Background(), tc.url, nil, `{"model":"probe-model"}`, probeBoundedChecker{tr})

			if ans.outcome != OutcomeUnreachable {
				t.Errorf("a refused probe address must answer unreachable, got %s (raw=%q)", ans.outcome, ans.raw)
			}
			if !strings.HasPrefix(ans.raw, "request construction") {
				t.Errorf("a refused probe address must return the same answer as the request-construction failure path, raw=%q", ans.raw)
			}
			if n := tr.dispatched(); n != 0 {
				t.Errorf("a refused probe address must dispatch ZERO requests; the client's transport saw %d", n)
			}
		})
	}
}

// captureProbeSlogJSON swaps the default slog logger to a JSON buffer for
// the test's duration and restores it afterwards.
func captureProbeSlogJSON(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// probeLogIsControlFree reports whether s carries a control character
// (anything below 0x20, or DEL).
func probeLogIsControlFree(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

// scanProbeLogRecords decodes every captured JSON log record and fails the
// test when any string value carries the raw address or a control character.
// An empty buffer is an instrument failure, not a pass.
func scanProbeLogRecords(t *testing.T, buf *bytes.Buffer, raw string) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	records := 0
	for dec.More() {
		var rec map[string]any
		if err := dec.Decode(&rec); err != nil {
			t.Fatalf("instrument check: captured log line is not JSON: %v (buffer=%q)", err, buf.String())
		}
		records++
		for key, val := range rec {
			s, ok := val.(string)
			if !ok {
				continue
			}
			if strings.Contains(s, raw) {
				t.Errorf("log record field %q carries the raw probe address value %q", key, s)
			}
			if !probeLogIsControlFree(s) {
				t.Errorf("log record field %q carries control characters: %q", key, s)
			}
		}
	}
	if records == 0 {
		t.Fatalf("instrument check: no log records captured — the capture cannot prove log hygiene")
	}
}

// TestPostProbe_RefusedURL_LogNeverCarriesRawValue is R1 at the postProbe
// level: the warning for a refused address logs a CLEANED value — never the
// raw operator-supplied string and never a control character.
func TestPostProbe_RefusedURL_LogNeverCarriesRawValue(t *testing.T) {
	buf := captureProbeSlogJSON(t)
	raw := "http://user:pass@example.invalid:8443/v1\r\nX-Injected: 1"

	tr := &probeCountingTransport{}
	ans := postProbe(context.Background(), raw, nil, `{"model":"probe-model"}`, probeBoundedChecker{tr})
	if ans.outcome != OutcomeUnreachable {
		t.Fatalf("guard: the refused address must answer unreachable, got %s", ans.outcome)
	}
	if n := tr.dispatched(); n != 0 {
		t.Fatalf("guard: the refused address must dispatch zero requests, saw %d", n)
	}

	scanProbeLogRecords(t, buf, raw)
}

// TestValidateKey_RefusedProbeBaseURL_IsUnreachableWithZeroRequests is R2 at
// the entry-point level: a ValidateKey call whose base URL is unsafe is
// refused with an unreachable outcome and the stub server receives ZERO
// requests — including through the Anthropic-protocol entry point
// (probeAnthropicMessages), which assembles its own /v1/messages address
// from the same operator-supplied base.
func TestValidateKey_RefusedProbeBaseURL_IsUnreachableWithZeroRequests(t *testing.T) {
	srvURL, _ := startProbeAnsweringStub(t)
	cases := []struct {
		name     string
		protocol catalog.Protocol
		base     string
	}{
		{name: "openai_scheme_ftp", protocol: catalog.ProtocolOpenAICompatible, base: "ftp://" + hostPortOf(srvURL) + "/v1"},
		{name: "openai_scheme_file", protocol: catalog.ProtocolOpenAICompatible, base: "file:///etc/omnipus/providers.json"},
		{name: "openai_empty_host", protocol: catalog.ProtocolOpenAICompatible, base: "http:///v1"},
		// The userinfo base is aimed at the LIVE stub: today's probe would
		// reach it (Go's client connects to the host and ignores the
		// userinfo), so a non-zero stub count proves the gap.
		{name: "openai_userinfo_at_stub", protocol: catalog.ProtocolOpenAICompatible, base: "http://user:pass@" + hostPortOf(srvURL) + "/v1"},
		{name: "openai_control_newline", protocol: catalog.ProtocolOpenAICompatible, base: "http://example.invalid/v1\r\nX-Injected: 1"},
		{name: "anthropic_userinfo_at_stub", protocol: catalog.ProtocolAnthropic, base: "http://user:pass@" + hostPortOf(srvURL)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := ValidateInput{
				ProviderID:   "openai",
				ProviderName: "OpenAI",
				BaseURL:      tc.base,
				APIKey:       "k",
				ProbeModels:  []string{"probe-model"},
				Protocol:     tc.protocol,
			}
			res := ValidateKey(context.Background(), in, NoopChecker{})
			if res.Outcome != OutcomeUnreachable {
				t.Errorf("a key check against a refused base must answer unreachable, got %s (raw=%q)", res.Outcome, res.RawDetail)
			}
		})
	}
	// startProbeAnsweringStub's cleanup asserts the stub saw zero requests;
	// that assert runs even when the subtests above already failed.
}

// TestValidateKey_RefusedProbeBaseURL_LogNeverCarriesRawBase is R1 at the
// entry-point level: no log record a refused key check produces may carry
// the raw operator-supplied base or a control character.
func TestValidateKey_RefusedProbeBaseURL_LogNeverCarriesRawBase(t *testing.T) {
	buf := captureProbeSlogJSON(t)
	raw := "http://user:pass@example.invalid:8443/v1\r\nX-Injected: 1"

	in := ValidateInput{
		ProviderID:   "openai",
		ProviderName: "OpenAI",
		BaseURL:      raw,
		APIKey:       "k",
		ProbeModels:  []string{"probe-model"},
		Protocol:     catalog.ProtocolOpenAICompatible,
	}
	res := ValidateKey(context.Background(), in, NoopChecker{})
	if res.Outcome != OutcomeUnreachable {
		t.Fatalf("guard: the refused base must answer unreachable, got %s", res.Outcome)
	}

	scanProbeLogRecords(t, buf, raw)
}
