// rest_mcp.go: MCP server CRUD, live status, tools, and connectivity test

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/mcp"
)

// --- MCP Servers ---

// mcpTestFailureText logs the real cause of an MCP connection-test failure and
// returns the fixed diagnostic for the HTTP 200 response.
func mcpTestFailureText(text, id string, cause error) string {
	slog.Warn("rest: mcp server test failed", "id", id, "error", cause)
	return text + "; details are in the server log."
}

// HandleMCPServers handles GET/POST /api/v1/mcp-servers and DELETE /api/v1/mcp-servers/{id}.
// GET returns McpServer[] shaped from cfg.Tools.MCP.Servers (contracts/components/schemas/McpServer.yaml).
// POST accepts McpServerCreate (contracts/components/schemas/McpServerCreate.yaml) and
// returns the newly created McpServer entry.
func (a *restAPI) HandleMCPServers(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	sub := strings.TrimPrefix(path, "/api/v1/mcp-servers")
	sub = strings.TrimPrefix(sub, "/")

	// Determine if path is /{id}/tools.
	parts := strings.SplitN(sub, "/", 2)
	serverID := parts[0]
	subSuffix := ""
	if len(parts) == 2 {
		subSuffix = parts[1]
	}

	// The mux authenticates all requests. The write cases also refuse dev-mode
	// bypass, as does config PUT when it touches tools.mcp.
	switch {
	case r.Method == http.MethodGet && sub == "":
		a.listMCPServers(w, r)

	case r.Method == http.MethodPost && sub == "":
		a.requireAdminAuthz(a.addMCPServer)(w, r)

	case r.Method == http.MethodDelete && sub != "" && subSuffix == "":
		a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
			a.deleteMCPServer(w, r, serverID)
		})(w, r)

	case r.Method == http.MethodGet && serverID != "" && subSuffix == "tools":
		a.listMCPServerTools(w, serverID)

	case r.Method == http.MethodPost && serverID != "" && subSuffix == "test":
		a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
			a.testMCPServer(w, r, serverID)
		})(w, r)

	case r.Method == http.MethodPatch && serverID != "" && subSuffix == "":
		a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
			a.patchMCPServer(w, r, serverID)
		})(w, r)

	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// mcpLiveStatus maps AgentLoop.MCPServerStatus's live status string
// ("connected"|"error"|"disconnected") to the generated McpServerStatus enum,
// alongside the live tool_count (entries this server has in the central MCP
// registry; 0 when unset or not connected) and the ref-naming error reason
// (#1277) surfaced through McpServer.status_reason when the status is error.
// addMCPServer, patchMCPServer, and listMCPServers all derive
// status/tool_count/reason through this single path so the three endpoints
// never disagree on what "connected" — or "error, because which secret" —
// means.
func (a *restAPI) mcpLiveStatus(name string) (gen.McpServerStatus, int, string) {
	status, toolCount, reason := a.agentLoop.MCPServerStatus(name)
	switch status {
	case "connected":
		return gen.McpServerStatusConnected, toolCount, ""
	case "error":
		return gen.McpServerStatusError, toolCount, reason
	default:
		return gen.McpServerStatusDisconnected, toolCount, ""
	}
}

// mcpStatusReason builds the optional status_reason pointer: present only for
// an error status, never empty, and capped to the contract's 1000-character
// bound (WU-0a McpServer.status_reason maxLength).
func mcpStatusReason(status gen.McpServerStatus, reason string) *string {
	if status != gen.McpServerStatusError || strings.TrimSpace(reason) == "" {
		return nil
	}
	if runes := []rune(reason); len(runes) > 1000 {
		truncated := string(runes[:1000])
		return &truncated
	}
	r := reason
	return &r
}

// listMCPServers reads configured MCP servers from config and returns them as
// McpServer[] (contracts/components/schemas/McpServer.yaml). G6: status comes from
// mcpLiveStatus (AgentLoop.MCPServerStatus), the SAME live-reconciliation state
// addMCPServer/patchMCPServer/deleteMCPServer read back after a config write — a
// server actually connected via the live manager reports "connected", a server
// that failed to connect reports "error", and anything else (disabled,
// reconciliation never ran) reports "disconnected". tool_count is sourced from
// a.mcpRegistry directly (matching GET /mcp-servers/{id}/tools) rather than
// mcpLiveStatus's own tool_count — see the inline comment below. tools (sorted
// tool names) is populated from the same a.mcpRegistry pass, and omitted when
// the server has no registered tools.
func (a *restAPI) listMCPServers(w http.ResponseWriter, _ *http.Request) {
	// MCPServersSnapshot (not GetConfig().Tools.MCP.Servers) — ranging the live
	// map directly races the sysagent config-mutation path, which mutates it
	// in place while holding the agent loop's write lock.
	servers := a.agentLoop.MCPServersSnapshot()
	result := make([]gen.McpServer, 0, len(servers))
	for name, srv := range servers {
		result = append(result, a.mcpServerWireEntry(name, srv))
	}
	// Sort for deterministic response order.
	sort.Slice(result, func(i, j int) bool { return result[i].Id < result[j].Id })
	jsonOK(w, result)
}

