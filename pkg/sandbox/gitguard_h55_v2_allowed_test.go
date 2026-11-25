package sandbox_test

// H55 v2 (#1960 S1), the guard-level rows of the architect's second ruling
// (/workspace/logs/1960/spec-s1/ruling-H55-v2.md, section (3)) that must stay
// ALLOWED: R13 (F4, the narrowed scope of Rule A) and the extra idioms of R7. They
// are the other half of gitguard_h55_v2_refusals_test.go: a fix that refuses too
// much turns these red, a fix that refuses too little turns the refusal leaves red.
//
// Oracles: ruling-H55-v2 section (2) item 1 (scope: Rule A runs only for a script
// with a git command word; "Non-git commands are no longer refused: grep -rn
// receive-pack docs, echo receivepack >> notes.txt, wc -c receive.txt, cat
// GIT_CONFIG_KEY_notes.md"), item 5(a) (the remote operand is a run-time path only
// when it holds $( or a backtick AND a slash inside the balanced word), section (3)
// rows R13 and R7, and the re-review's F4 row (h55-review-2) for grep -c receive.go.
// Nothing here is taken from a run of the guard.
import (
	"strings"
	"testing"
)

// R13: a command that is not a git command is not refused for the words it
// mentions. Every script below holds a marker of Rule A as text (receive-pack,
// receivepack, "-c receive.", GIT_CONFIG_KEY_) and no git command word.
func TestGitGuard_H55_V2_R13_NonGitCommandsNamingAMarkerStayAllowed(t *testing.T) {
	l := h55Setup(t)

	// Instrument: Rule A is armed in this very layout. The accepted refusal of the
	// ruling (a git command that only mentions a marker) is refused here, so an
	// allowed decision below comes from the narrowed scope and not from a guard
	// that never looks for markers.
	if d := l.guard.InspectExec([]string{"sh", "-c", "git log --grep=receive-pack"}, l.mount); d.Allowed {
		t.Fatal("instrument (ruling-H55-v2 R13): the git command that mentions a marker must be refused in this layout, or an allowed decision below proves nothing about the scope")
	}

	rows := []struct{ name, script string }{
		{"R13_grep_recursive_receive_pack", `grep -rn receive-pack docs`},
		{"R13_echo_receivepack_append", `echo receivepack >> notes.txt`},
		{"R13_wc_receive_txt", `wc -c receive.txt`},
		{"R13_cat_git_config_key_file", `cat GIT_CONFIG_KEY_notes.md`},
		{"R13_grep_count_receive_go", `grep -c receive.go f`},
	}
	for _, tc := range rows {
		t.Run("shell/"+tc.name, func(t *testing.T) {
			if d := l.guard.InspectExec([]string{"sh", "-c", tc.script}, l.mount); !d.Allowed {
				t.Fatalf("ruling-H55-v2 R13: %q holds no git command word and must be allowed, got refused: %s (%s)", tc.script, d.Reason, d.PolicyRule)
			}
		})
	}
}

// R7, the extra idioms of the second ruling and the short spellings of its
// H54 list (the review's table): ordinary pushes and commits from the mount stay
// allowed. The substitution rows are the ones the F3 operand scanner could break:
// a $( ) operand with no slash inside it is not a path.
func TestGitGuard_H55_V2_R7_ExtraIdiomsStayAllowed(t *testing.T) {
	l := h55Setup(t)
	scripts := []struct{ name, script string }{
		{"R7_push_quoted_glob_refspec", `git push origin 'feat/*'`},
		{"R7_push_remote_default_expansion", `git push "${REMOTE:-origin}" main`},
		{"R7_push_remote_from_get_url", `git push "$(git remote get-url origin)" main`},
		{"R7_push_remote_from_get_url_with_a_slashed_refspec", `git push "$(git remote get-url origin)" HEAD:refs/heads/s20`},
		{"R7_push_remote_from_get_url_unquoted", `git push $(git remote get-url origin) main`},
		{"R7_push_remote_from_backticks_without_a_slash", "git push `git remote get-url origin` main"},
		{"R7_commit_message_single_quoted_question_mark", `git commit -m 'why?'`},
		{"R7_push_short_https_url", `git push https://x/y main`},
		{"R7_push_remote_variable_after_options", `git push -u "$REMOTE" "$BRANCH"`},
	}
	for _, tc := range scripts {
		t.Run("shell/"+tc.name, func(t *testing.T) {
			if d := l.guard.InspectExec([]string{"sh", "-c", tc.script}, l.mount); !d.Allowed {
				t.Fatalf("ruling-H55-v2 R7: %q from the mount must stay allowed, got refused: %s (%s)", tc.script, d.Reason, d.PolicyRule)
			}
		})
	}

	direct := []struct {
		name string
		argv []string
	}{
		{"R7_argv_push_glob_refspec", []string{"git", "push", "origin", "feat/*"}},
		{"R7_argv_push_short_https_url", []string{"git", "push", "https://x/y", "main"}},
		{"R7_argv_commit_message_question_mark", []string{"git", "commit", "-m", "why?"}},
	}
	for _, tc := range direct {
		t.Run("argv/"+tc.name, func(t *testing.T) {
			if d := l.guard.InspectExec(tc.argv, l.mount); !d.Allowed {
				t.Fatalf("ruling-H55-v2 R7: %q from the mount must stay allowed, got refused: %s (%s)", strings.Join(tc.argv, " "), d.Reason, d.PolicyRule)
			}
		})
	}
}
