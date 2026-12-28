// This file implements SEC-24 (SSRF protection) from the Omnipus BRD:
// blocking outbound HTTP requests to private/internal IP ranges, cloud metadata
// endpoints, and providing DNS rebinding protection.

package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// Private and reserved IPv4 CIDR ranges that SSRF protection blocks.
var privateIPv4Ranges = []string{
	"10.0.0.0/8",      // RFC 1918
	"172.16.0.0/12",   // RFC 1918
	"192.168.0.0/16",  // RFC 1918
	"169.254.0.0/16",  // Link-local
	"127.0.0.0/8",     // Loopback
	"0.0.0.0/8",       // Current network
	"100.64.0.0/10",   // Shared address space (CGN)
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // Documentation (TEST-NET-1)
	"198.18.0.0/15",   // Benchmarking
	"198.51.100.0/24", // Documentation (TEST-NET-2)
	"203.0.113.0/24",  // Documentation (TEST-NET-3)
	// 224.0.0.0/4 (multicast) is not a meaningful unicast SSRF target, but is
	// blocked anyway for defense-in-depth: found during the web_fetch SSRF
	// consolidation (2026-07-07) as a class the old hand-rolled
	// isPrivateOrRestrictedIP checked (via net.IP.IsMulticast()) that this
	// checker's CIDR list did not yet cover.
	"224.0.0.0/4", // Multicast
}

// Private and reserved IPv6 ranges.
var privateIPv6Ranges = []string{
	"::/128",        // Unspecified address
	"::1/128",       // Loopback
	"fe80::/10",     // Link-local
	"fc00::/7",      // Unique local
	"ff00::/8",      // Multicast (see 224.0.0.0/4 comment above — same rationale)
	"::ffff:0:0/96", // IPv4-mapped — checked individually against IPv4 rules
}

// SSRFChecker validates IP addresses and hostnames against SSRF rules.
//
// The zero value (e.g. `var sc SSRFChecker`, or a struct literal that skips
// NewSSRFChecker) is safe to use directly: ipv4Nets/ipv6Nets/resolver are
// lazily populated with the built-in block-list and default DNS resolver on
// first use via initOnce (see ensureInit). This is a deliberate fail-closed
// property — a misconstructed checker must still enforce the full built-in
// private/reserved-range block list, never silently permit every private IP
// because its block-list slices happened to be nil. The allow list of a zero
// value is empty until SetAllowInternal fills it.
type SSRFChecker struct {
	initOnce sync.Once

	// ipv4Nets and ipv6Nets are READ-ONLY after NewSSRFChecker (or
	// ensureInit, for a zero-value checker) populates them:
	// CloneWithGatewayOrigin shares them by reference.
	ipv4Nets []*net.IPNet
	ipv6Nets []*net.IPNet
	// allow is the operator's allow list. A checker and all its clones share
	// this ONE holder on purpose, so SetAllowInternal reaches everybody who
	// was handed any of them. The list inside is never changed in place, only
	// replaced as a whole.
	allow    *atomic.Pointer[allowRules]
	resolver Resolver // DNS resolver (injectable for testing)

	// gwMu guards gatewayHost/gatewayPort — the FR-018 / ADR-044 D2 gateway-
	// origin exception (see AllowGatewayOrigin). Zero value (gatewayHost=="")
	// means no exception is configured, which is fail-closed: isAllowedGatewayOrigin
	// always returns false and CheckURL falls through to the normal, fully
	// restrictive SSRF path. A separate mutex (rather than reusing initOnce)
	// because this is mutable operator/wiring state that may be set once at
	// boot and read on every navigation, not a one-time lazy default.
	gwMu        sync.RWMutex
	gatewayHost string // lower-cased; "" = no gateway origin configured
	gatewayPort int    // 0 = no gateway origin configured
}

// allowRules is one parsed allow list. Immutable once it is in use.
type allowRules struct {
	entries []string        // as given, to recognise an unchanged list
	names   map[string]bool // exact IPs and hostnames
	cidrs   []*net.IPNet    // ranges
}

