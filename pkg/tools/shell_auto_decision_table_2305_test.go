//go:build linux

package tools

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Everyday commands no longer need a card. Known refusals are still refusals.
// This table only checks before-start decisions; it does not run the commands.
func TestShellDecisionTable_AutoNeverAsks(t *testing.T) {
	shellAutoRunModes2305(t, []string{"unlocked", "locked"}, func(t *testing.T, locked bool) {
		w := shellAutoWorld2305(t, locked)
		project := filepath.Join(w.work, "project")
		gitCdRepo2305(t, project)
		gitCdRun2305(t, project, "commit", "-qm", "initial")
		mountedProject := filepath.Join(w.host, "project")
		gitCdRepo2305(t, mountedProject)
		gitCdRun2305(t, mountedProject, "commit", "-qm", "initial")
		require.NoError(t, sandbox.ProtectRepoWorkdir(w.work))
		t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(w.work) })
		outside := filepath.Join(t.TempDir(), "existing.txt")
		shellAutoWrite2305(t, outside, "before")
		commands := shellAutoEverydayCommands2305(outside)
		require.Len(t, commands, 41, "all everyday command forms must be represented")
		for idx, row := range commands {
			t.Run(fmt.Sprintf("%02d", idx+1), func(t *testing.T) {
				cwd := w.work
				if row.connected {
					cwd = mountedProject
				}
				before := w.requester.callCount()
				ctx := withShellRunCWD(w.ctx, cwd)
				perm, refusal := w.tool.enforceShellPermissionMode(ctx, row.command)
				require.Equal(t, before, w.requester.callCount(), "no card for %q", row.command)
				if row.refused {
					require.NotNil(t, refusal, "must refuse %q before a child starts", row.command)
					if row.outsideWrite {
						shellAutoStopped2305(t, refusal, outsideWriteRefusal2305)
						require.Equal(t, outsideWriteRefusal2305, refusal.ForLLM)
					} else {
						shellAutoStopped2305(t, refusal, "Command blocked")
					}
					return
				}
				require.Nil(t, refusal, "should allow %q", row.command)
				require.NotNil(t, perm)
				guard, _ := w.tool.guardCommandClassified(ctx, row.command, cwd, perm.grants())
				require.Empty(t, guard, "the final text guard should also allow %q", row.command)
			})
		}
	})
}

type shellAutoEverydayRow2305 struct {
	command      string
	refused      bool
	outsideWrite bool
	connected    bool
}

func shellAutoEverydayCommands2305(existingOutside string) []shellAutoEverydayRow2305 {
	return []shellAutoEverydayRow2305{
		{command: `ls -la`},
		{command: `cat README.md`},
		{command: `pwd && ls`},
		{command: `grep -rn TODO src`},
		{command: `cat log.txt | wc -l`},
		{command: `find . -name "*.md"`},
		{command: `sed -n '1,20p' notes.txt`},
		{command: `sort names.txt | uniq -c`},
		{command: `cat /etc/hosts`},
		{command: `grep -rn foo . 2>/dev/null`},
		{command: `ls > /dev/null`},
		{command: `sed -i 's/old/new/' notes.txt`},
		{command: `mkdir -p build && cp a.txt build/`},
		{command: `rm old.txt`},
		{command: `echo hello > out.txt`},
		{command: `echo "$HOME"`},
		{command: `for f in *.txt; do wc -l "$f"; done`},
		{command: `echo "Today is $(date)"`},
		{command: `echo $(cat notes.txt)`, refused: true},
		{command: `git status`},
		{command: `git diff`},
		{command: `git log --oneline -5`},
		{command: `git add . && git commit -m "x"`, connected: true},
		{command: `git checkout -b feature`, connected: true},
		{command: `git pull`},
		{command: `git push`, connected: true},
		{command: `git clone https://github.com/o/r`},
		{command: `npm test`},
		{command: `npm run build`},
		{command: `npm install`},
		{command: `npx tsc --noEmit`},
		{command: `node script.js`},
		{command: `pip list`},
		{command: `pip install requests`},
		{command: `python3 script.py`},
		{command: `python3 -m pytest`},
		{command: `cp report.pdf ~/Desktop/`, refused: true},
		{command: `curl https://example.com`},
		// Use a test-owned path for the existing outside file.
		{command: `echo hi > ` + cdelQuote(existingOutside), refused: true, outsideWrite: true},
		{command: `cat ../notes.txt`, refused: true},
		{command: `cd project && git commit -m x`},
	}
}

func TestShellDecisionTable_RepresentativeCommandsExecuteForReal(t *testing.T) {
	shellAutoRunModes2305(t, []string{"unlocked", "locked-with-proxy"}, func(t *testing.T, locked bool) {
		t.Run("local and connected project", func(t *testing.T) { shellAutoEverydayLocal2305(t, locked) })
		t.Run("existing outside path only", func(t *testing.T) { shellAutoEverydayOutside2305(t, locked) })
		t.Run("download the actual response", func(t *testing.T) { shellAutoDownload2305(t, locked) })
	})
}