// mcpServerWireEntry builds the McpServer wire entry for one configured server:
// the one shape both GET /mcp-servers and PATCH /mcp-servers/{id} answer with
// (CA ruling F24 A, 2026-12-03), so an edit's answer pre-fills the form exactly
// like the list does. Only non-secret fields are filled: env and header names,
// never their values.
func (a *restAPI) mcpServerWireEntry(name string, srv config.MCPServerConfig) gen.McpServer {
	transport := gen.McpServerTransportStdio
	switch srv.Type {
	case "sse":
		transport = gen.McpServerTransportSse
	case "http":
		transport = gen.McpServerTransportHttp
	}
	enabled := srv.Enabled

	// Status comes from the same live-reconciliation state add/patch/delete
	// read back (mcpLiveStatus), but tool_count is sourced from a.mcpRegistry
	// directly — as before this fix — rather than mcpLiveStatus's own
	// tool_count (which reads the AgentLoop's central registry). In production
	// these are the SAME registry instance (gateway.go wires both to
	// centralMCPReg), but keeping this path independent matches the existing
	// GET /mcp-servers/{id}/tools contract, which also reads a.mcpRegistry.
	status, _, reason := a.mcpLiveStatus(name)
	toolCount := 0
	var toolNames []string
	if a.mcpRegistry != nil {
		for _, e := range a.mcpRegistry.Describe() {
			if e.ServerID == name {
				toolCount++
				toolNames = append(toolNames, e.Name)
			}
		}
	}

	entry := gen.McpServer{
		Id:           name,
		Name:         name,
		Transport:    transport,
		Status:       status,
		StatusReason: mcpStatusReason(status, reason),
		ToolCount:    toolCount,
		Enabled:      &enabled,
	}
	if len(toolNames) > 0 {
		sort.Strings(toolNames)
		entry.Tools = &toolNames
	}
	// Non-secret config fields for edit pre-fill (#437).
	if srv.Command != "" {
		c := srv.Command
		entry.Command = &c
	}
	if srv.URL != "" {
		u := srv.URL
		entry.Url = &u
	}
	if len(srv.Args) > 0 {
		args := append([]string(nil), srv.Args...)
		entry.Args = &args
	}
	if srv.EnvFile != "" {
		ef := srv.EnvFile
		entry.EnvFile = &ef
	}
	// env/headers: return KEYS ONLY — values may be secrets (Authorization, API keys).
	// Union srv.Env (legacy plaintext) with srv.EnvRefs (credential-store-backed,
	// the path add_mcp_server/addMCPServer route every new secret through) — a
	// server added via either of those only ever populates EnvRefs, so reading
	// srv.Env alone (BUG 2) made such a server appear to have NO environment
	// configuration at all. A key present in both is reported once.
	if len(srv.Env) > 0 || len(srv.EnvRefs) > 0 {
		keySet := make(map[string]struct{})
		for k := range srv.Env {
			keySet[k] = struct{}{}
		}
		for k := range srv.EnvRefs {
			keySet[k] = struct{}{}
		}
		keys := make([]string, 0, len(keySet))
		for k := range keySet {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		entry.EnvKeys = &keys
	}
	// Issue #638: names from BOTH sources — literal Headers (pre-#638
	// install) and HeaderRefs (credential-store-backed, everything the
	// REST create/patch path has written since) — are reported, so a
	// ref-backed server still shows its header configuration in the UI
	// edit pre-fill. Names only; values never cross the wire either way.
	if len(srv.Headers) > 0 || len(srv.HeaderRefs) > 0 {
		// No summed capacity hint: len+len can overflow (CodeQL
		// go/allocation-size-overflow); the map grows fine unsized.
		nameSet := make(map[string]struct{})
		for k := range srv.Headers {
			nameSet[k] = struct{}{}
		}
		for k := range srv.HeaderRefs {
			nameSet[k] = struct{}{}
		}
		names := make([]string, 0, len(nameSet))
		for k := range nameSet {
			names = append(names, k)
		}
		sort.Strings(names)
		entry.HeaderNames = &names
	}
	return entry
}

// listMCPServerTools handles GET /api/v1/mcp-servers/{id}/tools.
// Returns the tool names registered by the given MCP server via McpServerToolsResponse.
// If the server has no registered tools (e.g. not yet connected), returns an empty list.
// 404 if serverID is not present in the config.
func (a *restAPI) listMCPServerTools(w http.ResponseWriter, serverID string) {
	// MCPServersSnapshot (not GetConfig().Tools.MCP.Servers) — indexing the
	// live map directly races the sysagent config-mutation path, which
	// mutates it in place while holding the agent loop's write lock.
	servers := a.agentLoop.MCPServersSnapshot()
	if _, exists := servers[serverID]; !exists {
		jsonErr(w, http.StatusNotFound, fmt.Sprintf("mcp server %q not found", serverID))
		return
	}
	toolNames := make([]string, 0)
	if a.mcpRegistry != nil {
		for _, entry := range a.mcpRegistry.Describe() {
			if entry.ServerID == serverID {
				toolNames = append(toolNames, entry.Name)
			}
		}
	}
	sort.Strings(toolNames)
	jsonOK(w, gen.McpServerToolsResponse{Tools: toolNames})
}

// addMCPServer handles POST /api/v1/mcp-servers.
// Accepts McpServerCreate (contracts/components/schemas/McpServerCreate.yaml).
// Transport must be one of: stdio, sse, http (enforced by enum validation).
// After the config write, live-reconciles the MCP manager (AgentLoop.ReconcileMCP)
// so the server actually connects and its tools register before the response is
// built — status/tool_count reflect the real outcome, not a hardcoded placeholder.
// Returns the new McpServer entry shaped per contracts/components/schemas/McpServer.yaml.
func (a *restAPI) addMCPServer(w http.ResponseWriter, r *http.Request) {
	var req gen.McpServerCreate
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(w, r, "McpServerCreate", &req, validateEnabled) {
		return
	}
	if req.Name == "" {
		jsonErr(w, http.StatusUnprocessableEntity, "name is required")
		return
	}
	if err := validateEntityID(req.Name); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid server name")
		return
	}
	transport := string(req.Transport)
	if transport == "" {
		transport = "stdio"
	}
	// Validate transport against the contract enum (stdio | sse | http).
	// The "websocket" value is not supported — reject it early rather than storing
	// a config entry that the MCP manager will refuse at connection time.
	switch transport {
	case "stdio", "sse", "http":
		// valid
	default:
		jsonErr(
			w,
			http.StatusBadRequest,
			fmt.Sprintf("invalid transport %q: must be one of stdio, sse, http", transport),
		)
		return
	}
	// Per-transport field validation: stdio requires command; sse/http require url.
	// The MCP manager (pkg/mcp/manager.go ConnectServer) hard-fails on missing
	// cfg.URL for sse/http and missing cfg.Command for stdio — catch it here so the
	// error surfaces as a 422 rather than a silent connection failure.
	if status, msg := validateMCPServerTransportFields(transport, req); status != 0 {
		jsonErr(w, status, msg)
		return
	}
	// Duplicate-name pre-check, BEFORE any credential-store write (mirrors the
	// add_mcp_server tool fix, pkg/sysagent/tools/mcp.go): without this, a name
	// collision was only discovered inside the config-write closure below,
	// AFTER every env value had already been written to the credential store
	// under mcp_<name>_<key> — silently overwriting the existing server's live
	// credentials with the (rejected) request's values. This read is a
	// snapshot, not a lock — the in-closure check further down stays as the
	// authoritative concurrency guard for the race window between this check
	// and the write.
	if _, exists := a.agentLoop.MCPServersSnapshot()[req.Name]; exists {
		jsonErr(w, http.StatusConflict, fmt.Sprintf("mcp server %q already exists", req.Name))
		return
	}
	// Route env secrets into the encrypted credential store instead of
	// writing them into config.json in plaintext — the same mechanism
	// add_mcp_server (the tool) already uses (mcpEnvCredKey, "mcp_<name>_<key>").
	// Issue #638: header values are credentials too; only their NAMES land in
	// config.json, under header_refs. The reference names are deterministic,
	// so the change writes them; the store writes run in a BeforeRename step
	// inside the config.json lock (Skills & Tools C-19, W5-01), after the
	// change and the skill-list check. A partial failure there (some keys
	// stored, one fails) leaves orphaned but harmless credential entries and
	// no config write — no dangling ref is possible.
	var envRefs, headerRefs map[string]string
	if req.Env != nil && len(*req.Env) > 0 {
		envRefs = make(map[string]string, len(*req.Env))
		for key := range *req.Env {
			envRefs[key] = mcpEnvCredKey(req.Name, key)
		}
	}
	if req.Headers != nil && len(*req.Headers) > 0 {
		headerRefs = make(map[string]string, len(*req.Headers))
		for key := range *req.Headers {
			headerRefs[key] = mcpHeaderCredKey(req.Name, key)
		}
	}
	// storedEnv and storedHeaders hold only the credentials the step wrote,
	// for the name-collision cleanup below.
	storedEnv := map[string]string{}
	storedHeaders := map[string]string{}
	var credFailure func()
	storeCredentials := func(map[string]any) error {
		if req.Env != nil {
			for key, value := range *req.Env {
				credKey := envRefs[key]
				if _, err := a.storeCredential(credKey, value); err != nil {
					logsafeError("rest: add mcp server: store env credential", "server", req.Name, "env_key", key, "error", err)
					credFailure = func() { jsonServerFailure(w, http.StatusInternalServerError, "could not store an env credential", err) }
					return err
				}
				storedEnv[key] = credKey
			}
		}
		if req.Headers != nil {
			for key, value := range *req.Headers {
				credKey := headerRefs[key]
				if _, err := a.storeCredential(credKey, value); err != nil {
					logsafeError("rest: add mcp server: store header credential", "server", req.Name, "header", key, "error", err)
					credFailure = func() {
						jsonErr(w, http.StatusInternalServerError, fmt.Sprintf("could not store header credential %q: %v", key, err))
					}
					return err
				}
				storedHeaders[key] = credKey
			}
		}
		return nil
	}
	// Skills & Tools C-19 lock order: the loaded tool policies are read
	// before the config.json writer lock; the change calls no agent-loop
	// accessor.
	loadedPolicies := a.agentLoop.GetConfig().Sandbox.ToolPolicies
	if err := a.safeUpdateConfigJSONWithSteps(func(m map[string]any) error {
		tools, _ := m["tools"].(map[string]any)
		if tools == nil {
			tools = map[string]any{}
			m["tools"] = tools
		}
		mcp, _ := tools["mcp"].(map[string]any)
		if mcp == nil {
			mcp = map[string]any{}
			tools["mcp"] = mcp
		}
		servers, _ := mcp["servers"].(map[string]any)
		if servers == nil {
			servers = map[string]any{}
			mcp["servers"] = servers
		}
		if _, exists := servers[req.Name]; exists {
			return fmt.Errorf("mcp server %q already exists", req.Name)
		}
		// Adding a server is explicit operator intent to use MCP — flip the global
		// kill-switch on in the same write so ReconcileMCP's desired set isn't
		// forced empty by a still-false tools.mcp.enabled (default on fresh
		// installs). PATCH/delete deliberately do NOT touch this flag: turning
		// MCP off globally is a separate, explicit action.
		mcp["enabled"] = true
		servers[req.Name] = mcpServerCreateEntry(req, transport, envRefs, headerRefs)
		coverNewMCPServiceJSON(m, loadedPolicies, req.Name)
		return nil
	}, storeCredentials); err != nil {
		if credFailure != nil {
			credFailure()
			return
		}
		if strings.Contains(err.Error(), "already exists") {
			// Race-guard fired: a same-named server was created concurrently,
			// between the pre-check above and this write. Roll back any env
			// credentials this (rejected) request wrote above — leaving them
			// in place would hijack the credentials of the server that won
			// the race, exactly the bug this fix closes.
			for envKey, credKey := range storedEnv {
				if delErr := a.removeStoredCredential(credKey); delErr != nil {
					slog.Warn("rest: add mcp server: name-collision race — failed to roll back env credential",
						"server", req.Name, "env_key", envKey, "cred_key", credKey, "error", delErr)
				}
			}
			// Same rollback for #638's header credentials: a rejected create
			// must not leave its header secrets stored under the winning
			// server's deterministic keys.
			for headerName, credKey := range storedHeaders {
				if delErr := a.removeStoredCredential(credKey); delErr != nil {
					logsafeWarn("rest: add mcp server: name-collision race — failed to roll back header credential",
						"server", req.Name, "header", headerName, "cred_key", credKey, "error", delErr)
				}
			}
			jsonErr(w, http.StatusConflict, err.Error())
			return
		}
		logsafeError("rest: add mcp server", "error", err)
		writeMCPConfigSaveFailure(w, err)
		return
	}
	// Config write succeeded — reconcile the live manager so the server actually
	// connects instead of sitting "disconnected" until a full gateway
	// restart. Best-effort: a reconcile failure/timeout does not undo the config
	// write or fail the request — the operator can retry via PATCH/reload, and the
	// response status below honestly reflects whatever the live state ended up as.
	rctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	if err := a.agentLoop.ReconcileMCP(rctx); err != nil {
		logsafeWarn("rest: add mcp server: live reconcile failed", "server", req.Name, "error", err)
	}
	cancel()
	status, toolCount, reason := a.mcpLiveStatus(req.Name)
	resp := gen.McpServer{
		Id:           req.Name,
		Name:         req.Name,
		Transport:    mcpResponseTransport(transport),
		Status:       status,
		StatusReason: mcpStatusReason(status, reason),
		ToolCount:    toolCount,
	}
	jsonCreated(w, resp)
}

