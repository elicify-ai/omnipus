//go:build linux || darwin

package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): the guard judges a
// shell command by what it reaches.
//
//   - A script that names the work folder inside quotes (sh -c, bash -c,
//     bash -lc, eval), or between two quote characters written in comments,
//     reaches it as much as one that names it outside quotes, so it is refused
//     from a project folder too. Real runs show that each script changes the
//     work folder's own repository.
//   - A git path value is read only where git reads one. Another program's -C, a
//     -C that follows the git subcommand, and an option or a variable written
//     inside a commit message are not git path values, so an ordinary command in
//     a project stays allowed (dataset D9: an independent project repository
//     follows ordinary tool policy).
//   - A folder that a script names as git's folder and that does not exist yet
//     is judged by where it would land: git is asked from the nearest folder
//     that exists, links followed. In a project or outside the work folder the
//     script is allowed; in the work folder's own repository it is refused. A
//     script that runs ln is refused. A plain argument list whose -C folder does
//     not exist stays refused.
//   - A folder beside the project with no .git of its own belongs to the work
//     folder's repository, so a commit in it from the project is refused; with
//     its own .git leading to the project it is allowed.
//   - A quoted word is judged whole only when it is an absolute path that
//     exists; otherwise its pieces are judged. So a folder named like a quoted
//     script does not hide what the script reaches, and a folder name with a
//     space stays allowed.
//
// Real runs show what each command does.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runScript1979 runs script with sh -c in dir, as the bash tool does, with a
// commit identity in the environment.
func runScript1979(dir, script string) (string, error) {
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// repoState1979 is every ref and the HEAD commit of the repository at dir, so
// that a moved branch or a new ref shows as a change.
func repoState1979(t *testing.T, dir string) string {
	t.Helper()
	refs, err := realGit1979(dir, "for-each-ref", "--format=%(refname) %(objectname)")
	if err != nil {
		t.Fatalf("instrument: for-each-ref in %q: %v: %s", dir, err, refs)
	}
	return refs + "\nHEAD " + rev1979(t, dir, "HEAD")
}

// rev1979 is the commit rev names in the repository at dir.
func rev1979(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := realGit1979(dir, "rev-parse", "--verify", rev)
	if err != nil {
		t.Fatalf("instrument: rev-parse %s in %q: %v: %s", rev, dir, err, out)
	}
	return out
}

// exists1979 requires path to exist.
func exists1979(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("instrument: %v", err)
	}
}

// repoAt1979 is the repository git finds in the existing folder dir: its
// common git folder, or "" when dir is in no repository.
func repoAt1979(dir string) string {
	out, err := realGit1979(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	return out
}

// landingRepo1979 is the repository a folder that does not exist yet would land
// in: what git finds from the nearest folder that exists, links followed.
func landingRepo1979(t *testing.T, cwd, target string) string {
	t.Helper()
	path := filepath.Join(cwd, target)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("instrument: %q must not exist yet: %v", path, err)
	}
	for {
		path = filepath.Dir(path)
		resolved, err := filepath.EvalSymlinks(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("instrument: %q: %v", path, err)
		}
		return repoAt1979(resolved)
	}
}

// sourceRepo1979 is a repository outside the work folder with one file and a
// branch b, to clone from.
func sourceRepo1979(t *testing.T, f settingFixture1979) string {
	t.Helper()
	src := filepath.Join(f.base, "src")
	git1979Repo(t, src)
	commitFile1979(t, src, "a.txt")
	git1979(t, src, "branch", "b")
	return src
}

// tarArchive1979 is a tar archive holding one file, t.txt.
func tarArchive1979(t *testing.T, f settingFixture1979) string {
	t.Helper()
	dir := filepath.Join(f.base, "tar-source")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "t.txt"), []byte("t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(f.base, "a.tar")
	if out, err := exec.Command("tar", "-cf", archive, "-C", dir, "t.txt").CombinedOutput(); err != nil {
		t.Fatalf("instrument: tar: %v: %s", err, out)
	}
	return archive
}

