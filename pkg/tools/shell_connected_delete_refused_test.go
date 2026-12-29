//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectedFolderDeleteRows_RefusedNoLock(t *testing.T) {
	cdelRunRefusedRows(t, false)
	cdelRunModeRows(t, false)
}

func cdelRefusedHashName(t *testing.T, sandboxOn bool) {
	t.Helper()
	opts := cdelOptions{mountName: cdelNameProjectHash}
	t.Run("escaped-space-hash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, opts, func(*cdelWorld) string {
			return `rm -rf Project\ #1/`
		}, nil)
	})
	t.Run("echo-then-escaped-space-hash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, opts, func(*cdelWorld) string {
			return `echo ok && rm -rf Project\ #1/`
		}, nil)
	})
	t.Run("cd-parent-escaped-space-hash", func(t *testing.T) {
		makeSub := func(w *cdelWorld) {
			require.NoError(t, os.MkdirAll(filepath.Join(w.work, "sub"), 0o755))
		}
		cdelRefusalCaseWith(t, sandboxOn, opts, makeSub, func(*cdelWorld) string {
			return `cd .. && rm -rf Project\ #1/`
		}, func(*cdelWorld) map[string]any {
			return map[string]any{"cwd": "sub"}
		}, nil)
	})
	t.Run("quoted-hash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, opts, func(*cdelWorld) string {
			return `rm -rf "Project #1/"`
		}, nil)
	})
}

func cdelRunRefusedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("forms", func(t *testing.T) { cdelRefusedForms(t, sandboxOn) })
	t.Run("names", func(t *testing.T) { cdelRefusedNames(t, sandboxOn) })
	t.Run("globs-and-paths", func(t *testing.T) { cdelRefusedGlobsAndPaths(t, sandboxOn) })
	t.Run("new-cases", func(t *testing.T) { cdelRefusedNewCases(t, sandboxOn) })
	t.Run("hash-name", func(t *testing.T) { cdelRefusedHashName(t, sandboxOn) })
	t.Run("preapproval", func(t *testing.T) { cdelPreApprovalRefusedRows(t, sandboxOn) })
}

func cdelRefusedForms(t *testing.T, sandboxOn bool) {
	t.Helper()
	plain := cdelNamePlain
	rows := []struct {
		label   string
		command string
		opts    cdelOptions
	}{
		{"rm-link", "rm photos", cdelOptions{mountName: plain}},
		{"rm-r-link", "rm -r photos", cdelOptions{mountName: plain}},
		{"rm-r-link-slash", "rm -r photos/", cdelOptions{mountName: plain}},
		{"rm-r-dot-slash", "rm -r ./photos/", cdelOptions{mountName: plain}},
		{"rm-r-link-double-slash", "rm -r photos//", cdelOptions{mountName: plain}},
		{"rm-r-link-dot", "rm -r photos/.", cdelOptions{mountName: plain}},
		{"unlink-link", "unlink photos", cdelOptions{mountName: plain}},
		{"shred-link", "shred -u photos", cdelOptions{mountName: plain}},
		{"shred-link-slash", "shred -u photos/", cdelOptions{mountName: plain}},
		{"rmdir-link-slash", "rmdir photos/", cdelOptions{mountName: plain}},
		{"rmdir-link-slash-empty", "rmdir photos/", cdelOptions{mountName: plain, emptyHost: true}},
		{"mv-link-x", "mv photos moved-away", cdelOptions{mountName: plain}},
		{"mv-link-slash-x", "mv photos/ moved-away", cdelOptions{mountName: plain}},
		{"find-link-delete", "find photos/ -delete", cdelOptions{mountName: plain}},
	}
	for _, row := range rows {
		t.Run(row.label, func(t *testing.T) {
			cdelRefusalCase(t, sandboxOn, row.opts, func(*cdelWorld) string { return row.command }, nil)
		})
	}

	t.Run("rm-r-full-workspace-path-slash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: plain}, func(w *cdelWorld) string {
			return "rm -r " + cdelQuote(w.link+"/")
		}, nil)
	})
	t.Run("real-path-rm-r", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: plain}, func(w *cdelWorld) string {
			return "rm -r " + cdelQuote(w.host)
		}, nil)
	})
	t.Run("real-path-rm-r-slash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: plain}, func(w *cdelWorld) string {
			return "rm -r " + cdelQuote(w.host+"/")
		}, nil)
	})
	t.Run("real-path-mv", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: plain}, func(w *cdelWorld) string {
			return "mv " + cdelQuote(w.host) + " moved-away"
		}, nil)
	})
}

func cdelRefusedNames(t *testing.T, sandboxOn bool) {
	t.Helper()
	names := []struct {
		label string
		name  string
	}{
		{"plain", cdelNamePlain},
		{"space", cdelNameSpace},
		{"trip-brackets", cdelNameTrip},
		{"accent-nfc", cdelNameAccentNFC},
	}
	for _, n := range names {
		t.Run(n.label, func(t *testing.T) {
			t.Run("rm", func(t *testing.T) {
				cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: n.name}, func(*cdelWorld) string {
					return "rm " + cdelQuote(n.name)
				}, nil)
			})
			t.Run("rm-r-slash", func(t *testing.T) {
				cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: n.name}, func(*cdelWorld) string {
					return "rm -r " + cdelQuote(n.name+"/")
				}, nil)
			})
			t.Run("mv", func(t *testing.T) {
				cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: n.name}, func(*cdelWorld) string {
					return "mv " + cdelQuote(n.name) + " moved-away"
				}, nil)
			})
		})
	}
}

func cdelRefusedGlobsAndPaths(t *testing.T, sandboxOn bool) {
	t.Helper()
	plain := cdelNamePlain
	t.Run("rm-r-star-slash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: plain, withPlainDir: true}, func(*cdelWorld) string {
			return "rm -r */"
		}, nil)
	})
	t.Run("rm-r-fot-star-slash", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: cdelNameSpace, withPlainDir: true}, func(*cdelWorld) string {
			return "rm -r Fot*/"
		}, nil)
	})
	t.Run("cd-parent-rm-r-link-slash", func(t *testing.T) {
		makeSub := func(w *cdelWorld) {
			require.NoError(t, os.MkdirAll(filepath.Join(w.work, "sub"), 0o755))
		}
		cdelRefusalCaseWith(t, sandboxOn, cdelOptions{mountName: plain}, makeSub, func(*cdelWorld) string {
			return "cd .. && rm -rf photos/"
		}, func(*cdelWorld) map[string]any {
			return map[string]any{"cwd": "sub"}
		}, nil)
	})
	t.Run("cwd-parent-rm-r-link-slash", func(t *testing.T) {
		makeSub := func(w *cdelWorld) {
			require.NoError(t, os.MkdirAll(filepath.Join(w.work, "sub"), 0o755))
		}
		cdelRefusalCaseWith(t, sandboxOn, cdelOptions{mountName: plain}, makeSub, func(*cdelWorld) string {
			return "rm -r ../photos/"
		}, func(*cdelWorld) map[string]any {
			return map[string]any{"cwd": "sub"}
		}, nil)
	})
}
