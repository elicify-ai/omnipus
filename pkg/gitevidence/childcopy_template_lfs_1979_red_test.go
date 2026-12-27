//go:build !windows

package gitevidence

// Spec delegation-isolated-workspace-spec.md FR-008 and test row 43 (#1979):
// the copy is made from the empty template, so no hook from the person's
// template folder or init.templateDir lands in its .git; and Git LFS filters
// stay off in every Omnipus git call, so LFS-tracked files stay pointer
// files in the copy.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ccPersonGit runs git as the person would, reading their settings, and
// without the variable named in unset. It returns git's combined output.
func ccPersonGit(t *testing.T, unset string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_CONFIG_GLOBAL=") && !strings.HasPrefix(kv, unset+"=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// ccPersonHome gives the test a home folder of its own and returns it.
func ccPersonHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	return home
}

func TestCopyCreatedWithEmptyTemplate(t *testing.T) {
	dir, c0 := ccRepo(t)
	home := ccPersonHome(t)
	template := filepath.Join(home, "template")
	writeFile(t, template, filepath.Join("hooks", "post-checkout"), "#!/bin/sh\nexit 0\n")
	writeFile(t, template, filepath.Join("hooks", "pre-commit"), "#!/bin/sh\nexit 0\n")
	writeFile(t, home, ".gitconfig", "[init]\n\ttemplateDir = "+template+"\n")
	t.Setenv("GIT_TEMPLATE_DIR", template)

	// The instrument: a plain git init takes the hooks from each setting.
	for i, unset := range []string{"GIT_NOTHING", "GIT_TEMPLATE_DIR"} {
		control := filepath.Join(t.TempDir(), fmt.Sprintf("control-%d", i))
		ccPersonGit(t, unset, "init", "-q", control)
		if _, err := os.Lstat(filepath.Join(control, ".git", "hooks", "pre-commit")); err != nil {
			t.Fatalf("setup: a plain git init (without %s) took no hook from the person's template: %v", unset, err)
		}
	}

	copyDir, _ := ccCopy(t, dir, c0, "s-template")
	hooks, err := os.ReadDir(filepath.Join(copyDir, ".git", "hooks"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read the copy's hooks: %v", err)
	}
	for _, h := range hooks {
		t.Errorf("the copy's .git/hooks holds %s; want nothing from any template", h.Name())
	}
}

func TestCopyKeepsLargeFilePointers(t *testing.T) {
	const pointer = "version https://git-lfs.github.com/spec/v1\n" +
		"oid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 12345\n"
	dir, _ := ccRepo(t)
	writeFile(t, dir, ".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	writeFile(t, dir, "data.bin", pointer)
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "a large file as a pointer")
	base := ccGit(t, dir, "rev-parse", "HEAD")

	// The person's own LFS filters, in their settings and in the project's.
	// Either one running would replace the pointer and leave a marker.
	home := ccPersonHome(t)
	marker := filepath.Join(home, "filter-ran")
	filter := filepath.Join(home, "lfs-filter.sh")
	if err := os.WriteFile(filter, []byte("#!/bin/sh\necho ran >> '"+marker+"'\ncat >/dev/null\necho real large content\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	section := "[filter \"lfs\"]\n\tsmudge = " + filter + "\n\tclean = " + filter + "\n\trequired = true\n"
	writeFile(t, home, ".gitconfig", section)
	projectConfig := filepath.Join(dir, ".git", "config")
	raw, err := os.ReadFile(projectConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(projectConfig, append(raw, []byte(section)...), 0o600); err != nil {
		t.Fatal(err)
	}
	// The test's own git calls from here skip the machine's system settings:
	// a machine-wide Git LFS install sets filter.lfs.process, which git would
	// use instead of the filters above, and it tries to download the file.
	// The copy's git gets a closed environment without GIT_* variables
	// (childenv), so this does not reach the product.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	copyDir, branch := ccCopy(t, dir, base, "s-lfs")
	assertPointer := func(when string) {
		got, readErr := os.ReadFile(filepath.Join(copyDir, "data.bin"))
		if readErr != nil {
			t.Fatalf("%s: %v", when, readErr)
		}
		if string(got) != pointer {
			t.Errorf("%s: data.bin = %q, want the pointer file", when, got)
		}
		if _, statErr := os.Lstat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("%s: an LFS filter ran (marker stat %v)", when, statErr)
		}
	}
	assertPointer("after the copy is made")

	changed, err := CheckChildCopy(context.Background(), dir, copyDir, branch, base)
	if err != nil || changed {
		t.Errorf("CheckChildCopy(untouched copy) = %v, %v; want unchanged", changed, err)
	}
	if err := FetchChildCopy(context.Background(), dir, copyDir, branch); err != nil {
		t.Errorf("FetchChildCopy: %v", err)
	}
	assertPointer("after the check and the hand-over")
	// Control: the filter is real; a plain git in the project does run it.
	if out := ccPersonGit(t, "GIT_NOTHING", "-C", dir, "cat-file", "--filters", "HEAD:data.bin"); out != "real large content\n" {
		t.Fatalf("setup: a plain git never ran the filter (%q), so these rows prove nothing", out)
	}
}
