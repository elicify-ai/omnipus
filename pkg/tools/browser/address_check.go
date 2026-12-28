package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/security"
)

// addressCheckTimeout bounds one address check, which looks up the host name
// once. An unknown host must be reported within six seconds, and a name server
// that never answers must not keep the agent waiting for longer than that.
const addressCheckTimeout = 5 * time.Second

// errFileSchemeBlocked is the file:// refusal. It names the tool that DOES
// work — serve_web, the actual registered name; there is no tool called
// "web_serve" and pointing an agent at one would waste a whole turn — and the
// URL shape it produces, so the agent's next move is obvious instead of being
// a guess.
var errFileSchemeBlocked = errors.New(
	"file:// URLs are blocked: the browser cannot read the agent's filesystem. " +
		"To look at a local file or a site you have built, serve it with the serve_web tool and " +
		"navigate to the /preview/<agent>/<token>/ URL it returns (requires the serve_web tool and " +
		"gateway.preview_enabled)")

// blockedSchemes are URL schemes that bypass network-level SSRF and must be
// denied at the application layer. file:// would bypass Landlock restrictions.
var blockedSchemes = map[string]bool{
	"file":             true,
	"javascript":       true,
	"data":             true,
	"chrome":           true,
	"chrome-extension": true,
}

// ValidateURL checks a URL against SSRF rules and blocked schemes.
// Returns an error if navigation should be denied.
func (m *BrowserManager) ValidateURL(ctx context.Context, rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("browser: invalid URL %q: %w", rawURL, err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme == "" {
		return fmt.Errorf("browser: URL %q has no scheme — use http:// or https://", rawURL)
	}
	if blockedSchemes[scheme] {
		// file:// gets its own message. The other four blocked schemes are
		// things an agent tried and should stop trying; file:// is almost
		// always an agent trying to LOOK AT SOMETHING IT JUST BUILT, and
		// "blocked for security reasons" leaves it with nowhere to go. There
		// is somewhere to go, so the error says where.
		if scheme == "file" {
			return fmt.Errorf("browser: %w", errFileSchemeBlocked)
		}
		return fmt.Errorf("browser: %s:// URLs are blocked for security reasons", scheme)
	}
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("browser: only http:// and https:// URLs are permitted, got %s://", scheme)
	}

	// SSRF check: resolve host, block private IPs and cloud metadata (SEC-24)
	if err := m.ssrf.CheckURL(ctx, rawURL); err != nil {
		return fmt.Errorf("browser: navigation blocked by SSRF policy: %w", err)
	}

	return nil
}

// checkAddress is ValidateURL within addressCheckTimeout.
func (m *BrowserManager) checkAddress(ctx context.Context, rawURL string) error {
	ctx, cancel := context.WithTimeout(ctx, addressCheckTimeout)
	defer cancel()
	return m.ValidateURL(ctx, rawURL)
}

// addressRefusal checks rawURL for a tool that opens addresses and returns the
// message for the agent, or "" when the address may be opened.
func (m *BrowserManager) addressRefusal(ctx context.Context, toolName, rawURL string) string {
	err := m.checkAddress(ctx, rawURL)
	if err == nil {
		return ""
	}
	return addressFailureText(toolName, rawURL, err)
}

// addressFailureText says why the address check did not let rawURL through. A
// host name that does not exist, a name server that did not answer and a
// refused address are three different things, and only the last one is a
// refusal.
func addressFailureText(toolName, rawURL string, err error) string {
	host := targetHostForTool(rawURL)
	if security.IsBlockedAddress(err) {
		return fmt.Sprintf("%s: the address %s is refused by the address protection. "+
			"A person can allow it in Settings → Sandbox & network, under \"Internal network addresses\".", toolName, host)
	}
	var lookup *net.DNSError
	if errors.As(err, &lookup) {
		if lookup.IsNotFound {
			return nameNotFoundText(toolName, host)
		}
		return fmt.Sprintf(
			"%s: the name lookup for %s failed (%s), so the page was not opened. Whether the address exists is not known.",
			toolName, host, lookup.Err,
		)
	}
	return toolName + ": " + strings.TrimPrefix(err.Error(), "browser: ")
}

func nameNotFoundText(toolName, host string) string {
	return fmt.Sprintf("%s: the address %s does not exist (name not found).", toolName, host)
}
