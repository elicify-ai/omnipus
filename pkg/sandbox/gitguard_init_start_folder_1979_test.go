package sandbox_test

// Issue #1979: "git init" without a folder argument makes the repository in the
// folder git runs in (git-init(1)): the shell's start folder, moved by -C. From
// a work folder it follows the same rule as "git init <folder>"
// (delegation-isolated-workspace-spec, FR-020): allowed for a new or empty folder
// inside the work folder, refused for every other folder, the work folder itself
// included.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// initFolderRow1979 is one script with the folder the shell starts in.
type initFolderRow1979 struct {
	name   string
	start  string
	script string
}

// inspectFrom runs script as the agent's shell does, started in start.
func (s workdirShell1979) inspectFrom(start, script string) sandbox.ExecDecision {
	return s.guard.InspectExec([]string{"sh", "-c", script}, start)
}

func TestGitGuard_1979_InitInTheFolderGitRunsIn_EmptyFolderAllowed(t *testing.T) {
	s := newWorkdirShell1979(t)
	empty := filepath.Join(s.work, "empty-folder")
	withFiles := filepath.Join(s.work, "has-files")
	for _, row := range []initFolderRow1979{
		{"moved_by_C_with_a_branch_name", s.work, "git -C empty-folder init -b main"},
		{"moved_by_C", s.work, "git -C empty-folder init"},
		{"moved_by_C_with_an_absolute_path", s.work, "git -C " + filepath.ToSlash(empty) + " init"},
		{"started_in_the_folder_with_a_branch_name", empty, "git init -b main"},
		{"started_in_the_folder", empty, "git init"},
		{"moved_from_a_folder_with_files", withFiles, "git -C " + filepath.ToSlash(empty) + " init"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if d := s.inspectFrom(row.start, row.script); !d.Allowed {
				t.Errorf("script %q from %s must be allowed; refused: %s (%s)",
					row.script, row.start, d.Reason, d.PolicyRule)
			}
		})
	}
}

func TestGitGuard_1979_InitInTheFolderGitRunsIn_OtherFoldersRefused(t *testing.T) {
	s := newWorkdirShell1979(t)
	empty := filepath.Join(s.work, "empty-folder")
	withFiles := filepath.Join(s.work, "has-files")
	inGit := filepath.Join(s.work, ".git", "inner-empty")
	if err := os.MkdirAll(inGit, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, row := range []initFolderRow1979{
		{"work_folder_itself", s.work, "git init -b main"},
		{"work_folder_by_C_dot", s.work, "git -C . init -b main"},
		{"folder_with_files", s.work, "git -C has-files init -b main"},
		{"folder_with_only_a_dot_file", s.work, "git -C dot-only init"},
		{"started_in_a_folder_with_files", withFiles, "git init -b main"},
		{"moved_from_an_empty_folder_to_one_with_files", empty, "git -C " + filepath.ToSlash(withFiles) + " init"},
		{"empty_folder_with_separate_git_dir", s.work, "git -C empty-folder init --separate-git-dir=../sep-store"},
		{"empty_folder_with_template", s.work, "git -C empty-folder init --template=../tpl"},
		{"link_out_of_the_work_folder", s.work, "git -C link-out init"},
		{"empty_folder_inside_the_work_git_folder", s.work, "git -C .git/inner-empty init"},
		{"started_inside_the_work_git_folder", inGit, "git init"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if d := s.inspectFrom(row.start, row.script); d.Allowed {
				t.Errorf("script %q from %s must be refused; allowed (%s)", row.script, row.start, d.PolicyRule)
			}
		})
	}
}
