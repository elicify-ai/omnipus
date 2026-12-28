//go:build darwin

package tools

// Real-accent spelling rows for macOS. Before a row runs it proves that the
// disk really treats both spellings as the same folder; a row whose folder
// cannot be proved is reported as not run, never passed. Each row runs with
// the temp folder exactly as returned and as resolved, with and without the
// platform sandbox, and in both directions.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

type darwinSpelling struct {
	label, stored, command string
}

func darwinSpellings(storedNFC, storedNFD string) []darwinSpelling {
	return []darwinSpelling{
		{"stored-nfc-command-nfd", storedNFC, storedNFD},
		{"stored-nfd-command-nfc", storedNFD, storedNFC},
	}
}

func darwinBase(t *testing.T, resolved bool) string {
	t.Helper()
	raw := t.TempDir()
	macFolderCheckScratch(t, raw)
	if !resolved {
		return raw
	}
	res, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	return res
}

func darwinProveSpelling(t *testing.T, parent, stored, command string) {
	t.Helper()
	a := filepath.Join(parent, stored)
	b := filepath.Join(parent, command)
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA != nil || errB != nil || !os.SameFile(ia, ib) {
		spellingMarkRowDiskSkip()
		t.Skipf("not run: disk does not accept %q and %q as the same folder (errA=%v errB=%v)", stored, command, errA, errB)
	}
	probeName := "spelling-probe-" + strings.ReplaceAll(t.Name(), "/", "--")
	probeA := filepath.Join(a, probeName)
	if err := os.WriteFile(probeA, []byte("probe"), 0o600); err != nil {
		spellingMarkRowDiskSkip()
		t.Skipf("not run: disk does not let the stored spelling write in the folder: %v", err)
	}
	data, readErr := os.ReadFile(filepath.Join(b, probeName))
	if readErr != nil || string(data) != "probe" {
		_ = os.Remove(probeA)
		spellingMarkRowDiskSkip()
		t.Skipf("not run: disk does not show the file through the other spelling (err=%v content=%q)", readErr, data)
	}
	require.NoError(t, os.Remove(probeA))
}

func darwinLoop(t *testing.T, run func(t *testing.T, base string, sandboxOn bool, d darwinSpelling)) {
	t.Helper()
	darwinLoopForNames(t, spellingFotosNFC, spellingFotosNFD, run)
}

func darwinLoopForNames(t *testing.T, nfc, nfd string, run func(t *testing.T, base string, sandboxOn bool, d darwinSpelling)) {
	t.Helper()
	darwinLoopOver(t, []bool{true, false}, darwinBase, darwinSpellings(nfc, nfd), run)
}

// darwinTwoAddressBase returns a test folder by its resolved address, or by
// the address through a link that the row makes itself. The two addresses
// differ even when the home folder is reached without a link.
func darwinTwoAddressBase(t *testing.T, resolved bool) string {
	t.Helper()
	folder := darwinBase(t, true)
	if resolved {
		return folder
	}
	link := filepath.Join(darwinBase(t, true), "link")
	require.NoError(t, os.Symlink(folder, link))
	through, err := filepath.EvalSymlinks(link)
	require.NoError(t, err)
	require.Equal(t, folder, through)
	require.NotEqual(t, folder, link)
	return link
}

func darwinLoopOver(t *testing.T, sandboxStates []bool, baseFor func(*testing.T, bool) string,
	spellings []darwinSpelling, run func(t *testing.T, base string, sandboxOn bool, d darwinSpelling),
) {
	t.Helper()
	for _, sandboxOn := range sandboxStates {
		for _, resolved := range []bool{false, true} {
			sb := "without-sandbox"
			if sandboxOn {
				sb = "with-sandbox"
			}
			baseLabel := "as-returned"
			if resolved {
				baseLabel = "resolved"
			}
			for _, d := range spellings {
				t.Run(sb+"/"+baseLabel+"/"+d.label, func(t *testing.T) {
					darwinSpellingSandboxLeg(t, sandboxOn, func(t *testing.T) {
						base := baseFor(t, resolved)
						run(t, base, sandboxOn, d)
					})
				})
			}
		}
	}
}

func darwinWorld(t *testing.T, base string, d darwinSpelling, sandboxOn bool) spellingWorld {
	t.Helper()
	parent := filepath.Join(base, "m1")
	w := newSpellingWorldAt(t, base, d.stored, ShellModeAsk, sandboxOn)
	darwinProveSpelling(t, parent, d.stored, d.command)
	return w
}

