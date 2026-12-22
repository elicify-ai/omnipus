// sessionmode_persist_test.go — RED (#1604 Q2, test author): a chat's
// per-chat Auto-approve switch set to OFF survives a server restart (CA
// ruling 241, founder decision 10 Dec 2026). Only OFF persists; ON stays
// session-only; the value lives in the chat's own meta.json and goes with the
// chat's folder; delegates still inherit "off wins".
//
// SPEC: docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md
// (rows A0..A7). Expected values come from the ruling, never from the code.
//
// INTERFACE THE DEVELOPER MUST PROVIDE (kept to one method, spec section
// "Interface"):
//
//	func (al *AgentLoop) SetSessionAutoApprove(sessionID string, autoApprove *bool) error
//
// nil = clear, &true = ON (session-only; removes any stored OFF),
// &false = OFF (written to meta.json). The gateway's applySessionModeChoice
// calls it. The tests reach it through a local interface assertion, so this
// file compiles today and fails at "interface missing" — not on a build error
// that would hide every other pkg/agent test.
//
// "Restart" here = al.Close() (the shared UnifiedStore is released and closed
// when its last owner leaves) and a NEW AgentLoop built on the same
// OMNIPUS_HOME, which opens a new store from disk. After that, with NO other
// call, the persisted OFF must already be visible through
// SessionModes().Get, SessionAutoApprove and the turn gate.

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const persistAutoApproveKey = "auto_approve_off"

type sessionAutoApproveSetter interface {
	SetSessionAutoApprove(sessionID string, autoApprove *bool) error
}

// setChatAutoApprove drives the production setter (nil / &true / &false).
func setChatAutoApprove(t *testing.T, al *AgentLoop, sessionID string, v *bool) {
	t.Helper()
	s, ok := any(al).(sessionAutoApproveSetter)
	if !ok {
		t.Fatalf("interface missing: (*AgentLoop).SetSessionAutoApprove(sessionID string, autoApprove *bool) error — spec 1604-Q2 section 'Interface'")
	}
	require.NoError(t, s.SetSessionAutoApprove(sessionID, v))
}

// persistLoopAt builds a production-wired loop on the given OMNIPUS_HOME. The
// scripted model calls knowledge_edit (a RUNS tool, ask policy) once.
func persistLoopAt(t *testing.T, cfg *config.Config) (*AgentLoop, map[string]*autoStubTool) {
	t.Helper()
	return persistLoopTurns(t, cfg, 2)
}

// persistCfg builds the config ONCE per test. Both the first loop and the
// restarted loop use this same config, so both open the same sessions folder
// on disk (a config built twice would point at two empty temp folders).
func persistCfg(t *testing.T, globalAutoApprove bool) *config.Config {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg, _ := baseLoopDenialTestConfig(t)
	cfg.Sandbox.AutoApprove = globalAutoApprove
	return cfg
}

// persistLoopTurns is persistLoopAt with the model scripted for n turns
// (tool call, then final text, repeated).
func persistLoopTurns(t *testing.T, cfg *config.Config, turns int) (*AgentLoop, map[string]*autoStubTool) {
	t.Helper()
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	provider := testutil.NewScenario()
	for i := 0; i < turns; i++ {
		provider = provider.WithToolCalls(stubToolCalls([]string{"knowledge_edit"})).WithText("done")
	}
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	stubs := installAutoStubs(t, al, "mia", []string{"knowledge_edit"})
	return al, stubs
}

