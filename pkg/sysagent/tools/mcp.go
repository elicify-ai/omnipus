// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// mcpReconcileTimeout bounds how long add/remove_mcp_server wait for live MCP
// reconciliation (connect/disconnect + tool-registry sync) after a config
// write, matching the REST handlers' timeout for the same operation.
const mcpReconcileTimeout = 20 * time.Second

// mcpURLSchemeValid reports whether rawURL is acceptable for an sse/http MCP
// server endpoint. It mirrors the gateway's mcpURLSchemeValid
// (pkg/gateway/rest.go) and the SPA's isValidUrlScheme so the same contract is
// enforced regardless of whether the server is added via REST or this tool.
//
// Rules:
//   - https:// is always accepted.
//   - http:// is accepted only for loopback hosts (localhost, 127.x.x.x, ::1).
//   - Any other scheme is rejected.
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

// ---- system.mcp.add ----

type MCPAddTool struct {
	deps *Deps
	secretSelectionAudit
}

func NewMCPAddTool(d *Deps) *MCPAddTool      { return &MCPAddTool{deps: d} }
func (t *MCPAddTool) Name() string           { return "add_mcp_server" }
func (t *MCPAddTool) Scope() tools.ToolScope { return tools.ScopeCore }
func (t *MCPAddTool) Description() string {
	return "Create an MCP server or attach stored env_refs to an existing unchanged descriptor; plaintext secrets are refused. " +
		"For a new stdio server needing a secret, first create its descriptor without secrets using expected_revision=\"absent\". " +
		"Then call request_secret with purpose and exactly one recipient form: server + env_key. " +
		"Wait for the person to submit the secure web card. Submit stores a version; approved attachment selects it. " +
		"Read list_mcp_servers, confirm the current entry, then call add_mcp_server with name, its expected_revision and non-empty env_refs. " +
		"Each reference must have been stored for that exact server descriptor and environment variable; " +
		"a different recipient is refused, so request a new card for it. Attachment changes only the named references: " +
		"omit descriptor fields or supply exact matches; all other references, enable flags, assignments and policies stay unchanged. " +
		"A stale revision or attempted descriptor change is refused; re-read and obtain confirmation before retrying. " +
		"This is not a general server update or an in-place secret-value edit. The initial save is provisional when credentials are needed. " +
		"If a later setup or connection step fails after commit, report \"saved but not working\" with the reason, " +
		"not working or nothing saved. Connection status and tool count do not prove its tools can be called; " +
		"operator assignment and tool policy still apply. Creation enables MCP globally if it was off and no other server was enabled; attachment never does." +
		tools.GodModeSettingNote
}

func (t *MCPAddTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{
				"type":        "string",
				"description": "Server name. Create it without secrets before requesting a card with server=name and env_key; attachment targets that existing server.",
			},
			"transport": map[string]any{
				"type": "string", "enum": []string{"stdio", "sse", "http"},
				"description": "Creation defaults to stdio. For attachment, omit or match the saved transport exactly; omission preserves it. " +
					"Environment-secret cards require stdio.",
			},
			"command": map[string]any{
				"type":        "string",
				"description": "Required when creating a stdio server. For attachment, omit or match the saved command exactly. Never put secret values here.",
			},
			"args": map[string]any{
				"type": "array", "items": map[string]any{"type": "string"},
				"description": "Command arguments for creation. For attachment, omit or match the saved ordered arguments exactly. Never put secret values here.",
			},
			"url": map[string]any{
				"type": "string",
				"description": "Required when creating an sse/http server: https, or http only for loopback hosts (localhost, 127.x.x.x, ::1). " +
					"For attachment, omit or match the saved URL exactly. Never put secret values here.",
			},
			"env_refs": map[string]any{
				"type": "object", "additionalProperties": map[string]any{"type": "string"},
				"description": "Map environment-variable names to stored references, never plaintext env values. " +
					"For each key, first request_secret with purpose, server=name and env_key, then wait for the person's card Submit. " +
					"Each reference must match that exact descriptor and env_key; otherwise request a new card for that recipient. " +
					"Non-empty for attachment; omitted keys preserve existing references. This selects versions, not edits to their values.",
			},
			expectedRevisionParam: map[string]any{
				"type": "string",
				"description": "Revision from list_mcp_servers: \"absent\" for creation, the current confirmed revision for attaching env_refs " +
					"to an unchanged descriptor. A stale revision is refused: re-read and obtain confirmation for the revised change before retrying.",
			},
		},
		"required": []string{"name", expectedRevisionParam},
	}
}