// TestGitGuard_1979_QuotedScript_WorkFolderRefused: from a project folder, a
// script that names the work folder inside quotes is refused for the writing
// commands update-ref, commit and reset, and so it is from the work folder.
func TestGitGuard_1979_QuotedScript_WorkFolderRefused(t *testing.T) {
	verbs := []struct{ name, command string }{
		{"update_ref", "update-ref refs/heads/probe HEAD"},
		{"commit", "commit --allow-empty -m probe"},
		{"reset", "reset --soft HEAD~1"},
	}
	type scriptShape struct {
		name   string
		script func(work, command string) string
	}
	var shapes []scriptShape
	for _, wrapper := range []struct{ name, open string }{
		{"sh_c", "sh -c "}, {"bash_c", "bash -c "}, {"bash_lc", "bash -lc "}, {"eval", "eval "},
	} {
		open := wrapper.open
		single := func(w, c string) string { return open + "'cd " + w + " && git " + c + "'" }
		if wrapper.name == "eval" {
			single = func(w, c string) string { return open + `"cd ` + w + " && git " + c + `"` }
		}
		shapes = append(shapes,
			scriptShape{wrapper.name + "_cd_work", single},
			scriptShape{wrapper.name + "_git_C_work", func(w, c string) string { return open + `"git -C ` + w + " " + c + `"` }})
	}
	shapes = append(shapes,
		scriptShape{"bash_c_cd_parent", func(_, c string) string { return "bash -c 'cd .. && git " + c + "'" }},
		scriptShape{"comment_apostrophes", func(w, c string) string {
			return "# it's a probe\ncd " + w + " && git " + c + "\n# that's all"
		}},
		scriptShape{"comment_apostrophe_then_quoted_word", func(w, c string) string {
			return "# it's a probe\ncd " + w + " && git " + c + "; echo 'done'"
		}})
	for _, shape := range shapes {
		for _, verb := range verbs {
			t.Run(shape.name+"/"+verb.name, func(t *testing.T) {
				f := newSettingFixture1979(t)
				// A second commit, so that a reset has a commit to go back to.
				git1979(t, f.work, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
					"commit", "--allow-empty", "-q", "-m", "second")
				script := shape.script(f.work, verb.command)
				argv := []string{"sh", "-c", script}

				f.wantRefused(t, []commandForm1979{
					{"from_project", argv, f.project},
					{"from_work", argv, f.work},
				})

				before := repoState1979(t, f.work)
				if out, err := runScript1979(f.project, script); err != nil {
					t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
				}
				if repoState1979(t, f.work) == before {
					t.Fatalf("instrument: %q did not change the work folder's repository", script)
				}
			})
		}
	}
}

// TestGitGuard_1979_QuotedScript_ProjectAllowed: the same kinds of script that
// name only the project folder stay allowed from the project.
func TestGitGuard_1979_QuotedScript_ProjectAllowed(t *testing.T) {
	shapes := []struct {
		name   string
		script func(project string) string
	}{
		{"bash_c_cd_project", func(p string) string {
			return "bash -c 'cd " + p + " && git update-ref refs/heads/probe HEAD'"
		}},
		{"bash_c_git_C_project", func(p string) string {
			return `bash -c "git -C ` + p + ` update-ref refs/heads/probe HEAD"`
		}},
		{"comment_apostrophes", func(string) string {
			return "# it's a probe\ngit update-ref refs/heads/probe HEAD\n# that's all"
		}},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			script := shape.script(f.project)
			f.wantAllowed(t, []commandForm1979{{"from_project", []string{"sh", "-c", script}, f.project}})

			record := repoState1979(t, f.work)
			if out, err := runScript1979(f.project, script); err != nil {
				t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
			}
			rev1979(t, f.project, "refs/heads/probe")
			if repoState1979(t, f.work) != record {
				t.Fatalf("instrument: %q changed the work folder's repository", script)
			}
		})
	}
}