// mcpServerCreateEntry builds the config.json entry of a new server.
func mcpServerCreateEntry(req gen.McpServerCreate, transport string, envRefs, headerRefs map[string]string) map[string]any {
	entry := map[string]any{
		"enabled": true,
		"type":    transport,
	}
	// Write the correct config field for each transport so the MCP manager
	// (pkg/mcp/manager.go ConnectServer) can connect: stdio uses cfg.Command,
	// sse/http use cfg.URL.
	switch transport {
	case "stdio":
		entry["command"] = *req.Command
	case "sse", "http":
		entry["url"] = *req.Url
	}
	if req.Args != nil && len(*req.Args) > 0 {
		entry["args"] = *req.Args
	}
	// Env is deliberately never persisted here — envRefs (credential-store
	// references, resolved to real values only in memory at connect time by
	// pkg/mcp.ResolveServerEnvRefs) is the only place a value from this
	// request's env lands. This keeps addMCPServer's on-disk shape
	// identical to add_mcp_server's (the tool).
	if len(envRefs) > 0 {
		entry["env_refs"] = envRefs
	}
	if req.EnvFile != nil && *req.EnvFile != "" {
		entry["env_file"] = *req.EnvFile
	}
	// Issue #638: only the ref NAMES are persisted; the values live in
	// the encrypted credential store (written by the BeforeRename step).
	// The literal `entry["headers"] = *req.Headers` write is deleted — that
	// plaintext persistence was the leak the issue closes.
	if len(headerRefs) > 0 {
		entry["header_refs"] = headerRefs
	}
	return entry
}

