// importfix removes imports an overlay file no longer uses and reports
// selectors whose package import is missing. It works on the parsed Go AST,
// never on text guesses, and uses only the Go standard library.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type removal struct {
	file   string
	line   int
	path   string
	local  string
	whole  bool
	start  int
	end    int
	spec   *ast.ImportSpec
	reason string
}

func isVersion(name string) bool {
	if len(name) < 2 || name[0] != 'v' {
		return false
	}
	for _, r := range name[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func importLocal(is *ast.ImportSpec, pth string) (local string, certain bool, keep bool) {
	if is.Name != nil {
		switch is.Name.Name {
		case "_", ".":
			return "", false, true
		default:
			return is.Name.Name, true, false
		}
	}
	base := path.Base(pth)
	if base == "C" {
		return "", false, true
	}
	if token.IsIdentifier(base) && !isVersion(base) {
		return base, true, false
	}
	return "", false, false
}

func addCandidate(out *[]string, s string) {
	if token.IsIdentifier(s) && s != "_" && s != "." {
		*out = append(*out, s)
	}
	if i := strings.LastIndex(s, "-"); i >= 0 {
		addCandidateNoDash(out, s[i+1:])
	}
	if strings.HasPrefix(s, "go-") {
		addCandidateNoDash(out, s[3:])
	}
}

func addCandidateNoDash(out *[]string, s string) {
	if token.IsIdentifier(s) && s != "_" && s != "." {
		*out = append(*out, s)
	}
}

// importCandidates lists plausible package names for an import whose path
// does not end in a plain package name (version suffix, dotted gopkg path, or
// hyphenated repository name). Used only to avoid false "missing import"
// reports; such imports are never auto-removed unless the path base is a
// plain identifier.
func importCandidates(pth string) []string {
	var out []string
	base := path.Base(pth)
	if isVersion(base) {
		addCandidate(&out, path.Base(path.Dir(pth)))
	}
	if i := strings.Index(base, "."); i > 0 {
		addCandidate(&out, base[:i])
	}
	if !token.IsIdentifier(base) {
		addCandidate(&out, base)
	}
	return out
}

func declNames(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			if x.Recv == nil && x.Name != nil {
				names[x.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, s := range x.Specs {
				switch y := s.(type) {
				case *ast.ValueSpec:
					for _, n := range y.Names {
						names[n.Name] = true
					}
				case *ast.TypeSpec:
					names[y.Name.Name] = true
				}
			}
		}
	}
	return names
}

var siblingCache = map[string]map[string]bool{}

func siblingPackageNames(root, rel, pkg string) map[string]bool {
	key := filepath.Dir(rel) + "\x00" + pkg
	if cached, ok := siblingCache[key]; ok {
		return cached
	}
	names := map[string]bool{}
	dir := filepath.Join(root, filepath.Dir(rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		siblingCache[key] = names
		return names
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, full, nil, 0)
		if err != nil || f.Name.Name != pkg {
			continue
		}
		for n := range declNames(f) {
			names[n] = true
		}
	}
	siblingCache[key] = names
	return names
}

func allDeclaredNames(f *ast.File) map[string]bool {
	names := declNames(f)
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Name != nil {
				names[x.Name.Name] = true
			}
			addFieldNames(names, x.Recv)
			if x.Type != nil {
				addFieldNames(names, x.Type.TypeParams)
				addFieldNames(names, x.Type.Params)
				addFieldNames(names, x.Type.Results)
			}
		case *ast.FuncLit:
			if x.Type != nil {
				addFieldNames(names, x.Type.TypeParams)
				addFieldNames(names, x.Type.Params)
				addFieldNames(names, x.Type.Results)
			}
		case *ast.ValueSpec:
			for _, n := range x.Names {
				names[n.Name] = true
			}
		case *ast.TypeSpec:
			names[x.Name.Name] = true
			addFieldNames(names, x.TypeParams)
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						names[id.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if id, ok := x.Key.(*ast.Ident); ok {
				names[id.Name] = true
			}
			if id, ok := x.Value.(*ast.Ident); ok {
				names[id.Name] = true
			}
		}
		return true
	})
	return names
}

func addFieldNames(names map[string]bool, fl *ast.FieldList) {
	if fl == nil {
		return
	}
	for _, field := range fl.List {
		for _, n := range field.Names {
			names[n.Name] = true
		}
	}
}

func lineOf(fset *token.FileSet, p token.Pos) int {
	return fset.Position(p).Line
}