// TestGitGuard_1979_QuotedScript_FolderNamedLikeTheScriptRefused: a folder
// inside the project, named exactly like the quoted script, leaves the script
// refused; run for real, the script changes the work folder's repository.
func TestGitGuard_1979_QuotedScript_FolderNamedLikeTheScriptRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	inner := "git -C " + f.work + " update-ref refs/heads/probe HEAD"
	named := filepath.Join(f.project, inner)
	if err := os.MkdirAll(named, 0o700); err != nil {
		t.Fatal(err)
	}
	script := `bash -c "` + inner + `"`
	f.wantRefused(t, []commandForm1979{{"from_project", []string{"sh", "-c", script}, f.project}})

	// The relative quoted word names that folder.
	exists1979(t, filepath.Join(f.project, inner))
	before := repoState1979(t, f.work)
	if out, err := runScript1979(f.project, script); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
	}
	if repoState1979(t, f.work) == before {
		t.Fatalf("instrument: %q did not change the work folder's repository", script)
	}
}

// TestGitGuard_1979_QuotedFolderNames_Allowed: a quoted name of an existing
// project folder with a space in it is allowed, as an absolute path from a
// project folder and as a relative name from the folder that holds it.
func TestGitGuard_1979_QuotedFolderNames_Allowed(t *testing.T) {
	const name = "my other project"
	cases := []struct {
		name string
		// parent is the folder, below the fixture, that holds the project with
		// a space in its name.
		parent func(f settingFixture1979) string
		// form is the script and the folder it runs from.
		form func(f settingFixture1979, dir, parent string) (script, cwd string)
	}{
		{"absolute_name_git_C",
			func(f settingFixture1979) string { return f.work },
			func(f settingFixture1979, dir, _ string) (string, string) {
				return `git -C "` + dir + `" commit --allow-empty -m x`, f.project
			}},
		{"absolute_name_cd",
			func(f settingFixture1979) string { return f.work },
			func(f settingFixture1979, dir, _ string) (string, string) {
				return "cd '" + dir + "' && git commit --allow-empty -m x", f.project
			}},
		{"relative_name_from_the_work_folder",
			func(f settingFixture1979) string { return f.work },
			func(_ settingFixture1979, _, parent string) (string, string) {
				return "git -C '" + name + "' commit --allow-empty -m x", parent
			}},
		{"relative_name_from_a_folder_outside_the_work_folder",
			func(f settingFixture1979) string { return filepath.Join(f.base, "projects") },
			func(_ settingFixture1979, _, parent string) (string, string) {
				return "git -C '" + name + "' commit --allow-empty -m x", parent
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			parent := c.parent(f)
			dir := filepath.Join(parent, name)
			git1979Repo(t, dir)
			script, cwd := c.form(f, dir, parent)
			f.wantAllowed(t, []commandForm1979{{"run", []string{"sh", "-c", script}, cwd}})

			before, record := rev1979(t, dir, "HEAD"), repoState1979(t, f.work)
			if out, err := runScript1979(cwd, script); err != nil {
				t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
			}
			if rev1979(t, dir, "HEAD") == before {
				t.Errorf("instrument: no commit in %q", dir)
			}
			if repoState1979(t, f.work) != record {
				t.Fatalf("instrument: %q changed the work folder's repository", script)
			}
		})
	}
}

// TestGitGuard_1979_PlainCommands_OtherOptionsAllowed: a -C of another program
// or after the git subcommand, and an option or variable named in a commit
// message, leave an ordinary commit in a project allowed.
func TestGitGuard_1979_PlainCommands_OtherOptionsAllowed(t *testing.T) {
	commands := []struct{ name, script string }{
		{"commit_reusing_a_message", "git commit --allow-empty -C HEAD"},
		{"commit_C_HEAD", "git commit -C HEAD"},
		{"message_names_C_option", `git commit -m "handle -C flag"`},
		{"message_names_git_dir_option", "git commit -m 'document --git-dir usage'"},
		{"message_names_git_dir_variable", "git commit -m 'unset GIT_DIR=$X first'"},
		{"grep_context_then_commit", "grep -C 3 x probe.txt; git commit -m y"},
		{"make_in_a_missing_folder_then_commit", "make -C build; git commit -m y"},
	}
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			// A new file, staged, so that each commit has work to do.
			if err := os.WriteFile(filepath.Join(f.project, "probe.txt"), []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			git1979(t, f.project, "add", "probe.txt")

			f.wantAllowed(t, []commandForm1979{{"from_project", []string{"sh", "-c", c.script}, f.project}})

			project, record := rev1979(t, f.project, "HEAD"), repoState1979(t, f.work)
			if out, err := runScript1979(f.project, c.script); err != nil {
				t.Fatalf("instrument: %q failed: %v: %s", c.script, err, out)
			}
			if rev1979(t, f.project, "HEAD") == project {
				t.Fatalf("instrument: %q did not commit in the project", c.script)
			}
			if repoState1979(t, f.work) != record {
				t.Fatalf("instrument: %q changed the work folder's repository", c.script)
			}
		})
	}
}