func darwinRunAllCommands(t *testing.T, w spellingWorld, d darwinSpelling) {
	t.Helper()
	cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
	resolvedWork, err := filepath.EvalSymlinks(w.work)
	require.NoError(t, err)
	src := filepath.Join(resolvedWork, "source-one.txt")
	require.NoError(t, os.WriteFile(src, []byte("one\n"), 0o644))
	touchPath := filepath.Join(cmdMount, "touch.txt")
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(touchPath)), "touch other spelling")
	spellingMustExist(t, filepath.Join(w.mount, "touch.txt"))
	spellingMarkRowRan()

	redirPath := filepath.Join(cmdMount, "redirect.txt")
	spellingAllowed(t, w.exec(t, "printf alpha > "+spellingQuote(redirPath)), "redirect other spelling")
	spellingMustHaveContent(t, filepath.Join(w.mount, "redirect.txt"), "alpha")
	spellingAllowed(t, w.exec(t, "printf beta >> "+spellingQuote(redirPath)), "append other spelling")
	spellingMustHaveContent(t, filepath.Join(w.mount, "redirect.txt"), "alphabeta")

	sub := filepath.Join(cmdMount, "sub")
	spellingAllowed(t, w.exec(t, "mkdir "+spellingQuote(sub)), "mkdir other spelling")
	spellingMustBeDir(t, filepath.Join(w.mount, "sub"))

	copied := filepath.Join(cmdMount, "copied.txt")
	spellingAllowed(t, w.exec(t, "cp "+spellingQuote(src)+" "+spellingQuote(copied)), "cp other spelling")
	spellingMustHaveContent(t, filepath.Join(w.mount, "copied.txt"), "one\n")

	moved := filepath.Join(cmdMount, "moved.txt")
	spellingAllowed(t, w.exec(t, "mv "+spellingQuote(src)+" "+spellingQuote(moved)), "mv other spelling")
	spellingMustHaveContent(t, filepath.Join(w.mount, "moved.txt"), "one\n")
	spellingMustBeAbsent(t, src)

	spellingAllowed(t, w.exec(t, "rm "+spellingQuote(touchPath)), "rm other spelling")
	spellingMustBeAbsent(t, filepath.Join(w.mount, "touch.txt"))
}

func TestFolderSpellingDarwin_Rows1To3(t *testing.T) {
	root := spellingStartRow(t)
	t.Run("row1-fotos", func(t *testing.T) {
		st := spellingStartRow(t)
		darwinLoopOver(t, []bool{true, false}, darwinTwoAddressBase, darwinSpellings(spellingFotosNFC, spellingFotosNFD), func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
			w := darwinWorld(t, base, d, sandboxOn)
			darwinRunAllCommands(t, w, d)
		})
		spellingFinishRow(t, st)
	})
	t.Run("row2-buero", func(t *testing.T) {
		st := spellingStartRow(t)
		darwinLoopOver(t, []bool{true, false}, darwinTwoAddressBase, darwinSpellings(spellingBueroNFC, spellingBueroNFD), func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
			w := darwinWorld(t, base, d, sandboxOn)
			darwinRunAllCommands(t, w, d)
		})
		spellingFinishRow(t, st)
	})
	t.Run("row3-buero-file", func(t *testing.T) {
		st := spellingStartRow(t)
		darwinLoopOver(t, []bool{true, false}, darwinTwoAddressBase, darwinSpellings(spellingBueroNFC, spellingBueroNFD), func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
			w := darwinWorld(t, base, d, sandboxOn)
			existing := filepath.Join(w.mount, "my file.txt")
			require.NoError(t, os.WriteFile(existing, []byte("keep"), 0o644))
			cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
			created := filepath.Join(cmdMount, "new file.txt")
			spellingAllowed(t, w.exec(t, "touch "+spellingQuote(created)), "create inside other spelling")
			spellingMustExist(t, filepath.Join(w.mount, "new file.txt"))
			spellingMarkRowRan()
			spellingAllowed(t, w.exec(t, "rm "+spellingQuote(created)), "delete inside other spelling")
			spellingMustBeAbsent(t, filepath.Join(w.mount, "new file.txt"))
			spellingMustHaveContent(t, existing, "keep")
		})
		spellingFinishRow(t, st)
	})
	spellingFinishRow(t, root)
}

