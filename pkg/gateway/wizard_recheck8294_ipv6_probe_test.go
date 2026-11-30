package gateway

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
)

// The dispatch includes IPv6 and redirects, not only IPv6 with explicit ports.
// A redirect's omitted port must not turn a blocked address into a saveable
// ordinary DNS failure. No listener or request on the blocked target is needed:
// the initial permitted endpoint proves that the redirect actually ran.
func TestWizardRecheck8294_PortlessIPv6Redirect(t *testing.T) {
	for _, target := range []string{"http://[::1]/v1/chat/completions", "http://[::ffff:127.0.0.2]/v1/chat/completions"} {
		t.Run(target, func(t *testing.T) {
			entry := recheck8294Server(t, "", target, http.StatusTemporaryRedirect)
			a, home := newCustomOnboardingAPI(t, false)
			a.ssrfChecker = security.NewSSRFChecker([]string{"127.0.0.1"})
			before := recheck8294Snapshot(t, home)
			w := recheck8294Post(t, a, recheck8294Body(t, entry.srv.URL+"/v1", nil))
			assert.Equal(t, 422, w.Code, "a blocked IPv6 redirect is not an ordinary outage; body=%s", w.Body.String())
			assert.Equal(t, map[string]any{"error": recheck8294Blocked}, recheck8294JSON(t, w))
			assert.Len(t, entry.requests(), 1)
			t.Logf("target=%s HTTP=%d response=%s", target, w.Code, w.Body.String())
			recheck8294NoWrite(t, a, home, before)
		})
	}
}

// Explicit-port control with the same IPv6 addresses: only port spelling differs.
func TestWizardRecheck8294_ExplicitPortIPv6Redirect(t *testing.T) {
	for _, target := range []string{"http://[::1]:80/v1/chat/completions", "http://[::ffff:127.0.0.2]:80/v1/chat/completions"} {
		t.Run(target, func(t *testing.T) {
			entry := recheck8294Server(t, "", target, http.StatusTemporaryRedirect)
			a, home := newCustomOnboardingAPI(t, false)
			a.ssrfChecker = security.NewSSRFChecker([]string{"127.0.0.1"})
			recheck8294Refusal(t, a, home, recheck8294Body(t, entry.srv.URL+"/v1", nil))
			assert.Len(t, entry.requests(), 1)
		})
	}
}