// ensureInit lazily populates the built-in CIDR block-lists and default DNS
// resolver so that even a zero-value SSRFChecker enforces SSRF protection.
// Called at the top of every method that reads ipv4Nets, ipv6Nets, or
// resolver. Guarded by initOnce so a checker constructed via NewSSRFChecker
// (which already populates these fields) pays only a single no-op atomic
// check per instance, not a rebuild.
//
// Threat model: without this guard, `var sc SSRFChecker` has empty
// ipv4Nets/ipv6Nets slices, so CheckIP's range-membership loops never match
// and every private/loopback/RFC1918/link-local/cloud-metadata IP silently
// passes as "safe" (fail OPEN) — a silent SSRF-defense bypass. CheckHost
// would additionally panic on a nil resolver. Lazily building the same
// defaults NewSSRFChecker(nil) would have built closes both gaps: the zero
// value now fails CLOSED (blocks the full built-in range list) with no
// allowlist, exactly matching NewSSRFChecker(nil)'s behavior.
func (sc *SSRFChecker) ensureInit() {
	sc.initOnce.Do(func() {
		if sc.ipv4Nets == nil {
			for _, cidr := range privateIPv4Ranges {
				_, ipNet, err := net.ParseCIDR(cidr)
				if err != nil {
					panic(fmt.Sprintf("BUG: invalid hardcoded IPv4 CIDR %q: %v", cidr, err))
				}
				sc.ipv4Nets = append(sc.ipv4Nets, ipNet)
			}
		}
		if sc.ipv6Nets == nil {
			for _, cidr := range privateIPv6Ranges {
				_, ipNet, err := net.ParseCIDR(cidr)
				if err != nil {
					panic(fmt.Sprintf("BUG: invalid hardcoded IPv6 CIDR %q: %v", cidr, err))
				}
				sc.ipv6Nets = append(sc.ipv6Nets, ipNet)
			}
		}
		if sc.resolver == nil {
			sc.resolver = &defaultResolver{r: net.DefaultResolver}
		}
		if sc.allow == nil {
			sc.allow = new(atomic.Pointer[allowRules])
			sc.allow.Store(&allowRules{})
		}
	})
}

// Resolver abstracts DNS resolution for testability.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// defaultResolver wraps net.Resolver.
type defaultResolver struct {
	r *net.Resolver
}

func (d *defaultResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return d.r.LookupIPAddr(ctx, host)
}

// NewSSRFChecker creates an SSRF checker with the given allowlist.
//
// Each entry in allowInternal may be:
//   - An exact IPv4 or IPv6 address (e.g. "192.168.1.5", "::1")
//   - A CIDR range (e.g. "10.0.0.0/8", "fc00::/7")
//   - A hostname (e.g. "localhost", "internal.corp")
//
// When a hostname is provided, CheckHost skips SSRF blocking for that exact
// hostname (case-insensitive). When a CIDR or IP is provided, CheckIP permits
// connections to addresses that fall within the range.
func NewSSRFChecker(allowInternal []string) *SSRFChecker {
	sc := &SSRFChecker{resolver: &defaultResolver{r: net.DefaultResolver}}

	for _, cidr := range privateIPv4Ranges {
		_, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(fmt.Sprintf("BUG: invalid hardcoded IPv4 CIDR %q: %v", cidr, err))
		}
		sc.ipv4Nets = append(sc.ipv4Nets, ipNet)
	}

	for _, cidr := range privateIPv6Ranges {
		_, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(fmt.Sprintf("BUG: invalid hardcoded IPv6 CIDR %q: %v", cidr, err))
		}
		sc.ipv6Nets = append(sc.ipv6Nets, ipNet)
	}

	sc.SetAllowInternal(allowInternal)
	return sc
}

// SetAllowInternal replaces the allow list; the entries are those of
// NewSSRFChecker. It takes effect at once for this checker, every clone made
// from it and every client either of them handed out: the next check uses the
// new list, and SafeClient opens new connections. Safe for concurrent use. It
// returns the number of entries before and whether the list changed.
func (sc *SSRFChecker) SetAllowInternal(allowInternal []string) (before int, changed bool) {
	sc.ensureInit()
	current := sc.allow.Load().entries
	if slices.Equal(current, allowInternal) {
		return len(current), false
	}
	sc.allow.Store(parseAllowRules(allowInternal))
	return len(current), true
}

// parseAllowRules parses each entry as a CIDR, exact IP, or hostname. CIDRs
// are stored for range-based IP checks; IPs and hostnames are stored in the
// names map for O(1) lookups.
func parseAllowRules(allowInternal []string) *allowRules {
	rules := &allowRules{entries: slices.Clone(allowInternal), names: make(map[string]bool)}
	for _, entry := range allowInternal {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		// Try CIDR first (e.g. "10.0.0.0/8").
		if _, ipNet, err := net.ParseCIDR(entry); err == nil {
			rules.cidrs = append(rules.cidrs, ipNet)
			continue
		}
		// Try exact IP (e.g. "127.0.0.1", "::1"). Normalise to canonical string
		// so "127.001" and "127.0.0.1" both match "127.0.0.1".
		if ip := net.ParseIP(entry); ip != nil {
			rules.names[ip.String()] = true
			continue
		}
		// Treat as a hostname (e.g. "localhost", "internal.corp").
		// Store in lower-case for case-insensitive matching in CheckHost.
		rules.names[strings.ToLower(entry)] = true
	}
	return rules
}

