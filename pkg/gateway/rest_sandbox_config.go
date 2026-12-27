// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	providercommon "github.com/elicify-ai/omnipus/pkg/providers/common"
	sandboxpkg "github.com/elicify-ai/omnipus/pkg/sandbox"
)

// SandboxConfigUpdate request body is defined in
// contracts/components/schemas/SandboxConfigUpdate.yaml and generated into
// pkg/api/generated/. Use gen.SandboxConfigUpdate directly in putSandboxConfig.

// SandboxConfigUpdate.Ssrf (nested) is inlined in the generated type;
// see contracts/components/schemas/SandboxConfigUpdate.yaml.

// validFilesystemModels is the canonical set accepted for filesystem_model.
// ADR-062 defines exactly two; anything else is a caller error, not a value to
// coerce into a default.
var validFilesystemModels = map[string]bool{"confined": true, "open": true}

// validSandboxModes is the canonical set accepted by putSandboxConfig.
var validSandboxModes = map[string]bool{
	"off":        true,
	"permissive": true,
	"enforce":    true,
}

// HandleSandboxConfig handles GET/PUT /api/v1/security/sandbox-config.
//
// GET returns the full sandbox config. See pkg/gateway/rest_sandbox_config_test.go
// for the exact response and request shapes.
//
// PUT accepts a partial body — any subset of
// {mode, allow_network_outbound, allowed_paths, ssrf_enabled,
// ssrf_allow_internal, ssrf.allow_internal, auto_approve}. On validation
// success each changed field is persisted atomically via safeUpdateConfigJSON.
// mode and allowed_paths are restart-gated (requires_restart=true).
// ssrf.allow_internal and auto_approve are hot-reload (requires_restart=false).
// auto_approve is ADR-092 D1's global Auto-approve default — this handler is
// its routing target specifically because it already gates every write
// behind requireReAuth (see authenticateAndDecode below).
//
// Gated by adminWrap (withAuth → RequireNotBypass); dev_mode_bypass returns 503.
func (a *restAPI) HandleSandboxConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.getSandboxConfig(w, r)
	case http.MethodPut:
		a.putSandboxConfig(w, r)
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *restAPI) getSandboxConfig(w http.ResponseWriter, r *http.Request) {
	if a.agentLoop == nil {
		jsonErr(w, http.StatusServiceUnavailable, "sandbox: agent loop not initialized")
		return
	}
	cfg := a.agentLoop.GetConfig()

	// Coerce nil slices to empty slices — never null (Ava-chat bug class).
	allowedPaths := append([]string(nil), cfg.Sandbox.AllowedPaths...)
	if allowedPaths == nil {
		allowedPaths = []string{}
	}
	allowInternal := append([]string(nil), cfg.Sandbox.SSRF.AllowInternal...)
	if allowInternal == nil {
		allowInternal = []string{}
	}

	// applied_mode reflects what the gateway is ACTUALLY running with. It
	// differs from mode when the operator saved a change but hasn't restarted.
	applied := ""
	if a.sandboxResult != nil {
		applied = string(a.sandboxResult.ApplyState.Mode)
	}

	// Collect scalar values into pointers for the generated type.
	resolvedMode := gen.SandboxConfigMode(a.shownSandboxMode(cfg))
	allowNetOut := cfg.Sandbox.AllowNetworkOutbound
	ssrfEnabled := cfg.Sandbox.SSRF.Enabled

	// O14 god-mode state for the UI. enabled is reported false when god mode is
	// unavailable (the switch is inert), so the UI never shows "on" for a setting
	// that has no effect.
	godModeAvail := a.godModeAvailable()
	godModeOn := godModeAvail && cfg.Sandbox.GodMode

	// ADR-068 §6: the in-process bash path guard, reported separately from the
	// kernel sandbox (mode) because they are different boundaries and the UI
	// must not merge them — conflating the two is UAT defect 002 itself.
	//
	// Report the RESOLVED value (Agents.Defaults.RestrictToWorkspace), not the
	// raw tri-state pointer: applyWorkspacePathGuard has already settled the
	// env > key > default precedence there, so this is the value actually in
	// force. Reading the pointer would show nil (=> nothing) on a fresh install
	// whose effective setting is true.
	workspacePathGuard := cfg.Agents.Defaults.RestrictToWorkspace
	// When the env hatch is set it outranks any saved value, so a write from
	// the UI would persist and change nothing until restart. Say so rather than
	// offering a control that silently does nothing.
	workspaceGuardEnvLocked := config.WorkspacePathGuardEnvLocked()

	// Return both the flat-field shape and the nested ssrf object.
	// The flat fields are the canonical wire format; the nested ssrf block is
	// included for backward-compatible clients. Both are safe to include — JSON
	// consumers pick what they need.
	// Report the CONFIGURED model, resolved through the same parser the boot
	// path uses (ParseFilesystemModel with the confined default), so the value
	// shown is the one that would take effect — not a raw string that may be
	// empty or misspelled in config.json.
	fsModel, _ := sandboxpkg.ParseFilesystemModel(
		cfg.Sandbox.FilesystemModel, sandboxpkg.FilesystemModelConfined)
	resolvedFsModel := gen.SandboxConfigFilesystemModel(fsModel)

	// ADR-092 D1: the global default for Auto-approve. Read directly, no
	// resolution step — unlike GodMode there is no availability gate on this
	// value, it is a plain operator setting.
	autoApprove := cfg.Sandbox.AutoApprove

	jsonOK(w, gen.SandboxConfig{
		Mode:                 &resolvedMode,
		FilesystemModel:      &resolvedFsModel,
		AllowNetworkOutbound: &allowNetOut,
		AllowedPaths:         &allowedPaths,
		SsrfEnabled:          &ssrfEnabled,
		SsrfAllowInternal:    &allowInternal,
		AppliedMode:          &applied,
		AutoApprove:          &autoApprove,
		GodMode:              &godModeOn,
		GodModeAvailable:     &godModeAvail,

		WorkspacePathGuard:            &workspacePathGuard,
		WorkspacePathGuardEnvOverride: &workspaceGuardEnvLocked,
		// Nested ssrf object for backward-compatible clients.
		Ssrf: &struct {
			AllowInternal *[]string `json:"allow_internal,omitempty"`
			Enabled       *bool     `json:"enabled,omitempty"`
		}{
			Enabled:       &ssrfEnabled,
			AllowInternal: &allowInternal,
		},
	})
}

