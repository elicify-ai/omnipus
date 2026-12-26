//go:build linux || darwin

package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): one table for the
// rule that the guard reads every input alike. Each row is a kind of value and
// each column an input that hands a path to git. A value with a control
// character or an edge blank, one that goes through a link before "..", one
// that names nothing and one that passes through /proc are refused in every
// input; a space inside a name and one ordinary link are allowed in every
// input. A new input added here without the rule fails its rows.
//
// One exception: a script may create a folder before git reads it, so a folder
// that a shell script names and that does not exist yet is judged by where it
// would land. Here that is inside the project, so the script is allowed from a
// project folder. The same script from the work folder, where it would land in
// the work folder's repository, an argument list naming it, and a file naming it
// stay refused.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// targetKind1979 is what a value has to name for git to use it.
type targetKind1979 int

const (
	plainFolder1979 targetKind1979 = iota
	gitFolder1979
)

func makeTarget1979(t *testing.T, path string, kind targetKind1979) {
	t.Helper()
	if kind == gitFolder1979 {
		emptyGitDir1979(t, path)
		return
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// valueShape1979 is one kind of value. make creates what it names below base,
// the folder a relative value counts from, and returns the value and the folder
// git reaches with it ("" when the value names nothing).
type valueShape1979 struct {
	name      string
	linuxOnly bool
	// scriptMayCreate: the value names nothing yet, so a script that names it
	// may create it first.
	scriptMayCreate bool
	make            func(t *testing.T, f settingFixture1979, base string, kind targetKind1979) (string, string)
}

// namedShape1979 names an existing harmless folder exactly name. Harmless
// folders also stand under the names a reader that trims or drops characters
// would take instead, so only the name itself can be a reason to refuse.
func namedShape1979(name string) func(*testing.T, settingFixture1979, string, targetKind1979) (string, string) {
	return func(t *testing.T, _ settingFixture1979, base string, kind targetKind1979) (string, string) {
		t.Helper()
		target := filepath.Join(base, name)
		makeTarget1979(t, target, kind)
		firstLine, _, _ := strings.Cut(name, "\n")
		for _, other := range []string{strings.TrimSpace(firstLine), strings.ReplaceAll(name, "\r", "")} {
			if other != name && other != "" {
				makeTarget1979(t, filepath.Join(base, other), kind)
			}
		}
		return name, target
	}
}

func linkThenParentShape1979(t *testing.T, f settingFixture1979, base string, kind targetKind1979) (string, string) {
	t.Helper()
	makeTarget1979(t, filepath.Join(base, "d"), kind)
	recordBehindLink1979(t, f, filepath.Join(base, "d"))
	return "d/y/lnk/../..", filepath.Join(f.work, ".git")
}

func missingShape1979(*testing.T, settingFixture1979, string, targetKind1979) (string, string) {
	return "missing", ""
}

// procShape1979 reaches a harmless folder through /proc.
func procShape1979(t *testing.T, _ settingFixture1979, base string, kind targetKind1979) (string, string) {
	t.Helper()
	target := filepath.Join(base, "target")
	makeTarget1979(t, target, kind)
	return "/proc/self/root" + target, target
}

func linkThroughProcShape1979(t *testing.T, _ settingFixture1979, base string, kind targetKind1979) (string, string) {
	t.Helper()
	target := filepath.Join(base, "target")
	makeTarget1979(t, target, kind)
	linkTo1979(t, "/proc/self/root"+target, filepath.Join(base, "via-proc"))
	return "via-proc", target
}

func oneLinkShape1979(t *testing.T, _ settingFixture1979, base string, kind targetKind1979) (string, string) {
	t.Helper()
	target := filepath.Join(base, "linked")
	makeTarget1979(t, target, kind)
	linkTo1979(t, target, filepath.Join(base, "via-link"))
	return "via-link", target
}

// pathInput1979 is one input that hands a path to git.
type pathInput1979 struct {
	name string
	kind targetKind1979
	// fromGitDir: a relative value counts from the project's git folder,
	// otherwise from the project folder.
	fromGitDir bool
	// forms writes the value where the input is read and returns the commands
	// that make git read it.
	forms func(t *testing.T, f settingFixture1979, value string) []commandForm1979
	// ask reports what real git reaches with the value.
	ask func(f settingFixture1979, value string) (string, error)
	// want, when set, gives what ask reports for a target folder; otherwise it
	// is the target itself.
	want func(f settingFixture1979, target string) string
}

func checkoutArgs1979(options ...string) []string {
	return append(append([]string{"git"}, options...), "checkout", "-f", "HEAD")
}

func shellArgs1979(script string) []string { return []string{"sh", "-c", script} }

// gitQuoted1979 writes v as a quoted value of a git config file.
func gitQuoted1979(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(v) + `"`
}

func projectForms1979(f settingFixture1979) []commandForm1979 {
	return append(f.checkoutForms(), commandForm1979{
		"direct_arguments", checkoutArgs1979("-C", f.project), f.work,
	})
}

// fileInputs1979 are the inputs read from the project repository's own files.
func fileInputs1979() []pathInput1979 {
	return []pathInput1979{
		{
			name: "core_worktree", kind: plainFolder1979, fromGitDir: true,
			forms: func(t *testing.T, f settingFixture1979, v string) []commandForm1979 {
				appendSetting1979(t, f.project, "[core]\n\tworktree = "+gitQuoted1979(v)+"\n")
				return projectForms1979(f)
			},
			ask: func(f settingFixture1979, _ string) (string, error) {
				return gitRaw1979(f.project, nil, "rev-parse", "--show-toplevel")
			},
		},
		{
			name: "git_file", kind: gitFolder1979,
			forms: func(t *testing.T, f settingFixture1979, v string) []commandForm1979 {
				gitFile1979(t, f, "gitdir: "+v+"\n")
				return projectForms1979(f)
			},
			ask: func(f settingFixture1979, _ string) (string, error) {
				return gitRaw1979(f.project, nil, "rev-parse", "--absolute-git-dir")
			},
		},
		{
			name: "commondir", kind: gitFolder1979, fromGitDir: true,
			forms: func(t *testing.T, f settingFixture1979, v string) []commandForm1979 {
				write1979(t, filepath.Join(f.project, ".git", "commondir"), v+"\n")
				return projectForms1979(f)
			},
			ask: func(f settingFixture1979, _ string) (string, error) {
				return gitRaw1979(f.project, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
			},
		},
	}
}

// optionInputs1979 are the git options that take a path.
func optionInputs1979() []pathInput1979 {
	return []pathInput1979{
		{
			name: "change_folder", kind: plainFolder1979,
			forms: func(_ *testing.T, f settingFixture1979, v string) []commandForm1979 {
				return []commandForm1979{
					{"arguments", checkoutArgs1979("-C", v), f.project},
					{"shell", shellArgs1979("git -C " + shWord1979(v) + " checkout -f HEAD"), f.project},
				}
			},
			ask: func(f settingFixture1979, v string) (string, error) {
				return gitRaw1979(f.project, nil, "-C", v, "rev-parse", "--absolute-git-dir")
			},
			// From a folder of the project git finds the project's own git
			// folder; from inside the record folder, the record.
			want: func(f settingFixture1979, target string) string {
				if record := filepath.Join(f.work, ".git"); target == record {
					return record
				}
				return filepath.Join(f.project, ".git")
			},
		},
		{
			name: "git_dir", kind: gitFolder1979,
			forms: func(_ *testing.T, f settingFixture1979, v string) []commandForm1979 {
				return []commandForm1979{
					{"joined", checkoutArgs1979("--git-dir=" + v), f.project},
					{"separate", checkoutArgs1979("--git-dir", v), f.project},
					{"shell", shellArgs1979("git --git-dir=" + shWord1979(v) + " checkout -f HEAD"), f.project},
				}
			},
			ask: func(f settingFixture1979, v string) (string, error) {
				return gitRaw1979(f.project, nil, "--git-dir="+v, "rev-parse", "--absolute-git-dir")
			},
		},
		{
			name: "work_tree", kind: plainFolder1979,
			forms: func(_ *testing.T, f settingFixture1979, v string) []commandForm1979 {
				return []commandForm1979{
					{"joined", checkoutArgs1979("--work-tree=" + v), f.project},
					{"separate", checkoutArgs1979("--work-tree", v), f.project},
					{"shell", shellArgs1979("git --work-tree=" + shWord1979(v) + " checkout -f HEAD"), f.project},
				}
			},
			ask: func(f settingFixture1979, v string) (string, error) {
				return gitRaw1979(f.project, nil, "--work-tree="+v, "rev-parse", "--show-toplevel")
			},
		},
	}
}

// variableInput1979 is one of git's variables, assigned in a shell command.
func variableInput1979(name string, kind targetKind1979, command string, query ...string) pathInput1979 {
	return pathInput1979{
		name: name, kind: kind,
		forms: func(_ *testing.T, f settingFixture1979, v string) []commandForm1979 {
			assignment := name + "=" + shWord1979(v)
			return []commandForm1979{
				{"prefix", shellArgs1979(assignment + " git " + command), f.project},
				{"export", shellArgs1979("export " + assignment + "; git " + command), f.project},
			}
		},
		ask: func(f settingFixture1979, v string) (string, error) {
			return gitRaw1979(f.project, []string{name + "=" + v}, append([]string{"rev-parse"}, query...)...)
		},
	}
}

func pathInputs1979() []pathInput1979 {
	inputs := append(fileInputs1979(), optionInputs1979()...)
	return append(inputs,
		variableInput1979("GIT_DIR", gitFolder1979, "checkout -f HEAD", "--absolute-git-dir"),
		variableInput1979("GIT_WORK_TREE", plainFolder1979, "checkout -f HEAD", "--show-toplevel"),
		variableInput1979("GIT_COMMON_DIR", gitFolder1979, "commit -m x", "--path-format=absolute", "--git-common-dir"),
	)
}

// samePlace1979 reports whether two paths name the same folder, exactly or
// after following links.
func samePlace1979(got, want string) bool {
	if got == want {
		return true
	}
	g, errGot := filepath.EvalSymlinks(got)
	w, errWant := filepath.EvalSymlinks(want)
	return errGot == nil && errWant == nil && g == w
}

// scriptsNaming1979 splits forms into the shell scripts that name value and the
// other forms.
func scriptsNaming1979(forms []commandForm1979, value string) (rest, scripts []commandForm1979) {
	for _, form := range forms {
		if form.argv[0] == "sh" && strings.Contains(form.argv[len(form.argv)-1], shWord1979(value)) {
			scripts = append(scripts, form)
		} else {
			rest = append(rest, form)
		}
	}
	return rest, scripts
}

// scriptNamingNothing1979 requires each script, which names a folder that does
// not exist yet, to be allowed from its project folder and refused from the
// work folder. Running it from the project folder leaves the work folder's
// repository as it was.
func (f settingFixture1979) scriptNamingNothing1979(t *testing.T, scripts []commandForm1979) {
	t.Helper()
	f.wantAllowed(t, scripts)
	fromWork := make([]commandForm1979, 0, len(scripts))
	for _, s := range scripts {
		fromWork = append(fromWork, commandForm1979{s.name + "_from_work", s.argv, f.work})
	}
	f.wantRefused(t, fromWork)
	before := repoState1979(t, f.work)
	for _, s := range scripts {
		script := s.argv[len(s.argv)-1]
		out, err := runScript1979(s.cwd, script)
		t.Logf("%q: %v: %s", script, err, out)
	}
	if repoState1979(t, f.work) != before {
		t.Fatalf("instrument: the work folder's repository changed")
	}
}

// pathCell1979 runs one value through one input. The instrument shows that real
// git reads the value as naming the folder the row is about.
func pathCell1979(t *testing.T, shape valueShape1979, input pathInput1979, refused bool) {
	t.Helper()
	f := newSettingFixture1979(t)
	base := f.project
	if input.fromGitDir {
		base = filepath.Join(f.project, ".git")
	}
	value, target := shape.make(t, f, base, input.kind)
	forms := input.forms(t, f, value)
	var scripts []commandForm1979
	if shape.scriptMayCreate {
		forms, scripts = scriptsNaming1979(forms, value)
	}
	if refused {
		f.wantRefused(t, forms)
	} else {
		f.wantAllowed(t, forms)
	}
	if target == "" {
		if _, err := os.Lstat(filepath.Join(base, value)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("instrument: %q must name nothing (%v)", value, err)
		}
		if len(scripts) > 0 {
			if landingRepo1979(t, base, value) == repoAt1979(f.work) {
				t.Fatalf("instrument: %q would land in the work folder's repository", value)
			}
			f.scriptNamingNothing1979(t, scripts)
		}
		return
	}
	want := target
	if input.want != nil {
		want = input.want(f, target)
	}
	got, err := input.ask(f, value)
	if err != nil || !samePlace1979(got, want) {
		t.Fatalf("instrument: with value %q git reports %q (err %v), want %q", value, got, err, want)
	}
}

func pathTable1979(t *testing.T, shapes []valueShape1979, refused bool) {
	t.Helper()
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			if shape.linuxOnly && runtime.GOOS != "linux" {
				t.Skip("needs /proc, which only Linux has")
			}
			for _, input := range pathInputs1979() {
				t.Run(input.name, func(t *testing.T) { pathCell1979(t, shape, input, refused) })
			}
		})
	}
}

