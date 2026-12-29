package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

func imageCallUsageAppend(t *testing.T, s *session.UnifiedStore, id, model string, usage images.Usage) {
	t.Helper()
	method := reflect.ValueOf(s).MethodByName("AppendImageCall")
	if !method.IsValid() {
		t.Fatal("BLOCKED: UnifiedStore.AppendImageCall not implemented — required by #2310 T-48 / FR-42")
	}
	require.Equal(t, 3, method.Type().NumIn())
	require.Equal(t, 1, method.Type().NumOut())
	require.Equal(t, reflect.TypeFor[error](), method.Type().Out(0))
	require.Equal(t, reflect.Struct, method.Type().In(2).Kind())
	call := reflect.New(method.Type().In(2)).Elem()
	for name, value := range map[string]any{"AgentID": "mia", "Provider": "openrouter", "Model": model, "Usage": usage} {
		field := call.FieldByName(name)
		require.True(t, field.CanSet(), "ImageCall.%s", name)
		require.Equal(t, reflect.TypeOf(value), field.Type(), "ImageCall.%s", name)
		field.Set(reflect.ValueOf(value))
	}
	out := method.Call([]reflect.Value{reflect.ValueOf(t.Context()), reflect.ValueOf(id), call})
	require.True(t, out[0].IsNil(), "AppendImageCall(%q): %v", model, out[0].Interface())
}

