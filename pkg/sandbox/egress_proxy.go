// Package sandbox — egress proxy for Tier 2 (build_static) and Tier 3
// (web_serve dev mode) child processes.
//
// Threat model:
//
// - Children from Tier 2 / Tier 3 are documented as trusted-prompt
// features. The proxy is one of several controls (alongside per-agent
// workspace + npm cache) that limit damage from a hostile build script.
// - The proxy enforces an operator-controlled allow-list (cfg.Sandbox.
// EgressAllowList) on the HTTP/HTTPS host. Without a run token, hosts
// not on the list get a 403 with a structured audit log entry
// (path.network_denied); a token can admit more (see admit).
// - Wildcard convention follows the prevailing one: "*.x"
// matches one-or-more leading labels (e.g. "*.npmjs.org" matches both
// "registry.npmjs.org" and "foo.bar.npmjs.org") but NOT the apex
// ("npmjs.org" — write that as a separate exact entry if needed).
// - IDN: hostnames are matched as-is. Punycode forms (xn--...) match
// by their literal labels; non-ASCII forms reach this layer post-
// normalisation by Go's URL parser. Bidi attacks are defeated by
// case-folding to ASCII before comparison and rejecting any non-
// printable bytes in the host.
//
// Limitations (acknowledged in spec):
// - HTTP/HTTPS only. Raw TCP connect bypasses the proxy entirely.
// Operators are warned in the env preamble.
// - The proxy CONNECT method blesses the upstream TLS connection. We do
// not MITM TLS — the client tunnels through us. Allow-list is checked
// on the CONNECT host; subsequent bytes are forwarded opaquely.

package sandbox

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/security"
)

// EgressAuditFunc is invoked for every denied egress request, and for any
// upstream-error condition that the proxy detects, so the caller (gateway)
// can write a structured audit entry. Passing nil disables audit (used in
// tests). Implementations should be non-blocking — the proxy's
// request-handling goroutine waits on this call.
//
// B1.2(c): the function now receives a fully-populated *audit.Entry rather
// than (host, allowList) so the proxy can emit canonical event names and
// decisions (e.g. event="egress_denied", decision="deny") without each
// call site reshaping the audit row. The host, allow-list, port, and
// reason all live in entry.Details. The agent_id is left empty here
// because the proxy does not know which agent originated a given child-
// process request — the caller's closure can fill that in if it has the
// information; B1.2(c) leaves it blank by design.
type EgressAuditFunc func(*audit.Entry)

// EgressProxy is a loopback HTTP/HTTPS forward proxy with host allow-listing.
// One instance is created per gateway; child processes target it via
// HTTP_PROXY/HTTPS_PROXY env vars (set by hardened_exec.Run).
type EgressProxy struct {
	allowList []string
	patterns  []hostPattern
	listener  net.Listener
	server    *http.Server
	audit     EgressAuditFunc
	addr      string

	// allowAll short-circuits hostAllowed to true for every host. Used by the
	// external-runner proxy (NewRunnerEgressProxy) when no host allow-list is
	// configured: external CLIs need broad external egress to reach their model
	// providers, so the gate becomes SSRF internal-CIDR blocking (ssrf) rather
	// than a narrow host allow-list. When false (the Tier2/Tier3 proxy, or a
	// runner proxy with an explicit allow-list), the compiled patterns govern.
	allowAll bool

	// ssrf, when non-nil, blocks egress to internal/reserved IP ranges
	// (RFC 1918, loopback, link-local, cloud metadata, …) on BOTH the plain-HTTP
	// and CONNECT paths. It is the primary control for external-runner children
	// (Spec-4 FR-5.3 — prevent a CLI from reaching internal services / cloud
	// metadata via DNS rebinding or a literal-IP host). Nil on the Tier2/Tier3
	// proxy, which relies on its host allow-list instead.
	ssrf *security.SSRFChecker

	// ssrfTransport refuses the private and reserved ranges of
	// security.SSRFChecker, also when a name resolves into one. The runner
	// proxy (ssrf set) uses it for every request; the Tier2/Tier3 proxy for a
	// request that only its token's outside mark admits.
	ssrfTransport *http.Transport

	// tunnels tracks active CONNECT-tunnel goroutines so Close can
	// wait for them to drain rather than leaking them past Shutdown.
	tunnels sync.WaitGroup

	// runHosts holds the hosts allowed for one run, on top of the static
	// operator allow-list above. The key is an opaque random token minted for
	// that run, never a session or agent id, so a process that cannot present
	// the exact token gains nothing by guessing an id. A request carries its
	// token as this proxy's own Proxy-Authorization user name (see
	// tokenFromRequest); a request with no token, or one whose token holds no
	// grant for the host, sees only the static allow-list.
	runHosts map[string]*runGrant

	closeOnce sync.Once
	closed    bool
	mu        sync.Mutex
}

