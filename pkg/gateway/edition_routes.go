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
// pattern takes a path away from a prefix handler.
type editionRouteRegistrar interface {
	RegisterHTTPHandler(pattern string, handler http.Handler)
	ServesHTTPPath(path string) bool
}

// registerEditionRoutes registers the routes contributed with
// RegisterEditionRoutes. It runs after every exact engine route is
// registered, so a path the engine already serves, exactly or under one of
// its prefixes, is refused rather than taken over. With nothing registered
// it registers nothing.
func (a *restAPI) registerEditionRoutes(cm editionRouteRegistrar) {
	if len(editionRouteBuilders) == 0 {
		return
	}
	h := a.signInHost()
	for _, build := range editionRouteBuilders {
		for _, rt := range build(h) {
			switch {
			case !strings.HasPrefix(rt.Path, editionRoutePrefix) || rt.Path == editionRoutePrefix:
				panic(fmt.Sprintf("gateway: edition route %q is not below %s", rt.Path, editionRoutePrefix))
			case rt.Handler == nil:
				panic(fmt.Sprintf("gateway: edition route %q has no handler", rt.Path))
			case rt.CSRFExempt:
				panic(fmt.Sprintf("gateway: edition route %q asks to be CSRF-exempt; edition routes keep CSRF protection", rt.Path))
			case cm.ServesHTTPPath(rt.Path):
				panic(fmt.Sprintf("gateway: edition route %q is already served by a registered route", rt.Path))
			}
			cm.RegisterHTTPHandler(rt.Path, a.wrapRoute(authRoute{
				path:    rt.Path,
				handler: rt.Handler,
				wrap:    providerRouteWrap(rt.Wrap),
			}))
		}
	}
}