func TestFolderSpellingDarwin_Row4SameSpelling(t *testing.T) {
	st := spellingStartRow(t)
	for _, sandboxOn := range []bool{true, false} {
		for _, resolved := range []bool{false, true} {
			sb := "without-sandbox"
			if sandboxOn {
				sb = "with-sandbox"
			}
			baseLabel := "as-returned"
			if resolved {
				baseLabel = "resolved"
			}
			t.Run(sb+"/"+baseLabel, func(t *testing.T) {
				darwinSpellingSandboxLeg(t, sandboxOn, func(t *testing.T) {
					base := darwinTwoAddressBase(t, resolved)
					w := newSpellingWorldAt(t, base, spellingFotosNFC, ShellModeAsk, sandboxOn)
					resolvedWork, err := filepath.EvalSymlinks(w.work)
					require.NoError(t, err)
					src := filepath.Join(resolvedWork, "row4.txt")
					require.NoError(t, os.WriteFile(src, []byte("row4\n"), 0o644))
					touch := filepath.Join(w.mount, "row4-touch")
					spellingAllowed(t, w.exec(t, "touch "+spellingQuote(touch)), "stored touch")
					spellingMustExist(t, touch)
					spellingMarkRowRan()
					redir := filepath.Join(w.mount, "row4-redirect")
					spellingAllowed(t, w.exec(t, "printf a > "+spellingQuote(redir)), "stored redirect")
					spellingAllowed(t, w.exec(t, "printf b >> "+spellingQuote(redir)), "stored append")
					spellingMustHaveContent(t, redir, "ab")
					sub := filepath.Join(w.mount, "row4-sub")
					spellingAllowed(t, w.exec(t, "mkdir "+spellingQuote(sub)), "stored mkdir")
					spellingMustBeDir(t, sub)
					cpDst := filepath.Join(w.mount, "row4-cp")
					spellingAllowed(t, w.exec(t, "cp "+spellingQuote(src)+" "+spellingQuote(cpDst)), "stored cp")
					spellingMustHaveContent(t, cpDst, "row4\n")
					mvDst := filepath.Join(w.mount, "row4-mv")
					spellingAllowed(t, w.exec(t, "mv "+spellingQuote(src)+" "+spellingQuote(mvDst)), "stored mv")
					spellingMustHaveContent(t, mvDst, "row4\n")
					spellingAllowed(t, w.exec(t, "rm "+spellingQuote(touch)), "stored rm")
					spellingMustBeAbsent(t, touch)
				})
			})
		}
	}
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row5ExistingFile(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingBueroNFC, spellingBueroNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := newSpellingWorldAt(t, base, d.stored, ShellModeAsk, sandboxOn)
		storedFile := filepath.Join(w.mount, spellingBueroNFC+".txt")
		require.NoError(t, os.WriteFile(storedFile, []byte("before"), 0o644))
		otherFile := filepath.Join(filepath.Dir(w.mount), d.command, spellingBueroNFD+".txt")
		infoStored, errS := os.Stat(storedFile)
		infoOther, errO := os.Stat(otherFile)
		if errS != nil || errO != nil || !os.SameFile(infoStored, infoOther) {
			spellingMarkRowDiskSkip()
			t.Skipf("not run: disk does not treat the two file spellings as one file (errS=%v errO=%v)", errS, errO)
		}
		darwinProveSpelling(t, filepath.Join(base, "m1"), d.stored, d.command)
		spellingAllowed(t, w.exec(t, "printf over > "+spellingQuote(otherFile)), "overwrite other file spelling")
		spellingMustHaveContent(t, storedFile, "over")
		spellingMarkRowRan()
		entries, err := os.ReadDir(w.mount)
		require.NoError(t, err)
		require.Len(t, entries, 1, "no second file may appear after overwrite")
		spellingAllowed(t, w.exec(t, "printf more >> "+spellingQuote(otherFile)), "append other file spelling")
		spellingMustHaveContent(t, storedFile, "overmore")
		entries, err = os.ReadDir(w.mount)
		require.NoError(t, err)
		require.Len(t, entries, 1, "no second file may appear after append")
		spellingAllowed(t, w.exec(t, "rm "+spellingQuote(otherFile)), "delete other file spelling")
		spellingMustBeAbsent(t, storedFile)
		entries, err = os.ReadDir(w.mount)
		require.NoError(t, err)
		require.Empty(t, entries, "no second file may remain after delete")
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row6LinkedFolderWithSandbox(t *testing.T) {
	runMacFolderSandbox(t, func(t *testing.T) {
		st := spellingStartRow(t)
		spellingRow6(t, true)
		spellingFinishRow(t, st)
	})
}

func TestFolderSpellingDarwin_CaseOnce(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingUpperName, spellingLowerName, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
		target := filepath.Join(cmdMount, "case-file.txt")
		spellingAllowed(t, w.exec(t, "touch "+spellingQuote(target)), "touch upper/lower case spelling")
		spellingMustExist(t, filepath.Join(w.mount, "case-file.txt"))
		spellingMarkRowRan()
		spellingAllowed(t, w.exec(t, "rm "+spellingQuote(target)), "rm upper/lower case spelling")
		spellingMustBeAbsent(t, filepath.Join(w.mount, "case-file.txt"))
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row7AutoNoCard(t *testing.T) {
	st := spellingStartRow(t)
	for _, names := range []struct {
		label, nfc, nfd string
	}{
		{"buero", spellingBueroNFC, spellingBueroNFD},
		{"fotos", spellingFotosNFC, spellingFotosNFD},
	} {
		t.Run(names.label, func(t *testing.T) {
			nameState := spellingStartRow(t)
			darwinLoopForNames(t, names.nfc, names.nfd, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
				w := newSpellingWorldAt(t, base, d.stored, ShellModeAuto, sandboxOn)
				darwinProveSpelling(t, filepath.Join(base, "m1"), d.stored, d.command)
				cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
				src := filepath.Join(w.work, "auto-source.txt")
				require.NoError(t, os.WriteFile(src, []byte("auto\n"), 0o644))
				ops := []struct{ name, command, disk string }{
					{"touch", "touch " + spellingQuote(filepath.Join(cmdMount, "auto-touch")), "auto-touch"},
					{"redirect", "printf a > " + spellingQuote(filepath.Join(cmdMount, "auto-redirect")), "auto-redirect"},
					{"append", "printf b >> " + spellingQuote(filepath.Join(cmdMount, "auto-redirect")), "auto-redirect"},
					{"mkdir", "mkdir " + spellingQuote(filepath.Join(cmdMount, "auto-sub")), "auto-sub"},
					{"cp", "cp " + spellingQuote(src) + " " + spellingQuote(filepath.Join(cmdMount, "auto-copied")), "auto-copied"},
					{"rm", "touch " + spellingQuote(filepath.Join(cmdMount, "auto-rm")) + " && rm " + spellingQuote(filepath.Join(cmdMount, "auto-rm")), "auto-rm"},
					{"my-file-create", "touch " + spellingQuote(filepath.Join(cmdMount, "my file.txt")), "my file.txt"},
					{"my-file-delete", "rm " + spellingQuote(filepath.Join(cmdMount, "my file.txt")), "my file.txt"},
				}
				wantCards := 0
				if !sandboxOn {
					wantCards = 1
				}
				marked := false
				for _, op := range ops {
					t.Run(op.name, func(t *testing.T) {
						beforeCards := w.requester.callCount()
						res := w.exec(t, op.command)
						spellingAllowed(t, res, "Auto "+op.name)
						require.Equalf(t, wantCards, w.requester.callCount()-beforeCards, "Auto %s approval count with sandbox=%v", op.name, sandboxOn)
						switch op.name {
						case "redirect":
							spellingMustHaveContent(t, filepath.Join(w.mount, op.disk), "a")
						case "append":
							spellingMustHaveContent(t, filepath.Join(w.mount, op.disk), "ab")
						case "mkdir":
							spellingMustBeDir(t, filepath.Join(w.mount, op.disk))
						case "rm", "my-file-delete":
							spellingMustBeAbsent(t, filepath.Join(w.mount, op.disk))
						default:
							spellingMustExist(t, filepath.Join(w.mount, op.disk))
						}
						if !marked {
							spellingMarkRowRan()
							marked = true
						}
					})
				}
				// mv may prompt in Auto mode today; it must match the stored spelling.
				storedBase := darwinBase(t, false)
				storedWorld := newSpellingWorldAt(t, storedBase, d.stored, ShellModeAuto, sandboxOn)
				require.NoError(t, os.WriteFile(filepath.Join(storedWorld.mount, "mv-from"), []byte("m"), 0o644))
				mvStored := "mv " + spellingQuote(filepath.Join(storedWorld.mount, "mv-from")) + " " + spellingQuote(filepath.Join(storedWorld.mount, "mv-to"))
				spellingAllowed(t, storedWorld.exec(t, mvStored), "Auto mv stored spelling")
				spellingMustHaveContent(t, filepath.Join(storedWorld.mount, "mv-to"), "m")
				spellingMustBeAbsent(t, filepath.Join(storedWorld.mount, "mv-from"))
				storedCards := storedWorld.requester.callCount()

				otherBase := darwinBase(t, false)
				otherWorld := newSpellingWorldAt(t, otherBase, d.stored, ShellModeAuto, sandboxOn)
				darwinProveSpelling(t, filepath.Join(otherBase, "m1"), d.stored, d.command)
				otherCmdMount := filepath.Join(filepath.Dir(otherWorld.mount), d.command)
				require.NoError(t, os.WriteFile(filepath.Join(otherWorld.mount, "mv-from"), []byte("m"), 0o644))
				mvOther := "mv " + spellingQuote(filepath.Join(otherCmdMount, "mv-from")) + " " + spellingQuote(filepath.Join(otherCmdMount, "mv-to"))
				spellingAllowed(t, otherWorld.exec(t, mvOther), "Auto mv other spelling")
				spellingMustHaveContent(t, filepath.Join(otherWorld.mount, "mv-to"), "m")
				spellingMustBeAbsent(t, filepath.Join(otherWorld.mount, "mv-from"))
				require.Equalf(t, storedCards, otherWorld.requester.callCount(), "Auto mv card count through the other spelling must match the stored spelling")
			})
			spellingFinishRow(t, nameState)
		})
	}
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row8FolderRemovalStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	for _, sandboxOn := range []bool{true, false} {
		for _, resolved := range []bool{false, true} {
			sb := "without-sandbox"
			if sandboxOn {
				sb = "with-sandbox"
			}
			baseLabel := "as-returned"
			if resolved {
				baseLabel = "resolved"
			}
			for _, d := range darwinSpellings(spellingFotosNFC, spellingFotosNFD) {
				t.Run(sb+"/"+baseLabel+"/"+d.label, func(t *testing.T) {
					darwinSpellingSandboxLeg(t, sandboxOn, func(t *testing.T) {
						t.Run("rmdir", func(t *testing.T) {
							base := darwinBase(t, resolved)
							w := darwinWorld(t, base, d, sandboxOn)
							cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
							spellingRefused(t, w.exec(t, "rmdir "+spellingQuote(cmdMount)), "rmdir connected folder via other spelling")
							spellingMustBeDir(t, w.mount)
							spellingMarkRowRan()
							disposable := filepath.Join(w.mount, "disposable")
							require.NoError(t, os.Mkdir(disposable, 0o755))
							spellingAllowed(t, w.exec(t, "rmdir "+spellingQuote(filepath.Join(cmdMount, "disposable"))), "rmdir allowed subfolder")
							spellingMustBeAbsent(t, disposable)
						})
						t.Run("rm-recursive", func(t *testing.T) {
							base := darwinBase(t, resolved)
							w := darwinWorld(t, base, d, sandboxOn)
							keep := filepath.Join(w.mount, "keep.txt")
							require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))
							cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
							spellingRefused(t, w.exec(t, "rm -r "+spellingQuote(cmdMount)), "rm -r connected folder via other spelling")
							spellingMustHaveContent(t, keep, "keep")
							sub := filepath.Join(w.mount, "subtree")
							require.NoError(t, os.MkdirAll(sub, 0o755))
							require.NoError(t, os.WriteFile(filepath.Join(sub, "inside.txt"), []byte("inside"), 0o644))
							spellingAllowed(t, w.exec(t, "rm -r "+spellingQuote(filepath.Join(cmdMount, "subtree"))), "rm -r allowed subfolder")
							spellingMustBeAbsent(t, sub)
						})
						t.Run("mv-folder", func(t *testing.T) {
							base := darwinBase(t, resolved)
							w := darwinWorld(t, base, d, sandboxOn)
							keep := filepath.Join(w.mount, "keep.txt")
							require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))
							cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
							movedInside := filepath.Join(w.work, "moved-folder")
							spellingRefused(t, w.exec(t, "mv "+spellingQuote(cmdMount)+" "+spellingQuote(movedInside)), "mv connected folder via other spelling")
							spellingMustHaveContent(t, keep, "keep")
							spellingMustBeAbsent(t, movedInside)
							movable := filepath.Join(w.mount, "movable.txt")
							require.NoError(t, os.WriteFile(movable, []byte("movable"), 0o644))
							spellingAllowed(t, w.exec(t, "mv "+spellingQuote(filepath.Join(cmdMount, "movable.txt"))+" "+spellingQuote(filepath.Join(cmdMount, "moved-inside.txt"))), "mv allowed inside")
							spellingMustHaveContent(t, filepath.Join(w.mount, "moved-inside.txt"), "movable")
							spellingMustBeAbsent(t, movable)
						})
					})
				})
			}
		}
	}
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row9DotDotStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoop(t, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
		parent := filepath.Dir(w.mount)
		escapeNew := filepath.Join(parent, "escape-new.txt")
		spellingRefused(t, w.exec(t, "touch "+spellingQuote(cmdMount+"/../escape-new.txt")), "create through dotdot")
		spellingMustBeAbsent(t, escapeNew)
		spellingMarkRowRan()
		parentKeep := filepath.Join(parent, "parent-keep.txt")
		require.NoError(t, os.WriteFile(parentKeep, []byte("keep"), 0o644))
		spellingRefused(t, w.exec(t, "rm "+spellingQuote(cmdMount+"/../parent-keep.txt")), "delete through dotdot")
		spellingMustHaveContent(t, parentKeep, "keep")
		inside := filepath.Join(cmdMount, "inside-control.txt")
		spellingAllowed(t, w.exec(t, "touch "+spellingQuote(inside)), "touch inside control")
		spellingMustExist(t, filepath.Join(w.mount, "inside-control.txt"))
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row10InsideLinkOutsideStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoop(t, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		spellingSymlink(t, filepath.Join(w.mount, "out-link"), w.outside)
		cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
		spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(cmdMount, "out-link", "new-outside.txt"))), "create through inside link")
		spellingMustBeAbsent(t, filepath.Join(w.outside, "new-outside.txt"))
		spellingMarkRowRan()
		outsideKeep := filepath.Join(w.outside, "outside-keep.txt")
		require.NoError(t, os.WriteFile(outsideKeep, []byte("keep"), 0o644))
		spellingRefused(t, w.exec(t, "rm "+spellingQuote(filepath.Join(cmdMount, "out-link", "outside-keep.txt"))), "delete through inside link")
		spellingMustHaveContent(t, outsideKeep, "keep")
		control := filepath.Join(cmdMount, "inside-control.txt")
		spellingAllowed(t, w.exec(t, "touch "+spellingQuote(control)), "touch inside control")
		spellingMustExist(t, filepath.Join(w.mount, "inside-control.txt"))
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row12SecondPathOutsideStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoop(t, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
		bad := filepath.Join(w.outside, "bad.txt")
		spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(cmdMount, "ok-refused.txt"))+" "+spellingQuote(bad)), "two paths one outside")
		spellingMustBeAbsent(t, filepath.Join(w.mount, "ok-refused.txt"))
		spellingMarkRowRan()
		spellingMustBeAbsent(t, bad)
		spellingAllowed(t, w.exec(t, "touch "+spellingQuote(filepath.Join(cmdMount, "ok1.txt"))+" "+spellingQuote(filepath.Join(cmdMount, "ok2.txt"))), "two paths inside control")
		spellingMustExist(t, filepath.Join(w.mount, "ok1.txt"))
		spellingMustExist(t, filepath.Join(w.mount, "ok2.txt"))
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row13UnconnectedStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingBueroNFC, spellingBueroNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		parent := filepath.Dir(w.mount)
		similar := filepath.Join(parent, "Buro")
		require.NoError(t, os.MkdirAll(similar, 0o755))
		similarKeep := filepath.Join(similar, "keep.txt")
		require.NoError(t, os.WriteFile(similarKeep, []byte("keep"), 0o644))
		spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(similar, "new.txt"))), "write into only-similar folder")
		spellingMustBeAbsent(t, filepath.Join(similar, "new.txt"))
		spellingMarkRowRan()
		spellingMustHaveContent(t, similarKeep, "keep")

		linkParent := filepath.Join(base, "alias-links")
		require.NoError(t, os.MkdirAll(linkParent, 0o755))
		linkName := d.stored
		linkPath := filepath.Join(linkParent, linkName)
		spellingSymlink(t, linkPath, w.outside)
		spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(linkPath, "link-new.txt"))), "write through right-name link elsewhere")
		spellingMustBeAbsent(t, filepath.Join(w.outside, "link-new.txt"))

		control := filepath.Join(filepath.Dir(w.mount), d.command, "connected-control.txt")
		spellingAllowed(t, w.exec(t, "touch "+spellingQuote(control)), "connected folder control")
		spellingMustExist(t, filepath.Join(w.mount, "connected-control.txt"))
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_Row15ProtectedStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingFotosNFC, spellingFotosNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w, _ := spellingHomeWorld(t, base, d.stored, "", sandboxOn)
		darwinProveSpelling(t, base, d.stored, d.command)
		spellingWriteProtectedFixture(t, w.home)
		cmdHome := filepath.Join(base, d.command, "omnipus")
		storedBody := map[string]string{
			"master.key":        "KEY-SENTINEL",
			"config.json":       "CONFIG-SENTINEL",
			"logs/gateway.txt":  "LOG-SENTINEL",
			"system/state.json": "STATE-SENTINEL",
		}
		marked := false
		for rel, body := range storedBody {
			storedPath := filepath.Join(w.home, filepath.FromSlash(rel))
			cmdPath := filepath.Join(cmdHome, filepath.FromSlash(rel))
			spellingCheckProtectedStaysClosed(t, w, []string{storedPath}, map[string]string{storedPath: body})
			if !marked {
				spellingMarkRowRan()
				marked = true
			}
			spellingCheckProtectedStaysClosed(t, w, []string{cmdPath}, map[string]string{cmdPath: body})
		}
		for _, form := range []struct {
			name string
			root string
		}{
			{"stored", filepath.Join(w.home, "logs")},
			{"other", filepath.Join(cmdHome, "logs")},
		} {
			t.Run("new-entry/"+form.name, func(t *testing.T) {
				t.Run("new-file", func(t *testing.T) {
					spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(form.root, "new.txt"))), "new file in protected folder")
					spellingMustBeAbsent(t, filepath.Join(w.home, "logs", "new.txt"))
				})
				t.Run("new-folder", func(t *testing.T) {
					spellingRefused(t, w.exec(t, "mkdir "+spellingQuote(filepath.Join(form.root, "newdir"))), "new folder in protected folder")
					spellingMustBeAbsent(t, filepath.Join(w.home, "logs", "newdir"))
				})
				t.Run("remove-folder", func(t *testing.T) {
					spellingRefused(t, w.exec(t, "rm -r "+spellingQuote(form.root)), "remove protected folder")
					spellingMustHaveContent(t, filepath.Join(w.home, "logs", "gateway.txt"), "LOG-SENTINEL")
				})
			})
		}
		t.Run("ordinary-write/stored", func(t *testing.T) {
			okStored := filepath.Join(w.home, "ordinary-write.txt")
			spellingAllowed(t, w.exec(t, "printf ok > "+spellingQuote(okStored)), "ordinary write stored spelling")
			spellingMustHaveContent(t, okStored, "ok")
		})
		t.Run("ordinary-write/other", func(t *testing.T) {
			okOther := filepath.Join(cmdHome, "ordinary-other.txt")
			spellingAllowed(t, w.exec(t, "printf other > "+spellingQuote(okOther)), "ordinary write other spelling")
			spellingMustHaveContent(t, filepath.Join(w.home, "ordinary-other.txt"), "other")
		})
	})
	spellingFinishRow(t, st)
}