// hostNameRE matches a host name that can be looked up: labels of at most 63
// letters, digits, hyphens and underscores, separated by single dots. Settings is
// stricter about underscores and does not look at the labels; here the entry is
// only named in a warning, so it must not name one that works.
var hostNameRE = regexp.MustCompile(`^\w([\w-]{0,61}\w)?(\.\w([\w-]{0,61}\w)?)*\.?$`)

// AllowListNotes names the entries of an allow list an operator should be
// warned about: ranges that open every address, and entries that are no
// address, range or host name and therefore never match.
func AllowListNotes(allowInternal []string) (openAll, unreadable []string) {
	for _, entry := range allowInternal {
		name := strings.TrimSpace(entry)
		if _, ipNet, err := net.ParseCIDR(name); err == nil {
			if ones, _ := ipNet.Mask.Size(); ones == 0 {
				openAll = append(openAll, entry)
			}
			continue
		}
		if net.ParseIP(name) == nil && !hostNameRE.MatchString(name) {
			unreadable = append(unreadable, entry)
		}
	}
	return openAll, unreadable
}

// SetResolver overrides the DNS resolver (for testing).
func (sc *SSRFChecker) SetResolver(r Resolver) {
	sc.resolver = r
}

// requiredGatewayOriginPathPrefix is the only path the gateway-origin SSRF
// exception permits (ADR-073). Before ADR-073 the exception matched on
// host:port alone, which — since it is evaluated before every other SSRF
// check, including the loopback CIDR block — let the agent's browser reach
// ANY path on the gateway's own origin, not just the /preview/ surface the
// exception exists for. That included the gateway's own internal REST API
// (e.g. /api/v1/config), which an agent could reach via browser_navigate
// even when explicitly denied the read_file/http tools that would otherwise
// be needed to read it, and — because a human's browser session to the live
// preview panel can carry standing gateway auth — potentially as an
// authenticated admin request. web_serve never needs the browser to reach
// anything outside /preview/: dev-mode servers are reverse-proxied through
// it (see rest_preview.go's proxyDevRequest) rather than navigated to
// directly, by design. Scoping the exception to this prefix closes that gap
// with no loss of legitimate function for either static or dev-mode
// previews.
const requiredGatewayOriginPathPrefix = "/preview/"

// AllowGatewayOrigin scopes a single, exact gateway host:port pair, AND the
// /preview/ path prefix on it (ADR-073), as an SSRF exception (FR-018,
// ADR-044 D2). It exists so the agent's built-in browser can reach the
// gateway's OWN preview URL (`http://localhost:<port>/preview/…`, the
// literal form `serve_web` emits when `gateway.public_url` is unset)
// without opening blanket loopback access to arbitrary local ports — the
// naive "allow localhost" the ADR explicitly rejects.
//
// host is matched case-insensitively; whitespace is trimmed. Passing an
// empty host or a non-positive/out-of-range port clears any previously
// configured exception, restoring the fail-closed default (no gateway
// origin allowed). There is only ever one gateway origin configured at a
// time — this is not a general-purpose allowlist mechanism, and calling it
// again replaces the prior value rather than adding to a set.
//
// See CheckURL / isAllowedGatewayOrigin for exactly what this permits: an
// exact host:port match, evaluated before any other SSRF check (including
// the 127.0.0.0/8 CIDR block). When host is "localhost" (the expected
// caller usage per D2 — the wiring lives in pkg/agent/loop.go), the
// resolved-loopback literal forms "127.0.0.1" and "::1" are ALSO accepted
// for the same port, matching r4 OBS-003's requirement to cover both the
// pre-resolution token and the resolved forms. A different configured host
// gets literal host:port matching only — no loopback expansion.
//
// Thread-safe (guarded by an internal RWMutex); intended to be called once
// at boot before the checker starts serving concurrent CheckURL calls, but
// safe to call at any time.
func (sc *SSRFChecker) AllowGatewayOrigin(host string, port int) {
	sc.gwMu.Lock()
	defer sc.gwMu.Unlock()

	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || port <= 0 || port > 65535 {
		// Invalid/cleared configuration — restore the fail-closed default
		// rather than storing a partial or nonsensical exception.
		sc.gatewayHost = ""
		sc.gatewayPort = 0
		return
	}
	sc.gatewayHost = host
	sc.gatewayPort = port
}

