package browser

// file_names_test.go: files whose names have letters outside ASCII, with a real
// Chrome. A container often names no locale at all, so these tests set the
// environment themselves: with the one of the test machine they would be green
// without proving anything.
//
// Only Chrome up to 159 loses such names. With 160 or newer these tests are green
// even without cdppipe/locale.go, so there they don't show that it works.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// setLocale makes set the only locale variables of this test.
func setLocale(t *testing.T, set map[string]string) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "LANG" || name == "LANGUAGE" || strings.HasPrefix(name, "LC_") {
			t.Setenv(name, "") // puts the old value back after the test
			require.NoError(t, os.Unsetenv(name))
		}
	}
	for name, value := range set {
		t.Setenv(name, value)
	}
}

// locales are the environments that a browser may be started in.
var locales = map[string]map[string]string{
	"nothing set":         {},
	"LC_ALL=C":            {"LC_ALL": "C"},
	"UTF-8 already there": {"LANG": "C.UTF-8"},
}

const spacedUmlautName = "Überblick mit Leerzeichen.txt"

// fileNames has an umlaut, a letter with a combining accent and other scripts.
var fileNames = []string{
	"plain.txt", spacedUmlautName, "Ünicode.txt", "Cafe\u0301.txt", "Straße.txt", "日本語.txt",
}

// writeNamedFiles writes one file per name into dir, each with its own size.
func writeNamedFiles(t *testing.T, dir string, names []string) (paths []any, want []string) {
	t.Helper()
	for i, name := range names {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, make([]byte, i+1), 0o644))
		paths = append(paths, path)
		want = append(want, fmt.Sprintf("%s %d", name, i+1))
	}
	return paths, want
}

// sameNames compares lists of names. macOS may write one letter in two ways.
func sameNames(t *testing.T, want, got []string, message string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		for _, list := range []*[]string{&want, &got} {
			*list = slices.Clone(*list)
			for i, name := range *list {
				(*list)[i] = norm.NFC.String(name)
			}
		}
	}
	require.ElementsMatch(t, want, got, message)
}

// pickedFiles is what the upload page printed: one line per file, name and size.
func pickedFiles(t *testing.T, registry *tools.ToolRegistry) []string {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.getElementById('picked').textContent"})
	require.False(t, res.IsError, "reading the page must succeed; got: %s", res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	return strings.Split(text, "\n")
}

func TestFileNames_AllReachThePageInEveryLocale(t *testing.T) {
	for name, set := range locales {
		t.Run(name, func(t *testing.T) {
			setLocale(t, set)
			registry, home := parityAreaRegistry(t)
			srv := parityPages(t)

			for way, where := range map[string]map[string]any{
				"through the button": {"role": "button", "name": "Choose files"},
				"into the field":     {"selector": "#files"},
				"dropped":            {"text": "Drop here", "drop": true},
			} {
				dir := filepath.Join(home, way)
				require.NoError(t, os.Mkdir(dir, 0o700))
				paths, want := writeNamedFiles(t, dir, fileNames)
				parityNavigate(t, registry, srv.MainURL("/upload"))
				where["path"] = paths
				res := parityExec(t, registry, "browser_upload_file", where)
				require.False(t, res.IsError, "%s: the upload must succeed; got: %s", way, res.ForLLM)
				sameNames(t, want, pickedFiles(t, registry), way+": the page has all files with their names")
			}
		})
	}
}

func TestFileNames_ADownloadKeepsItsNameInEveryLocale(t *testing.T) {
	for name, set := range locales {
		t.Run(name, func(t *testing.T) {
			setLocale(t, set)
			registry, _, home := parityDownloadRegistry(t)
			srv := parityPages(t)

			res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#umlaut")
			require.False(t, res.IsError, "the download must succeed; got: %s", res.ForLLM)
			require.Contains(t, norm.NFC.String(res.ForLLM), spacedUmlautName, "the result names the file")
			sameNames(t, []string{spacedUmlautName}, parityListDir(t, filepath.Join(home, "downloads")),
				"the file has its name")
		})
	}
}

// The folder of the program and the working folder may have such names, too.
func TestFileNames_FoldersWithUmlauts(t *testing.T) {
	setLocale(t, nil)
	cfg := parityCfgProfile(t, filepath.Join(t.TempDir(), "Profil für Jürgen"))
	mgr, err := NewBrowserManager(cfg, securityCheckerForParity())
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)
	home := filepath.Join(t.TempDir(), "Büro Müller")
	require.NoError(t, os.Mkdir(home, 0o755))
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, home, true))
	srv := parityPages(t)

	paths, want := writeNamedFiles(t, home, []string{"plain.txt"})
	parityNavigate(t, registry, srv.MainURL("/upload"))
	res := parityExec(t, registry, "browser_upload_file", map[string]any{"path": paths, "selector": "#photo"})
	require.False(t, res.IsError, "the upload must succeed; got: %s", res.ForLLM)
	sameNames(t, want, pickedFiles(t, registry), "a file of that folder reaches the page")

	for _, format := range []string{"jpeg", "pdf"} {
		res = parityExec(t, registry, "browser_screenshot", map[string]any{"format": format})
		require.False(t, res.IsError, "%s must succeed; got: %s", format, res.ForLLM)
		path := findFilePath(decodeFirstJSON(t, res.ForLLM))
		if !filepath.IsAbs(path) {
			path = filepath.Join(home, path)
		}
		require.FileExists(t, path, "the %s is in that folder", format)
	}

	res = parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	require.False(t, res.IsError, "the download must succeed; got: %s", res.ForLLM)
	require.Equal(t, []string{"report.csv"}, parityListDir(t, filepath.Join(home, "downloads")))
}