// mcpResponseTransport maps a stored transport string to the generated enum
// value of the response; anything but sse and http is stdio.
func mcpResponseTransport(transport string) gen.McpServerTransport {
	switch transport {
	case "sse":
		return gen.McpServerTransportSse
	case "http":
		return gen.McpServerTransportHttp
	}
	return gen.McpServerTransportStdio
}

// validateMCPServerTransportFields enforces the per-transport field rules for a
// create request: stdio requires command; sse/http require url, and the url
// must use https, or http for loopback addresses only (mcpURLSchemeValid
// mirrors the SPA's isValidUrlScheme so the rule cannot be bypassed via direct
// API calls). Returns (0, "") when the request is valid, or the HTTP status
// and message to reject it with — so addMCPServer stays a flat registration
// dispatch and this gate lives in one place.
func validateMCPServerTransportFields(transport string, req gen.McpServerCreate) (int, string) {
	switch transport {
	case "stdio":
		if req.Command == nil || *req.Command == "" {
			return http.StatusUnprocessableEntity, "command is required for stdio transport"
		}
	case "sse", "http":
		if req.Url == nil || *req.Url == "" {
			return http.StatusUnprocessableEntity, "url is required for sse/http transport"
		}
		if !mcpURLSchemeValid(*req.Url) {
			return http.StatusUnprocessableEntity,
				"url must use https, or http for loopback addresses only (localhost, 127.x.x.x, ::1)"
		}
	}
	return 0, ""
}

// mcpURLSchemeValid reports whether rawURL is acceptable for an sse/http MCP
// server endpoint. It mirrors the SPA's isValidUrlScheme function
// (src/components/skills/McpServerModal.tsx) so the contract described in
// McpServerCreate.yaml is enforced server-side and cannot be bypassed via
// direct API calls.
//
// Rules:
//   - https:// is always accepted.
//   - http:// is accepted only for loopback hosts: "localhost", any 127.x.x.x
//     address, or "::1" / "[::1]".
//   - Any other scheme (http:// to a public host, ws://, ftp://, etc.) is rejected.
func mcpURLSchemeValid(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return true
	case "http":
		host := strings.ToLower(parsed.Hostname())
		return host == "localhost" ||
			strings.HasPrefix(host, "127.") ||
			host == "::1" ||
			host == "[::1]"
	default:
		return false
	}
}

// routeEnvCredentialsThroughStore routes each provided env literal into the
// encrypted credential store, keyed by the deterministic mcp_<server>_<envKey>
// ("mcp_<name>_<key>") — extracted verbatim from patchMCPServer for the
// gocyclo budget (gate finding T1); merge semantics unchanged.
//
// Skills & Tools C-19 (W5-01): bindEnvCredentialRefs is the pure part that
// runs in the change; this store part runs in a BeforeRename step.
func (a *restAPI) routeEnvCredentialsThroughStore(serverID string, env map[string]string) error {
	for key, value := range env {
		credKey := mcpEnvCredKey(serverID, key)
		if _, credErr := a.storeCredential(credKey, value); credErr != nil {
			return fmt.Errorf("store env credential %q: %w", key, credErr)
		}
	}
	return nil
}

// bindEnvCredentialRefs points each provided env key of current at its
// deterministic credential reference and drops its literal value.
func bindEnvCredentialRefs(serverID string, current *config.MCPServerConfig, env map[string]string) {
	if current.EnvRefs == nil {
		current.EnvRefs = make(map[string]string, len(env))
	}
	for key := range env {
		current.EnvRefs[key] = mcpEnvCredKey(serverID, key)
		if current.Env != nil {
			delete(current.Env, key)
		}
	}
}

// replaceMCPServerHeaderCredentials implements PATCH's replacement semantics
// for `headers` (issue #638, gate findings SF1+SF2). It stores each provided
// header's value in the encrypted credential store under the deterministic
// key mcp_<server>_header_<header>, deletes the stored entries of every name
// that disappears (literal or ref-backed), and leaves the entry with
// HeaderRefs only (current.Headers is cleared — a literal header surviving by
// not being mentioned would contradict replacement). Every store mutation is
// snapshotted first; the returned snapshots restore the pre-request store if
// the surrounding config write fails. On error, the snapshots accumulated so
// far are returned together with the error so the caller can roll back.
//
// Skills & Tools C-19 (W5-01): bindHeaderCredentialRefs is the pure part
// that runs in the change and returns oldNames; this store part runs in a
// BeforeRename step.
func (a *restAPI) replaceMCPServerHeaderCredentials(serverID string, oldNames map[string]struct{}, newHeaders map[string]string) ([]credValueSnapshot, error) {
	var snaps []credValueSnapshot
	for name, value := range newHeaders {
		credKey := mcpHeaderCredKey(serverID, name)
		existing, existed, perr := a.peekStoredCredential(credKey)
		if perr != nil {
			return snaps, perr
		}
		if _, serr := a.storeCredential(credKey, value); serr != nil {
			return snaps, fmt.Errorf("store header credential %q: %w", name, serr)
		}
		snaps = append(snaps, credValueSnapshot{refName: credKey, value: existing, existed: existed})
	}
	for name := range oldNames {
		if _, kept := newHeaders[name]; kept {
			continue
		}
		credKey := mcpHeaderCredKey(serverID, name)
		existing, existed, perr := a.peekStoredCredential(credKey)
		if perr != nil {
			return snaps, perr
		}
		snaps = append(snaps, credValueSnapshot{refName: credKey, value: existing, existed: existed})
		if derr := a.removeStoredCredential(credKey); derr != nil {
			return snaps, fmt.Errorf("delete header credential %q: %w", name, derr)
		}
	}
	return snaps, nil
}

