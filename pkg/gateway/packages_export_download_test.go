package gateway

// packages_export_download_test.go — GET /api/v1/packages/export/plan/{plan_id}/file
// (contract operation downloadPackageExport; epic #1094 large files DLJ-17,
// DLJ-4, LJ-06, LJ-10, LJ-12, LJ-33, LJ-39). Expected values come from the
// spec rows named on each subtest, never from the handler. Requests that
// reach the handler go through the registered routes on a real HTTP server:
// the route runs under the long-operation deadlines, which a recorder cannot
// carry.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// callPackageDownload sends GET …/plan/{planID}/file with the test bearer
// through the registered routes on a real server.
func callPackageDownload(t *testing.T, api *restAPI, planID string) packageHTTP {
	t.Helper()
	mux := packageRouteMux(t, api)
	cfg := api.agentLoop.GetConfig()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(putConfigSnapshot(r.Context(), cfg)))
	}))
	defer srv.Close()
	req, err := http.NewRequestWithContext(packageCtx(t), http.MethodGet,
		srv.URL+"/api/v1/packages/export/plan/"+planID+"/file", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+packageTestBearer)
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return packageHTTP{Code: resp.StatusCode, Body: body, Hdr: resp.Header}
}

// dlReview creates a review of one seeded agent and returns its plan_id and
// file_name.
func dlReview(t *testing.T, api *restAPI) (planID, fileName string) {
	t.Helper()
	got := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["`+specSourceID+`"]}`)
	require.Equal(t, http.StatusCreated, got.Code, "body=%s", got.Body)
	m := planMap(t, got.Body)
	planID, _ = m["plan_id"].(string)
	fileName, _ = m["file_name"].(string)
	require.NotEmpty(t, planID)
	require.NotEmpty(t, fileName)
	return planID, fileName
}

// dlAuditExports returns the details of every package export audit entry
// written after before (the audit log's earlier content).
func dlAuditExports(t *testing.T, home, before string) []map[string]any {
	t.Helper()
	after := readAudit(t, home)
	require.True(t, strings.HasPrefix(after, before), "the audit log is append-only")
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(after[len(before):]))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e struct {
			AgentID string         `json:"agent_id"`
			Details map[string]any `json:"details"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &e), "audit line %q", line)
		if e.Details["operation"] == "export" {
			e.Details["agent_id"] = e.AgentID
			out = append(out, e.Details)
		}
	}
	require.NoError(t, sc.Err())
	return out
}