// restAPIPutSandboxConfig carries the shared state of putSandboxConfig across its stages.
type restAPIPutSandboxConfig struct {
	a                           *restAPI
	w                           http.ResponseWriter
	r                           *http.Request
	body                        gen.SandboxConfigUpdate
	changedMode                 bool
	changedAllowNetworkOutbound bool
	changedAllowedPaths         bool
	changedSSRFEnabled          bool
	resolvedAllowInternal       *[]string
	changedAllowInternal        bool
	changedFilesystemModel      bool
	changedWorkspacePathGuard   bool
	changedAutoApprove          bool
	ssrfWarnings                []string
}

func (a *restAPI) putSandboxConfig(w http.ResponseWriter, r *http.Request) {
	ps := &restAPIPutSandboxConfig{a: a, w: w, r: r}

	if ps.authenticateAndDecode() {
		return
	}

	if ps.resolveAndValidate() {
		return
	}

	// Capture old values for auditing inside the safeUpdateConfigJSON callback
	// so the snapshot is taken atomically with the write. Reading before the
	// lock can yield a stale value when two writers race.
	var (
		oldMode          string
		oldAllowedPaths  []string
		oldAllowInternal []string
		// Defaults to true so an audit entry for the first-ever write records
		// the value that was actually in force (the fail-closed default), not
		// Go's zero value, which would read as "it was off" when it was on.
		oldWorkspacePathGuard = true
		// Defaults to true — the fresh-install seed (pkg/config/defaults.go)
		// — for the identical reason: a config.json predating this key has
		// no "auto_approve" entry, but its EFFECTIVE value is the seeded
		// true, not Go's false zero value.
		oldAutoApprove = true
	)

	var written []configKeyPath
	_, writeErr := ps.a.safeUpdateConfigJSONRecorded(applyFailedSourceRefresh, func(m map[string]any) error {
		before, err := deepCopyJSONMap(m)
		if err != nil {
			return err
		}
		sandbox := ensureMap(m, "sandbox")

		// Snapshot old values from the just-read map so the audit diff is
		// consistent with the actual atomic state, not a pre-lock race copy.
		if ps.changedMode {
			if s, ok := sandbox["mode"].(string); ok {
				oldMode = s
			}
			sandbox["mode"] = string(*ps.body.Mode)
			// Strip any stale legacy "enabled" bool from older configs so
			// the on-disk shape matches the current schema.
			delete(sandbox, "enabled")
		}
		if ps.changedFilesystemModel {
			// Restart-gated for the same reason as mode: the kernel profile was
			// built from this value at boot and is not rebuilt in place, so
			// applying it live would leave config and enforcement disagreeing —
			// the precise condition the restart gate exists to prevent.
			sandbox["filesystem_model"] = string(*ps.body.FilesystemModel)
		}
		if ps.changedAllowNetworkOutbound {
			sandbox["allow_network_outbound"] = *ps.body.AllowNetworkOutbound
		}
		if ps.changedAllowedPaths {
			if raw, ok := sandbox["allowed_paths"].([]any); ok {
				for _, v := range raw {
					if s, ok := v.(string); ok {
						oldAllowedPaths = append(oldAllowedPaths, s)
					}
				}
			}
			sandbox["allowed_paths"] = toAnySlice(*ps.body.AllowedPaths)
		}
		if ps.changedSSRFEnabled || ps.changedAllowInternal {
			ssrf := ensureMap(m, "sandbox", "ssrf")
			if ps.changedSSRFEnabled {
				ssrf["enabled"] = *ps.body.SsrfEnabled
			}
			if ps.changedAllowInternal {
				if raw, ok := ssrf["allow_internal"].([]any); ok {
					for _, v := range raw {
						if s, ok := v.(string); ok {
							oldAllowInternal = append(oldAllowInternal, s)
						}
					}
				}
				ssrf["allow_internal"] = toAnySlice(*ps.resolvedAllowInternal)
			}
		}
		if ps.changedAutoApprove {
			// Hot-reload, like ssrf.allow_internal — no restart flag.
			if prev, ok := sandbox["auto_approve"].(bool); ok {
				oldAutoApprove = prev
			}
			sandbox["auto_approve"] = *ps.body.AutoApprove
		}
		// ADR-068 §6. Restart-gated: applyWorkspacePathGuard resolves this into
		// AgentDefaults.RestrictToWorkspace at boot, and the guard reads that
		// resolved value, so a running gateway keeps its current setting until
		// restarted. Persisted as an explicit bool, never removed on false —
		// the tri-state nil means "unset, use the default", which is NOT the
		// same as an operator deliberately choosing false.
		if ps.changedWorkspacePathGuard {
			if prev, ok := sandbox["workspace_path_guard"].(bool); ok {
				oldWorkspacePathGuard = prev
			}
			sandbox["workspace_path_guard"] = *ps.body.WorkspacePathGuard
		}
		written = changedConfigKeys(before, m)
		return nil
	}, func() []configKeyPath { return written })
	var refreshErr *configRefreshError
	if writeErr != nil && !errors.As(writeErr, &refreshErr) {
		writeSandboxSaveError(ps.w, writeErr)
		return
	}

	// FR-053 invalidation fires inside safeUpdateConfigJSON above.
	// Audit each changed field. Errors are logged, never surface to the
	// caller — the mutation has already been persisted atomically.
	if ps.a.agentLoop != nil {
		if auditLogger := ps.a.agentLoop.AuditLogger(); auditLogger != nil {
			if ps.changedMode {
				if err := audit.EmitSecuritySettingChange(
					ps.r.Context(), auditLogger,
					"sandbox.mode",
					oldMode, string(*ps.body.Mode),
				); err != nil {
					slog.Error("rest: audit emit sandbox.mode change", "error", err)
				}
			}
			if ps.changedAllowedPaths {
				if err := audit.EmitSecuritySettingChange(
					ps.r.Context(), auditLogger,
					"sandbox.allowed_paths",
					oldAllowedPaths, *ps.body.AllowedPaths,
				); err != nil {
					slog.Error("rest: audit emit allowed_paths change", "error", err)
				}
			}
			if ps.changedAllowInternal {
				if err := audit.EmitSecuritySettingChange(
					ps.r.Context(), auditLogger,
					"sandbox.ssrf.allow_internal",
					oldAllowInternal, *ps.resolvedAllowInternal,
				); err != nil {
					slog.Error("rest: audit emit ssrf.allow_internal change", "error", err)
				}
			}
			if ps.changedAutoApprove {
				if err := audit.EmitSecuritySettingChange(
					ps.r.Context(), auditLogger,
					"sandbox.auto_approve",
					oldAutoApprove, *ps.body.AutoApprove,
				); err != nil {
					slog.Error("rest: audit emit auto_approve change", "error", err)
				}
				// ADR-092 FR-032(a): the typed mode-change event, alongside
				// the generic security-setting diff above.
				audit.EmitShellModeChange(ps.r.Context(), auditLogger, audit.DecisionAllow,
					shellModeName(*ps.body.AutoApprove), "global", audit.ShellModeActorOperator,
					"", "", "sandbox.auto_approve")
			}
			if ps.changedWorkspacePathGuard {
				if err := audit.EmitSecuritySettingChange(
					ps.r.Context(), auditLogger,
					"sandbox.workspace_path_guard",
					oldWorkspacePathGuard, *ps.body.WorkspacePathGuard,
				); err != nil {
					slog.Error("rest: audit emit workspace_path_guard change", "error", err)
				}
			}
		}
	}

	ps.logWildcardEntries()
	ps.finish(writeErr, written)
}