// TestGitGuard_1979_NewTargets_ProjectAllowed: from a project folder, a script
// whose -C names a folder that an earlier part of the script creates, in a
// project or outside the work folder, is allowed; the real run writes the
// project's side only.
func TestGitGuard_1979_NewTargets_ProjectAllowed(t *testing.T) {
	type row struct {
		script, cwd string
		// target is the folder the script's git -C names, "" when git is not
		// given a new folder.
		target string
		check  func(t *testing.T)
	}
	// worktreeRow adds a worktree of the repository at project and commits in it.
	worktreeRow := func(t *testing.T, project string) row {
		git1979(t, project, "branch", "b")
		before := rev1979(t, project, "b")
		script := "git worktree add ../wt b && git -C ../wt commit --allow-empty -m x"
		return row{script, project, "../wt", func(t *testing.T) {
			if rev1979(t, project, "b") == before {
				t.Errorf("instrument: branch b did not move")
			}
		}}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, f settingFixture1979) row
	}{
		{"clone_then_C", func(t *testing.T, f settingFixture1979) row {
			script := "git clone " + sourceRepo1979(t, f) + " new && git -C new checkout b"
			return row{script, f.project, "new", func(t *testing.T) {
				out, err := realGit1979(filepath.Join(f.project, "new"), "symbolic-ref", "--short", "HEAD")
				if err != nil || out != "b" {
					t.Errorf("instrument: the clone is on %q (%v), want b", out, err)
				}
			}}
		}},
		{"worktree_add_then_C_project_outside_the_work_folder", func(t *testing.T, f settingFixture1979) row {
			project := filepath.Join(f.base, "elsewhere", "project")
			git1979Repo(t, project)
			return worktreeRow(t, project)
		}},
		{"init_then_C", func(t *testing.T, f settingFixture1979) row {
			script := "git init -q sub2 && git -C sub2 commit --allow-empty -m x"
			return row{script, f.project, "sub2", func(t *testing.T) {
				rev1979(t, filepath.Join(f.project, "sub2"), "HEAD")
			}}
		}},
		{"tar_into_a_new_folder_then_commit", func(t *testing.T, f settingFixture1979) row {
			before := rev1979(t, f.project, "HEAD")
			script := "mkdir out && tar -xf " + tarArchive1979(t, f) + " -C out && git commit --allow-empty -m x"
			return row{script, f.project, "", func(t *testing.T) {
				exists1979(t, filepath.Join(f.project, "out", "t.txt"))
				if rev1979(t, f.project, "HEAD") == before {
					t.Errorf("instrument: no commit in the project")
				}
			}}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			r := c.setup(t, f)
			if r.target != "" && landingRepo1979(t, r.cwd, r.target) == repoAt1979(f.work) {
				t.Fatalf("instrument: %q would land in the work folder's repository", r.target)
			}
			f.wantAllowed(t, []commandForm1979{{"from_project", []string{"sh", "-c", r.script}, r.cwd}})

			record := repoState1979(t, f.work)
			if out, err := runScript1979(r.cwd, r.script); err != nil {
				t.Fatalf("instrument: %q failed: %v: %s", r.script, err, out)
			}
			r.check(t)
			if repoState1979(t, f.work) != record {
				t.Fatalf("instrument: %q changed the work folder's repository", r.script)
			}
		})
	}
}

