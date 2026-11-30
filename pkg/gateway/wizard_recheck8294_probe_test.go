package gateway

// Independent review probes. Oracles: dispatch A1-A3, clarified empty-id
// contract (design section 2.2/R11), and design R2/R7/R10. No production seams
// are replaced: only network peers and DNS answers are controlled.
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const recheck8294Blocked = "The provider address points at an internal network, which is not reachable from here. Use the provider's public address."
const recheck8294Key = "independent-probe-only-not-a-real-key"

type recheck8294Peer struct {
	mu   sync.Mutex
	hits []map[string]string
	srv  *httptest.Server
}

func recheck8294Server(t *testing.T, bind string, redirect string, code int) *recheck8294Peer {
	t.Helper()
	p := &recheck8294Peer{}
	p.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("peer read: %v", err)
		}
		p.mu.Lock()
		p.hits = append(p.hits, map[string]string{"method": r.Method, "path": r.URL.Path, "auth": r.Header.Get("Authorization"), "xkey": r.Header.Get("X-Api-Key"), "body": string(body)})
		p.mu.Unlock()
		if redirect != "" {
			w.Header().Set("Location", redirect)
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	if bind != "" {
		ln, err := net.Listen("tcp4", net.JoinHostPort(bind, "0"))
		require.NoError(t, err)
		require.NoError(t, p.srv.Listener.Close())
		p.srv.Listener = ln
	}
	p.srv.Start()
	t.Cleanup(p.srv.Close)
	return p
}

func (p *recheck8294Peer) requests() []map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]map[string]string(nil), p.hits...)
}

// DNS is the process-edge injection. All answers after the first are either
// blocked IPs or a genuine resolution failure, depending on the case.
type recheck8294DNS struct {
	mu    sync.Mutex
	calls int
	first string
	next  string
	err   error
}

func (d *recheck8294DNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	if d.calls == 1 {
		return []net.IPAddr{{IP: net.ParseIP(d.first)}}, nil
	}
	if d.err != nil {
		return nil, d.err
	}
	return []net.IPAddr{{IP: net.ParseIP(d.next)}}, nil
}
func (d *recheck8294DNS) count() int { d.mu.Lock(); defer d.mu.Unlock(); return d.calls }

