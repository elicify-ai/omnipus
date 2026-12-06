package gateway

// LJ-37, DLJ-9 and CA ruling 135: real registered package routes must answer
// after their work exceeds both the server timeout and one long-op window.
// Expected statuses/identities come from the Package* response contracts.
// No route or withLongOp is replaced. GREEN and mutation proof belong to CHECK.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// Same scale as TestLongOpHeartbeatOutlastsServerWriteTimeout: useful work
// spans multiple 200 ms server timeouts, 400 ms windows and 100 ms beats.
const (
	longOpRouteTimeout = 200 * time.Millisecond
	longOpRouteWindow  = 400 * time.Millisecond
	longOpRouteBeat    = 100 * time.Millisecond
	longOpRouteWork    = 900 * time.Millisecond
)

// not-wire-format: an observation from the unwrapped upload control.
type longOpRouteRead struct {
	n   int64
	err error
}

func longOpRouteServer(t *testing.T, api *restAPI) (*httptest.Server, <-chan longOpRouteRead) {
	t.Helper()
	shortLongOp(t, longOpRouteWindow, longOpRouteBeat)
	mux := packageRouteMux(t, api) // includes the real registerPackageRoutes
	reads := make(chan longOpRouteRead, 1)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(longOpRouteWork)
		_, _ = io.WriteString(w, "built")
	})
	mux.HandleFunc("/__longop-ready", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ready")
	})
	mux.HandleFunc("/__longop-upload-control", func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		reads <- longOpRouteRead{n: n, err: err}
		if err != nil {
			http.Error(w, "control read timed out", http.StatusRequestTimeout)
			return
		}
		_, _ = io.WriteString(w, "copied")
	})
	chain := buildProductionMiddlewareChain(api, mux)
	srv := timeoutServer(t, longOpRouteTimeout, longOpRouteTimeout, chain)
	srv.Client().Timeout = packageCallTimeout
	ready, err := longOpRouteSend(t, srv, http.MethodGet, "/__longop-ready", nil)
	require.NoError(t, err, "fixture: a fast request through the same server/middleware works")
	require.Equal(t, http.StatusOK, ready.Code)
	require.Equal(t, "ready", string(ready.Body))
	return srv, reads
}

func longOpRouteSend(t *testing.T, srv *httptest.Server, method, path string, body io.Reader) (packageHTTP, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(packageCtx(t), method, srv.URL+path, body)
	if err != nil {
		return packageHTTP{}, err
	}
	req.Header.Set("Authorization", "Bearer "+packageTestBearer)
	req.Header.Set("Cookie", "csrf=longop-route-csrf")
	req.Header.Set("X-Csrf-Token", "longop-route-csrf")
	req.Header.Set("Content-Type", "application/json")
	if path == "/api/v1/packages/import" || path == "/__longop-upload-control" {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	if upload, ok := body.(*longOpRouteUpload); ok {
		// CA ruling 144a: pacing does not make this fixture's archive size unknown.
		req.ContentLength = int64(upload.body.Len())
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		return packageHTTP{}, err
	}
	raw, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	return packageHTTP{Code: resp.StatusCode, Body: raw, Hdr: resp.Header}, errors.Join(readErr, closeErr)
}

func longOpRouteWriteControl(t *testing.T, srv *httptest.Server) {
	t.Helper()
	t.Run("control_without_long_operation", func(t *testing.T) {
		body, err := getBody(srv) // GET /, same server, unwrapped 900 ms work
		require.ErrorIs(t, err, io.EOF, "control: the same server must drop an unwrapped answer after its write timeout")
		require.Empty(t, body, "control: no successful built answer survives the server write timeout")
	})
}

// A reader, not a background producer: the HTTP transport requests one moving
// chunk per beat. Ten chunks take longer than the server timeout AND window;
// each individual gap is shorter than the rolling-read window (DLJ-9).
type longOpRouteUpload struct {
	body  *bytes.Reader
	chunk int
}

func (r *longOpRouteUpload) Read(p []byte) (int, error) {
	if r.body.Len() == 0 {
		return 0, io.EOF
	}
	time.Sleep(longOpRouteBeat)
	return r.body.Read(p[:min(len(p), r.chunk)])
}

func longOpRouteSlowUpload(raw []byte) io.Reader {
	return &longOpRouteUpload{body: bytes.NewReader(raw), chunk: (len(raw) + 9) / 10}
}

func TestPackageLongOpRouteImportKeepsSlowUpload(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	srv, reads := longOpRouteServer(t, api)
	raw := validMainPackage(t)
	t.Run("control_without_rolling_read", func(t *testing.T) {
		_, err := longOpRouteSend(t, srv, http.MethodPost, "/__longop-upload-control", longOpRouteSlowUpload(raw))
		// Lead's 01:28Z correction: client EOF vs closed-connection is not
		// the oracle. The server's own read-timeout receipt below is.
		t.Logf("control client outcome (diagnostic only): %v", err)
		select {
		case observed := <-reads:
			var timeout net.Error
			require.ErrorAs(t, observed.err, &timeout, "control: the server's actual body read must time out")
			require.True(t, timeout.Timeout(), "control: failure is a network read timeout, not an arbitrary error")
			require.Less(t, observed.n, int64(len(raw)), "control: the server cannot read the whole slow archive without rolling read")
		case <-packageCtx(t).Done():
			t.Fatal("control: no body-read receipt from the same server")
		}
	})
	t.Run("registered_route", func(t *testing.T) {
		got, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/import", longOpRouteSlowUpload(raw))
		require.NoError(t, err, "LJ-37: POST /api/v1/packages/import must deliver HTTP 201 for a moving slow upload, not drop the connection")
		require.Equal(t, http.StatusCreated, got.Code, "LJ-37: slow upload keeps its normal success answer; body=%s", got.Body)
		preview := decodePreview(t, got.Body)
		require.True(t, isUUID(preview.StagingId), "the complete archive was checked and staged")
		require.Len(t, preview.Manifest.Elements, 1)
		require.Equal(t, specSourceID, preview.Manifest.Elements[0].SourceId)
		require.Len(t, preview.WillAdd, 1)
		require.Equal(t, "Writer", preview.WillAdd[0].ProposedName)
		require.Equal(t, specSourceID, preview.WillAdd[0].SourceId)
	})
}

// Build the same real agent + future-widget bundle as newLoopRun, without its
// ResponseRecorder setup requests: those cannot support ResponseController
// deadlines once the production route registration is fixed.
func longOpRouteStageKind(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	parts, doc := b2GatewayParts(t, []string{"Agent 1"}, 1)
	const path = "widgets/writing/WIDGET.md"
	body := []byte("# writing\n")
	parts = append(parts, tarPart{name: path, body: body})
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok, "fixture: manifest elements")
	counts, ok := doc["counts"].(map[string]int)
	require.True(t, ok, "fixture: manifest counts")
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok, "fixture: manifest files")
	doc["elements"] = append(elements, map[string]any{
		"type": loopKindType, "schema": 1, "source_id": "writing", "name": "writing", "files": []string{path}})
	counts[loopKindType] = 1
	files[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
	got, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/import", bytes.NewReader(b2GatewayRender(t, parts, doc)))
	require.NoError(t, err, "fixture: real fast upload")
	require.Equal(t, http.StatusCreated, got.Code, "fixture: real staging succeeds; body=%s", got.Body)
	return decodePreview(t, got.Body).StagingId
}

