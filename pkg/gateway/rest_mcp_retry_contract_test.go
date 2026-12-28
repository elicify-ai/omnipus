package gateway

import (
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

// A structural tripwire, not behavioural acceptance. It can run with only the
// existing-route files before the new entry points compile. Missing code must
// be a loud BLOCKED failure, never an omitted or skipped row.
func TestMCPRetryRequiredEntryPointsAreImplemented(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("BLOCKED: cannot locate connection-test source")
	}
	gateway := filepath.Dir(source)
	wanted := map[string][]string{
		gateway:                             {"mcpTestStdioLimit", "mcpTestRemoteLimit", "mcpTestAnswerSlack"},
		filepath.Join(gateway, "..", "mcp"): {"RetryServer", "RemoveServerCache", "CancelRetries", "ErrServerStarting", "ErrServerRemoved", "EndRetries", "ErrInstallNotCleared"},
		filepath.Join(gateway, "..", "environmentsetup"): {"ClearServerInstall"},
	}
	var missing []string
	for dir, names := range wanted {
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("BLOCKED: cannot inspect connection-test implementation: %v", err)
		}
		found := make(map[string]bool)
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".go") || strings.HasSuffix(file.Name(), "_test.go") {
				continue
			}
			tree, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, file.Name()), nil, 0)
			if err != nil {
				t.Fatalf("BLOCKED: cannot parse connection-test implementation: %v", err)
			}
			for _, decl := range tree.Decls {
				switch decl := decl.(type) {
				case *ast.FuncDecl:
					found[decl.Name.Name] = true
				case *ast.GenDecl:
					for _, spec := range decl.Specs {
						if value, ok := spec.(*ast.ValueSpec); ok {
							for _, name := range value.Names {
								found[name.Name] = true
							}
						}
					}
				}
			}
		}
		// Check the search instrument against an existing entry point too.
		if filepath.Base(dir) == "mcp" && !found["ConnectServer"] {
			t.Fatal("BLOCKED: source instrument did not find existing ConnectServer")
		}
		for _, name := range names {
			if !found[name] {
				missing = append(missing, filepath.Base(dir)+"."+name)
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("BLOCKED: %s not implemented — required by the connection-test API", strings.Join(missing, ", "))
	}
}
