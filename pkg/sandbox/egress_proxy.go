// Package sandbox — egress proxy for Tier 2 (build_static) and Tier 3
// (web_serve dev mode) child processes.
//
// Threat model:
//
// - Children from Tier 2 / Tier 3 are documented as trusted-prompt
// features. The proxy is one of several controls (alongside per-agent
// workspace + npm cache) that limit damage from a hostile build script.
// - The proxy enforces an operator-controlled allow-list (cfg.Sandbox.
// EgressAllowList) on the HTTP/HTTPS host. Hosts not on the list get
// a 403 with a structured audit log entry (path.network_denied).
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
	ssrf          *security.SSRFChecker
	ssrfTransport *http.Transport // cached transport from ssrf.SafeTransport(); nil when ssrf == nil

	// tunnels tracks active CONNECT-tunnel goroutines so Close can
	// wait for them to drain rather than leaking them past Shutdown.
	tunnels sync.WaitGroup

	// runHosts is the D-13 fix (2026-09-24 security review): per-run or
	// per-session DYNAMIC host grants, layered on top of the static
	// operator allow-list above. Keyed by an opaque, per-(run|session)
	// token a caller mints (security.ApprovalGrantStore.SessionEgressToken
	// for a session-scoped "Always Allow", or a fresh crypto/rand token for
	// a single-run "Approve Once") — never by session/agent id directly, so
	// a process that cannot present the exact token gains nothing by
	// guessing an id. A request carries its token as this proxy's own
	// Proxy-Authorization username (see tokenFromRequest); a request with
	// no token, or one whose token holds no grant for the host, falls
	// through to the static allow-list exactly as before this fix — this
	// is ADDITIVE, never a replacement for the operator's own
	// cfg.Sandbox.EgressAllowList.
	runHosts map[string]map[string]struct{}

	closeOnce sync.Once
	closed    bool
	mu        sync.Mutex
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
// is deny-by-default on the host allow-list and applies no SSRF filtering.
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

