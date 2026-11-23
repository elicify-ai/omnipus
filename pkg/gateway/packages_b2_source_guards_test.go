package gateway

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func b2CalledNames(node ast.Node) []string {
	var calls []string
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.SelectorExpr:
			calls = append(calls, fun.Sel.Name)
		case *ast.Ident:
			calls = append(calls, fun.Name)
		}
		return true
	})
	return calls
}

func b2GuardScope(path string, decl *ast.FuncDecl) bool {
	// Pre-B2 staging recovery deliberately retains the compatibility helpers.
	// Exclude ONLY that named receiver, not new B2 recovery in the same file.
	if decl.Recv != nil {
		for _, recv := range decl.Recv.List {
			var expr ast.Expr = recv.Type
			if ptr, ok := expr.(*ast.StarExpr); ok {
				expr = ptr.X
			}
			if id, ok := expr.(*ast.Ident); ok && id.Name == "packageRecoveryOps" {
				return false
			}
		}
	}
	if strings.Contains(filepath.ToSlash(path), "/gateway/") && strings.HasPrefix(filepath.Base(path), "rest_packages") {
		return true
	}
	switch decl.Name.Name {
	case "ImportJoinAndPublish", "LeaveImportedTeamEntry", "AgentUseInventory", "RemoveImportedAgentWithWork", "DiscardImportOwned", "WithdrawPublished":
		return true
	}
	return false
}

func b2SourceGuard(t *testing.T, forbidden []string) {
	t.Helper()
	positive, err := parser.ParseFile(token.NewFileSet(), "positive.go", "package guard; func f(){ store.DiscardPending(\"id\"); workspace.LoadDelegation(\"h\",\"w\") }", 0)
	require.NoError(t, err)
	require.Equal(t, []string{"DiscardPending", "LoadDelegation"}, b2CalledNames(positive), "instrument sees real selector calls")
	negative, err := parser.ParseFile(token.NewFileSet(), "negative.go", "package guard; // LoadDelegation()\n func f(){ _ = \"DiscardPending()\" }", 0)
	require.NoError(t, err)
	require.Empty(t, b2CalledNames(negative), "comments/strings cannot trip the guard")
	blocked := map[string]bool{}
	for _, name := range forbidden {
		blocked[name] = true
	}
	var hits []string
	files, functions := 0, 0
	err = filepath.WalkDir("..", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		files++
		for _, decl := range file.Decls {
			fun, ok := decl.(*ast.FuncDecl)
			if !ok || !b2GuardScope(path, fun) {
				continue
			}
			functions++
			for _, name := range b2CalledNames(fun) {
				if blocked[name] {
					hits = append(hits, path+"::"+fun.Name.Name+" -> "+name)
				}
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.Greater(t, files, 100, "whole pkg tree was scanned")
	require.Greater(t, functions, 10, "real package entry points were inspected")
	require.Empty(t, hits, "B2 paths must not use destructive/filtering compatibility helpers; review helper indirection as well")
}

func TestB2DelegationWritesAreOwnershipSafe(t *testing.T) {
	b2SourceGuard(t, []string{"JoinWorkspaceTeam", "JoinWorkspaceTeamAndPublish", "LeaveWorkspaceTeam", "LoadDelegation", "leaveWorkspaceLocked", "cascadeCleanAgentWorkspaceReferences"})
}

func TestB2UndoUsesImportOwnedHelpersOnly(t *testing.T) {
	// r7 permits the named normal-delete steps in RemoveImportedAgentWithWork,
	// NOT the whole cascade (its workspace step filters foreign records).
	b2SourceGuard(t, []string{"DiscardPending", "LeaveWorkspaceTeam", "RunAgentDeleteCascade", "cascadeCleanAgentWorkspaceReferences", "leaveWorkspaceLocked"})
}
