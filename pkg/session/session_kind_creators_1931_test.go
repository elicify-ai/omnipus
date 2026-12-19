package session_test

// #1931 T-05/T-06. Oracles: spec FR-009/010, DS-3 rows 1..5,8.
// Separate external test source lets RED run these assertions without T-01's
// intentionally missing method masking them. No build tags or exclusions.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func kind1931AssertStoredPlace(t *testing.T, store *session.UnifiedStore, id, want string, kind session.UnifiedSessionType) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(store.BaseDir(), id, "meta.json"))
	require.NoError(t, err)
	var identity map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &identity))
	var channel string
	require.Contains(t, identity, "channel", "place remains an explicit stored string")
	require.NoError(t, json.Unmarshal(identity["channel"], &channel))
	require.Equal(t, want, channel, "FR-009/010: raw identity channel")
	cold, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cold.Close()) })
	meta, err := cold.GetMeta(id)
	require.NoError(t, err)
	require.Equal(t, want, meta.Channel, "cold GetMeta channel")
	require.Equal(t, kind, meta.Type, "kind must not change with place")
}

func TestNewSessions_KindOnlyCreatorsStoreEmptyChannel(t *testing.T) {
	cases := []struct {
		name   string
		kind   session.UnifiedSessionType
		create func(*session.UnifiedStore) (*session.UnifiedMeta, error)
	}{
		{"main", session.SessionTypeMain, func(s *session.UnifiedStore) (*session.UnifiedMeta, error) {
			return s.GetOrCreateMainSession("ws-1931", "mia")
		}},
		{"scheduled_new", session.SessionTypeScheduled, func(s *session.UnifiedStore) (*session.UnifiedMeta, error) { return s.NewScheduledSession("mia") }},
		{"scheduled_get_or_create_new", session.SessionTypeScheduled, func(s *session.UnifiedStore) (*session.UnifiedMeta, error) {
			return s.GetOrCreateScheduledSession("schedule-1931", "mia")
		}},
		{"scheduled_get_or_create_reused", session.SessionTypeScheduled, func(s *session.UnifiedStore) (*session.UnifiedMeta, error) {
			first, err := s.GetOrCreateScheduledSession("schedule-1931", "mia")
			if err != nil {
				return nil, err
			}
			second, err := s.GetOrCreateScheduledSession("schedule-1931", "mia")
			if err == nil {
				require.Equal(t, first.ID, second.ID, "DS-3 row 4 must reuse the same session")
			}
			return second, err
		}},
		{"verifier", session.SessionTypeVerifier, func(s *session.UnifiedStore) (*session.UnifiedMeta, error) { return s.NewVerifierSession("mia") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, err := session.NewUnifiedStore(t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			meta, err := tc.create(store)
			require.NoError(t, err)
			kind1931AssertStoredPlace(t, store, meta.ID, "", tc.kind)
		})
	}
}

func TestNewSessions_UnchangedCreatorsKeepChannel(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	meta, err := store.NewChannelSession("telegram", "telegram.1", "peer-9", "mia", "connector control")
	require.NoError(t, err)
	kind1931AssertStoredPlace(t, store, meta.ID, "telegram", session.SessionTypeChannel)
	cold, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cold.Close()) })
	got, err := cold.GetMeta(meta.ID)
	require.NoError(t, err)
	require.Equal(t, "peer-9", got.PeerID)
	require.Equal(t, "telegram.1", got.InstanceID)
}