// mcpAddToolExecute carries the shared state of Execute across its stages.
type mcpAddToolExecute struct {
	t                   *MCPAddTool
	ctx                 context.Context
	args                map[string]any
	name                string
	transport           string
	envRefs             map[string]string
	entry               config.MCPServerConfig
	attachment          bool
	unchanged           bool
	flippedGlobalEnable bool
	gatedGlobalDisabled bool
	// deferRefCheck makes boundEntry skip the credential-store reference
	// check; inside the config.json write it runs as a BeforeRename step.
	deferRefCheck bool
}

func (t *MCPAddTool) Execute(ctx context.Context, args map[string]any) (res *tools.ToolResult) {
	defer func() { res = finalizeChangeResult(t.Name(), res) }()
	if refusal := tools.ToolArgumentRefusal(t, args); refusal != nil {
		return refusal
	}
	mat := &mcpAddToolExecute{t: t, ctx: ctx, args: args}
	if r0, stop := mat.validateInput(); stop {
		return r0
	}
	expected, missing := expectedRevisionArg(args, "list_mcp_servers")
	if missing != nil {
		return missing
	}
	writeErr := t.deps.withSharedResourceWrite(sharedMCPServer, mat.name, expected, func(checkRevision func(*config.Config) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// A validated identical attachment has no publication or runtime side
		// effect. All other writes re-derive inside the config.json write.
		if err := mat.prepareEntry(t.deps.GetCfg()); err != nil {
			return err
		}
		if mat.unchanged {
			return nil
		}
		return mat.persistConfig(checkRevision)
	})
	if r, ok := revisionConflictResult(writeErr, "list_mcp_servers"); ok {
		return r
	}
	if r, ok := referenceSelectionRefusal(writeErr); ok {
		return r
	}
	if writeErr != nil {
		var inputErr *mcpSetupError
		if errors.As(writeErr, &inputErr) {
			return tools.ErrorResult(errorJSON(inputErr.code, inputErr.message, "Read list_mcp_servers before retrying"))
		}
		return tools.ErrorResult(errorJSON("SAVE_FAILED", writeErr.Error(), "Stored credential values were not changed"))
	}
	if !mat.unchanged {
		refs := make([]string, 0, len(mat.envRefs))
		for _, key := range sortedStringKeys(mat.envRefs) {
			refs = append(refs, mat.envRefs[key])
		}
		t.selected(ctx, t.Name(), mat.name, refs)
	}
	return mat.reconcileAndRespond()
}

// validateInput checks common input only. Creation defaults must never be
// applied until the live revision-locked entry is known to be absent.
func (mat *mcpAddToolExecute) validateInput() (*tools.ToolResult, bool) {
	mat.name, _ = mat.args["name"].(string)
	if mat.name == "" {
		return tools.ErrorResult(errorJSON("INVALID_INPUT", "name is required", "")), true
	}
	if err := validateID(mat.name); err != nil {
		return tools.ErrorResult(errorJSON("INVALID_INPUT", "invalid server name: "+err.Error(), "")), true
	}
	// Same rule as the gateway's validateEntityID, which the MCP server REST
	// routes (patch, delete, tools) apply to the name: a name with a control
	// character could be created here but never be managed there.
	if strings.IndexFunc(mat.name, unicode.IsControl) >= 0 {
		return tools.ErrorResult(errorJSON("INVALID_INPUT",
			"invalid server name: it must not contain control characters such as a line break or tab", "")), true
	}
	if raw, supplied := mat.args["env_refs"]; supplied {
		var err error
		mat.envRefs, err = readReferenceMap(raw)
		if err != nil {
			return tools.ErrorResult(errorJSON("INVALID_INPUT", err.Error(), "Use request_secret for the saved server")), true
		}
	}
	return nil, false
}

