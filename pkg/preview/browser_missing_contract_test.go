// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

// RED tests — Office preview redesign #2054, lane B backend, stage 2, R2.9 +
// Chief Architect ruling Q3: the MediaPreview unavailable_reason enum gains
// "browser_missing" for "no browser on this machine", contract-first (schema
// and hand-synced copies first, then the regenerated artifacts, then the Go
// consumer constant).
//
// RED expectation (baseline f5fa94e1d): the value exists nowhere — the four
// renderer/storage values are the whole enum — so every assertion below fails
// on the baseline.
//
// Traces to: R2.9 (contract-first enum extension, one atomic commit),
// T2.5 (contract test over the regenerated Go + TS types), ruling Q3.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// contractEnum extracts the enum value list that belongs to the
// unavailable_reason property of a MediaPreview YAML copy. Only that one
// property is matched, so a second unrelated enum in the file cannot satisfy
// the assertion.
func contractEnum(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	requireFileExists(t, path, err)
	re := regexp.MustCompile(`(?s)unavailable_reason:.*?enum:\n((?:\s+- [a-z_]+\n)+)`)
	m := re.FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s: no unavailable_reason enum block found (instrument check: the contract file must carry the enum this test pins)", path)
	}
	var values []string
	for _, line := range strings.Split(string(m[1]), "\n") {
		line = strings.TrimSpace(line)
		if after, found := strings.CutPrefix(line, "- "); found {
			values = append(values, after)
		}
	}
	return values
}

func requireFileExists(t *testing.T, path string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("BLOCKED: %s not readable (%v) — required by Office #2054 R2.9 (contracts/components/schemas/MediaPreview.yaml)", path, err)
	}
}

// repoRootFromPreview walks up from this package directory (pkg/preview) to
// the repository root the same way pkg/tools' retired-tools gate does.
func repoRootFromPreview(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if dir == filepath.Dir(dir) {
			t.Fatal("repository root (go.mod) not found above pkg/preview")
		}
	}
}

// existingReasonValues are the four values today's enum carries; stage 2 must
// keep every one of them (R2.9 gains one value; none is renamed or dropped).
var existingReasonValues = []string{"renderer_missing", "renderer_damaged", "renderer_failed", "storage_failed"}

// browserMissingReason is the contract value for "no browser on this machine"
// (Chief Architect ruling Q3, same shape as the existing renderer_missing),
// pinned as the literal from the ruling so this file compiles before the
// implementation adds the Go reason constant the last test below requires.
const browserMissingReason = "browser_missing"

func TestBrowserMissing_ValueInEveryUnavailableReasonCopy(t *testing.T) {
	root := repoRootFromPreview(t)
	copies := []struct {
		name string
		path string
	}{
		{"contracts/components/schemas/MediaPreview.yaml", filepath.Join(root, "contracts", "components", "schemas", "MediaPreview.yaml")},
		{"contracts/asyncapi.yaml (inline copy, keep-in-sync-by-hand)", filepath.Join(root, "contracts", "asyncapi.yaml")},
		{"pkg/gateway/inboundschemas/MediaPreview.yaml", filepath.Join(root, "pkg", "gateway", "inboundschemas", "MediaPreview.yaml")},
	}
	for _, tc := range copies {
		t.Run(tc.name, func(t *testing.T) {
			values := contractEnum(t, tc.path)
			got := map[string]bool{}
			for _, v := range values {
				got[v] = true
			}
			for _, want := range existingReasonValues {
				requireContains(t, values, want,
					"existing reason "+want+" must stay (R2.9 adds one value, none is renamed)")
			}
			if !got[browserMissingReason] {
				t.Fatalf("unavailable_reason enum in %s does not carry %q; got %v — ruling Q3 names browser_missing for \"no browser on this machine\", contract-first (R2.9)", tc.name, browserMissingReason, values)
			}
		})
	}
}

func requireContains(t *testing.T, values []string, want, msg string) {
	t.Helper()
	for _, v := range values {
		if v == want {
			return
		}
	}
	t.Fatalf("%s: %q missing from %v", msg, want, values)
}

// TestBrowserMissing_SchemaDescribesTheValue pins R2.9's "gains one new value
// for 'no browser on this machine'": the enum's description must explain the
// new value the way it explains the renderer ones (the person-facing card
// builds on these sentences).
func TestBrowserMissing_SchemaDescribesTheValue(t *testing.T) {
	root := repoRootFromPreview(t)
	data, err := os.ReadFile(filepath.Join(root, "contracts", "components", "schemas", "MediaPreview.yaml"))
	requireFileExists(t, "contracts/components/schemas/MediaPreview.yaml", err)
	block := regexp.MustCompile(`(?s)unavailable_reason:.*`)
	m := block.FindSubmatch(data)
	if m == nil {
		t.Fatal("contracts/components/schemas/MediaPreview.yaml: unavailable_reason block not found (instrument check)")
	}
	description := string(m[0])
	if !strings.Contains(description, "browser_missing") {
		t.Fatal("the unavailable_reason enum value browser_missing is not described in the schema — R2.9 requires the value documented for \"no browser on this machine\" before any code uses it")
	}
	if !strings.Contains(strings.ToLower(description), "browser") {
		t.Fatal("the unavailable_reason description does not mention the browser — the value's description must say what browser_missing means (R2.9)")
	}
}

// TestBrowserMissing_GeneratedTypesCarryTheValue pins T2.5's "regenerated, not
// hand-written": every generated artifact the SPA and the gateway build from
// the contract must carry the new value after regeneration.
func TestBrowserMissing_GeneratedTypesCarryTheValue(t *testing.T) {
	if _, err := os.Stat(filepath.Join(repoRootFromPreview(t), "src", "lib", "api", "generated")); err != nil {
		t.Skip("SPA generated types not present in this checkout")
	}
	root := repoRootFromPreview(t)
	generated := []string{
		filepath.Join(root, "src", "lib", "api", "generated", "ws-schemas.ts"),
		filepath.Join(root, "src", "lib", "api", "generated", "_asyncapi-zod-schemas.generated.ts"),
		filepath.Join(root, "src", "lib", "api", "generated", "asyncapi-types.ts"),
		filepath.Join(root, "src", "lib", "api", "generated", "schemas.ts"),
	}
	for _, path := range generated {
		data, err := os.ReadFile(path)
		requireFileExists(t, path, err)
		if !strings.Contains(string(data), `"browser_missing"`) {
			t.Fatalf("%s does not carry \"browser_missing\" — regenerate the contracts (scripts/gen-contracts.sh) after the schema change; the generated artifact must never be hand-edited (R2.9, Constraint #8)", filepath.Base(path))
		}
	}
}

// TestBrowserMissing_GoReasonConstantExists pins the Go consumer side: the
// service package declares the value where its sibling renderer reasons live
// (service.go's "Rendering outcome reasons" block), so the record emitted on
// the no-browser path carries exactly the contract value.
func TestBrowserMissing_GoReasonConstantExists(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	re := regexp.MustCompile(`= "browser_missing"`)
	found := false
	entries, err := os.ReadDir(wd)
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(wd, e.Name()))
		if readErr != nil {
			t.Fatalf("read %s: %v", e.Name(), readErr)
		}
		if re.Match(data) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no non-test Go file in pkg/preview declares the reason value \"browser_missing\" — add the stage-2 reason constant next to ReasonRendererMissing (service.go) so the no-browser record carries the contract value (R2.5, ruling Q3)")
	}
}