// bindHeaderCredentialRefs replaces current's header set with refs to the
// deterministic credential keys of newHeaders (current.Headers cleared) and
// returns the header names current had before.
func bindHeaderCredentialRefs(serverID string, current *config.MCPServerConfig, newHeaders map[string]string) map[string]struct{} {
	// No summed capacity hint: len+len can overflow (CodeQL
	// go/allocation-size-overflow); the map grows fine unsized.
	oldNames := make(map[string]struct{})
	for name := range current.Headers {
		oldNames[name] = struct{}{}
	}
	for name := range current.HeaderRefs {
		oldNames[name] = struct{}{}
	}
	current.HeaderRefs = nil
	if len(newHeaders) > 0 {
		current.HeaderRefs = make(map[string]string, len(newHeaders))
		for name := range newHeaders {
			current.HeaderRefs[name] = mcpHeaderCredKey(serverID, name)
		}
	}
	current.Headers = nil
	return oldNames
}

// deleteMCPServer handles DELETE /api/v1/mcp-servers/{id}. Removes the server
// from config, then live-reconciles the MCP manager (AgentLoop.ReconcileMCP) so
// a connected server is actually disconnected and its tools evicted from the
// central/per-agent registries, rather than lingering live until restart.
func (a *restAPI) deleteMCPServer(w http.ResponseWriter, r *http.Request, id string) {
	if err := validateEntityID(id); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid server id")
		return
	}
	found := false
	// removedEnvRefs captures the outgoing entry's EnvRefs (credential-store
	// keys, mcp_<name>_<envKey>) so they can be cleaned up AFTER the config
	// write succeeds — mirrors remove_mcp_server's (the tool) own ordering:
	// deleting the credential entries before the config write is confirmed
	// would risk destroying secrets for a removal that then fails to persist.
	var removedEnvRefs map[string]string
	// Issue #638: the server's ref-backed header secrets are cleaned up
	// exactly like its env secrets below — after the config write confirms.
	var removedHeaderRefs map[string]string
	if err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		// The change runs once, inside the config.json lock; start from a
		// clean state anyway so the captured results come from that run only.
		found, removedEnvRefs, removedHeaderRefs = false, nil, nil
		tools, _ := m["tools"].(map[string]any)
		if tools == nil {
			return nil
		}
		mcp, _ := tools["mcp"].(map[string]any)
		if mcp == nil {
			return nil
		}
		servers, _ := mcp["servers"].(map[string]any)
		if servers == nil {
			return nil
		}
		if existing, exists := servers[id]; exists {
			// Round-trip through the typed struct to pull out EnvRefs and
			// HeaderRefs cleanly (mirrors patchMCPServer's own existing-entry
			// round-trip). A failed round-trip now FAILS the delete — the
			// server's env/header secrets live only in the credential store,
			// keyed by refs that die with this config entry, where deleting on
			// a corrupt round-trip silently orphaned the stored bearer with no
			// log (gate finding: silent-failure #3). Nothing is removed and
			// the request answers 500 instead.
			raw, mErr := json.Marshal(existing)
			if mErr != nil {
				return fmt.Errorf("marshal existing entry: %w", mErr)
			}
			var current config.MCPServerConfig
			if uErr := json.Unmarshal(raw, &current); uErr != nil {
				return fmt.Errorf("unmarshal existing entry: %w", uErr)
			}
			removedEnvRefs = current.EnvRefs
			removedHeaderRefs = current.HeaderRefs
			delete(servers, id)
			found = true
		}
		return nil
	}); err != nil {
		logsafeError("rest: delete mcp server", "id", id, "error", err)
		if writeRequestRefusal(w, err) {
			return
		}
		jsonServerFailure(w, http.StatusInternalServerError, "could not save config", err)
		return
	}
	if !found {
		jsonErr(w, http.StatusNotFound, fmt.Sprintf("mcp server %q not found", id))
		return
	}
	if err := mcp.CancelRetries(a.homePath, id); err != nil {
		logsafeWarn("rest: delete mcp server: a running test did not end", "server", id, "error", err)
	}
	// Config write succeeded — clean up any credential-store entries this
	// server's env values were stored under (BUG 2 fix). Without this, every
	// server added via add_mcp_server/addMCPServer (which only ever populate
	// EnvRefs, never plaintext Env) left its secrets permanently orphaned in
	// the credential store on delete — remove_mcp_server (the tool) already
	// does this cleanup; the REST path did not. Best-effort: a cleanup
	// failure does not undo the already-committed config removal, it only
	// means an orphaned credential-store entry survives under a name nothing
	// references any more.
	for envKey, credKey := range removedEnvRefs {
		if err := a.removeStoredCredential(credKey); err != nil {
			slog.Warn("rest: delete mcp server: failed to delete env credential",
				"server", id, "env_key", envKey, "cred_key", credKey, "error", err)
		}
	}
	// Issue #638: same cleanup for the ref-backed header secrets.
	for headerName, credKey := range removedHeaderRefs {
		if err := a.removeStoredCredential(credKey); err != nil {
			logsafeWarn("rest: delete mcp server: failed to delete header credential",
				"server", id, "header", headerName, "cred_key", credKey, "error", err)
		}
	}
	// Config write succeeded — reconcile the live manager so the removed server is
	// actually disconnected (DisconnectServer) and its tools evicted from the
	// central/per-agent registries, rather than lingering connected until restart.
	rctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	if err := a.agentLoop.ReconcileMCP(rctx); err != nil {
		slog.Warn("rest: delete mcp server: live reconcile failed", "server", id, "error", err)
	}
	cancel()
	// After the reconcile, so that the server no longer writes there.
	a.removeMCPServerCache(id)
	jsonOK(w, map[string]string{"status": "removed", "id": id})
}

