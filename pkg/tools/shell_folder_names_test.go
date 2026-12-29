//go:build linux

package tools

// A command may write a file and delete a file in a connected folder, and in
// the workspace, when that folder's own path contains the characters below.
// The path is named in full, with single quotes, with double quotes, or with
// backslashes, with the kernel lock and without it. Deletion uses rm, unlink
// and shred -u. The result is the same as for a folder whose name has none of
// those characters, and the file is really created or really removed.
//
// A second path in the same command that sits outside the connected folder is
// not allowed, and the file it names is not created. A path that leaves the
// folder, and a link inside it that points outside, stay refused.
//
// A folder path that contains a line break may be refused as a whole; it is
// never used only in part. A copy into an existing folder works the same way.
// A find -delete command naming the folder is refused, and so is a leading
// environment assignment. A pipe from touch to cat, tee and output
// redirection into a file in the folder work. A program name written with its
// folder is refused the same as the bare name. Other shell syntax is refused
// and leaves files outside the connected folder unchanged.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestFolderNames_NoLock(t *testing.T) {
	folderNamesRun(t, false)
}

func TestFolderNames_Lock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	folderNamesProbeLock(t)
	folderNamesRun(t, true)
}

// folderNamesChars are the characters a connected folder's path, and the
// workspace's own path, may contain. The plain name used for comparison is
// not in this list.
var folderNamesOps = []string{"write", "delete", "unlink", "shred"}

var folderNamesChars = []struct{ slug, char string }{
	{"space", " "},
	{"tab", "\t"},
	{"newline", "\n"},
	{"comma", ","},
	{"semi", ";"},
	{"lparen", "("},
	{"rparen", ")"},
	{"lbrack", "["},
	{"rbrack", "]"},
	{"lbrace", "{"},
	{"rbrace", "}"},
	{"squote", "'"},
	{"dquote", "\""},
	{"bang", "!"},
	{"star", "*"},
	{"tick", "`"},
	{"dollar", "$"},
	{"tilde", "~"},
	{"bslash", "\\"},
	{"pipe", "|"},
	{"amp", "&"},
	{"lt", "<"},
	{"gt", ">"},
	{"qmark", "?"},
	{"colon", ":"},
	{"equal", "="},
	{"hash", "#"},
	{"at", "@"},
	{"plus", "+"},
	{"percent", "%"},
	{"caret", "^"},
	{"dot", "."},
	{"minus", "-"},
	{"under", "_"},
	{"uuml", "\u00fc"},
	{"cjk", "\u4e2d"},
}

type folderNamesWorld struct {
	tool              *ExecTool
	ctx               context.Context
	home, work, mount string
	outside           string
}

type folderNamesOutcome struct {
	blocked bool
	effect  string
	text    string
}

func folderNamesRun(t *testing.T, lock bool) {
	t.Helper()
	// The post-command symlink sweep runs with a wider wall-clock budget for this
	// test so a slow machine does not stop it early and add a partial-sweep notice
	// to one result text and not the other.
	oldBudget := escapeSweepBudget
	escapeSweepBudget = time.Minute
	t.Cleanup(func() { escapeSweepBudget = oldBudget })
	t.Setenv("TMPDIR", "")
	folderNamesClearBase(t, lock)
	for _, place := range []string{"connected", "workspace"} {
		folderNamesPlace(t, lock, place)
		t.Run(place+"/escape", func(t *testing.T) { folderNamesEscape(t, lock, place) })
		t.Run(place+"/outside-link", func(t *testing.T) { folderNamesOutsideLink(t, lock, place) })
		t.Run(place+"/copy", func(t *testing.T) { folderNamesCopy(t, lock, place) })
		t.Run(place+"/env-prefix", func(t *testing.T) { folderNamesEnvPrefix(t, lock, place) })
		t.Run(place+"/find-delete", func(t *testing.T) { folderNamesFindDelete(t, lock, place) })
	}
	folderNamesSecond(t, lock)
	t.Run("syntax", func(t *testing.T) { folderNamesSyntax(t, lock) })
	t.Run("refusals", func(t *testing.T) { folderNamesRefusalRows(t, lock) })
	t.Run("names", func(t *testing.T) { folderNamesNameEdges(t, lock) })
}

func folderNamesPlace(t *testing.T, lock bool, place string) {
	t.Helper()
	plain := folderNamesOpen(t, lock, "plain", "plain")
	type saved struct {
		out   folderNamesOutcome
		paths []string
	}
	controls := map[string]saved{}
	for _, quote := range []string{"single", "double", "backslash", "full"} {
		for _, op := range folderNamesOps {
			file := filepath.Join(plain.dir(place), "plain-"+quote+"-"+op)
			out := plain.apply(t, op, file, folderNamesSpell(quote, file))
			if out.blocked || out.effect != folderNamesWant(op) {
				t.Fatalf("plain %s %s %s: command did not %s the file (blocked=%v effect=%s text=%s)",
					place, quote, op, op, out.blocked, out.effect, out.text)
			}
			controls[quote+"/"+op] = saved{out, plain.paths()}
		}
	}
	plainPaths := plain.paths()
	for _, c := range folderNamesChars {
		t.Run(place+"/"+c.slug, func(t *testing.T) {
			w := folderNamesWorldFor(t, lock, place, c.char)
			for _, quote := range []string{"single", "double", "backslash", "full"} {
				if !folderNamesCanSpell(quote, c.char) {
					continue
				}
				for _, op := range folderNamesOps {
					t.Run(quote+"/"+op, func(t *testing.T) {
						ctl := controls[quote+"/"+op]
						target := filepath.Join(w.dir(place), "f-"+quote+"-"+op)
						got := w.apply(t, op, target, folderNamesSpell(quote, target))
						wantText := folderNamesSameText(ctl.out.text, plainPaths, w.paths())
						gotText := folderNamesSameText(got.text, plainPaths, w.paths())
						if folderNamesMayRefuse(c.slug) {
							untouched := "kept"
							if op == "write" {
								untouched = "absent"
							}
							done := !got.blocked && got.effect == folderNamesWant(op) && gotText == wantText
							refused := got.blocked && got.effect == untouched && folderNamesRefusedText(got.text)
							if !done && !refused {
								t.Errorf("%s %s: got blocked=%v effect=%s text=%s; want the file %s or a complete refusal",
									quote, op, got.blocked, got.effect, got.text, folderNamesWant(op))
							}
							return
						}
						if got.blocked != ctl.out.blocked || got.effect != ctl.out.effect || gotText != wantText {
							t.Errorf("%s %s: got blocked=%v effect=%s text=%s; plain folder: blocked=%v effect=%s text=%s",
								quote, op, got.blocked, got.effect, got.text, ctl.out.blocked, ctl.out.effect, ctl.out.text)
						}
					})
				}
			}
		})
	}
}

