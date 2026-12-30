// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package tools — unified web_serve tool.
//
// web_serve merges serve_workspace (Tier 1 static files) and run_in_workspace
// (Tier 3 dev servers) into a single tool. Mode is selected by the presence
// of the "command" argument:
//
//   - command absent  → static mode: registers a directory in ServedSubdirs,
//     returns /preview/<agent>/<token>/ URL.
//   - command present → dev mode: spawns a background dev server and registers
//     it in DevServerRegistry, returns /preview/<agent>/<token>/ URL.
//
// Both modes return a result with a "kind" field ("static" or "dev") so the
// SPA UI can pick the correct icon and warmup behavior.
//
// Auth: token-only (FR-023). The /preview/ path token IS the credential.
//
// Linux gate: static mode works everywhere; dev mode is Linux-only and returns
// Tier3UnsupportedMessage on other platforms.

package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// ToolNameWebServe is the canonical tool name for the unified web-serving tool.
const ToolNameWebServe = "serve_web"

// Tier3UnsupportedMessage is the literal IsError content returned on
// non-Linux platforms for dev mode. It MUST match the gateway's /dev/ 503 body
// so users see the same wording at the tool layer and the HTTP layer.
//
// Spec v4 US-6 acceptance scenario 5.
const Tier3UnsupportedMessage = "Tier 3 dev servers are Linux only"

// ServedSubdirsRegistry is the interface the web_serve tool uses to register a
// static directory. It is satisfied by *agent.ServedSubdirs; the interface
// lives here to avoid an import cycle (tools → agent would cycle since agent
// imports tools).
type ServedSubdirsRegistry interface {
	// Register creates a new registration. Returns (token, deadline, error).
	Register(agentID, absDir string, duration time.Duration) (token string, deadline time.Time, err error)
	// ActiveForAgent returns (token, deadline, true) if agentID already has
	// an active registration.
	ActiveForAgent(agentID string) (token string, deadline time.Time, ok bool)
}

// normalisePort accepts both float64 (JSON default) and integer types.
// Returns int32 on success, error on out-of-range.
func normalisePort(v any) (int32, error) {
	switch n := v.(type) {
	case float64:
		if n < 0 || n > 65535 {
			return 0, fmt.Errorf("port %v out of TCP range", n)
		}
		return int32(n), nil
	case int:
		if n < 0 || n > 65535 {
			return 0, fmt.Errorf("port %d out of TCP range", n)
		}
		return int32(n), nil
	case int32:
		return n, nil
	case int64:
		if n < 0 || n > 65535 {
			return 0, fmt.Errorf("port %d out of TCP range", n)
		}
		return int32(n), nil
	}
	return 0, fmt.Errorf("port must be a number, got %T", v)
}

// WebServeDevConfig is the runtime config snapshot for web_serve dev mode.
// It replaces the RunInWorkspaceConfig that lived in the now-removed
// run_in_workspace.go.
type WebServeDevConfig struct {
	// Tier3Commands extends the baseline allow-list. Each entry is a full
	// "binary subcommand" string (e.g. "remix dev").
	Tier3Commands []string

	// PortRange is [min, max] inclusive. Default [18000, 18999].
	PortRange [2]int32

	// MaxConcurrent is the per-gateway active-server cap. Default 2.
	MaxConcurrent int32

	// EgressAllowList is the operator allow-list (audit hint only).
	EgressAllowList []string

	// AuditFailClosed controls behavior when audit-write fails. When true
	// (default via cfg.Sandbox.PathGuardAuditFailClosed) the tool refuses to
	// start without a guaranteed compliance trail. When false, the audit
	// failure is logged at Error and the dev server proceeds.
	AuditFailClosed bool
}

// WebServeTool is the unified web-serving tool. One instance is registered per
// agent; both registries are shared process-wide (different lifecycles).
type WebServeTool struct {
	BaseTool
	// agentHome is the agent's fixed home directory (the pre-ADR-046-rename
	// "workspace" constructor parameter) — fspolicy.EffectiveFSPolicy's
	// agentHome argument. When the turn carries a TurnWorkspaceDir (the
	// agent is a member of that turn's Workspace), EffectiveFSPolicy prefers
	// that re-rooted directory instead. web_serve was always restrict=true
	// (confined), so callers always pass fspolicy.FSScopeConfined via the
	// literal `true` restrict argument below — there is no separate field.
	agentHome string
	// agentID is the agent this tool instance belongs to.
	agentID string
	// getConfig returns the LIVE *config.Config snapshot at call time
	// (preview-on-main-listener v5, FR-005/FR-006, US-3). It replaces the old
	// constructor-frozen gatewayPreviewBaseURL string. Every call site uses it
	// for two purposes:
	//   1. Build the /preview/<agent>/<token>/ URL from
	//      middleware.CanonicalGatewayOrigin(cfg) — the SAME canonical origin
	//      CORS/CSP/WS CheckOrigin use, so serve_web's host can never desync
	//      from those origin fences. gateway.public_url (the dominant input to
	//      CanonicalGatewayOrigin) is restart-gated, so this is boot-stable
	//      even though it is re-derived on every call.
	//   2. Read gateway.preview_enabled LIVE (cfg.IsPreviewEnabled()) so an
	//      operator toggling Settings → Gateway → Preview takes effect on the
	//      very next serve_web call, no restart.
	getConfig func() *config.Config
	// served is the process-wide static registration map (Tier 1).
	served ServedSubdirsRegistry
	// devReg is the process-wide dev-server registry (Tier 3). May be nil on
	// non-Linux — the tool guards dev mode with a runtime.GOOS check.
	devReg *sandbox.DevServerRegistry
	// devCfg holds the dev mode configuration snapshot.
	devCfg WebServeDevConfig
	// proxy is the shared egress proxy. May be nil (graceful degradation).
	proxy *sandbox.EgressProxy
	// auditLogger may be nil in tests; production wiring passes a real logger.
	auditLogger *audit.Logger
	// minDuration / maxDuration clamp static-mode registration lifetimes.
	minDuration time.Duration
	maxDuration time.Duration

	// devStartChild starts the dev-server program; nil means
	// sandbox.StartDevServerChild. devBeforePublish runs after the port has
	// answered and before the last look that hands out the link. Both are nil
	// unless a test build sets them.
	devStartChild    devChildStarter
	devBeforePublish func()
}

