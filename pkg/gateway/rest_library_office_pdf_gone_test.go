// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Stage 3 (#2054) removed GET /api/v1/library/{workspace_id}/office-pdf. This
// test pins, at the HTTP level and through the production route table
// (registerAdditionalEndpoints on a real ServeMux, with the real auth chain),
// that the path answers 404 for GET, HEAD and POST. Only the status is
// pinned, not the body text. A control on a kept library route (200) proves
// the router, auth and fixture are alive, so the 404 cannot come from an
// empty router or a refused request.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
)

const officePdfGoneToken = "office-pdf-gone-test-bearer"

func TestLibraryOfficePdfRoute_IsGoneOnTheRealRouter(t *testing.T) {
	api, id := buildLibraryTestAPI(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", officePdfGoneToken)

	dir := workDir(api, id)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "report.docx"), officePdfData(t, "gone"), 0o600))
	q := "?path=" + url.QueryEscape("report.docx")

	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})

	do := func(method, sub string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/library/"+id+"/"+sub+q, nil)
		req.RemoteAddr = uniqueTestSourceIP()
		req.Header.Set("Authorization", "Bearer "+officePdfGoneToken)
		req = req.WithContext(context.WithValue(req.Context(), ctxkey.ConfigContextKey{}, api.agentLoop.GetConfig()))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	// Control: a kept library route serves the same file through the same
	// router and credentials.
	control := do(http.MethodGet, "inline-disposition")
	require.Equal(t, http.StatusOK, control.Code,
		"control: kept route inline-disposition must be served (router and auth alive): %s", control.Body.String())

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
		w := do(method, "office-pdf")
		assert.Equal(t, http.StatusNotFound, w.Code,
			"%s /api/v1/library/{id}/office-pdf must be 404 (route removed, no alias)", method)
	}
}