// runGrant is what one run token reaches beyond the static allow-list.
type runGrant struct {
	hosts   map[string]struct{} // exact hosts (GrantRunHosts)
	outside bool                // the outside mark, web ports only (GrantRunOutside)
}

// hostPattern is the precompiled form of an allow-list entry. Two kinds:
// exact match (no leading "*.") and suffix match (leading "*."). Exact
// patterns hit the literal hostname only; suffix patterns require at
// least one extra label before the suffix, matching the prevailing
// "*.x" convention.
type hostPattern struct {
	suffix bool   // true → "*.x" pattern; false → exact match
	host   string // exact host or the part after "*."
}

// NewEgressProxy creates and starts a loopback HTTP/HTTPS proxy. The
// returned proxy listens on 127.0.0.1:<random-port>; the address is
// available via Addr. Callers MUST call Close on shutdown to release
// the listener and stop the goroutine.
//
// allowList: cfg.Sandbox.EgressAllowList. Empty list = deny all (every
// request is rejected). audit may be nil.
func NewEgressProxy(allowList []string, audit EgressAuditFunc) (*EgressProxy, error) {
	patterns, err := compileEgressAllowList(allowList)
	if err != nil {
		return nil, err
	}
	// #1909: under an enforcing Landlock bind-port list, a listen on
	// 127.0.0.1:0 is denied (port 0 is never on the list), so the Linux
	// backend takes this listener BEFORE restrict_self and parks it here.
	// Without a parked listener (every other platform, permissive mode,
	// kernels without net rules, or a proxy built before Apply) bind
	// 127.0.0.1:0 now — the kernel assigns a free port. Loopback-only so
	// the proxy is unreachable from outside the host.
	listener := takeReservedEgressListener()
	if listener == nil {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("egress_proxy: listen: %w", err)
		}
	}
	p := &EgressProxy{
		allowList: append([]string(nil), allowList...),
		patterns:  patterns,
		listener:  listener,
		audit:     audit,
		addr:      listener.Addr().String(),

		ssrfTransport: security.NewSSRFChecker(nil).SafeTransport(),
	}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		if err := p.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			slog.Warn("egress_proxy: serve exited with error", "error", err)
		}
	}()

	return p, nil
}

// reservedEgressListener holds at most one loopback listener taken before
// the gateway's Landlock bind-port restriction took effect (#1909). The
// first NewEgressProxy after Apply — the boot-time Tier 2/3 proxy — consumes
// it. Guarded by reservedEgressListenerMu.
var (
	reservedEgressListenerMu sync.Mutex
	reservedEgressListener   net.Listener
)

// takeReservedEgressListener hands over the parked listener, or nil when
// none is parked. Ownership moves to the caller.
func takeReservedEgressListener() net.Listener {
	reservedEgressListenerMu.Lock()
	defer reservedEgressListenerMu.Unlock()
	l := reservedEgressListener
	reservedEgressListener = nil
	return l
}

// Addr returns the loopback address the proxy is bound to (e.g.
// "127.0.0.1:54321"). Suitable for assignment to Limits.EgressProxyAddr.
func (p *EgressProxy) Addr() string {
	return p.addr
}

