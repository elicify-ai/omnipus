// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package tools — FR-034 lint deliverable (ADR-046 US-2). Modeled on
// pkg/channels/webhook_signature_test.go's AST-walk pattern.

package tools

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// allowlistedRawFSFiles are the pkg/tools/*.go files (top-level package)
// permitted to call a raw os.Open/OpenFile/ReadFile/WriteFile/ReadDir/
// Remove/RemoveAll/MkdirAll or filepath.EvalSymlinks directly, because none
// of them is a path-taking TOOL's Execute path resolving a caller-supplied
// "path" argument without going through ResolvePath — FR-034's actual
// target.
var allowlistedRawFSFiles = map[string]string{
	"resolvepath.go": "the sanctioned I/O layer itself — PathHandle's methods " +
		"(and their host-mode branches) are the only place raw os/os.Root I/O may live.",
	"filesystem.go": "resolveAbsPath's own filepath.EvalSymlinks call, used " +
		"only by guardMetadataPath (the agents/<id>/(SOUL|HEARTBEAT|MEMORY|" +
		"AGENT).md fail-closed guard) to resolve a caller-supplied path " +
		"argument for a basename match BEFORE the real ResolvePath-backed " +
		"I/O runs — it performs no data I/O itself and cannot grant " +
		"filesystem access on its own.",
	"skills_install.go": "installs into the GLOBAL, identifier-validated " +
		"skills registry ($OMNIPUS_HOME/skills/<slug>/) — a fixed, install-" +
		"wide directory the tool's own doc comment explicitly says is " +
		"'NOT routed through ResolvePath' (ResolvePath resolves a per-turn " +
		"WorkDir; this is always the same global directory, never a caller-" +
		"supplied \"path\" argument), so there is no per-turn confinement " +
		"decision for FR-034 to enforce here at all.",
	"normalization.go": "stores TOOL-RETURNED inline base64 media at a " +
		"system-computed temp/uploads path (media.TempDir() or the session " +
		"uploads dir) — never a caller-supplied \"path\" tool argument.",
	"mcp_tool.go": "stores MCP-returned inline media at a system-computed " +
		"temp path (media.TempDir()) — same non-path-argument shape as " +
		"normalization.go.",
	"path_audit.go": "canonicalDeniedPath's EvalSymlinks call is best-effort " +
		"AUDIT-LOG string canonicalization of a path ResolvePath has ALREADY " +
		"denied — it performs no data I/O and cannot itself grant filesystem " +
		"access.",
}