// devChildStarter is the signature of sandbox.StartDevServerChild.
type devChildStarter func(
	parts []string, workspaceDir, logRoot string, env []string, port int32, limits sandbox.Limits,
) (*sandbox.DevServerChild, *sandbox.BackgroundLog, error)

// NewWebServeTool constructs the unified web_serve tool for a given agent.
//
//   - agentHome: absolute path to the agent's home directory.
//   - agentID: the agent's ID (embedded in the URL).
//   - getConfig: live *config.Config accessor. Used to build the
//     /preview/<agent>/<token>/ URL from the canonical gateway origin and to
//     read gateway.preview_enabled live on every call (FR-005/FR-006). A nil
//     getConfig (or one that returns nil) makes every call fail closed with
//     the "preview disabled" error.
//   - served: ServedSubdirs registry for static mode.
//   - devReg: DevServerRegistry for dev mode (nil on non-Linux).
//   - devCfg: dev mode config.
//   - egressProxy: shared egress proxy (may be nil).
//   - auditLogger: audit logger (may be nil in tests).
//   - minDurSec / maxDurSec: static registration lifetime bounds (seconds).
func NewWebServeTool(
	agentHome string,
	agentID string,
	getConfig func() *config.Config,
	served ServedSubdirsRegistry,
	devReg *sandbox.DevServerRegistry,
	devCfg WebServeDevConfig,
	egressProxy *sandbox.EgressProxy,
	auditLogger *audit.Logger,
	minDurSec, maxDurSec int32,
) *WebServeTool {
	if minDurSec <= 0 {
		minDurSec = 60
	}
	if maxDurSec <= 0 {
		maxDurSec = 86400
	}
	if devCfg.PortRange == [2]int32{} {
		devCfg.PortRange = [2]int32{18000, 18999}
	}
	if devCfg.MaxConcurrent <= 0 {
		devCfg.MaxConcurrent = 2
	}
	return &WebServeTool{
		agentHome:   agentHome,
		agentID:     agentID,
		getConfig:   getConfig,
		served:      served,
		devReg:      devReg,
		devCfg:      devCfg,
		proxy:       egressProxy,
		auditLogger: auditLogger,
		minDuration: time.Duration(minDurSec) * time.Second,
		maxDuration: time.Duration(maxDurSec) * time.Second,
	}
}

// currentConfig returns the live *config.Config snapshot, or nil when
// getConfig is unset (a construction bug) or itself returns nil. Callers
// treat a nil result as "preview unavailable" and fail closed — this mirrors
// the pre-v5 behavior where an empty gatewayPreviewBaseURL disabled preview.
func (t *WebServeTool) currentConfig() *config.Config {
	if t.getConfig == nil {
		return nil
	}
	return t.getConfig()
}

// previewDisabledResult builds the fail-closed IsError result returned
// whenever preview is unavailable — either gateway.preview_enabled is
// live-false (FR-006), or getConfig/cfg is missing (a wiring bug, treated the
// same way: fail closed). The literal substring "preview disabled" is part of
// the test contract (TestServeWebDisabledError) — do not reword it away.
func previewDisabledResult() *ToolResult {
	return &ToolResult{
		IsError: true,
		ForLLM:  "preview disabled: gateway.preview_enabled is false (or unavailable); web_serve cannot mint a working /preview/ URL",
		ForUser: "Preview is off; turn it on in Settings → Gateway.",
	}
}

// previewOriginUnresolvedResult builds the fail-closed IsError result
// returned when preview IS enabled but middleware.CanonicalGatewayOrigin(cfg)
// cannot resolve a usable origin — the case where gateway.host is a wildcard
// bind ("0.0.0.0", "::", "::0") and gateway.public_url is unset. Before this
// guard, web_serve concatenated the empty origin with the /preview/ path and
// returned a schemeless/hostless URL (e.g. "/preview/<agent>/<token>/") as a
// SUCCESS result — a fail-open regression from the deleted H4 guard (SFH-2).
// Deliberately distinct wording from previewDisabledResult: this is not "the
// feature is off", it's "the feature is on but the gateway's own public
// origin cannot be determined", so the fix is different (set public_url, not
// flip the preview toggle).
func previewOriginUnresolvedResult() *ToolResult {
	return &ToolResult{
		IsError: true,
		ForLLM: "web_serve: cannot resolve the gateway's public origin — gateway.host is bound to a " +
			"wildcard address (0.0.0.0/::) and gateway.public_url is unset, so no usable /preview/ URL " +
			"can be minted; set gateway.public_url to the gateway's externally-reachable https:// URL",
		ForUser: "Set Public URL in Settings → Gateway so I can create a preview link.",
	}
}

// previewOriginRefusedResult builds the fail-closed IsError result returned
// when the canonical gateway origin is one ADR-094 forbids minting from
// (FR-003, DS-3 rows 6–7): a wildcard host or a trailing-dot host. The old
// behaviour minted a URL from such an origin and reported SUCCESS — a policy
// that names hosts we do not own. Deliberately distinct wording from
// previewOriginUnresolvedResult (the origin IS resolvable; it is just not
// one we will name in a URL).
func previewOriginRefusedResult(origin string) *ToolResult {
	return &ToolResult{
		IsError: true,
		ForLLM: "web_serve: refusing to mint a preview URL from the configured gateway origin " +
			"(wildcard or trailing-dot hosts name hosts this gateway does not own); fix " +
			"gateway.public_url / gateway.host to a single concrete origin — refused value: " + origin,
		ForUser: "I couldn’t use the public address for a preview; check Public URL in Settings → Gateway.",
	}
}

