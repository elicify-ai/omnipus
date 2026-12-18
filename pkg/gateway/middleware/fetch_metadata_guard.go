// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package gateway/middleware — the ADR-094 FR-010 Fetch-Metadata navigation
// guard.
//
// A previewed app (or any page the operator was lured onto) must not be able
// to TOP-LEVEL-NAVIGATE the operator's tab onto a gateway API address: a
// document navigation to /api/v1/... runs the API with the browser's ambient
// credentials (cookies) — the classic navigation-based CSRF/riding vector the
// CSRF middleware's Origin check cannot see (navigations carry no Origin the
// SPA could pre-register). The guard reads Sec-Fetch-Dest: when the request
// is a document navigation aimed at /api/v1/* and is not one of FR-010's
// GET-only exemptions, it is refused BEFORE the handler (S-2.13 — the
// requirement is that the request never reaches the handler; the refusal
// status is implementer freedom, A-1).
package middleware

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// navigationExemptLibraryDownload matches FR-010's first exemption,
// /api/v1/library/{workspaceId}/download — a GET the SPA legitimately
// navigates to for workspace downloads.
var navigationExemptLibraryDownload = regexp.MustCompile(`^/api/v1/library/[^/]+/download$`)

// navigationExemptPackageExportFile matches FR-010's package export
// download (CA ruling 215, 9 Dec 2026), /api/v1/packages/export/plan/{id}/file
// — a plain-link GET answered as an attachment (spec-base downloadPackageExport).
var navigationExemptPackageExportFile = regexp.MustCompile(`^/api/v1/packages/export/plan/[^/]+/file$`)

// NavigationGuard rejects top-level document navigations (Sec-Fetch-Dest:
// document) onto /api/v1/* except FR-010's GET-only exemptions:
//
//   - /api/v1/library/{id}/download          (GET)
//   - /api/v1/media/workspace/...            (GET)
//   - /api/v1/media/...                      (GET)
//   - /api/v1/packages/export/plan/{id}/file (GET; CA ruling 215)
//
// The exemptions are GET-only: a POST to an exempt-shaped address is still
// refused (FR-010, Q3). Requests without Sec-Fetch-Dest pass — the guard
// narrows by fetch metadata, never by its absence (old clients, curl, the
// SPA's own XHR).
func NavigationGuard() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Sec-Fetch-Dest"), "document") &&
				strings.HasPrefix(r.URL.Path, "/api/v1/") && !navigationExempt(r) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusForbidden)
				// The GENERATED ErrorResponse envelope (Hard Constraint #8;
				// fix6 SF-5 — the same conversion fix3 A7 did for the
				// planted-cookie path). No code: the guard has no machine
				// discriminant, so Code stays nil and omits the key.
				if err := json.NewEncoder(w).Encode(gen.ErrorResponse{
					Error: "navigation to this gateway address is not allowed",
				}); err != nil {
					slog.Debug("navigation guard: write error response failed", "error", err)
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// navigationExempt reports whether r is one of FR-010's exemptions. Every
// exemption is GET-only (Q3): a non-GET is never exempt.
func navigationExempt(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/v1/media/") {
		// Covers both media exemptions: /api/v1/media/workspace/... and
		// /api/v1/media/... (the workspace prefix is the media prefix's
		// child).
		return true
	}
	return navigationExemptLibraryDownload.MatchString(p) || navigationExemptPackageExportFile.MatchString(p)
}
