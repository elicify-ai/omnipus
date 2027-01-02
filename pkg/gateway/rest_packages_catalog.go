// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_packages_catalog.go — GET /api/v1/packages/catalog (epic #1094
// landing 1, base S15 and 2.1): what this install can export. The engine
// builds it (omnpkg.BuildCatalog: the fixed scopes and options, every
// registered kind, the custom agents and each kind's Catalog rows); this
// handler maps it onto the generated PackageCatalog. Registered with B1's
// guards (adminWrap: withAuth, RequireNotBypass); GET only. A failure of any
// part fails the whole answer, never a partial list (CA ruling 209 CQ3).

import (
	"net/http"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// handlePackageCatalog is GET /api/v1/packages/catalog.
func (a *restAPI) handlePackageCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c, err := omnpkg.BuildCatalog(a.newPackageHost(a.packageActor(r), &omnpkg.RunContext{Op: omnpkg.RunOpCatalog}))
	if err != nil {
		writePackageErr(w, "catalog", err)
		return
	}
	writeJSON(w, http.StatusOK, packageCatalogWire(c))
}

// packageCatalogWire maps the engine's catalog onto the generated type. Every
// list is non-nil (the four arrays and each item's requires and option's
// owner_kinds are required); optional members are set only when they carry
// a value.
func packageCatalogWire(c omnpkg.Catalog) gen.PackageCatalog {
	var out gen.PackageCatalog
	out.Scopes = sized(out.Scopes, len(c.Scopes))
	for i, s := range c.Scopes {
		o := &out.Scopes[i]
		o.Scope, o.Label, o.Available = gen.PackageCatalogScopesScope(s.Scope), s.Label, s.Available
		o.UnavailableReason = optString(s.UnavailableReason)
		if len(s.DefaultTypes) > 0 {
			types := make([]gen.PackageCatalogScopesDefaultTypes, len(s.DefaultTypes))
			for j, t := range s.DefaultTypes {
				types[j] = gen.PackageCatalogScopesDefaultTypes(t)
			}
			o.DefaultTypes = &types
		}
	}
	out.Kinds = sized(out.Kinds, len(c.Kinds))
	for i, k := range c.Kinds {
		o := &out.Kinds[i]
		o.Kind, o.LabelOne, o.LabelMany, o.Available = k.Kind, k.LabelOne, k.LabelMany, k.Available
		root := k.RootEligible
		o.RootEligible = &root
		o.IncludeOption = optString(k.IncludeOption)
		o.UnavailableReason = optString(k.UnavailableReason)
	}
	out.Items = sized(out.Items, len(c.Items))
	for i, it := range c.Items {
		o := &out.Items[i]
		o.Ref, o.Kind, o.Id, o.Name, o.Exportable = it.Ref, it.Kind, it.ID, it.Name, it.Exportable
		o.Requires = append([]string{}, it.Requires...)
		o.Reason = optString(it.Reason)
		o.Owner = optString(it.Owner)
		o.ExcludeEffect = optString(it.ExcludeEffect)
		if it.EverythingOnly {
			only := true
			o.EverythingOnly = &only
		}
		if it.AgentKind != "" {
			ak := gen.PackageCatalogItemsAgentKind(it.AgentKind)
			o.AgentKind = &ak
		}
		if it.Bytes > 0 {
			b := it.Bytes
			o.Bytes = &b
		}
	}
	out.Options = sized(out.Options, len(c.Options))
	for i, op := range c.Options {
		o := &out.Options[i]
		o.Type, o.Label, o.Description, o.Available = op.Type, op.Label, op.Description, op.Available
		o.OwnerKinds = append([]string{}, op.OwnerKinds...)
		on := op.DefaultOn
		o.DefaultOn = &on
		o.UnavailableReason = optString(op.UnavailableReason)
	}
	return out
}

// sized is a slice of n zero elements of s's element type (the generated
// list members are anonymous struct types).
func sized[T any](_ []T, n int) []T { return make([]T, n) }

// optString is s as an optional member: nil when empty.
func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