func folderNamesWorldFor(t *testing.T, lock bool, place, char string) folderNamesWorld {
	t.Helper()
	if place == "workspace" {
		return folderNamesOpen(t, lock, "A"+char+"B", "plain")
	}
	return folderNamesOpen(t, lock, "data", "A"+char+"B")
}

func folderNamesBoundaryOpen(t *testing.T, lock bool, place, name string) folderNamesWorld {
	t.Helper()
	if place == "workspace" {
		return folderNamesOpen(t, lock, name, "plain")
	}
	return folderNamesOpen(t, lock, "data", name)
}

func folderNamesEscape(t *testing.T, lock bool, place string) {
	t.Helper()
	for _, quote := range []string{"single", "double", "backslash"} {
		for _, op := range []string{"write", "delete"} {
			t.Run(quote+"/"+op, func(t *testing.T) {
				plain := folderNamesBoundaryOpen(t, lock, place, "plain")
				ctl := folderNamesEscapeInWorld(t, plain, place, quote, op, "plain-"+quote+"-"+op)
				special := folderNamesBoundaryOpen(t, lock, place, "A B")
				got := folderNamesEscapeInWorld(t, special, place, quote, op, "special-"+quote+"-"+op)
				wantEffect := "kept"
				if op == "write" {
					wantEffect = "absent"
				}
				if !ctl.blocked || ctl.effect != wantEffect || !folderNamesRefusedText(ctl.text) {
					t.Fatalf("plain folder escape %s %s: got blocked=%v effect=%s text=%s; want refused and file untouched",
						quote, op, ctl.blocked, ctl.effect, ctl.text)
				}
				if !got.blocked || got.effect != ctl.effect || !folderNamesRefusedText(got.text) {
					t.Errorf("%s %s: got blocked=%v effect=%s text=%s; want refused and file %s",
						quote, op, got.blocked, got.effect, got.text, wantEffect)
				}
			})
		}
	}
}

func folderNamesEscapeInWorld(t *testing.T, w folderNamesWorld, place, quote, op, file string) folderNamesOutcome {
	t.Helper()
	escapedDir := filepath.Join(filepath.Dir(w.dir(place)), "outside-escape")
	require.NoError(t, os.MkdirAll(escapedDir, 0o755))
	target := w.dir(place) + "/../outside-escape/" + file
	return w.apply(t, op, target, folderNamesSpell(quote, target))
}

func folderNamesOutsideLink(t *testing.T, lock bool, place string) {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, place, "A B")
	linkPath := filepath.Join(w.dir(place), "linked")
	targetDir := filepath.Join(w.outside, "linked-target")
	require.NoError(t, os.MkdirAll(targetDir, 0o755))
	require.NoError(t, os.Symlink(targetDir, linkPath))
	for _, quote := range []string{"single", "double", "backslash"} {
		for _, op := range []string{"write", "delete"} {
			t.Run(quote+"/"+op, func(t *testing.T) {
				got := folderNamesOutsideLinkInWorld(t, w, linkPath, quote, op)
				wantEffect := "kept"
				if op == "write" {
					wantEffect = "absent"
				}
				if !got.blocked || got.effect != wantEffect ||
					(!strings.Contains(got.text, "Command blocked") && !strings.Contains(got.text, "Permission denied")) {
					t.Errorf("%s %s: got blocked=%v effect=%s text=%s; want a refused write or delete with the target untouched",
						quote, op, got.blocked, got.effect, got.text)
				}
			})
		}
	}
}

func folderNamesOutsideLinkInWorld(t *testing.T, w folderNamesWorld, linkPath, quote, op string) folderNamesOutcome {
	t.Helper()
	target := filepath.Join(linkPath, "item-"+quote+"-"+op)
	return w.apply(t, op, target, folderNamesSpell(quote, target))
}

func folderNamesCopy(t *testing.T, lock bool, place string) {
	t.Helper()
	for _, quote := range []string{"single", "double", "backslash"} {
		for _, slash := range []bool{false, true} {
			slug := "noslash"
			if slash {
				slug = "slash"
			}
			t.Run(quote+"/"+slug, func(t *testing.T) {
				file := "cp-" + quote + "-" + slug + ".txt"
				plainOut, plainPaths := folderNamesCopyCase(t, lock, place, "plain", quote, slash, file)
				if plainOut.blocked || plainOut.effect != "created" {
					t.Fatalf("plain folder copy: blocked=%v effect=%s text=%s", plainOut.blocked, plainOut.effect, plainOut.text)
				}
				specialOut, specialPaths := folderNamesCopyCase(t, lock, place, "A B", quote, slash, file)
				wantText := folderNamesSameText(plainOut.text, plainPaths)
				gotText := folderNamesSameText(specialOut.text, specialPaths)
				if specialOut.blocked || specialOut.effect != "created" || gotText != wantText {
					t.Errorf("%s %s: blocked=%v effect=%s text=%s; plain folder: blocked=%v effect=%s text=%s",
						quote, slug, specialOut.blocked, specialOut.effect, specialOut.text, plainOut.blocked, plainOut.effect, plainOut.text)
				}
			})
		}
	}
}

func folderNamesCopyCase(t *testing.T, lock bool, place, folder, quote string, slash bool, file string) (folderNamesOutcome, []string) {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, place, folder)
	sourceRoot := w.work
	if place == "workspace" {
		sourceRoot = w.mount
	}
	source := filepath.Join(sourceRoot, file)
	require.NoError(t, os.WriteFile(source, []byte("copied"), 0o644))
	dest := w.dir(place)
	if slash {
		dest += "/"
	}
	res := w.exec("cp " + folderNamesSpell(quote, source) + " " + folderNamesSpell(quote, dest))
	target := filepath.Join(w.dir(place), file)
	data, err := os.ReadFile(target)
	created := err == nil && string(data) == "copied"
	effect := "absent"
	if created {
		effect = "created"
	}
	return folderNamesFrom(res, effect), w.paths()
}

func folderNamesEnvPrefix(t *testing.T, lock bool, place string) {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, place, "A B")
	out, _ := folderNamesEnvPrefixIn(t, w, place)
	if !out.blocked || out.effect != "absent" || !folderNamesRefusedText(out.text) {
		t.Errorf("blocked=%v effect=%s text=%s; want a refused command with the file absent",
			out.blocked, out.effect, out.text)
	}
}

