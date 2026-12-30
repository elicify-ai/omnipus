// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package bus

// The declaration inventory and named store boundaries remain source guards.
// A peer request carries its sender job's origin when it wakes the recipient.
// Other carriers also represent ordinary notices or status-only writes, so a
// missing Provenance key is not a universal error (one-origin rules 4 and 5).

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// producerGuardTargets lists the turn-feeding carrier declarations the inventory checks
// for: canonical package dir suffix under /pkg/ plus the type name. The
// inventory leaf enumerates this vocabulary from the TREE — the table must
// cover every declared carrier type and every row must resolve to a real
// declaration (CHECK R11).
var producerGuardTargets = []struct {
	Package string // package dir suffix (matched through the import table)
	Type    string // type name
}{
	{"bus", "InboundMessage"},
	{"agent", "AsyncNotifyEvent"},
	{"bus", "SessionMessageEvent"},
	{"tools", "PeerRequest"},
	{"tools", "TaskWriteRequest"},
	{"plan", "CorrectionRequest"},
	{"agent", "CorrectionRequest"},
	{"tools", "CorrectionRequest"},
	{"session", "LifecycleRecord"},
}

func TestProgramProvenance_ProducerGuard(t *testing.T) {
	t.Run("every_peer_request_carries_origin", func(t *testing.T) {
		root := repoRootForGuard()
		violations := scanProvenanceProducerViolations(t, root, nil)
		require.Empty(t, violations,
			"every peer request construction must carry its sender job origin: %v", violations)
	})

	t.Run("instrument_bare_ident_and_alias_and_foreign_qualifier", func(t *testing.T) {
		// Instrument checks (spec S-111's second run, extended per CHECK F11):
		// the guard fires on an own-package bare-Ident construction, on an
		// import-ALIASED construction, and stays silent for a qualifier that
		// resolves to a non-omnipus import path (no false positives from
		// same-named external types). Nothing is written to the repository.
		root := repoRootForGuard()
		ownPkg := `package tools; var p = PeerRequest{}`
		aliased := `package probe; import tt "github.com/elicify-ai/omnipus/pkg/tools"; var p = tt.PeerRequest{}`
		foreign := `package probe; import "example.com/other/pkg/tools"; var p = tools.PeerRequest{}`
		plain := `package probe; import "github.com/elicify-ai/omnipus/pkg/tools"; var p = tools.PeerRequest{}`

		vOwn := scanProvenanceProducerViolations(t, root, [][2]string{{"<own-pkg>", ownPkg}})
		require.True(t, namesFile(vOwn, "<own-pkg>"),
			"instrument: the package's own bare-Ident construction is flagged: %v", vOwn)

		vAlias := scanProvenanceProducerViolations(t, root, [][2]string{{"<aliased>", aliased}})
		require.True(t, namesFile(vAlias, "<aliased>"),
			"instrument: an import-aliased construction is flagged: %v", vAlias)

		vForeign := scanProvenanceProducerViolations(t, root, [][2]string{{"<foreign>", foreign}})
		require.False(t, namesFile(vForeign, "<foreign>"),
			"instrument: a non-omnipus same-named qualifier is never flagged: %v", vForeign)

		vPlain := scanProvenanceProducerViolations(t, root, [][2]string{{"<plain>", plain}})
		require.True(t, namesFile(vPlain, "<plain>"),
			"instrument: the spec's own test-only producer fails the guard naming the file: %v", vPlain)
	})

	t.Run("unparseable_source_fails_the_guard", func(t *testing.T) {
		// A file the guard cannot parse must fail the guard loudly — never a
		// silent skip (CHECK F11).
		broken := "package probe\n\nthis is not go\n"
		v := scanProvenanceProducerViolations(t, repoRootForGuard(), [][2]string{{"<broken>", broken}})
		require.True(t, namesFile(v, "<broken>"),
			"instrument: an unparseable file fails the guard naming it: %v", v)
	})

	t.Run("carrier_inventory_is_enumerated_from_the_tree", func(t *testing.T) {
		// CHECK R11: the whitelist is a completeness guard, not a wish list.
		// The carrier vocabulary is enumerated from the TREE (every declared
		// carrier type in the spec's write-boundary packages) and must match
		// the guard table in BOTH directions: a carrier type the table does
		// not list is a hole, and a table row that resolves to no
		// declaration is a dead row silently covering nothing.
		root := repoRootForGuard()
		found := enumerateCarrierTypes(t, root, nil)
		require.NotEmpty(t, found, "instrument: the enumeration found the vocabulary in the tree")

		listed := map[[2]string]bool{}
		for _, tgt := range producerGuardTargets {
			listed[[2]string{tgt.Package, tgt.Type}] = true
		}
		var unlisted []string
		for k, where := range found {
			if !listed[k] {
				unlisted = append(unlisted, k[0]+"."+k[1]+" (declared at "+where+")")
			}
		}
		require.Empty(t, unlisted,
			"S-111's guard covers every declared turn-feeding carrier; these are not listed: %v", unlisted)

		var dead []string
		for _, tgt := range producerGuardTargets {
			if _, ok := found[[2]string{tgt.Package, tgt.Type}]; !ok {
				dead = append(dead, tgt.Package+"."+tgt.Type)
			}
		}
		require.Empty(t, dead,
			"every guard-table row must resolve to a declared carrier type; these are dead rows: %v", dead)
	})

	t.Run("new_carrier_omission_is_caught", func(t *testing.T) {
		// CHECK R11's new-carrier omission: a GREEN-new carrier (the spec's
		// schedule write request, absent today) planted into the tree is
		// ENUMERATED, and once listed it is ENFORCED — a construction
		// without Provenance fails the guard naming the file. A new carrier
		// is never silently passed as an unknown type.
		root := repoRootForGuard()
		decl := "package goal\n\ntype ScheduleWriteRequest struct{ AgentID string }\n"
		found := enumerateCarrierTypes(t, root, [][2]string{{"<plant-schedule>", decl}})
		require.NotEmpty(t, found[[2]string{"goal", "ScheduleWriteRequest"}],
			"instrument: the planted GREEN-new carrier is enumerated from the plant file")

		use := "package probe\n\nimport goal \"github.com/elicify-ai/omnipus/pkg/goal\"\n\nvar w = goal.ScheduleWriteRequest{AgentID: \"dev\"}\n"
		// Do NOT extend the targets: the ordinary guard must reject the
		// declaration absent from its inventory all by itself.
		v := scanProvenanceProducerViolations(t, root, [][2]string{
			{"<plant-schedule>", decl}, {"<plant-use>", use},
		})
		require.True(t, namesFile(v, "<plant-schedule>"),
			"an unlisted declared carrier fails the ordinary guard without editing its whitelist: %v", v)
	})

	for _, row := range []struct {
		name, pkg  string
		boundaries []programWriteBoundary
	}{
		{"plan_Create_Update", "plan", []programWriteBoundary{{"Store", "Create"}, {"Store", "Update"}}},
		{"goal_Create_Update", "goal", []programWriteBoundary{{"Store", "Create"}, {"Store", "Update"}}},
		{"cron_UpdateJob", "cron", []programWriteBoundary{{"CronService", "UpdateJob"}}},
	} {
		t.Run("S111_required_provenance_request_"+row.name, func(t *testing.T) {
			assertProgramRequiredWriteBoundary(t, row.pkg, row.boundaries)
		})
	}
}