// logWildcardEntries logs each wildcard SSRF entry (0.0.0.0/0, ::/0) of the
// request. They validate successfully but effectively disable internal-block
// protection; the actor username lets a security review catch the divergence.
func (ps *restAPIPutSandboxConfig) logWildcardEntries() {
	if len(ps.ssrfWarnings) == 0 {
		return
	}
	actor := actorUsername(ps.r)
	for _, warn := range ps.ssrfWarnings {
		slog.Warn("ssrf: wildcard allow_internal accepted",
			"event", "ssrf_wildcard_accepted",
			"entry", warn,
			"actor", actor)
	}
}

// finish answers a save that reached the file. A non-nil refreshErr means the
// running settings are still the previous ones; the changed keys were recorded
// as apply_failed inside the write lock.
func (ps *restAPIPutSandboxConfig) finish(refreshErr error, written []configKeyPath) {
	if refreshErr != nil {
		logsafeError("rest: sandbox config saved but not refreshed", "cause", configWriteFailureKind(refreshErr))
		writeSavedNotRefreshed(ps.w, savedNotRefreshedText, written)
		return
	}
	ps.respond()
}

// authenticateAndDecode authenticates the caller and decodes the bounded sandbox configuration request.
func (ps *restAPIPutSandboxConfig) authenticateAndDecode() bool {
	// Re-auth gate (Spec-6 FR-12.2): a sandbox-config mutation is a sensitive
	// HTTP-layer security change and requires the single-use re-auth consent
	// token — the same gate the Integrations PUT enforces. RequireNotBypass
	// (already in adminWrap) is a 503 dev-mode guard, NOT this consent check; the
	// two are layered. The user is guaranteed in context here (admin-wrapped).
	user, ok := ps.r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if !ok || user == nil {
		jsonErr(ps.w, http.StatusUnauthorized, "not authenticated")
		return true
	}
	if !ps.a.requireReAuth(ps.w, ps.r, user.Username) {
		return true
	}

	ps.r.Body = http.MaxBytesReader(ps.w, ps.r.Body, 1<<20)

	validateEnabled := ps.a.agentLoop.GetConfig().Gateway.ValidateInbound
	return !decodeAndValidate(ps.w, ps.r, "SandboxConfigUpdate", &ps.body, validateEnabled)
}

