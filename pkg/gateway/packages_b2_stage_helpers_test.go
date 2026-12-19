package gateway

import (
	"fmt"
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// b2Preview stages a version 1 bundle of the named agents (the upload and its
// preview) and returns the preview. A bundle of two or more agents is the B2
// feature itself (DB2-5, FR-018: up to 50 agents per bundle), so the refusal of
// one is the first red of every scenario that needs it and says so in the
// message; the assertions after it are not reached until multi-agent staging
// exists.
func b2Preview(t *testing.T, api *restAPI, names ...string) gen.PackageImportPreview {
	t.Helper()
	what := "the package is staged for preview"
	if len(names) > 1 {
		what = fmt.Sprintf("the %d-agent package is staged (B2 DB2-5, FR-018: up to 50 agents per bundle)", len(names))
	}
	got := callPackageImport(t, api, b2GatewayBundle(t, names, 1))
	require.Equal(t, http.StatusCreated, got.Code, "%s; body=%s", what, got.Body)
	return decodePreview(t, got.Body)
}