// CloneWithGatewayOrigin returns an SSRFChecker that shares this checker's
// block-lists, allow list and resolver but carries its OWN gateway-origin
// exception. Setting or clearing the clone's exception never affects the
// receiver; a later SetAllowInternal on either reaches both.
//
// Use this to grant a single tool (e.g. an agent's built-in browser) reach to
// the gateway's own origin via AllowGatewayOrigin WITHOUT widening the shared
// singleton that provider base_url and skill-installer URL validation also
// consult (ADR-044 D2). Calling AllowGatewayOrigin directly on the shared
// singleton would silently allow http://localhost:<gateway.port> on those
// unrelated CheckURL paths too — the "blanket loopback" the ADR rejected.
//
// The shared block-lists are read-only after NewSSRFChecker populates them and
// the shared allow list is replaced atomically, so sharing them is safe for
// concurrent reads. The clone gets fresh sync primitives (its own initOnce and
// gwMu); ensureInit on the clone is a no-op because the aliased block-lists are
// already populated.
func (sc *SSRFChecker) CloneWithGatewayOrigin(host string, port int) *SSRFChecker {
	sc.ensureInit() // populate the shared block-lists/resolver before aliasing them
	clone := &SSRFChecker{
		ipv4Nets: sc.ipv4Nets,
		ipv6Nets: sc.ipv6Nets,
		allow:    sc.allow,
		resolver: sc.resolver,
	}
	clone.AllowGatewayOrigin(host, port)
	return clone
}

// isAllowedGatewayOrigin reports whether rawURL's literal (pre-resolution)
// host:port exactly matches the gateway origin configured via
// AllowGatewayOrigin, AND rawURL's path starts with
// requiredGatewayOriginPathPrefix (ADR-073) — or the URL belongs to the
// ADR-094 Mode 1 label class. Fails closed: if no gateway origin has been
// configured, the port doesn't match (a portless URL's EFFECTIVE port — its
// scheme default, 80 http / 443 https — must equal the wired gateway port),
// or the path isn't under /preview/ (exact-host exception), this always
// returns false and CheckURL falls through to the full SSRF path.
//
// The host:port match is on host:port only, NOT scheme: both http:// and
// https:// to the configured gateway host:port are accepted. This is
// intentional and harmless — a scheme mismatch against a plain-HTTP loopback
// gateway simply fails at the transport layer, and the exception exists only
// so the agent can reach its own gateway's preview origin, which is a single
// host:port regardless of scheme.
func (sc *SSRFChecker) isAllowedGatewayOrigin(rawURL string) bool {
	sc.gwMu.RLock()
	gwHost, gwPort := sc.gatewayHost, sc.gatewayPort
	sc.gwMu.RUnlock()

	if gwHost == "" || gwPort <= 0 {
		return false // no exception configured — fail closed
	}

	host, portStr, hasExplicitPort := extractHostPort(rawURL)
	if hasExplicitPort {
		port, err := strconv.Atoi(portStr)
		if err != nil || port != gwPort {
			return false
		}
	} else {
		// A PORTLESS URL's effective port is its scheme default (80 http /
		// 443 https). Both mints emit exactly this portless form on an
		// implicit-80/443 canonical origin, where canonicalGatewayOrigin /
		// resolveMainOrigin drop the port: the Mode 1 isolated_url
		// (pkg/gateway/middleware/preview_label.go::PreviewIsolatedURL,
		// spec DS-3 row 10) since fix3 (SL-F2), and the Mode 2 URL
		// (pkg/tools/web_serve.go::executeStatic builds
		// origin + "/preview/<agent>/<token>/" from that origin) since
		// fix9 (gate wave-3 F1). fix9: the exact-host /preview/ exception
		// therefore ALSO admits the portless form, mirroring fix3's
		// label-class admission, under the same fail-closed rules as the
		// explicit-port branch below: the scheme must be http(s), the
		// scheme-default port must equal the wired gateway port (a portless
		// URL against any other wired port is refused), the host must match
		// the configured gateway host (or the localhost-only resolved-
		// loopback literals), and the path must stay under /preview/.
		if !schemeIsHTTPish(rawURL) {
			return false
		}
		if schemeDefaultPort(rawURL) != gwPort {
			return false
		}
		host = strings.ToLower(extractHost(rawURL))
	}

	host = strings.ToLower(host)

	// ADR-094 FR-021: the Mode 1 preview-label class — one grammar-valid
	// label + exactly ".localhost" + the wired gateway port — is admitted
	// for ANY path, independent of the exact-host exception below. The
	// scheme must be http(s): extractHostPort ignores the scheme, so an
	// ftp:// URL with the same authority would otherwise sneak through the
	// grammar match (DS-6 row 5). There is deliberately NO registry consult
	// and NO entropy floor here (spec F-1: admission is deployment-agnostic;
	// the gateway's label registry — a 404 for an unknown label — is the
	// real Mode-1 gate) and NO wildcard expansion — exactly one label.
	if schemeIsHTTPish(rawURL) {
		if label, _, isLabel := middleware.ParsePreviewLabelHost(host); isLabel && middleware.IsValidPreviewLabel(label) {
			return true
		}
	}
	hostMatches := host == gwHost
	if !hostMatches {
		// Accept the resolved-loopback literal forms as equivalent to a
		// configured "localhost" gateway host (r4 OBS-003) — but ONLY when the
		// configured host is itself "localhost". This does not generalize to an
		// arbitrary configured host, so it can never be used to smuggle in a
		// blanket loopback allowance for a non-localhost gateway origin.
		hostMatches = gwHost == "localhost" && (host == "127.0.0.1" || host == "::1")
	}
	if !hostMatches {
		return false
	}

	// ADR-073: host:port alone is not enough — the exception exists only for
	// the preview surface, not the whole gateway origin (which includes the
	// internal REST API). Require the path to actually be under /preview/.
	return strings.HasPrefix(extractPath(rawURL), requiredGatewayOriginPathPrefix)
}