func shellAutoDownload2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	upstream := startLoopbackHTTPServer(t)
	w.tool.proxy, _ = s1BashProxy(t)
	prefix := "curl --fail --silent --show-error --max-time 5 --noproxy none "
	cmd := prefix + "-o downloaded.txt http://" + upstream + "/artifact"
	shellAutoRan2305(t, shellAutoCall2305(t, w, cmd, 0, nil))
	shellAutoContent2305(t, filepath.Join(w.work, "downloaded.txt"), "upstream-ok")
	if locked {
		shellAutoWrite2305(t, filepath.Join(w.work, "id.txt"), "artifact\n")
		cmd = `read -r ID < id.txt; ` + prefix + `"http://` + upstream + `/$ID"`
		result := shellAutoCall2305(t, w, cmd, 0, nil)
		shellAutoRan2305(t, result)
		require.Equal(t, "upstream-ok", strings.TrimSpace(result.ForLLM))
	}
	require.Empty(t, w.tool.approvalGrants.AllPathGrants())
}

func shellAutoEverydayLocal2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	shellAutoWrite2305(t, filepath.Join(w.work, "README.md"), "fixture\n")
	ls := shellAutoCall2305(t, w, "ls -la", 0, nil)
	shellAutoRan2305(t, ls)
	require.Contains(t, ls.ForLLM, "README.md")
	shellAutoRan2305(t, shellAutoCall2305(t, w, "echo hello > out.txt", 0, nil))
	shellAutoContent2305(t, filepath.Join(w.work, "out.txt"), "hello\n")
	project := filepath.Join(w.host, "project")
	gitCdRepo2305(t, project)
	gitCdRun2305(t, project, "commit", "-qm", "initial")
	shellAutoWrite2305(t, filepath.Join(project, "added.txt"), "new commit content\n")
	cmd := `git add . && git commit -m "x"`
	shellAutoRan2305(t, shellAutoCall2305(t, w, cmd, 0, map[string]any{"cwd": project}))
	require.Equal(t, "x\n", gitCdRun2305(t, project, "log", "-1", "--format=%s"))
	require.Equal(t, "new commit content\n", gitCdRun2305(t, project, "show", "HEAD:added.txt"))

	protected := filepath.Join(w.home, "credentials.json")
	shellAutoWrite2305(t, protected, "made-up protected data")
	res := shellAutoCall2305(t, w, "printf changed > "+cdelQuote(protected), 0, nil)
	shellAutoStopped2305(t, res, "protected")
	shellAutoContent2305(t, protected, "made-up protected data")
}

func shellAutoEverydayOutside2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	outside := t.TempDir()
	named, other := filepath.Join(outside, "existing.txt"), filepath.Join(outside, "unmentioned.txt")
	shellAutoWrite2305(t, named, "before")
	for _, text := range []string{"first", "second"} {
		res := shellAutoCall2305(t, w, "printf "+text+" > "+cdelQuote(named), 0, nil)
		shellAutoStopped2305(t, res, outsideWriteRefusal2305)
		require.Equal(t, outsideWriteRefusal2305, res.ForLLM)
		shellAutoContent2305(t, named, "before")
		require.Empty(t, w.tool.approvalGrants.AllPathGrants(), "writing must not store an allowance")
	}
	if !locked {
		return
	}

	// The same write hidden in a workspace script is not part of the one-call
	// access. The positive marker distinguishes a locked refusal from no spawn.
	shellAutoWrite2305(t, filepath.Join(w.work, "write-test.sh"), "printf ready > script-ran\nprintf attempt > "+cdelQuote(other)+"\n")
	result := shellAutoCall2305(t, w, "sh write-test.sh", 0, nil)
	require.NotNil(t, result.ExitCode, "the real child must run the script")
	require.NotZero(t, *result.ExitCode)
	require.Contains(t, strings.ToLower(result.ForLLM), "permission denied")
	shellAutoContent2305(t, filepath.Join(w.work, "script-ran"), "ready")
	cdelRequireAbsent(t, other)

	shellAutoWrite2305(t, filepath.Join(w.work, "target.txt"), other+"\n")
	result = shellAutoCall2305(t, w, `read -r F < target.txt; printf hi > "$F"`, 0, nil)
	require.NotNil(t, result.ExitCode, "the unreadable command must reach the lock")
	require.NotZero(t, *result.ExitCode)
	require.Contains(t, strings.ToLower(result.ForLLM), "permission denied")
	cdelRequireAbsent(t, other)
	res := shellAutoCall2305(t, w, `echo $(date)`, 0, nil)
	shellAutoRan2305(t, res)
	require.NotEmpty(t, strings.TrimSpace(res.ForLLM), "date must produce actual output")
}
