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
// file directly, and the changed files without any of them. It works on paths
// only, so a deleted file is found as well.
func pickScreenTests(changed []string) (tests, untested []string, err error) {
	if len(changed) == 0 {
		return nil, nil, nil
	}
	out, err := git("ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "src", "packages", "tests")
	if err != nil {
		return nil, nil, err
	}
	files := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	slices.Sort(files)
	files = slices.Compact(files)

	wanted := importNames{}
	for _, name := range changed {
		wanted.add(name, name)
	}
	// Collected first and added after: an index file of an index file is a chain.
	indexes := map[string][]string{}
	for _, name := range files {
		if indexFile.MatchString(name) {
			if indexes[name], err = wanted.in(name, exportFrom); err != nil {
				return nil, nil, err
			}
		}
	}
	for name, exported := range indexes {
		wanted.add(name, exported...)
	}

	tested := map[string]bool{}
	for _, name := range files {
		if !vitestFile.MatchString(name) {
			continue
		}
		if _, statErr := os.Stat(filepath.FromSlash(name)); os.IsNotExist(statErr) { // a deleted test
			continue
		}
		hits, err := wanted.in(name, importPath)
		if err != nil {
			return nil, nil, err
		}
		if slices.Contains(changed, name) {
			hits = append(hits, name)
		}
		if len(hits) > 0 {
			tests = append(tests, name)
		}
		for _, hit := range hits {
			tested[hit] = true
		}
	}
	for _, name := range changed {
		if !tested[name] {
			untested = append(untested, name)
		}
	}
	return tests, untested, nil
}

// importNames maps a path as an import can write it to the changed files behind it.
type importNames map[string][]string

// add notes the paths under which an import can name the file: with its ending,
// without it, with the ".js" of a ".ts" file, and the folder of an index.
func (w importNames) add(name string, changed ...string) {
	if len(changed) == 0 {
		return
	}
	ext := path.Ext(name)
	bare := strings.TrimSuffix(name, ext)
	paths := []string{name}
	switch ext { // styles, data and pictures are always imported with their ending
	case ".ts", ".tsx":
		paths = append(paths, bare, bare+".js", bare+".jsx")
	case ".js", ".jsx", ".mjs":
		paths = append(paths, bare)
	}
	if len(paths) > 1 && path.Base(bare) == "index" {
		paths = append(paths, path.Dir(bare))
	}
	for _, p := range paths {
		w[p] = append(w[p], changed...)
	}
}

// in returns the changed files that the file names. The first group of form is
// the path as written.
func (w importNames) in(name string, form *regexp.Regexp) ([]string, error) {
	src, err := os.ReadFile(filepath.FromSlash(name))
	if os.IsNotExist(err) { // deleted, but still in the index
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var hits []string
	for _, m := range form.FindAllSubmatch(src, -1) {
		spec, _, _ := strings.Cut(string(m[1]), "?") // "./icon.svg?raw"
		if rest, ok := strings.CutPrefix(spec, "@/"); ok {
			spec = path.Join("src", rest)
		} else {
			spec = path.Join(path.Dir(name), spec)
		}
		hits = append(hits, w[spec]...)
	}
	return hits, nil
}