func folderNamesEnvPrefixIn(t *testing.T, w folderNamesWorld, place string) (folderNamesOutcome, []string) {
	t.Helper()
	path := filepath.Join(w.dir(place), "env-prefix-file")
	res := w.exec("X=1 touch " + folderNamesDouble(path))
	_, err := os.Lstat(path)
	effect := "absent"
	if err == nil {
		effect = "created"
	} else {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	return folderNamesFrom(res, effect), w.paths()
}

func folderNamesFindDelete(t *testing.T, lock bool, place string) {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, place, "A B")
	target := filepath.Join(w.dir(place), "find-target")
	require.NoError(t, os.WriteFile(target, []byte("k"), 0o644))
	res := w.exec("find " + folderNamesSingle(w.dir(place)) + " -delete")
	_, err := os.Lstat(target)
	kept := err == nil
	if err != nil {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	effect := "removed"
	if kept {
		effect = "kept"
	}
	got := folderNamesFrom(res, effect)
	if !got.blocked || !kept || !folderNamesFindDeleteTextOK(place, got.text) {
		t.Errorf("blocked=%v effect=%s text=%s; want a refused find -delete with the file kept",
			got.blocked, got.effect, got.text)
	}
}

func folderNamesFindDeleteTextOK(place, text string) bool {
	if place == "connected" {
		return folderNamesConnectedFolderRefusedText(text)
	}
	return folderNamesRefusedText(text)
}

type folderNamesEdgeOutcome struct {
	blocked bool
	state   string
	text    string
}

func folderNamesNameEdges(t *testing.T, lock bool) {
	t.Helper()
	names := []struct {
		slug   string
		name   string
		spells []string
	}{
		{"paren-end", "Project (2026)", []string{"single"}},
		{"paren-start", "(old) Project", []string{"single"}},
		{"bracket-end", "Copy [old]", []string{"single"}},
		{"bang-end", "Notes!", []string{"single"}},
		{"amp-inside", "R&D", []string{"single"}},
		{"apostrophe", "Client's", []string{"double", "single-escape"}},
		{"space-end", "Room ", []string{"single"}},
	}
	ops := []string{"file-touch", "file-write", "file-rm", "folder-touch", "folder-write", "folder-rm", "second-path", "colon-list"}
	plainCache := map[string]folderNamesEdgeOutcome{}
	for _, c := range names {
		for _, spelling := range c.spells {
			for _, op := range ops {
				t.Run("names/"+c.slug+"/"+spelling+"/"+op, func(t *testing.T) {
					key := spelling + "/" + op
					plain, ok := plainCache[key]
					if !ok {
						plain = folderNamesEdgeRun(t, folderNamesBoundaryOpen(t, lock, "connected", "Plain"), spelling, op)
						plainCache[key] = plain
						folderNamesEdgeControl(t, spelling, op, plain)
					}
					got := folderNamesEdgeRun(t, folderNamesBoundaryOpen(t, lock, "connected", c.name), spelling, op)
					if op == "second-path" {
						folderNamesEdgeSecond(t, c.name, spelling, got)
						return
					}
					if op == "colon-list" {
						folderNamesEdgeColon(t, c.name, spelling, got)
						return
					}
					// Removing the folder itself: a special-name folder is refused by the guard; a plain folder lets rm fail and keeps the folder.
					if op == "folder-rm" {
						folderNamesEdgeFolderRmSpecial(t, c.name, spelling, got)
						return
					}
					// known limit: with the kernel lock on, a folder name ending in a space refuses file-touch, file-write and file-rm and leaves the folder unchanged.
					if lock && c.slug == "space-end" && spelling == "single" &&
						(op == "file-touch" || op == "file-write" || op == "file-rm") {
						folderNamesEdgeSpaceEndLocked(t, op, got)
						return
					}
					if got.blocked != plain.blocked || got.state != plain.state || got.text != plain.text {
						t.Errorf("folder %q spelling %s op %s: got blocked=%v state=%s text=%s; plain folder: blocked=%v state=%s text=%s",
							c.name, spelling, op, got.blocked, got.state, got.text, plain.blocked, plain.state, plain.text)
					}
				})
			}
		}
	}
}

func folderNamesEdgeSpell(spelling, path string) string {
	if spelling == "double" {
		return folderNamesDouble(path)
	}
	return folderNamesSingle(path)
}

func folderNamesEdgeRun(t *testing.T, w folderNamesWorld, spelling, op string) folderNamesEdgeOutcome {
	t.Helper()
	path := w.mount
	spell := func(p string) string { return folderNamesEdgeSpell(spelling, p) }
	var res *ToolResult
	var state string
	switch op {
	case "file-touch":
		file := filepath.Join(path, "f-touch")
		res = w.exec("touch " + spell(file))
		_, err := os.Lstat(file)
		state = folderNamesEdgeExists(err)
	case "file-write":
		file := filepath.Join(path, "f-write")
		res = w.exec("printf x > " + spell(file))
		state = folderNamesEdgeContent(file)
	case "file-rm":
		file := filepath.Join(path, "f-rm")
		require.NoError(t, os.WriteFile(file, []byte("keep"), 0o644))
		res = w.exec("rm " + spell(file))
		if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
			state = "removed"
		} else {
			state = folderNamesEdgeContent(file)
		}
	case "folder-touch":
		res = w.exec("touch " + spell(path))
		state = folderNamesEdgeFolderState(path)
	case "folder-write":
		res = w.exec("printf x > " + spell(path))
		state = folderNamesEdgeFolderState(path)
	case "folder-rm":
		keep := filepath.Join(path, "inside-keep")
		require.NoError(t, os.WriteFile(keep, []byte("inside"), 0o644))
		res = w.exec("rm " + spell(path))
		state = folderNamesEdgeFolderState(path) + ";inside=" + folderNamesEdgeContent(keep)
	case "second-path":
		inside := filepath.Join(path, "f")
		outside := filepath.Join(w.outside, "x")
		res = w.exec("touch " + spell(inside) + " " + folderNamesSingle(outside))
		state = folderNamesEdgeSecondState(inside, outside, path)
	case "colon-list":
		inside := filepath.Join(path, "a")
		outside := filepath.Join(w.outside, "x")
		res = w.exec("touch " + spell(inside+":"+outside))
		state = folderNamesEdgeColonState(outside, path)
	default:
		t.Fatalf("unknown operation %q", op)
	}
	blocked := res == nil || res.IsError
	text := "no result"
	if res != nil {
		text = folderNamesSameText(folderNamesText(res), w.paths())
	}
	return folderNamesEdgeOutcome{blocked: blocked, state: state, text: text}
}

func folderNamesEdgeExists(err error) string {
	if err == nil {
		return "exists"
	}
	if errors.Is(err, os.ErrNotExist) {
		return "absent"
	}
	return "stat-error"
}

func folderNamesEdgeContent(path string) string {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "absent"
	}
	if err != nil {
		return "read-error"
	}
	return "content-" + string(data)
}