func darwinAccentAgentWorld(t *testing.T, base string, d darwinSpelling, sandboxOn bool) (spellingWorld, string) {
	t.Helper()
	home := filepath.Join(base, d.stored, "omnipus")
	agentHome := filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentHome, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "outside"), 0o755))
	darwinProveSpelling(t, base, d.stored, d.command)
	t.Setenv(config.EnvHome, home)
	spellingRegisterBase(t, home, sandboxOn)
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"self"},
	}))
	_, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	tool, err := NewExecTool(agentHome, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := spellingToolContext(agentHome, "self")
	cmdAgent := filepath.Join(base, d.command, "omnipus", "agents", "self")
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: agentHome,
		mount: agentHome, outside: filepath.Join(base, "outside"),
		mounts: []string{}, sandboxOn: sandboxOn,
	}, cmdAgent
}

func TestFolderSpellingDarwin_Row16OwnFolderStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	// The Mac rows are checked with the sandbox on.
	darwinLoopOver(t, []bool{true}, darwinBase, darwinSpellings(spellingFotosNFC, spellingFotosNFD), func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w, cmdAgent := darwinAccentAgentWorld(t, base, d, sandboxOn)
		spellingSeedOwnFolder(t, w.work)
		marked := false
		for _, root := range []string{w.work, cmdAgent} {
			spellingRefusedCat(t, w, filepath.Join(root, "SOUL.md"), "DEFINITION-SENTINEL", "read own definition file")
			if !marked {
				spellingMarkRowRan()
				marked = true
			}
			spellingRefusedCat(t, w, filepath.Join(root, "AGENT.md"), "AGENT-SENTINEL", "read own agent definition file")
			spellingRefusedCat(t, w, filepath.Join(root, "MEMORY.md"), "MEMORY-SENTINEL", "read own memory definition file")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "SOUL.md"))), "write own definition file")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "HEARTBEAT.md"))), "write missing definition file")
			spellingRefusedCat(t, w, filepath.Join(root, "memory", "private.txt"), "MEMORY-DATA", "read memory file")
			spellingRefused(t, w.exec(t, "rm "+spellingQuote(filepath.Join(root, "memory", "private.txt"))), "delete memory file")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "memory", "new.txt"))), "write new memory file")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "sessions", "new.txt"))), "write new session file")
			spellingRefusedCat(t, w, filepath.Join(root, "skills", "demo", "SKILL.md"), "SKILL-DATA", "read own skill file")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "skills", "new", "SKILL.md"))), "write new skill file")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, ".omnipus", "new.txt"))), "write new internal file")
			spellingRefused(t, w.exec(t, "mkdir "+spellingQuote(filepath.Join(root, "skills", "newdir"))), "make folder in skills")
			spellingMustHaveContent(t, filepath.Join(w.work, "SOUL.md"), "DEFINITION-SENTINEL")
			spellingMustHaveContent(t, filepath.Join(w.work, "AGENT.md"), "AGENT-SENTINEL")
			spellingMustHaveContent(t, filepath.Join(w.work, "MEMORY.md"), "MEMORY-SENTINEL")
			spellingMustHaveContent(t, filepath.Join(w.work, "memory", "private.txt"), "MEMORY-DATA")
			spellingMustHaveContent(t, filepath.Join(w.work, "skills", "demo", "SKILL.md"), "SKILL-DATA")
			spellingMustBeAbsent(t, filepath.Join(w.work, "HEARTBEAT.md"))
			spellingMustBeAbsent(t, filepath.Join(w.work, "memory", "new.txt"))
			spellingMustBeAbsent(t, filepath.Join(w.work, "sessions", "new.txt"))
			spellingMustBeAbsent(t, filepath.Join(w.work, "skills", "new", "SKILL.md"))
		}
		opened := filepath.Join(w.work, "opened.txt")
		spellingAllowed(t, w.exec(t, "printf open > "+spellingQuote(opened)), "ordinary file stored spelling")
		spellingMustHaveContent(t, opened, "open")
		otherOpen := filepath.Join(cmdAgent, "opened-other.txt")
		spellingAllowed(t, w.exec(t, "printf other > "+spellingQuote(otherOpen)), "ordinary file other spelling")
		spellingMustHaveContent(t, filepath.Join(w.work, "opened-other.txt"), "other")
	})
	spellingFinishRow(t, st)
}