// NewRunnerEgressProxy creates an egress proxy dedicated to external-runner CLI
// children (claude-code / codex / opencode — Spec-4 FR-5.3).
//
// Policy (per ADR-019 FR-5.3 operator decision: NO new confiner — CLIs
// self-sandbox; Omnipus controls egress via proxy injection):
//
//   - SSRF internal-CIDR blocking is ALWAYS ON. A literal-IP or DNS-rebound
//     host that resolves to a private/reserved range (RFC 1918, loopback,
//     link-local, cloud metadata 169.254.169.254, …) is denied. This is the
//     security-relevant boundary for external runners: it prevents a CLI from
//     reaching internal services or cloud-metadata endpoints over HTTP/HTTPS.
//   - When allowList is EMPTY, ALL external hosts are permitted (the SSRF
//     filter is the only gate). External CLIs need broad egress to reach their
//     model providers (api.anthropic.com, api.openai.com, …) and the providers'
//     CDN/infra; a narrow default allow-list would break them out of the box.
//   - When allowList is NON-EMPTY, it is enforced as an additional host
//     allow-list on top of SSRF (both must pass).
//
// This differs from NewEgressProxy (Tier2/Tier3 build/web_serve children), which
// is deny-by-default on the host allow-list and applies the SSRF filter only to
// a host that a run token's outside mark admits.
func NewRunnerEgressProxy(allowList []string, audit EgressAuditFunc) (*EgressProxy, error) {
	p, err := NewEgressProxy(allowList, audit)
	if err != nil {
		return nil, err
	}
	p.ssrf = security.NewSSRFChecker(nil) // block all internal ranges, no allowlist
	p.ssrfTransport = p.ssrf.SafeTransport()
	p.allowAll = len(allowList) == 0
	return p, nil
}

// SSRFEnabled reports whether this proxy applies SSRF internal-CIDR blocking to
// every request.
// True for runner proxies (NewRunnerEgressProxy); false for the Tier2/Tier3
// proxy (NewEgressProxy). Exposed for tests and audit tooling.
func (p *EgressProxy) SSRFEnabled() bool {
	return p.ssrf != nil
}

// AllowList returns a copy of the operator-supplied allow-list. Used by
// callers (e.g. audit emission) so the slice is not aliased.
func (p *EgressProxy) AllowList() []string {
	out := make([]string, len(p.allowList))
	copy(out, p.allowList)
	return out
}

// Close shuts down the proxy. Safe to call multiple times. After Shutdown
// returns the HTTP server is no longer accepting requests, but in-flight
// CONNECT tunnels (which were hijacked out of HTTP) keep running until both
// directions close. We wait up to 5 s for those tunnels to drain naturally;
// if the deadline fires we log and return — there is no safe way to abort
// a mid-read io.Copy without race-prone connection closes.
func (p *EgressProxy) Close() error {
	var err error
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = p.server.Shutdown(ctx)

		done := make(chan struct{})
		go func() {
			p.tunnels.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			slog.Warn("egress_proxy: CONNECT tunnels still active after Close timeout")
		}
	})
	return err
}

// ServeHTTP dispatches between CONNECT (HTTPS tunneling) and plain HTTP
// proxy. The two have different bodies because plain HTTP carries the
// full URL on the request line whereas CONNECT carries only host:port.
func (p *EgressProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleHTTP(w, r)
}

