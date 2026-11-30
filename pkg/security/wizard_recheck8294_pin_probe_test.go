package security_test

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recheck8294ResolveFunc func(context.Context, string) ([]net.IPAddr, error)

func (f recheck8294ResolveFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

func TestWizardSSRFRecheck8294_DialPinsCheckedNumericIP(t *testing.T) {
	lookups := 0
	sc := security.NewSSRFChecker(nil)
	sc.SetResolver(recheck8294ResolveFunc(func(_ context.Context, host string) ([]net.IPAddr, error) {
		assert.Equal(t, "pin.example.test", host)
		lookups++
		ip := "8.8.8.8"
		if lookups > 2 {
			ip = "127.0.0.1"
		}
		return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil
	}))
	ctx := context.Background()
	require.NoError(t, sc.CheckURL(ctx, "http://pin.example.test/v1"))
	stop := errors.New("review-instrument: stop before OS connect")
	var destinations []string
	dial := sc.SafeDialContext(&net.Dialer{Control: func(network, address string, _ syscall.RawConn) error {
		destinations = append(destinations, address)
		return stop
	}})
	conn, err := dial(ctx, "tcp4", "pin.example.test:443")
	assert.Nil(t, conn)
	require.Error(t, err)
	assert.True(t, errors.Is(err, stop))
	assert.False(t, security.IsBlockedAddress(err))
	assert.Equal(t, []string{"8.8.8.8:443"}, destinations, "the OS dial must see the exact checked numeric address, never a hostname to re-resolve")
	conn, err = dial(ctx, "tcp4", "pin.example.test:443")
	assert.Nil(t, conn)
	require.Error(t, err)
	assert.True(t, security.IsBlockedAddress(err))
	assert.Equal(t, 3, lookups)
	assert.Equal(t, []string{"8.8.8.8:443"}, destinations, "a later blocked answer must not reach even OS socket control")
	t.Logf("DNS lookups=%d numeric_OS_destinations=%v blocked_attempt_reached_OS=false", lookups, destinations)
}
