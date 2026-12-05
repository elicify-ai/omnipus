// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"fmt"
	"net/http"
	"strings"
)

// editionRoutePrefix is where every edition route must live, strictly below
// it: "/api/v1/" itself is refused, because as a subtree pattern it would
// take every otherwise unmatched /api/v1/ request from the /api/ JSON 404
// catch-all. An edition route therefore stays inside its own
// /api/v1/<segment> namespace, away from the SPA root and the channel
// webhook paths.
const editionRoutePrefix = "/api/v1/"

// editionRouteRegistrar is the main mux as registerEditionRoutes needs it:
// it must be able to tell whether a path is already served, because
// RegisterHTTPHandler replaces an existing pattern silently and an exact
// pattern takes a path away from a prefix handler, and whether a subtree
// pattern would surround routes already registered under it.
type editionRouteRegistrar interface {
	RegisterHTTPHandler(pattern string, handler http.Handler)
	ServesHTTPPath(path string) bool
	HasPatternUnder(prefix string) bool
}

// registerEditionRoutes registers the routes contributed with
// RegisterEditionRoutes. It runs after every exact engine route is
// registered, so a path the engine already serves, exactly or under one of
// its prefixes, is refused rather than taken over. It stops at the first
// route it refuses and returns why, and boot then fails with that error.
// With nothing registered it registers nothing.
func (a *restAPI) registerEditionRoutes(cm editionRouteRegistrar) error {
	if len(editionRouteBuilders) == 0 {
		return nil
	}
	h := a.signInHost()
	for _, build := range editionRouteBuilders {
		for _, rt := range build(h) {
			if err := checkEditionRoute(cm, rt); err != nil {
				return err
			}
			cm.RegisterHTTPHandler(rt.Path, a.wrapRoute(authRoute{
				path:    rt.Path,
				handler: rt.Handler,
				wrap:    providerRouteWrap(rt.Wrap),
			}))
		}
	}
	return nil
}

// checkEditionRoute returns why rt may not be registered, or nil.
func checkEditionRoute(cm editionRouteRegistrar, rt ProviderRoute) error {
	switch {
	case !strings.HasPrefix(rt.Path, editionRoutePrefix) || rt.Path == editionRoutePrefix:
		return fmt.Errorf("edition route %q is not below %s", rt.Path, editionRoutePrefix)
	case rt.Handler == nil:
		return fmt.Errorf("edition route %q has no handler", rt.Path)
	case rt.CSRFExempt:
		return fmt.Errorf("edition route %q asks to be CSRF-exempt; edition routes keep CSRF protection", rt.Path)
	case rt.Wrap != ProviderRouteRequireSession && rt.Wrap != ProviderRouteBare:
		// ProviderRouteOptionalAuth is the zero value, so this also refuses a
		// route that leaves Wrap unset: an edition route never opens by default.
		return fmt.Errorf("edition route %q must set Wrap to ProviderRouteRequireSession or ProviderRouteBare; "+
			"an unset Wrap is ProviderRouteOptionalAuth, which edition routes do not accept", rt.Path)
	case cm.ServesHTTPPath(rt.Path):
		return fmt.Errorf("edition route %q is already served by a registered route", rt.Path)
	case strings.HasSuffix(rt.Path, "/") && cm.HasPatternUnder(rt.Path):
		return fmt.Errorf("edition route %q is a subtree over routes already registered under it", rt.Path)
	}
	return nil
}