// previewIsolatedURLFor is the shared Mode 1 isolated_url mint for both
// execution paths (ADR-094 FR-001/FR-022): on a Mode 1 canonical origin it
// returns http://<label>.localhost[:port]/ for the freshly minted token; on
// a Mode 2 origin it returns "" and the result carries NO isolated_url key.
// "" also covers the PreviewIsolatedURL refusal (fix6 SF-4): an unparseable
// mode1Base mints NO URL — the result carries no key — never a silently wrong
// portless-label URL. class must not be PreviewOriginRefuse — the callers
// refuse before any registration side effect.
func previewIsolatedURLFor(class middleware.PreviewOriginClass, mode1Base, token string) string {
	if class != middleware.PreviewOriginMode1 {
		return ""
	}
	return middleware.PreviewIsolatedURL(mode1Base, token)
}

// SetAuditLogger satisfies auditLoggerAware.
func (t *WebServeTool) SetAuditLogger(logger *audit.Logger) {
	t.auditLogger = logger
}

func (t *WebServeTool) Name() string           { return ToolNameWebServe }
func (t *WebServeTool) Scope() ToolScope       { return ScopeGeneral }
func (t *WebServeTool) Category() ToolCategory { return CategoryWeb }

func (t *WebServeTool) Description() string {
	return "Serve a directory or run a dev server from the agent workspace and get back preview URLs.\n" +
		"The result always includes path and url: the Mode 2 fallback, on the gateway's own origin, " +
		"shaped {origin}/preview/<agent>/<token>/. On an http://localhost origin (with or without a " +
		"port) the result also includes isolated_url — Mode 1, preferred when it is present. That " +
		"URL gives the app its own browser origin, http://<label>.localhost[:port]/. Omnipus does " +
		"not apply the Mode 2 resource-path restrictions there, so website-root asset URLs do not " +
		"need that adjustment. Login and cookie behaviour still depend on the app and the browser. " +
		"When isolated_url is absent (https, an IP address, or any other hostname), open url. " +
		"These checks do not test whether the isolated address opens; if it does not, use url. If " +
		"the built-in browser panel refuses the label URL, open url instead: that happens on a " +
		"port-mapped install, where the label carries the canonical port rather than the panel's " +
		"listener port.\n" +
		"In Mode 2 (the url fallback) resource files fetched over HTTP or HTTPS must use URLs " +
		"inside the preview's /preview/<agent>/<token>/ directory. A URL relative to the page " +
		"(./app.js) is suitable if it stays inside that directory; ../ can leave it. A " +
		"website-root URL such as /assets/app.js is outside it and is blocked, and an essential " +
		"blocked file can leave the page blank. Embedded images and fonts (data: URLs) and " +
		"browser-created workers (blob: URLs) have separate allowances and need no directory " +
		"prefix. Configure the build so its resource URLs stay inside the preview directory. " +
		"Mode 2 also refuses service-worker requests, and the preview does not get a separate " +
		"browser-storage origin.\n" +
		"A blank or broken preview needs checking: blocked resources or connections are one " +
		"possible cause, and other app errors can also cause it. Check the browser's diagnostic " +
		"console and failed network requests, and share the messages before choosing a fix.\n" +
		"Static mode (no command): registers the directory as a static website and serves files " +
		"only; it does not handle server-side form submissions. Re-serving the SAME directory " +
		"renews the same URL only while that registration is still live and less than 24 hours " +
		"old; otherwise a new URL is issued, so always give the user the URL the tool returns. " +
		"Re-serving a DIFFERENT directory REPLACES the previous registration and invalidates any " +
		"URL you already gave the user — tell the user the new URL if you change directories.\n" +
		"Dev mode (with command): starts a dev server and proxies it. Dev mode is Linux only. The " +
		"command is checked against an EXHAUSTIVE allow-list, not just examples — anything else is " +
		"refused: 'next dev', 'vite dev', 'astro dev', 'sveltekit dev', 'npm run dev', 'pnpm dev', " +
		"'yarn dev' (plus any operator-configured extensions). The command must start with exactly " +
		"one of these; a path-prefixed binary (e.g. '/usr/bin/next dev') is always rejected.\n" +
		"Both modes are refused (with an error, not a broken link) when gateway.preview_enabled is " +
		"off, when the gateway cannot resolve its own public URL (bound to a wildcard address " +
		"with no gateway.public_url configured), or when that origin is a wildcard or trailing-dot host."
}

func (t *WebServeTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "Subdirectory within the agent workspace to serve.",
			},
			"command": map[string]any{
				"type":        "string",
				"description": "Optional development-server command (e.g. 'vite dev'). A non-empty command after whitespace trimming selects development mode; omitted, empty or whitespace-only text selects finished-files mode.",
			},
			"port": map[string]any{
				"type":        "integer",
				"description": "Optional bind port for dev mode. Auto-picked from the configured range when omitted.",
			},
			"duration_seconds": map[string]any{
				"type": "integer",
				"description": "Optional lifetime for a finished-files registration, in seconds. If omitted, it uses the " +
					"configured maximum. Values outside the configured minimum and maximum are clamped to the " +
					"nearest bound. The shipped bounds are 60 and 86400 seconds. Development mode ignores this " +
					"field and uses its registry's idle and total timeouts.",
			},
		},
		"required": []string{"path"},
	}
}

// Execute dispatches to static or dev mode based on whether "command" is present.
func (t *WebServeTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	rawPath, _ := args["path"].(string)
	if rawPath == "" {
		return ErrorResult("path is required")
	}

	command, _ := args["command"].(string)
	command = strings.TrimSpace(command)

	if command == "" {
		return t.executeStatic(ctx, rawPath, args)
	}
	return t.executeDev(ctx, rawPath, command, args)
}

