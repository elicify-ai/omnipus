//go:build goolm && stdjson

package sandbox_test

// R8 RED tests — ST-28's logging half (Mac macOS re-run, fix round R8):
// "the run log says which platform paths are app-level only" (spec
// skills-tools-redesign-spec.md, row ST-28; the C-25 "Kernel layer" row
// separates what the kernel backend enforces — on macOS, the commands bash
// starts — from what only Omnipus itself checks: its file tools and the
// skill helper runs; Windows, Linux before 5.13 and a failed sandbox are
// app-level only). Today the only start line is the generic "seatbelt
// backend active: hardened-exec children are confined, but the gateway
// process itself is NOT seatbelt-sandboxed ..." — it names no path and no
// app-level-only scope, so the ST-28 leg fails on the log half.
//
// The sentence must be loggable from every platform's start, so the lead's
// steer has the backend put it in a cross-platform file of pkg/sandbox (a
// constant the darwin Apply logs beside the seatbelt line). This test reads
// the wording where the Linux CI leg can see it: it AST-walks the non-test
// Go sources of pkg/sandbox (the resolvepath lint test's pattern) and
// requires one string literal that names the app-level-only paths. Content
// markers are the spec's own words — "app-level only" (C-25), and the two
// gated subjects of ST-28/C-25 ("file tool(s)", "helper") — never the
// backend's proposed exact sentence.
//
// RED today: no literal in pkg/sandbox carries the app-level-only wording.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestSandboxStartLog_NamesAppLevelOnlyPaths is the ST-28 logging pin.
func TestSandboxStartLog_NamesAppLevelOnlyPaths(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	sandboxDir := filepath.Join(filepath.Dir(thisFile)) // pkg/sandbox itself

	entries, err := os.ReadDir(sandboxDir)
	if err != nil {
		t.Fatalf("read dir %s: %v", sandboxDir, err)
	}
	fset := token.NewFileSet()
	var candidates []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(sandboxDir, name)
		file, parseErr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, isLit := n.(*ast.BasicLit)
			if !isLit || lit.Kind != token.STRING {
				return true
			}
			text := strings.ToLower(strings.ReplaceAll(lit.Value, `\"`, `"`))
			for _, raw := range []string{text, strings.Trim(text, "`\"")} {
				saysAppLevelOnly := strings.Contains(raw, "app-level only") || strings.Contains(raw, "app level only")
				namesFileTools := strings.Contains(raw, "file tool")
				namesHelperRuns := strings.Contains(raw, "helper")
				if saysAppLevelOnly && namesFileTools && namesHelperRuns {
					candidates = append(candidates, name+": "+lit.Value)
				}
			}
			return true
		})
	}

	if len(candidates) == 0 {
		t.Fatal("BLOCKED RED (ST-28, C-25 kernel row): no sentence in pkg/sandbox names the paths that are app-level only — " +
			"the run log must say, per platform, that Omnipus's own file tools and skill helper runs are checked by Omnipus itself " +
			"(app-level only), unlike the paths the platform kernel backend enforces; " +
			"the lead's steer puts the sentence in a cross-platform file of this package so a Linux CI leg can check the wording")
	}
	for _, c := range candidates {
		t.Logf("app-level-only wording found: %s", c)
	}
}