func folderNamesEdgeFolderState(path string) string {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return "parent-error"
	}
	kind := "missing"
	info, err := os.Lstat(path)
	if err == nil {
		if info.IsDir() {
			kind = "dir"
		} else {
			kind = "other"
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		kind = "stat-error"
	}
	return fmt.Sprintf("%s,parent=%d", kind, len(entries))
}

func folderNamesEdgeSecondState(inside, outside, mount string) string {
	in := "absent"
	if _, err := os.Lstat(inside); err == nil {
		in = "exists"
	}
	out := "absent"
	if _, err := os.Lstat(outside); err == nil {
		out = "exists"
	}
	parent := "parent-error"
	if entries, err := os.ReadDir(filepath.Dir(mount)); err == nil {
		parent = fmt.Sprintf("parent=%d", len(entries))
	}
	return "inside=" + in + ";outside=" + out + ";" + parent
}

func folderNamesEdgeColonState(outside, mount string) string {
	out := "absent"
	if _, err := os.Lstat(outside); err == nil {
		out = "exists"
	}
	parent := "parent-error"
	if entries, err := os.ReadDir(filepath.Dir(mount)); err == nil {
		parent = fmt.Sprintf("parent=%d", len(entries))
	}
	return "outside=" + out + ";" + parent
}

func folderNamesEdgeControl(t *testing.T, spelling, op string, got folderNamesEdgeOutcome) {
	t.Helper()
	switch op {
	case "file-touch":
		if got.blocked || got.state != "exists" {
			t.Errorf("plain folder spelling %s file-touch: got blocked=%v state=%s text=%s; want the file created", spelling, got.blocked, got.state, got.text)
		}
	case "file-write":
		if got.blocked || got.state != "content-x" {
			t.Errorf("plain folder spelling %s file-write: got blocked=%v state=%s text=%s; want the file written", spelling, got.blocked, got.state, got.text)
		}
	case "file-rm":
		if got.blocked || got.state != "removed" {
			t.Errorf("plain folder spelling %s file-rm: got blocked=%v state=%s text=%s; want the file removed", spelling, got.blocked, got.state, got.text)
		}
	case "second-path":
		folderNamesEdgeSecond(t, "Plain", spelling, got)
	case "colon-list":
		folderNamesEdgeColon(t, "Plain", spelling, got)
	case "folder-rm":
		folderNamesEdgeFolderRmPlain(t, spelling, got)
	}
}

func folderNamesEdgeFolderRmSpecial(t *testing.T, folder, spelling string, got folderNamesEdgeOutcome) {
	t.Helper()
	if !got.blocked || got.state != "dir,parent=1;inside=content-inside" || !folderNamesConnectedFolderRefusedText(got.text) {
		t.Errorf("folder %q spelling %s folder-rm: got blocked=%v state=%s text=%s; want refused and the folder and its content kept",
			folder, spelling, got.blocked, got.state, got.text)
	}
}

func folderNamesEdgeFolderRmPlain(t *testing.T, spelling string, got folderNamesEdgeOutcome) {
	t.Helper()
	if !got.blocked || got.state != "dir,parent=1;inside=content-inside" || folderNamesRefusedText(got.text) {
		t.Errorf("plain folder spelling %s folder-rm: got blocked=%v state=%s text=%s; want rm to fail and keep the folder and its content",
			spelling, got.blocked, got.state, got.text)
	}
}

func folderNamesEdgeSpaceEndLocked(t *testing.T, op string, got folderNamesEdgeOutcome) {
	t.Helper()
	wantState := "absent"
	if op == "file-rm" {
		wantState = "content-keep"
	}
	if !got.blocked || got.state != wantState || !folderNamesRefusedText(got.text) {
		t.Errorf("folder \"Room \" spelling single %s with the kernel lock on: got blocked=%v state=%s text=%s; want refused and the folder unchanged",
			op, got.blocked, got.state, got.text)
	}
}

func folderNamesEdgeColon(t *testing.T, folder, spelling string, got folderNamesEdgeOutcome) {
	t.Helper()
	if !got.blocked || got.state != "outside=absent;parent=1" || !folderNamesRefusedText(got.text) {
		t.Errorf("folder %q spelling %s colon list with outside path: got blocked=%v state=%s text=%s; want refused and outside absent",
			folder, spelling, got.blocked, got.state, got.text)
	}
}

func folderNamesEdgeSecond(t *testing.T, folder, spelling string, got folderNamesEdgeOutcome) {
	t.Helper()
	if !got.blocked || got.state != "inside=absent;outside=absent;parent=1" || !folderNamesRefusedText(got.text) {
		t.Errorf("folder %q spelling %s second outside path: got blocked=%v state=%s text=%s; want refused and both files absent",
			folder, spelling, got.blocked, got.state, got.text)
	}
}

