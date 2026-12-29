package modelresolve_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
)

func TestConnection_HostedRefusesLocalIPClassesBeforeClientUse(t *testing.T) {
	setEditionAndAllowList(t, config.EditionHosted)
	// Connection selection and client construction are preflight operations;
	// this test does not send an HTTP request to any of these addresses.
	assertUsable(t, "http://models.example:1234/v1")
	control, err := modelresolve.Client(savedRow("http://127.0.0.1:1234/v1"), savedModel)
	require.Nil(t, control)
	require.ErrorContains(t, err, "API endpoint is not allowed on this edition")
	for _, tc := range []struct{ name, host string }{
		{"IPv6 loopback", "[::1]"},
		{"IPv6 link local", "[fe80::1]"},
		{"mapped IPv4 loopback", "[::ffff:127.0.0.1]"},
		{"IPv4 link local", "169.254.10.20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := savedRow("http://" + tc.host + ":1234/v1")
			client, clientErr := modelresolve.Client(row, savedModel)
			require.Nil(t, client, "local address must be refused before a client can be used")
			require.EqualError(t, clientErr, err.Error())
			selected, ok := choose(row)
			require.False(t, ok, "no saved local connection may be selected")
			require.Nil(t, selected)
		})
	}
}
