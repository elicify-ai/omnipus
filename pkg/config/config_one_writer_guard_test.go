// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// configPathArg marks a write target that names the config.json path.
var configPathArg = regexp.MustCompile(`config\.json|(?i:configPath|cfgPath)`)

// oneWriterAllowed are the functions that may write directly: the one
// config.json writer and first creation (Skills & Tools C-19), and the
// pkg/config writers of other files.
var oneWriterAllowed = map[string]string{
	"pkg/config/config_file_write.go:updateConfigLocked":       "the one config.json writer",
	"pkg/config/config_file_write.go:CreateConfigFileIfAbsent": "first creation of config.json",
	"pkg/config/mail_identity.go:writeMailIdentityFile":        "writes the mail identity file, not config.json",
}

// oneWriterExemptDirs hold test infrastructure, not production writers.
var oneWriterExemptDirs = []string{"pkg/agent/testutil/"}

// TestConfigJSONHasOneWriter is the B14 guard: outside
// config.UpdateConfigFile's locked part and config.CreateConfigFileIfAbsent,
// no production function in pkg/ calls fileutil.WriteFileAtomic or
// os.WriteFile on the config.json path. In pkg/config every direct write is
// checked against the allowed list; elsewhere a write whose target names
// the config path (config.json, configPath, cfgPath) is refused.
func TestConfigJSONHasOneWriter(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	var violations []string
	writers := 0
	err = filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, dir := range oneWriterExemptDirs {
			if strings.HasPrefix(rel, dir) {
				return nil
			}
		}
		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		inConfig := strings.HasPrefix(rel, "pkg/config/")
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				isWrite := (pkg.Name == "fileutil" && sel.Sel.Name == "WriteFileAtomic") ||
					(pkg.Name == "os" && sel.Sel.Name == "WriteFile")
				if !isWrite {
					return true
				}
				writers++
				var target strings.Builder
				_ = printer.Fprint(&target, fset, call.Args[0])
				if !inConfig && !configPathArg.MatchString(target.String()) {
					return true
				}
				if _, allowed := oneWriterAllowed[rel+":"+fn.Name.Name]; allowed {
					return true
				}
				violations = append(violations, rel+":"+fn.Name.Name+" writes "+target.String())
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if writers == 0 {
		t.Fatal("the guard found no file write at all; it cannot detect a second config.json writer")
	}
	for _, v := range violations {
		t.Errorf("%s directly; write config.json only through config.UpdateConfigFile or config.CreateConfigFileIfAbsent (Skills & Tools C-19)", v)
	}
}