func (mat *mcpAddToolExecute) prepareEntry(cfg *config.Config) error {
	if cfg == nil {
		return &mcpSetupError{code: "SAVE_FAILED", message: "MCP configuration is unavailable"}
	}
	current, exists := cfg.Tools.MCP.Servers[mat.name]
	mat.attachment = exists
	var err error
	if exists {
		if len(mat.envRefs) == 0 {
			return &mcpSetupError{code: "ALREADY_EXISTS", message: "MCP server already exists; only a non-empty env_refs attachment is allowed"}
		}
		if err = mat.checkAttachmentDescriptor(current); err != nil {
			return err
		}
	} else if current, err = mat.createEntry(); err != nil {
		return err
	}
	entry, err := mat.boundEntry(current)
	if err != nil {
		return err
	}
	mat.entry, mat.transport = entry, mcpEffectiveTransport(entry)
	mat.unchanged = exists && maps.Equal(current.EnvRefs, entry.EnvRefs)
	mat.gatedGlobalDisabled = !cfg.Tools.MCP.Enabled
	return nil
}

// persistConfig is add_mcp_server's named operation (Skills & Tools C-19):
// on the document read inside the config.json lock it re-derives the entry
// from the decoded view, writes tools.mcp.servers.<name>, and on creation
// turns MCP on for a fresh install and covers the new service. The
// reference check reads the credential store and runs as a BeforeRename
// step.
func (mat *mcpAddToolExecute) persistConfig(checkRevision func(*config.Config) error) error {
	return mat.t.deps.WithConfigOperation(func(m map[string]any) error {
		if err := mat.ctx.Err(); err != nil {
			return err
		}
		view, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		if err = checkRevision(view); err != nil {
			return err
		}
		mat.deferRefCheck = true
		err = mat.prepareEntry(view)
		mat.deferRefCheck = false
		if err != nil {
			return err
		}
		if err := writeMCPServerEntry(m, mat.name, mat.entry); err != nil {
			return err
		}
		if mat.attachment {
			return nil
		}
		if view.Tools.MCP.Servers == nil {
			view.Tools.MCP.Servers = make(map[string]config.MCPServerConfig)
		}
		view.Tools.MCP.Servers[mat.name] = mat.entry
		mat.enableNewServerIfFresh(view)
		if mat.flippedGlobalEnable {
			mcp, err := docEnsureObject(m, "tools", "mcp")
			if err != nil {
				return err
			}
			mcp["enabled"] = true
		}
		return coverNewMCPService(m, view.Sandbox.ToolPolicies, mat.name)
	}, config.BeforeRename(func(map[string]any) error {
		return mat.checkEntryRefs(mat.entry)
	}))
}

// writeMCPServerEntry writes every member config.MCPServerConfig marshals
// on tools.mcp.servers.<name>, removes the members of that type that now
// marshal absent, and keeps members the type does not know (an old
// "deferred" member included); it creates the entry and its parents when
// absent (C-19 add_mcp_server).
func writeMCPServerEntry(m map[string]any, name string, entry config.MCPServerConfig) error {
	servers, err := docEnsureObject(m, "tools", "mcp", "servers")
	if err != nil {
		return err
	}
	encoded, err := toDocValue(entry)
	if err != nil {
		return fmt.Errorf("encode MCP server %q: %w", name, err)
	}
	next, _ := encoded.(map[string]any)
	stored, _ := servers[name].(map[string]any)
	if stored == nil {
		servers[name] = next
		return nil
	}
	for _, member := range jsonMemberNames(reflect.TypeOf(entry)) {
		if v, ok := next[member]; ok {
			stored[member] = v
		} else {
			delete(stored, member)
		}
	}
	return nil
}

// jsonMemberNames lists the JSON member names of struct type t.
func jsonMemberNames(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := jsonFieldName(f.Tag.Get("json"))
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out = append(out, name)
	}
	return out
}