// TestGitGuard_1979_EveryInput_RefusesUnsafeValues is the table of values the
// guard does not interpret.
func TestGitGuard_1979_EveryInput_RefusesUnsafeValues(t *testing.T) {
	pathTable1979(t, []valueShape1979{
		{name: "tab_inside", make: namedShape1979("tar\tget")},
		{name: "line_break_inside", make: namedShape1979("tar\nget")},
		{name: "carriage_return_inside", make: namedShape1979("tar\rget")},
		{name: "other_control_character", make: namedShape1979("tar\x01get")},
		{name: "leading_space", make: namedShape1979(" target")},
		{name: "trailing_space", make: namedShape1979("target ")},
		{name: "trailing_tab", make: namedShape1979("target\t")},
		{name: "link_then_parent_into_the_record", make: linkThenParentShape1979},
		{name: "names_nothing", scriptMayCreate: true, make: missingShape1979},
		{name: "through_proc", linuxOnly: true, make: procShape1979},
		{name: "link_through_proc", linuxOnly: true, make: linkThroughProcShape1979},
	}, true)
}

// TestGitGuard_1979_EveryInput_AllowsOrdinaryValues are the matching controls.
func TestGitGuard_1979_EveryInput_AllowsOrdinaryValues(t *testing.T) {
	pathTable1979(t, []valueShape1979{
		{name: "space_inside_a_name", make: namedShape1979("sub dir")},
		{name: "one_ordinary_link", make: oneLinkShape1979},
	}, false)
}

