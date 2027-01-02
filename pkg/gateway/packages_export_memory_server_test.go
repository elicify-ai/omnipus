package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/stretchr/testify/require"
)

// Each fixture owns a distinct on-disk installation and actual HTTP listener.
// Calls pass through the registered endpoints, cookie auth and CSRF middleware.
// No package engine, catalog, file encoder or apply seam is installed.
type exportMemoryServer struct {
	api    *restAPI
	server *httptest.Server
	cookie string
}

func newExportMemoryServer(t *testing.T) exportMemoryServer {
	t.Helper()
	api := packageAPI(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	const account = "export-memory-owner"
	api.agentLoop.GetConfig().Gateway.Users = []config.UserConfig{{Username: account}}
	cookie := bindingSession(t, api, account)
	server := httptest.NewServer(buildProductionMiddlewareChain(api, packageRouteMux(t, api)))
	t.Cleanup(server.Close)
	return exportMemoryServer{api: api, server: server, cookie: cookie}
}

func (s exportMemoryServer) call(t *testing.T, method, path, contentType string, raw []byte) packageHTTP {
	t.Helper()
	req, err := http.NewRequestWithContext(packageCtx(t), method, s.server.URL+path, bytes.NewReader(raw))
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: s.cookie})
	req.AddCookie(&http.Cookie{Name: "csrf", Value: "export-memory-csrf"})
	req.Header.Set("X-Csrf-Token", "export-memory-csrf")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := s.server.Client().Do(req)
	require.NoError(t, err, "%s %s must finish on the real server", method, path)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err, "read complete %s %s response", method, path)
	return packageHTTP{Code: resp.StatusCode, Body: body, Hdr: resp.Header}
}

func (s exportMemoryServer) seedAgent(t *testing.T, id, name, customHome string) string {
	t.Helper()
	seedListedAgent(t, s.api, config.AgentConfig{ID: id, Name: name, Type: config.AgentTypeCustom, Home: customHome})
	if customHome != "" {
		reviewWriteFile(t, filepath.Join(customHome, "SOUL.md"), "Answer in rhyme.\n")
		return customHome
	}
	return filepath.Join(s.api.homePath, "agents", id)
}

func (s exportMemoryServer) review(t *testing.T, selection gen.PackageExportPlanRequest) gen.PackageExportPlan {
	t.Helper()
	got := s.call(t, http.MethodPost, "/api/v1/packages/export/plan", "application/json", b8JSON(t, selection))
	require.Equal(t, http.StatusCreated, got.Code, "review selected scope %q; body=%s", selection.Scope, got.Body)
	var plan gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &plan))
	require.Equal(t, string(selection.Scope), string(plan.Scope), "review must use the requested scope")
	return plan
}

func (s exportMemoryServer) download(t *testing.T, plan gen.PackageExportPlan) []byte {
	t.Helper()
	got := s.call(t, http.MethodGet, "/api/v1/packages/export/plan/"+plan.PlanId.String()+"/file", "", nil)
	planIDRequireDownload(t, got, plan.FileName)
	return got.Body
}

func exportMemoryEverything() gen.PackageExportPlanRequest {
	return gen.PackageExportPlanRequest{Scope: "everything", AgentIds: []string{}}
}

// In Everything scope, exclude the unavailable items the server reported,
// rather than inventing exclusion references in the fixture.
func exportMemoryUnavailable(catalog gen.PackageCatalog, kinds ...string) *[]gen.PackageElementRef {
	var exclude []gen.PackageElementRef
	for _, row := range catalog.Items {
		if slices.Contains(kinds, row.Kind) && !row.Exportable {
			exclude = append(exclude, gen.PackageElementRef{Type: row.Kind, Id: row.Id})
		}
	}
	if len(exclude) == 0 {
		return nil
	}
	return &exclude
}

func exportMemoryTypes(values ...gen.PackageExportPlanRequestTypes) *[]gen.PackageExportPlanRequestTypes {
	// Use a non-nil empty array to request no owned parts explicitly.
	types := append([]gen.PackageExportPlanRequestTypes{}, values...)
	return &types
}

// These are exact independent facts, selected to be distinguishable when
// recalled with the common search word. Expected file bytes are fixture input.
type exportMemoryFact struct{ id, body string }

var (
	exportMemoryFactOne    = exportMemoryFact{"amber-finch", "Cedarwatch: the amber finch lives beside the lighthouse.\n"}
	exportMemoryFactTwo    = exportMemoryFact{"violet-kite", "Cedarwatch: the violet kite crossed the sandstone ridge.\n"}
	exportMemorySharedFact = exportMemoryFact{"shared-observatory", "Cedarwatch: the team's observatory opens on Tuesdays.\n"}
)

func seedExportMemoryNote(t *testing.T, room memrooms.Room, author string, fact exportMemoryFact) []byte {
	t.Helper()
	room, err := memrooms.EnsureRoom(room)
	require.NoError(t, err)
	require.NoError(t, memrooms.WriteMemoryFile(room.MemoriesDir, memrooms.MemoryFile{
		Frontmatter: memrooms.MemoryFrontmatter{
			ID: fact.id, Title: fact.id, Type: memrooms.MemoryTypeFact, Status: memrooms.MemoryStatusActive,
			Author: author, BornIn: "export-memory-test-session",
		},
		Body: fact.body,
	}))
	raw, err := os.ReadFile(filepath.Join(room.MemoriesDir, fact.id+".md"))
	require.NoError(t, err, "fixture bytes must exist on the source disk")
	return raw
}

// #1094 B5 D5-1: the archive layout is separate from the on-disk room layout.
func exportMemoryArchiveNote(ownerKind, id string, f exportMemoryFact) string {
	return "omnipus/memory/" + ownerKind + "/" + id + "/memories/" + f.id + ".md"
}

func exportMemoryArchiveFiles(files map[string][]byte) map[string][]byte {
	memory := make(map[string][]byte)
	for name, raw := range files {
		if strings.HasPrefix(name, "omnipus/memory/") {
			memory[name] = raw
		}
	}
	return memory
}

// The same inputs a user has after choosing an agent: the root comes from
// the server's actual catalog; memory is requested only if that agent's
// offered, exportable row is selected, using the catalog's own include option.
func exportMemoryPick(t *testing.T, catalog gen.PackageCatalog, agentID string) gen.PackageExportPlanRequest {
	t.Helper()
	root := exportMemoryRoot(t, catalog, "agent", agentID)
	request := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{root.Id}, Types: exportMemoryTypes()}
	for _, row := range exportMemoryRows(catalog, "agent:"+root.Id) {
		if !row.exportable {
			continue
		}
		for _, kind := range catalog.Kinds {
			if kind.Kind == "agent_memory" && kind.IncludeOption != nil {
				request.Types = exportMemoryTypes(gen.PackageExportPlanRequestTypes(*kind.IncludeOption))
				return request
			}
		}
		t.Fatal("BLOCKED: listed memory has no Include option — required by #1094 FR-8")
	}
	return request
}