// producerBoundaryPkgs are the packages of the spec's write boundaries
// (S-111's Given). The inventory enumerator scans THESE packages' declared
// types — independently of the guard table (CHECK R11).
var producerBoundaryPkgs = map[string]bool{
	"bus": true, "tools": true, "plan": true, "session": true,
	"goal": true, "cron": true, "schedule": true, "agent": true,
}

// producerCarrierExactNames are the vocabulary's exact carrier names; any
// type name ending in WriteRequest is in the vocabulary too.
var producerCarrierExactNames = map[string]bool{
	"InboundMessage": true, "AsyncNotifyEvent": true, "SessionMessageEvent": true,
	"PeerRequest": true, "TaskWriteRequest": true, "CorrectionRequest": true,
	"LifecycleRecord": true,
}

func producerCarrierName(name string) bool {
	return producerCarrierExactNames[name] || strings.HasSuffix(name, "WriteRequest")
}

// enumerateCarrierTypes walks the tree (and any extra plant files) and
// returns every DECLARED carrier type in the boundary packages, mapping
// (package, type) → the declaration's file:line. Aliased declarations
// (type X = pkg.Y) count: constructions through the alias are the same
// write.
func enumerateCarrierTypes(t *testing.T, root string, extraFiles [][2]string) map[[2]string]string {
	t.Helper()
	found := map[[2]string]string{}
	scanOne := func(label, src string) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, label, src, 0)
		if err != nil {
			found[[2]string{"invalid-source", label}] = fmt.Sprintf("%s: %v", label, err)
			return // becomes an unlisted-inventory violation, never an empty success
		}
		pkgName := f.Name.Name
		if !producerBoundaryPkgs[pkgName] {
			return
		}
		pos := func(n ast.Node) string {
			return fmt.Sprintf("%s:%d", label, fset.Position(n.Pos()).Line)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || !producerCarrierName(ts.Name.Name) {
				return true
			}
			found[[2]string{pkgName, ts.Name.Name}] = pos(ts)
			return true
		})
	}
	require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "spa", "src", "docs", "design-system":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		scanOne(rel, string(b))
		return nil
	}))
	for _, pair := range extraFiles {
		scanOne(pair[0], pair[1])
	}
	return found
}