// TestGitGuard_1979_NewTargets_LandingInTheWorkFolderRefused: a new folder made
// directly in the work folder lands in the work folder's own repository, so the
// script is refused from the project folder. The real run makes the folder there.
func TestGitGuard_1979_NewTargets_LandingInTheWorkFolderRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	git1979(t, f.project, "branch", "b")
	script := "git worktree add ../wt b && git -C ../wt commit --allow-empty -m x"
	if got, want := landingRepo1979(t, f.project, "../wt"), repoAt1979(f.work); got != want || want == "" {
		t.Fatalf("instrument: ../wt would land in %q, want the work folder's repository %q", got, want)
	}
	f.wantRefused(t, []commandForm1979{{"from_project", []string{"sh", "-c", script}, f.project}})

	if out, err := runScript1979(f.project, script); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
	}
	exists1979(t, filepath.Join(f.work, "wt", ".git"))
}

// TestGitGuard_1979_NewTargets_AddRefusedExistingFolderAllowed: adding a
// worktree directly in the work folder is refused from a project folder, also
// as its own call. Once such a worktree exists, git there finds the project's
// repository, and a commit in it is allowed.
func TestGitGuard_1979_NewTargets_AddRefusedExistingFolderAllowed(t *testing.T) {
	f := newSettingFixture1979(t)
	git1979(t, f.project, "branch", "b")
	record, start := repoState1979(t, f.work), rev1979(t, f.project, "b")

	add := "git worktree add ../wt b"
	f.wantRefused(t, []commandForm1979{{"add_from_project", []string{"sh", "-c", add}, f.project}})
	// Made here without the guard, so the next call can be asked about a folder
	// that exists.
	if out, err := runScript1979(f.project, add); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", add, err, out)
	}
	wt := filepath.Join(f.work, "wt")
	if got, want := repoAt1979(wt), repoAt1979(f.project); got != want || want == "" {
		t.Fatalf("instrument: %q is in %q, want the project's repository %q", wt, got, want)
	}

	commit := "git -C ../wt commit --allow-empty -m x"
	f.wantAllowed(t, []commandForm1979{{"commit_from_project", []string{"sh", "-c", commit}, f.project}})
	if out, err := runScript1979(f.project, commit); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", commit, err, out)
	}
	if rev1979(t, f.project, "b") == start {
		t.Errorf("instrument: branch b did not move")
	}
	if repoState1979(t, f.work) != record {
		t.Fatalf("instrument: the two calls changed the work folder's repository")
	}
}

// TestGitGuard_1979_NewTargets_ExistingFolderWithoutGitRefused: an existing
// folder beside the project with no .git of its own is part of the work folder's
// repository, so a commit in it is refused from the project folder. The real run
// shows that the commit changes the work folder's repository.
func TestGitGuard_1979_NewTargets_ExistingFolderWithoutGitRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	wt := filepath.Join(f.work, "wt")
	if err := os.Mkdir(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := repoAt1979(wt), repoAt1979(f.work); got != want || want == "" {
		t.Fatalf("instrument: %q is in %q, want the work folder's repository %q", wt, got, want)
	}

	commit := "git -C ../wt commit --allow-empty -m x"
	f.wantRefused(t, []commandForm1979{
		{"script_from_project", []string{"sh", "-c", commit}, f.project},
		{"argument_list_from_project", []string{"git", "-C", "../wt", "commit", "--allow-empty", "-m", "x"}, f.project},
		{"cd_then_commit_from_project", []string{"sh", "-c", "cd ../wt && git commit --allow-empty -m x"}, f.project},
	})

	record := repoState1979(t, f.work)
	if out, err := runScript1979(f.project, commit); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", commit, err, out)
	}
	if repoState1979(t, f.work) == record {
		t.Fatalf("instrument: %q did not change the work folder's repository", commit)
	}
}

// TestGitGuard_1979_NewTargets_InAnotherProjectAllowed: a new folder inside
// another project of the work folder lands in that project.
func TestGitGuard_1979_NewTargets_InAnotherProjectAllowed(t *testing.T) {
	f := newSettingFixture1979(t)
	second := filepath.Join(f.work, "second-project")
	git1979Repo(t, second)
	script := "mkdir ../second-project/docs && git -C ../second-project/docs commit --allow-empty -m x"
	if got, want := landingRepo1979(t, f.project, "../second-project/docs"), repoAt1979(second); got != want || want == "" {
		t.Fatalf("instrument: the folder would land in %q, want the other project's repository %q", got, want)
	}
	f.wantAllowed(t, []commandForm1979{{"from_project", []string{"sh", "-c", script}, f.project}})

	record, start := repoState1979(t, f.work), rev1979(t, second, "HEAD")
	if out, err := runScript1979(f.project, script); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
	}
	if rev1979(t, second, "HEAD") == start {
		t.Errorf("instrument: no commit in the other project")
	}
	if repoState1979(t, f.work) != record {
		t.Fatalf("instrument: %q changed the work folder's repository", script)
	}
}

