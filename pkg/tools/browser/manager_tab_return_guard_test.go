package browser

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// silentEmptyTabReturns matches exactly three returned expressions. A longer
// result list that ends in an actual error is not an empty success.
func silentEmptyTabReturns(files *token.FileSet, file *ast.File) []token.Position {
	var found []token.Position
	ast.Inspect(file, func(node ast.Node) bool {
		ret, ok := node.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 3 {
			return true
		}
		first, okFirst := ast.Unparen(ret.Results[0]).(*ast.Ident)
		zero, okZero := ast.Unparen(ret.Results[1]).(*ast.BasicLit)
		last, okLast := ast.Unparen(ret.Results[2]).(*ast.Ident)
		if okFirst && first.Name == "nil" && okZero && zero.Kind == token.INT && zero.Value == "0" && okLast && last.Name == "nil" {
			found = append(found, files.Position(ret.Pos()))
		}
		return false
	})
	return found
}

func requireNoSilentEmptyManagerTabReturns(t *testing.T) {
	t.Helper()
	paths, err := filepath.Glob("manager*.go")
	require.NoError(t, err)
	files := token.NewFileSet()
	count := 0
	var found []token.Position
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr, "parse %s", path)
		count++
		found = append(found, silentEmptyTabReturns(files, file)...)
	}
	require.Positive(t, count, "the guard must inspect the manager source family")
	require.Empty(t, found, "the manager source family must not return a silent three-result empty success")
}

func TestListTabs_SourceGuardRecognizesOnlySilentEmptyResult(t *testing.T) {
	const source = `package browser
// return nil, 0, nil
func fourResults(err error) ([]Tab, int, *tabEntry, error) { return nil, 0, nil, err }
func threeResults() ([]Tab, int, error) { return (nil), 0, nil }
`
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "manager_fixture.go", source, parser.SkipObjectResolution)
	require.NoError(t, err)
	found := silentEmptyTabReturns(files, file)
	require.Len(t, found, 1, "reject the three-result empty success, not the comment or the four-result error")
	require.Equal(t, 4, found[0].Line)
}