// schemeIsHTTPish reports whether rawURL carries an explicit http(s) scheme.
// stripURLToAuthority discards the scheme, but the preview-label class
// (isAllowedGatewayOrigin's ADR-094 branch) is http(s)-only (DS-6 row 5:
// ftp:// with a matching authority must refuse), so the scheme is re-checked
// at the string level. A URL with no "://" at all is not http-ish.
func schemeIsHTTPish(rawURL string) bool {
	idx := strings.Index(rawURL, "://")
	if idx == -1 {
		return false
	}
	scheme := strings.ToLower(rawURL[:idx])
	return scheme == "http" || scheme == "https"
}

// schemeDefaultPort reports rawURL's scheme-default (portless) effective
// port: 443 for https, 80 for http, 0 for anything else. The portless twin
// of schemeIsHTTPish's string-level scheme read (fix3, SL-F2).
func schemeDefaultPort(rawURL string) int {
	idx := strings.Index(rawURL, "://")
	if idx == -1 {
		return 0
	}
	switch strings.ToLower(rawURL[:idx]) {
	case "https":
		return 443
	case "http":
		return 80
	}
	return 0
}

// extractPath returns rawURL's path component (query string and fragment
// stripped), or "" if rawURL has no path at all (e.g. a bare "host:port" or
// "host:port?query"). Mirrors stripURLToAuthority's manual, allocation-light
// parsing style rather than pulling in net/url for this narrow use.
//
// fix10 (security-lead MINOR): the returned path is NORMALISED — dot
// segments (".." and ".") and duplicate separators are resolved with
// path.Clean semantics — so a caller matching a literal prefix such as
// /preview/ cannot be fooled by /preview/../api/v1/config, which passes the
// literal check but names the internal API. The trailing slash is preserved
// (path.Clean discards it), because at the /preview/ prefix boundary the
// slash is the difference between the preview surface and the bare prefix.
func extractPath(rawURL string) string {
	u := rawURL
	if idx := strings.Index(u, "://"); idx != -1 {
		u = u[idx+3:]
	}
	idx := strings.IndexByte(u, '/')
	if idx == -1 {
		return ""
	}
	p := u[idx:]
	if qIdx := strings.IndexAny(p, "?#"); qIdx != -1 {
		p = p[:qIdx]
	}
	cleaned := path.Clean(p)
	if strings.HasSuffix(p, "/") && !strings.HasSuffix(cleaned, "/") {
		cleaned += "/"
	}
	return cleaned
}

// BlockedAddressError is the guard's address-policy refusal: CheckIP found
// the address in a private, reserved or metadata range (or there was no
// address). CheckHost, CheckURL, SafeDialContext and CheckRedirect return it
// wrapped, so a caller can tell "the guard refused this address" from an
// ordinary resolution or connection failure with IsBlockedAddress. The text
// is exactly what these refusals said before the type existed.
type BlockedAddressError struct {
	msg string
}

