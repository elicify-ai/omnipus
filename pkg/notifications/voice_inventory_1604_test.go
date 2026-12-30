//go:build !windows

package notifications

// Notifications spec §13.5 "Independent inventory", as narrowed by the step
// spec section 3.5 (T-47, FR-054, SC-005): every message-emitting call site is
// found from the source tree, every string found there is passed to the voice
// guard (scripts/check-system-message-voice.sh, §13.4), and a bad sentence in a
// source the guard does not list must still fail.
//
// This file covers the server: the Title and Body of every notifications.Event
// (the router's Notify input, shown outside a chat) and every field of every
// SystemLine literal (shown inside a chat), including text that a function of
// the same package receives as an argument. The message catalogue is one of the
// guard's own sources and is not read again here.
//
// The strings reach the guard the same way its self-test plants them: the guard
// reads under REPO_ROOT, so each check builds a root that links to the real
// tree and holds a private copy of the message catalogue with the found strings
// added to one in-chat sentence and one outside sentence.

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	voiceGuard     = "scripts/check-system-message-voice.sh"
	voiceCatalogue = "contracts/components/schemas/LLMError.yaml"
	notifyImport   = "github.com/elicify-ai/omnipus/pkg/notifications"
)

// emitted is one string found at a message-emitting call site.
type emitted struct {
	where  string // file, or file::function
	inChat bool
	text   string
}

func TestEveryMessageCallSitePassesTheVoiceGuard(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	found := serverMessageStrings(t, repo)
	// The instrument first: a scan that misses a producer proves nothing. Every
	// file that hands an event straight to the router must have yielded text.
	producers := 0
	for _, rel := range goSources(t, repo) {
		raw, err := os.ReadFile(filepath.Join(repo, rel))
		require.NoError(t, err)
		if !strings.Contains(string(raw), ".Notify(notifications.Event{") {
			continue
		}
		producers++
		require.True(t, slices.ContainsFunc(found, func(e emitted) bool {
			return e.where == rel || strings.HasPrefix(e.where, rel+"::")
		}), "inventory instrument: no text found in %s, which raises a notification", rel)
	}
	require.Positive(t, producers, "inventory instrument: no producer found in the tree")

	if _, statErr := os.Stat(filepath.Join(repo, voiceGuard)); statErr != nil {
		t.Fatal("BLOCKED: the voice guard is not implemented — required by notifications spec §13.4 (FR-052)")
	}
	pass, out := runVoiceGuard(t, repo, nil)
	require.True(t, pass, "the guard must pass the real sources before a verdict means anything:\n%s", out)

	t.Run("server call sites pass the guard", func(t *testing.T) {
		assert.Empty(t, voiceViolations(t, repo, found))
	})

	t.Run("a planted sentence in a source the guard does not list is caught", func(t *testing.T) {
		for _, tc := range []struct {
			name, title string
			passed      bool // the title reaches the event as an argument
			caught      bool
		}{
			{"a sentence that breaks the rules", "Sorry, we failed!", false, true},
			{"a sentence that keeps them", "The task finished.", false, false},
			{"a broken sentence passed into a function of the package", "Sorry, we failed!", true, true},
			{"a kept sentence passed into a function of the package", "The task finished.", true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				dir := filepath.Join(root, "pkg", "planted")
				require.NoError(t, os.MkdirAll(dir, 0o755))
				call := "var _ = notifications.Event{Title: " + strconv.Quote(tc.title) + "}\n"
				if tc.passed {
					call = "func raise(title string) {\n\t_ = notifications.Event{Title: title}\n}\n\n" +
						"func caller() { raise(" + strconv.Quote(tc.title) + ") }\n"
				}
				src := "package planted\n\nimport \"" + notifyImport + "\"\n\n" + call
				require.NoError(t, os.WriteFile(filepath.Join(dir, "producer.go"), []byte(src), 0o600))

				planted := serverMessageStrings(t, root)
				require.Len(t, planted, 1, "the planted call site must be found")
				require.Equal(t, tc.title, planted[0].text)
				assert.Equal(t, tc.caught, len(voiceViolations(t, repo, planted)) > 0)
			})
		}
	})
}