// allowlistedRawFSFilesBrowser is allowlistedRawFSFiles' counterpart for
// pkg/tools/browser/*.go (item #9, ADR-046 P1 review: FR-034's AST walk
// originally scanned only the top-level pkg/tools package; browser_screenshot
// (browser/tools.go) is the one path-taking tool in this subpackage and it
// already routes through tools.ResolvePath, so recursing here adds real
// coverage rather than immediately needing a browser/tools.go entry).
var allowlistedRawFSFilesBrowser = map[string]string{
	"manager_local_startup.go": "local browser startup creates only cfg.ProfileDir, " +
		"the operator-configured profile directory; extracted from manager.go, " +
		"with no caller-supplied path tool argument or per-turn workspace access.",
	"pool_retirement.go": "retirement removes only markerPathFor(key), a browser " +
		"ownership marker computed from homeDir and the validated browsing key; " +
		"extracted from pool.go, never a caller-supplied path tool argument.",
	"profile_launch_lock.go": "creates the parent of a sibling launch lock derived " +
		"only from the immutable operator-configured browser profile identity; " +
		"this coordinates launch and deletion, not per-turn file access.",
	"installer.go": "downloads and unpacks the pinned Chromium build into a " +
		"system-managed, version-keyed install directory " +
		"($OMNIPUS_HOME/browser/<version>/) driven entirely by the pinned " +
		"version string and the install root — never a caller-supplied " +
		"\"path\" tool argument.",
	"manager.go": "manages the browser's own operator-configured profile " +
		"directory (cfg.ProfileDir) lifecycle (create on start, clean on " +
		"shutdown) — never a caller-supplied \"path\" tool argument; " +
		"browser_screenshot (tools.go), the one path-taking tool in this " +
		"package, already routes through tools.ResolvePath.",
	"coordinator.go": "the ADR-043 shared-Chrome BrowserCoordinator singleton " +
		"(not a Tool) — its only raw I/O targets are the operator-configured " +
		"Chrome profile dir (cfg.ProfileDir, same category as manager.go: " +
		"MkdirAll on launch, stale-singleton cleanup) and the process-global " +
		"ownership marker at $OMNIPUS_HOME/browser/shared-chrome.pid " +
		"(system-computed from homeDir, never a caller-supplied \"path\" " +
		"argument). ResolvePath resolves a per-turn agent WorkDir; these are " +
		"process-wide singleton coordination paths with no per-turn " +
		"confinement decision to enforce.",
	"coordinator_lock_unix.go": "CRIT-001's cross-process flock helpers " +
		"(acquireLaunchLock/releaseLaunchLock) for the shared-Chrome " +
		"single-launch lock — operate exclusively on coordinator.go's " +
		"lockPath(), itself filepath.Join(cfg.ProfileDir, \"shared-chrome.lock\"): " +
		"the same operator-configured, system-computed profile dir already " +
		"allowlisted for coordinator.go, never a caller-supplied \"path\" " +
		"tool argument.",
	"coordinator_lock_other.go": "the non-Unix (O_EXCL-based) variant of the " +
		"same CRIT-001 single-launch lock helpers as coordinator_lock_unix.go " +
		"— same lockPath() (cfg.ProfileDir) origin, same justification.",
	"pool.go": "the ADR-075 per-workspace BrowserPool (not a Tool) — the " +
		"multi-workspace successor to coordinator.go and inheriting its " +
		"justification exactly. Every raw call here targets one of two " +
		"system-computed roots and nothing else: the workspace's profile " +
		"directory under profileRoot() (MkdirAll on launch, RemoveAll only " +
		"in DeleteProfile), and the per-key ownership marker " +
		"$OMNIPUS_HOME/browser/ws-<id>.pid (markerPathFor / ReconcileMarkers), " +
		"the same category as coordinator.go's shared-chrome.pid. Both are " +
		"derived from homeDir plus BrowsingKey.ProfileSegment(), which is " +
		"\"ws-\" + a system-minted workspace id — never a caller-supplied " +
		"\"path\" tool argument — and ProfileDirFor additionally refuses any " +
		"segment that is not a single clean path element. ResolvePath resolves " +
		"a per-turn agent WorkDir; these are process-wide browser-lifecycle " +
		"paths with no per-turn confinement decision to enforce.",
	// Whole-file exemption, accepted by the PM on 2026-12-05 as a recorded exception: it covers exactly three raw calls
	// on the system-computed Chrome profile folder (MkdirAll, MkdirTemp, RemoveAll). A fourth raw call here needs a reviewer.
	"office_render.go": "the Office page-picture renderer (not a Tool): its only raw " +
		"I/O is the fresh per-call Chrome profile folder. officeRenderProfileDir " +
		"does MkdirAll of <dir of the operator-configured cfg.ProfileDir>/office-render " +
		"and a MkdirTemp child, and Render RemoveAlls only that child. Both paths " +
		"are system-computed from the profile configuration, never a caller-supplied " +
		"\"path\" tool argument; the file contents come in as bytes the gateway " +
		"already authorized. Same profile-directory category as manager.go and trim.go.",
	"trim.go": "ADR-075 FR-072..074 profile cache trimming (not a Tool). Its " +
		"RemoveAll targets are computed by trimAllowListPaths as " +
		"<profile dir> joined with entries from the fixed trimAllowList " +
		"literal (Default/Cache, Default/Code Cache, …); its ReadDir calls " +
		"enumerate that same profile dir and profileRoot(). Nothing here " +
		"reads a caller-supplied \"path\" tool argument, and the allow-list " +
		"is a compile-time constant, so the set of deletable paths cannot " +
		"widen at runtime. Same profile-directory category as manager.go.",
}

// allowlistedRawFSFuncsBrowser limits an exemption to named functions of a
// file instead of the whole file. Only a raw call inside one of these
// functions is allowed; every other function of the file — a newly added one
// included — is scanned like any other file.
var allowlistedRawFSFuncsBrowser = map[string]map[string]bool{
	// The staging folder of downloads (not a Tool):
	// <browser profile>/omnipus-downloads, where Chrome writes a download
	// before it is complete. No function here takes a destination. The one
	// ReadDir in clearLeftDownloads lists the profiles under profileRoot();
	// every other raw call targets the staging folder of such a profile or
	// of the operator-configured cfg.ProfileDir, or a file in it named by
	// the id Chrome gave the download. The name that a website suggests is
	// never part of these paths, nor is a caller-supplied "path" tool
	// argument. Same profile-directory category as manager.go and trim.go.
	"downloads_staging.go": {
		"clearLeftDownloads": true,
		"makeStaging":        true,
		"openStaged":         true,
		"removeStagedFile":   true,
	},
}

// bannedOSFuncs is the FR-034 banned-call list for the "os" package
// selector. Deliberately excludes Stat/Lstat (metadata-only, not data
// access) — the spec's own wording enumerates exactly these eight.
var bannedOSFuncs = map[string]bool{
	"Open":      true,
	"OpenFile":  true,
	"ReadFile":  true,
	"WriteFile": true,
	"ReadDir":   true,
	"Remove":    true,
	"RemoveAll": true,
	"MkdirAll":  true,
}

// scanDirForRawFSIO AST-walks every non-test .go file directly inside dir
// (no further recursion) that is not named in allowlist, and reports every
// raw os.<bannedOSFuncs> or filepath.EvalSymlinks call found as a FR-034
// violation string ("<file>:<line>: ..."). Calls inside a function named in
// funcExemptions[file] are allowed; every other call in that file is reported.
func scanDirForRawFSIO(t *testing.T, dir string, allowlist map[string]string, funcExemptions map[string]map[string]bool) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}

	fset := token.NewFileSet()
	var violations []string

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if _, allowed := allowlist[name]; allowed {
			continue
		}

		path := filepath.Join(dir, name)
		file, parseErr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}

		violations = append(violations, scanFileForRawFSIO(fset, name, file, funcExemptions[name])...)
	}

	return violations
}

