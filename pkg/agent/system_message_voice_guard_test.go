// system_message_voice_guard_test.go — T-16, the §13.4 voice-guard self-check
// (spec a194b2d98 §13.4 table + "Self-check of the guard"; §19.2 "Test the
// instrument"; S-71, S-73, S-74).
//
// The guard `scripts/check-system-message-voice.sh` does not exist yet, so
// the RED run fails with BLOCKED naming it. Behind the probe sits the real
// self-check matrix the spec pins: one planted fixture per check and per
// surface — in-chat "we", outside "I", a "!", an emoji, "sorry", and a
// "please" outside the exact D48 sentence — each must make the script exit
// non-zero naming the entry, and a clean fixture must pass. Fixtures are
// built in a temp dir at run time; nothing is planted in the repo.
//
// GAP-5 (reported): §13.4 pins the checks and the fixtures but not the
// script's CLI; the invocation below (`bash <script> <fixture-dir>`) is the
// minimal reading and gets pinned to the script's real interface when the
// guard lands.
package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSystemMessageVoiceGuardSelfCheck(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	requireTrue(t, ok, "SETUP: runtime.Caller failed")
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")
	script := filepath.Join(repoRoot, "scripts", "check-system-message-voice.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("BLOCKED: scripts/check-system-message-voice.sh not implemented — required by notifications-spec §13.4 (round-1 MAJ-018 voice guard, picked up by scripts/guards.sh); the self-check matrix below runs once it lands")
	}

	// One planted fixture per check and per surface (§13.4); each must fail
	// the script; the clean fixture must pass.
	cases := []struct{ name, surface, text string }{
		{"in_chat_we", "chat", "We couldn't reach the model provider."},
		{"outside_first_person", "centre", "I could not start the task."},
		{"exclamation", "chat", "I can't reach OpenRouter!"},
		{"emoji", "chat", "I can't reach OpenRouter \U0001F615"},
		{"sorry", "chat", "Sorry, I can't reach OpenRouter."},
		{"please_outside_d48", "chat", "Please restate the goal."},
	}
	for _, tc := range cases {
		t.Run("planted_"+tc.name+"_fails", func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "fixture-"+tc.name+".txt")
			requireWrite(t, file, "system_message\t"+tc.surface+"\t"+tc.text+"\n")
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
		requireWrite(t, file,
			"system_message\tchat\tI can't reach OpenRouter: connection refused.\n"+
				"system_message\tcentre\tOpenRouter can't be reached: connection refused\n")
		out, err := exec.Command("bash", script, dir).CombinedOutput()
		if err != nil {
			t.Fatalf("§13.4: the clean fixture must pass the voice guard, got: %v; output:\n%s", err, out)
		}
	})
}

func requireTrue(t *testing.T, cond bool, msg string) {
	t.Helper()
	if !cond {
		t.Fatal(msg)
	}
}

func requireWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("SETUP: write fixture %s: %v", path, err)
	}
}