// namesFile reports whether any violation names the given file label.
func namesFile(violations []string, label string) bool {
	for _, v := range violations {
		if strings.Contains(v, label) {
			return true
		}
	}
	return false
}

// scanProvenanceProducerViolations parses every non-test Go file under root
// and reports every construction of a guard target whose composite literal
// does not assign Provenance (the guard table's targets). extraFiles
// (label, source pairs) are parsed as additional files labelled by their
// label. Parse errors are violations, not skips.
func scanProvenanceProducerViolations(t *testing.T, root string, extraFiles [][2]string) []string {
	t.Helper()
	v := scanProvenanceProducerTargets(t, []struct {
		Package string
		Type    string
	}{{"tools", "PeerRequest"}}, root, extraFiles)
	listed := map[[2]string]bool{}
	for _, row := range producerGuardTargets {
		listed[[2]string{row.Package, row.Type}] = true
	}
	for key, where := range enumerateCarrierTypes(t, root, extraFiles) {
		if !listed[key] {
			v = append(v, fmt.Sprintf("%s declares unlisted carrier %s.%s (S-111 inventory)", where, key[0], key[1]))
		}
	}
	return v
}

// scanProvenanceProducerTargets is the scanner over an explicit target list
// (the new-carrier plant proves a target added to the list is enforced
// immediately — CHECK R11).
func scanProvenanceProducerTargets(t *testing.T, targets []struct {
	Package string
	Type    string
}, root string, extraFiles [][2]string) []string {
	t.Helper()
	var violations []string
	scanOne := func(label, src string) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, label, src, 0)
		if err != nil {
			violations = append(violations, fmt.Sprintf(
				"%s does not parse (%v) — the guard cannot clear a file it cannot read", label, err))
			return
		}
		aliases := importAliases(f)
		pkgName := f.Name.Name
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			var hit *struct {
				Package string
				Type    string
			}
			switch tt := lit.Type.(type) {
			case *ast.SelectorExpr:
				q, ok := tt.X.(*ast.Ident)
				if !ok {
					return true
				}
				if suffix, imported := aliases[q.Name]; imported {
					for i := range targets {
						if suffix == "/pkg/"+targets[i].Package && tt.Sel.Name == targets[i].Type {
							hit = &targets[i]
						}
					}
				}
			case *ast.Ident:
				for i := range targets {
					if pkgName == targets[i].Package && tt.Name == targets[i].Type {
						hit = &targets[i]
					}
				}
			}
			if hit == nil {
				return true
			}
			if !literalAssignsProvenance(lit) {
				violations = append(violations, fmt.Sprintf(
					"%s:%d constructs %s.%s without Provenance",
					label, fset.Position(lit.Pos()).Line, hit.Package, hit.Type))
			}
			return true
		})
	}
	require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "spa", "src", "docs", "design-system":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		scanOne(rel, string(b))
		return nil
	}))
	for _, pair := range extraFiles {
		scanOne(pair[0], pair[1])
	}
	return violations
}

// omnipusModulePrefix is the import-path prefix of this module; only
// imports under it can match a guard target.
const omnipusModulePrefix = "github.com/elicify-ai/omnipus"

// importAliases maps each file's local qualifier to the omnipus package dir
// suffix it imports (e.g. `bb` → /pkg/bus; the default qualifier of an
// unnamed import is the path's last element). Only imports of THIS module are
// recorded — a same-named qualifier from a non-omnipus path never matches a
// target (no false positives from external types).
func importAliases(f *ast.File) map[string]string {
	aliases := map[string]string{}
	for _, imp := range f.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		i := strings.Index(path, omnipusModulePrefix+"/pkg/")
		if i < 0 {
			continue
		}
		suffix := path[i+len(omnipusModulePrefix):] // e.g. "/pkg/bus"
		var name string
		if imp.Name != nil {
			name = imp.Name.Name
		} else {
			name = path[strings.LastIndex(path, "/")+1:]
		}
		aliases[name] = suffix
	}
	return aliases
}

// literalAssignsProvenance reports whether a composite literal sets the
// Provenance key.
func literalAssignsProvenance(lit *ast.CompositeLit) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Provenance" {
			return true
		}
	}
	return false
}

func repoRootForGuard() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed - cannot resolve repo root")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}