// testMCPServer handles POST /api/v1/mcp-servers/{id}/test (G7).
// Opens a temporary MCP manager, attempts to connect to the configured server,
// and reports the result, then closes the temporary manager. The test
// connection itself changes no persistent state beyond the heal described
// below. Returns McpServerTestResponse: success=true on live connection,
// success=false (HTTP 200) when the server is unreachable or misconfigured
// (including a relative env_file the gateway cannot resolve).
//
// Heal on success: a successful test proves the server is reachable, so if it
// is enabled in config, the global tools.mcp.enabled kill-switch is ALSO on,
// and it is not yet connected in the live manager (e.g. it failed to connect
// at boot, or was added before the kill-switch was flipped on), this triggers
// a real AgentLoop.ReconcileMCP pass to bring the live state in line with what
// the test just proved works — a manual "Test" click on a stuck server
// doubles as an unstick, instead of leaving the operator to separately toggle
// enabled off/on to force a reconnect. When the global flag is off, no
// reconcile can bring the server live (ReconcileMCP's desired set is forced
// empty), so the success message says so instead of silently doing nothing.
// This is the ONLY state change the endpoint makes, and only follows from
// success; a failed test never triggers reconciliation.
func (a *restAPI) testMCPServer(w http.ResponseWriter, r *http.Request, id string) {
	if err := validateEntityID(id); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid server id")
		return
	}
	// MCPServersSnapshot (not GetConfig().Tools.MCP.Servers) — ranging/indexing
	// the live map directly races the sysagent config-mutation path, which
	// mutates it in place while holding the agent loop's write lock.
	servers := a.agentLoop.MCPServersSnapshot()
	srv, exists := servers[id]
	if !exists {
		jsonErr(w, http.StatusNotFound, fmt.Sprintf("mcp server %q not found", id))
		return
	}

	// Resolve a relative env_file against the same workspace path production
	// reconciliation uses, so the throwaway test connection sees the same
	// environment a real connect would — otherwise "Test" could report success
	// for a server that fails to actually connect once reconciled (or vice
	// versa). A resolution error is a test failure, not a 500: it is exactly
	// the misconfiguration the test button exists to surface.
	resolvedSrv, err := mcp.ResolveServerEnvFile(srv, a.agentLoop.MCPWorkspacePath())
	if err != nil {
		jsonOK(w, gen.McpServerTestResponse{
			Success: false,
			Message: mcpTestFailureText("env_file could not be resolved. Check the env_file path and its permissions", id, err),
		})
		return
	}
	// Resolve any credential-store env refs the same way production
	// reconciliation does (pkg/agent/loop_mcp.go's reconcileLocked) — a
	// server added via add_mcp_server carries EnvRefs, not literal Env, so
	// without this the throwaway connection would report a misleading failure.
	if a.credStore != nil {
		resolvedSrv, err = mcp.ResolveServerEnvRefs(resolvedSrv, a.credStore.Get)
	} else {
		resolvedSrv, err = mcp.ResolveServerEnvRefs(resolvedSrv, nil)
	}
	if err != nil {
		jsonOK(w, gen.McpServerTestResponse{
			Success: false,
			Message: mcpTestFailureText("an environment credential reference could not be resolved. Check that each referenced credential exists", id, err),
		})
		return
	}
	// Issue #638: resolve credential-store header refs the same way — an
	// sse/http server carries its Authorization/Cookie/Proxy-Authorization
	// as HeaderRefs, and a Test click must exercise the connection exactly
	// as production would make it.
	if a.credStore != nil {
		resolvedSrv, err = mcp.ResolveServerHeaderRefs(resolvedSrv, a.credStore.Get)
	} else {
		resolvedSrv, err = mcp.ResolveServerHeaderRefs(resolvedSrv, nil)
	}
	if err != nil {
		jsonOK(w, gen.McpServerTestResponse{
			Success: false,
			Message: fmt.Sprintf("header credential reference: %s", err.Error()),
		})
		return
	}

	limit := mcpTestRemoteLimit
	if mcp.StartsProgram(resolvedSrv) {
		limit = mcpTestStdioLimit
	}
	extendWriteDeadline(w, r, limit+mcpTestAnswerSlack)
	toolNames, err := a.tryMCPServer(id, resolvedSrv, limit)
	if errors.Is(err, mcp.ErrInstallNotCleared) {
		logsafeWarn("rest: mcp server test failed", "id", id, "error", err)
		jsonOK(w, gen.McpServerTestResponse{
			Success: false,
			Message: "The server did not start, and Omnipus could not clear its unfinished installation. The log has the details.",
		})
		return
	}
	if err != nil {
		text := "connection failed: the server did not start or did not answer. Check its command, arguments and environment"
		switch {
		case errors.Is(err, mcp.ErrServerRemoved):
			text = "the server was removed while it was starting"
		case errors.Is(err, mcp.ErrServerStarting):
			text = "another start of this server is still running. Try again when it has ended"
		}
		jsonOK(w, gen.McpServerTestResponse{Success: false, Message: mcpTestFailureText(text, id, err)})
		return
	}

	note, err := a.connectTestedMCPServer(r.Context(), id)
	if err != nil {
		logsafeWarn("rest: mcp server answered its test but is not connected", "id", id, "error", err)
		text := "The server answered the test, but Omnipus could not connect it afterwards."
		if errors.Is(err, mcp.ErrServerRemoved) {
			text = "The server answered the test, but it was removed in the meantime."
		}
		jsonOK(w, gen.McpServerTestResponse{Success: false, Message: text})
		return
	}
	toolCount := len(toolNames)
	jsonOK(w, gen.McpServerTestResponse{
		Success:   true,
		Message:   fmt.Sprintf("connected successfully; %d tool(s) available", toolCount) + note,
		ToolCount: &toolCount,
		Tools:     &toolNames,
	})
}

// Time limits of a connection test. Variables only so tests can shorten them.
var (
	// mcpTestStdioLimit: the first start of an npx or uvx server downloads it.
	mcpTestStdioLimit = 2 * time.Minute
	// mcpTestRemoteLimit is for a server that already runs somewhere.
	mcpTestRemoteLimit = 10 * time.Second
	// mcpTestAnswerSlack is the time after the test for ending the program and
	// for the normal start that follows.
	mcpTestAnswerSlack = 90 * time.Second
)

// mcpCacheRemoveLimit bounds the wait for a start that uses the folder.
const mcpCacheRemoveLimit = 20 * time.Second

// tryMCPServer starts or reaches the server and returns its tool names. A
// server removed meanwhile leaves no download folder behind.
func (a *restAPI) tryMCPServer(id string, srv config.MCPServerConfig, limit time.Duration) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	exists := func() bool { return a.mcpServerExists(id) }
	// Only a server whose normal start failed is surely not running: one that
	// runs is not shown yet during the first connecting pass, and one that was
	// just switched off can still be ending.
	inUse := func() bool { status, _, _ := a.agentLoop.MCPServerStatus(id); return status != "error" }
	toolNames, err := mcp.RetryServer(ctx, id, srv, exists, inUse)
	if exists() {
		return toolNames, err
	}
	a.removeMCPServerCache(id)
	return nil, mcp.ErrServerRemoved
}

// mcpServerExists reports whether a server called id is configured now.
func (a *restAPI) mcpServerExists(id string) bool {
	_, ok := a.agentLoop.MCPServersSnapshot()[id]
	return ok
}

// removeMCPServerCache deletes the download folder of a removed server, unless
// one was added again under the same name. Best-effort: a failure is logged.
func (a *restAPI) removeMCPServerCache(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), mcpCacheRemoveLimit)
	defer cancel()
	if err := mcp.RemoveServerCache(ctx, a.homePath, id, func() bool { return a.mcpServerExists(id) }); err != nil {
		logsafeWarn("rest: failed to delete the download folder of a removed mcp server", "server", id, "error", err)
	}
}