func (e *BlockedAddressError) Error() string { return e.msg }

func blockedAddress(format string, args ...any) error {
	return &BlockedAddressError{msg: fmt.Sprintf(format, args...)}
}

// IsBlockedAddress reports whether err is, or wraps, a BlockedAddressError.
func IsBlockedAddress(err error) bool {
	var blocked *BlockedAddressError
	return errors.As(err, &blocked)
}

// CheckIP verifies that an IP address is not in a private/reserved range.
// Returns an error if the IP is blocked, nil if it is safe.
func (sc *SSRFChecker) CheckIP(ip net.IP) error {
	sc.ensureInit()
	return sc.checkIP(ip, sc.allow.Load())
}

// checkIP is CheckIP against one given allow list, so that a decision about
// several addresses is made with a single list.
func (sc *SSRFChecker) checkIP(ip net.IP, allowed *allowRules) error {
	if ip == nil {
		return blockedAddress("SSRF: nil IP address rejected")
	}
	ipStr := ip.String()

	// Check exact-IP allowlist first (O(1)).
	if allowed.names[ipStr] {
		return nil
	}

	// Check CIDR allowlist — caller has opted-in to these internal ranges.
	for _, allowNet := range allowed.cidrs {
		if allowNet.Contains(ip) {
			return nil
		}
		// Also check against the IPv4 form when the address is IPv4-mapped IPv6.
		if ip4 := ip.To4(); ip4 != nil && allowNet.Contains(ip4) {
			return nil
		}
	}

	// Cloud metadata endpoint (exact match — always blocked unless allowlisted above).
	if ipStr == "169.254.169.254" {
		return blockedAddress("SSRF: blocked cloud metadata endpoint %s", ipStr)
	}

	// Unwrap IPv4-mapped IPv6 addresses and check IPv4 ranges
	if ip4 := ip.To4(); ip4 != nil {
		for _, ipNet := range sc.ipv4Nets {
			if ipNet.Contains(ip4) {
				return blockedAddress("SSRF: blocked private IP range %s (%s)", ipStr, ipNet.String())
			}
		}
		return nil
	}

	// 6to4 addresses (RFC 3056 — 2002::/16): the embedded IPv4 address occupies
	// bytes [2:6] of the IPv6 address. Unwrap and re-check against IPv4 rules so
	// that e.g. 2002:7f00:0001:: (which encodes 127.0.0.1) is correctly blocked.
	if len(ip) == net.IPv6len && ip[0] == 0x20 && ip[1] == 0x02 {
		embedded4 := net.IPv4(ip[2], ip[3], ip[4], ip[5])
		if err := sc.checkIP(embedded4, allowed); err != nil {
			return fmt.Errorf("SSRF: 6to4 address %s embeds blocked IPv4: %w", ipStr, err)
		}
		// embedded4 is safe; fall through to standard IPv6 checks below.
	}

	// Teredo addresses (RFC 4380 — 2001:0000::/32): the client's IPv4 address
	// occupies bytes [12:16], XOR-inverted with 0xFF. Unwrap and re-check.
	if len(ip) == net.IPv6len && ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x00 && ip[3] == 0x00 {
		client4 := net.IPv4(ip[12]^0xff, ip[13]^0xff, ip[14]^0xff, ip[15]^0xff)
		if err := sc.checkIP(client4, allowed); err != nil {
			return fmt.Errorf("SSRF: Teredo address %s embeds blocked client IPv4: %w", ipStr, err)
		}
		// client4 is safe; fall through to standard IPv6 checks below.
	}

	// Pure IPv6
	for _, ipNet := range sc.ipv6Nets {
		if ipNet.Contains(ip) {
			return blockedAddress("SSRF: blocked private IPv6 range %s (%s)", ipStr, ipNet.String())
		}
	}

	return nil
}