// resolveAndValidate resolves the requested fields and validates the complete change before persistence.
func (ps *restAPIPutSandboxConfig) resolveAndValidate() bool {
	// Resolve which fields are being updated. Flat ssrf_allow_internal takes
	// precedence over nested ssrf.allow_internal when both are present.
	ps.changedMode = ps.body.Mode != nil
	ps.changedAllowNetworkOutbound = ps.body.AllowNetworkOutbound != nil
	ps.changedAllowedPaths = ps.body.AllowedPaths != nil
	ps.changedSSRFEnabled = ps.body.SsrfEnabled != nil

	// Resolve allow_internal source: flat field takes precedence over nested.

	if ps.body.SsrfAllowInternal != nil {
		ps.resolvedAllowInternal = ps.body.SsrfAllowInternal
	} else if ps.body.Ssrf != nil && ps.body.Ssrf.AllowInternal != nil {
		ps.resolvedAllowInternal = ps.body.Ssrf.AllowInternal
	}
	ps.changedAllowInternal = ps.resolvedAllowInternal != nil
	// Hosted edition: the SSRF allow list is also the provider endpoint
	// guard's exemption list (providercommon.SetEndpointAllowlist), and
	// platform mode has no password step-up on this route, so the tenant may
	// resend the current list (the settings screen does with every paths
	// save) but never change it. The hosting service seeds it in config.json.
	if ps.changedAllowInternal && providercommon.EndpointGuardActive() &&
		!sameEntrySet(ps.a.agentLoop.GetConfig().Sandbox.SSRF.AllowInternal, *ps.resolvedAllowInternal) {
		jsonErrField(ps.w, http.StatusForbidden, sandboxAllowInternalManagedMsg, "ssrf.allow_internal")
		return true
	}
	ps.changedFilesystemModel = ps.body.FilesystemModel != nil
	ps.changedWorkspacePathGuard = ps.body.WorkspacePathGuard != nil
	// ADR-092 D1/FR-045: routing the global Auto-approve default write
	// through THIS handler (rather than a bespoke endpoint) is the whole
	// point — it inherits authenticateAndDecode's requireReAuth step-up for
	// free, the same password gate God Mode and credential writes use.
	ps.changedAutoApprove = ps.body.AutoApprove != nil

	if !ps.changedMode && !ps.changedAllowNetworkOutbound && !ps.changedAllowedPaths &&
		!ps.changedSSRFEnabled && !ps.changedAllowInternal &&
		!ps.changedFilesystemModel && !ps.changedWorkspacePathGuard && !ps.changedAutoApprove {
		jsonErr(
			ps.w,
			http.StatusBadRequest,
			"at least one field required — expected mode, filesystem_model, allowed_paths, ssrf.allow_internal, auto_approve, or workspace_path_guard",
		)
		return true
	}

	// Validate mode value before any disk writes.
	if ps.changedMode {
		if !validSandboxModes[string(*ps.body.Mode)] {
			jsonErr(ps.w, http.StatusBadRequest, `invalid sandbox mode — must be one of "off", "permissive", "enforce"`)
			return true
		}
	}

	if ps.changedFilesystemModel {
		if !validFilesystemModels[string(*ps.body.FilesystemModel)] {
			jsonErr(ps.w, http.StatusBadRequest,
				`invalid filesystem_model — must be "confined" or "open"`)
			return true
		}
	}

	// Strict validation — one bad entry fails the whole PUT, nothing persists.
	if ps.changedAllowedPaths {
		if err := validateAllowedPaths(*ps.body.AllowedPaths); err != nil {
			jsonErr(ps.w, http.StatusBadRequest, err.Error())
			return true
		}
	}

	if ps.changedAllowInternal {
		warnings, err := validateSSRFAllowInternal(*ps.resolvedAllowInternal)
		if err != nil {
			jsonErr(ps.w, http.StatusBadRequest, err.Error())
			return true
		}
		ps.ssrfWarnings = warnings
	}
	return false
}