// coverNewMCPService writes mcp_<server>_* = ask on the global map when no
// global key covers the new service yet (Skills & Tools C-7, C-18). Under a
// broader operator rule such as mcp_*: deny nothing is written. policies is
// the decoded view of the stored map.
func coverNewMCPService(m map[string]any, policies map[string]string, server string) error {
	plan := config.PlanMCPServiceCoverage(policies, []string{server})
	if len(plan) == 0 {
		return nil
	}
	stored, err := docEnsureObject(m, "sandbox", "tool_policies")
	if err != nil {
		return err
	}
	for key, policy := range plan {
		stored[key] = policy
	}
	return nil
}

// Only creation retains the existing fresh-install enable behavior. Attachment
// must preserve both the server's Enabled field and the global kill switch.
func (mat *mcpAddToolExecute) enableNewServerIfFresh(cfg *config.Config) {
	if cfg.Tools.MCP.Enabled {
		return
	}
	for name, server := range cfg.Tools.MCP.Servers {
		if name != mat.name && server.Enabled {
			return
		}
	}
	cfg.Tools.MCP.Enabled = true
	mat.flippedGlobalEnable, mat.gatedGlobalDisabled = true, false
}

// reconcileAndRespond reconciles the live server state and returns an honest connection result.
func (mat *mcpAddToolExecute) reconcileAndRespond() *tools.ToolResult {
	// Trigger live reconciliation so the server actually connects (and its
	// tools get registered into the per-agent and central registries) instead
	// of only being persisted to config.json. Nil in tests or when the
	// gateway hasn't wired live MCP reconciliation.
	var reconcileErr error
	reconcileAttempted := mat.t.deps.ReconcileMCP != nil && !mat.unchanged
	if reconcileAttempted {
		rctx, cancel := context.WithTimeout(mat.ctx, mcpReconcileTimeout)
		reconcileErr = mat.t.deps.ReconcileMCP(rctx)
		cancel()
		if reconcileErr != nil {
			slog.Warn("add_mcp_server: live MCP reconciliation failed", "server", mat.name, "error", reconcileErr)
		}
	}

	result := map[string]any{
		"name":           mat.name,
		"transport":      mat.transport,
		"enabled":        mat.entry.Enabled,
		"revision":       mcpServerRevision(mat.t.deps.GetCfg(), mat.name),
		"changed_fields": mat.changedFields(),
	}
	scope := "live connection: the server's status after reconciliation and the number of tools it registered"
	if mat.unchanged {
		scope = "existing live connection status read back; identical references were not changed or reconciled"
	}
	notTested := []string{"calling the server's tools", "tool policies (none are assigned yet)"}
	if mat.attachment {
		notTested[1] = "tool-policy assignments"
	}
	var note string
	var verdict changeOutcome
	if reconcileAttempted && reconcileErr != nil {
		// The saved configuration was not applied. A still-connected server is
		// the PREVIOUS connection, so its status cannot prove these changes
		// work; it is deliberately not read or reported here.
		note = fmt.Sprintf(
			"Server saved but live reconciliation failed: %s. The saved change was not applied; any existing connection is still the previous configuration.",
			reconcileErr)
		verdict = savedNotWorking("live reconciliation failed: "+reconcileErr.Error(), "", "the live connection")
	} else if mat.t.deps.MCPStatus != nil {
		status, toolCount, errMsg := mat.t.deps.MCPStatus(mat.name)
		result["status"] = status
		switch status {
		case "connected":
			result["tool_count"] = toolCount
			note = fmt.Sprintf(
				"Server connected; %d tool(s) registered and awaiting tool-policy assignment.", toolCount)
			if mat.attachment {
				note = fmt.Sprintf("Server connected; %d tool(s) registered. Existing tool assignments and policies are unchanged.", toolCount)
			}
			verdict = working(scope, notTested...)
		case "error":
			// The config write DID succeed — only the live connection failed.
			note = fmt.Sprintf(
				"Server saved but connection failed: %s. Fix the config and try again.", errMsg)
			verdict = savedNotWorking("connection failed: "+errMsg, scope, notTested...)
		default: // "disconnected"
			note = "Server saved but not currently connected " +
				"(server disabled, or live reconciliation is unavailable)."
			verdict = savedNotWorking("the server is not connected", scope, notTested...)
		}
	} else {
		// Live status readback is not wired (tests, or a partially wired
		// gateway): the connection was not checked.
		note = "Server added to config. It connects on the next agent-loop reload."
		verdict = savedNotWorking("not checked: live connection status is unavailable", "", "the live connection")
	}

	// Surface the global-kill-switch outcome honestly.
	switch {
	case mat.flippedGlobalEnable:
		note += " Global MCP enable was off — turned on."
		result["changed_fields"] = append(mat.changedFields(), "tools.mcp.enabled")
	case mat.gatedGlobalDisabled:
		note += " MCP is globally disabled — an operator must enable tools.mcp.enabled for this server to connect."
		if verdict.Outcome == outcomeWorking {
			verdict = savedNotWorking("MCP is globally disabled", scope, notTested...)
		}
	}
	if !mat.entry.Enabled {
		note += " The saved server remains disabled."
		verdict = savedNotWorking("the saved server is disabled", scope, notTested...)
	}
	if !mat.attachment && len(mat.envRefs) == 0 {
		if verdict.Outcome != outcomeWorking {
			verdict = savedNotWorking("server saved without credential references; credential setup is not finished if this server needs a secret. "+verdict.Reason,
				verdict.CheckScope, verdict.NotTested...)
		}
		note += " No credential references were provided; request a secret card if this server needs credentials, then approve reference attachment."
	}
	if mat.unchanged {
		if mat.t.deps.MCPStatus == nil {
			note = "References already match; nothing was changed. Live connection status was not checked."
		} else {
			note = "References already match; nothing was changed. " + note
		}
	}
	result["note"] = note

	return changeSuccess(result, verdict)
}