// scanFileForRawFSIO reports every raw os.<bannedOSFuncs> or
// filepath.EvalSymlinks call in file that is not inside a function named in
// allowedFuncs (nil or empty allows no function). filename names the file in
// each violation.
func scanFileForRawFSIO(fset *token.FileSet, filename string, file *ast.File, allowedFuncs map[string]bool) []string {
	var declarations []*ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			declarations = append(declarations, fn)
		}
	}
	enclosingFunc := func(pos token.Pos) string {
		for _, fn := range declarations {
			if fn.Pos() <= pos && pos <= fn.End() {
				return fn.Name.Name
			}
		}
		return ""
	}

	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel == nil {
			return true
		}
		pkgIdent, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if allowedFuncs[enclosingFunc(call.Pos())] {
			return true
		}
		switch pkgIdent.Name {
		case "os":
			if bannedOSFuncs[sel.Sel.Name] {
				pos := fset.Position(call.Pos())
				violations = append(violations, fmt.Sprintf(
					"%s:%d: direct os.%s call outside ResolvePath — route through ResolvePath+PathHandle instead",
					filename, pos.Line, sel.Sel.Name,
				))
			}
		case "filepath":
			if sel.Sel.Name == "EvalSymlinks" {
				pos := fset.Position(call.Pos())
				violations = append(violations, fmt.Sprintf(
					"%s:%d: direct filepath.EvalSymlinks call outside ResolvePath — route through ResolvePath+PathHandle instead",
					filename, pos.Line,
				))
			}
		}
		return true
	})
	return violations
}

// TestFSTools_NoDirectFilesystemIO is the FR-034 lint deliverable: every
// path-taking tool in pkg/tools (and, per item #9 of the ADR-046 P1 review,
// pkg/tools/browser) must resolve through ResolvePath (and do I/O via the
// os.Root-backed PathHandle it returns) rather than gluing a raw
// os.Open/OpenFile/ReadFile/WriteFile/ReadDir/Remove/RemoveAll/MkdirAll or
// filepath.EvalSymlinks call directly onto a caller-supplied path — the
// exact CWE-357 TOCTOU shape ResolvePath exists to close (ADR-046 US-2).
func TestFSTools_NoDirectFilesystemIO(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	toolsDir := filepath.Dir(thisFile)
	browserDir := filepath.Join(toolsDir, "browser")

	violations := make([]string, 0, 2)
	violations = append(violations, scanDirForRawFSIO(t, toolsDir, allowlistedRawFSFiles, nil)...)
	violations = append(violations, scanDirForRawFSIO(t, browserDir, allowlistedRawFSFilesBrowser, allowlistedRawFSFuncsBrowser)...)

	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf(
			"FR-034: path-taking tool(s) bypass the mandatory ResolvePath chokepoint:\n  %s",
			strings.Join(violations, "\n  "),
		)
	}
}

// TestFSTools_DownloadsStagingExemptionIsFunctionScoped — the downloads
// staging exemption names the functions that do its raw file calls today.
// Those calls stay allowed, while a raw call in any other function of the
// same file — a newly added function included — is reported like a raw call
// in any other file.
func TestFSTools_DownloadsStagingExemptionIsFunctionScoped(t *testing.T) {
	today := `package browser

import "os"

func (p *BrowserPool) clearLeftDownloads() {
	_, _ = os.ReadDir("/profile")
	_ = os.RemoveAll("/profile/staging")
}

func makeStaging(staging string) error {
	_ = os.RemoveAll(staging)
	return os.MkdirAll(staging, 0o700)
}

func (d *downloads) removeStaged() {}

func openStaged(staged string) (*os.File, error) {
	return os.Open(staged)
}

func removeStagedFile(staged string) error {
	return os.Remove(staged)
}
`
	scan := func(source string) []string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "downloads_staging.go"), []byte(source), 0o600); err != nil {
			t.Fatalf("write the sample downloads_staging.go: %v", err)
		}
		return scanDirForRawFSIO(t, dir, allowlistedRawFSFilesBrowser, allowlistedRawFSFuncsBrowser)
	}

	if violations := scan(today); len(violations) != 0 {
		t.Fatalf("the functions that do the staging file's raw calls today must stay allowed, got: %v", violations)
	}

	withNewFunction := today + `
func freshlyAdded(staged string) ([]byte, error) {
	return os.ReadFile(staged)
}
`
	violations := scan(withNewFunction)
	if len(violations) != 1 {
		t.Fatalf("a raw call in a new function of downloads_staging.go must be reported once, got: %v", violations)
	}
	line := strings.Count(withNewFunction[:strings.Index(withNewFunction, "os.ReadFile")], "\n") + 1
	for _, want := range []string{fmt.Sprintf("downloads_staging.go:%d:", line), "os.ReadFile"} {
		if !strings.Contains(violations[0], want) {
			t.Fatalf("the violation must name %q, got: %s", want, violations[0])
		}
	}
}
