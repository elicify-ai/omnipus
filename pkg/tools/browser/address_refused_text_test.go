package browser

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

// A refused address says where a person can allow it (M-50, M-83). A name that
// could not be looked up says nothing of the kind.
func TestAddressRefusal_SaysWhereToAllowIt(t *testing.T) {
	const refused = "the address 192.168.1.1 is refused by the address protection. " +
		"A person can allow it in Settings → Sandbox & network, under \"Internal network addresses\"."
	m := &BrowserManager{ssrf: security.NewSSRFChecker(nil)}

	require.Equal(t, "browser_navigate: "+refused,
		m.addressRefusal(context.Background(), "browser_navigate", "http://192.168.1.1/admin"))
	require.Equal(t, refused+` The download of "report.csv" was cancelled. Nothing was saved.`,
		refusedDownload(context.Background(), m, &download{address: "http://192.168.1.1/report.csv", name: "report.csv"}))

	require.Equal(t, "browser_navigate: the address shop.example does not exist (name not found).",
		addressFailureText("browser_navigate", "http://shop.example/", &net.DNSError{IsNotFound: true}))
	require.Equal(t, "browser_navigate: the name lookup for shop.example failed (timeout), so the page was not opened. "+
		"Whether the address exists is not known.",
		addressFailureText("browser_navigate", "http://shop.example/", &net.DNSError{Err: "timeout"}))
}