// respond returns the saved configuration and whether the changes require a restart.
func (ps *restAPIPutSandboxConfig) respond() {
	// mode, allowed_paths, workspace_path_guard and filesystem_model are
	// restart-gated (each is consumed at boot or agent-wiring time).
	// ssrf.allow_internal and auto_approve are in use as soon as the save has
	// published the new configuration.
	// S-15 F8: a restart-gated value saved back to the one running needs no
	// restart, so only keys that still differ from the running gateway count.
	var gatedKeys []config.ConfigKey
	if ps.changedMode {
		gatedKeys = append(gatedKeys, config.SandboxModeKey)
	}
	if ps.changedAllowedPaths {
		gatedKeys = append(gatedKeys, config.SandboxAllowedPaths)
	}
	if ps.changedWorkspacePathGuard {
		gatedKeys = append(gatedKeys, config.SandboxWorkspacePathGuard)
	}
	if ps.changedFilesystemModel {
		gatedKeys = append(gatedKeys, config.SandboxFilesystemModel)
	}
	partialRestartRequired := ps.a.restartStillPending(gatedKeys...)

	// Return the updated config so the UI can cache-update without a follow-up GET.
	// Include both flat fields and nested ssrf object for backward-compatible clients.
	saved := true
	if ps.a.agentLoop != nil {
		updatedCfg := ps.a.agentLoop.GetConfig()
		updatedAllowedPaths := append([]string(nil), updatedCfg.Sandbox.AllowedPaths...)
		if updatedAllowedPaths == nil {
			updatedAllowedPaths = []string{}
		}
		updatedAllowInternal := append([]string(nil), updatedCfg.Sandbox.SSRF.AllowInternal...)
		if updatedAllowInternal == nil {
			updatedAllowInternal = []string{}
		}
		updatedApplied := ""
		if ps.a.sandboxResult != nil {
			updatedApplied = string(ps.a.sandboxResult.ApplyState.Mode)
		}
		updatedMode := gen.SandboxConfigMode(ps.a.shownSandboxMode(updatedCfg))
		updatedAllowNetOut := updatedCfg.Sandbox.AllowNetworkOutbound
		updatedSsrfEnabled := updatedCfg.Sandbox.SSRF.Enabled
		updatedAutoApprove := updatedCfg.Sandbox.AutoApprove
		jsonOK(ps.w, gen.SandboxConfig{
			Saved:                &saved,
			Mode:                 &updatedMode,
			AllowNetworkOutbound: &updatedAllowNetOut,
			AllowedPaths:         &updatedAllowedPaths,
			SsrfEnabled:          &updatedSsrfEnabled,
			SsrfAllowInternal:    &updatedAllowInternal,
			AppliedMode:          &updatedApplied,
			AutoApprove:          &updatedAutoApprove,
			RequiresRestart:      &partialRestartRequired,
			Ssrf: &struct {
				AllowInternal *[]string `json:"allow_internal,omitempty"`
				Enabled       *bool     `json:"enabled,omitempty"`
			}{
				Enabled:       &updatedSsrfEnabled,
				AllowInternal: &updatedAllowInternal,
			},
		})
		return
	}

	// Fallback when agentLoop is nil (test harness or startup race).
	jsonOK(ps.w, gen.SandboxConfig{
		Saved:           &saved,
		RequiresRestart: &partialRestartRequired,
	})
}

