//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// #2305 (ROWS 4, code review 5): a shell write into Omnipus's own data folder
// follows the data folder's own rules, as before this change, with and without
// the kernel lock. media and the chat's own uploads folder are writable
// without a card; another chat's uploads, config.json and an unknown folder in
// the data folder stay refused; a folder outside the data folder that is not
// connected stays refused.
func TestShellDataFolderWrites2305(t *testing.T) {
	for _, locked := range []bool{false, true} {
		lock := "without_lock"
		if locked {
			lock = "with_lock"
		}
		t.Run(lock, func(t *testing.T) {
			w := cdelNewWorld(t, locked, cdelOptions{mountName: cdelNamePlain})
			source := filepath.Join(w.work, "source.txt")
			require.NoError(t, os.WriteFile(source, []byte("copied"), 0o644))
			outside := filepath.Join(filepath.Dir(w.hostReal), "elsewhere")
			require.NoError(t, os.MkdirAll(outside, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(outside, "old.txt"), []byte("old"), 0o644))

			writable := []struct{ name, rel string }{
				{"media", "media"},
				{"own_uploads", filepath.Join("uploads", "session-1")},
			}
			for _, p := range writable {
				t.Run(p.name, func(t *testing.T) {
					dir := filepath.Join(w.home, p.rel)
					require.NoError(t, os.MkdirAll(dir, 0o755))
					redirected := filepath.Join(dir, "note.txt")
					res := cdelRun(t, w, "printf x > "+cdelQuote(redirected), nil)
					require.False(t, res.IsError, "redirect into %s must run: %s", p.name, res.ForLLM)
					data, err := os.ReadFile(redirected)
					require.NoError(t, err)
					require.Equal(t, "x", string(data))

					touched := filepath.Join(dir, "touched.txt")
					res = cdelRun(t, w, "touch "+cdelQuote(touched), nil)
					require.False(t, res.IsError, "touch in %s must run: %s", p.name, res.ForLLM)
					require.FileExists(t, touched)

					copied := filepath.Join(dir, "copied.txt")
					res = cdelRun(t, w, "cp "+cdelQuote(source)+" "+cdelQuote(copied), nil)
					require.False(t, res.IsError, "cp into %s must run: %s", p.name, res.ForLLM)
					data, err = os.ReadFile(copied)
					require.NoError(t, err)
					require.Equal(t, "copied", string(data))
				})
			}

			refused := []struct{ name, path string }{
				{"other_chat_uploads", filepath.Join(w.home, "uploads", "session-2", "old.txt")},
				{"config_json", filepath.Join(w.home, "config.json")},
				{"unknown_folder", filepath.Join(w.home, "somewhere", "old.txt")},
				{"outside_not_connected", filepath.Join(outside, "old.txt")},
			}
			for _, p := range refused {
				t.Run(p.name, func(t *testing.T) {
					require.NoError(t, os.MkdirAll(filepath.Dir(p.path), 0o755))
					require.NoError(t, os.WriteFile(p.path, []byte("old"), 0o644))
					for _, command := range []string{
						"printf x > " + cdelQuote(p.path),
						"touch " + cdelQuote(p.path),
						"mkdir -p " + cdelQuote(p.path+".d"),
						"cp " + cdelQuote(source) + " " + cdelQuote(p.path),
					} {
						res := cdelRun(t, w, command, nil)
						require.True(t, res.IsError, "write into %s must be refused: %s", p.name, command)
						data, err := os.ReadFile(p.path)
						require.NoError(t, err)
						require.Equal(t, "old", string(data), "the refused write must leave %s unchanged", p.path)
						require.NoFileExists(t, p.path+".d")
					}
				})
			}
			t.Run("link_inside_data_folder_to_outside", func(t *testing.T) {
				target := filepath.Join(outside, "link-target.txt")
				require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
				link := filepath.Join(w.home, "media", "link-out.txt")
				require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
				require.NoError(t, os.Symlink(target, link))
				res := cdelRun(t, w, "printf x > "+cdelQuote(link), nil)
				require.True(t, res.IsError, "a link inside the data folder pointing outside stays refused")
				data, err := os.ReadFile(target)
				require.NoError(t, err)
				require.Equal(t, "old", string(data), "the refused write must leave the link target unchanged")
			})
			require.Zero(t, w.requester.callCount(), "a data-folder write never raises a card")
		})
	}
}