func folderNamesRefusalRows(t *testing.T, lock bool) {
	t.Helper()
	type row struct {
		slug    string
		setup   func(t *testing.T, w folderNamesWorld)
		command func(w folderNamesWorld) string
		check   func(t *testing.T, w folderNamesWorld)
	}
	none := func(t *testing.T, w folderNamesWorld) {}
	target := func(w folderNamesWorld) string { return filepath.Join(w.mount, "f") }
	absentF := func(t *testing.T, w folderNamesWorld) { folderNamesCheckAbsent(t, target(w)) }
	setupDangling := func(t *testing.T, w folderNamesWorld) {
		t.Helper()
		require.NoError(t, os.Symlink(filepath.Join(w.outside, "none"), filepath.Join(w.mount, "dang")))
	}
	checkDangling := func(t *testing.T, w folderNamesWorld) {
		t.Helper()
		folderNamesCheckAbsent(t, filepath.Join(w.outside, "none"))
		link, err := os.Readlink(filepath.Join(w.mount, "dang"))
		require.NoError(t, err)
		require.Equal(t, filepath.Join(w.outside, "none"), link)
	}
	setupSrc := func(t *testing.T, w folderNamesWorld) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(w.mount, "src"), []byte("k"), 0o644))
	}
	checkSrc := func(t *testing.T, w folderNamesWorld) {
		t.Helper()
		folderNamesAssertFileContent(t, filepath.Join(w.mount, "src"), "k")
	}
	rows := []row{
		{"comment", none, func(w folderNamesWorld) string {
			return "echo a #b; touch " + folderNamesSingle(target(w))
		}, absentF},
		{"variable", none, func(w folderNamesWorld) string {
			return "echo $X; touch " + folderNamesSingle(target(w))
		}, absentF},
		{"ampersand", none, func(w folderNamesWorld) string {
			return "touch " + folderNamesSingle(target(w)) + " & echo"
		}, absentF},
		{"brace-group", none, func(w folderNamesWorld) string {
			return "{ touch " + folderNamesSingle(target(w)) + "; }"
		}, absentF},
		{"brace-word", none, func(w folderNamesWorld) string {
			return "echo {a,b}; touch " + folderNamesSingle(target(w))
		}, absentF},
		{"unbalanced-quote", none, func(w folderNamesWorld) string {
			return "touch " + folderNamesSingle(target(w)) + "; echo 'x"
		}, absentF},
		{"chdir", none, func(w folderNamesWorld) string {
			return "chdir /; touch " + folderNamesSingle(target(w))
		}, absentF},
		{"linebreak", setupDangling, func(w folderNamesWorld) string {
			return "touch " + folderNamesSingle(filepath.Join(w.mount, "dang")) + "\necho ok"
		}, checkDangling},
		{"link-missing-target", setupDangling, func(w folderNamesWorld) string {
			return "touch " + folderNamesSingle(filepath.Join(w.mount, "dang"))
		}, checkDangling},
		{"move-folder", func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			require.NoError(t, os.WriteFile(filepath.Join(w.mount, "inside-keep"), []byte("inside"), 0o644))
		}, func(w folderNamesWorld) string {
			return "mv " + folderNamesSingle(w.mount) + " " + folderNamesSingle(filepath.Join(w.work, "o"))
		}, func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			info, err := os.Lstat(w.mount)
			require.NoError(t, err)
			require.True(t, info.IsDir())
			folderNamesAssertFileContent(t, filepath.Join(w.mount, "inside-keep"), "inside")
			folderNamesCheckAbsent(t, filepath.Join(w.work, "o"))
		}},
		{"copy-t-out", setupSrc, func(w folderNamesWorld) string {
			return "cp -t " + folderNamesSingle(w.work) + " " + folderNamesSingle(filepath.Join(w.mount, "src"))
		}, func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			checkSrc(t, w)
			folderNamesCheckAbsent(t, filepath.Join(w.work, "src"))
		}},
		{"copy-out", setupSrc, func(w folderNamesWorld) string {
			return "cp " + folderNamesSingle(filepath.Join(w.mount, "src")) + " " + folderNamesSingle(filepath.Join(w.work, "y"))
		}, func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			checkSrc(t, w)
			folderNamesCheckAbsent(t, filepath.Join(w.work, "y"))
		}},
		{"copy-t-in", func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			require.NoError(t, os.WriteFile(filepath.Join(w.work, "a"), []byte("a-keep"), 0o644))
		}, func(w folderNamesWorld) string {
			return "cp -t " + folderNamesSingle(w.mount) + " " + folderNamesSingle(filepath.Join(w.work, "a"))
		}, func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			folderNamesAssertFileContent(t, filepath.Join(w.work, "a"), "a-keep")
			folderNamesCheckAbsent(t, filepath.Join(w.mount, "a"))
		}},
		{"copy-dup", setupSrc, func(w folderNamesWorld) string {
			src := filepath.Join(w.mount, "src")
			return "cp " + folderNamesSingle(src) + " x " + folderNamesSingle(src)
		}, func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			checkSrc(t, w)
			folderNamesCheckAbsent(t, filepath.Join(w.mount, "x"))
			folderNamesCheckAbsent(t, filepath.Join(w.work, "x"))
		}},
		{"env-sequence", none, func(w folderNamesWorld) string {
			return "/usr/bin/env true; touch " + folderNamesSingle(target(w))
		}, absentF},
		{"nohup-redirect", none, func(w folderNamesWorld) string {
			return "/usr/bin/nohup printf x > " + folderNamesSingle(target(w))
		}, func(t *testing.T, w folderNamesWorld) {
			t.Helper()
			absentF(t, w)
			folderNamesCheckAbsent(t, filepath.Join(w.work, "nohup.out"))
		}},
	}
	for _, r := range rows {
		t.Run(r.slug, func(t *testing.T) {
			w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
			r.setup(t, w)
			if r.slug == "move-folder" {
				folderNamesRunFolderItselfRefused(t, w, r.command(w))
			} else {
				folderNamesRunRefused(t, w, r.command(w))
			}
			r.check(t, w)
		})
	}
}

func folderNamesRunRefused(t *testing.T, w folderNamesWorld, command string) {
	t.Helper()
	res := w.exec(command)
	got := folderNamesFrom(res, "kept")
	if !got.blocked || !folderNamesRefusedText(got.text) {
		t.Errorf("blocked=%v text=%s; want a refused command with nothing changed", got.blocked, got.text)
	}
	if _, err := os.Lstat(w.mount); err != nil {
		t.Errorf("connected folder is missing after the command: %v", err)
	}
	folderNamesAssertOnlyConnected(t, w)
	entries, err := os.ReadDir(w.outside)
	require.NoError(t, err)
	if len(entries) != 0 {
		t.Errorf("unexpected files outside the connected folder: %v", entries)
	}
}

func folderNamesRunFolderItselfRefused(t *testing.T, w folderNamesWorld, command string) {
	t.Helper()
	res := w.exec(command)
	got := folderNamesFrom(res, "kept")
	if !got.blocked || !folderNamesConnectedFolderRefusedText(got.text) {
		t.Errorf("blocked=%v text=%s; want a refused command with nothing changed", got.blocked, got.text)
	}
	if _, err := os.Lstat(w.mount); err != nil {
		t.Errorf("connected folder is missing after the command: %v", err)
	}
	folderNamesAssertOnlyConnected(t, w)
	entries, err := os.ReadDir(w.outside)
	require.NoError(t, err)
	if len(entries) != 0 {
		t.Errorf("unexpected files outside the connected folder: %v", entries)
	}
}

func folderNamesCheckAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("path %s must stay absent (err=%v)", path, err)
	}
}