// changedFields lists only the durable parts this call actually wrote.
func (mat *mcpAddToolExecute) changedFields() []string {
	if mat.unchanged {
		return []string{}
	}
	if mat.attachment {
		return []string{"env_refs"}
	}
	fields := []string{"mcp_server_entry"}
	if len(mat.envRefs) > 0 {
		fields = append(fields, "env_refs")
	}
	return fields
}

// ---- system.mcp.remove ----

// errMCPServerNotFound: the server to remove is not in config.json.
var errMCPServerNotFound = errors.New("mcp server not found")

type MCPRemoveTool struct{ deps *Deps }

func NewMCPRemoveTool(d *Deps) *MCPRemoveTool   { return &MCPRemoveTool{deps: d} }
func (t *MCPRemoveTool) Name() string           { return "remove_mcp_server" }
func (t *MCPRemoveTool) Scope() tools.ToolScope { return tools.ScopeCore }
func (t *MCPRemoveTool) Description() string {
	return "Remove an MCP server from the configuration (tools.mcp.servers) and persist the change. " +
		"expected_revision is the server's revision from list_mcp_servers; the removal is refused if the server changed since.\n" +
		"Parameters: name (required), confirm (bool, must be true), expected_revision (required)." +
		tools.GodModeSettingNote
}

func (t *MCPRemoveTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":    map[string]any{"type": "string"},
			"confirm": map[string]any{"type": "boolean"},
			expectedRevisionParam: map[string]any{
				"type":        "string",
				"description": "The server's revision from list_mcp_servers.",
			},
		},
		"required": []string{"name", "confirm", expectedRevisionParam},
	}
}

