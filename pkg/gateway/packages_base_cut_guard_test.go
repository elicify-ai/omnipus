package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// not-wire-format: test-only inventory captured from actual gateway registration.
// RegisterHTTPHandler still installs every production handler on the real mux.
type baseCutRegistrar struct {
	mux      *http.ServeMux
	chain    http.Handler
	patterns []string
}

func (r *baseCutRegistrar) RegisterHTTPHandler(pattern string, handler http.Handler) {
	r.mux.Handle(pattern, handler)
	if strings.HasPrefix(pattern, "/api/v1/packages/") {
		r.patterns = append(r.patterns, pattern)
	}
}

func (r *baseCutRegistrar) registeredPath(path string) string {
	var found string
	for _, pattern := range r.patterns {
		if path == pattern || (strings.HasSuffix(pattern, "/") && strings.HasPrefix(path, pattern)) {
			if len(pattern) > len(found) {
				found = pattern
			}
		}
	}
	return found
}

// not-wire-format: contract metadata used to prepare valid route probes, not a
// hand-maintained route list or an HTTP carrier.
type baseCutOperation struct {
	id, method, path, registration string
	status                         int
}

// baseCutOperations walks the actual registration roots. Their child methods
// and paths come from OpenAPI because the gateway registers subtrees, not a
// complete method/path table. Missing coverage in either direction is fatal.
func baseCutOperations(t *testing.T, r *baseCutRegistrar) []baseCutOperation {
	t.Helper()
	require.NotEmpty(t, r.patterns, "BASE-19: real gateway registered no package routes")
	raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "openapi.yaml"))
	require.NoError(t, err)
	// not-wire-format: partial OpenAPI document, never served as an API answer.
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	byRegistration := map[string][]baseCutOperation{}
	for path, methods := range doc.Paths {
		if !strings.HasPrefix(path, "/packages/") {
			continue
		}
		for method, node := range methods {
			switch method {
			case "get", "post", "delete", "put", "patch", "head", "options", "trace":
			default:
				continue // Path-item parameters are not operations.
			}
			var op struct {
				ID        string               `yaml:"operationId"`
				Responses map[string]yaml.Node `yaml:"responses"`
			}
			require.NoError(t, node.Decode(&op))
			require.NotEmpty(t, op.ID, "BASE-19: unnamed operation %s %s", method, path)
			fullPath := "/api/v1" + path
			registration := r.registeredPath(fullPath)
			require.NotEmpty(t, registration, "BASE-19: contract operation %s %s has no registered handler", method, fullPath)
			status := 0
			for code := range op.Responses {
				n, err := strconv.Atoi(code)
				if err == nil && n >= 200 && n < 300 && (status == 0 || n < status) {
					status = n
				}
			}
			require.NotZero(t, status, "BASE-19: operation %s has no success response", op.ID)
			byRegistration[registration] = append(byRegistration[registration], baseCutOperation{
				id: op.ID, method: strings.ToUpper(method), path: fullPath, registration: registration, status: status,
			})
		}
	}
	var operations []baseCutOperation
	sort.Strings(r.patterns)
	for _, pattern := range r.patterns {
		ops := byRegistration[pattern]
		require.NotEmpty(t, ops, "BASE-19: registered package route %s has no contract operation/probe", pattern)
		sort.Slice(ops, func(i, j int) bool { return ops[i].method+ops[i].path < ops[j].method+ops[j].path })
		operations = append(operations, ops...)
	}
	require.NotEmpty(t, operations, "BASE-19: refusing an empty route sweep")
	return operations
}

