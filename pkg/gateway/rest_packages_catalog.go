// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_catalog.go — GET /api/v1/packages/catalog (epic #1094
// landing 1, base S15): what this install can export, filled by the
// registered kinds' Catalog. Interface commit: a stub registered with B1's
// guards (withAuth, RequireNotBypass) that answers 501 not_built (BASE-19).

import (
	"net/http"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// handlePackageCatalog is GET /api/v1/packages/catalog.
func (a *restAPI) handlePackageCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writePackageError(w, packageErr(omnpkg.CodeNotBuilt), nil)
}