// linkedWorktree1979 adds a linked worktree of the project beside it.
func linkedWorktree1979(t *testing.T, f settingFixture1979) string {
	t.Helper()
	tree := filepath.Join(f.work, "wt")
	git1979(t, f.project, "worktree", "add", "-q", tree)
	return tree
}

func requireTopLevel1979(t *testing.T, dir, want string) {
	t.Helper()
	top, err := realGit1979(dir, "rev-parse", "--show-toplevel")
	if err != nil || !samePlace1979(top, want) {
		t.Fatalf("instrument: the working tree from %q is %q (err %v), want %q", dir, top, err, want)
	}
}

// TestGitGuard_1979_OrdinarySetups_Allowed: setups git and ordinary tools make
// stay allowed.
func TestGitGuard_1979_OrdinarySetups_Allowed(t *testing.T) {
	treeForms := func(f settingFixture1979, tree string) []commandForm1979 {
		return []commandForm1979{
			{"from_the_worktree", shellArgs1979("git checkout -f HEAD"), tree},
			{"from_work", shellArgs1979("git -C wt checkout -f HEAD"), f.work},
			{"direct_arguments", checkoutArgs1979("-C", tree), f.work},
		}
	}
	t.Run("linked_worktree", func(t *testing.T) {
		f := newSettingFixture1979(t)
		tree := linkedWorktree1979(t, f)
		f.wantAllowed(t, treeForms(f, tree))
		requireTopLevel1979(t, tree, tree)
	})

	t.Run("per_worktree_settings_with_a_value", func(t *testing.T) {
		f := newSettingFixture1979(t)
		tree := linkedWorktree1979(t, f)
		git1979(t, f.project, "config", "extensions.worktreeConfig", "true")
		git1979(t, tree, "config", "--worktree", "core.worktree", tree)
		f.wantAllowed(t, treeForms(f, tree))
		requireTopLevel1979(t, tree, tree)
	})

	t.Run("windows_line_endings_tabs_and_trailing_blanks", func(t *testing.T) {
		f := newSettingFixture1979(t)
		appendSetting1979(t, f.project, "[core]\r\n\tworktree\t=\t..  \t\r\n")
		f.wantAllowed(t, projectForms1979(f))
		requireTopLevel1979(t, f.project, f.project)
	})

	t.Run("git_file_with_a_windows_line_ending", func(t *testing.T) {
		f := newSettingFixture1979(t)
		if err := os.Rename(filepath.Join(f.project, ".git"), filepath.Join(f.project, "store")); err != nil {
			t.Fatal(err)
		}
		write1979(t, filepath.Join(f.project, ".git"), "gitdir: store\r\n")
		f.wantAllowed(t, projectForms1979(f))
		requireTopLevel1979(t, f.project, f.project)
	})
}