func (t *MCPRemoveTool) Execute(ctx context.Context, args map[string]any) (res *tools.ToolResult) {
	defer func() { res = finalizeChangeResult(t.Name(), res) }()
	name, _ := args["name"].(string)
	confirm, _ := args["confirm"].(bool)
	if name == "" {
		return tools.ErrorResult(errorJSON("INVALID_INPUT", "name is required", ""))
	}
	if err := validateID(name); err != nil {
		return tools.ErrorResult(errorJSON("INVALID_INPUT", "invalid server name: "+err.Error(), ""))
	}
	if !confirm {
		return tools.ErrorResult(errorJSON("CONFIRMATION_REQUIRED",
			"confirm must be true to remove an MCP server", ""))
	}
	expected, missing := expectedRevisionArg(args, "list_mcp_servers")
	if missing != nil {
		return missing
	}

	// removed is the outgoing entry. Its stored secrets are cleaned up AFTER
	// the config write succeeds — deleting the credential entries before the config
	// write is confirmed would risk destroying secrets for a removal that
	// then fails to persist.
	agents, removed, err := t.removeServer(name, expected)
	cleanup := t.cleanup(name)
	changedFields := []string{"mcp_server_entry"}
	if errors.Is(err, errMCPServerNotFound) && cleanup.Unfinished() {
		// An earlier removal is saved: finish what it left.
		err, changedFields = nil, []string{}
	}
	if err != nil {
		if r, ok := revisionConflictResult(err, "list_mcp_servers"); ok {
			return r
		}
		if errors.Is(err, errMCPServerNotFound) {
			return tools.ErrorResult(errorJSON("MCP_SERVER_NOT_FOUND",
				fmt.Sprintf("No MCP server named %q", name),
				"Use list_mcp_servers to see configured servers"))
		}
		return tools.ErrorResult(errorJSON("SAVE_FAILED", err.Error(), ""))
	}
	disconnectErr := mcp.CancelRetries(t.deps.Home, name)

	secretsLeft := deleteSecrets(cleanup, name, removed)

	// Trigger live reconciliation so the server is actually disconnected (and
	// its tools evicted from the per-agent and central registries) instead of
	// only being dropped from config.json. Nil in tests or when the gateway
	// hasn't wired live MCP reconciliation.
	const scope = "live disconnect: reconciliation after the config removal"
	note := "Server removed from config. Its tools are unregistered on the next agent-loop reload."
	verdict := savedNotWorking("not checked: live reconciliation is unavailable", "", "the live disconnect")
	if t.deps.ReconcileMCP != nil {
		// The agent's turn may have been stopped: disconnect it all the same.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpReconcileTimeout)
		disconnectErr = errors.Join(disconnectErr, t.deps.ReconcileMCP(rctx))
		cancel()
		note = "Server disconnected and removed."
		verdict = working(scope)
	}
	if err := cleanup.Disconnected(disconnectErr); err != nil {
		// The config removal DID succeed — only the live disconnect is in
		// doubt. Do not claim "disconnected and removed" when reconcile
		// itself errored or a running test did not end; that would assert a
		// live-side outcome we did not actually observe.
		slog.Warn("remove_mcp_server: live disconnect not confirmed", "server", name, "error", err)
		note = fmt.Sprintf("Removed from config; live disconnect may not have completed: %s", err)
		verdict = savedNotWorking("live disconnect not confirmed: "+err.Error(), scope)
	}

	// After the reconcile, so that the server no longer writes there.
	cacheCtx, cancelCache := context.WithTimeout(context.WithoutCancel(ctx), mcpReconcileTimeout)
	cacheErr := cleanup.DeleteDownloads(cacheCtx)
	cancelCache()

	result := map[string]any{
		"name":           name,
		"removed":        true,
		"note":           note,
		"revision":       revisionAbsent,
		"changed_fields": changedFields,
	}
	if msg := t.reloadAgents(ctx, agents); msg != "" {
		slog.Error("remove_mcp_server: agents not refreshed", "server", name, "agent_ids", agents, "error", msg)
		note += " The agents that used it could not be refreshed: " + msg
		result["note"] = note
		verdict = savedNotWorking("the agents that used the server could not be refreshed: "+msg, scope)
	}
	if len(secretsLeft) > 0 {
		kinds := strings.Join(secretsLeft, " and ")
		result["cred_cleanup_warning"] = "the server was removed but one or more of its stored " + kinds +
			" credentials could not be deleted and may remain orphaned in the credential store. " + mcpRemoveAgainText
		missing := make([]string, 0, len(secretsLeft))
		for _, kind := range secretsLeft {
			missing = append(missing, kind+" credential deletion")
		}
		verdict = partlySaved("the server was removed but some of its stored "+kinds+" credentials could not be deleted",
			verdict.CheckScope, missing, verdict.NotTested...)
	}
	if cacheErr != nil {
		slog.Warn("remove_mcp_server: failed to delete the server's cache folder", "server", name, "error", cacheErr)
		result["cache_cleanup_warning"] = "the server was removed but its cache folder could not be deleted: " + cacheErr.Error() +
			". " + mcpRemoveAgainText
		reason := "the server was removed but its download folder could not be deleted"
		if verdict.Reason != "" {
			reason = verdict.Reason + "; " + reason
		}
		verdict = partlySaved(reason, verdict.CheckScope, append(verdict.MissingParts, "download folder deletion"), verdict.NotTested...)
	}
	return changeSuccess(result, verdict)
}