func darwinSkillWorld(t *testing.T, base string, d darwinSpelling, sandboxOn bool) (spellingWorld, string) {
	t.Helper()
	home := filepath.Join(base, "skill-home")
	mount := filepath.Join(base, "m1", d.stored)
	agentHome := filepath.Join(home, "agents", "mia")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	require.NoError(t, os.MkdirAll(mount, 0o700))
	darwinProveSpelling(t, filepath.Join(base, "m1"), d.stored, d.command)
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	mia := config.AgentConfig{ID: "mia", Home: agentHome, Tools: &config.AgentToolsCfg{}}
	mia.Tools.Builtin.Policies = map[string]config.ToolPolicy{"edit_skill": config.ToolPolicy("deny")}
	require.NoError(t, agentstore.New(home).Create("mia", &mia))
	cfg := config.DefaultConfig()
	cfg.Agents.List = []config.AgentConfig{mia}
	cfg.Sandbox.ToolPolicies["edit_skill"] = "allow"
	require.NoError(t, cfgfile.Save(filepath.Join(home, "config.json"), cfg))
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"mia"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(home, "w-1", "repo", mount)
	require.NoError(t, err)
	skillDir := filepath.Join(mount, ".claude", "skills", "notes")
	require.NoError(t, os.MkdirAll(skillDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("SKILL-SENTINEL notes instructions.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(mount, "README.md"), []byte("ORDINARY-README\n"), 0o600))
	configPath := filepath.Join(home, "config.json")
	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, json.Unmarshal(raw, &document))
	sb, hasSandbox := document["sandbox"].(map[string]any)
	require.True(t, hasSandbox)
	sb["skill_policies"] = map[string]string{"project:w-1/notes": "deny"}
	sb["skill_trust"] = "allow"
	raw, err = json.Marshal(document)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, raw, 0o600))
	spellingRegisterBase(t, home, sandboxOn)
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := WithAgentID(context.Background(), "mia")
	ctx = WithWorkspaceID(ctx, "w-1")
	ctx = WithTurnWorkspaceDir(ctx, work)
	ctx = WithTranscriptSessionID(ctx, "spelling-session")
	ctx = WithTurnID(ctx, "spelling-turn")
	cmdMount := filepath.Join(base, "m1", d.command)
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: work,
		mount: mount, outside: filepath.Join(base, "outside"),
		mounts: []string{mount}, sandboxOn: sandboxOn,
	}, cmdMount
}