// SSRFEnabled reports whether this proxy applies SSRF internal-CIDR blocking.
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
	if !p.hostAllowed(host, tokenFromRequest(r)) {
		p.deny(w, host)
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
	// SSRF (runner mode): route the upstream dial through the SSRF-safe
	// transport so a host that passed the allow-list but resolves to an
	// internal IP (DNS rebinding) or is a literal internal IP is blocked
	// before connect. Tier2/Tier3 proxy leaves the default transport.
	if p.ssrfTransport != nil {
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
			p.denySSRF(rw, host, err)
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
	// #nosec G704 -- host was already gated by p.hostAllowed(host) above
	// (this function's only path here), and rp.Transport is p.ssrfTransport
	// when set, which re-validates the resolved IP at dial time against
	// DNS-rebinding. This is the SSRF enforcement point itself, not a bypass.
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
	host, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		host = hostPort // No port — accept as-is.
	}
	host = normaliseHost(host)
	if host == "" {
		http.Error(w, "egress_proxy: missing host", http.StatusBadRequest)
		return
	}
	if !p.hostAllowed(host, tokenFromRequest(r)) {
		p.deny(w, host)
		return
	}

	// Dial upstream first, BEFORE hijacking, so failures can be
	// reported as a normal HTTP response.
	//
	// SSRF (runner mode): route the dial through the SSRF-safe transport so
	// a literal internal-IP host or a DNS-rebound host that resolves to a
	// private range is blocked before connect. The SSRF deny is surfaced as
	// a distinct audit event (egress_ssrf_blocked) so operators can
	// distinguish it from an allow-list deny or an upstream-unreachable error.
	//
	// HIGH-2: as with handleHTTP, we do NOT echo the dial error back to
	// the child (it can leak DNS / IP / firewall topology info). Operators
	// see the full error in gateway logs. The audit hook is reused with a
	// distinguishing prefix so the gateway can emit a structured
	// upstream-error audit entry.
	var upstream net.Conn
	if p.ssrfTransport != nil {
		dialCtx, dialCancel := context.WithTimeout(r.Context(), 10*time.Second)
		conn, dErr := p.ssrfTransport.DialContext(dialCtx, "tcp", hostPort)
		dialCancel()
		if dErr != nil {
			if p.isSSRFError(dErr) {
				p.denySSRF(w, host, dErr)
				return
			}
			err = dErr
		} else {
			upstream = conn
		}
	} else {
		// #nosec G704 -- fallback path when p.ssrfTransport is nil
		// (Tier2/Tier3 proxy modes, see the comment block above). host was
		// already gated by p.hostAllowed(host) earlier in handleConnect
		// (the sole caller) before this dial is reached.
		upstream, err = net.DialTimeout("tcp", hostPort, 10*time.Second)
	}
	if err != nil {
		// #nosec G706 -- host/err are discrete slog fields; escaped by both
		// log sinks (see the sink detail noted on execproxy.go's SSRF-blocked
		// log lines), no forgery surface.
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

// deny writes a 403 to the client and emits the audit entry.
//
// B1.2(c): the audit closure receives a fully-shaped audit.Entry with
// event="egress_denied", decision="deny", and Details = {host, allow_list,
// reason}. Falls back to slog.Warn when no closure is wired so denials are
// always visible in logs even in tests/development.
func (p *EgressProxy) deny(w http.ResponseWriter, host string) {
	// #nosec G706 -- host/p.allowList are discrete slog fields; escaped by
	// both log sinks (see the sink detail noted on execproxy.go's
	// SSRF-blocked log lines), no forgery surface.
	slog.Info("egress_proxy: denied", "host", host, "allow_list", p.allowList)
	if p.audit != nil {
		p.audit(&audit.Entry{
			Event:    "egress_denied",
			Decision: audit.DecisionDeny,
			Details: map[string]any{
				"host":       host,
				"allow_list": p.AllowList(),
				"reason":     "host not in egress allow-list",
			},
		})
	} else {
		// #nosec G706 -- same as the Info call above.
		slog.Warn("egress_proxy: deny without audit hook (audit logger unavailable)",
			"host", host, "allow_list", p.allowList)
	}
	http.Error(w, fmt.Sprintf("egress_proxy: host %q not in allow-list", host), http.StatusForbidden)
}

// denySSRF writes a 403 for an SSRF-blocked destination and emits a distinct
// audit entry (event="egress_ssrf_blocked") so operators can differentiate SSRF
// denials from allow-list denials and upstream errors. Falls back to slog.Warn
// when no audit hook is wired.
func (p *EgressProxy) denySSRF(w http.ResponseWriter, host string, err error) {
	// #nosec G706 -- host/err are discrete slog fields; escaped by both log
	// sinks (see the sink detail noted on execproxy.go's SSRF-blocked log
	// lines), no forgery surface.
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

// hostAllowed reports whether host matches any compiled pattern.
//
// Algorithm:
// - Reject empty hosts and hosts with non-printable bytes (defense-in-
// depth against bidi-style attacks; the URL parser usually catches
// these earlier, but we belt-and-brace at the policy edge).
// - For each pattern, exact patterns require host == pattern.host.
// Suffix patterns require host to END WITH "." + pattern.host AND
// to have at least one label before the suffix.
func (p *EgressProxy) hostAllowed(host, token string) bool {
	if host == "" {
		return false
	}
	// Reject any non-printable / non-ASCII byte. Allow-list entries are
	// ASCII (operators write them as text); a non-ASCII host can only
	// arrive via IDN normalisation, and Go's net/url parser converts
	// IDN to punycode before this layer. If we still see non-ASCII, it
	// is suspicious and we fail closed.
	for i := 0; i < len(host); i++ {
		b := host[i]
		if b < 0x21 || b > 0x7E {
			return false
		}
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

	// D-13 fix: a per-run/per-session dynamic grant, presented via this
	// request's own token, additionally allows an exact host it names —
	// no wildcard support here (a D8 approval card lists literal hosts,
	// never a pattern), and NO effect at all without the matching token
	// (an untokenised or wrongly-tokenised request sees only the static
	// list above, unchanged from before this fix).
	if token != "" {
		p.mu.Lock()
		hosts := p.runHosts[token]
		_, ok := hosts[host]
		p.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// GrantRunHosts is the D-13 fix's write side: it additively allows hosts
// through this proxy for any request presenting token (see runHosts' own
// doc comment for how a request supplies one). Idempotent — granting the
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
	if p.runHosts == nil {
		p.runHosts = make(map[string]map[string]struct{})
	}
	set := p.runHosts[token]
	if set == nil {
		set = make(map[string]struct{}, len(hosts))
		p.runHosts[token] = set
	}
	for _, h := range hosts {
		if h = normaliseHost(h); h != "" {
			set[h] = struct{}{}
		}
	}
}

// RevokeRunToken removes every host granted under token — called once a
// single "Approve Once" run's child has exited (the token was minted fresh
// for that one run and is never reused), or once a session ends
// (AgentLoop.CloseSession, for a session-scoped "Always Allow" token — see
// security.ApprovalGrantStore.NetworkTokensForSession). No-op on a nil
// proxy or an empty token.
func (p *EgressProxy) RevokeRunToken(token string) {
	if p == nil || token == "" {
		return
	}
	p.mu.Lock()
	delete(p.runHosts, token)
	p.mu.Unlock()
}

// ProxyLoginPassword is the fixed password kept for a command's proxy
// login, for a later change that builds the proxy address with it: the
// login's token goes in the username slot and this value would go in the
// password slot. Today both address builders (mergeEnv here and the
// background environment in pkg/tools) still send an empty password. The
// proxy reads only the username (tokenFromRequest), so the password carries
// no secret. Output hiding in pkg/tools (proxyLoginHiddenForms) already
// covers both Basic forms: with an empty password and with this one.
const ProxyLoginPassword = "run"

// tokenFromRequest extracts the D-13 run/session token from a proxied
// request's own Proxy-Authorization header (RFC 7617 Basic auth, username
// slot — note this is Proxy-Authorization, NOT Authorization: a forward
// proxy's own credential is a distinct header from the one an upstream
// origin server would see, and Go's http.Request.BasicAuth only reads
// the latter, so it cannot be reused here) — the standard mechanism curl,
// wget, npm and Go's own http.ProxyFromEnvironment all populate
// automatically from a proxy URL's userinfo (`http://TOKEN@host:port`,
// exactly what hardened_exec.go now embeds —
// pkg/sandbox/hardened_exec.go::Limits.EgressProxyToken). Returns "" for a
// request with no such header, or one that fails to parse — never an
// error, since an absent/malformed token must fall through to the static
// allow-list, not break the request.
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