func recheck8294Body(t *testing.T, endpoint string, changes map[string]string, omit ...string) string {
	t.Helper()
	p := map[string]string{"auth_method": "api_key", "id": "review-custom", "api_key": recheck8294Key, "model": "review-deployment", "endpoint": endpoint, "protocol": "openai-compatible"}
	for k, v := range changes {
		p[k] = v
	}
	for _, k := range omit {
		delete(p, k)
	}
	body, err := json.Marshal(map[string]any{"provider": p})
	require.NoError(t, err)
	return string(body)
}
func recheck8294Post(t *testing.T, a *restAPI, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), UserContextKey{}, &config.UserConfig{Username: "probe@example.test"}))
	w := httptest.NewRecorder()
	a.HandleCompleteOnboarding(w, r)
	return w
}
func recheck8294JSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v))
	return v
}
func recheck8294Snapshot(t *testing.T, home string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"config.json", "credentials.json", "system/state.json"} {
		b, err := os.ReadFile(filepath.Join(home, name))
		if os.IsNotExist(err) {
			out[name] = "<absent>"
			continue
		}
		require.NoError(t, err)
		out[name] = string(b)
	}
	return out
}
func recheck8294NoWrite(t *testing.T, a *restAPI, home string, before map[string]string) {
	t.Helper()
	assert.Equal(t, before, recheck8294Snapshot(t, home), "refusal must leave config, vault and onboarding-state bytes unchanged")
	names, err := a.credStore.List()
	require.NoError(t, err)
	assert.Empty(t, names, "no key under ANY reference")
	assert.False(t, a.onboardingMgr.IsComplete())
	cfg, err := config.LoadConfig(filepath.Join(home, "config.json"))
	require.NoError(t, err, "refused config must still load")
	assert.Empty(t, cfg.Providers)
}
func recheck8294Refusal(t *testing.T, a *restAPI, home string, body string) {
	t.Helper()
	before := recheck8294Snapshot(t, home)
	w := recheck8294Post(t, a, body)
	assert.Equal(t, 422, w.Code, "body=%s", w.Body.String())
	assert.Equal(t, map[string]any{"error": recheck8294Blocked}, recheck8294JSON(t, w))
	recheck8294NoWrite(t, a, home, before)
}
func recheck8294FakeHost(t *testing.T, p *recheck8294Peer) string {
	t.Helper()
	_, port, err := net.SplitHostPort(p.srv.Listener.Addr().String())
	require.NoError(t, err)
	return "http://review-rebind.example.test:" + port + "/v1"
}
func recheck8294SavedWarning(t *testing.T, a *restAPI, home string, body string, custom bool) {
	t.Helper()
	w := recheck8294Post(t, a, body)
	require.Equal(t, 200, w.Code, "body=%s", w.Body.String())
	v := recheck8294JSON(t, w)
	warning, ok := v["warning"].(string)
	require.True(t, ok)
	assert.NotEmpty(t, warning)
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	require.NoError(t, err)
	var raw map[string]any
	require.NoError(t, json.Unmarshal(b, &raw))
	rows := raw["providers"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	if custom {
		assert.Equal(t, true, row["custom"])
	} else {
		_, exists := row["custom"]
		assert.False(t, exists)
		_, exists = row["protocol"]
		assert.False(t, exists)
	}
	key, err := a.credStore.Get(row["api_key_ref"].(string))
	require.NoError(t, err)
	assert.Equal(t, recheck8294Key, key)
	t.Logf("HTTP=%d warning=%q stored_provider=%q custom=%v", w.Code, warning, row["provider"], row["custom"])
}

func TestWizardRecheck8294_UpfrontPolicyRefusal(t *testing.T) {
	p := recheck8294Server(t, "", "", 0)
	a, home := newCustomOnboardingAPI(t, false)
	a.ssrfChecker = security.NewSSRFChecker(nil)
	recheck8294Refusal(t, a, home, recheck8294Body(t, p.srv.URL+"/v1", nil))
	assert.Empty(t, p.requests())
}
func TestWizardRecheck8294_DialTimeRebinding(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::ffff:127.0.0.1"} {
		t.Run(ip, func(t *testing.T) {
			p := recheck8294Server(t, "", "", 0)
			a, home := newCustomOnboardingAPI(t, false)
			d := &recheck8294DNS{first: "93.184.216.34", next: ip}
			a.ssrfChecker = security.NewSSRFChecker(nil)
			a.ssrfChecker.SetResolver(d)
			recheck8294Refusal(t, a, home, recheck8294Body(t, recheck8294FakeHost(t, p), nil))
			assert.Equal(t, 2, d.count(), "must check before probe and re-resolve at dial")
			assert.Empty(t, p.requests(), "blocked peer must see neither key nor message")
			t.Logf("DNS lookups=%d blocked_peer_requests=%d", d.count(), len(p.requests()))
		})
	}
}
func TestWizardRecheck8294_RedirectPolicyRefusal(t *testing.T) {
	for _, status := range []int{307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			target := recheck8294Server(t, "127.0.0.2", "", 0)
			entry := recheck8294Server(t, "", target.srv.URL+"/v1/chat/completions", status)
			a, home := newCustomOnboardingAPI(t, false)
			a.ssrfChecker = security.NewSSRFChecker([]string{"127.0.0.1"})
			recheck8294Refusal(t, a, home, recheck8294Body(t, entry.srv.URL+"/v1", nil))
			assert.Len(t, entry.requests(), 1, "permitted first hop proves redirect exercised")
			assert.Empty(t, target.requests(), "blocked redirect target must receive no headers or body")
			t.Logf("redirect=%d entry_requests=%d blocked_requests=%d", status, len(entry.requests()), len(target.requests()))
		})
	}
}
func TestWizardRecheck8294_RedirectDNSFlipAfterRedirectCheck(t *testing.T) {
	target := recheck8294Server(t, "127.0.0.2", "", 0)
	entry := recheck8294Server(t, "", recheck8294FakeHost(t, target)+"/chat/completions", 307)
	a, home := newCustomOnboardingAPI(t, false)
	a.ssrfChecker = security.NewSSRFChecker([]string{"127.0.0.1"})
	d := &recheck8294DNS{first: "93.184.216.34", next: "127.0.0.2"}
	a.ssrfChecker.SetResolver(d)
	recheck8294Refusal(t, a, home, recheck8294Body(t, entry.srv.URL+"/v1", nil))
	assert.Equal(t, 2, d.count())
	assert.Len(t, entry.requests(), 1)
	assert.Empty(t, target.requests())
	t.Logf("redirect DNS lookups=%d blocked_requests=%d", d.count(), len(target.requests()))
}
func TestWizardRecheck8294_OrdinaryDNSFailureIsWarning(t *testing.T) {
	p := recheck8294Server(t, "", "", 0)
	a, home := newCustomOnboardingAPI(t, false)
	d := &recheck8294DNS{first: "93.184.216.34", err: &net.DNSError{Name: "review-rebind.example.test", Err: "independent injected no such host", IsNotFound: true}}
	a.ssrfChecker = security.NewSSRFChecker(nil)
	a.ssrfChecker.SetResolver(d)
	recheck8294SavedWarning(t, a, home, recheck8294Body(t, recheck8294FakeHost(t, p), nil), true)
	assert.Equal(t, 2, d.count())
	assert.Empty(t, p.requests())
}
func TestWizardRecheck8294_CatalogWarningsUnchanged(t *testing.T) {
	for _, flip := range []bool{false, true} {
		t.Run(fmt.Sprint(flip), func(t *testing.T) {
			p := recheck8294Server(t, "", "", 0)
			a, home := newCustomOnboardingAPI(t, false)
			a.ssrfChecker = security.NewSSRFChecker(nil)
			endpoint := p.srv.URL + "/v1"
			if flip {
				d := &recheck8294DNS{first: "93.184.216.34", next: "127.0.0.1"}
				a.ssrfChecker.SetResolver(d)
				endpoint = recheck8294FakeHost(t, p)
			}
			recheck8294SavedWarning(t, a, home, recheck8294Body(t, endpoint, map[string]string{"id": "openai"}, "protocol"), false)
			assert.Empty(t, p.requests())
		})
	}
}
func TestWizardRecheck8294_InputRefusalsNoWrites(t *testing.T) {
	for _, tc := range []struct{ name, field, value, message string }{
		{"empty-id", "id", "", "provider.id is required"},
		{"spaces-id", "id", "   ", `Choose a custom endpoint name of up to 64 characters, without "/", "\" or "..".`},
		{"unicode-blank-id", "id", "\t \n", `Choose a custom endpoint name of up to 64 characters, without "/", "\" or "..".`},
		{"equals-id", "id", "bad=name", `Choose a custom endpoint name of up to 64 characters, without "/", "\" or "..".`},
		{"spaces-model", "model", " \t \n", "Enter the model name your custom endpoint should use."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := recheck8294Server(t, "", "", 0)
			a, home := newCustomOnboardingAPI(t, false)
			before := recheck8294Snapshot(t, home)
			w := recheck8294Post(t, a, recheck8294Body(t, p.srv.URL+"/v1", map[string]string{tc.field: tc.value}))
			assert.Equal(t, 400, w.Code, "body=%s", w.Body.String())
			want := map[string]any{"error": tc.message}
			if tc.name != "empty-id" {
				want["field"] = tc.field
			}
			assert.Equal(t, want, recheck8294JSON(t, w))
			assert.Empty(t, p.requests())
			recheck8294NoWrite(t, a, home, before)
			t.Logf("case=%s HTTP=%d body=%s", tc.name, w.Code, w.Body.String())
		})
	}
}
func TestWizardRecheck8294_AllowedDNSControlAndTrimmedIdentity(t *testing.T) {
	p := recheck8294Server(t, "", "", 0)
	a, home := newCustomOnboardingAPI(t, false)
	a.ssrfChecker = security.NewSSRFChecker([]string{"127.0.0.1"})
	d := &recheck8294DNS{first: "127.0.0.1", next: "127.0.0.1"}
	a.ssrfChecker.SetResolver(d)
	w := recheck8294Post(t, a, recheck8294Body(t, recheck8294FakeHost(t, p), map[string]string{"id": "  review-custom  ", "model": "  review-deployment  "}))
	require.Equal(t, 200, w.Code, "body=%s", w.Body.String())
	hits := p.requests()
	require.Len(t, hits, 1)
	assert.Equal(t, "POST", hits[0]["method"])
	assert.Equal(t, "/v1/chat/completions", hits[0]["path"])
	assert.Equal(t, "Bearer "+recheck8294Key, hits[0]["auth"])
	assert.Equal(t, recheck8294Key, hits[0]["xkey"])
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(hits[0]["body"]), &body))
	assert.Equal(t, "review-deployment", body["model"])
	cfg, err := config.LoadConfig(filepath.Join(home, "config.json"))
	require.NoError(t, err)
	require.Len(t, cfg.Providers, 1)
	assert.Equal(t, "review-custom", cfg.Providers[0].Provider)
	assert.Equal(t, "review-deployment", cfg.Providers[0].Model)
	assert.Equal(t, "review-custom_API_KEY", cfg.Providers[0].APIKeyRef)
	key, err := a.credStore.Get("review-custom_API_KEY")
	require.NoError(t, err)
	assert.Equal(t, recheck8294Key, key)
	t.Logf("positive control: DNS lookups=%d authenticated_requests=%d", d.count(), len(hits))
}
func TestWizardRecheck8294_OldClientUnknownID(t *testing.T) {
	p := recheck8294Server(t, "", "", 0)
	a, home := newCustomOnboardingAPI(t, false)
	before := recheck8294Snapshot(t, home)
	w := recheck8294Post(t, a, recheck8294Body(t, p.srv.URL, map[string]string{"id": "review-custom"}, "endpoint", "protocol"))
	assert.Equal(t, 400, w.Code)
	assert.Equal(t, map[string]any{"error": `unknown provider "review-custom"`}, recheck8294JSON(t, w))
	assert.Empty(t, p.requests())
	recheck8294NoWrite(t, a, home, before)
}
func TestWizardRecheck8294_PaddedCatalogCharacterization(t *testing.T) {
	// Characterization, not a claim that persisting padding is desirable.
	for _, id := range []string{"openai", " openai "} {
		t.Run(fmt.Sprintf("%q", id), func(t *testing.T) {
			p := recheck8294Server(t, "", "", 0)
			a, home := newCustomOnboardingAPI(t, false)
			w := recheck8294Post(t, a, recheck8294Body(t, p.srv.URL+"/v1", map[string]string{"id": id}, "protocol"))
			require.Equal(t, 200, w.Code, "body=%s", w.Body.String())
			assert.Len(t, p.requests(), 1)
			b, err := os.ReadFile(filepath.Join(home, "config.json"))
			require.NoError(t, err)
			var raw map[string]any
			require.NoError(t, json.Unmarshal(b, &raw))
			row := raw["providers"].([]any)[0].(map[string]any)
			assert.Equal(t, id, row["provider"])
			assert.Equal(t, id+"_API_KEY", row["api_key_ref"])
			_, exists := row["custom"]
			assert.False(t, exists)
			_, exists = row["protocol"]
			assert.False(t, exists)
			def := raw["agents"].(map[string]any)["defaults"].(map[string]any)["default_model"].(map[string]any)
			assert.Equal(t, id, def["provider"])
			key, err := a.credStore.Get(id + "_API_KEY")
			require.NoError(t, err)
			assert.Equal(t, recheck8294Key, key)
			cfg, err := config.LoadConfig(filepath.Join(home, "config.json"))
			require.NoError(t, err)
			assert.Equal(t, "openai", cfg.Providers[0].Provider)
			t.Logf("HTTP=%d saved_provider=%q default_provider=%q credential_ref=%q loaded_provider=%q", w.Code, row["provider"], def["provider"], row["api_key_ref"], cfg.Providers[0].Provider)
		})
	}
}
