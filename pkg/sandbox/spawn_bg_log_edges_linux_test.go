//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type previewSpawnResult struct {
	cmd *exec.Cmd
	log *BackgroundLog
	err error
}

// spawnPreviewWithLog calls the background spawn helper that returns the
// child's log, passing its root folder when the helper has that argument.
func spawnPreviewWithLog(parts []string, workspaceDir, logRoot string, env []string, port int32, limits Limits) (*exec.Cmd, *BackgroundLog, error) {
	fn := reflect.ValueOf(SpawnBackgroundChildWithLog)
	args := []reflect.Value{reflect.ValueOf(parts), reflect.ValueOf(workspaceDir)}
	switch fn.Type().NumIn() {
	case 5:
	case 6:
		args = append(args, reflect.ValueOf(logRoot))
	default:
		return nil, nil, fmt.Errorf("unexpected background spawn helper with %d inputs", fn.Type().NumIn())
	}
	args = append(args, reflect.ValueOf(env), reflect.ValueOf(port), reflect.ValueOf(limits))
	out := fn.Call(args)
	cmd, ok := out[0].Interface().(*exec.Cmd)
	if !ok {
		return nil, nil, fmt.Errorf("background spawn returned an unexpected command type %s", out[0].Type())
	}
	log, ok := out[1].Interface().(*BackgroundLog)
	if !ok {
		return nil, nil, fmt.Errorf("background spawn returned an unexpected log type %s", out[1].Type())
	}
	if value := out[2].Interface(); value != nil {
		err, ok := value.(error)
		if !ok {
			return nil, nil, fmt.Errorf("background spawn returned an unexpected error type %T", value)
		}
		return cmd, log, err
	}
	return cmd, log, nil
}

func startPreviewSpawnWithTimeout(t *testing.T, parts []string, workspaceDir, logRoot string, bound time.Duration) previewSpawnResult {
	t.Helper()
	done := make(chan previewSpawnResult, 1)
	go func() {
		cmd, log, err := spawnPreviewWithLog(parts, workspaceDir, logRoot, nil, 0, Limits{})
		done <- previewSpawnResult{cmd: cmd, log: log, err: err}
	}()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case res := <-done:
		return res
	case <-timer.C:
		t.Fatalf("background spawn did not return within %s", bound)
		return previewSpawnResult{}
	}
}