func TestPackageLongOpRouteApplyKeepsSlowWrite(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	kind := newGWLoopKind(packagePhaseBeforeAgents)
	packageT5.Kinds = []omnpkg.ItemKind{kind}
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	srv, _ := longOpRouteServer(t, api)
	id := longOpRouteStageKind(t, srv)
	var writes atomic.Int32
	kind.at = func(*omnpkg.JournalItem) {
		time.Sleep(longOpRouteWork)
		writes.Add(1)
	}
	longOpRouteWriteControl(t, srv)
	t.Run("registered_route", func(t *testing.T) {
		got, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/import/"+id+"/apply", bytes.NewBufferString(b2ApplyBody(t, ws)))
		require.EqualValues(t, 1, writes.Load(), "fixture: the real apply loop completed its slow kind Write")
		require.NoError(t, err, "LJ-37: POST /api/v1/packages/import/{id}/apply must deliver HTTP 200 after slow kind Write, not drop the connection")
		require.Equal(t, http.StatusOK, got.Code, "LJ-37: apply keeps its normal success answer; body=%s", got.Body)
		result := decodeApplyResult(t, got)
		require.Equal(t, gen.PackageImportResultModeNew, result.Mode)
		require.Len(t, result.Created, 1)
		require.Equal(t, "b2-source-00", result.Created[0].SourceId)
		require.Equal(t, "Agent 1", result.Created[0].Name)
		require.Equal(t, ws, result.Created[0].WorkspaceId)
	})
}

type longOpRouteUndoKind struct {
	baselineLoopKind
	undos atomic.Int32
}

func (k *longOpRouteUndoKind) Undo(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	time.Sleep(longOpRouteWork)
	k.undos.Add(1)
	return k.gwLoopKind.Undo(ctx, h, it)
}