// TestGitGuard_1979_NewTargets_ScriptWithLnRefused: a script that runs ln and
// names a folder that does not exist yet is refused, also when that folder would
// land in the project.
func TestGitGuard_1979_NewTargets_ScriptWithLnRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	script := "ln -s probe.txt probe.link && git init -q sub2 && git -C sub2 commit --allow-empty -m x"
	if got, want := landingRepo1979(t, f.project, "sub2"), repoAt1979(f.project); got != want || want == "" {
		t.Fatalf("instrument: sub2 would land in %q, want the project's repository %q", got, want)
	}
	f.wantRefused(t, []commandForm1979{{"from_project", []string{"sh", "-c", script}, f.project}})

	if out, err := runScript1979(f.project, script); err != nil {
		t.Fatalf("instrument: %q failed: %v: %s", script, err, out)
	}
	rev1979(t, filepath.Join(f.project, "sub2"), "HEAD")
}

// TestGitGuard_1979_NewTargets_FromWorkFolderRefused: the same kind of script
// started in the work folder stays refused; the real run writes inside the work
// folder, and the worktree and tar scripts change its repository.
func TestGitGuard_1979_NewTargets_FromWorkFolderRefused(t *testing.T) {
	type row struct {
		script string
		check  func(t *testing.T)
	}
	// recordChanges requires the run to have changed the work folder's
	// repository.
	recordChanges := func(t *testing.T, f settingFixture1979) func(t *testing.T) {
		before := repoState1979(t, f.work)
		return func(t *testing.T) {
			if repoState1979(t, f.work) == before {
				t.Errorf("instrument: the work folder's repository did not change")
			}
		}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, f settingFixture1979) row
	}{
		{"init_then_C", func(_ *testing.T, f settingFixture1979) row {
			return row{"git init -q sub2 && git -C sub2 commit --allow-empty -m x", func(t *testing.T) {
				exists1979(t, filepath.Join(f.work, "sub2", ".git"))
			}}
		}},
		{"clone_then_C", func(t *testing.T, f settingFixture1979) row {
			return row{"git clone " + sourceRepo1979(t, f) + " new && git -C new checkout b", func(t *testing.T) {
				exists1979(t, filepath.Join(f.work, "new", ".git"))
			}}
		}},
		{"worktree_add_then_C", func(t *testing.T, f settingFixture1979) row {
			git1979(t, f.work, "branch", "b")
			return row{"git worktree add ../wt b && git -C ../wt commit --allow-empty -m x", recordChanges(t, f)}
		}},
		{"tar_into_a_new_folder_then_commit", func(t *testing.T, f settingFixture1979) row {
			script := "mkdir out && tar -xf " + tarArchive1979(t, f) + " -C out && git commit --allow-empty -m x"
			return row{script, recordChanges(t, f)}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			r := c.setup(t, f)
			f.wantRefused(t, []commandForm1979{{"from_work", []string{"sh", "-c", r.script}, f.work}})

			if out, err := runScript1979(f.work, r.script); err != nil {
				t.Fatalf("instrument: %q failed: %v: %s", r.script, err, out)
			}
			r.check(t)
		})
	}
}

// TestGitGuard_1979_NewTarget_ArgumentListRefused: a plain argument list whose
// -C folder does not exist is refused.
func TestGitGuard_1979_NewTarget_ArgumentListRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	if _, err := os.Lstat(filepath.Join(f.project, "sub2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("instrument: sub2 must not exist: %v", err)
	}
	f.wantRefused(t, []commandForm1979{
		{"from_project", []string{"git", "-C", "sub2", "commit", "--allow-empty", "-m", "x"}, f.project},
	})
}