// dlRunFolders lists what is left under backups/.exports/ (nil when the
// folder does not exist).
func dlRunFolders(t *testing.T, home string) []string {
	t.Helper()
	ents, err := os.ReadDir(omnpkg.ExportsDir(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func TestPackageExportDownload(t *testing.T) {
	t.Run("DLJ-17 LJ-06 LJ-39 the link streams the audited bundle with its file name and length", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, fileName := dlReview(t, api)
		before := readAudit(t, api.homePath)

		got := callPackageDownload(t, api, planID)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		require.Equal(t, "application/octet-stream", got.Hdr.Get("Content-Type"))
		require.Contains(t, got.Hdr.Get("Content-Disposition"), "attachment")
		require.Contains(t, got.Hdr.Get("Content-Disposition"), fileName, "the file name is the review's")
		require.Equal(t, strconv.Itoa(len(got.Body)), got.Hdr.Get("Content-Length"))
		require.NotEmpty(t, got.Body)

		entries := dlAuditExports(t, api.homePath, before)
		require.Len(t, entries, 1, "one export audit entry per GET")
		sum := sha256.Sum256(got.Body)
		require.Equal(t, hex.EncodeToString(sum[:]), entries[0]["package_sha256"], "the saved file has the audited SHA-256 (LJ-39)")
		require.Regexp(t, `^[0-9a-f]{64}$`, entries[0]["capture_digest"])
		require.Equal(t, "agent=1", entries[0]["counts"])
		require.Equal(t, planID, entries[0]["plan_id"])
		require.Equal(t, specSourceID, entries[0]["agent_id"])

		require.Empty(t, dlRunFolders(t, api.homePath), "the run folder is removed when the response ends")

		prev := stageUpload(t, api, got.Body)
		require.NotEmpty(t, prev.StagingId, "the downloaded file is a package this install accepts")
	})

	t.Run("DLJ-17 Content-Length is set for a bundle larger than the server's write buffer", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		// 256 KiB of hex text: about 128 KiB after compression, far over the
		// few KiB net/http buffers before it would choose chunked encoding.
		var soul strings.Builder
		seed := sha256.Sum256([]byte("soul"))
		for soul.Len() < 256<<10 {
			soul.WriteString(hex.EncodeToString(seed[:]))
			seed = sha256.Sum256(seed[:])
		}
		require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "agents", specSourceID, "SOUL.md"), []byte(soul.String()), 0o600))
		planID, _ := dlReview(t, api)

		got := callPackageDownload(t, api, planID)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		require.Greater(t, len(got.Body), 64<<10)
		require.Equal(t, strconv.Itoa(len(got.Body)), got.Hdr.Get("Content-Length"))
		require.Empty(t, got.Hdr.Get("Transfer-Encoding"))
	})

	t.Run("DLJ-17 each GET builds and audits a fresh export", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		before := readAudit(t, api.homePath)
		require.Equal(t, http.StatusOK, callPackageDownload(t, api, planID).Code)
		require.Equal(t, http.StatusOK, callPackageDownload(t, api, planID).Code)
		require.Len(t, dlAuditExports(t, api.homePath, before), 2)
	})

	t.Run("LJ-33 unknown malformed or expired plan is 409 plan_stale before any disk access", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		expired, _ := dlReview(t, api)
		require.Nil(t, dlRunFolders(t, api.homePath), "the review left no exports folder")
		later := time.Now().Add(time.Hour + omnpkg.PlanTTL)
		packageT5.Now = func() time.Time { return later }
		before := readAudit(t, api.homePath)
		for name, id := range map[string]string{
			"unknown":   "00000000-0000-4000-8000-000000000000",
			"malformed": "not-a-uuid",
			"expired":   expired,
		} {
			got := callPackageDownload(t, api, id)
			requirePackageStatus(t, got, http.StatusConflict, omnpkg.CodePlanStale)
			require.Nil(t, dlRunFolders(t, api.homePath), "%s: no exports folder was created", name)
		}
		require.Empty(t, dlAuditExports(t, api.homePath, before))
	})

	t.Run("DLJ-9 a connection whose deadlines cannot be set is 500 before the export", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		before := readAudit(t, api.homePath)
		path := "/api/v1/packages/export/plan/" + planID + "/file"
		req := packageAuthRequest(t, http.MethodGet, path, nil)
		req.URL.Path = path
		req = req.WithContext(putConfigSnapshot(req.Context(), api.agentLoop.GetConfig()))
		w := httptest.NewRecorder() // deliberately no deadline support (CA ruling 144a)
		packageRouteMux(t, api).ServeHTTP(w, req)
		got := packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
		require.Equal(t, http.StatusInternalServerError, got.Code, "body=%s", got.Body)
		require.Contains(t, string(got.Body), longOpUnsupportedMsg)
		require.Empty(t, dlAuditExports(t, api.homePath, before))
		require.Nil(t, dlRunFolders(t, api.homePath), "no run folder was created")
	})

	t.Run("DLJ-4 a skill the agent uses since the review is 409 plan_stale and a new review downloads", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)

		// After the review: a user skill is installed and the agent now uses
		// it, so the export's capture has one more element (the skill) and
		// the agent requires it: a different shape (DLJ-4).
		skillDir := filepath.Join(api.homePath, "skills", "proofread")
		require.NoError(t, os.MkdirAll(skillDir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
			[]byte("---\nname: proofread\ndescription: Checks spelling and grammar\n---\n# Proofread\n\nRead the draft twice.\n"), 0o600))
		recPath := filepath.Join(api.homePath, "entities", "agents", specSourceID+".json")
		raw, err := os.ReadFile(recPath)
		require.NoError(t, err)
		var rec map[string]any
		require.NoError(t, json.Unmarshal(raw, &rec))
		rec["skills"] = []string{"proofread"}
		raw, err = json.Marshal(rec)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(recPath, raw, 0o600))
		before := readAudit(t, api.homePath)

		got := callPackageDownload(t, api, planID)
		requirePackageStatus(t, got, http.StatusConflict, omnpkg.CodePlanStale)
		require.Empty(t, dlAuditExports(t, api.homePath, before))
		require.Empty(t, dlRunFolders(t, api.homePath))

		// Control: the change itself exports. A new review of the same agent
		// binds the new shape and its link downloads.
		fresh, _ := dlReview(t, api)
		again := callPackageDownload(t, api, fresh)
		require.Equal(t, http.StatusOK, again.Code, "body=%s", again.Body)
		entries := dlAuditExports(t, api.homePath, before)
		require.Len(t, entries, 1)
		require.Equal(t, "agent=1,skill=1", entries[0]["counts"])
	})

	t.Run("LJ-10 an agent removed since the review is 404 agent_not_found", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		require.NoError(t, os.Remove(filepath.Join(api.homePath, "entities", "agents", specSourceID+".json")))
		before := readAudit(t, api.homePath)

		got := callPackageDownload(t, api, planID)
		requirePackageStatus(t, got, http.StatusNotFound, packageCodeAgentNotFound)
		require.Empty(t, dlAuditExports(t, api.homePath, before))
		require.Empty(t, dlRunFolders(t, api.homePath))
	})

	t.Run("LJ-06 audit failure is 500 audit_failed and sends no bundle byte", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		packageT5.AuditWrite = func(string, map[string]string) error { return errAuditFailed }

		got := callPackageDownload(t, api, planID)
		er := requirePackageStatus(t, got, http.StatusInternalServerError, packageCodeAuditFailed)
		// The new tab shows the server's plain error text (spec flow row
		// "Server refuses after the link is pressed"); this is the text the
		// package routes answer for audit_failed.
		require.Equal(t, "the audit log could not be written", er.Error)
		require.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream")
		require.Empty(t, got.Hdr.Get("Content-Disposition"))
		require.False(t, bytes.Contains(got.Body, []byte{0x28, 0xb5, 0x2f, 0xfd}), "no zstd frame: no bundle byte left the server")
		require.Empty(t, dlRunFolders(t, api.homePath))
	})

	t.Run("DLJ-17 Content-Disposition carries the review's file name for one agent and for several", func(t *testing.T) {
		const secondID = "6a1d2b3c-4e5f-4a6b-8c7d-0e1f2a3b4c5d"
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		b1SeedMainWriter(t, api, secondID, "Editor")
		cases := map[string]string{
			"one agent":      `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`,
			"several agents": `{"scope":"agents","agent_ids":["` + specSourceID + `","` + secondID + `"]}`,
		}
		names := map[string]string{}
		for name, body := range cases {
			rev := callPackagePlanCreate(t, api, body)
			require.Equal(t, http.StatusCreated, rev.Code, "%s: body=%s", name, rev.Body)
			m := planMap(t, rev.Body)
			planID, _ := m["plan_id"].(string)
			fileName, _ := m["file_name"].(string)
			require.NotEmpty(t, fileName)

			got := callPackageDownload(t, api, planID)
			require.Equal(t, http.StatusOK, got.Code, "%s: body=%s", name, got.Body)
			disp, params, err := mime.ParseMediaType(got.Hdr.Get("Content-Disposition"))
			require.NoError(t, err, "%s: %q", name, got.Hdr.Get("Content-Disposition"))
			require.Equal(t, "attachment", disp)
			require.Equal(t, fileName, params["filename"], "%s: the browser saves under the review's file name", name)
			names[name] = fileName
		}
		require.NotEqual(t, names["one agent"], names["several agents"], "the two reviews name different files")
	})
}

