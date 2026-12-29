package sandbox_test

// Order 20 item 6: an unnamed internal address on a WEB port (80 or 443) must
// be refused by the address check, with its own reason in the audit entry,
// not only by the proxy's port rule. A real peer on port 80/443 would need
// root to bind, so this drives EgressProxy.ServeHTTP directly with its real
// SSRF-safe transport. The transport refuses the literal internal address
// before any dial, so no listener and no root are needed: the 403 and the
// audit reason prove the address check, and the same request does not become
// the plain "host not in egress allow-list" port refusal.

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const internalWebToken2305 = "once-web-internal-2305"
const internalWebReason2305 = "host not in egress allow-list, and its address is internal or reserved"
const notListedReason2305 = "host not in egress allow-list"

func internalWebProxy2305(t *testing.T) (*sandbox.EgressProxy, *[]*audit.Entry) {
	t.Helper()
	var entries []*audit.Entry
	proxy, err := sandbox.NewEgressProxy(nil, func(entry *audit.Entry) {
		entries = append(entries, entry)
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })
	proxy.GrantRunOutside(internalWebToken2305)
	return proxy, &entries
}

func internalWebRequest2305(t *testing.T, proxy *sandbox.EgressProxy, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Proxy-Authorization", "Basic "+
		base64.StdEncoding.EncodeToString([]byte(internalWebToken2305+":run")))
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	return rec
}

func TestEgressInternalAddressWebPorts_2305(t *testing.T) {
	cases := []struct {
		name   string
		method string
		target string
	}{
		{"port_80_plain_http", http.MethodGet, "http://127.0.0.2/"},
		{"port_443_connect", http.MethodConnect, "http://127.0.0.2:443"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			proxy, entries := internalWebProxy2305(t)
			rec := internalWebRequest2305(t, proxy, c.method, c.target)

			require.Equal(t, http.StatusForbidden, rec.Code,
				"an unnamed internal address on a web port must be refused with 403")
			require.NotEmpty(t, *entries, "the refusal must write an audit entry")
			last := (*entries)[len(*entries)-1]
			require.Equal(t, "egress_denied", last.Event)
			require.Equal(t, audit.DecisionDeny, last.Decision)
			require.Equal(t, "127.0.0.2", last.Details["host"])
			require.Equal(t, internalWebReason2305, last.Details["reason"],
				"the audit reason must be the address check's own reason, not the plain port/allow-list refusal")
			require.NotEqual(t, notListedReason2305, last.Details["reason"],
				"the refusal must not be only the port/not-listed denial")
		})
	}
}
