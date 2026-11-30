package security_test

// Independent review probes for ec0d1bdaa. Error-text compatibility oracles
// are the literal messages in 62d6b7eb5; security outcomes are dispatch B.
import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recheck8294Resolver struct {
	addrs []net.IPAddr
	err   error
}

func (d recheck8294Resolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return d.addrs, d.err
}

func TestWizardSSRFRecheck8294_PolicyTypeAndExactOldMessages(t *testing.T) {
	cases := []struct{ input, want string }{
		{"", "SSRF: nil IP address rejected"},
		{"127.0.0.1", "SSRF: blocked private IP range 127.0.0.1 (127.0.0.0/8)"},
		{"10.1.2.3", "SSRF: blocked private IP range 10.1.2.3 (10.0.0.0/8)"},
		{"169.254.169.254", "SSRF: blocked cloud metadata endpoint 169.254.169.254"},
		{"::ffff:127.0.0.1", "SSRF: blocked private IP range 127.0.0.1 (127.0.0.0/8)"},
		{"::ffff:169.254.169.254", "SSRF: blocked cloud metadata endpoint 169.254.169.254"},
		{"::1", "SSRF: blocked private IPv6 range ::1 (::1/128)"},
		{"fc00::1", "SSRF: blocked private IPv6 range fc00::1 (fc00::/7)"},
		{"fe80::1", "SSRF: blocked private IPv6 range fe80::1 (fe80::/10)"},
		{"ff02::1", "SSRF: blocked private IPv6 range ff02::1 (ff00::/8)"},
		{"2002:7f00:1::", "SSRF: 6to4 address 2002:7f00:1:: embeds blocked IPv4: SSRF: blocked private IP range 127.0.0.1 (127.0.0.0/8)"},
		{"2001:0:0:0:0:0:80ff:fffe", "SSRF: Teredo address 2001::80ff:fffe embeds blocked client IPv4: SSRF: blocked private IP range 127.0.0.1 (127.0.0.0/8)"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			err := security.NewSSRFChecker(nil).CheckIP(net.ParseIP(tc.input))
			require.Error(t, err)
			assert.Equal(t, tc.want, err.Error())
			assert.True(t, security.IsBlockedAddress(err))
			var policy *security.BlockedAddressError
			require.True(t, errors.As(err, &policy))
			require.NotNil(t, policy)
			wrapped := &url.Error{Op: "Post", URL: "http://review.example.test", Err: &net.OpError{Op: "dial", Net: "tcp", Err: fmt.Errorf("outer: %w", err)}}
			assert.True(t, security.IsBlockedAddress(wrapped))
			assert.True(t, security.IsBlockedAddress(errors.Join(errors.New("unrelated"), wrapped)))
			t.Logf("input=%q type=%T old_text=%s", tc.input, err, err.Error())
		})
	}
}
func TestWizardSSRFRecheck8294_PublicAndAllowlistedStillPass(t *testing.T) {
	for _, ip := range []string{"8.8.8.8", "::ffff:8.8.8.8", "2606:4700:4700::1111"} {
		t.Run(ip, func(t *testing.T) { assert.NoError(t, security.NewSSRFChecker(nil).CheckIP(net.ParseIP(ip))) })
	}
	for _, tc := range []struct{ allow, ip string }{{"127.0.0.1", "::ffff:127.0.0.1"}, {"169.254.169.254", "169.254.169.254"}, {"10.0.0.0/8", "10.2.3.4"}, {"fc00::/7", "fd12::1"}} {
		t.Run(tc.allow, func(t *testing.T) {
			assert.NoError(t, security.NewSSRFChecker([]string{tc.allow}).CheckIP(net.ParseIP(tc.ip)))
		})
	}
}
func TestWizardSSRFRecheck8294_NoPolicyFalsePositives(t *testing.T) {
	for _, err := range []error{nil, errors.New("SSRF: blocked private IP range 127.0.0.1 (127.0.0.0/8)"), context.Canceled, &net.DNSError{Name: "review.invalid", Err: "no such host"}, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}} {
		assert.False(t, security.IsBlockedAddress(err), "non-policy error=%v", err)
	}
	sc := security.NewSSRFChecker(nil)
	sc.SetResolver(recheck8294Resolver{err: &net.DNSError{Name: "review.invalid", Err: "injected no such host"}})
	err := sc.CheckURL(context.Background(), "http://review.invalid/v1")
	require.Error(t, err)
	assert.False(t, security.IsBlockedAddress(err))
	_, err = sc.SafeDialContext(nil)(context.Background(), "tcp", "127.0.0.1:80")
	require.EqualError(t, err, "SSRF: SafeDialContext called with nil dialer")
	assert.False(t, security.IsBlockedAddress(err))
	r, err := http.NewRequest(http.MethodGet, "http://8.8.8.8/", nil)
	require.NoError(t, err)
	err = sc.CheckRedirect(r, make([]*http.Request, 10))
	require.EqualError(t, err, "SSRF: too many redirects")
	assert.False(t, security.IsBlockedAddress(err))
}
func TestWizardSSRFRecheck8294_MixedDNSAndDialClassification(t *testing.T) {
	for _, ips := range [][]string{{"8.8.8.8", "10.0.0.2"}, {"10.0.0.2", "8.8.8.8"}, {"2606:4700:4700::1111", "fc00::1"}} {
		t.Run(fmt.Sprint(ips), func(t *testing.T) {
			var addrs []net.IPAddr
			for _, s := range ips {
				addrs = append(addrs, net.IPAddr{IP: net.ParseIP(s)})
			}
			sc := security.NewSSRFChecker(nil)
			sc.SetResolver(recheck8294Resolver{addrs: addrs})
			err := sc.CheckURL(context.Background(), "http://mixed.example.test/v1")
			require.Error(t, err)
			assert.True(t, security.IsBlockedAddress(err))
			conn, err := sc.SafeDialContext(&net.Dialer{})(context.Background(), "tcp", "mixed.example.test:80")
			assert.Nil(t, conn)
			require.Error(t, err)
			assert.True(t, security.IsBlockedAddress(err))
		})
	}
}
func TestWizardSSRFRecheck8294_URLFormsAndIPv6Zone(t *testing.T) {
	// These should identify a blocked literal as policy, not lookup failure.
	// No external DNS is needed for literals; all are local/reserved addresses.
	for _, raw := range []string{"http://127.0.0.1/", "http://[::1]:80/", "http://[::ffff:127.0.0.1]:80/", "http://[fe80::1%25eth0]:80/", "http://[::1]/", "http://[::ffff:127.0.0.1]/"} {
		t.Run(raw, func(t *testing.T) {
			err := security.NewSSRFChecker(nil).CheckURL(context.Background(), raw)
			require.Error(t, err)
			assert.True(t, security.IsBlockedAddress(err), "literal must retain policy classification; err=%v", err)
			t.Logf("URL=%s policy=%v err=%v", raw, security.IsBlockedAddress(err), err)
		})
	}
}