// connectTestedMCPServer connects a server that just passed its test, if it is
// switched on and not connected yet. It returns a note for the answer, or an
// error if the server is still not connected.
func (a *restAPI) connectTestedMCPServer(ctx context.Context, id string) (string, error) {
	srv, exists := a.agentLoop.MCPServersSnapshot()[id]
	if !exists {
		return "", mcp.ErrServerRemoved
	}
	if !srv.Enabled {
		return "", nil
	}
	// With the global switch off, the pass below would connect nothing.
	if !a.agentLoop.GetConfig().Tools.MCP.Enabled {
		return " (MCP is globally disabled — enable tools.mcp.enabled to connect)", nil
	}
	if status, _, _ := a.agentLoop.MCPServerStatus(id); status == "connected" {
		return "", nil
	}
	// The person may have left the page: connect the server all the same.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	reconcileErr := a.agentLoop.ReconcileMCP(ctx)
	status, _, reason := a.agentLoop.MCPServerStatus(id)
	if status != "connected" {
		return "", errors.Join(reconcileErr, fmt.Errorf("status %s: %s", status, reason))
	}
	if reconcileErr != nil {
		logsafeWarn("rest: test mcp server: connecting pass failed", "id", id, "error", reconcileErr)
	}
	return "", nil
}

// errMCPNotFound is the sentinel a config-mutating closure returns when the
// requested MCP server id is absent, letting callers map it to 404 via errors.Is
// while leaving real config I/O / parse failures to surface as 500.
var errMCPNotFound = errors.New("mcp server not found")

// patchMCPServer handles PATCH /api/v1/mcp-servers/{id} (G8).
// Merges the provided (non-nil) fields from McpServerUpdate into the stored config
// entry; omitted fields are preserved. Validates transport-specific constraints
// when URL is changed. An explicit {enabled: true} also flips the global
// tools.mcp.enabled kill-switch on in the same write (mirrors addMCPServer;
// {enabled: false} and any other field never touch the global flag). After the
// config write, live-reconciles the MCP manager (AgentLoop.ReconcileMCP) so the
// live connection is reconnected with the new config (or disconnected, if the
// patch disabled it) before the response is built.
func (a *restAPI) patchMCPServer(w http.ResponseWriter, r *http.Request, id string) {
	if err := validateEntityID(id); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var req gen.McpServerUpdate
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(w, r, "McpServerUpdate", &req, validateEnabled) {
		return
	}

	// Validate new URL if provided.
	if req.Url != nil && *req.Url != "" {
		if !mcpURLSchemeValid(*req.Url) {
			jsonErr(w, http.StatusUnprocessableEntity,
				"url must use https, or http for loopback addresses only (localhost, 127.x.x.x, ::1)")
			return
		}
	}

	var updatedEntry config.MCPServerConfig
	mcpPatchValidationMsg := ""

	// headerSnapshots accumulates one snapshot per credential-store entry
	// this request touches, in call order. Declared OUTSIDE the closure so
	// the error branch below can restore the store regardless of where the
	// failure hit (gate finding SF2); empty for the 422 and 404 paths.
	var headerSnapshots []credValueSnapshot
	// The change binds the deterministic references (pure); the store work
	// runs in a BeforeRename step inside the config.json lock (C-19 W5-01).
	var envToStore map[string]string
	var oldHeaderNames map[string]struct{}
	replaceHeaders := false

	// errMCPNotFound is returned ONLY by the closure when the server id is absent,
	// so the dispatch below can distinguish a genuine 404 from a config I/O/parse
	// failure (e.g. unreadable or corrupt config.json) that aborts safeUpdateConfigJSON
	// before the closure runs — those must surface as 500, not a misleading 404.
	if err := a.safeUpdateConfigJSONWithSteps(func(m map[string]any) error {
		envToStore, oldHeaderNames, replaceHeaders = nil, nil, false
		mcpPatchValidationMsg = ""
		tools, _ := m["tools"].(map[string]any)
		if tools == nil {
			return errMCPNotFound
		}
		mcpSection, _ := tools["mcp"].(map[string]any)
		if mcpSection == nil {
			return errMCPNotFound
		}
		servers, _ := mcpSection["servers"].(map[string]any)
		if servers == nil {
			return errMCPNotFound
		}
		existing, ok := servers[id]
		if !ok {
			return errMCPNotFound
		}

		// Round-trip the existing entry through JSON to get a typed MCPServerConfig.
		raw, err := json.Marshal(existing)
		if err != nil {
			return fmt.Errorf("marshal existing entry: %w", err)
		}
		var current config.MCPServerConfig
		if uerr := json.Unmarshal(raw, &current); uerr != nil {
			return fmt.Errorf("unmarshal existing entry: %w", uerr)
		}

		// req.Env is handled separately, below the transport-consistency
		// validation, so a validation failure never leaves an orphaned
		// credential-store write behind (see the Env block's own comment).
		// req.Headers is handled in the credential block below (issue #638):
		// values go to the encrypted store, only names land in config.json.
		mergeMCPServerUpdate(&current, req)

		// Transport-consistency on the MERGED result (transport itself is immutable
		// via PATCH): stdio uses command (no url); sse/http use url (no command).
		if current.Type == "stdio" && strings.TrimSpace(current.URL) != "" {
			mcpPatchValidationMsg = "stdio servers must not set a url"
			return fmt.Errorf("validation: %s", mcpPatchValidationMsg)
		}
		if (current.Type == "sse" || current.Type == "http") && strings.TrimSpace(current.Command) != "" {
			mcpPatchValidationMsg = "sse/http servers must not set a command"
			return fmt.Errorf("validation: %s", mcpPatchValidationMsg)
		}

		// Route env secrets into the encrypted credential store instead of
		// writing them into config.json in plaintext (BUG 2 fix) — the same
		// mechanism add_mcp_server (the tool) and addMCPServer already use.
		// Placed AFTER the transport-consistency validation above so a
		// request that fails validation never reaches a credential-store
		// write in the first place — no rollback needed.
		//
		// Collision handling: the credential key is deterministic
		// (mcpEnvCredKey == "mcp_<name>_<key>"), so storing a new literal
		// value for a key that was already ref-backed simply overwrites that
		// same credential-store entry in place — the new literal value wins,
		// exactly as add_mcp_server's description promises, and nothing is
		// orphaned. Each key provided in this PATCH's env is deleted from
		// current.Env (it is superseded by its ref) — env keys NOT mentioned
		// in this PATCH, and any pre-existing EnvRefs entries for other keys,
		// are left untouched.
		if req.Env != nil && len(*req.Env) > 0 {
			bindEnvCredentialRefs(id, &current, *req.Env)
			envToStore = *req.Env
		}

		// Issue #638, gate findings SF1+SF2: a non-nil `headers` field
		// REPLACES the server's whole header set — the schema calls it
		// "Replacement HTTP headers". The previous merge behaviour lied about
		// that: an empty `headers` was ignored entirely and unmentioned names
		// survived, so an operator clearing or rotating a bearer was told the
		// update succeeded while the old secret kept being sent. Now: every
		// provided header is stored under its deterministic credential key and
		// lands in HeaderRefs; every name NOT in the request (literal or
		// ref-backed) has its stored credential deleted; current.Headers is
		// cleared, so all survivors are ref-backed. Every store mutation is
		// snapshotted first; the outer error branch restores the store when
		// the config write fails. The 200 body does not yet echo the
		// surviving header names — a wire-shape addition that needs a contract
		// edit, deferred (architect F3).
		if req.Headers != nil {
			oldHeaderNames = bindHeaderCredentialRefs(id, &current, *req.Headers)
			replaceHeaders = true
		}

		// Rebuild the map entry from the updated struct so the JSON shape is
		// consistent with what addMCPServer writes.
		updated, err := json.Marshal(current)
		if err != nil {
			return fmt.Errorf("marshal updated entry: %w", err)
		}
		var updatedMap map[string]any
		if err := json.Unmarshal(updated, &updatedMap); err != nil {
			return fmt.Errorf("unmarshal updated entry: %w", err)
		}
		servers[id] = updatedMap
		updatedEntry = current

		// An explicit PATCH {enabled: true} is operator intent to (re)connect
		// this server, exactly like addMCPServer's own auto-enable — flip the
		// global kill-switch on in the same write so ReconcileMCP's desired set
		// isn't forced empty by a still-false tools.mcp.enabled (the
		// upgraded-install trap: an operator re-enables a server that was
		// disabled before the global flag existed, Test succeeds, but nothing
		// ever connects because the flag itself was never on). Any other PATCH
		// — including {enabled: false} — leaves the global flag untouched.
		if req.Enabled != nil && *req.Enabled {
			mcpSection["enabled"] = true
		}
		return nil
	}, func(map[string]any) error {
		if envToStore != nil {
			if envErr := a.routeEnvCredentialsThroughStore(id, envToStore); envErr != nil {
				return envErr
			}
		}
		if replaceHeaders {
			var credErr error
			headerSnapshots, credErr = a.replaceMCPServerHeaderCredentials(id, oldHeaderNames, *req.Headers)
			if credErr != nil {
				return fmt.Errorf("replace header credentials: %w", credErr)
			}
		}
		return nil
	}); err != nil {
		// Gate finding SF2: the credential store may already hold THIS
		// request's new values even though the config write failed — restore
		// the pre-request store state before answering, only when the write
		// was not committed (C-19 commit point). A no-op for the 422 and 404
		// paths (the step runs after the change).
		var refreshErr *configRefreshError
		if !errors.As(err, &refreshErr) {
			if rerr := a.rollbackCredValueSnapshots(headerSnapshots); rerr != nil {
				err = fmt.Errorf("%w; credential-store rollback also failed: %v "+
					"(a stored header secret may now differ from before this request)", err, rerr)
			}
		}
		if mcpPatchValidationMsg != "" {
			jsonErr(w, http.StatusUnprocessableEntity, mcpPatchValidationMsg)
			return
		}
		if errors.Is(err, errMCPNotFound) {
			jsonErr(w, http.StatusNotFound, fmt.Sprintf("mcp server %q not found", id))
			return
		}
		slog.Error("rest: patch mcp server", "id", id, "error", err)
		writeMCPConfigSaveFailure(w, err)
		return
	}
	// Config write succeeded — reconcile the live manager so an edited server
	// (changed command/url/args/env/headers, or toggled enabled) is reconnected
	// with the new config, or disconnected if the patch disabled it, instead of
	// the live connection silently drifting from what config.json now says.
	rctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	if err := a.agentLoop.ReconcileMCP(rctx); err != nil {
		logsafeWarn("rest: patch mcp server: live reconcile failed", "server", id, "error", err)
	}
	cancel()

	// The same full entry GET /mcp-servers serves (url, command, args, env
	// and header names), read from what this PATCH just wrote.
	jsonOK(w, a.mcpServerWireEntry(id, updatedEntry))
}