// toAnySlice converts []string to []any so the JSON map round-trip
// through safeUpdateConfigJSON produces a stable shape (map[string]any
// parse would turn a []string marshal into []any anyway — doing it
// here keeps the mutation function honest).
func toAnySlice(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// actorUsername pulls the authenticated username from the request's
// context, falling back to "" when no user is attached (system-initiated
// or test request). Mirrors the extractor in pkg/audit but lives here so
// the gateway does not need to import audit internals.
func actorUsername(r *http.Request) string {
	if r == nil {
		return ""
	}
	v := r.Context().Value(ctxkey.UserContextKey{})
	if v == nil {
		return ""
	}
	if u, ok := v.(*config.UserConfig); ok && u != nil {
		return u.Username
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// writeSandboxSaveError answers a failed save: a refusal keeps its own text
// (office preview spec §3.2), anything else stays the generic failure.
func writeSandboxSaveError(w http.ResponseWriter, err error) {
	if writeRequestRefusal(w, err) {
		return
	}
	logsafeError("rest: update sandbox config", "error", err)
	jsonErr(w, http.StatusInternalServerError, "could not save config")
}

// sandboxAllowInternalManagedMsg refuses a change to sandbox.ssrf.allow_internal
// on the hosted edition, where the hosting service sets that list.
const sandboxAllowInternalManagedMsg = "The list of allowed internal addresses is set by the hosting service " +
	"and cannot be changed here. Contact support to change it."

// sameEntrySet reports whether a and b hold the same entries, ignoring order,
// duplicates and surrounding spaces.
func sameEntrySet(a, b []string) bool {
	set := func(in []string) map[string]bool {
		out := make(map[string]bool, len(in))
		for _, e := range in {
			if e = strings.TrimSpace(e); e != "" {
				out[e] = true
			}
		}
		return out
	}
	sa, sb := set(a), set(b)
	if len(sa) != len(sb) {
		return false
	}
	for e := range sa {
		if !sb[e] {
			return false
		}
	}
	return true
}