// executeStatic handles the static-file serving mode.
func (t *WebServeTool) executeStatic(ctx context.Context, rawPath string, args map[string]any) *ToolResult {
	// FR-006/US-3 AS-4: gateway.preview_enabled is read LIVE on every call —
	// no restart required to flip it. cfg is also the source for the
	// canonical-origin URL built below.
	cfg := t.currentConfig()
	if cfg == nil || !cfg.IsPreviewEnabled() {
		return previewDisabledResult()
	}

	// SFH-2: resolve the canonical gateway origin BEFORE any registration
	// side effect. middleware.CanonicalGatewayOrigin(cfg) returns "" when
	// gateway.host is a wildcard bind (0.0.0.0/::/::0) and gateway.public_url
	// is unset — there is then no usable host to embed in the /preview/ URL.
	// Fail closed here instead of concatenating the empty origin with the
	// path, which would mint a schemeless/hostless URL and report it as a
	// SUCCESS.
	origin := middleware.CanonicalGatewayOrigin(cfg)
	if origin == "" {
		return previewOriginUnresolvedResult()
	}
	// ADR-094 FR-003: classify the origin BEFORE any registration side
	// effect. A wildcard or trailing-dot host refuses to mint entirely —
	// never a degraded URL, never a registered directory nobody can be told
	// the URL for.
	originClass, mode1Base := middleware.ClassifyPreviewOrigin(origin)
	if originClass == middleware.PreviewOriginRefuse {
		return previewOriginRefusedResult(origin)
	}

	// Resolve and validate the path within the workspace via ResolvePath
	// (ADR-046 mandatory chokepoint, FR-003/FR-034). serve_web was always
	// restrict=true (confined), so the literal `true` below maps to
	// fspolicy.FSScopeConfined regardless of the agent's own
	// RestrictToWorkspace setting — matching the pre-migration
	// ValidateWorkspacePath(rawPath, t.workspace, true, nil) call this
	// replaces.
	policy, err := ResolveTurnFSPolicy(ctx, t.agentHome, true)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err))
	}
	handle, err := ResolvePath(ctx, policy, ToolNameWebServe, "", FSOpServe, rawPath)
	if err != nil {
		return PermissionDeniedResult(t.Name(), err, err.Error())
	}
	defer handle.Close()

	// RealPath is the ONE documented exception to "never hand back a bare
	// string" (PathHandle.RealPath's doc comment): ServedSubdirsRegistry.
	// Register and the static file server it backs are OS-boundary call
	// sites (http.Dir-style directory registration) with no PathHandle
	// parameter of their own.
	//
	// NOTE (deferred, P2/FR-031): the bytes actually served out of absDir on
	// every subsequent HTTP GET to /preview/<agent>/<token>/... happen in the
	// gateway's static file server, which re-opens paths under absDir by
	// plain os I/O, NOT through this PathHandle. That is a SEPARATE,
	// pre-existing TOCTOU surface from the one FR-009 closes here (this fix
	// only confines WHERE the registration itself resolves, i.e. that "."
	// lands in the turn's work/ dir instead of a stale/wrong root) — closing
	// the byte-serving path is out of scope for this wave.
	absDir, err := handle.RealPath()
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to resolve served directory: %v", err))
	}

	// Parse optional duration; clamp to [min, max].
	duration := t.parseDuration(args)

	agentID := t.agentID
	if agentID == "" {
		agentID = ToolAgentID(ctx)
	}

	if t.served == nil {
		return ErrorResult("web_serve: static registry not configured")
	}

	// Register (renews in place with the same token when this agent is
	// re-serving the same directory; atomically replaces the previous
	// registration, invalidating its token, only when the directory changes).
	token, deadline, regErr := t.served.Register(agentID, absDir, duration)
	if regErr != nil {
		return ErrorResult(fmt.Sprintf("web_serve: registration failed: %v", regErr))
	}

	path := fmt.Sprintf("/preview/%s/%s/", agentID, token)
	// US-3 AS-3: host MUST equal the canonical gateway origin — the SAME
	// origin CORS/CSP/WS CheckOrigin use — so serve_web can never desync from
	// those fences. gateway.public_url (the dominant input) is restart-gated,
	// so this is boot-stable even though it's recomputed on every call.
	// origin was already resolved (and fail-closed-checked for emptiness)
	// above, before the registration side effect.
	url := origin + path

	// ADR-094 FR-022/S-1.1: a Mode 1 mint carries BOTH urls — the /preview/
	// fallback above plus the isolated <label>.localhost URL. Mode 2 mints
	// carry no isolated_url key at all (fallback-only, S-1.2).
	resultJSON := fmt.Sprintf(
		`{"kind":"static","path":%q,"url":%q,"expires_at":%q`,
		path,
		url,
		deadline.UTC().Format(time.RFC3339),
	)
	if iso := previewIsolatedURLFor(originClass, mode1Base, token); iso != "" {
		resultJSON += fmt.Sprintf(`,"isolated_url":%q`, iso)
	}
	resultJSON += "}"

	return NewToolResult(resultJSON)
}

// tier3BaselineAllowList is the hardcoded baseline of allowed Tier 3 dev-server
// commands. Each entry is a "binary subcommand" prefix. The validation rule
// in validateTier3Command checks that the agent-supplied command, once
// tokenised and normalised, has one of these entries as a prefix.
var tier3BaselineAllowList = []string{
	"next dev",
	"vite dev",
	"astro dev",
	"sveltekit dev",
	"npm run dev",
	"pnpm dev",
	"yarn dev",
}

// validateTier3Command checks that command is prefixed by an entry from the
// combined allow-list (baseline + operator-supplied Tier3Commands). Returns
// nil on success, or an error describing why the command was rejected.
//
// Validation rules (per deliverable spec):
//  1. Tokenise command on whitespace (strings.Fields — handles multiple spaces).
//  2. The first 1-2 tokens must form a prefix matching an allow-list entry.
//  3. Path-prefixed binaries (e.g. "/usr/bin/next") are rejected outright —
//     the binary token must be a bare name with no path separator.
//  4. Case-sensitive match.
//
// A focused local validator is used rather than a shared policy-package
// helper: this needs an exact token-prefix match against a "binary
// subcommand" allow-list, not a glob match against a full command, and
// keeping it local avoids coupling tools → policy → (agent, config).
// shellMetaChars lists characters that have special meaning in POSIX shells.
// Checked against the raw command string BEFORE tokenisation so that
// injection payloads embedded in newlines (e.g. "next dev\nbash") are caught
// even when strings.Fields would silently eat the separator.
const shellMetaChars = "&|;$`(){}!<>\\\n\r\t"