// mergeMCPServerUpdate merges into current only the plain fields the PATCH
// provided (non-nil pointer); env and headers are not merged here.
func mergeMCPServerUpdate(current *config.MCPServerConfig, req gen.McpServerUpdate) {
	if req.Enabled != nil {
		current.Enabled = *req.Enabled
	}
	if req.Command != nil {
		current.Command = *req.Command
	}
	if req.Url != nil {
		current.URL = *req.Url
	}
	if req.Args != nil {
		current.Args = *req.Args
	}
	if req.EnvFile != nil {
		current.EnvFile = *req.EnvFile
	}
}

// coverNewMCPServiceJSON writes the global key mcp_<server>_* = ask for a
// newly added service when no global key covers it (Skills & Tools C-7,
// C-18), as add_mcp_server does. Covered means covered by the loaded
// global map or by the stored one; a broader operator rule such as
// mcp_*: deny writes nothing.
func coverNewMCPServiceJSON(m map[string]any, loaded map[string]string, server string) {
	sandbox, _ := m["sandbox"].(map[string]any)
	stored, _ := sandbox["tool_policies"].(map[string]any)
	storedValues := make(map[string]string, len(stored))
	for k, v := range stored {
		if s, ok := v.(string); ok {
			storedValues[k] = s
		}
	}
	plan := config.PlanMCPServiceCoverage(loaded, []string{server})
	storedPlan := config.PlanMCPServiceCoverage(storedValues, []string{server})
	for key, policy := range plan {
		if _, uncovered := storedPlan[key]; !uncovered {
			continue
		}
		if sandbox == nil {
			sandbox = map[string]any{}
			m["sandbox"] = sandbox
		}
		if stored == nil {
			stored = map[string]any{}
			sandbox["tool_policies"] = stored
		}
		stored[key] = policy
	}
}

// writeMCPConfigSaveFailure answers a failed config save of an MCP server
// add or patch: the program-folder refusal as 400 with its text (office
// preview spec §3.4 D9), anything else as 500 "could not save config".
func writeMCPConfigSaveFailure(w http.ResponseWriter, err error) {
	if writeRequestRefusal(w, err) {
		return
	}
	jsonServerFailure(w, http.StatusInternalServerError, "could not save config", err)
}
