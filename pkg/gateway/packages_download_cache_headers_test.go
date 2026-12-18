package gateway

import (
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// downloadPackageExport requires a no-store application/octet-stream attachment.
// CA216 requires the same headers on POST export. Ordinary requests deliberately
// isolate that header oracle from CA215's document-navigation admission failure.
func TestPackageDownloadAttachmentHeaders(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			f := newPackageNavigationFixture(t)
			plan := f.createPlan(t, f.owner)
			path := packageNavigationFilePath(plan)
			var body []byte
			if method == http.MethodPost {
				path = "/api/v1/packages/export"
				request := gen.PackageExportRequest{AgentIds: []string{specSourceID}, PlanId: &plan.PlanId}
				var err error
				body, err = json.Marshal(request)
				require.NoError(t, err)
			}
			got, reached := f.call(t, method, path, f.owner, "", body)
			t.Logf("T4 %s: status=%d Content-Type=%q Content-Disposition=%q Cache-Control=%q Content-Length=%q", method,
				got.Code, got.Hdr.Get("Content-Type"), got.Hdr.Get("Content-Disposition"), got.Hdr.Get("Cache-Control"), got.Hdr.Get("Content-Length"))
			require.Equal(t, http.StatusOK, got.Code, "downloadPackageExport / CA216: real export succeeds before checking headers; body=%.300s", got.Body)
			require.Equal(t, 1, reached, "the real registered handler, not a header-only stub")
			require.Equal(t, "application/octet-stream", got.Hdr.Get("Content-Type"), "downloadPackageExport: bundle MIME type")
			disposition, params, err := mime.ParseMediaType(got.Hdr.Get("Content-Disposition"))
			require.NoError(t, err, "downloadPackageExport: attachment disposition must parse")
			require.Equal(t, "attachment", disposition, "downloadPackageExport: never inline active content")
			require.Equal(t, plan.FileName, params["filename"], "DLJ-17: save under the reviewed file name")
			require.Equal(t, strconv.Itoa(len(got.Body)), got.Hdr.Get("Content-Length"), "DLJ-17: length describes every received bundle byte")
			manifest, files := decodePackageBytes(t, got.Body)
			require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"], "real reviewed selection")
			require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)], "real exported source bytes")
			require.Equal(t, "no-store", got.Hdr.Get("Cache-Control"), "downloadPackageExport / CA216: %s200 package attachment must not be stored in a browser or intermediary cache", method)
		})
	}
}
