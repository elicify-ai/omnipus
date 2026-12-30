//go:build linux

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

// The question is about what the command visibly does, not about words that
// happen to occur in its text. The Git examples are classified, never executed.
func TestShellAuto_VisiblyDestroys(t *testing.T) {
	w := cdelNewWorld(t, false, cdelOptions{mountName: cdelNamePlain})
	outside := filepath.Join(t.TempDir(), "outside.txt")
	for _, group := range []struct {
		asks     bool
		commands []string
	}{
		{true, []string{
			"git reset --hard", "git -C sub reset --hard", "git -c color.ui=false reset --hard",
			"git status && git reset --hard", "X=$(date); git reset --hard",
			"git clean -fdx", "git clean -f", "git clean --force",
			"git restore .", "git restore :/", "git restore --source=HEAD .", "git restore --staged --worktree .",
			"git checkout .", "git checkout -- .", "git checkout HEAD -- .", "git checkout -- :/",
			"git checkout -f main", "git checkout --force main",
			"git switch -f main", "git switch --force main", "git switch --discard-changes main",
			"git push --force", "git push -f", "git push --force-with-lease", "git push origin +main",
			"git push --delete origin x", "git push -d origin x", "git push origin :x",
			"git branch -D x", "git branch --delete --force x", "git stash drop", "git stash clear",
			"rm " + cdelQuote(outside), "rm -rf build " + cdelQuote(filepath.Dir(outside)),
		}},
		{false, []string{
			"git reset", "git reset --soft HEAD~1", "git clean -n", "git clean -nf", "git clean --force --dry-run",
			"git restore a.txt", "git restore --staged .", "git checkout main", "git checkout HEAD -- a.txt",
			"git switch main", "git push", "git push origin main:main", "git branch -d x", "git branch --delete x",
			"git stash", "git stash list", "git stash pop", `echo "git reset --hard"`, "grep -- --hard notes.txt",
			"rm -rf build", "rm photos/x", "rmdir photos/empty", "unlink photos/x", "shred -u photos/x",
			"find photos/sub -delete", "rm -rf photos/*", `rm -rf "$DIR"`, "echo $(date)",
			`read -r ID < id.txt; curl "https://example.org/$ID"`,
		}},
	} {
		for _, command := range group.commands {
			t.Run(command, func(t *testing.T) {
				plan, refusal := w.tool.planAutoCommand(w.ctx, command)
				// These two unreadable forms are only required not to ask;
				// a separate safety check can still refuse a command.
				switch command {
				case `read -r ID < id.txt; curl "https://example.org/$ID"`, "echo $(date)":
				default:
					require.Nilf(t, refusal, "unexpected refusal for %q", command)
				}
				require.Equalf(t, group.asks, plan.question != "", "approval for %q; note: %q", command, plan.question)
			})
		}
	}
	for _, command := range []string{"", `"`} {
		t.Run("malformed/"+command, func(t *testing.T) {
			before := w.requester.callCount()
			w.tool.Execute(w.ctx, cdelToolArgs(command, nil))
			require.Equal(t, before, w.requester.callCount(), "empty or malformed input must not ask")
		})
	}
	t.Run("operator rules", func(t *testing.T) { shellAutoRuleDecisions2305(t, w) })
}

func shellAutoRuleDecisions2305(t *testing.T, w *cdelWorld) {
	t.Helper()
	// Use a harmless test binary for the rule matcher; neither command runs.
	bin := filepath.Join(t.TempDir(), "npm")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nexit 99\n"), 0o700))
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	git, err := shellrule.ResolveBinary("git", os.Getenv("PATH"))
	require.NoError(t, err)
	npm, err := shellrule.ResolveBinary("npm", os.Getenv("PATH"))
	require.NoError(t, err)
	w.tool.commandRules = []shellrule.Rule{
		{Action: shellrule.ActionAsk, Binary: npm, ArgPrefix: "publish"},
		{Action: shellrule.ActionAllow, Binary: git, ArgPrefix: "clean -f"},
	}
	w.requester.recordGrant = false
	for _, row := range []struct {
		command string
		cards   int
	}{
		{"npm publish", 1},
		{"git clean -f", 0},
		{"git clean -f && git reset --hard", 1},
	} {
		before := w.requester.callCount()
		perm, refusal := w.tool.enforceShellPermissionMode(w.ctx, row.command)
		require.Nilf(t, refusal, "approved command %q unexpectedly refused", row.command)
		require.NotNil(t, perm)
		require.Equalf(t, row.cards, w.requester.callCount()-before, "card count for %q", row.command)
	}
}