func TestPackageLongOpRouteUndoKeepsSlowInverse(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	kind := &longOpRouteUndoKind{baselineLoopKind: baselineLoopKind{gwLoopKind: newGWLoopKind(packagePhaseBeforeAgents)}}
	packageT5.Kinds = []omnpkg.ItemKind{kind}
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	srv, _ := longOpRouteServer(t, api)
	id := longOpRouteStageKind(t, srv)
	applied, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/import/"+id+"/apply", bytes.NewBufferString(b2ApplyBody(t, ws)))
	require.NoError(t, err, "fixture: real fast apply")
	require.Equal(t, http.StatusOK, applied.Code, "fixture: committed import before Undo; body=%s", applied.Body)
	longOpRouteWriteControl(t, srv)
	t.Run("registered_route", func(t *testing.T) {
		got, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/import/"+id+"/undo", nil)
		require.EqualValues(t, 1, kind.undos.Load(), "fixture: the real person-Undo loop completed its slow inverse")
		require.NoError(t, err, "LJ-37: POST /api/v1/packages/import/{id}/undo must deliver HTTP 200 after a slow inverse, not drop the connection")
		require.Equal(t, http.StatusOK, got.Code, "LJ-37: Undo keeps its normal success answer; body=%s", got.Body)
		var result gen.PackageImportUndoResult
		require.NoError(t, json.Unmarshal(got.Body, &result))
		require.Equal(t, id, result.StagingId)
		require.NotEmpty(t, result.RemovedItems)
		require.Equal(t, loopItemRef, result.RemovedItems[0].Ref)
		require.Equal(t, gen.PackageItemRowActionRemoved, result.RemovedItems[0].Action)
	})
}

// Only the storage edge is slow: AgentRecord still delegates to the real
// ExportSource. The real builder, resolver, capture and response mapping run.
type longOpRouteSlowSource struct {
	omnpkg.ExportSource
	reads *atomic.Int32
}

func (s longOpRouteSlowSource) AgentRecord(id string) ([]byte, error) {
	time.Sleep(longOpRouteWork)
	s.reads.Add(1)
	return s.ExportSource.AgentRecord(id)
}

func TestPackageLongOpRouteReviewKeepsSlowCapture(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	var reads atomic.Int32
	build := packageBuildExportPlan
	packageBuildExportPlan = func(h omnpkg.Host, src omnpkg.ExportSource, sel omnpkg.Selection, now time.Time) (*omnpkg.ExportPlan, error) {
		return build(h, longOpRouteSlowSource{ExportSource: src, reads: &reads}, sel, now)
	}
	t.Cleanup(func() { packageBuildExportPlan = build })
	srv, _ := longOpRouteServer(t, api)
	longOpRouteWriteControl(t, srv)
	t.Run("registered_route", func(t *testing.T) {
		got, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/export/plan",
			bytes.NewBufferString(`{"scope":"agents","agent_ids":["`+specSourceID+`"]}`))
		require.Positive(t, reads.Load(), "fixture: the real review builder completed a slow delegated source read")
		require.NoError(t, err, "LJ-37: POST /api/v1/packages/export/plan must deliver HTTP 201 after slow review capture, not drop the connection")
		require.Equal(t, http.StatusCreated, got.Code, "LJ-37: review keeps its normal success answer; body=%s", got.Body)
		var plan gen.PackageExportPlan
		require.NoError(t, json.Unmarshal(got.Body, &plan))
		require.Equal(t, gen.PackageExportPlanScopeAgents, plan.Scope)
		require.Len(t, plan.Elements, 1)
		require.Equal(t, specSourceID, plan.Elements[0].SourceId)
		require.Equal(t, "Writer", plan.Elements[0].Name)
	})
}

// POST export waits for its audit write before sending headers or bundle
// bytes (rest_packages_export.go::handlePackageExport). Only that persistence
// edge is delayed; collecting, packing, the route and its result remain real.
func TestPackageLongOpRouteExportKeepsSlowAudit(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	var audits atomic.Int32
	packageT5.AuditWrite = func(operation string, _ map[string]string) error {
		if operation != "export" {
			return errors.New("fixture: expected an export audit write")
		}
		time.Sleep(longOpRouteWork)
		audits.Add(1)
		return nil
	}
	srv, _ := longOpRouteServer(t, api)
	longOpRouteWriteControl(t, srv)
	t.Run("registered_route", func(t *testing.T) {
		got, err := longOpRouteSend(t, srv, http.MethodPost, "/api/v1/packages/export",
			bytes.NewBufferString(`{"agent_ids":["`+specSourceID+`"]}`))
		require.Equal(t, int32(1), audits.Load(), "fixture: POST export completed its slow audit persistence call before answering")
		require.NoError(t, err, "LJ-37: POST /api/v1/packages/export must deliver HTTP 200 after slow audit persistence, not drop the connection")
		require.Equal(t, http.StatusOK, got.Code, "LJ-37: export keeps its normal success answer")
		manifest, payload, readErr := omnpkg.ReadPackage(bytes.NewReader(got.Body))
		require.NoError(t, readErr, "the complete success body is a valid archive, not a truncated download")
		require.Len(t, manifest.Elements, 1)
		require.Equal(t, specSourceID, manifest.Elements[0].SourceID)
		require.Equal(t, "Writer", manifest.Elements[0].Name)
		require.Equal(t, d1Body(2000), payload[agentSoulPath(specSourceID)])
	})
}