func persistNewChat(t *testing.T, al *AgentLoop) string {
	t.Helper()
	store := al.GetSessionStore()
	require.NotNil(t, store, "the loop must have a shared session store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	return meta.ID
}

func persistMetaJSON(t *testing.T, al *AgentLoop, sessionID string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(al.GetSessionStore().BaseDir(), sessionID, "meta.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

// persistRunTurn runs one scripted turn on sessionID and returns how many
// times the human was prompted for the tool and whether the tool ran.
func persistRunTurn(t *testing.T, al *AgentLoop, stubs map[string]*autoStubTool, sessionID string) (prompts int, ran bool, ranOn string) {
	t.Helper()
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	_, _, err := al.processMessage(context.Background(), bus.InboundMessage{
		Channel:    "webchat",
		ChatID:     "chat-" + sessionID,
		Content:    "use the tool",
		SessionID:  sessionID,
		SessionKey: "agent:mia:session:" + sessionID,
		Metadata:   map[string]string{"agent_id": "mia"},
	})
	require.NoError(t, err)
	ranOn, _ = stubs["knowledge_edit"].identity()
	return approver.countFor("knowledge_edit"), stubs["knowledge_edit"].calls.Load() > 0, ranOn
}

// restartLoop closes al and builds a fresh loop from the SAME config (same
// sessions folder on disk).
func restartLoop(t *testing.T, al *AgentLoop, cfg *config.Config) (*AgentLoop, map[string]*autoStubTool) {
	t.Helper()
	al.Close() // releases the shared store (last owner)
	return persistLoopAt(t, cfg)
}

// A0 (instrument, passes today): the turn harness really tells the two
// states apart on a given chat — global Auto ON runs the RUNS tool unprompted,
// an in-memory per-chat OFF makes it prompt — and the turn runs on the chat id
// we passed. Without this, the restart tests below could not be trusted.
func TestPersistAutoApprove_A0_InstrumentDiscriminates(t *testing.T) {
	cfg := persistCfg(t, true)
	al, stubs := persistLoopAt(t, cfg)
	t.Cleanup(func() { al.Close() })
	chat := persistNewChat(t, al)

	prompts, ran, ranOn := persistRunTurn(t, al, stubs, chat)
	assert.Equal(t, 0, prompts, "global Auto ON, no chat modifier: a RUNS tool must not prompt")
	assert.True(t, ran)
	assert.Equal(t, chat, ranOn, "instrument: the turn must run on the chat id passed as the session key")

	other := persistNewChat(t, al)
	al.SessionModes().Set(other, false)
	stubs["knowledge_edit"].calls.Store(0)
	prompts, _, ranOn = persistRunTurn(t, al, stubs, other)
	assert.Equal(t, 1, prompts, "an in-memory per-chat OFF must make the same call prompt")
	assert.Equal(t, other, ranOn)
}

// A1: OFF set, restart, chat still OFF; with global Auto ON the "ask" tool
// call still prompts.
func TestPersistAutoApprove_A1_OffSurvivesRestartAndStillPrompts(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	chat := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, chat, &off)
	require.Equal(t, true, persistMetaJSON(t, al, chat)[persistAutoApproveKey],
		"SETUP: OFF must be in the chat's meta.json before the restart")

	al2, stubs2 := restartLoop(t, al, cfg)
	t.Cleanup(func() { al2.Close() })

	v, ok := al2.SessionModes().Get(chat)
	assert.True(t, ok, "after a restart the persisted OFF is back in the SessionModeStore")
	assert.False(t, v, "and it is OFF")
	assert.False(t, al2.SessionAutoApprove(chat), "resolved Auto-approve is OFF although the global default is ON")

	prompts, _, _ := persistRunTurn(t, al2, stubs2, chat)
	assert.Equal(t, 1, prompts, "the ask tool call prompts after the restart (global Auto is ON)")
}

// A2: per-chat ON stays session-only. Global OFF, chat ON, restart: back to
// the global default; nothing about it on disk.
func TestPersistAutoApprove_A2_OnIsNotPersisted(t *testing.T) {
	cfg := persistCfg(t, false)
	al, _ := persistLoopAt(t, cfg)
	chat := persistNewChat(t, al)
	on := true
	setChatAutoApprove(t, al, chat, &on)
	require.True(t, al.SessionAutoApprove(chat), "SETUP: ON loosens past the global OFF in the same run")
	_, present := persistMetaJSON(t, al, chat)[persistAutoApproveKey]
	assert.False(t, present, "ON must write nothing to meta.json")

	al2, stubs2 := restartLoop(t, al, cfg)
	t.Cleanup(func() { al2.Close() })

	_, ok := al2.SessionModes().Get(chat)
	assert.False(t, ok, "after a restart a per-chat ON is gone")
	assert.False(t, al2.SessionAutoApprove(chat), "the chat follows the global default (OFF) again")
	prompts, _, _ := persistRunTurn(t, al2, stubs2, chat)
	assert.Equal(t, 1, prompts, "global OFF: the tool prompts, so ON was not kept")
}

// A3: OFF then ON, and OFF then clear, remove the stored value; after a
// restart the chat follows the global default (ON here).
func TestPersistAutoApprove_A3_OnOrClearRemovesStoredOff(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    *bool
	}{
		{"off_then_on", func() *bool { b := true; return &b }()},
		{"off_then_clear", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := persistCfg(t, true)
			al, _ := persistLoopAt(t, cfg)
			chat := persistNewChat(t, al)
			off := false
			setChatAutoApprove(t, al, chat, &off)
			require.Equal(t, true, persistMetaJSON(t, al, chat)[persistAutoApproveKey], "SETUP: OFF stored")

			setChatAutoApprove(t, al, chat, tc.v)
			_, present := persistMetaJSON(t, al, chat)[persistAutoApproveKey]
			assert.False(t, present, "the key must be removed from meta.json, not set to false")

			al2, stubs2 := restartLoop(t, al, cfg)
			t.Cleanup(func() { al2.Close() })
			_, ok := al2.SessionModes().Get(chat)
			assert.False(t, ok, "no per-chat value after the restart")
			assert.True(t, al2.SessionAutoApprove(chat), "global default (ON) decides again")
			prompts, ran, _ := persistRunTurn(t, al2, stubs2, chat)
			assert.Equal(t, 0, prompts)
			assert.True(t, ran)
		})
	}
}

