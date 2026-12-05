package channels

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestDynamicServeMuxExactMatch(t *testing.T) {
	dm := newDynamicServeMux()
	dm.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}

func TestDynamicServeMuxSubtreePrefixMatch(t *testing.T) {
	dm := newDynamicServeMux()
	dm.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})

	for _, path := range []string{"/api/", "/api/v1", "/api/v1/resource"} {
		rec := httptest.NewRecorder()
		dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusCreated {
			t.Fatalf("path %q: expected 201, got %d", path, rec.Code)
		}
	}
}

func TestDynamicServeMuxExactOverPrefix(t *testing.T) {
	dm := newDynamicServeMux()
	dm.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	dm.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})

	// Exact match wins
	rec := httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("exact match: expected 200, got %d", rec.Code)
	}

	// Prefix match for sub-paths
	rec = httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("prefix match: expected 201, got %d", rec.Code)
	}
}

func TestDynamicServeMuxLongestPrefixWins(t *testing.T) {
	dm := newDynamicServeMux()
	dm.HandleFunc("/a/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	dm.HandleFunc("/a/b/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})

	rec := httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a/b/c", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("longest prefix: expected 202, got %d", rec.Code)
	}
}

func TestDynamicServeMuxNotFound(t *testing.T) {
	dm := newDynamicServeMux()
	rec := httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nonexistent", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func TestDynamicServeMuxUnhandle(t *testing.T) {
	dm := newDynamicServeMux()
	dm.HandleFunc("/test", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Verify it works before removal
	rec := httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("before unhandle: expected 200, got %d", rec.Code)
	}

	// Remove and verify 404
	dm.Unhandle("/test")
	rec = httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("after unhandle: expected 404, got %d", rec.Code)
	}
}

func TestDynamicServeMuxConcurrent(t *testing.T) {
	dm := newDynamicServeMux()
	dm.HandleFunc("/static", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	var wg sync.WaitGroup
	const goroutines = 50

	// Concurrent Handle/Unhandle
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pattern := "/concurrent"
			if i%2 == 0 {
				dm.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusAccepted)
				})
			} else {
				dm.Unhandle(pattern)
			}
		}(i)
	}

	// Concurrent ServeHTTP
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static", nil))
			// Should not panic; result is either 200 or 404
			_ = rec.Code
		}()
	}

	wg.Wait()
}

func TestDynamicServeMuxHandleUsesHandler(t *testing.T) {
	dm := newDynamicServeMux()

	var called bool
	dm.Handle("/handler", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	rec := httptest.NewRecorder()
	dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/handler", nil))
	if !called {
		t.Fatal("handler was not called")
	}
}

func TestManagerServesHTTPPath(t *testing.T) {
	m := &Manager{}
	if m.ServesHTTPPath("/api/v1/x") {
		t.Fatal("a manager with no mux serves nothing")
	}
	m.mux = newDynamicServeMux()
	m.RegisterHTTPHandler("/api/v1/x", http.NotFoundHandler())
	m.RegisterHTTPHandler("/api/v1/subtree/", http.NotFoundHandler())
	for path, want := range map[string]bool{
		"/api/v1/x":               true,
		"/api/v1/subtree/":        true,
		"/api/v1/subtree/deep":    true,
		"/api/v1/subtree/a/b":     true,
		"/api/v1/y":               false,
		"/api/v1/x/":              false,
		"/api/v1/subtreeish":      false,
		"/api/v1/subtree-sibling": false,
	} {
		if got := m.ServesHTTPPath(path); got != want {
			t.Errorf("ServesHTTPPath(%q) = %v, want %v", path, got, want)
		}
	}
	m.mux.Unhandle("/api/v1/x")
	if m.ServesHTTPPath("/api/v1/x") {
		t.Fatal("an unhandled pattern no longer serves its path")
	}
}

// TestDynamicServeMuxDispatchTable pins ServeHTTP's matching: an exact
// pattern first, then the longest subtree prefix, then the "/" root, and a
// 404 with no match at all.
func TestDynamicServeMuxDispatchTable(t *testing.T) {
	named := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
	}
	build := func(patterns ...string) *dynamicServeMux {
		dm := newDynamicServeMux()
		for _, p := range patterns {
			dm.Handle(p, named(p))
		}
		return dm
	}
	serve := func(dm *dynamicServeMux, path string) (int, string) {
		rec := httptest.NewRecorder()
		dm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code, rec.Body.String()
	}

	withRoot := build("/", "/api/", "/api/v1/sessions", "/api/v1/sessions/",
		"/api/v1/media/", "/api/v1/media/workspace/", "/api/v1/health")
	for path, want := range map[string]string{
		"/api/v1/sessions":          "/api/v1/sessions",
		"/api/v1/sessions/":         "/api/v1/sessions/",
		"/api/v1/sessions/abc":      "/api/v1/sessions/",
		"/api/v1/media/x.png":       "/api/v1/media/",
		"/api/v1/media/workspace/f": "/api/v1/media/workspace/",
		"/api/v1/media/workspace":   "/api/v1/media/",
		"/api/v1/health":            "/api/v1/health",
		"/api/v1/health/sub":        "/api/",
		"/api/v1/sessionsx":         "/api/",
		"/api/v1/unknown":           "/api/",
		"/index.html":               "/",
		"/":                         "/",
	} {
		code, body := serve(withRoot, path)
		if code != http.StatusOK || body != want {
			t.Errorf("%s: got %d %q, want 200 %q", path, code, body, want)
		}
	}

	noRoot := build("/api/v1/sessions/", "/api/v1/health")
	for _, path := range []string{"/", "/api/v1/sessions", "/api/v1/health/", "/other"} {
		if code, body := serve(noRoot, path); code != http.StatusNotFound {
			t.Errorf("%s: got %d %q, want 404", path, code, body)
		}
	}
}

func TestManagerHasPatternUnder(t *testing.T) {
	m := &Manager{}
	if m.HasPatternUnder("/api/v1/auth/") {
		t.Fatal("a manager with no mux has no patterns")
	}
	m.mux = newDynamicServeMux()
	m.RegisterHTTPHandler("/api/v1/auth/login", http.NotFoundHandler())
	m.RegisterHTTPHandler("/api/v1/sessions/", http.NotFoundHandler())
	for prefix, want := range map[string]bool{
		"/api/v1/auth/":     true,
		"/api/v1/":          true,
		"/api/v1/sessions/": true,
		"/api/v1/authx/":    false,
		"/api/v1/edition/":  false,
	} {
		if got := m.HasPatternUnder(prefix); got != want {
			t.Errorf("HasPatternUnder(%q) = %v, want %v", prefix, got, want)
		}
	}
}