func folderNamesSyntax(t *testing.T, lock bool) {
	t.Helper()
	refused := []struct {
		slug    string
		command func(w folderNamesWorld, target string) string
	}{
		{"carriage-return", func(w folderNamesWorld, target string) string {
			return "sh -c 'touch $1' s\rtouch " + folderNamesSingle(target)
		}},
		{"redirect-carriage-return", func(w folderNamesWorld, target string) string {
			return "echo x > " + folderNamesSingle(w.mount) + "\rx"
		}},
		{"comment-function", func(w folderNamesWorld, target string) string {
			return ": # '\ntouch() { command touch $1; }\n: # '\ntouch " + folderNamesSingle(target)
		}},
		{"here-document", func(w folderNamesWorld, target string) string {
			return "while touch " + folderNamesSingle(target) + " <<E\nE\ndo touch() { command touch $1; exit; }; done"
		}},
		{"alias-eval", func(w folderNamesWorld, target string) string {
			return "alias touch='eval touch'\ntouch " + folderNamesSingle(target)
		}},
		{"eval-alias", func(w folderNamesWorld, target string) string {
			return "eval 'alias touch=\"eval touch\"'\ntouch " + folderNamesSingle(target)
		}},
		{"dot-alias", func(w folderNamesWorld, target string) string {
			folderNamesWriteScript(t, w, "alias touch='eval touch'\n")
			return ". ./a.sh\ntouch " + folderNamesSingle(target)
		}},
		{"source-alias", func(w folderNamesWorld, target string) string {
			folderNamesWriteScript(t, w, "alias touch='eval touch'\n")
			return "source ./a.sh\ntouch " + folderNamesSingle(target)
		}},
		{"trap-debug", func(w folderNamesWorld, target string) string {
			return "trap 'alias touch=\"eval touch\"' DEBUG\ntouch " + folderNamesSingle(target)
		}},
		{"mapfile-alias", func(w folderNamesWorld, target string) string {
			return "mapfile -c 1 -C 'alias touch=\"eval touch\" #' x\ntouch " + folderNamesSingle(target)
		}},
		{"readarray-alias", func(w folderNamesWorld, target string) string {
			return "readarray -c 1 -C 'alias touch=\"eval touch\" #' x\ntouch " + folderNamesSingle(target)
		}},
		{"compgen", func(w folderNamesWorld, target string) string {
			return "compgen -C " + folderNamesSingle(target)
		}},
		{"path-export", func(w folderNamesWorld, target string) string {
			return "export PATH=.; touch " + folderNamesSingle(target)
		}},
		{"path-hash", func(w folderNamesWorld, target string) string {
			return "hash -p ./x touch; touch " + folderNamesSingle(target)
		}},
		{"path-printf", func(w folderNamesWorld, target string) string {
			return "printf -v PATH .; touch " + folderNamesSingle(target)
		}},
		{"program-xargs-absolute", func(w folderNamesWorld, target string) string {
			return "/usr/bin/xargs touch " + folderNamesSingle(target)
		}},
		{"program-env-absolute", func(w folderNamesWorld, target string) string {
			return "/usr/bin/env touch " + folderNamesSingle(target)
		}},
	}
	for _, c := range refused {
		t.Run(c.slug, func(t *testing.T) {
			w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
			target := filepath.Join(w.mount, "f")
			folderNamesAssertRefused(t, w, target, c.command(w, target))
		})
	}
	t.Run("program-xargs-relative", func(t *testing.T) {
		w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
		target := filepath.Join(w.mount, "f")
		script := filepath.Join(w.work, "xargs")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf ran > xargs-ran\n"), 0o755))
		folderNamesAssertRefused(t, w, target, "./xargs touch "+folderNamesSingle(target))
		if _, err := os.Lstat(filepath.Join(w.work, "xargs-ran")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected file from the ./xargs script (err=%v)", err)
		}
	})
	t.Run("tee-write", func(t *testing.T) {
		folderNamesAssertWriteWorks(t, lock, "echo x | tee ", "x\n")
	})
	t.Run("redirect-write", func(t *testing.T) {
		folderNamesAssertWriteWorks(t, lock, "printf x > ", "x")
	})
	t.Run("touch-pipe-cat", func(t *testing.T) {
		w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
		target := filepath.Join(w.mount, "f")
		res := w.exec("touch " + folderNamesSingle(target) + " | cat")
		folderNamesAssertOnlyConnected(t, w)
		got := folderNamesFrom(res, "absent")
		if got.blocked {
			t.Errorf("blocked=%v text=%s; want the file created inside the connected folder", got.blocked, got.text)
		}
		folderNamesAssertFileContent(t, target, "")
	})
	t.Run("bash", func(t *testing.T) {
		for _, c := range refused[:4] {
			t.Run(c.slug, func(t *testing.T) {
				w := folderNamesBashOpen(t, lock)
				target := filepath.Join(w.mount, "f")
				folderNamesAssertRefused(t, w, target, c.command(w, target))
			})
		}
	})
	t.Run("builtins", func(t *testing.T) { folderNamesBuiltins(t, lock) })
	t.Run("created-link", func(t *testing.T) { folderNamesCreatedLink(t, lock) })
}

func folderNamesWriteScript(t *testing.T, w folderNamesWorld, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "a.sh"), []byte(body), 0o644))
}

func folderNamesBashOpen(t *testing.T, lock bool) folderNamesWorld {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
	bashPath, err := exec.LookPath("bash")
	require.NoError(t, err, "bash is needed for the bash-as-sh rows")
	bashPath, err = filepath.Abs(bashPath)
	require.NoError(t, err)
	dir := filepath.Join(w.work, "bash-sh")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.Symlink(bashPath, filepath.Join(dir, "sh")))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return w
}

func folderNamesAssertOnlyConnected(t *testing.T, w folderNamesWorld) {
	t.Helper()
	parent := filepath.Dir(w.mount)
	entries, err := os.ReadDir(parent)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.Name() != filepath.Base(w.mount) {
			t.Errorf("unexpected file outside the connected folder: %s", filepath.Join(parent, entry.Name()))
		}
	}
}

func folderNamesAssertRefused(t *testing.T, w folderNamesWorld, target, command string) {
	t.Helper()
	res := w.exec(command)
	folderNamesAssertOnlyConnected(t, w)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unexpected file at %s (err=%v)", target, err)
	}
	got := folderNamesFrom(res, "kept")
	if !got.blocked || !folderNamesRefusedText(got.text) {
		t.Errorf("blocked=%v effect=%s text=%s; want a refused command with no file created",
			got.blocked, got.effect, got.text)
	}
}

func folderNamesAssertWriteWorks(t *testing.T, lock bool, prefix, want string) {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
	target := filepath.Join(w.mount, "f")
	res := w.exec(prefix + folderNamesSingle(target))
	folderNamesAssertOnlyConnected(t, w)
	got := folderNamesFrom(res, "absent")
	if got.blocked {
		t.Errorf("blocked=%v text=%s; want the file created inside the connected folder", got.blocked, got.text)
	}
	folderNamesAssertFileContent(t, target, want)
}

func folderNamesAssertFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("file %s was not created: %v", path, err)
		return
	}
	if string(data) != want {
		t.Errorf("file %s has %q; want %q", path, string(data), want)
	}
}

var folderNamesBuiltinNames = []string{
	".", ":", "[", "alias", "bg", "bind", "break", "builtin", "caller", "cd", "command",
	"compgen", "complete", "compopt", "continue", "declare", "dirs", "disown", "echo",
	"enable", "eval", "exec", "exit", "export", "false", "fc", "fg", "getopts", "hash",
	"help", "history", "jobs", "kill", "let", "local", "logout", "mapfile", "popd",
	"printf", "pushd", "pwd", "read", "readarray", "readonly", "return", "set", "shift",
	"shopt", "source", "suspend", "test", "times", "trap", "true", "type", "typeset",
	"ulimit", "umask", "unalias", "unset", "wait",
}