// CheckHost resolves a hostname and checks all resolved IPs against SSRF rules.
// This provides DNS rebinding protection (SEC-24).
//
// When a hostname is present in the allowInternal list supplied to NewSSRFChecker,
// SSRF blocking is skipped entirely for that hostname (the resolved IPs are not
// individually checked). This lets operators explicitly permit internal services
// by name (e.g. "localhost", "internal.corp") without having to enumerate IPs.
func (sc *SSRFChecker) CheckHost(ctx context.Context, host string) ([]net.IPAddr, error) {
	sc.ensureInit()

	// If host is already an IP, check it directly.
	if ip := net.ParseIP(host); ip != nil {
		if err := sc.CheckIP(ip); err != nil {
			return nil, err
		}
		return []net.IPAddr{{IP: ip}}, nil
	}

	// Resolve hostname
	addrs, err := sc.resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("DNS resolution failed for %s: %w", host, err)
	}

	// The whole decision uses one allow list: the one in force after the
	// lookup, which can take a while.
	allowed := sc.allow.Load()

	// Check hostname allowlist (case-insensitive).
	// This lets operators allowlist by name without enumerating IPs.
	if allowed.names[strings.ToLower(host)] {
		return addrs, nil
	}

	if len(addrs) == 0 {
		return nil, fmt.Errorf("DNS resolution failed for %s: no addresses found", host)
	}

	// Check ALL resolved IPs
	for _, addr := range addrs {
		if err := sc.checkIP(addr.IP, allowed); err != nil {
			return nil, fmt.Errorf("SSRF: hostname %s resolved to blocked IP %s: %w", host, addr.IP, err)
		}
	}

	return addrs, nil
}

// CheckURL validates a URL string against SSRF rules.
// Extracts the host, resolves it, and checks all resolved IPs.
func (sc *SSRFChecker) CheckURL(ctx context.Context, rawURL string) error {
	// FR-018 / ADR-044 D2: the gateway-origin exception is evaluated FIRST —
	// before host extraction and before the 127.0.0.0/8 CIDR block below —
	// so the built-in browser can reach the gateway's own preview URL. This
	// is a new, narrowly-scoped exact host:port match (see
	// isAllowedGatewayOrigin); every other loopback port, and every other
	// host, still runs the full SSRF path below.
	if sc.isAllowedGatewayOrigin(rawURL) {
		return nil
	}

	host := extractHost(rawURL)
	if host == "" {
		return fmt.Errorf("SSRF: cannot extract host from URL %q", rawURL)
	}

	_, err := sc.CheckHost(ctx, host)
	return err
}

// extractHost extracts the hostname (without port) from a URL, with an IP
// literal normalised so CheckHost recognises it (see normalizeHostLiteral).
func extractHost(rawURL string) string {
	host, _, _ := stripURLToAuthority(rawURL)
	return normalizeHostLiteral(host)
}

// normalizeHostLiteral turns the IP-literal spellings a URL can carry into
// the bare address CheckHost's literal check expects: an IPv6 literal written
// without a port keeps its brackets after stripURLToAuthority ("[::1]"), an
// IPv6 zone ("fe80::1%25eth0") makes net.ParseIP fail, and so does an IP
// literal's trailing dot ("127.0.0.1."). Left as they were, each fell through
// to a DNS lookup and an untyped resolution error instead of the address-
// policy refusal its explicit-port form gets (#1700 re-check F1). Host names
// are returned unchanged.
func normalizeHostLiteral(host string) string {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if i := strings.IndexByte(host, '%'); i > 0 && net.ParseIP(host[:i]) != nil {
		host = host[:i]
	}
	if trimmed := strings.TrimSuffix(host, "."); trimmed != host && net.ParseIP(trimmed) != nil {
		host = trimmed
	}
	return host
}

// extractHostPort extracts the literal host AND port from a URL's authority
// section, without any DNS resolution. Unlike extractHost (which discards
// the port), this preserves it — used exclusively by the gateway-origin
// exception (isAllowedGatewayOrigin), which must match on the literal,
// pre-resolution host:port token exactly as serve_web emits it (e.g.
// "localhost:5000"), before any resolution or CIDR check runs.
//
// ok is false when the URL has no explicit port (e.g. a bare
// "https://example.com" defaulting to 443). That is NOT "never matches":
// since fix3 (SL-F2) the portless label class and since fix9 (wave-3 F1)
// the portless exact-host /preview/ exception are matched from the scheme-
// default effective port instead — isAllowedGatewayOrigin routes a portless
// URL down its scheme-default-port branch. ok=false only means the literal
// port token is absent.
func extractHostPort(rawURL string) (host, port string, ok bool) {
	_, authority, hadPort := stripURLToAuthority(rawURL)
	if !hadPort {
		return "", "", false
	}
	h, p, err := net.SplitHostPort(authority)
	if err != nil {
		return "", "", false
	}
	return h, p, true
}