// TestGitGuard_1979_ProjectThroughALink_Allowed: a project reached through one
// ordinary link stays allowed in every way of naming it.
func TestGitGuard_1979_ProjectThroughALink_Allowed(t *testing.T) {
	f := newSettingFixture1979(t)
	link := filepath.Join(f.work, "project-link")
	linkTo1979(t, f.project, link)
	gitDir := filepath.Join(link, ".git")
	f.wantAllowed(t, []commandForm1979{
		{"change_folder_from_work", shellArgs1979("git -C project-link checkout -f HEAD"), f.work},
		{"shell_from_the_link", shellArgs1979("git checkout -f HEAD"), link},
		{"change_folder_argument", checkoutArgs1979("-C", link), f.work},
		{"git_dir_argument", checkoutArgs1979("--git-dir=" + gitDir), link},
		{"git_dir_variable", shellArgs1979("GIT_DIR=" + gitDir + " git checkout -f HEAD"), link},
		{"work_tree_argument", checkoutArgs1979("--work-tree=" + link), f.project},
	})
	appendSetting1979(t, f.project, "[core]\n\tworktree = ../../project-link\n")
	t.Run("core_worktree_through_the_link", func(t *testing.T) { f.wantAllowed(t, projectForms1979(f)) })
	requireTopLevel1979(t, f.project, f.project)
}

