package agent

// Notifications spec §7.4: the code `network` keeps only network-class
// failures; a provider-side API failure with no more specific code (408, 5xx,
// 529) is `provider_error`; a rejected key stays `provider_auth_failed`.
// Test plan T-15, scenarios S-51 and S-80.

import (
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func TestNetworkSplitCodes(t *testing.T) {
	network := map[string]error{
		"connection refused": errors.New(`Post "http://127.0.0.1:9/v1": dial tcp 127.0.0.1:9: connect: connection refused`),
		"unknown host": fmt.Errorf("request failed: %w", &net.OpError{
			Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "p.invalid", IsNotFound: true},
		}),
		"connection reset":      errors.New("read tcp 10.0.0.1:443: read: connection reset by peer"),
		"untrusted certificate": errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"),
	}
	for name, failure := range network {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, "network", string(TranslateTurnError(failure).Code))
		})
	}

	for _, status := range []int{408, 500, 502, 503, 504, 529} {
		t.Run(fmt.Sprintf("status %d", status), func(t *testing.T) {
			failure := &common.ProviderError{Status: status, Body: `{"error":{"message":"the service failed"}}`}

			require.Equal(t, "provider_error", string(TranslateTurnError(failure).Code))
		})
	}

	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprintf("rejected key %d", status), func(t *testing.T) {
			failure := &common.ProviderError{Status: status, Body: `{"error":{"message":"Incorrect API key provided"}}`}

			require.Equal(t, "provider_auth_failed", string(TranslateTurnError(failure).Code))
		})
	}
}
