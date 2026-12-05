package gateway

// Restoring the still-live guarantees lost in 90774478d, not its retired
// save-in-page mechanism. Oracles were fixed before this file was written:
// spec-large-files-jobs DLJ-17, LJ-06, LJ-S-01 and LJ-S-10; spec-base line 14
// retains B1's audit_failed text; B7 R-B7-8 retains B2A-05's agent-only names.
// These tests use the registered GET file route and a real HTTP connection.

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// not-wire-format: test fixture holding real server state and generated wire data.
type restoreExportFixture struct {
	api    *restAPI
	server *httptest.Server
	plan   gen.PackageExportPlan
	ids    []string
}

func restoreReviewedExport(t *testing.T, names ...string) restoreExportFixture {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	// Hold the clock at this test's arrival so filename/expiry cannot race
	// midnight or a slow runner. The expected naming rule comes from B2A-05.
	now := time.Now().UTC()
	packageT5.Now = func() time.Time { return now }
	ids := make([]string, len(names))
	for i, name := range names {
		ids[i] = createMainAgent(t, api, name, "Restore fixture: "+name)
	}
	mux := packageRouteMux(t, api)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(putConfigSnapshot(r.Context(), api.agentLoop.GetConfig()))
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	fixture := restoreExportFixture{api: api, server: server, ids: ids}
	body, err := json.Marshal(gen.PackageExportPlanRequest{
		Scope: gen.PackageExportPlanRequestScopeAgents, AgentIds: ids,
	})
	require.NoError(t, err, "encode the generated review request")
	got := fixture.request(t, http.MethodPost, "/api/v1/packages/export/plan", body)
	require.Equal(t, http.StatusCreated, got.Code, "real review must be created before testing its file route: %s", got.Body)
	require.NoError(t, json.Unmarshal(got.Body, &fixture.plan), "decode the generated real review")
	return fixture
}

func (f restoreExportFixture) request(t *testing.T, method, path string, body []byte) packageHTTP {
	t.Helper()
	req, err := http.NewRequestWithContext(packageCtx(t), method, f.server.URL+path, bytes.NewReader(body))
	require.NoError(t, err, "create the real HTTP request")
	req.Header.Set("Authorization", "Bearer "+packageTestBearer)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := f.server.Client()
	client.Timeout = packageCallTimeout
	response, err := client.Do(req)
	require.NoError(t, err, "registered route must answer over HTTP")
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	require.NoError(t, err, "read the entire response, including any illegal bundle suffix")
	return packageHTTP{Code: response.StatusCode, Body: raw, Hdr: response.Header.Clone()}
}

func (f restoreExportFixture) download(t *testing.T, spec string) packageHTTP {
	t.Helper()
	path := "/api/v1/packages/export/plan/" + f.plan.PlanId.String() + "/file"
	got := f.request(t, http.MethodGet, path, nil)
	if got.Code == http.StatusNotImplemented {
		var refusal gen.ErrorResponse
		require.NoError(t, json.Unmarshal(got.Body, &refusal), "501 must be the named missing-implementation answer")
		require.NotNil(t, refusal.Code, "501 must name not_built, not hide an unrelated failure")
		require.Equal(t, "not_built", *refusal.Code, "only the declared missing route is BLOCKED")
		t.Fatalf("BLOCKED: GET /packages/export/plan/{plan_id}/file not implemented (501 not_built) — required by %s", spec)
	}
	return got
}

