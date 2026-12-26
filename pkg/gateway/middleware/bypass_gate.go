// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/pathredact"
)

// writeJSONErr writes {"error": msg} with the given HTTP status. A post-header
// encode failure is unactionable (the status is already on the wire) and is
// logged at debug level; the caller still sees the correct status.
func writeJSONErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": msg}); err != nil {
		slog.Debug("writeJSONErr: encode failed", "error", err)
	}
}

// RequireNotBypass gates high-blast-radius config/security-setting
// endpoints. When gateway.dev_mode_bypass is true every request is treated
// as authenticated with no further check, so these endpoints would
// otherwise be anonymously reachable — a catastrophic elevation. Returning
// 503 disables the surface entirely in that mode.
//
// The config is read from the request context (written by
// configSnapshotMiddleware). If the snapshot is missing we fail closed with
// 503 rather than silently passing through: a handler chain that skipped the
// snapshot middleware cannot be trusted to have applied auth either.
//
// Forensic logging (CRIT-2 from #155 silent-failure review): every 503
// emits a structured slog.Warn with the request path, remote address, and
// whether the trip was due to bypass-on or missing-config. Operators
// triaging "why am I getting 503s on admin routes?" must be able to see
// the cause without enabling debug-level logging. The audit emit is wired
// at the route layer in pkg/gateway/rest.go because this package
// intentionally has no audit dep.
func RequireNotBypass(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !RejectIfBypass(w, r, "") {
			next(w, r)
		}
	}
}

// RejectIfBypass writes a 503 and returns true when bypass is on or the config
// snapshot is missing. A handler can prefix the warning reason to identify
// the guard when it protects only some requests on a route.
func RejectIfBypass(w http.ResponseWriter, r *http.Request, reasonPrefix string) bool {
	cfg, _ := r.Context().Value(ctxkey.ConfigContextKey{}).(*config.Config)
	if cfg != nil && !cfg.Gateway.DevModeBypass {
		return false
	}
	reason := "dev_mode_bypass_on"
	if cfg == nil {
		reason = "config_snapshot_missing"
	}
	slog.Warn("gateway.admin_route_blocked_by_bypass_gate",
		"path", pathredact.RequestPath(r.URL.Path),
		"remote_addr", r.RemoteAddr,
		"reason", reasonPrefix+reason)
	writeJSONErr(w, http.StatusServiceUnavailable, "this action is disabled while dev_mode_bypass is active")
	return true
}