// removeServer takes the server entry, its global permission entries and the
// agents' assignments and permission entries for it out in one save. It
// returns the agents it changed and the removed entry.
func (t *MCPRemoveTool) removeServer(name, expected string) (agents []string, removed config.MCPServerConfig, err error) {
	home, err := resolveOmnipusHome(t.deps.Home)
	if err != nil {
		return nil, removed, err
	}
	err = t.deps.withSharedResourceWrite(sharedMCPServer, name, expected, func(checkRevision func(*config.Config) error) error {
		var removeErr error
		agents, removeErr = agentstore.RemoveMCPServers(home, t.deps.ConfigPath, []string{name}, func() error {
			return t.deps.WithConfigOperation(func(m map[string]any) error {
				var opErr error
				removed, opErr = deleteServerEntry(m, name, checkRevision)
				return opErr
			})
		})
		return removeErr
	})
	return agents, removed, err
}

// deleteServerEntry is the C-19 remove_mcp_server change: it deletes
// tools.mcp.servers.<name>, a servers object left empty, and the global
// permission entries that name only this server from the document read
// inside the lock.
func deleteServerEntry(m map[string]any, name string, checkRevision func(*config.Config) error) (config.MCPServerConfig, error) {
	view, err := config.DecodeDocument(m)
	if err != nil {
		return config.MCPServerConfig{}, err
	}
	if err = checkRevision(view); err != nil {
		return config.MCPServerConfig{}, err
	}
	existing, exists := view.Tools.MCP.Servers[name]
	servers, err := docObject(m, "tools", "mcp", "servers")
	if err != nil {
		return config.MCPServerConfig{}, err
	}
	if _, stored := servers[name]; !exists || !stored {
		return config.MCPServerConfig{}, errMCPServerNotFound
	}
	delete(servers, name)
	if len(servers) == 0 {
		mcp, _ := docObject(m, "tools", "mcp")
		delete(mcp, "servers")
	}
	return existing, config.StripMCPServerPolicyKeys(m, name)
}

// mcpRemoveAgainText tells the agent how to finish an unfinished clean-up.
const mcpRemoveAgainText = `To try the clean-up again, repeat remove_mcp_server with expected_revision "absent".`

// cleanup is the clean-up of the removed server name.
func (t *MCPRemoveTool) cleanup(name string) mcp.RemovalCleanup {
	return mcp.RemovalCleanup{
		DataFolder: t.deps.Home, ConfigPath: t.deps.ConfigPath, Name: name,
		LockSettings: t.deps.LockConfigWrites,
		DeleteSecret: func(ref string) error {
			if t.deps.CredStore == nil {
				return errors.New("the credential store is unavailable")
			}
			return t.deps.CredStore.Delete(ref)
		},
		Exists: func() bool {
			_, again := t.deps.GetCfg().Tools.MCP.Servers[name]
			return again
		},
	}
}

// deleteSecrets deletes the stored secrets of a server that was removed and
// names the kinds, "env" and "header", of which one could not be deleted.
// That does not undo the removal.
func deleteSecrets(cleanup mcp.RemovalCleanup, name string, removed config.MCPServerConfig) (left []string) {
	refs := make(map[string]string)
	for _, ref := range removed.EnvRefs {
		refs[ref] = "env"
	}
	for _, ref := range removed.HeaderRefs {
		refs[ref] = "header"
	}
	secretsLeft, err := cleanup.DeleteSecrets(refs)
	if err != nil {
		slog.Warn("remove_mcp_server: stored credentials not deleted", "server", name, "count", len(secretsLeft), "error", err)
	}
	left = slices.Collect(maps.Values(secretsLeft))
	slices.Sort(left)
	return slices.Compact(left)
}