// A4: a deleted chat leaves nothing: after a restart the id has no value.
func TestPersistAutoApprove_A4_DeletedChatLeavesNothing(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	home := filepath.Dir(al.GetSessionStore().BaseDir())
	chat := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, chat, &off)

	require.NoError(t, al.GetSessionStore().DeleteSession(chat))
	_, err := os.Stat(filepath.Join(al.GetSessionStore().BaseDir(), chat))
	require.True(t, errors.Is(err, os.ErrNotExist), "SETUP: chat folder removed")

	al2, _ := restartLoop(t, al, cfg)
	t.Cleanup(func() { al2.Close() })
	_, ok := al2.SessionModes().Get(chat)
	assert.False(t, ok, "a deleted chat's OFF must not come back")
	assert.True(t, al2.SessionAutoApprove(chat), "global default")

	// No stray file anywhere under the home mentions the key. A walk or read
	// error must fail the test, not hide a leftover. A file that vanished
	// between the listing and the read (os.ErrNotExist) is the one explicit
	// exception: it is gone, so it cannot be a leftover.
	if werr := filepath.Walk(home, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return nil
			}
			return rerr
		}
		if bytes.Contains(b, []byte(persistAutoApproveKey)) {
			t.Errorf("leftover reference to %q in %s after delete", persistAutoApproveKey, p)
		}
		return nil
	}); werr != nil {
		t.Fatalf("scanning %s for leftovers: %v", home, werr)
	}
}

// A5: chat A OFF and chat B untouched: after a restart only A is OFF; B
// follows the global default (ON).
func TestPersistAutoApprove_A5_SecondChatUnaffected(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	a := persistNewChat(t, al)
	b := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, a, &off)
	_, present := persistMetaJSON(t, al, b)[persistAutoApproveKey]
	require.False(t, present, "SETUP/immediate: chat B's meta.json is untouched")

	al2, stubs2 := restartLoop(t, al, cfg)
	t.Cleanup(func() { al2.Close() })
	_, okA := al2.SessionModes().Get(a)
	_, okB := al2.SessionModes().Get(b)
	assert.True(t, okA, "chat A is OFF after the restart")
	assert.False(t, okB, "chat B has no per-chat value")
	assert.True(t, al2.SessionAutoApprove(b), "chat B follows the global default (ON)")
	prompts, ran, _ := persistRunTurn(t, al2, stubs2, b)
	assert.Equal(t, 0, prompts, "chat B's RUNS tool does not prompt")
	assert.True(t, ran)
}

