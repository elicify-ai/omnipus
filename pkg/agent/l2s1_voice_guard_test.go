// l2s1_voice_guard_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.5 (the guard
// stays; the manifest goes), §3.1; main spec §13.4 table + "Self-check of
// the guard"; FR-052 as narrowed; T-16; SC-005).
//
// The guard `scripts/check-system-message-voice.sh` does not exist on this
// base, so the RED run fails with BLOCKED naming it. Behind the probe sits
// the real self-check matrix the spec pins: one planted fixture per check and
// per surface — in-chat "we", outside "I", a "!", an emoji, "sorry", and a
// "please" outside the exact bug-report sentence — each must make the script
// exit non-zero naming the entry, and a clean fixture must pass. Fixtures are
// built in a temp dir at run time; nothing is planted in the repo.
//
// Gap (stated, not hidden): §13.4 pins the checks and the fixtures but not
// the script's CLI; the invocation below (`bash <script> <fixture-dir>`) is
// the minimal reading and gets pinned to the script's real interface in the
// test-fix round when the guard lands (same author).
package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestL2S1SystemMessageVoiceGuardSelfCheck(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("SETUP: runtime.Caller failed")
	}
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")
	script := filepath.Join(repoRoot, "scripts", "check-system-message-voice.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("BLOCKED: scripts/check-system-message-voice.sh not implemented — required by notifications-spec §13.4 (round-1 MAJ-018 voice guard, picked up by scripts/guards.sh; landing-2 spec §3.5 keeps the guard and T-47's independent inventory, FR-052 as narrowed, SC-005); the self-check matrix below runs once it lands")
	}

	// One planted fixture per check and per surface (§13.4); each must fail
	// the script; the clean fixture must pass.
	cases := []struct{ name, surface, text string }{
		{"in_chat_we", "chat", "We couldn't reach the model provider."},
		{"outside_first_person", "centre", "I could not start the task."},
		{"exclamation", "chat", "I can't reach the model provider!"},
		{"emoji", "chat", "I can't reach the model provider \U0001F615"},
		{"sorry", "chat", "Sorry, I can't reach the model provider."},
		{"please_outside_d48", "chat", "Please restate the goal."},
	}
	for _, tc := range cases {
		t.Run("planted_"+tc.name+"_fails", func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "fixture-"+tc.name+".txt")
			if err := os.WriteFile(file, []byte("system_message\t"+tc.surface+"\t"+tc.text+"\n"), 0o600); err != nil {
				t.Fatalf("SETUP: write the %s fixture: %v", tc.name, err)
			}
			out, err := exec.Command("bash", script, dir).CombinedOutput()
			if err == nil {
				t.Fatalf("§13.4: the %s fixture must fail the voice guard, got exit 0; output:\n%s", tc.name, out)
			}
			if len(strings.TrimSpace(string(out))) == 0 {
				t.Fatalf("§13.4: a failing guard run must name the offending entry (non-empty output), got silence")
			}
		})
	}

	t.Run("clean_fixture_passes", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "fixture-clean.txt")
		if err := os.WriteFile(file, []byte(
			"system_message\tchat\tI can't reach the model provider: connection refused.\n"+
				"system_message\tcentre\tThe model provider can't be reached: connection refused\n"), 0o600); err != nil {
			t.Fatalf("SETUP: write the clean fixture: %v", err)
		}
		out, err := exec.Command("bash", script, dir).CombinedOutput()
		if err != nil {
			t.Fatalf("§13.4: the clean fixture must pass the voice guard, got: %v; output:\n%s", err, out)
		}
	})
}
