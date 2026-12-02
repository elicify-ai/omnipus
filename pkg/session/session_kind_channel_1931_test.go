package session_test

// #1931 T-01: exact FR-001 / DS-1 oracle, derived before implementation.
// Team-lead deviation: a missing method fails at runtime, not package compile.
// GREEN and mutation proof are deferred to CHECK.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func TestOutsideReplyAddress_Table(t *testing.T) {
	cases := []struct {
		name, kind, place, peer, instance   string
		wantChannel, wantChat, wantInstance string
		ok                                  bool
	}{
		{"01_main_empty", "main", "", "", "", "", "", "", false},
		{"02_legacy_main_label", "main", "main", "", "", "", "", "", false},
		{"03_scheduled_label", "scheduled", "scheduled", "", "", "", "", "", false},
		{"04_scheduled_empty", "scheduled", "", "", "", "", "", "", false},
		{"05_verifier_label", "verifier", "verifier", "", "", "", "", "", false},
		{"06_task_label", "task", "system", "", "", "", "", "", false},
		{"07_task_web", "task", "webchat", "", "", "", "", "", false},
		{"08_heartbeat_label", "heartbeat", "heartbeat", "", "", "", "", "", false},
		{"09_delegate", "delegate", "", "", "", "", "", "", false},
		{"10_chat_web", "chat", "webchat", "", "", "", "", "", false},
		{"11_chat_legacy", "chat", "main", "", "", "", "", "", false},
		{"12_connector", "channel", "telegram", "peer-9", "telegram.1", "telegram", "peer-9", "telegram.1", true},
		{"13_missing_peer", "channel", "telegram", "", "telegram", "", "", "", false},
		{"14_webchat_peer", "channel", "webchat", "peer-web", "webchat.1", "", "", "", false},
		{"15_empty_place_peer", "channel", "", "peer-x", "", "", "", "", false},
		{"16_main_with_peer", "main", "telegram", "peer-9", "telegram.1", "", "", "", false},
		{"17_whitespace_peer", "channel", "telegram", "   ", "telegram", "", "", "", false},
		{"18_trim", "channel", "  telegram ", " peer-9 ", "telegram.1", "telegram", "peer-9", "telegram.1", true},
		{"19_no_instance", "channel", "telegram", "peer-9", "", "telegram", "peer-9", "", true},
		{"20_nil", "", "", "", "", "", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var meta *session.UnifiedMeta
			if tc.kind != "" {
				store, err := session.NewUnifiedStore(t.TempDir())
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, store.Close()) })
				seed, err := store.NewSession(session.UnifiedSessionType(tc.kind), "", "mia")
				require.NoError(t, err)
				path := filepath.Join(store.BaseDir(), seed.ID, "meta.json")
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				var fields map[string]any
				require.NoError(t, json.Unmarshal(raw, &fields))
				fields["channel"], fields["peer_id"], fields["instance_id"] = tc.place, tc.peer, tc.instance
				raw, err = json.Marshal(fields)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(path, raw, 0o600))
				cold, err := session.NewUnifiedStore(store.BaseDir())
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, cold.Close()) })
				meta, err = cold.GetMeta(seed.ID)
				require.NoError(t, err)
			}
			outside, implemented := any(meta).(interface {
				OutsideReplyAddress() (channel, chatID, instanceID string, ok bool)
			})
			if !implemented {
				t.Fatal("BLOCKED: OutsideReplyAddress missing")
			}
			channel, chat, instance, ok := outside.OutsideReplyAddress()
			require.Equal(t, tc.ok, ok, "FR-001: eligibility")
			require.Equal(t, [3]string{tc.wantChannel, tc.wantChat, tc.wantInstance}, [3]string{channel, chat, instance}, "FR-001: exact tuple, including empty strings on refusal")
		})
	}
}
