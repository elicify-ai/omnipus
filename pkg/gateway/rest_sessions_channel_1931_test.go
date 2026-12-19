package gateway

// #1931 T-21/T-23. Spec FR-010/011/014, Scenarios 12/13.
// Use the production REST handler and generated response carriers.
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func set1931StoredChannel(t *testing.T, store *session.UnifiedStore, id, place string) {
	t.Helper()
	path := filepath.Join(store.BaseDir(), id, "meta.json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	fields["channel"], err = json.Marshal(place)
	require.NoError(t, err)
	raw, err = json.Marshal(fields)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	// Test data construction only: evict so the next real read sees disk,
	// rather than silently continuing with the pre-seed cached identity.
	store.EvictSessionMeta(id)
	meta, err := store.GetMeta(id)
	require.NoError(t, err)
	require.Equal(t, place, meta.Channel, "SETUP: legacy label is really loaded")
}

func list1931Sessions(t *testing.T, api *restAPI) generated.SessionPage {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions?limit=100", nil)
	api.HandleSessions(w, r)
	require.Equal(t, http.StatusOK, w.Code, "GET /sessions: %s", w.Body.String())
	var page generated.SessionPage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	require.Nil(t, page.PartialErrors, "a degraded list is not proof of correct mapping")
	return page
}

func TestSessionList1931_ChannelIsStoredPlace(t *testing.T) { // T-21: Sc 13's four rows.
	for _, name := range []string{"new_main", "unscripted_legacy_main", "telegram", "web_chat"} {
		t.Run(name, func(t *testing.T) {
			s := newSendOriginSrv(t, &restMockProvider{})
			api := &restAPI{agentLoop: s.al, homePath: s.home}
			(&u1Env{home: s.home}).seedWorkspace(t, "default", true, "mia")
			store := s.al.GetSessionStore()
			var meta *session.UnifiedMeta
			var err error
			var wantPlace string
			var wantKind session.UnifiedSessionType
			switch name {
			case "new_main", "unscripted_legacy_main":
				meta, err = store.GetOrCreateMainSession("default", "mia")
				wantKind = session.SessionTypeMain
				if name == "unscripted_legacy_main" {
					wantPlace = "main"
				}
			case "telegram":
				meta, err = store.NewChannelSession("telegram", "telegram.1", "peer-9", "mia", "1931 connector")
				wantPlace, wantKind = "telegram", session.SessionTypeChannel
			case "web_chat":
				meta, err = store.NewSession(session.SessionTypeChat, "webchat", "mia")
				wantPlace, wantKind = "webchat", session.SessionTypeChat
			}
			require.NoError(t, err)
			if name == "unscripted_legacy_main" {
				set1931StoredChannel(t, store, meta.ID, "main")
			}
			var matches []generated.Session
			for _, row := range list1931Sessions(t, api).Sessions {
				if row.Id == meta.ID {
					matches = append(matches, row)
				}
			}
			require.Len(t, matches, 1, "created session must actually be listed once")
			require.Equal(t, wantPlace, matches[0].Channel, "FR-014: new Main has no place; legacy label is not read-time cleaned")
			require.Equal(t, string(wantKind), string(matches[0].Type), "list does not repurpose type")
			cold, err := session.NewUnifiedStore(store.BaseDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, cold.Close()) })
			after, err := cold.GetMeta(meta.ID)
			require.NoError(t, err)
			require.Equal(t, wantPlace, after.Channel, "FR-011: list never rewrites the stored place")
			require.Equal(t, wantKind, after.Type)
		})
	}
}

func TestSessionCreate1931_RESTChatStoresWebchat(t *testing.T) { // T-23, DS-3 row 9 controls.
	for _, tc := range []struct {
		name, body string
		kind       session.UnifiedSessionType
	}{
		{"chat_without_type", `{"agent_id":"mia","workspace_id":""}`, session.SessionTypeChat},
		{"task", `{"agent_id":"mia","workspace_id":"","type":"task"}`, session.SessionTypeTask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSendOriginSrv(t, &restMockProvider{})
			api := &restAPI{agentLoop: s.al, homePath: s.home}
			w := createSessionWithKey(t, api, tc.body)
			require.Equal(t, http.StatusCreated, w.Code, "POST /sessions: %s", w.Body.String())
			var created generated.Session
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
			require.NotEmpty(t, created.Id)
			require.Equal(t, "webchat", created.Channel)
			require.Equal(t, string(tc.kind), string(created.Type))
			store := s.al.GetSessionStore()
			raw, err := os.ReadFile(filepath.Join(store.BaseDir(), created.Id, "meta.json"))
			require.NoError(t, err)
			var identity map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &identity))
			require.Contains(t, identity, "channel")
			var place string
			require.NoError(t, json.Unmarshal(identity["channel"], &place))
			require.Equal(t, "webchat", place, "FR-010: REST task is not an engine-created task")
			cold, err := session.NewUnifiedStore(store.BaseDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, cold.Close()) })
			meta, err := cold.GetMeta(created.Id)
			require.NoError(t, err)
			require.Equal(t, "webchat", meta.Channel)
			require.Equal(t, tc.kind, meta.Type)
			var found []generated.Session
			for _, row := range list1931Sessions(t, api).Sessions {
				if row.Id == created.Id {
					found = append(found, row)
				}
			}
			require.Len(t, found, 1)
			require.Equal(t, "webchat", found[0].Channel)
			require.Equal(t, string(tc.kind), string(found[0].Type))
		})
	}
}