// TestPackageExportDownload_Guards — LJ-33 on the file route itself: 401
// without sign-in, 503 under developer bypass, 405 for another method, 404
// in the platform edition. The guards answer before the handler.
func TestPackageExportDownload_Guards(t *testing.T) {
	const path = "/api/v1/packages/export/plan/00000000-0000-4000-8000-000000000000/file"
	serve := func(t *testing.T, api *restAPI, req *http.Request) packageHTTP {
		t.Helper()
		w := httptest.NewRecorder()
		packageRouteMux(t, api).ServeHTTP(w, req)
		return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	}

	t.Run("without sign-in is 401", func(t *testing.T) {
		api := packageAPI(t)
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(packageCtx(t))
		require.Equal(t, http.StatusUnauthorized, serve(t, api, req).Code)
	})

	t.Run("under developer bypass is 503", func(t *testing.T) {
		api := packageAPI(t)
		t.Setenv("OMNIPUS_BEARER_TOKEN", "")
		cfg := api.agentLoop.GetConfig()
		cfg.Gateway.DevModeBypass = true
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer dev-mode-bypass-sentinel")
		req = req.WithContext(putConfigSnapshot(packageCtx(t), cfg))
		require.Equal(t, http.StatusServiceUnavailable, serve(t, api, req).Code)
	})

	t.Run("another method is 405", func(t *testing.T) {
		api := packageAPI(t)
		req := packageAuthRequest(t, http.MethodPost, path, nil)
		got := serveRegisteredPackage(t, api, req)
		require.Equal(t, http.StatusMethodNotAllowed, got.Code, "body=%s", got.Body)
	})

	t.Run("platform edition does not register the route (404)", func(t *testing.T) {
		restore := config.SetEdition(config.EditionDesktop)
		t.Cleanup(restore)
		api := packageAPI(t)
		req := packageAuthRequest(t, http.MethodGet, path, nil)
		require.Equal(t, http.StatusNotFound, serve(t, api, req).Code)
	})
}