func main() {
	root := flag.String("root", "", "original source root")
	out := flag.String("out", "", "overlay output root")
	flag.Parse()
	if *root == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: importfix -root <source> -out <overlay>")
		os.Exit(2)
	}
	rootAbs, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "IMPORTFIX error: %v\n", err)
		os.Exit(2)
	}
	outAbs, err := filepath.Abs(*out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "IMPORTFIX error: %v\n", err)
		os.Exit(2)
	}

	var files []string
	err = filepath.WalkDir(outAbs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".go") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "IMPORTFIX walk error: %v\n", err)
		os.Exit(1)
	}
	sort.Strings(files)

	removed := 0
	missingCount := 0
	parseErrors := 0

	for _, full := range files {
		rel, relErr := filepath.Rel(outAbs, full)
		if relErr != nil {
			rel = full
		}
		rel = filepath.ToSlash(rel)
		src, err := os.ReadFile(full)
		if err != nil {
			fmt.Printf("IMPORTFIX ERROR %s: %v\n", rel, err)
			parseErrors++
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, full, src, parser.ParseComments)
		if err != nil {
			fmt.Printf("IMPORTFIX PARSE-ERROR %s: %v\n", rel, err)
			parseErrors++
			continue
		}

		type impInfo struct {
			spec    *ast.ImportSpec
			pth     string
			local   string
			certain bool
			keep    bool
			line    int
		}
		var imports []impInfo
		imported := map[string]bool{}
		declBySpec := map[*ast.ImportSpec]*ast.GenDecl{}
		for _, d := range file.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.IMPORT {
				continue
			}
			for _, s := range gd.Specs {
				is, ok := s.(*ast.ImportSpec)
				if !ok {
					continue
				}
				pth, _ := strconv.Unquote(is.Path.Value)
				local, certain, keep := importLocal(is, pth)
				if local != "" {
					imported[local] = true
				}
				if local == "" {
					for _, cand := range importCandidates(pth) {
						imported[cand] = true
					}
				}
				imports = append(imports, impInfo{is, pth, local, certain, keep, lineOf(fset, is.Pos())})
				declBySpec[is] = gd
			}
		}

		roots := map[string][]*ast.Ident{}
		ast.Inspect(file, func(n ast.Node) bool {
			if se, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := se.X.(*ast.Ident); ok {
					roots[id.Name] = append(roots[id.Name], id)
				}
			}
			return true
		})

		fileDeclared := allDeclaredNames(file)
		siblings := siblingPackageNames(rootAbs, rel, file.Name.Name)

		// Missing-import report: selector root neither imported here nor
		// declared in this file or a sibling in the same package.
		for name, ids := range roots {
			if imported[name] || fileDeclared[name] || siblings[name] {
				continue
			}
			unresolved := []*ast.Ident{}
			for _, id := range ids {
				if id.Obj == nil {
					unresolved = append(unresolved, id)
				}
			}
			if len(unresolved) == 0 {
				continue
			}
			line := lineOf(fset, unresolved[0].Pos())
			fmt.Printf("IMPORTFIX MISSING %s:%d selector %q is not declared and no import supplies it\n", rel, line, name)
			missingCount++
		}

		// Decide which imports are unused. A selector root with a resolved
		// ast.Obj is a local/package declaration, not an imported package.
		removeSpecs := map[*ast.ImportSpec]bool{}
		removeInfo := map[*ast.ImportSpec]impInfo{}
		for _, im := range imports {
			if im.keep || im.local == "" {
				continue
			}
			used := false
			for _, id := range roots[im.local] {
				if id.Obj == nil {
					used = true
					break
				}
			}
			if used {
				continue
			}
			if !im.certain {
				fmt.Printf("IMPORTFIX UNCERTAIN %s:%d import %q could not be matched to a package name; kept\n", rel, im.line, im.pth)
				continue
			}
			removeSpecs[im.spec] = true
			removeInfo[im.spec] = im
		}
		if len(removeSpecs) == 0 {
			continue
		}

		// Remove whole import declaration when all its specs are unused;
		// otherwise remove only the unused spec lines.
		removeLines := map[int]bool{}
		removals := []removal{}
		for _, d := range file.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.IMPORT {
				continue
			}
			total := 0
			gone := 0
			for _, s := range gd.Specs {
				if is, ok := s.(*ast.ImportSpec); ok {
					total++
					if removeSpecs[is] {
						gone++
					}
				}
			}
			if total == 0 || gone == 0 {
				continue
			}
			if gone == total {
				start := lineOf(fset, gd.Pos())
				end := lineOf(fset, gd.End())
				for ln := start; ln <= end; ln++ {
					removeLines[ln] = true
				}
				for _, s := range gd.Specs {
					if is, ok := s.(*ast.ImportSpec); ok {
						im := removeInfo[is]
						removals = append(removals, removal{file: rel, line: im.line, path: im.pth, local: im.local, whole: true, start: start, end: end, spec: is})
					}
				}
			} else {
				for _, s := range gd.Specs {
					is, ok := s.(*ast.ImportSpec)
					if !ok || !removeSpecs[is] {
						continue
					}
					im := removeInfo[is]
					start := lineOf(fset, is.Pos())
					end := lineOf(fset, is.End())
					for ln := start; ln <= end; ln++ {
						removeLines[ln] = true
					}
					removals = append(removals, removal{file: rel, line: im.line, path: im.pth, local: im.local, start: start, end: end, spec: is})
				}
			}
		}
		if len(removals) == 0 {
			continue
		}

		lines := strings.SplitAfter(string(src), "\n")
		var b strings.Builder
		for i, ln := range lines {
			if removeLines[i+1] {
				continue
			}
			b.WriteString(ln)
		}
		newSrc := b.String()
		newFset := token.NewFileSet()
		if _, err := parser.ParseFile(newFset, full, newSrc, parser.ParseComments); err != nil {
			fmt.Printf("IMPORTFIX REJECT %s: removal would break parse: %v\n", rel, err)
			parseErrors++
			continue
		}
		st, err := os.Stat(full)
		mode := os.FileMode(0o644)
		if err == nil {
			mode = st.Mode().Perm()
		}
		if err := os.WriteFile(full, []byte(newSrc), mode); err != nil {
			fmt.Printf("IMPORTFIX WRITE-ERROR %s: %v\n", rel, err)
			parseErrors++
			continue
		}
		for _, r := range removals {
			where := fmt.Sprintf("%s:%d", r.file, r.line)
			if r.whole {
				where = fmt.Sprintf("%s:%d-%d", r.file, r.start, r.end)
			}
			fmt.Printf("IMPORTFIX REMOVED %s import %q (unused)\n", where, r.path)
			removed++
		}
	}

	fmt.Printf("IMPORTFIX SUMMARY files=%d removed=%d missing=%d errors=%d\n", len(files), removed, missingCount, parseErrors)
	if parseErrors > 0 {
		os.Exit(1)
	}
	if missingCount > 0 {
		os.Exit(2)
	}
}