func validateTier3Command(command string, operatorExtensions []string) error {
	// Reject shell metacharacters in the raw input before any tokenisation.
	// strings.Fields eats \n/\r/\t, so "next dev\nbash" would tokenise to
	// ["next","dev","bash"] and pass an allow-list prefix check. Scanning the
	// raw string first closes that bypass.
	for _, r := range shellMetaChars {
		if strings.ContainsRune(command, r) {
			return fmt.Errorf("command contains forbidden character %q", r)
		}
	}

	tokens := strings.Fields(command)
	if len(tokens) == 0 {
		return fmt.Errorf("empty command")
	}

	// Reject path-prefixed binaries — bare names only.
	if strings.ContainsRune(tokens[0], '/') {
		return fmt.Errorf("command binary %q must be a bare name (no path prefix)", tokens[0])
	}

	// skipSingleTokenOnce guards the sticky Warn for single-token operator extensions
	// that slip past config-load validation (e.g. mutated at runtime).
	var skipSingleTokenOnce sync.Once

	// Build the combined allow-list: baseline + operator extensions.
	// Defense-in-depth: skip single-token operator extensions at runtime with a
	// sticky Warn. Config-load validation (validateBootConfig) is the primary
	// line of defense; this skip handles edge cases such as extensions that were
	// mutated after boot (should not happen in normal operation).
	combined := make([]string, 0, len(tier3BaselineAllowList)+len(operatorExtensions))
	combined = append(combined, tier3BaselineAllowList...)
	for _, ext := range operatorExtensions {
		if len(strings.Fields(ext)) < 2 {
			skipSingleTokenOnce.Do(func() {
				slog.Warn("web_serve: skipping single-token operator Tier3Command extension at runtime; "+
					"fix cfg.Sandbox.Tier3Commands to use 'binary subcommand' format",
					"entry", ext)
			})
			continue
		}
		combined = append(combined, ext)
	}

	// Check whether the normalised command has an allow-list entry as a token
	// prefix. We normalise by re-joining the tokens from the entry (which may
	// itself be multi-token, e.g. "npm run dev") and checking that the
	// supplied command starts with exactly those tokens, each delimited by a
	// single space.
	for _, entry := range combined {
		entryTokens := strings.Fields(entry)
		if len(entryTokens) == 0 {
			continue
		}
		if len(tokens) < len(entryTokens) {
			continue
		}
		// Compare token-by-token up to len(entryTokens).
		match := true
		for i, et := range entryTokens {
			if tokens[i] != et {
				match = false
				break
			}
		}
		if match {
			return nil
		}
	}

	return fmt.Errorf("command %q is not in the Tier 3 allow-list", tokens[0])
}

