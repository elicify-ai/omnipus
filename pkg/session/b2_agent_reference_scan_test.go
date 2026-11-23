package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// B2-S-125/P2 positive control: the live writer must publish the identity
// before NewSession returns; no explicit flush or restart is permitted here.
func TestB2LiveSessionIdentityIsImmediate(t *testing.T) {
	base := filepath.Join(t.TempDir(), "sessions")
	store, err := NewUnifiedStore(base)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	meta, err := store.NewSession(SessionTypeChat, "webchat", "b2-agent")
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(base, meta.ID, "meta.json"))
	require.NoError(t, err, "P2: real identity already exists before flush")
	var identity map[string]any
	require.NoError(t, json.Unmarshal(raw, &identity))
	require.Equal(t, []any{"b2-agent"}, identity["agent_ids"])
	require.NoError(t, store.DeleteSession(meta.ID))
	require.NoFileExists(t, filepath.Join(base, meta.ID, "meta.json"))
}

func TestB2ScanAgentReferences(t *testing.T) {
	for _, kind := range []string{"live_session", "deleted_session", "unrelated_session", "malformed_among_readable", "missing_identity", "absent_base_no_creation"} {
		t.Run(kind, func(t *testing.T) {
			base := filepath.Join(t.TempDir(), "sessions")
			if kind != "absent_base_no_creation" {
				store, err := NewUnifiedStore(base)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, store.Close()) })
				agent := "b2-agent"
				if kind == "unrelated_session" || kind == "malformed_among_readable" {
					agent = "other-agent"
				}
				meta, err := store.NewSession(SessionTypeChat, "webchat", agent)
				require.NoError(t, err)
				require.FileExists(t, filepath.Join(base, meta.ID, "meta.json"))
				if kind == "deleted_session" {
					require.NoError(t, store.DeleteSession(meta.ID))
				}
				if kind == "missing_identity" {
					require.NoError(t, os.Remove(filepath.Join(base, meta.ID, "meta.json")))
				}
				if kind == "malformed_among_readable" {
					bad, err := store.NewSession(SessionTypeChat, "webchat", "unrelated")
					require.NoError(t, err)
					require.NoError(t, os.WriteFile(filepath.Join(base, bad.ID, "meta.json"), []byte("{"), 0o600))
				}
			}
			t.Fatalf("BLOCKED: session.ScanAgentReferences(baseDir, agentID) not implemented — required by B2-S-125 DB2-21; %s expects found=%t complete=%t with no store constructed by the scanner and no disk writes", kind, kind == "live_session", kind != "malformed_among_readable" && kind != "missing_identity" && kind != "absent_base_no_creation")
		})
	}
}
