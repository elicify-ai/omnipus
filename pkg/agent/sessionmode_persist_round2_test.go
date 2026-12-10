// sessionmode_persist_round2_test.go — #1604 Q2 fix round 2 (test author),
// from the Sonnet re-read (q2-sonnet-reread-2026-12-10.md, S-3 and "test
// gaps"). New file; no existing test is edited.
//
// SPEC: docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md
// rows B14 (unreadable meta.json fails closed for that chat), B15 (idle close
// with an unreadable meta keeps memory), B16 (boot fails when the restore
// cannot list the chats).
//
// R2-1 is RED against 2186369e8 (the gap); R2-2 and R2-3 are guards of
// behaviour the developer already wrote and the re-read found untested.

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// R2-1 (B14, S-3): a chat whose meta.json cannot be parsed at boot may have
// had OFF stored in it, and nobody can tell. The one chat fails closed: it
// resolves OFF (so ask tool calls prompt) even though the global default is
// ON. Other chats are untouched, the loop still starts, and the broken file is
// neither repaired nor rewritten.
func TestPersistAutoApprove_R2_1_UnparseableMetaFailsClosedForThatChatOnly(t *testing.T) {
	cfg := persistCfg(t, true) // global Auto-approve ON
	al, _ := persistLoopAt(t, cfg)
	broken := persistNewChat(t, al)
	healthy := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, broken, &off)
	require.Equal(t, true, persistMetaJSON(t, al, broken)[persistAutoApproveKey], "SETUP: OFF stored on the chat that is about to break")
	metaPath := filepath.Join(al.GetSessionStore().BaseDir(), broken, "meta.json")
	al.Close()

	garbage := []byte("{ this is not json")
	require.NoError(t, os.WriteFile(metaPath, garbage, 0o600))

	// Same boot as persistLoopAt, but the error is inspected, not fatal.
	ensureTestIsolatedAgentHome(t, cfg)
	ensureTestWorkspaceMembership(t, cfg)
	ensureTestThirdPartyPrograms(cfg)
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	al2, bootErr := NewAgentLoop(cfg, msgBus, testutil.NewScenario())
	if bootErr != nil {
		// Today: the boot conversion step refuses the unreadable chat and the
		// loop does not start at all. Never serving the chat as ON is the
		// invariant, so this is accepted (B14, either form).
		assert.Contains(t, bootErr.Error(), broken, "the refusal must name the broken chat")
	} else {
		t.Cleanup(al2.Close)
		assert.False(t, al2.SessionAutoApprove(broken),
			"if the loop starts, the chat with an unreadable meta.json must fail closed (OFF) although the global default is ON")
		_, okHealthy := al2.SessionModes().Get(healthy)
		assert.False(t, okHealthy, "a healthy chat with nothing stored gets no per-chat value")
		assert.True(t, al2.SessionAutoApprove(healthy), "a healthy chat still follows the global default (ON)")
	}

	after, err := os.ReadFile(metaPath)
	require.NoError(t, err)
	assert.Equal(t, garbage, after, "the broken file must not be repaired or rewritten")
}

// R2-2 (B15, S-4): the idle close of a chat whose meta.json cannot be read
// keeps the in-memory value (it never loosens), while a chat with no folder at
// all (deleted) is cleared as before.
func TestPersistAutoApprove_R2_2_IdleCloseWithUnreadableMetaKeepsMemory(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	t.Cleanup(al.Close)

	// An out-of-band chat folder whose meta.json is garbage. GetMeta returns a
	// parse error, which is not "does not exist".
	const unreadable = "session_q2_unreadable_meta"
	dir := filepath.Join(al.GetSessionStore().BaseDir(), unreadable)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "meta.json"), []byte("{ not json"), 0o600))
	_, err := al.GetSessionStore().GetMeta(unreadable)
	require.Error(t, err, "SETUP: GetMeta must fail on the garbage meta.json")
	require.False(t, errors.Is(err, os.ErrNotExist), "SETUP: the failure must be a read/parse error, not not-exist")

	al.SessionModes().Set(unreadable, false)
	al.CloseSession(unreadable, "idle")
	v, ok := al.SessionModes().Get(unreadable)
	assert.True(t, ok, "idle close with an unreadable meta must keep the in-memory OFF")
	assert.False(t, v)

	// Control: a chat with no folder at all ends as before (value cleared).
	const gone = "session_q2_no_folder_at_all"
	al.SessionModes().Set(gone, false)
	al.CloseSession(gone, "idle")
	_, ok = al.SessionModes().Get(gone)
	assert.False(t, ok, "control: a chat with no meta at all is cleared by the idle close")
}

