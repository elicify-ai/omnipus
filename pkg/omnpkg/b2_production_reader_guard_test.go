package omnpkg_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// FR-022 explicitly requires this source guard. It checks AST CallExpr nodes,
// not comments/string mentions, and self-tests its instrument first.
func TestB2NoProductionReadPackage(t *testing.T) {
	probe := b2ReadPackageCalls(t, []byte("package probe; func f(){ ReadPackage(nil) }; // ReadPackage(nil)\n"))
	require.Equal(t, 1, probe, "positive control: an actual call is visible")
	require.Zero(t, b2ReadPackageCalls(t, []byte("package probe; // ReadPackage(nil)\nfunc f(){ _ = \"ReadPackage(nil)\" }")))
	root := filepath.Join("..", "..", "pkg")
	require.DirExists(t, filepath.Join(root, "omnpkg"), "scan the real source root")
	scanned, hits := 0, []string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		if b2ReadPackageCalls(t, raw) > 0 {
			hits = append(hits, path)
		}
		return nil
	}))
	require.Greater(t, scanned, 100, "a truncated source sweep must not pass")
	require.Empty(t, hits, "B2-S-043: ReadPackage has no production caller; use the shared streaming checker")
}

func b2ReadPackageCalls(t *testing.T, raw []byte) int {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "probe.go", raw, 0)
	require.NoError(t, err)
	n := 0
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "ReadPackage" {
				n++
			}
		case *ast.SelectorExpr:
			if fn.Sel.Name == "ReadPackage" {
				n++
			}
		}
		return true
	})
	return n
}