// reloadAgents makes the running agents ids use their stored records again,
// as set_agent_permissions does. It returns why that failed, "" when it did
// not.
func (t *MCPRemoveTool) reloadAgents(ctx context.Context, ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	home, err := resolveOmnipusHome(t.deps.Home)
	if err != nil {
		return err.Error()
	}
	store := agentstore.New(home)
	var failed []string
	for _, id := range ids {
		if err := applyStoredPermissionsLive(ctx, t.deps, store, id); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		if activation, msg := publishAgentActivation(t.deps, id); activation == agentstore.ActivationFailed {
			failed = append(failed, msg)
		}
	}
	return strings.Join(failed, "; ")
}

// ---- system.mcp.list ----

type MCPListTool struct{ deps *Deps }

func NewMCPListTool(d *Deps) *MCPListTool     { return &MCPListTool{deps: d} }
func (t *MCPListTool) Name() string           { return "list_mcp_servers" }
func (t *MCPListTool) Scope() tools.ToolScope { return tools.ScopeCore }
func (t *MCPListTool) Description() string {
	return "List all MCP servers configured in tools.mcp.servers with their transport, enabled state, and live connection status " +
		"(connected/error/disconnected, from the same live readback add_mcp_server uses). Environment variables are never returned — " +
		"they may hold credential-store references or, for servers configured before that mechanism existed, real secrets. " +
		"No parameters required."
}

func (t *MCPListTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"name": map[string]any{
			"type": "string",
			"description": "Optional exact server name. A configured server is returned alone; one that is not " +
				"configured comes back as {name, revision: \"absent\"} (FR-088).",
		},
	}}
}

func (t *MCPListTool) Execute(_ context.Context, args map[string]any) *tools.ToolResult {
	only, _ := args["name"].(string)
	only = strings.TrimSpace(only)
	cfg := t.deps.GetCfg()
	type serverInfo struct {
		Name      string `json:"name"`
		Transport string `json:"transport"`
		Enabled   bool   `json:"enabled"`
		Command   string `json:"command,omitempty"`
		URL       string `json:"url,omitempty"`
		// Status is live connection state (connected/error/disconnected),
		// sourced the same way add_mcp_server's readback is, so a
		// caller can tell "configured" apart from "actually connected".
		// Omitted (empty) when deps.MCPStatus is not wired (tests, or a
		// gateway that hasn't wired live MCP status).
		Status string `json:"status,omitempty"`
		// Revision is the FR-088 token remove_mcp_server's expected_revision
		// must carry (secret-free: names, transport, command/args or URL,
		// enabled state and credential reference names only).
		Revision string `json:"revision"`
	}
	servers := make([]serverInfo, 0, len(cfg.Tools.MCP.Servers))
	for name, srv := range cfg.Tools.MCP.Servers {
		if only != "" && name != only {
			continue
		}
		// Default inference matches the MCP manager: stdio if a command is
		// set, sse if a url is set.
		transport := mcpEffectiveTransport(srv)
		info := serverInfo{
			Name:      name,
			Transport: transport,
			Enabled:   srv.Enabled,
			Command:   srv.Command,
			URL:       srv.URL,
			Revision:  mcpServerRevision(cfg, name),
		}
		if t.deps.MCPStatus != nil {
			status, _, _ := t.deps.MCPStatus(name)
			info.Status = status
		}
		servers = append(servers, info)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	if only != "" && len(servers) == 0 {
		// FR-088: a named server that is not configured has the token "absent".
		return tools.NewToolResult(successJSON(map[string]any{
			"servers": []map[string]any{{"name": only, "revision": revisionAbsent}},
		}))
	}
	return tools.NewToolResult(successJSON(map[string]any{"servers": servers}))
}
