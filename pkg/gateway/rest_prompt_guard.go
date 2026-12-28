// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"errors"
	"log/slog"
	"net/http"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// HandlePromptGuard handles GET/PUT /api/v1/security/prompt-guard.
//
// GET returns the current prompt-injection level:
//
//	{"level": "low"|"medium"|"high", "requires_restart": false}
//
// PUT accepts {"level": "low"|"medium"|"high"} (case-sensitive), persists to
// config.sandbox.prompt_injection_level and emits a security_setting_change
// audit entry. The save itself puts the level in use (publishing the new
// configuration sets the running guard), so no reload follows; requires_restart
// is true only when that failed, and applied_level is the level in use at the
// moment of the save.
// PUT is gated by adminWrap (withAuth → RequireNotBypass); dev_mode_bypass returns 503.
func (a *restAPI) HandlePromptGuard(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, gen.PromptGuardResponse{
			Level:           gen.PromptGuardResponseLevel(promptGuardLevel(a.agentLoop.GetConfig())),
			RequiresRestart: false,
		})

	case http.MethodPut:
		a.putPromptGuard(w, r)

	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// putPromptGuard is the handler body for PUT /api/v1/security/prompt-guard.
// Admin enforcement is handled by adminWrap at route registration in rest.go.
func (a *restAPI) putPromptGuard(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body gen.PromptGuardUpdateRequest
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(w, r, "PromptGuardUpdateRequest", &body, validateEnabled) {
		return
	}
	// logLevel is the validated level as a constant, never the request text,
	// for the log lines below (CodeQL go/log-injection).
	var logLevel string
	switch string(body.Level) {
	case "low":
		logLevel = "low"
	case "medium":
		logLevel = "medium"
	case "high":
		logLevel = "high"
	default:
		jsonErr(w, http.StatusBadRequest, `level must be one of: "low", "medium", "high"`)
		return
	}

	oldLevel := promptGuardLevel(a.agentLoop.GetConfig())

	// Both parts of the answer describe the moment of this save: a save that
	// went through put its level in use. Reading the level after the write lock
	// is released could mix in a later save.
	keys := canonicalConfigKeys("sandbox.prompt_injection_level")
	applied := string(body.Level)
	_, writeErr := a.safeUpdateConfigJSONRecorded(applyFailedSourcePromptGuard, func(m map[string]any) error {
		ensureMap(m, "sandbox")["prompt_injection_level"] = string(body.Level)
		return nil
	}, func() []configKeyPath {
		// Saved but not refreshed, the write lock is still held.
		applied = promptGuardLevel(a.agentLoop.GetConfig())
		return keys
	})
	var refreshErr *configRefreshError
	if writeErr != nil && !errors.As(writeErr, &refreshErr) {
		logsafeError("rest: update prompt_injection_level", "cause", configWriteFailureKind(writeErr))
		if writeRequestRefusal(w, writeErr) {
			return
		}
		jsonErr(w, http.StatusInternalServerError, "could not save config")
		return
	}

	if auditErr := audit.EmitSecuritySettingChange(r.Context(), a.agentLoop.AuditLogger(),
		"sandbox.prompt_injection_level", oldLevel, string(body.Level)); auditErr != nil {
		slog.Error("rest: audit emit prompt guard change", "error", auditErr)
	}

	if refreshErr != nil {
		// B3 (SFH-03): config.json holds the new level but the live refresh
		// failed, so the previous level is still in use. The key was recorded
		// as apply_failed inside the write lock; the answer is the C-6
		// saved-but-not-applied 200.
		logsafeError("rest: prompt guard level saved but the live refresh failed", "cause", configWriteFailureKind(writeErr))
		warnMsg := savedNotRefreshedText
		jsonOK(w, gen.PromptGuardUpdateResponse{
			Saved:           true,
			RequiresRestart: true,
			AppliedLevel:    gen.PromptGuardUpdateResponseAppliedLevel(applied),
			Warning:         &warnMsg,
		})
		return
	}
	slog.Info("rest: prompt guard level updated", "level", logLevel)

	jsonOK(w, gen.PromptGuardUpdateResponse{
		Saved:           true,
		RequiresRestart: false,
		AppliedLevel:    gen.PromptGuardUpdateResponseAppliedLevel(applied),
	})
}

// promptGuardLevel is the level cfg puts in use; an unset level means medium.
func promptGuardLevel(cfg *config.Config) string {
	if cfg.Sandbox.PromptInjectionLevel == "" {
		return "medium"
	}
	return string(cfg.Sandbox.PromptInjectionLevel)
}