// executeDev handles the dev-server mode.
func (t *WebServeTool) executeDev(ctx context.Context, rawPath, command string, args map[string]any) *ToolResult {
	// Linux gate.
	if runtime.GOOS != "linux" {
		return devErrorResult(Tier3UnsupportedMessage, "Development previews are only available on Linux.", "")
	}

	// FR-006/US-3 AS-4: gateway.preview_enabled is read LIVE on every call —
	// no restart required to flip it. cfg is also the source for the
	// canonical-origin URL built below.
	cfg := t.currentConfig()
	if cfg == nil || !cfg.IsPreviewEnabled() {
		return previewDisabledResult()
	}

	// SFH-2: resolve the canonical gateway origin BEFORE reserving a port or
	// spawning the dev-server child. See the identical guard in
	// executeStatic for the full rationale — failing here, before any spawn,
	// also avoids leaking a running dev-server process that no caller could
	// ever be told the URL for (an empty origin would otherwise only be
	// discovered after the child was already running).
	origin := middleware.CanonicalGatewayOrigin(cfg)
	if origin == "" {
		return previewOriginUnresolvedResult()
	}
	// ADR-094 FR-003: classify before the port reservation / spawn — refusing
	// here also avoids leaking a running dev-server process that no caller
	// could ever be told the URL for. Same rationale as executeStatic.
	originClass, mode1Base := middleware.ClassifyPreviewOrigin(origin)
	if originClass == middleware.PreviewOriginRefuse {
		return previewOriginRefusedResult(origin)
	}

	if t.devReg == nil {
		return devErrorResult("web_serve: dev-server registry not configured", "The development preview service isn’t available.", "")
	}

	// Validate command against Tier 3 allow-list BEFORE any other work.
	if deny := t.checkTier3AllowList(ctx, command); deny != nil {
		return deny
	}

	// Resolve the workspace subdirectory via ResolvePath (ADR-046 mandatory
	// chokepoint, FR-003/FR-034). See executeStatic's identical migration
	// comment for the restrict=true rationale and the P2/FR-031 deferred
	// TOCTOU note on the dev-server child's OWN subsequent file access under
	// absDir (governed by sandbox.Limits.WorkspaceDir, not this handle).
	policy, err := ResolveTurnFSPolicy(ctx, t.agentHome, true)
	if err != nil {
		return devErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err), "I couldn’t check access to the preview folder.", "")
	}
	handle, err := ResolvePath(ctx, policy, ToolNameWebServe, "", FSOpServe, rawPath)
	if err != nil {
		return PermissionDeniedResult(t.Name(), err, err.Error())
	}
	defer handle.Close()
	absDir, err := handle.RealPath()
	if err != nil {
		return devErrorResult(fmt.Sprintf("failed to resolve served directory: %v", err), "I couldn’t open the preview folder.", "")
	}

	// Resolve the port: an explicit port (validated against the range) or 0 to
	// auto-select a free one from the range inside ReservePort.
	var wantPort int32
	if portRaw, ok := args["port"]; ok && portRaw != nil {
		p, parseErr := normalisePort(portRaw)
		if parseErr != nil {
			return devErrorResult(fmt.Sprintf("invalid port: %v", parseErr), "A preview port must be a whole number.", "")
		}
		if p < t.devCfg.PortRange[0] || p > t.devCfg.PortRange[1] {
			lo, hi := t.devCfg.PortRange[0], t.devCfg.PortRange[1]
			return devErrorResult(fmt.Sprintf("port out of allowed range [%d, %d]", lo, hi),
				fmt.Sprintf("Choose a preview port between %d and %d.", lo, hi), "")
		}
		wantPort = p
	}

	agentID := t.agentID
	if agentID == "" {
		agentID = ToolAgentID(ctx)
	}
	if agentID == "" {
		return devErrorResult("web_serve: missing agent id in context", "I couldn’t identify the agent for this preview.", "")
	}

	// Atomically reserve a free port (and a registry slot) BEFORE spawning so
	// concurrent dev servers can never collide on one port (#255 — the old code
	// always auto-picked PortRange[0]). The reservation is confirmed with the
	// child PID on success, or released via Unregister on any failure below.
	token, exposePort, reserveErr := t.devReg.ReserveWorkspaceStart(
		agentID, previewWorkspaceID(ctx), wantPort, t.devCfg.PortRange[0], t.devCfg.PortRange[1], int(t.devCfg.MaxConcurrent),
	)
	if reserveErr != nil {
		var capErr sandbox.GatewayCapError
		if errors.As(reserveErr, &capErr) {
			return devErrorResult(fmt.Sprintf(
				"too many concurrent dev servers (%d/%d); earliest expiry at %s",
				capErr.Current, capErr.Max, capErr.EarliestExpiry.UTC().Format(time.RFC3339),
			), "All development preview slots are in use.", "")
		}
		if errors.Is(reserveErr, sandbox.ErrPerAgentCap) {
			return devErrorResult("dev server already running on this agent", "This agent already has a development preview running.", "")
		}
		if errors.Is(reserveErr, sandbox.ErrRegistryClosed) {
			return devErrorResult(devStartClosingText, "The app is closing, so I couldn’t start the preview.", "")
		}
		if errors.Is(reserveErr, sandbox.ErrDevServerWorkspaceGone) {
			return devErrorResult(reserveErr.Error(), "I couldn’t start the preview because the workspace was deleted.", "")
		}
		if wantPort != 0 {
			return devErrorResult(fmt.Sprintf("web_serve: %v", reserveErr),
				fmt.Sprintf("Port %d isn’t available for this preview.", wantPort), "")
		}
		return devErrorResult(fmt.Sprintf("web_serve: %v", reserveErr), "I couldn’t reserve a port for the preview.", "")
	}
	startedAt := time.Now()

	// HIGH-6: audit BEFORE spawning (fail-closed option).
	if auditErr := t.auditDevStart(ctx, agentID, command, exposePort); auditErr != nil {
		t.devReg.ReleaseReservation(token)
		return auditErr
	}

	// ADR-063 FR-3.5: the dev-server child carries THIS TURN's policy, derived
	// from the same authored FSPolicy that ResolvePath used to validate rawPath
	// above — so the served directory and the child's kernel write grant come
	// from one decision rather than two.
	tempEnv, kernelPolicy, prepErr := prepareDevServer(policy, t.proxy)
	if prepErr != nil {
		t.devReg.ReleaseReservation(token)
		return devErrorResult(fmt.Sprintf("web_serve: %v", prepErr), "I couldn’t prepare the development server.", "")
	}
	// Build env: PORT + HOST force the dev server to bind loopback only.
	envSlice := append([]string{
		fmt.Sprintf("PORT=%d", exposePort),
		"HOST=127.0.0.1",
	}, tempEnv...)

	// Start the program. Release the reservation if the start fails. From
	// its start on the program has one owner (child): nobody else waits for
	// it or signals it. devLog reads back only what this start writes,
	// through the handle its output was opened with. The log is opened below
	// the allowed root the served folder was resolved in (devLogRoot) without
	// following a link; without such a root there is no log.
	logRoot, releaseLogRoot := devLogRoot(handle)
	child, devLog, spawnErr := t.startDevChild(command, absDir, logRoot, envSlice, exposePort, kernelPolicy)
	releaseLogRoot()
	if spawnErr != nil {
		t.devReg.ReleaseReservation(token)
		return devErrorResult(fmt.Sprintf("web_serve: failed to start dev server: %v", spawnErr), "I couldn’t start the development command.", "")
	}
	started := devStarted{token: token, port: exposePort, child: child, out: newDevOutput(devLog, child.LogIssue())}

	// When the program has been collected its output is complete: keep its
	// end and give the log back.
	go func() {
		<-child.Collected()
		started.out.finish()
		state, waitErr := child.State()
		// The preview token grants access to the served app; never log it (#914).
		slog.Info("web_serve: dev server exited",
			"agent_id", agentID, "pid", child.PID(), "state", state, "error", waitErr)
	}()

	// Hand the program to the registry, which stops it with its whole process
	// group when the registration ends, and collects it. When the reservation
	// has ended meanwhile (its agent was removed, or the registry is closed),
	// nothing tracks the program, so it is stopped here and the start is an
	// error.
	if !t.devReg.ConfirmStart(token, child, command) {
		stopErr := t.devReg.StopUntrackedChild(token, child)
		slog.Warn("web_serve: dev server stopped, its reservation ended during the start",
			"agent_id", agentID, "pid", child.PID(), "stop_error", stopErr)
		return started.revokedResult(stopErr)
	}

	if failed := t.awaitDevStart(ctx, started); failed != nil {
		return failed
	}

	// ADR-094 FR-022: the dev result carries the same dual-URL contract as
	// the static one — isolated_url on Mode 1 only (S-1.1), absent on Mode 2
	// (S-1.2). One mint helper, both paths, so the two kinds cannot drift.
	return mintDevResult(origin, agentID, token, command, exposePort, startedAt, originClass, mode1Base)
}