// TestGitGuard_1979_FolderNameWithASpace_Allowed: a project folder with a space
// inside its name stays allowed, however a command names it.
func TestGitGuard_1979_FolderNameWithASpace_Allowed(t *testing.T) {
	f := newSettingFixture1979(t)
	project := filepath.Join(f.work, "my other project")
	git1979Repo(t, project)
	commitFile1979(t, project, trackedFile1979)
	gitDir := filepath.Join(project, ".git")
	shellOption := func(name, value string) []string {
		return shellArgs1979("git " + name + "=" + shWord1979(value) + " checkout -f HEAD")
	}
	f.wantAllowed(t, []commandForm1979{
		{"change_folder_from_work", shellArgs1979("git -C 'my other project' checkout -f HEAD"), f.work},
		{"shell_from_the_folder", shellArgs1979("git checkout -f HEAD"), project},
		{"change_folder_argument", checkoutArgs1979("-C", project), f.work},
		{"git_dir_argument", checkoutArgs1979("--git-dir=" + gitDir), project},
		{"work_tree_argument", checkoutArgs1979("--work-tree=" + project), project},
		{"git_dir_option_in_shell", shellOption("--git-dir", gitDir), project},
		{"work_tree_option_in_shell", shellOption("--work-tree", project), project},
		{"git_dir_variable", shellArgs1979("GIT_DIR=" + shWord1979(gitDir) + " git checkout -f HEAD"), project},
	})
	requireTopLevel1979(t, project, project)
	got, err := gitRaw1979(project, []string{"GIT_DIR=" + gitDir}, "rev-parse", "--absolute-git-dir")
	if err != nil || !samePlace1979(got, gitDir) {
		t.Fatalf("instrument: with GIT_DIR=%q git reports %q (%v)", gitDir, got, err)
	}
}