// R2-3 (B16): when the boot restore cannot list the stored OFF chats, the loop
// must not start (serving on would let the global default decide for chats the
// person set OFF), and the shared session store must be released so a normal
// start on the same config works afterwards. The failure is injected through
// the developer seam listStoredAutoApproveOff.
func TestPersistAutoApprove_R2_3_BootFailsWhenRestoreErrors(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	chat := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, chat, &off)
	al.Close()

	orig := listStoredAutoApproveOff
	t.Cleanup(func() { listStoredAutoApproveOff = orig })
	listStoredAutoApproveOff = func(*session.UnifiedStore) ([]*session.UnifiedMeta, error) {
		return nil, errors.New("injected listing failure")
	}

	ensureTestIsolatedAgentHome(t, cfg)
	ensureTestWorkspaceMembership(t, cfg)
	ensureTestThirdPartyPrograms(cfg)
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	bad, err := NewAgentLoop(cfg, msgBus, testutil.NewScenario())
	if err == nil && bad != nil {
		bad.Close()
	}
	require.Error(t, err, "the loop must not start when the stored OFFs cannot be restored")
	assert.Contains(t, err.Error(), "restore per-chat auto-approve OFF")
	assert.Contains(t, err.Error(), "injected listing failure", "the cause must be kept in the error")

	// The failed boot must not leave the shared store held: with the seam
	// restored, a normal start works and the stored OFF is back.
	listStoredAutoApproveOff = orig
	al2, _ := persistLoopAt(t, cfg)
	t.Cleanup(al2.Close)
	assert.False(t, al2.SessionAutoApprove(chat), "after a normal start the stored OFF is restored")
}

// R2-4 (B17, S-1): the idle close and a set-OFF that overlap must never leave
// disk saying OFF while memory has no value (the chat would then run on the
// global default ON until the next restart). The interleaving needs a seam to
// be forced exactly; until then this is a best-effort stress: many rounds of
// "set OFF" racing "idle close" on a fresh chat, checked after both finish.
// A pass here proves nothing (the window is microseconds); a fail is real.
// SEAM THE DEVELOPER SHOULD ADD for a deterministic version (or fix it with one
// mutex shared by SetSessionAutoApprove and endSessionAutoApprove): an
// unexported hook called in endSessionAutoApprove between GetMeta and
// ClearSession, e.g. `endSessionAutoApproveAfterReadHook func(sessionID string)`.
func TestPersistAutoApprove_R2_4_SetOffRacingIdleCloseNeverLosesOff(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	t.Cleanup(al.Close)
	off := false
	lost := 0
	const rounds = 300
	for i := 0; i < rounds; i++ {
		id := persistNewChat(t, al)
		start := make(chan struct{})
		done := make(chan struct{}, 2)
		setErr := make(chan error, 1)
		go func() { <-start; al.CloseSession(id, "idle"); done <- struct{}{} }()
		// No require/FailNow in a goroutine (round 3): the error comes back on a channel.
		go func() { <-start; setErr <- al.SetSessionAutoApprove(id, &off); done <- struct{}{} }()
		close(start)
		<-done
		<-done
		require.NoError(t, <-setErr)
		stored := persistMetaJSON(t, al, id)[persistAutoApproveKey] == true
		if _, inMem := al.SessionModes().Get(id); stored && !inMem {
			lost++
		}
	}
	assert.Zero(t, lost, "rounds where disk says OFF but memory lost it (chat would run ON): %d of %d", lost, rounds)
}