// voiceViolations passes the found strings to the guard, all at once; when the
// guard rejects them, one at a time to name the sentences it rejects.
func voiceViolations(t *testing.T, repo string, found []emitted) []string {
	t.Helper()
	pass, out := runVoiceGuard(t, repo, found)
	if pass {
		return nil
	}
	var bad []string
	for _, e := range found {
		if ok, _ := runVoiceGuard(t, repo, []emitted{e}); !ok {
			bad = append(bad, e.where+": "+strconv.Quote(e.text))
		}
	}
	if len(bad) == 0 {
		bad = append(bad, "rejected only together:\n"+out)
	}
	return bad
}

// runVoiceGuard runs the guard on a root whose catalogue copy carries the
// strings: in-chat ones in front of one `message`, outside ones in front of one
// `neutral` sentence.
func runVoiceGuard(t *testing.T, repo string, found []emitted) (bool, string) {
	t.Helper()
	root := voiceRoot(t, repo)
	path := filepath.Join(root, voiceCatalogue)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	doc := string(raw)
	for _, surface := range []struct {
		key    string
		inChat bool
	}{{"message", true}, {"neutral", false}} {
		var parts []string
		for _, e := range found {
			if e.inChat != surface.inChat {
				continue
			}
			quoted, marshalErr := json.Marshal(e.text)
			require.NoError(t, marshalErr)
			parts = append(parts, strings.TrimSuffix(strings.TrimPrefix(string(quoted), `"`), `"`))
		}
		if len(parts) == 0 {
			continue
		}
		at := regexp.MustCompile(`(?m)^    ` + surface.key + `: "`).FindStringIndex(doc)
		require.NotNil(t, at, "setup: no %s sentence in %s", surface.key, voiceCatalogue)
		doc = doc[:at[1]] + strings.Join(parts, " | ") + " | " + doc[at[1]:]
	}
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))

	cmd := exec.Command("bash", filepath.Join(repo, voiceGuard))
	cmd.Env = append(os.Environ(), "REPO_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit, "the guard did not run: %s", out)
	}
	return err == nil, string(out)
}

// voiceRoot mirrors the repository with links, keeping a private, writable copy
// of the catalogue.
func voiceRoot(t *testing.T, repo string) string {
	t.Helper()
	root := t.TempDir()
	parts := strings.Split(voiceCatalogue, "/")
	source, mirror := repo, root
	for i, part := range parts {
		entries, err := os.ReadDir(source)
		require.NoError(t, err)
		for _, entry := range entries {
			if entry.Name() != part {
				require.NoError(t, os.Symlink(filepath.Join(source, entry.Name()), filepath.Join(mirror, entry.Name())))
			}
		}
		source, mirror = filepath.Join(source, part), filepath.Join(mirror, part)
		if i < len(parts)-1 {
			require.NoError(t, os.Mkdir(mirror, 0o755))
		}
	}
	raw, err := os.ReadFile(source)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(mirror, raw, 0o600))
	return root
}

// goSources lists the non-test Go files under pkg/, cmd/ and internal/, as
// paths relative to root.
func goSources(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	for _, top := range []string{"pkg", "cmd", "internal"} {
		start := filepath.Join(root, top)
		if _, err := os.Stat(start); errors.Is(err, os.ErrNotExist) {
			continue
		}
		require.NoError(t, filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if name == "testdata" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				out = append(out, rel)
			}
			return nil
		}))
	}
	return out
}