// handleHTTP forwards a plain (non-TLS) HTTP request. The host is in
// r.URL.Host; we extract it, check the allow-list, and reverse-proxy the
// request via httputil.ReverseProxy.
func (p *EgressProxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	host := normaliseHost(r.URL.Host)
	if host == "" {
		http.Error(w, "egress_proxy: missing host", http.StatusBadRequest)
		return
	}
	port := r.URL.Port()
	if port == "" {
		port = "80"
		if r.URL.Scheme == "https" {
			port = "443"
		}
	}
	allowed, outsideOnly := p.admit(host, port, tokenFromRequest(r))
	if !allowed {
		p.deny(w, host, denyReasonNotListed)
		return
	}

	// Build the upstream URL. r.URL.Scheme may be empty when the proxy
	// receives a relative URL; default to http for plain proxy mode.
	scheme := r.URL.Scheme
	if scheme == "" {
		scheme = "http"
	}
	target := &url.URL{Scheme: scheme, Host: r.URL.Host}

	rp := httputil.NewSingleHostReverseProxy(target)
	// Default Director sets r.URL.Host = target.Host but preserves the
	// path; that's correct for proxy mode.
	//
	// SSRF (runner mode, and a host only the token's outside mark admits):
	// route the upstream dial through the SSRF-safe transport so a host that
	// resolves to an internal IP (DNS rebinding) or is a literal internal IP
	// is blocked before connect. A listed or granted host of the Tier2/Tier3
	// proxy leaves the default transport.
	if outsideOnly {
		rp.Transport = p.ssrfTransport
	}
	//
	// HIGH-2 (silent-failure-hunter): the upstream error message can leak
	// resolved-IP information, TLS handshake details (e.g. certificate
	// expiration timestamps), and DNS-lookup metadata to the agent's
	// child process. Operators see the full error in the gateway log;
	// the child sees only a generic "upstream unavailable" with status
	// 502. We also surface the upstream-error event to audit so
	// operators can correlate with proxy denials and reachability issues.
	rp.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, err error) {
		// SSRF block from the safe transport: surface as a distinct SSRF
		// deny rather than a generic upstream error.
		if p.isSSRFError(err) {
			p.denyInternal(rw, host, err)
			return
		}
		slog.Warn("egress_proxy: upstream error",
			"host", host, "error", err)
		if p.audit != nil {
			// B1.2(c): emit a distinct event so audit consumers can
			// distinguish "denied by allow-list" from "allowed but
			// upstream unreachable". decision="error" matches the
			// audit.DecisionError convention. The underlying error string
			// stays in Details where it's redactable; we don't echo it
			// back to the child (HIGH-2 silent-failure-hunter — see the
			// comment above the rp.ErrorHandler assignment).
			p.audit(&audit.Entry{
				Event:    "egress_upstream_error",
				Decision: audit.DecisionError,
				Details: map[string]any{
					"host":   host,
					"error":  err.Error(),
					"phase":  "http_proxy",
					"method": req.Method,
				},
			})
		}
		http.Error(rw, "egress_proxy: upstream unavailable", http.StatusBadGateway)
	}
	// #nosec G704 -- host was already gated by p.admit above (this
	// function's only path here), and rp.Transport is p.ssrfTransport for a
	// host that is not listed or granted, which re-validates the resolved IP
	// at dial time against DNS-rebinding. This is the SSRF enforcement point
	// itself, not a bypass.
	rp.ServeHTTP(w, r)
}