// baseCutCheck is shared by the real cut sweep and the always-on control. It
// dispatches the registered handler; a wrong-code 501 is not accepted either.
func baseCutCheck(r *baseCutRegistrar, req *http.Request) (packageHTTP, error) {
	if r.registeredPath(req.URL.Path) == "" {
		return packageHTTP{}, fmt.Errorf("BASE-19: probe has no registered package route: %s %s", req.Method, req.URL.Path)
	}
	w := newPackageDeadlineRecorder()
	chain := r.chain
	if chain == nil {
		chain = r.mux
	}
	chain.ServeHTTP(w, req)
	got := packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	var answer gen.ErrorResponse
	if got.Code >= 400 {
		if err := json.Unmarshal(got.Body, &answer); err != nil {
			return got, fmt.Errorf("BASE-19: %s %s returned unreadable error JSON: %w", req.Method, req.URL.Path, err)
		}
	}
	code := packageErrCode(answer)
	if got.Code == http.StatusNotImplemented || code == omnpkg.CodeNotBuilt {
		return got, fmt.Errorf("BASE-19: registered %s %s answers %d %s", req.Method, req.URL.Path, got.Code, code)
	}
	return got, nil
}

// TestBaseNoStubAtCut is spec-base BASE-19 / S-21 (CA208). Its oracle is
// "at the cut no stub remains", not whatever the current handler returns.
func TestBaseNoStubAtCut(t *testing.T) {
	if os.Getenv("OMNIPUS_CUT_CHECK") != "1" {
		t.Skip("BASE-19 cut-only guard: CI at the cut must set OMNIPUS_CUT_CHECK=1; positive control always runs separately")
	}
	api := packageAPI(t)
	inventory := &baseCutRegistrar{mux: http.NewServeMux()}
	api.registerAdditionalEndpoints(inventory)
	for _, op := range baseCutOperations(t, inventory) {
		modes := []string{"new"}
		if op.id == "applyPackageImport" {
			modes = []string{"new", "replace", "merge"}
		}
		for _, mode := range modes {
			t.Run(op.method+" "+op.path+" "+mode, func(t *testing.T) {
				f := newB8GatewayFixture(t, false)
				r := &baseCutRegistrar{mux: http.NewServeMux()}
				f.api.registerAdditionalEndpoints(r)
				r.chain = buildProductionMiddlewareChain(f.api, r.mux)
				require.Equal(t, inventory.patterns, baseCutSortedPatterns(r), "BASE-19: fixture must exercise the inventoried gateway registrations")
				req := baseCutRequest(t, f, op, mode)
				got, err := baseCutCheck(r, req)
				if err != nil {
					t.Error(err)
					return
				}
				require.Equal(t, op.status, got.Code, "BASE-19: probe must reach valid operation %s, not an auth/method/state refusal; body=%s", op.id, got.Body)
				if op.id == "applyPackageImport" {
					baseCutRequireSkillAction(t, got, mode)
				}
				t.Logf("BASE-19 checked registration=%s request=%s %s status=%d mode=%s", op.registration, req.Method, req.URL.Path, got.Code, mode)
			})
		}
	}
}

func baseCutSortedPatterns(r *baseCutRegistrar) []string {
	sort.Strings(r.patterns)
	return r.patterns
}

// Positive and nonstub controls are deliberately not gated by CUT_CHECK.
// They exercise the checker with a registered test route, never a fake real route.
func TestBaseNoStubAtCut_PositiveControl(t *testing.T) {
	for _, stub := range []bool{true, false} {
		t.Run(fmt.Sprintf("registered_stub_%t", stub), func(t *testing.T) {
			r := &baseCutRegistrar{mux: http.NewServeMux()}
			const path = "/api/v1/packages/cut-control"
			r.RegisterHTTPHandler(path, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if stub {
					writePackageError(w, packageErr(omnpkg.CodeNotBuilt), nil)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			require.Equal(t, []string{path}, r.patterns)
			got, err := baseCutCheck(r, httptest.NewRequest(http.MethodGet, path, nil))
			if stub {
				require.EqualError(t, err, "BASE-19: registered GET /api/v1/packages/cut-control answers 501 not_built")
				require.Equal(t, http.StatusNotImplemented, got.Code)
				return
			}
			require.NoError(t, err, "the checker must not invent a stub for a working route")
			require.Equal(t, http.StatusNoContent, got.Code)
		})
	}
}