func TestRestoreExportDownload_AuditFailureStopsBeforeBundleBytesWithExactText(t *testing.T) {
	fixture := restoreReviewedExport(t, "Writer")
	// Buffered observations keep test assertions on the test goroutine, not
	// inside the HTTP handler. More than one call is also observable.
	auditKinds := make(chan string, 2)
	packageT5.AuditWrite = func(kind string, _ map[string]string) error {
		select {
		case auditKinds <- kind:
		default:
		}
		return os.ErrPermission
	}
	got := fixture.download(t, "#1094 LJ-06 / LJ-S-10 and B1 audit_failed text")
	require.Equal(t, http.StatusInternalServerError, got.Code, "LJ-S-10: failed audit stops GET before a successful download: %s", got.Body)
	require.Len(t, auditKinds, 1, "LJ-06: the injected audit write failure must actually be reached once")
	require.Equal(t, "export", <-auditKinds, "LJ-06: attempt the export audit entry, not an unrelated audit")
	var refusal gen.ErrorResponse
	decoder := json.NewDecoder(bytes.NewReader(got.Body))
	require.NoError(t, decoder.Decode(&refusal), "the refusal is a coded error, not bundle bytes")
	require.NotNil(t, refusal.Code, "audit failure has a machine-readable code")
	require.Equal(t, "audit_failed", *refusal.Code, "LJ-S-10: exact error code")
	require.Equal(t,
		"The export was stopped because the audit log could not be written. Nothing was downloaded.",
		refusal.Error, "B1 UI text retained by spec-base line 14; LJ-38 moves it to the server's new-tab error")
	var suffix any
	require.ErrorIs(t, decoder.Decode(&suffix), io.EOF, "no bundle bytes may precede or follow the complete error answer")
	require.Empty(t, got.Hdr.Get("Content-Disposition"), "an audit refusal must not offer an attachment")
	require.NotContains(t, got.Hdr.Get("Content-Type"), "application/octet-stream", "no bundle response when the audit failed")
	entries, err := os.ReadDir(filepath.Join(fixture.api.homePath, "backups", ".exports"))
	if !os.IsNotExist(err) {
		require.NoError(t, err, "LJ-S-10: inspect cleanup rather than ignoring an unreadable folder")
		require.Empty(t, entries, "LJ-S-10: no export run folder survives the refused download")
	}
}

func restoreDispositionName(t *testing.T, got packageHTTP, reviewedName string) string {
	t.Helper()
	require.Equal(t, http.StatusOK, got.Code, "DLJ-17: reviewed GET succeeds: %s", got.Body)
	mediaType, params, err := mime.ParseMediaType(got.Hdr.Get("Content-Disposition"))
	require.NoError(t, err, "DLJ-17: parse the actual HTTP disposition, not a local fallback")
	require.Equal(t, "attachment", mediaType, "DLJ-17: browser receives an attachment")
	require.Equal(t, reviewedName, params["filename"], "DLJ-17: header uses exactly the reviewed filename")
	require.Equal(t, strconv.Itoa(len(got.Body)), got.Hdr.Get("Content-Length"), "LJ-S-01: declared length equals the received bundle bytes")
	return params["filename"]
}

func TestRestoreExportDownload_ThreeAgentDispositionUsesReviewedFileName(t *testing.T) {
	// Seed/request order differs from B2A-05 order, so dropping an agent or
	// returning the first selected agent's filename cannot satisfy this case.
	fixture := restoreReviewedExport(t, "Writer", "Coder", "Helper")
	got := fixture.download(t, "#1094 DLJ-17 / LJ-S-01 / B2A-05 / B7 R-B7-8")
	name := restoreDispositionName(t, got, fixture.plan.FileName)
	want := "omnipus-3-agents-" + fixture.plan.CreatedAt.UTC().Format("2006-01-02") + ".omnpkg"
	require.Equal(t, want, fixture.plan.FileName, "B2A-05: the real three-agent review has the specified name")
	require.Equal(t, want, name, "the actual attachment preserves the three-agent name, not a one-agent or made-up SERVER name")
	manifest, err := omnpkg.ReadManifest(bytes.NewReader(got.Body))
	require.NoError(t, err, "LJ-S-01: filename belongs to an actual bundle, not an error attachment")
	var agentIDs []string
	for _, element := range manifest.Elements {
		if element.Type == "agent" {
			agentIDs = append(agentIDs, element.SourceID)
		}
	}
	require.Equal(t, []string{fixture.ids[1], fixture.ids[2], fixture.ids[0]}, agentIDs,
		"LJ-S-01/B2A-05: exactly Coder, Helper, Writer, in name order; no selected agent lost")
}

func TestRestoreExportDownload_OneAgentDispositionUsesReviewedFileName(t *testing.T) {
	fixture := restoreReviewedExport(t, "Writer")
	got := fixture.download(t, "#1094 DLJ-17 / B2A-05 / B7 R-B7-8")
	name := restoreDispositionName(t, got, fixture.plan.FileName)
	require.Equal(t, "Writer.omnpkg", fixture.plan.FileName, "B2A-05: one agent retains the agent's display name")
	require.Equal(t, "Writer.omnpkg", name, "the server header, not a page Saved claim, controls the browser filename")
	// This restores the filename half only. It does not revive the old POST
	// body, Blob handling or in-page completion/size message.
	require.True(t, strings.HasSuffix(name, ".omnpkg"), "B2A-05: the named attachment is an Omnipus package")
}