func finishPreviewSpawn(t *testing.T, cmd *exec.Cmd, bound time.Duration) {
	t.Helper()
	if cmd == nil || cmd.Process == nil {
		t.Fatal("background spawn returned no child process")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case err := <-done:
		require.NoError(t, err, "the preview program must end successfully")
	case <-timer.C:
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("stop preview fixture after deadline: %v", err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Logf("preview fixture exit after deadline: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("preview fixture was not collected after the stop")
		}
		t.Fatal("the preview program did not end within the bound")
	}
}

func TestPreviewChildLog_ServedFolderReplacedByLinkBetweenStarts(t *testing.T) {
	root := t.TempDir()
	section := filepath.Join(root, "section")
	site := filepath.Join(section, "site")
	require.NoError(t, os.MkdirAll(site, 0o700))

	first := startPreviewSpawnWithTimeout(t,
		[]string{"sh", "-c", "printf 'first start output\\n'"}, site, root, 3*time.Second)
	require.NoError(t, first.err)
	finishPreviewSpawn(t, first.cmd, 3*time.Second)
	first.log.Close()
	firstLog, err := os.ReadFile(filepath.Join(site, backgroundLogName))
	require.NoError(t, err)
	require.Contains(t, string(firstLog), "first start output")

	require.NoError(t, os.Rename(section, filepath.Join(root, "section-before-link")))
	other := t.TempDir()
	otherSite := filepath.Join(other, "site")
	require.NoError(t, os.Mkdir(otherSite, 0o700))
	const otherLog = "existing log in the linked folder\n"
	require.NoError(t, os.WriteFile(filepath.Join(otherSite, backgroundLogName), []byte(otherLog), 0o600))
	require.NoError(t, os.Symlink(other, section))

	second := startPreviewSpawnWithTimeout(t,
		[]string{"sh", "-c", "printf 'second start output\\n'; printf 'program ran\\n' > program.ran"},
		site, root, 3*time.Second)
	require.NoError(t, second.err)
	finishPreviewSpawn(t, second.cmd, 3*time.Second)
	second.log.Close()
	contents, err := os.ReadFile(filepath.Join(otherSite, backgroundLogName))
	require.NoError(t, err)
	require.Equal(t, otherLog, string(contents), "the linked folder's existing log must be unchanged")
	require.NotContains(t, string(contents), "second start output")
	ran, err := os.ReadFile(filepath.Join(otherSite, "program.ran"))
	require.NoError(t, err)
	require.Equal(t, "program ran\n", string(ran), "the second program must start")
}

// The log is an ordinary file in the served folder. When the root folder is
// empty or does not contain the served folder, no log file is created, and
// the program still starts.
func TestPreviewChildLog_LogStaysBelowTheRootFolder(t *testing.T) {
	t.Run("linked_folder_on_the_way", func(t *testing.T) {
		root := t.TempDir()
		other := t.TempDir()
		otherSite := filepath.Join(other, "site")
		require.NoError(t, os.MkdirAll(otherSite, 0o700))
		require.NoError(t, os.Symlink(other, filepath.Join(root, "section")))
		workspaceDir := filepath.Join(root, "section", "site")

		res := startPreviewSpawnWithTimeout(t,
			[]string{"sh", "-c", "printf 'linked output\\n'; printf 'program ran\\n' > program.ran"},
			workspaceDir, root, 3*time.Second)
		require.NoError(t, res.err)
		finishPreviewSpawn(t, res.cmd, 3*time.Second)
		res.log.Close()
		_, err := os.Lstat(filepath.Join(otherSite, backgroundLogName))
		require.ErrorIs(t, err, os.ErrNotExist, "the link target must not receive the log")
		ran, err := os.ReadFile(filepath.Join(otherSite, "program.ran"))
		require.NoError(t, err)
		require.Equal(t, "program ran\n", string(ran), "the program must still start")
	})

	t.Run("empty_root", func(t *testing.T) {
		workspaceDir := filepath.Join(t.TempDir(), "site")
		require.NoError(t, os.MkdirAll(workspaceDir, 0o700))
		res := startPreviewSpawnWithTimeout(t,
			[]string{"sh", "-c", "printf 'program ran\\n' > program.ran"},
			workspaceDir, "", 3*time.Second)
		require.NoError(t, res.err)
		finishPreviewSpawn(t, res.cmd, 3*time.Second)
		res.log.Close()
		_, err := os.Lstat(filepath.Join(workspaceDir, backgroundLogName))
		require.ErrorIs(t, err, os.ErrNotExist, "an empty root must create no log file")
		ran, err := os.ReadFile(filepath.Join(workspaceDir, "program.ran"))
		require.NoError(t, err)
		require.Equal(t, "program ran\n", string(ran), "the program must still start")
	})

	t.Run("root_does_not_contain_folder", func(t *testing.T) {
		root := t.TempDir()
		workspaceDir := filepath.Join(t.TempDir(), "site")
		require.NoError(t, os.MkdirAll(workspaceDir, 0o700))
		res := startPreviewSpawnWithTimeout(t,
			[]string{"sh", "-c", "printf 'program ran\\n' > program.ran"},
			workspaceDir, root, 3*time.Second)
		require.NoError(t, res.err)
		finishPreviewSpawn(t, res.cmd, 3*time.Second)
		res.log.Close()
		_, err := os.Lstat(filepath.Join(workspaceDir, backgroundLogName))
		require.ErrorIs(t, err, os.ErrNotExist, "a folder outside the root must receive no log")
		_, err = os.Lstat(filepath.Join(root, backgroundLogName))
		require.ErrorIs(t, err, os.ErrNotExist, "the root itself must receive no log")
		ran, err := os.ReadFile(filepath.Join(workspaceDir, "program.ran"))
		require.NoError(t, err)
		require.Equal(t, "program ran\n", string(ran), "the program must still start")
	})
}