// T-48 / FR-42: check real Usage, chat details and get_usage using the
// same store reopened after the writer's AgentLoop has been closed.
func TestLaneB22310ImageCallCountAgreesAcrossUsageSurfacesAfterRestart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	newLoop := func(t *testing.T) *agent.AgentLoop {
		t.Helper()
		cfg := &config.Config{Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "usage-chat-fixture"}, MaxTokens: 1024,
		}, List: []config.AgentConfig{{ID: "mia", Name: "Mia"}}}}
		coverFixedSkillRow(cfg)
		msgBus := bus.NewMessageBus()
		t.Cleanup(msgBus.Close)
		return mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	}
	const mixedModel, picturesOnly, chatOnly = "picture-mixed", "picture-only", "chat-only"
	var sid, baseDir string
	if !t.Run("write_and_close", func(t *testing.T) {
		al := newLoop(t)
		store := al.GetSessionStore()
		baseDir = store.BaseDir()
		m, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		sid = m.ID
		u25RecordAssistantTokens(t, store, sid, "mia", mixedModel, 900)
		u25RecordAssistantTokens(t, store, sid, "mia", chatOnly, 100)
		imageCallUsageAppend(t, store, sid, mixedModel, images.Usage{})
		in, out, total := 10, 20, 25
		imageCallUsageAppend(t, store, sid, mixedModel, images.Usage{Input: &in, Output: &out, Total: &total})
		imageCallUsageAppend(t, store, sid, picturesOnly, images.Usage{})
	}) {
		return
	}
	al := newLoop(t)
	store := al.GetSessionStore()
	require.Equal(t, baseDir, store.BaseDir(), "restart must open the original on-disk store")
	api := &restAPI{agentLoop: al, homePath: home}

	usage := httptest.NewRecorder()
	api.HandleTokenStats(usage, httptest.NewRequest(http.MethodGet, "/api/v1/stats/tokens?period=all", nil))
	require.Equal(t, http.StatusOK, usage.Code, usage.Body.String())
	var summary gen.TokenUsageSummary
	require.NoError(t, json.Unmarshal(usage.Body.Bytes(), &summary))
	require.NotNil(t, summary.ByModel)
	require.Len(t, summary.Agents, 1)
	require.Equal(t, "mia", summary.Agents[0].AgentId)
	require.Equal(t, 1025, summary.Agents[0].TokensTotal)
	require.NotNil(t, summary.Agents[0].ByModel)

	detail := httptest.NewRecorder()
	api.getSession(detail, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid, nil), sid)
	require.Equal(t, http.StatusOK, detail.Code, detail.Body.String())
	var loaded gen.SessionDetail
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &loaded))
	require.NotNil(t, loaded.Session.Stats.ByModel)
	require.Equal(t, 1025, loaded.Session.Stats.TokensTotal)
	require.Equal(t, 2, loaded.Session.Stats.MessageCount)

	// These generated maps have matching field sets; read each directly so a
	// forgotten aggregation/projection branch cannot borrow another's value.
	for _, model := range []struct {
		id              string
		total, pictures int
	}{{mixedModel, 925, 2}, {picturesOnly, 0, 1}, {chatOnly, 100, 0}} {
		u, present := (*summary.ByModel)[model.id]
		require.True(t, present, "usage model %s", model.id)
		a, present := (*summary.Agents[0].ByModel)[model.id]
		require.True(t, present, "agent usage model %s", model.id)
		d, present := (*loaded.Session.Stats.ByModel)[model.id]
		require.True(t, present, "chat details model %s", model.id)
		require.Equal(t, []int{model.total, model.total, model.total}, []int{u.Total, a.Total, d.Total})
		if model.pictures == 0 {
			require.Nil(t, u.Pictures)
			require.Nil(t, a.Pictures)
			require.Nil(t, d.Pictures)
		} else {
			for _, got := range []*int{u.Pictures, a.Pictures, d.Pictures} {
				require.NotNil(t, got, "pictures for %s", model.id)
				require.Equal(t, model.pictures, *got)
			}
		}
	}
	require.NotNil(t, summary.ByProvider)
	require.NotNil(t, loaded.Session.Stats.ByProvider)
	require.Contains(t, *summary.ByProvider, "openrouter")
	require.Contains(t, *loaded.Session.Stats.ByProvider, "openrouter")
	require.Equal(t, 25, (*summary.ByProvider)["openrouter"].Total)
	require.Equal(t, 25, (*loaded.Session.Stats.ByProvider)["openrouter"].Total)
	for _, body := range [][]byte{usage.Body.Bytes(), detail.Body.Bytes()} {
		var outer map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &outer))
		if sessionRaw, ok := outer["session"]; ok {
			var sessionDoc map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(sessionRaw, &sessionDoc))
			outer = nil
			require.NoError(t, json.Unmarshal(sessionDoc["stats"], &outer))
		}
		var provider map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(outer["by_provider"], &provider))
		require.NotEmpty(t, provider)
		for _, cell := range provider {
			require.NotContains(t, cell, "pictures", "provider cells omit the field, not just its value")
		}
	}

	tool := systools.NewUsageQueryTool(&systools.Deps{ListSessions: u25AllSessionsForUsage(al)})
	for _, tc := range []struct {
		group string
		want  map[string][]int // exact [total, pictures]
	}{
		{"model", map[string][]int{mixedModel: {925, 2}, picturesOnly: {0, 1}, chatOnly: {100, 0}}},
		{"agent", map[string][]int{"mia": {1025, 3}}},
		{"session", map[string][]int{sid: {1025, 3}}},
	} {
		t.Run(tc.group, func(t *testing.T) {
			result := tool.Execute(t.Context(), map[string]any{"period": "all", "by": tc.group})
			require.False(t, result.IsError, result.ForLLM)
			var payload map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &payload))
			var total map[string]int
			require.NoError(t, json.Unmarshal(payload["total"], &total))
			require.Contains(t, total, "pictures")
			require.Equal(t, []int{1025, 3}, []int{total["total"], total["pictures"]})
			var breakdown []map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(payload["breakdown"], &breakdown))
			byKey := make(map[string][]int)
			for _, row := range breakdown {
				var key string
				var tokens, pictures int
				require.NoError(t, json.Unmarshal(row["key"], &key))
				require.NoError(t, json.Unmarshal(row["total"], &tokens))
				require.NoError(t, json.Unmarshal(row["pictures"], &pictures), "pictures must be present even at zero")
				require.NotContains(t, byKey, key)
				byKey[key] = []int{tokens, pictures}
			}
			require.Equal(t, tc.want, byKey)
		})
	}
}
