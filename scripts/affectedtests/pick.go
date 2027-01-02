package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var majorVersion = regexp.MustCompile(`^v\d+$`)

// decl is one top-level declaration of a file.
type decl struct {
	name string // as a test would write it: "New", "Close", "Config"
	key  string // unique in the file: "func (Conn).Close"
	code string // its tokens, without comments and layout
}

// goFile is a parsed file, reduced to what is compared.
type goFile struct {
	tree  *ast.File
	decls []decl
	// scope holds what changes the meaning of every declaration in the file:
	// the package name and the //go: directives.
	scope string
	// imports maps a local name to the import path; "_ path" and ". path" are
	// kept whole.
	imports map[string]string
}

// pickGoTests picks the tests in dir that the changed files affect. The second
// result names changes that no test can name.
func pickGoTests(base, dir string, changes []change) (goPick, []string, error) {
	pick := goPick{dir: "./" + dir}
	if dir == "." {
		pick.dir = "."
	}
	changed := map[string]bool{}      // names that a test may use
	changedTests := map[string]bool{} // "file key" of a changed test function
	helpers := map[string]bool{}      // changed functions of the test files
	var unnamed []string
	for _, c := range changes {
		keys, err := changedDecls(base, c)
		if err != nil {
			return pick, nil, err
		}
		for _, d := range keys {
			switch d.name {
			case "init", "_", "TestMain":
				// A changed declaration is listed twice, as it was and as it is.
				if text := fmt.Sprintf("%s in %s", d.key, c.path); !slices.Contains(unnamed, text) {
					unnamed = append(unnamed, text)
				}
			default:
				changed[d.name] = true
				changedTests[c.path+" "+d.key] = true
				if strings.HasSuffix(c.path, "_test.go") && d.key == "func "+d.name {
					helpers[d.name] = true
				}
			}
		}
	}
	if len(changed) == 0 {
		return pick, unnamed, nil
	}

	files, err := testFiles(dir)
	if err != nil {
		return pick, nil, err
	}
	followHelpers(files, helpers)
	for name := range helpers {
		changed[name] = true
	}
	for _, f := range files {
		for _, test := range testFuncs(f.tree) {
			if !changedTests[f.path+" func "+test.Name.Name] && !uses(test, changed) {
				continue
			}
			if f.runsHere {
				pick.tests = append(pick.tests, test.Name.Name)
			} else {
				pick.excluded = append(pick.excluded, fmt.Sprintf("%s (%s)", test.Name.Name, f.path))
			}
		}
	}
	sort.Strings(pick.tests)
	return pick, unnamed, nil
}

// testFile is one test file of a package, as it is in the working tree.
type testFile struct {
	path     string
	tree     *ast.File
	runsHere bool // its build tags and operating system fit
}

// testFiles reads the test files of dir; none when the folder is gone.
func testFiles(dir string) ([]testFile, error) {
	entries, err := os.ReadDir(filepath.FromSlash(dir))
	if os.IsNotExist(err) { // the whole package was deleted
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ctx := build.Default
	ctx.CgoEnabled = false
	ctx.BuildTags = strings.Split(buildTags, ",")
	var files []testFile
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		f := testFile{path: path.Join(dir, name)}
		src, err := os.ReadFile(filepath.FromSlash(f.path))
		if err != nil {
			return nil, err
		}
		parsed, err := parseGo(f.path, src)
		if err != nil {
			return nil, err
		}
		f.tree = parsed.tree
		if f.runsHere, err = ctx.MatchFile(filepath.FromSlash(dir), name); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// followHelpers adds the helper functions of the test files that call a changed
// helper, directly or through another one: the code of a test that uses them
// has changed too. Methods are left out, their names are too common to follow.
func followHelpers(files []testFile, helpers map[string]bool) {
	for grown := len(helpers) > 0; grown; {
		grown = false
		for _, f := range files {
			for _, d := range f.tree.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if ok && fn.Recv == nil && !helpers[fn.Name.Name] && uses(fn, helpers) {
					helpers[fn.Name.Name] = true
					grown = true
				}
			}
		}
	}
}

// changedDecls returns the declarations of one file that were added, deleted or
// changed since the merge base.
func changedDecls(base string, c change) ([]decl, error) {
	var before, after goFile
	if c.old {
		src, err := git("show", base+":"+c.path)
		if err != nil {
			return nil, err
		}
		if before, err = parseGo(c.path+" at the merge base", []byte(src)); err != nil {
			return nil, err
		}
	}
	if c.current {
		src, err := os.ReadFile(filepath.FromSlash(c.path))
		if err != nil {
			return nil, err
		}
		if after, err = parseGo(c.path, src); err != nil {
			return nil, err
		}
	}
	if !c.old || !c.current || before.scope != after.scope || importsMoved(before.imports, after.imports) {
		return append(before.decls, after.decls...), nil
	}
	return append(missing(before.decls, after.decls), missing(after.decls, before.decls)...), nil
}

// missing returns the declarations of a that b does not hold unchanged.
func missing(a, b []decl) []decl {
	have := map[string]int{}
	for _, d := range b {
		have[d.key+"\x00"+d.code]++
	}
	var out []decl
	for _, d := range a {
		id := d.key + "\x00" + d.code
		if have[id] == 0 {
			out = append(out, d)
			continue
		}
		have[id]--
	}
	return out
}

// importsMoved reports that the same name now means another package, or that an
// import without a name was added or removed. An ordinary new or unused import
// changes nothing by itself: the declaration that uses it has changed too.
func importsMoved(a, b map[string]string) bool {
	for _, pair := range [][2]map[string]string{{a, b}, {b, a}} {
		for name, from := range pair[0] {
			other, ok := pair[1][name]
			if ok && other != from || !ok && strings.Contains(name, " ") {
				return true
			}
		}
	}
	return false
}

func parseGo(name string, src []byte) (goFile, error) {
	fset := token.NewFileSet()
	tree, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return goFile{}, fmt.Errorf("cannot read %s as Go: %w", name, err)
	}
	f := goFile{tree: tree, scope: "package " + tree.Name.Name, imports: map[string]string{}}
	for _, group := range tree.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "//go:") && !strings.HasPrefix(c.Text, "//go:generate") {
				f.scope += "\n" + c.Text
			}
		}
	}
	for _, spec := range tree.Imports {
		from := strings.Trim(spec.Path.Value, `"`)
		local := path.Base(from)
		if majorVersion.MatchString(local) { // ".../cron/v3" is used as "cron"
			local = path.Base(path.Dir(from))
		}
		if spec.Name != nil {
			local = spec.Name.Name
			if local == "_" || local == "." {
				local += " " + spec.Path.Value
			}
		}
		f.imports[local] = spec.Path.Value
	}
	code := func(n ast.Node) string {
		return tokens(src[fset.Position(n.Pos()).Offset:fset.Position(n.End()).Offset])
	}
	for _, d := range tree.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			key := "func " + d.Name.Name
			if d.Recv != nil {
				key = "func (" + receiver(d.Recv) + ")." + d.Name.Name
			}
			// The doc comment is not part of the code; start at "func".
			f.decls = append(f.decls, decl{
				name: d.Name.Name, key: key,
				code: tokens(src[fset.Position(d.Type.Pos()).Offset:fset.Position(d.End()).Offset]),
			})
		case *ast.GenDecl:
			f.decls = append(f.decls, genDecls(d, code)...)
		}
	}
	return f, nil
}