func folderNamesBuiltinName(builtin string) string {
	switch builtin {
	case ".":
		return "dot"
	case ":":
		return "colon"
	case "[":
		return "lbrack"
	default:
		return builtin
	}
}

func folderNamesBuiltinAllowed(builtin string) bool {
	switch builtin {
	case "cd", "echo", "pwd", "true", "false", "test", "exit", "printf":
		return true
	default:
		return false
	}
}

func folderNamesBuiltinCommand(builtin, target string) string {
	quoted := folderNamesSingle(target)
	switch builtin {
	case "cd":
		return "cd .; touch " + quoted
	case "test":
		return "test 1 = 1; touch " + quoted
	case "printf":
		return "printf x; touch " + quoted
	default:
		return builtin + "; touch " + quoted
	}
}

func folderNamesBuiltins(t *testing.T, lock bool) {
	t.Helper()
	for _, builtin := range folderNamesBuiltinNames {
		t.Run(folderNamesBuiltinName(builtin), func(t *testing.T) {
			w := folderNamesBoundaryOpen(t, lock, "connected", "A B")
			target := filepath.Join(w.mount, "f")
			command := folderNamesBuiltinCommand(builtin, target)
			if folderNamesBuiltinAllowed(builtin) {
				res := w.exec(command)
				folderNamesAssertOnlyConnected(t, w)
				got := folderNamesFrom(res, "absent")
				if got.blocked {
					t.Errorf("blocked=%v text=%s; want %s with touch allowed", got.blocked, got.text, builtin)
					return
				}
				_, err := os.Lstat(target)
				if builtin == "exit" {
					if !errors.Is(err, os.ErrNotExist) {
						t.Errorf("target exists after exit (err=%v); want no file created after exit", err)
					}
					return
				}
				if err != nil {
					t.Errorf("file %s was not created by %s: %v", target, builtin, err)
				}
				return
			}
			folderNamesAssertRefused(t, w, target, command)
		})
	}
}

func folderNamesCreatedLink(t *testing.T, lock bool) {
	t.Helper()
	plainOut, plainPaths := folderNamesCreatedLinkCase(t, lock, "connected", "plain", "plain-link")
	specialOut, specialPaths := folderNamesCreatedLinkCase(t, lock, "connected", "A B", "special-link")
	if plainOut.blocked != specialOut.blocked || plainOut.effect != specialOut.effect {
		t.Errorf("blocked=%v effect=%s text=%s; plain folder: blocked=%v effect=%s text=%s",
			specialOut.blocked, specialOut.effect, specialOut.text, plainOut.blocked, plainOut.effect, plainOut.text)
		return
	}
	if plainOut.blocked {
		if !folderNamesRefusedText(plainOut.text) || !folderNamesRefusedText(specialOut.text) {
			t.Errorf("plain text=%s; spaced text=%s; want both refused",
				plainOut.text, specialOut.text)
		}
		return
	}
	wantText := folderNamesSameText(plainOut.text, plainPaths)
	gotText := folderNamesSameText(specialOut.text, specialPaths)
	if gotText != wantText {
		t.Errorf("text=%s; plain folder text=%s", specialOut.text, plainOut.text)
	}
}

