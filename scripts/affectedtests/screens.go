package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	// vitestFile is test.include in vite.config.ts.
	vitestFile = regexp.MustCompile(`^(src|tests)/.*\.test\.tsx?$`)
	// importPath is every quoted relative or "@/" path. That covers import, export
	// from, import(), require, vi.mock and import.meta.glob. A path in other text
	// can only pick a test too many.
	importPath = regexp.MustCompile("[\"'`]((?:\\.\\.?/|@/)[^\"'`\\n]+)[\"'`]")
	// exportFrom is what an index file hands on.
	exportFrom = regexp.MustCompile(`\bexport\b[^"';]*\bfrom\s*["']((?:\.\.?/|@/)[^"'\n]+)["']`)
	indexFile  = regexp.MustCompile(`(^|/)index\.(tsx?|jsx?|mjs)$`)
)

// pickScreenTests returns the vitest files that changed or that import a changed
// file directly. It works on paths only, so a deleted file is found as well.
func pickScreenTests(changed []string) ([]string, error) {
	if len(changed) == 0 {
		return nil, nil
	}
	out, err := git("ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "src", "packages", "tests")
	if err != nil {
		return nil, err
	}
	files := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	slices.Sort(files)
	files = slices.Compact(files)

	wanted := map[string]bool{}
	for _, name := range changed {
		addImportNames(wanted, name)
	}
	// Collected first and added after: an index file of an index file is a chain.
	var indexes []string
	for _, name := range files {
		if !indexFile.MatchString(name) {
			continue
		}
		hit, err := importsOne(name, exportFrom, wanted)
		if err != nil {
			return nil, err
		}
		if hit {
			indexes = append(indexes, name)
		}
	}
	for _, name := range indexes {
		addImportNames(wanted, name)
	}

	var tests []string
	for _, name := range files {
		if !vitestFile.MatchString(name) {
			continue
		}
		if _, err := os.Stat(filepath.FromSlash(name)); os.IsNotExist(err) { // a deleted test
			continue
		}
		if slices.Contains(changed, name) {
			tests = append(tests, name)
			continue
		}
		hit, err := importsOne(name, importPath, wanted)
		if err != nil {
			return nil, err
		}
		if hit {
			tests = append(tests, name)
		}
	}
	return tests, nil
}

// addImportNames adds the paths under which an import can name the file: with its
// ending, without it, with the ".js" of a ".ts" file, and the folder of an index.
func addImportNames(wanted map[string]bool, name string) {
	wanted[name] = true
	ext := path.Ext(name)
	bare := strings.TrimSuffix(name, ext)
	switch ext {
	case ".ts", ".tsx":
		wanted[bare+".js"], wanted[bare+".jsx"] = true, true
	case ".js", ".jsx", ".mjs":
	default: // styles, data and pictures are always imported with their ending
		return
	}
	wanted[bare] = true
	if path.Base(bare) == "index" {
		wanted[path.Dir(bare)] = true
	}
}

// importsOne reports that the file holds one of the wanted paths. The first group
// of form is the path as written.
func importsOne(name string, form *regexp.Regexp, wanted map[string]bool) (bool, error) {
	src, err := os.ReadFile(filepath.FromSlash(name))
	if os.IsNotExist(err) { // deleted, but still in the index
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, m := range form.FindAllSubmatch(src, -1) {
		spec, _, _ := strings.Cut(string(m[1]), "?") // "./icon.svg?raw"
		if rest, ok := strings.CutPrefix(spec, "@/"); ok {
			spec = path.Join("src", rest)
		} else {
			spec = path.Join(path.Dir(name), spec)
		}
		if wanted[spec] {
			return true, nil
		}
	}
	return false, nil
}