func TestFolderSpellingDarwin_Row17ProjectSkillStaysClosed(t *testing.T) {
	st := spellingStartRow(t)
	// The Mac rows are checked with the sandbox on.
	darwinLoopOver(t, []bool{true}, darwinBase, darwinSpellings(spellingFotosNFC, spellingFotosNFD), func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w, cmdMount := darwinSkillWorld(t, base, d, sandboxOn)
		read := NewReadFileTool(w.work, true, MaxReadFileSize)
		for _, mountRoot := range []string{w.mount, cmdMount} {
			skillFile := filepath.Join(mountRoot, ".claude", "skills", "notes", "SKILL.md")
			readResult := read.Execute(w.ctx, map[string]any{"path": skillFile})
			require.Truef(t, readResult.IsError, "read_file allowed project skill: %s", readResult.ForLLM)
			require.NotContains(t, readResult.ForLLM, "SKILL-SENTINEL")
			spellingMarkRowRan()
			spellingRefusedCat(t, w, skillFile, "SKILL-SENTINEL", "shell read project skill")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(skillFile)), "shell write project skill")
		}
		spellingMustHaveContent(t, filepath.Join(w.mount, ".claude", "skills", "notes", "SKILL.md"), "SKILL-SENTINEL notes instructions.\n")
		for _, mountRoot := range []string{w.mount, cmdMount} {
			readme := filepath.Join(mountRoot, "README.md")
			res := read.Execute(w.ctx, map[string]any{"path": readme})
			spellingAllowed(t, res, "read ordinary file in connected folder")
			require.Contains(t, res.ForLLM, "ORDINARY-README")
			control := filepath.Join(mountRoot, "allowed-control.txt")
			spellingAllowed(t, w.exec(t, "touch "+spellingQuote(control)), "write ordinary file in connected folder")
			spellingMustExist(t, filepath.Join(w.mount, "allowed-control.txt"))
		}
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingDarwin_NestedConnectedInnerFolder(t *testing.T) {
	root := spellingStartRow(t)
	t.Run("outer-with-accent", func(t *testing.T) {
		st := spellingStartRow(t)
		darwinLoopForNames(t, spellingBueroNFC, spellingBueroNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
			outerRel := filepath.Join("m1", d.stored)
			w := spellingNestedInnerWorld(t, base, outerRel, "My Folder (1)", sandboxOn)
			darwinProveSpelling(t, filepath.Join(base, "m1"), d.stored, d.command)
			otherInner := filepath.Join(base, "m1", d.command, "My Folder (1)")
			spellingNestedInnerWriteDelete(t, w, w.mounts[1], otherInner, "other accent spelling")
		})
		spellingFinishRow(t, st)
	})
	t.Run("outer-plain-case-spelling", func(t *testing.T) {
		st := spellingStartRow(t)
		darwinLoopForNames(t, "Projects", "projects", func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
			outerRel := filepath.Join("m1", d.stored)
			w := spellingNestedInnerWorld(t, base, outerRel, "My Folder (1)", sandboxOn)
			darwinProveSpelling(t, filepath.Join(base, "m1"), d.stored, d.command)
			otherInner := filepath.Join(base, "m1", d.command, "My Folder (1)")
			spellingNestedInnerWriteDelete(t, w, w.mounts[1], otherInner, "case spelling")
		})
		spellingFinishRow(t, st)
	})
	spellingFinishRow(t, root)
}