// serverMessageStrings finds every string written at a message-emitting call
// site under pkg/, cmd/ and internal/ of the given root.
func serverMessageStrings(t *testing.T, root string) []emitted {
	t.Helper()
	byDir := map[string][]string{}
	for _, rel := range goSources(t, root) {
		byDir[filepath.Dir(rel)] = append(byDir[filepath.Dir(rel)], rel)
	}

	var found []emitted
	fset := token.NewFileSet()
	for dir, rels := range byDir {
		files := make([]*ast.File, 0, len(rels))
		funcs := map[string]*ast.FuncDecl{}
		var callers []packageFunc
		for _, rel := range rels {
			file, err := parser.ParseFile(fset, filepath.Join(root, rel), nil, 0)
			require.NoError(t, err, "parsing %s", rel)
			files = append(files, file)
			_, imports := importNames(file)
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
					funcs[fn.Name.Name] = fn
					callers = append(callers, packageFunc{decl: fn, imports: imports})
				}
			}
		}
		for i, file := range files {
			alias, imports := importNames(file)
			own := file.Name.Name == "notifications" && filepath.Base(dir) == "notifications"
			for _, decl := range file.Decls {
				where := rels[i]
				if fn, ok := decl.(*ast.FuncDecl); ok {
					where += "::" + fn.Name.Name
				}
				scan := &scanner{scope: decl, funcs: funcs, callers: callers, imports: imports, seen: map[string]bool{}}
				collect := func(values []ast.Expr, inChat bool) {
					for _, value := range values {
						for _, text := range scan.strings(value, 1) {
							found = append(found, emitted{where: where, inChat: inChat, text: text})
						}
					}
				}
				visit := func(typ ast.Expr, lit *ast.CompositeLit) {
					switch {
					case isEventType(typ, alias, own):
						collect(fieldValues(lit, "Title", "Body"), false)
					case isSystemLineType(typ):
						collect(fieldValues(lit), true)
					}
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					lit, ok := n.(*ast.CompositeLit)
					if !ok {
						return true
					}
					list, isList := lit.Type.(*ast.ArrayType)
					if !isList {
						visit(lit.Type, lit)
						return true
					}
					// The elements of a list literal carry no type of their own.
					for _, elt := range lit.Elts {
						if inner, ok := elt.(*ast.CompositeLit); ok && inner.Type == nil {
							visit(list.Elt, inner)
						}
					}
					return true
				})
			}
		}
	}
	return found
}

// importNames returns the name the file uses for this package (if it imports
// it) and the names of everything it imports.
func importNames(file *ast.File) (string, map[string]bool) {
	alias, names := "", map[string]bool{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = true
		if path == notifyImport {
			alias = name
		}
	}
	return alias, names
}

func isEventType(expr ast.Expr, alias string, own bool) bool {
	switch typ := expr.(type) {
	case *ast.SelectorExpr:
		pkg, ok := typ.X.(*ast.Ident)
		return ok && alias != "" && pkg.Name == alias && typ.Sel.Name == "Event"
	case *ast.Ident:
		return own && typ.Name == "Event"
	}
	return false
}

func isSystemLineType(expr ast.Expr) bool {
	switch typ := expr.(type) {
	case *ast.SelectorExpr:
		return strings.Contains(typ.Sel.Name, "SystemLine")
	case *ast.Ident:
		return strings.Contains(typ.Name, "SystemLine")
	}
	return false
}

// fieldValues returns the values of the named keys of a literal, or of every
// key when no name is given.
func fieldValues(lit *ast.CompositeLit, names ...string) []ast.Expr {
	var values []ast.Expr
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || (len(names) > 0 && !slices.Contains(names, key.Name)) {
			continue
		}
		values = append(values, kv.Value)
	}
	return values
}

// scanner collects the string literals an expression can show: the literals in
// it, the ones assigned to a variable it names, the ones of a function of the
// same package it calls (one call deep), and, for a parameter of the function
// around it, the arguments the package's own callers pass (one step).
type scanner struct {
	scope   ast.Node
	funcs   map[string]*ast.FuncDecl
	callers []packageFunc // nil: parameters are not followed
	imports map[string]bool
	seen    map[string]bool
}

// packageFunc is a function of the scanned package with its file's imports.
type packageFunc struct {
	decl    *ast.FuncDecl
	imports map[string]bool
}

func (s *scanner) strings(expr ast.Expr, depth int) []string {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			if text, err := strconv.Unquote(e.Value); err == nil && strings.ContainsFunc(text, unicode.IsLetter) {
				return []string{text}
			}
		}
	case *ast.BinaryExpr:
		return append(s.strings(e.X, depth), s.strings(e.Y, depth)...)
	case *ast.ParenExpr:
		return s.strings(e.X, depth)
	case *ast.CallExpr:
		if isLogOrErrorCall(e) {
			return nil
		}
		var out []string
		for _, arg := range e.Args {
			out = append(out, s.strings(arg, depth)...)
		}
		if fn := s.local(e.Fun); fn != nil && depth > 0 {
			out = append(out, s.bodyStrings(fn, depth-1)...)
		}
		return out
	case *ast.Ident:
		return append(s.assigned(e.Name, depth), s.passed(e.Name, depth)...)
	}
	return nil
}