// stripURLToAuthority strips scheme, path, and userinfo from rawURL, leaving
// just the host[:port] authority component. Returns the host-only form
// (port stripped, matching extractHost's historical behavior), the raw
// authority string (host[:port] as written, for extractHostPort), and
// whether an explicit port was present.
func stripURLToAuthority(rawURL string) (hostOnly, authority string, hadPort bool) {
	url := rawURL
	// Remove scheme
	if idx := strings.Index(url, "://"); idx != -1 {
		url = url[idx+3:]
	}
	// Remove path
	if idx := strings.IndexAny(url, "/?#"); idx != -1 {
		url = url[:idx]
	}
	// Remove userinfo
	if idx := strings.LastIndex(url, "@"); idx != -1 {
		url = url[idx+1:]
	}
	authority = url
	// Remove port
	host, _, err := net.SplitHostPort(url)
	if err != nil {
		return url, authority, false
	}
	return host, authority, true
}

// SafeTransport returns an http.Transport that enforces SSRF rules on all connections.
func (sc *SSRFChecker) SafeTransport() *http.Transport {
	return &http.Transport{
		DialContext:         sc.SafeDialContext(&net.Dialer{Timeout: 30 * time.Second}),
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

// SafeDialContext returns a DialContext function that enforces SSRF rules —
// dial-time re-resolution of the target host followed by a CheckIP pass over
// every candidate address — using the given dialer's timeout/keep-alive
// settings. Re-resolving at connect time (rather than trusting a pre-flight
// resolution) closes the DNS-rebinding TOCTOU window where a hostname
// resolves to a public IP during an earlier check but a private IP by the
// time the connection is actually made.
//
// This exists as its own method (rather than being inlined into
// SafeTransport) so callers that need their own *http.Transport — e.g. one
// already configured for an upstream proxy, or with non-default dial
// timeouts — can reuse the exact same TOCTOU-safe SSRF enforcement instead of
// hand-rolling dial-time DNS-rebinding protection themselves. SafeTransport
// is a thin convenience wrapper around this method with a default 30s dial
// timeout and no keep-alive override.
//
// dialer must not be nil. A nil dialer is guarded against below rather than
// left to panic deep inside the returned closure the first time it's
// invoked — the same defensive treatment given to WebFetchTool.Execute's
// nil-ssrf guard (pkg/tools/web.go) during the same hardening pass. The
// check runs once here, at SafeDialContext's own call site, rather than on
// every dial: a nil dialer is a caller wiring bug, not a per-request
// condition, so every invocation of the returned closure can return the
// same clear error immediately instead of repeating the check after doing
// DNS resolution work first.
func (sc *SSRFChecker) SafeDialContext(dialer *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	if dialer == nil {
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, fmt.Errorf("SSRF: SafeDialContext called with nil dialer")
		}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("SSRF: invalid address %q: %w", addr, err)
		}

		addrs, err := sc.CheckHost(ctx, host)
		if err != nil {
			return nil, err
		}

		var lastErr error
		for _, resolved := range addrs {
			target := net.JoinHostPort(resolved.IP.String(), port)
			conn, dialErr := dialer.DialContext(ctx, network, target)
			if dialErr != nil {
				lastErr = dialErr
				continue
			}
			return conn, nil
		}

		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("SSRF: no connectable address for %s", host)
	}
}

// CheckRedirect validates redirect targets against SSRF rules before following them.
func (sc *SSRFChecker) CheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("SSRF: too many redirects")
	}
	return sc.CheckURL(req.Context(), req.URL.String())
}

// liveTransport is SafeTransport for clients that are kept: addresses are
// checked when a connection is opened, so it starts with fresh connections
// once the allow list was replaced instead of reusing one that was opened
// under the previous list.
type liveTransport struct {
	sc *SSRFChecker

	mu      sync.Mutex
	rules   *allowRules // the list current was made under
	current *http.Transport
}

func (t *liveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.sc.ensureInit()
	t.mu.Lock()
	var outdated *http.Transport
	if rules := t.sc.allow.Load(); t.current == nil || t.rules != rules {
		outdated, t.current, t.rules = t.current, t.sc.SafeTransport(), rules
	}
	transport := t.current
	t.mu.Unlock()
	if outdated != nil {
		outdated.CloseIdleConnections()
	}
	return transport.RoundTrip(req)
}

// CloseIdleConnections keeps http.Client.CloseIdleConnections working.
func (t *liveTransport) CloseIdleConnections() {
	t.mu.Lock()
	transport := t.current
	t.mu.Unlock()
	if transport != nil {
		transport.CloseIdleConnections()
	}
}

// SafeClient returns an http.Client configured with SSRF protection. A client
// that is kept follows later SetAllowInternal calls.
func (sc *SSRFChecker) SafeClient() *http.Client {
	return &http.Client{
		Transport:     &liveTransport{sc: sc},
		CheckRedirect: sc.CheckRedirect,
		Timeout:       30 * time.Second,
	}
}