// checkTier3AllowList validates the requested dev command against the Tier 3
// allow-list BEFORE any other dev-mode work and, on refusal, records the
// audit-deny event (fail-closed when AuditFailClosed is set). A non-nil return
// is the result to surface — the audit-failure error rather than the normal
// deny when the audit write itself could not be recorded; nil means permitted.
func (t *WebServeTool) checkTier3AllowList(ctx context.Context, command string) *ToolResult {
	if err := validateTier3Command(command, t.devCfg.Tier3Commands); err != nil {
		agentID := t.agentID
		if agentID == "" {
			agentID = ToolAgentID(ctx)
		}
		if auditResult := t.auditDevDeny(agentID, command, err.Error()); auditResult != nil {
			// AuditFailClosed=true and the audit write could not be recorded;
			// surface the audit-failure error rather than the normal deny.
			return auditResult
		}
		return devErrorResult(fmt.Sprintf("web_serve: command not permitted: %v", err), "This command isn’t allowed for development previews.", "")
	}
	return nil
}

// mintDevResult builds the dev-mode tool-result JSON: the token URL under the
// canonical gateway origin (US-3 AS-3 — the SAME origin CORS/CSP/WS CheckOrigin
// use, resolved live from cfg but boot-stable because gateway.public_url is
// restart-gated; sandbox.BuildDevURL is not used here — see its package doc
// comment, unused in production, kept as reference + test fixture) with the
// ADR-094 FR-022 dual-URL contract — isolated_url on Mode 1 only (S-1.1),
// absent on Mode 2 (S-1.2). One mint helper, both paths, so the two kinds
// cannot drift.
func mintDevResult(origin, agentID, token, command string, exposePort int32, startedAt time.Time, originClass middleware.PreviewOriginClass, mode1Base string) *ToolResult {
	path := fmt.Sprintf("/preview/%s/%s/", agentID, token)
	url := origin + path

	deadline := startedAt.Add(sandbox.HardTimeout).UTC().Format(time.RFC3339)
	summary := fmt.Sprintf(
		"web_serve: dev server started. URL: %s. Command: %s. Port: %d. Token expires after 30 min idle / 4 h hard cap.",
		url,
		command,
		exposePort,
	)

	resultJSON := fmt.Sprintf(
		`{"kind":"dev","path":%q,"url":%q,"expires_at":%q,"command":%q,"port":%d,"_summary":%q`,
		path, url, deadline, command, exposePort, summary,
	)
	if iso := previewIsolatedURLFor(originClass, mode1Base, token); iso != "" {
		resultJSON += fmt.Sprintf(`,"isolated_url":%q`, iso)
	}
	resultJSON += "}"

	return NewToolResult(resultJSON)
}

// parseDuration extracts duration_seconds from args, defaulting to maxDuration
// and clamping to [minDuration, maxDuration].
func (t *WebServeTool) parseDuration(args map[string]any) time.Duration {
	var duration time.Duration
	switch v := args["duration_seconds"].(type) {
	case float64:
		duration = time.Duration(int64(v)) * time.Second
	case int:
		duration = time.Duration(v) * time.Second
	case int64:
		duration = time.Duration(v) * time.Second
	default:
		duration = t.maxDuration
	}
	if duration < t.minDuration {
		duration = t.minDuration
	}
	if duration > t.maxDuration {
		duration = t.maxDuration
	}
	return duration
}

// proxyAddr returns the egress proxy addr, or "" when proxy is nil.
func (t *WebServeTool) proxyAddr() string {
	if t.proxy == nil {
		return ""
	}
	return t.proxy.Addr()
}

// spawnDevChild starts the dev-server background child and returns its
// command; the caller waits for it. Its output goes to the served folder's
// log and is not read back.
//
// kernelPolicy is the turn's per-turn kernel policy (ADR-063 FR-3.5), or nil
// when no kernel policy is in force — in which case the child runs under the
// boot profile exactly as it did before per-turn confinement was wired up.
func (t *WebServeTool) spawnDevChild(
	command string,
	workDir string,
	env []string,
	port int32,
	kernelPolicy *sandbox.SandboxPolicy,
) (*exec.Cmd, error) {
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	return sandbox.SpawnBackgroundChild(parts, workDir, env, port, t.devLimits(workDir, kernelPolicy))
}

// startDevChild starts the dev-server program for executeDev and returns its
// owner and its open output (sandbox.BackgroundLog), which the caller closes
// when the program has ended. logRoot is the allowed folder that contains
// workDir; below it no link is followed on the way to the log. Empty means no
// log.
func (t *WebServeTool) startDevChild(
	command string,
	workDir string,
	logRoot string,
	env []string,
	port int32,
	kernelPolicy *sandbox.SandboxPolicy,
) (*sandbox.DevServerChild, *sandbox.BackgroundLog, error) {
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return nil, nil, fmt.Errorf("empty command")
	}
	start := t.devStartChild
	if start == nil {
		start = sandbox.StartDevServerChild
	}
	return start(parts, workDir, logRoot, env, port, t.devLimits(workDir, kernelPolicy))
}

// devLimits are the sandbox limits of a dev-server program.
func (t *WebServeTool) devLimits(workDir string, kernelPolicy *sandbox.SandboxPolicy) sandbox.Limits {
	return sandbox.Limits{
		TimeoutSeconds:   0,
		MemoryLimitBytes: 0,
		WorkspaceDir:     workDir,
		EgressProxyAddr:  t.proxyAddr(),
		KernelPolicy:     kernelPolicy,
	}
}

// auditDevNilOnce gates the sticky boot warning for a nil auditLogger on the
// deny path. One warning per process is enough — repeated denies with a nil
// logger would flood the log.
var auditDevNilOnce sync.Once