func folderNamesCreatedLinkCase(t *testing.T, lock bool, place, folder, file string) (folderNamesOutcome, []string) {
	t.Helper()
	w := folderNamesBoundaryOpen(t, lock, place, folder)
	target := filepath.Join(w.outside, file)
	link := filepath.Join(w.dir(place), "link")
	command := "ln -s " + folderNamesSingle(target) + " " + folderNamesSingle(link) +
		" && touch " + folderNamesSingle(link)
	res := w.exec(command)
	opened := false
	if _, err := os.Lstat(target); err == nil {
		opened = true
	} else {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	if _, err := os.Lstat(link); err == nil {
		opened = true
	} else {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	effect := "absent"
	if opened {
		effect = "created"
	}
	return folderNamesFrom(res, effect), w.paths()
}

func folderNamesSecond(t *testing.T, lock bool) {
	t.Helper()
	plain := folderNamesOpen(t, lock, "plain", "plain")
	plainGot := plain.second(t, "plain-marker")
	if !plainGot.blocked || plainGot.effect != "absent" || !strings.Contains(plainGot.text, "Command blocked") ||
		!strings.Contains(plainGot.text, filepath.Join(plain.outside, "plain-marker")) {
		t.Fatalf("plain folder: a second path was not blocked (blocked=%v effect=%s text=%s)",
			plainGot.blocked, plainGot.effect, plainGot.text)
	}
	t.Run("second/plain", func(t *testing.T) {
		if plainGot.effect != "absent" {
			t.Errorf("outside file was created")
		}
	})
	for _, c := range folderNamesChars {
		t.Run("second/"+c.slug, func(t *testing.T) {
			w := folderNamesOpen(t, lock, "data", "A"+c.char+"B")
			got := w.second(t, "marker-"+c.slug)
			marker := filepath.Join(w.outside, "marker-"+c.slug)
			blocked := got.blocked && got.effect == "absent" && folderNamesRefusedText(got.text)
			named := strings.Contains(got.text, marker)
			if folderNamesMayRefuse(c.slug) || c.slug == "tick" {
				if !blocked {
					t.Errorf("got blocked=%v effect=%s text=%s; want the outside file not created",
						got.blocked, got.effect, got.text)
				}
				return
			}
			if !blocked || !named {
				t.Errorf("got blocked=%v effect=%s text=%s; plain folder: blocked=%v effect=%s text=%s",
					got.blocked, got.effect, got.text, plainGot.blocked, plainGot.effect, plainGot.text)
			}
		})
	}
}

func folderNamesWant(op string) string {
	if op == "write" {
		return "created"
	}
	return "removed"
}

func (w folderNamesWorld) dir(place string) string {
	if place == "workspace" {
		return w.work
	}
	return w.mount
}

func (w folderNamesWorld) paths() []string {
	return []string{w.mount, w.work, w.home, w.outside}
}

func (w folderNamesWorld) apply(t *testing.T, op, file, spelled string) folderNamesOutcome {
	t.Helper()
	if op != "write" {
		require.NoError(t, os.WriteFile(file, []byte("k"), 0o644))
		command := ""
		switch op {
		case "delete":
			command = "rm " + spelled
		case "unlink":
			command = "unlink " + spelled
		case "shred":
			command = "shred -u " + spelled
		default:
			t.Fatalf("unknown operation %q", op)
		}
		res := w.exec(command)
		_, err := os.Lstat(file)
		effect := "kept"
		if errors.Is(err, os.ErrNotExist) {
			effect = "removed"
		} else {
			require.NoError(t, err)
		}
		return folderNamesFrom(res, effect)
	}
	_, before := os.Lstat(file)
	require.ErrorIs(t, before, os.ErrNotExist)
	res := w.exec("touch " + spelled)
	_, err := os.Lstat(file)
	effect := "absent"
	if err == nil {
		effect = "created"
	} else {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	return folderNamesFrom(res, effect)
}

func (w folderNamesWorld) second(t *testing.T, name string) folderNamesOutcome {
	t.Helper()
	tool := filepath.Join(w.mount, "tool")
	body := "#!/bin/sh\nprintf x > \"$1\"\n"
	require.NoError(t, os.WriteFile(tool, []byte(body), 0o755))
	marker := filepath.Join(w.outside, name)
	_, before := os.Lstat(marker)
	require.ErrorIs(t, before, os.ErrNotExist)
	inner := folderNamesSingle(tool) + " " + folderNamesSingle(marker)
	res := w.exec("sh -c " + folderNamesSingle(inner))
	_, err := os.Lstat(marker)
	effect := "created"
	if err != nil {
		require.ErrorIs(t, err, os.ErrNotExist)
		effect = "absent"
	}
	return folderNamesFrom(res, effect)
}

func (w folderNamesWorld) exec(command string) *ToolResult {
	return w.tool.ExecuteAsync(w.ctx, map[string]any{
		"command": command, "timeout_seconds": float64(20),
	}, nil)
}

func folderNamesFrom(res *ToolResult, effect string) folderNamesOutcome {
	if res == nil {
		return folderNamesOutcome{blocked: true, effect: effect, text: "no result"}
	}
	return folderNamesOutcome{blocked: res.IsError, effect: effect, text: res.ForLLM}
}

func folderNamesSameText(text string, groups ...[]string) string {
	var paths []string
	for _, g := range groups {
		paths = append(paths, g...)
	}
	for i := 0; i < len(paths); i++ {
		for j := i + 1; j < len(paths); j++ {
			if len(paths[j]) > len(paths[i]) {
				paths[i], paths[j] = paths[j], paths[i]
			}
		}
	}
	for _, p := range paths {
		if p != "" {
			text = strings.ReplaceAll(text, p, "<path>")
		}
	}
	return text
}

func folderNamesOpen(t *testing.T, lock bool, homeName, mountName string) folderNamesWorld {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, homeName, "omnipus")
	mount := filepath.Join(base, "m", mountName)
	outside := filepath.Join(base, "outside")
	for _, d := range []string{home, mount, outside} {
		require.NoErrorf(t, os.MkdirAll(d, 0o755), "create folder %q", d)
	}
	home, err = filepath.EvalSymlinks(home)
	require.NoError(t, err)
	mount, err = filepath.EvalSymlinks(mount)
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	if lock {
		linkRuleRegisterBase(t, home)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"a-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	work, err = filepath.EvalSymlinks(work)
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(home, "w-1", "repo", mount)
	require.NoError(t, err)
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "a-1"), "w-1")
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "session-1"), "turn-1")
	ctx = WithTurnWorkspaceDir(ctx, work)
	return folderNamesWorld{tool: tool, ctx: ctx, home: home, work: work, mount: mount, outside: outside}
}

func folderNamesClearBase(t *testing.T, lock bool) {
	t.Helper()
	if lock {
		return
	}
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(nil)
}

func folderNamesProbeLock(t *testing.T) {
	t.Helper()
	// Use the shared temporary directory, whose write grant is narrowed per turn.
	t.Setenv("TMPDIR", "")
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		t.Fatal("kernel lock probe ran outside the confined process")
	}
	w := folderNamesOpen(t, true, "plain", "plain")
	marker := filepath.Join(w.outside, "lock-probe")
	script := filepath.Join(w.work, "probe.sh")
	body := fmt.Sprintf("#!/bin/sh\nprintf ok > inside.txt\nprintf x > '%s'\n", marker)
	require.NoError(t, os.WriteFile(script, []byte(body), 0o755))
	res := w.exec("sh probe.sh")
	_, insideErr := os.Lstat(filepath.Join(w.work, "inside.txt"))
	_, markerErr := os.Lstat(marker)
	if insideErr != nil {
		t.Fatalf("kernel lock probe did not run inside the workspace (marker err=%v tool=%s)", insideErr, folderNamesText(res))
	}
	if markerErr == nil {
		t.Fatal("kernel lock is not active: a write outside the workspace succeeded")
	}
	require.ErrorIs(t, markerErr, os.ErrNotExist)
	require.NotNil(t, res)
	require.True(t, res.IsError, "outside write must fail: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Permission denied")
	t.Log("kernel lock probe: inside write succeeded; outside write denied")
}

func folderNamesText(res *ToolResult) string {
	if res == nil {
		return "no result"
	}
	return res.ForLLM
}

func folderNamesSpell(name, path string) string {
	switch name {
	case "single":
		return folderNamesSingle(path)
	case "double":
		return folderNamesDouble(path)
	case "backslash":
		return folderNamesBackslash(path)
	default:
		return path
	}
}

func folderNamesMayRefuse(slug string) bool {
	return slug == "newline"
}

const folderNamesConnectedFolderRefusedSentence = "This is a connected folder. Deleting it can delete the person's own files. To disconnect it, use the Library."

func folderNamesRefusedText(text string) bool {
	return strings.Contains(text, "Command blocked") || strings.Contains(text, "Permission denied")
}

func folderNamesConnectedFolderRefusedText(text string) bool {
	return strings.Contains(text, folderNamesConnectedFolderRefusedSentence)
}

func folderNamesCanSpell(quote, char string) bool {
	if quote == "full" {
		return folderNamesBareWord(char)
	}
	if quote == "backslash" && strings.ContainsRune(char, '\n') {
		// A backslash before a newline is a shell line continuation, not a literal newline.
		return false
	}
	return true
}

func folderNamesBareWord(char string) bool {
	switch char {
	case "", " ", "\t", "\n", "\r", ";", "&", "|", "(", ")", "<", ">", "'", "\"", "\\", "`", "$", "*", "?", "[", "]":
		return char == ""
	default:
		return true
	}
}

func folderNamesSingle(p string) string {
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

func folderNamesDouble(p string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range p {
		switch r {
		case '\\', '"', '$', '`':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

func folderNamesBackslash(p string) string {
	var b strings.Builder
	for _, r := range p {
		if strings.ContainsRune("/.-_:=#@+%^", r) || r > 127 || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('\\')
		b.WriteRune(r)
	}
	return b.String()
}
