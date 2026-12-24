package notifications

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBE2IncidentKindFor_Section141(t *testing.T) {
	cases := []struct {
		name string
		a    ProviderAttempt
		want string
	}{
		{"success", ProviderAttempt{ProviderID: "p", OK: true}, ""},
		{"connection refused", ProviderAttempt{ProviderID: "p", Class: "network", Reason: "connection_refused", Code: "network"}, TypeProviderUnreachable},
		{"502 with code network", ProviderAttempt{ProviderID: "p", Class: "api", Reason: "http_status", Code: "network", Status: 502}, TypeProviderError},
		{"408 with code network", ProviderAttempt{ProviderID: "p", Class: "api", Reason: "http_status", Code: "network", Status: 408}, TypeProviderError},
		{"429", ProviderAttempt{ProviderID: "p", Class: "api", Code: "rate_limited", Status: 429}, TypeProviderRateLimited},
		{"quota", ProviderAttempt{ProviderID: "p", Class: "api", Code: "quota_billing", Status: 402}, TypeProviderQuotaExhausted},
		{"rejected key", ProviderAttempt{ProviderID: "p", Class: "api", Code: "provider_auth_failed", Status: 401}, TypeProviderError},
		{"stream error event", ProviderAttempt{ProviderID: "p", Class: "api", Code: "provider_error"}, TypeProviderError},
		{"ordinary 400 rejection", ProviderAttempt{ProviderID: "p", Class: "api", Code: "provider_rejected", Status: 400}, ""},
		{"unknown failure", ProviderAttempt{ProviderID: "p", Class: "unknown", Code: "network"}, ""},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, IncidentKindFor(c.a), c.name)
	}
}