// A6: delegate inheritance is unchanged: a helper spawned from a chat whose
// OFF was restored from disk inherits OFF ("off wins"), also over its own ON.
func TestPersistAutoApprove_A6_DelegateInheritsRestoredOffOffWins(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	parent := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, parent, &off)

	al2, _ := restartLoop(t, al, cfg)
	t.Cleanup(func() { al2.Close() })

	al2.SessionModes().InheritFrom(parent, "child-fresh")
	v, ok := al2.SessionModes().Get("child-fresh")
	assert.True(t, ok)
	assert.False(t, v, "a helper inherits the restored OFF")

	al2.SessionModes().Set("child-on", true)
	al2.SessionModes().InheritFrom(parent, "child-on")
	v, ok = al2.SessionModes().Get("child-on")
	assert.True(t, ok)
	assert.False(t, v, "off wins over the helper's own ON")
}

// A7: the setter refuses nothing silently: an unknown or empty session id
// returns an error for OFF (nothing to write to) and never panics. (Spec:
// "no silent success".)
func TestPersistAutoApprove_A7_UnknownChatOffIsAnError(t *testing.T) {
	cfg := persistCfg(t, true)
	al, _ := persistLoopAt(t, cfg)
	t.Cleanup(func() { al.Close() })
	s, ok := any(al).(sessionAutoApproveSetter)
	if !ok {
		t.Fatalf("interface missing: (*AgentLoop).SetSessionAutoApprove — spec 1604-Q2 section 'Interface'")
	}
	off := false
	assert.Error(t, s.SetSessionAutoApprove("session_does_not_exist", &off),
		"OFF for a chat that has no meta.json cannot be kept, so it must not report success")
	_, present := al.SessionModes().Get("session_does_not_exist")
	assert.False(t, present, "and the in-memory store must not claim an OFF that was not kept")
}

// A8 (B13): a chat closed after 30 minutes idle (CloseSession) keeps a stored
// OFF; reopening it, the ask tool call still prompts although the global
// default is ON.
func TestPersistAutoApprove_A8_IdleCloseKeepsStoredOff(t *testing.T) {
	cfg := persistCfg(t, true)
	al, stubs := persistLoopAt(t, cfg)
	t.Cleanup(al.Close)
	chat := persistNewChat(t, al)
	off := false
	setChatAutoApprove(t, al, chat, &off)

	al.CloseSession(chat, "idle")

	v, ok := al.SessionModes().Get(chat)
	assert.True(t, ok, "an idle close must keep the stored OFF in the store")
	assert.False(t, v)
	assert.False(t, al.SessionAutoApprove(chat), "resolved Auto-approve stays OFF after the idle close")
	prompts, _, _ := persistRunTurn(t, al, stubs, chat)
	assert.Equal(t, 1, prompts, "reopened chat: the ask tool call prompts although the global default is ON")
}

// A9 (B13): a per-chat ON still ends with the close: back to the global
// default (OFF here, so a kept ON would run the tool unprompted).
func TestPersistAutoApprove_A9_IdleCloseEndsOn(t *testing.T) {
	cfg := persistCfg(t, false)
	al, stubs := persistLoopAt(t, cfg)
	t.Cleanup(al.Close)
	chat := persistNewChat(t, al)
	on := true
	setChatAutoApprove(t, al, chat, &on)
	require.True(t, al.SessionAutoApprove(chat), "SETUP: ON loosens past the global OFF")

	al.CloseSession(chat, "idle")

	_, ok := al.SessionModes().Get(chat)
	assert.False(t, ok, "a per-chat ON ends with the close")
	assert.False(t, al.SessionAutoApprove(chat), "back to the global default (OFF)")
	prompts, _, _ := persistRunTurn(t, al, stubs, chat)
	assert.Equal(t, 1, prompts, "reopened chat prompts: the ON did not survive the close")
}