// genDecls splits a type, const or var declaration into its names.
func genDecls(d *ast.GenDecl, code func(ast.Node) string) []decl {
	// In a const group with iota or with repeated values, each value depends on
	// its place, so the group changes as a whole.
	whole := ""
	if d.Tok == token.CONST {
		for _, spec := range d.Specs {
			v, ok := spec.(*ast.ValueSpec)
			if ok && (len(v.Values) == 0 || uses(v, map[string]bool{"iota": true})) {
				whole = code(d)
				break
			}
		}
	}
	var out []decl
	for _, spec := range d.Specs {
		switch spec := spec.(type) {
		case *ast.TypeSpec:
			out = append(out, decl{name: spec.Name.Name, key: "type " + spec.Name.Name, code: code(spec)})
		case *ast.ValueSpec:
			text := whole
			if text == "" {
				text = code(spec)
			}
			for _, name := range spec.Names {
				out = append(out, decl{name: name.Name, key: d.Tok.String() + " " + name.Name, code: text})
			}
		}
	}
	return out
}

// tokens returns the code without comments, line breaks and spacing.
func tokens(src []byte) string {
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)
	var b strings.Builder
	for {
		_, tok, lit := s.Scan()
		switch {
		case tok == token.EOF:
			return b.String()
		case tok == token.SEMICOLON:
			b.WriteString(";")
		case lit != "":
			b.WriteString(lit)
		default:
			b.WriteString(tok.String())
		}
		b.WriteByte(' ')
	}
}

// receiver returns the type name of a method's receiver.
func receiver(list *ast.FieldList) string {
	name := ""
	for _, field := range list.List {
		ast.Inspect(field.Type, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && name == "" {
				name = id.Name
			}
			return name == ""
		})
	}
	return name
}

// uses reports whether the code of node names one of the names. For a function
// its own name does not count.
func uses(node ast.Node, names map[string]bool) bool {
	var own *ast.Ident
	if f, ok := node.(*ast.FuncDecl); ok {
		own = f.Name
	}
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id != own && names[id.Name] {
			found = true
		}
		return !found
	})
	return found
}

// testFuncs returns what "go test -run" can start: tests, fuzz tests with their
// stored inputs, and examples that state their output.
func testFuncs(tree *ast.File) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, d := range tree.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Recv != nil || f.Body == nil || f.Name.Name == "TestMain" {
			continue
		}
		params := f.Type.Params.NumFields()
		switch {
		case isTestName(f.Name.Name, "Test") && params == 1, isTestName(f.Name.Name, "Fuzz") && params == 1:
			out = append(out, f)
		case isTestName(f.Name.Name, "Example") && params == 0 && statesOutput(tree, f):
			out = append(out, f)
		}
	}
	return out
}

// isTestName follows the go tool: "TestX", "Test_x" and "Test", not "Testing".
func isTestName(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return false
	}
	first, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLower(first)
}

// statesOutput reports an example with an "Output:" comment; the go tool only
// compiles the others.
func statesOutput(tree *ast.File, f *ast.FuncDecl) bool {
	for _, group := range tree.Comments {
		if group.Pos() < f.Body.Pos() || group.End() > f.Body.End() {
			continue
		}
		text := strings.ToLower(strings.TrimSpace(group.Text()))
		if strings.HasPrefix(text, "output:") || strings.HasPrefix(text, "unordered output:") {
			return true
		}
	}
	return false
}