// passed collects what the package's own callers give the parameter called
// name of the function around the call site. It goes one step only: a caller's
// own parameters are not followed further.
func (s *scanner) passed(name string, depth int) []string {
	fn, ok := s.scope.(*ast.FuncDecl)
	if !ok {
		return nil
	}
	at := parameterIndex(fn, name)
	if at < 0 {
		return nil
	}
	var out []string
	for _, caller := range s.callers {
		inner := &scanner{scope: caller.decl, funcs: s.funcs, imports: caller.imports, seen: map[string]bool{}}
		ast.Inspect(caller.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if ok && at < len(call.Args) && namesFunc(call.Fun, fn, caller.imports) {
				out = append(out, inner.strings(call.Args[at], depth)...)
			}
			return true
		})
	}
	return out
}

// parameterIndex is the argument position of fn's parameter called name, or -1.
func parameterIndex(fn *ast.FuncDecl, name string) int {
	at := 0
	for _, field := range fn.Type.Params.List {
		for _, id := range field.Names {
			if id.Name == name {
				return at
			}
			at++
		}
		if len(field.Names) == 0 {
			at++
		}
	}
	return -1
}

// namesFunc reports whether a call's fun names fn: a plain call for a
// function, a selector that is not an import for a method. Like local, it
// goes by name; the scan has no type information.
func namesFunc(fun ast.Expr, fn *ast.FuncDecl, imports map[string]bool) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		return fn.Recv == nil && f.Name == fn.Name.Name
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok && imports[x.Name] {
			return false
		}
		return fn.Recv != nil && f.Sel.Name == fn.Name.Name
	}
	return false
}

// local returns the function or method of the same package a call names.
func (s *scanner) local(fun ast.Expr) *ast.FuncDecl {
	switch f := fun.(type) {
	case *ast.Ident:
		return s.funcs[f.Name]
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok && s.imports[x.Name] {
			return nil
		}
		return s.funcs[f.Sel.Name]
	}
	return nil
}

// assigned collects the values given to a variable inside the scope.
func (s *scanner) assigned(name string, depth int) []string {
	if s.seen[name] || name == "_" {
		return nil
	}
	s.seen[name] = true
	defer delete(s.seen, name)
	var out []string
	ast.Inspect(s.scope, func(n ast.Node) bool {
		var lhs, rhs []ast.Expr
		switch st := n.(type) {
		case *ast.AssignStmt:
			lhs, rhs = st.Lhs, st.Rhs
		case *ast.ValueSpec:
			for _, id := range st.Names {
				lhs = append(lhs, id)
			}
			rhs = st.Values
		default:
			return true
		}
		for i, target := range lhs {
			id, ok := target.(*ast.Ident)
			if !ok || id.Name != name || len(rhs) == 0 {
				continue
			}
			if len(rhs) == len(lhs) {
				out = append(out, s.strings(rhs[i], depth)...)
			} else {
				out = append(out, s.strings(rhs[0], depth)...)
			}
		}
		return true
	})
	return out
}

// bodyStrings collects every literal a called function can put into its result,
// leaving out log and error texts.
func (s *scanner) bodyStrings(fn *ast.FuncDecl, depth int) []string {
	inner := &scanner{scope: fn, funcs: s.funcs, imports: s.imports, seen: map[string]bool{}}
	var out []string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.CallExpr:
			if isLogOrErrorCall(e) {
				return false
			}
		case *ast.BasicLit:
			out = append(out, inner.strings(e, depth)...)
		}
		return true
	})
	return out
}

func isLogOrErrorCall(call *ast.CallExpr) bool {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return strings.HasPrefix(fun.Name, "logsafe")
	case *ast.SelectorExpr:
		pkg, ok := fun.X.(*ast.Ident)
		if !ok {
			return false
		}
		return pkg.Name == "slog" || pkg.Name == "logger" || pkg.Name == "log" || pkg.Name == "errors" ||
			(pkg.Name == "fmt" && fun.Sel.Name == "Errorf")
	}
	return false
}
