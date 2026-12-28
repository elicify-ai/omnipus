//go:build darwin

package tools

import (
	"path/filepath"
	"testing"
)

func TestConnectedFolderDelete_DarwinAccentedSpellings(t *testing.T) {
	for _, sandboxOn := range []bool{false, true} {
		label := "sandbox-off"
		if sandboxOn {
			label = "sandbox-on"
		}
		t.Run(label, func(t *testing.T) {
			run := func(t *testing.T) {
				cases := []struct {
					label  string
					stored string
					other  string
				}{
					{"stored-nfc-command-nfd", cdelNameAccentNFC, cdelNameAccentNFD},
					{"stored-nfd-command-nfc", cdelNameAccentNFD, cdelNameAccentNFC},
				}
				for _, c := range cases {
					t.Run(c.label, func(t *testing.T) {
						t.Run("link-spelling-rm-r-slash", func(t *testing.T) {
							w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNameAccentNFC, hostName: c.stored})
							expected := cdelSeedHost(t, w.host, false)
							before := cdelWorkspaceEntries(t, w.work)
							command := "rm -r " + cdelQuote(filepath.Join(filepath.Dir(w.link), c.other)+"/")
							res := cdelRun(t, w, command, nil)
							cdelAssertRefusedIntact(t, w, res, expected, before)
						})
						t.Run("real-spelling-rm-r", func(t *testing.T) {
							w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNameAccentNFC, hostName: c.stored})
							expected := cdelSeedHost(t, w.host, false)
							before := cdelWorkspaceEntries(t, w.work)
							command := "rm -r " + cdelQuote(filepath.Join(filepath.Dir(w.host), c.other))
							res := cdelRun(t, w, command, nil)
							cdelAssertRefusedIntact(t, w, res, expected, before)
						})
					})
				}
			}
			if sandboxOn {
				runMacFolderSandbox(t, run)
			} else {
				run(t)
			}
		})
	}
}