// handleConnect implements HTTP CONNECT for HTTPS tunneling. The client
// (npm/node) sends "CONNECT host:port HTTP/1.1"; we check the host
// against the allow-list and, on success, hijack the connection and
// pipe bytes between client and upstream.
func (p *EgressProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	hostPort := r.URL.Host
	if hostPort == "" {
		hostPort = r.Host
	}
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		host = hostPort // No port — accept as-is.
	}
	host = normaliseHost(host)
	if host == "" {
		http.Error(w, "egress_proxy: missing host", http.StatusBadRequest)
		return
	}
	allowed, outsideOnly := p.admit(host, port, tokenFromRequest(r))
	if !allowed {
		p.deny(w, host, denyReasonNotListed)
		return
	}

	// Dial upstream first, BEFORE hijacking, so failures can be
	// reported as a normal HTTP response.
	//
	// SSRF (runner mode, and a host only the token's outside mark admits):
	// route the dial through the SSRF-safe transport so a literal internal-IP
	// host or a DNS-rebound host that resolves to a private range is blocked
	// before connect. See denyInternal for how the refusal is reported.
	//
	// HIGH-2: as with handleHTTP, we do NOT echo the dial error back to
	// the child (it can leak DNS / IP / firewall topology info). Operators
	// see the full error in gateway logs. The audit hook is reused with a
	// distinguishing prefix so the gateway can emit a structured
	// upstream-error audit entry.
	var upstream net.Conn
	if outsideOnly {
		dialCtx, dialCancel := context.WithTimeout(r.Context(), 10*time.Second)
		conn, dErr := p.ssrfTransport.DialContext(dialCtx, "tcp", hostPort)
		dialCancel()
		if dErr != nil {
			if p.isSSRFError(dErr) {
				p.denyInternal(w, host, dErr)
				return
			}
			err = dErr
		} else {
			upstream = conn
		}
	} else {
		// #nosec G704 -- a listed or granted host of the Tier2/Tier3 proxy
		// (see the comment block above). host was already gated by p.admit
		// earlier in handleConnect (the sole caller) before this dial is
		// reached.
		upstream, err = net.DialTimeout("tcp", hostPort, 10*time.Second)
	}
	if err != nil {
		// #nosec G706 -- host/err are passed as discrete slog key/value
		// fields, never concatenated into the message string. Both log sinks
		// (pkg/logger's JSON file writer and zerolog ConsoleWriter's
		// needsQuote/strconv.Quote path for values containing control bytes)
		// escape embedded newlines, so a crafted host cannot forge a log line.
		slog.Warn("egress_proxy: connect dial failed",
			"host", host, "error", err)
		if p.audit != nil {
			// B1.2(c): structured upstream-error audit for the CONNECT
			// (HTTPS tunnel) path. Same shape as the plain-HTTP branch
			// above so audit consumers can union the two by event name.
			p.audit(&audit.Entry{
				Event:    "egress_upstream_error",
				Decision: audit.DecisionError,
				Details: map[string]any{
					"host":   host,
					"error":  err.Error(),
					"phase":  "connect_dial",
					"method": http.MethodConnect,
				},
			})
		}
		http.Error(w, "egress_proxy: upstream unavailable", http.StatusBadGateway)
		return
	}

	// Hijack the client's connection. From here on we're outside HTTP.
	hj, ok := w.(http.Hijacker)
	if !ok {
		if closeErr := upstream.Close(); closeErr != nil {
			_ = closeErr
		}
		http.Error(w, "egress_proxy: hijacking unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, _, err := hj.Hijack()
	if err != nil {
		if closeErr := upstream.Close(); closeErr != nil {
			_ = closeErr
		}
		slog.Warn("egress_proxy: hijack failed", "error", err)
		return
	}

	// Register the tunnel goroutines BEFORE writing the 200 response so the
	// client never observes a connection-established without the WaitGroup
	// having been incremented. Without this, a Close() that races between
	// the 200 write and Add(2) reads tunnels==0, returns immediately, and
	// orphans the goroutines that get spawned just after — exactly the
	// regression TestClose_WaitsForTunnels guards against.
	p.tunnels.Add(2)

	// Tell the client the tunnel is open. From this point on bytes flow
	// in both directions until either side closes.
	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		p.tunnels.Done()
		p.tunnels.Done()
		if closeErr := clientConn.Close(); closeErr != nil {
			_ = closeErr
		}
		if closeErr := upstream.Close(); closeErr != nil {
			_ = closeErr
		}
		return
	}

	// Pipe bytes in both directions. Each direction runs in its own
	// goroutine; either side closing terminates both. The WaitGroup lets
	// Close drain in-flight tunnels rather than leaking them.
	go func() {
		defer p.tunnels.Done()
		if _, err := io.Copy(upstream, clientConn); err != nil {
			_ = err
		}
		if closeErr := upstream.Close(); closeErr != nil {
			_ = closeErr
		}
		if closeErr := clientConn.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
	go func() {
		defer p.tunnels.Done()
		if _, err := io.Copy(clientConn, upstream); err != nil {
			_ = err
		}
		if closeErr := upstream.Close(); closeErr != nil {
			_ = closeErr
		}
		if closeErr := clientConn.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
}

// The reasons deny records.
const (
	denyReasonNotListed = "host not in egress allow-list"
	denyReasonInternal  = "host not in egress allow-list, and its address is internal or reserved"
)

// deny writes a 403 to the client and emits the audit entry.
//
// B1.2(c): the audit closure receives a fully-shaped audit.Entry with
// event="egress_denied", decision="deny", and Details = {host, allow_list,
// reason}. Falls back to slog.Warn when no closure is wired so denials are
// always visible in logs even in tests/development.
func (p *EgressProxy) deny(w http.ResponseWriter, host, reason string) {
	// #nosec G706 -- host/p.allowList are discrete slog fields; escaped by
	// both log sinks (see the sink detail in handleConnect), no forgery
	// surface.
	slog.Info("egress_proxy: denied", "host", host, "reason", reason, "allow_list", p.allowList)
	if p.audit != nil {
		p.audit(&audit.Entry{
			Event:    "egress_denied",
			Decision: audit.DecisionDeny,
			Details: map[string]any{
				"host":       host,
				"allow_list": p.AllowList(),
				"reason":     reason,
			},
		})
	} else {
		// #nosec G706 -- same as the Info call above.
		slog.Warn("egress_proxy: deny without audit hook (audit logger unavailable)",
			"host", host, "allow_list", p.allowList)
	}
	http.Error(w, fmt.Sprintf("Omnipus refused the connection to %s. To allow this address, "+
		"add it to sandbox.egress_allow_list in config.json and restart Omnipus.", host), http.StatusForbidden)
}

// denyInternal answers a request whose dial the SSRF-safe transport refused.
// The runner proxy reports it as an SSRF block. For the Tier2/Tier3 proxy the
// address is one its allow-list does not name, so it is refused like every
// other unlisted address and recorded with a reason of its own.
func (p *EgressProxy) denyInternal(w http.ResponseWriter, host string, err error) {
	if p.SSRFEnabled() {
		p.denySSRF(w, host, err)
		return
	}
	p.deny(w, host, denyReasonInternal)
}

// denySSRF writes a 403 for an SSRF-blocked destination and emits a distinct
// audit entry (event="egress_ssrf_blocked") so operators can differentiate SSRF
// denials from allow-list denials and upstream errors. Falls back to slog.Warn
// when no audit hook is wired.
func (p *EgressProxy) denySSRF(w http.ResponseWriter, host string, err error) {
	// #nosec G706 -- host/err are discrete slog fields; escaped by both log
	// sinks (see the sink detail in handleConnect), no forgery surface.
	slog.Info("egress_proxy: SSRF blocked", "host", host, "error", err)
	if p.audit != nil {
		p.audit(&audit.Entry{
			Event:    "egress_ssrf_blocked",
			Decision: audit.DecisionDeny,
			Details: map[string]any{
				"host":   host,
				"error":  err.Error(),
				"reason": "destination resolves to a blocked internal/reserved IP range",
			},
		})
	}
	http.Error(w, "egress_proxy: destination blocked by SSRF policy", http.StatusForbidden)
}

// isSSRFError reports whether err originated from the SSRF checker (a blocked
// internal/private IP). The SSRF checker prefixes its errors with "SSRF:".
func (p *EgressProxy) isSSRFError(err error) bool {
	if err == nil {
		return false
	}
	return strings.HasPrefix(err.Error(), "SSRF:")
}

// admit decides one request. The static allow-list and the hosts granted to
// token come first (hostAllowed), on any port. A host they do not name is
// admitted on a web port when token carries the outside mark; outsideOnly is
// then true and the caller must dial with ssrfTransport, which refuses the
// private and reserved ranges of security.SSRFChecker. The runner proxy dials
// every host that way.
func (p *EgressProxy) admit(host, port, token string) (allowed, outsideOnly bool) {
	if p.hostAllowed(host, token) {
		return true, p.SSRFEnabled()
	}
	if token == "" || !isWebPort(port) || !printableHost(host) {
		return false, false
	}
	p.mu.Lock()
	grant := p.runHosts[token]
	outside := grant != nil && grant.outside
	p.mu.Unlock()
	return outside, outside
}

// isWebPort reports whether port is a web port: one of DefaultConnectPorts
// other than DNS.
func isWebPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 53 && slices.Contains(DefaultConnectPorts, uint16(n))
}

// printableHost reports whether host is non-empty printable ASCII. Allow-list
// entries are ASCII (operators write them as text); a non-ASCII host can only
// arrive via IDN normalisation, and Go's net/url parser converts IDN to
// punycode before this layer. If we still see non-ASCII, it is suspicious and
// we fail closed.
func printableHost(host string) bool {
	for i := 0; i < len(host); i++ {
		if b := host[i]; b < 0x21 || b > 0x7E {
			return false
		}
	}
	return host != ""
}

// hostAllowed reports whether host matches any compiled pattern or is granted
// to token.
//
// Algorithm:
// - Reject empty hosts and hosts with non-printable bytes (defense-in-
// depth against bidi-style attacks; the URL parser usually catches
// these earlier, but we belt-and-brace at the policy edge).
// - For each pattern, exact patterns require host == pattern.host.
// Suffix patterns require host to END WITH "." + pattern.host AND
// to have at least one label before the suffix.
func (p *EgressProxy) hostAllowed(host, token string) bool {
	if !printableHost(host) {
		return false
	}

	// Runner mode with no host allow-list: permit every host. SSRF
	// internal-CIDR blocking (checked in the dial path) is the gate.
	if p.allowAll {
		return true
	}

	for _, pat := range p.patterns {
		if pat.suffix {
			// "*.x" matches "y.x", "y.z.x" but not "x" itself, nor
			// "yx.evil.com" (which has "x" only as a substring).
			if matchSuffixWildcard(host, pat.host) {
				return true
			}
			continue
		}
		// Exact match.
		if host == pat.host {
			return true
		}
	}

	// A run's own grant, presented via this request's token, additionally
	// allows an exact host it names — no wildcard support here, and no
	// effect at all without the matching token (an untokenised or
	// wrongly-tokenised request sees only the static list above).
	if token != "" {
		p.mu.Lock()
		ok := false
		if grant := p.runHosts[token]; grant != nil {
			_, ok = grant.hosts[host]
		}
		p.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// GrantRunHosts additively allows hosts through this proxy for any request
// presenting token (see runHosts' own doc comment for how a request supplies
// one). Idempotent — granting the
// same host twice under the same token is a no-op the second time. No-op on
// a nil proxy or an empty token (fail-closed: a caller that failed to mint
// a token grants nothing, rather than accidentally becoming a global
// allow-all under the empty-string key).
func (p *EgressProxy) GrantRunHosts(token string, hosts []string) {
	if p == nil || token == "" || len(hosts) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	grant := p.runGrantLocked(token)
	for _, h := range hosts {
		if h = normaliseHost(h); h != "" {
			grant.hosts[h] = struct{}{}
		}
	}
}

// runGrantLocked returns token's grant, creating it. Caller holds p.mu.
func (p *EgressProxy) runGrantLocked(token string) *runGrant {
	if p.runHosts == nil {
		p.runHosts = make(map[string]*runGrant)
	}
	grant := p.runHosts[token]
	if grant == nil {
		grant = &runGrant{hosts: make(map[string]struct{})}
		p.runHosts[token] = grant
	}
	return grant
}

// GrantRunOutside gives token the outside mark: a request presenting it is also
// admitted for a host that neither the allow-list nor GrantRunHosts names, on a
// web port. It is dialed with ssrfTransport, which refuses the private and
// reserved ranges of security.SSRFChecker. No-op on a nil proxy or an empty
// token.
func (p *EgressProxy) GrantRunOutside(token string) {
	if p == nil || token == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runGrantLocked(token).outside = true
}

// RevokeRunToken withdraws token: everything granted under it (GrantRunHosts,
// GrantRunOutside) is removed. A token belongs to one command and is not used
// again. No-op on a nil proxy or an empty token.
func (p *EgressProxy) RevokeRunToken(token string) {
	if p == nil || token == "" {
		return
	}
	p.mu.Lock()
	delete(p.runHosts, token)
	p.mu.Unlock()
}

// ProxyLoginPassword is the fixed password of a command's proxy login: the
// login's token goes in the username slot and this value in the password
// slot (ChildProxyURL). The proxy reads only the username (tokenFromRequest),
// so the password carries no secret. Output hiding in pkg/tools
// (proxyLoginHiddenForms) covers both Basic forms: with an empty password and
// with this one.
const ProxyLoginPassword = "run"

// ChildProxyURL returns the proxy address a child process gets in its proxy
// variables. A token becomes the address's user name, which programs send as
// Proxy-Authorization (tokenFromRequest). The fixed password carries nothing;
// it is there because some programs, Python's urllib among them, send no
// login at all when the password is empty.
func ChildProxyURL(addr, token string) string {
	if token == "" {
		return "http://" + addr
	}
	return "http://" + token + ":" + ProxyLoginPassword + "@" + addr
}

// tokenFromRequest extracts the run token from a proxied request's own
// Proxy-Authorization header (RFC 7617 Basic auth, username slot — note this is Proxy-Authorization, NOT Authorization: a forward
// proxy's own credential is a distinct header from the one an upstream
// origin server would see, and Go's http.Request.BasicAuth only reads
// the latter, so it cannot be reused here) — the standard mechanism curl,
// wget, npm and Go's own http.ProxyFromEnvironment all populate
// automatically from a proxy URL's userinfo (ChildProxyURL). Returns "" for a
// request with no such header, or one that fails to parse — never an error,
// since an absent/malformed token must fall through to the static allow-list,
// not break the request.
func tokenFromRequest(r *http.Request) string {
	header := r.Header.Get("Proxy-Authorization")
	const prefix = "Basic "
	if !strings.HasPrefix(header, prefix) {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, prefix))
	if err != nil {
		return ""
	}
	user, _, ok := strings.Cut(string(decoded), ":")
	if !ok {
		return ""
	}
	return user
}

// matchSuffixWildcard reports whether host is "<one-or-more-labels>.suffix".
// host and suffix are already lower-cased.
//
// Examples (suffix = "npmjs.org"):
// - "registry.npmjs.org" → true (one leading label)
// - "foo.bar.npmjs.org" → true (multiple leading labels — )
// - "npmjs.org" → false (no leading label)
// - "attacker.npmjs.org.evil.com" → false (suffix not at end)
// - "fakenpmjs.org" → false (no dot before suffix)
func matchSuffixWildcard(host, suffix string) bool {
	if !strings.HasSuffix(host, suffix) {
		return false
	}
	// The character immediately before the suffix must be a dot, and
	// there must be at least one byte before that dot.
	idx := len(host) - len(suffix)
	if idx < 2 { // need at least "x." before the suffix
		return false
	}
	if host[idx-1] != '.' {
		return false
	}
	return true
}

// normaliseHost trims any port, lower-cases the host, and trims a single
// trailing dot (FQDN form). Returns empty when input is empty.
func normaliseHost(host string) string {
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	return host
}

// compileEgressAllowList validates and compiles the operator's allow-list.
// Errors are returned for entries that contain spaces or wildcards in the
// wrong position. An empty input list compiles to no patterns (deny all).
func compileEgressAllowList(allowList []string) ([]hostPattern, error) {
	patterns := make([]hostPattern, 0, len(allowList))
	for _, raw := range allowList {
		entry := strings.TrimSpace(strings.ToLower(raw))
		if entry == "" {
			continue
		}
		if strings.ContainsAny(entry, " \t\n\r") {
			return nil, fmt.Errorf("egress_proxy: allow-list entry %q contains whitespace", raw)
		}
		// "**" is no longer supported ( dropped it in favor of
		// the prevailing "*.x" convention). Reject any "**" early so
		// operators don't get surprising silent matches.
		if strings.Contains(entry, "**") {
			return nil, fmt.Errorf(
				"egress_proxy: allow-list entry %q uses unsupported '**' wildcard (use '*.x' for one-or-more leading labels)",
				raw,
			)
		}
		if strings.HasPrefix(entry, "*.") {
			suffix := strings.TrimPrefix(entry, "*.")
			if suffix == "" || strings.Contains(suffix, "*") {
				return nil, fmt.Errorf("egress_proxy: allow-list entry %q is malformed", raw)
			}
			patterns = append(patterns, hostPattern{suffix: true, host: suffix})
			continue
		}
		if strings.Contains(entry, "*") {
			return nil, fmt.Errorf(
				"egress_proxy: allow-list entry %q has '*' in non-leading position (only '*.x' is supported)",
				raw,
			)
		}
		patterns = append(patterns, hostPattern{suffix: false, host: entry})
	}
	return patterns, nil
}