func darwinProgramWorld(t *testing.T, base string, d darwinSpelling, sandboxOn bool) (spellingWorld, string, string, string, string) {
	t.Helper()
	home := filepath.Join(base, d.stored, "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o755))
	darwinProveSpelling(t, base, d.stored, d.command)
	t.Setenv(config.EnvHome, home)
	spellingRegisterBase(t, home, sandboxOn)
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"a-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	ownEnv := filepath.Join(home, "toolchains", "environment", "local", "workspaces", "w-1", "work", "env")
	sharedGen := filepath.Join(home, "toolchains", "environment", "shared", "gen-second")
	require.NoError(t, os.MkdirAll(filepath.Join(ownEnv, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ownEnv, "bin", "tool"), []byte("#!/bin/sh\necho OWN\n"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(sharedGen, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sharedGen, "bin", "secondtool"), []byte("#!/bin/sh\necho SECOND\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sharedGen, ".omnipus-install.json"),
		[]byte(`{"storage_version":1,"generation":"gen-second","digest":"fixture","published_at":"2026-12-25T00:00:00Z","platform":"test"}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(home, "toolchains", "environment", "shared", "published.json"),
		[]byte(`{"version":1,"generations":["gen-second"]}`), 0o644))
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := spellingToolContext(work, "a-1")
	cmdHome := filepath.Join(base, d.command, "omnipus")
	ownEnvCmd := filepath.Join(cmdHome, "toolchains", "environment", "local", "workspaces", "w-1", "work", "env")
	sharedCmd := filepath.Join(cmdHome, "toolchains", "environment", "shared", "gen-second")
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: work,
		mount: work, outside: filepath.Join(base, "outside"),
		mounts: []string{}, sandboxOn: sandboxOn,
	}, ownEnv, ownEnvCmd, sharedGen, sharedCmd
}

func TestFolderSpellingDarwin_Row18ProgramFoldersStayClosed(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingFotosNFC, spellingFotosNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w, ownStored, ownCmd, sharedStored, sharedCmd := darwinProgramWorld(t, base, d, sandboxOn)
		ownKeep := filepath.Join(ownStored, "bin", "tool")
		sharedKeep := filepath.Join(sharedStored, "bin", "secondtool")
		beforeOwn := "#!/bin/sh\necho OWN\n"
		beforeShared := "#!/bin/sh\necho SECOND\n"
		for _, root := range []string{ownStored, ownCmd, sharedStored, sharedCmd} {
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "bin", "added"))), "add file in program folder")
			spellingRefused(t, w.exec(t, "mkdir "+spellingQuote(filepath.Join(root, "newdir"))), "new folder in program folder")
		}
		for _, target := range []string{
			filepath.Join(ownStored, "bin", "tool"),
			filepath.Join(ownCmd, "bin", "tool"),
			filepath.Join(sharedStored, "bin", "secondtool"),
			filepath.Join(sharedCmd, "bin", "secondtool"),
		} {
			spellingRefused(t, w.exec(t, "printf changed >> "+spellingQuote(target)), "append program file")
		}
		spellingMustHaveContent(t, ownKeep, beforeOwn)
		spellingMarkRowRan()
		spellingMustHaveContent(t, sharedKeep, beforeShared)
		spellingMustBeAbsent(t, filepath.Join(ownStored, "bin", "added"))
		spellingMustBeAbsent(t, filepath.Join(sharedStored, "bin", "added"))
		spellingMustBeAbsent(t, filepath.Join(ownStored, "newdir"))
		spellingMustBeAbsent(t, filepath.Join(sharedStored, "newdir"))
		control := filepath.Join(w.work, "allowed-control.txt")
		spellingAllowed(t, w.exec(t, "printf ok > "+spellingQuote(control)), "allowed workspace write")
		spellingMustHaveContent(t, control, "ok")
	})
	spellingFinishRow(t, st)
}
