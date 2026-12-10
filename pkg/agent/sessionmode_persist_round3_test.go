// sessionmode_persist_round3_test.go — #1604 Q2 fix round 3 (test author), from
// the Opus check (q2-tests-check-opus-2026-12-10.md): the two surviving
// mutants d2 and e2. New file; no existing test edited.
//
// SPEC rows B13 (idle close then restart) and B3/B4 (a failed removal of the
// stored OFF). Expected values come from the spec, not from the code.

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// R3_1 (B13 + B2, mutant d2): an idle close must keep the stored OFF ON DISK,
// not only in memory. OFF set, idle close, meta.json still has the key, then a
// real restart: still OFF and an ask tool call prompts with the global default ON.
func TestPersistAutoApprove_R3_1_IdleCloseThenRestartKeepsOffOnDisk(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	chat := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, chat, &off)
	require.Equal(t, true, persistMetaJSON(t, al, chat)[persistAutoApproveKey], "SETUP: OFF stored")

	al.CloseSession(chat, "idle")
	assert.Equal(t, true, persistMetaJSON(t, al, chat)[persistAutoApproveKey],
		"the idle close must not remove the stored OFF from meta.json")

	al2, stubs2 := restartLoop(t, al, cfg)
	t.Cleanup(al2.Close)
	assert.False(t, al2.SessionAutoApprove(chat), "OFF survives idle close followed by a restart")
	prompts, _, _ := persistRunTurn(t, al2, stubs2, chat)
	assert.Equal(t, 1, prompts, "the ask tool call prompts after idle close and restart (global Auto is ON)")
}

// R3_2 (B3/B4, mutant e2): when ON or clear cannot remove the stored OFF (the
// chat folder is read-only), the setter returns the error, memory stays OFF,
// meta.json still has the OFF, and after a restart the chat is still OFF.
// Skipped as root (permissions do not bind root).
func TestPersistAutoApprove_R3_2_FailedRemovalOfStoredOffKeepsOff(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: folder permissions do not bind, cannot force a failed save")
	}
	on := true
	for _, tc := range []struct {
		name string
		v    *bool
	}{{"on", &on}, {"clear", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := persistCfg(t, true)
			al, _ := persistLoopAt(t, cfg)
			chat := persistNewChat(t, al)
			off := false
			setChatAutoApprove(t, al, chat, &off)
			require.Equal(t, true, persistMetaJSON(t, al, chat)[persistAutoApproveKey], "SETUP: OFF stored")

			dir := filepath.Join(al.GetSessionStore().BaseDir(), chat)
			require.NoError(t, os.Chmod(dir, 0o500))
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			if f, err := os.Create(filepath.Join(dir, "probe.tmp")); err == nil {
				f.Close()
				_ = os.Remove(filepath.Join(dir, "probe.tmp"))
				t.Fatalf("SETUP: the chat folder is still writable")
			}

			err := al.SetSessionAutoApprove(chat, tc.v)
			require.Error(t, err, "a failed removal of the stored OFF must be returned, not swallowed")
			v, ok := al.SessionModes().Get(chat)
			assert.True(t, ok, "memory must keep the per-chat value")
			assert.False(t, v, "memory must stay OFF")
			assert.False(t, al.SessionAutoApprove(chat))
			assert.Equal(t, true, persistMetaJSON(t, al, chat)[persistAutoApproveKey], "meta.json still has the OFF")

			require.NoError(t, os.Chmod(dir, 0o700))
			al2, _ := restartLoop(t, al, cfg)
			t.Cleanup(al2.Close)
			assert.False(t, al2.SessionAutoApprove(chat), "after a restart the chat is still OFF")
		})
	}
}