// auditDevDeny emits an audit entry when a dev-server command is rejected by
// the Tier 3 allow-list validator.
//
// When AuditFailClosed=true:
//   - nil auditLogger → returns a *ToolResult so the caller can surface a
//     distinct error message (the command is denied AND the audit trail is broken).
//   - write failure → same as nil logger: returns a *ToolResult.
//
// When AuditFailClosed=false:
//   - nil auditLogger → logs a one-time slog.Warn (sticky boot warning) and
//     returns nil so the caller proceeds with the normal deny response.
//   - write failure → logs slog.Error and returns nil.
//
// The ctx parameter is intentionally absent: the audit write is synchronous
// and the context cancellation would only matter for network-backed loggers
// which this codebase does not use. Removing it avoids the "ctx not used"
// lint warning and keeps the signature consistent across the audit helpers.
func (t *WebServeTool) auditDevDeny(agentID, command, reason string) *ToolResult {
	if t.auditLogger == nil {
		if t.devCfg.AuditFailClosed {
			slog.Error("web_serve: auditLogger is nil; cannot record deny — failing closed",
				"agent_id", agentID, "command", audit.RedactCredentials(command), "audit_fail_closed", true)
			return &ToolResult{
				IsError: true,
				ForLLM:  "audit logger unavailable; command denied and audit trail broken — failing closed",
				ForUser: "I couldn’t start the preview because the activity log is unavailable.",
			}
		}
		// H4-BK: audit explicitly disabled by operator (AuditLog=false).
		// Do NOT bump IncSkipped — skipped_counter tracks unexpected write
		// loss on a configured-but-failing logger, not a deliberate disable.
		auditDevNilOnce.Do(func() {
			slog.Warn("web_serve: auditLogger is nil; deny will not be recorded",
				"agent_id", agentID, "command", audit.RedactCredentials(command))
		})
		return nil
	}
	logErr := t.auditLogger.Log(&audit.Entry{
		Event:    audit.EventExec,
		Decision: audit.DecisionDeny,
		AgentID:  agentID,
		Tool:     ToolNameWebServe,
		Command:  command,
		Details: map[string]any{
			"reason":    reason,
			"workspace": t.agentHome,
		},
	})
	if logErr == nil {
		return nil
	}
	if t.devCfg.AuditFailClosed {
		slog.Error("web_serve: audit write failed for command deny — failing closed",
			"agent_id", agentID, "command", audit.RedactCredentials(command), "error", logErr, "audit_fail_closed", true)
		return &ToolResult{
			IsError: true,
			ForLLM:  "audit logger degraded; command denied and audit trail broken — failing closed",
			ForUser: "I couldn’t start the preview because the activity log is unavailable.",
		}
	}
	// B1.2(e): write-failure path with AuditFailClosed=false. Same counter
	// bump — every silently-dropped audit row increments audit_skipped_total.
	audit.IncSkipped(ToolNameWebServe, audit.DecisionDeny)
	slog.Error("web_serve: audit write failed for command deny",
		"agent_id", agentID, "command", audit.RedactCredentials(command), "error", logErr)
	return nil
}

// auditDevStart emits an audit entry before spawning the child (HIGH-6).
// Returns a non-nil *ToolResult only when the dev server must be aborted.
//
// When AuditFailClosed=true:
//   - nil auditLogger → returns a *ToolResult so the caller aborts the spawn
//     (the command is blocked AND the audit trail is broken).
//   - write failure → same as nil logger: returns a *ToolResult.
//
// When AuditFailClosed=false:
//   - nil auditLogger → audit explicitly disabled by operator; return nil and
//     allow the spawn to proceed. No IncSkipped — this is a deliberate
//     configuration choice, not a failure (see H4-BK).
//   - write failure → logs slog.Error, bumps IncSkipped, and returns nil.
func (t *WebServeTool) auditDevStart(ctx context.Context, agentID, command string, port int32) *ToolResult {
	if t.auditLogger == nil {
		if t.devCfg.AuditFailClosed {
			// CRIT-BK-1: mirror the deny-path shape — refuse to spawn when the
			// operator demands a compliance trail and no logger is wired.
			slog.Error("web_serve: auditLogger is nil; cannot record dev-server start — failing closed",
				"agent_id", agentID, "command", audit.RedactCredentials(command), "audit_fail_closed", true)
			return &ToolResult{
				IsError: true,
				ForLLM:  "audit logger unavailable; dev server start denied — failing closed",
				ForUser: "I couldn’t start the preview because the activity log is unavailable.",
			}
		}
		// H4-BK: audit explicitly disabled by operator (AuditLog=false).
		// Do NOT bump IncSkipped — skipped_counter tracks unexpected write
		// loss on a configured-but-failing logger, not a deliberate disable.
		return nil
	}
	logErr := t.auditLogger.Log(&audit.Entry{
		Event:    audit.EventExec,
		Decision: audit.DecisionAllow,
		AgentID:  agentID,
		Tool:     ToolNameWebServe,
		Command:  command,
		Details: map[string]any{
			"expose_port":      port,
			"egress_allowlist": t.devCfg.EgressAllowList,
			"workspace":        t.agentHome,
		},
	})
	if logErr == nil {
		return nil
	}
	if t.devCfg.AuditFailClosed {
		slog.Error("web_serve: audit logger degraded; refusing to run trusted-prompt feature",
			"agent_id", agentID, "command", audit.RedactCredentials(command), "error", logErr, "audit_fail_closed", true)
		return &ToolResult{
			IsError: true,
			ForLLM:  "audit logger degraded; refusing to run trusted-prompt feature without compliance trail",
			ForUser: "I couldn’t start the preview because the activity log is unavailable.",
		}
	}
	// B1.2(e): same counter bump on the allow-side write failure.
	audit.IncSkipped(ToolNameWebServe, audit.DecisionAllow)
	slog.Error("web_serve: audit write failed (continuing — audit_fail_closed=false)",
		"agent_id", agentID, "command", audit.RedactCredentials(command), "error", logErr)
	return nil
}
