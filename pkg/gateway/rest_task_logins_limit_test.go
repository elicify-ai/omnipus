// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// The contract allows 20 approved website logins for a task. One more is refused,
// with and without the check of requests against the contract, and the list of
// tasks stays readable for a client that checks answers against it.
func TestTaskLogins_AtMostTwentyForOneTask(t *testing.T) {
	const most = 20 // maxItems in Task, TaskCreateRequest and TaskUpdateRequest
	for _, checked := range []bool{false, true} {
		t.Run(fmt.Sprintf("requests checked %t", checked), func(t *testing.T) {
			api, wsID := parityS051RestAPI(t)
			api.agentLoop.GetConfig().Gateway.ValidateInbound = checked
			require.Equal(t, checked, api.agentLoop.GetConfig().Gateway.ValidateInbound)

			references := make([]string, 0, most+1)
			for i := range most + 1 {
				references = append(references, parityS051SeedLogin(t, api, parityS051AgentA, wsID, fmt.Sprintf("login %d", i)))
			}
			create := func(title string, count int) (status int, body string) {
				names, err := json.Marshal(references[:count])
				require.NoError(t, err)
				w := parityS051Do(t, api, http.MethodPost, "/api/v1/tasks", fmt.Sprintf(
					`{"title":%q,"action":"llm","workspace_id":%q,"prompt":"do it","agent_id":%q,"approved_login_references":%s,%s}`,
					title, wsID, parityS051AgentA, names, minimalCriteriaDodJSON), "person")
				return w.Code, w.Body.String()
			}
			change := func(id, title string, count int) (status int, body string) {
				names, err := json.Marshal(references[:count])
				require.NoError(t, err)
				w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id, fmt.Sprintf(
					`{"title":%q,"approved_login_references":%s}`, title, names), "person")
				return w.Code, w.Body.String()
			}
			refused := func(status int, body string) {
				t.Helper()
				require.Equal(t, http.StatusBadRequest, status, "one too many is refused; got: %s", body)
				if !checked { // otherwise the contract's own words come first
					require.Contains(t, body, "At most 20 website logins can be approved for one task. Nothing was saved.")
				}
			}

			refused(create("too many", most+1))
			tasks, err := api.taskStore.List(task.Filter{})
			require.NoError(t, err)
			require.Empty(t, tasks, "the refused task was not created")

			status, body := create("full", most)
			require.Equal(t, http.StatusCreated, status, "20 are possible in a new task; got: %s", body)

			id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "changed later", "")
			refused(change(id, "renamed", most+1))
			unchanged, err := api.taskStore.Get(id)
			require.NoError(t, err)
			require.Equal(t, "changed later", unchanged.Title, "a refused change changes nothing")
			require.Empty(t, unchanged.ApprovedLogins)
			status, body = change(id, "renamed", most)
			require.Equal(t, http.StatusOK, status, "20 are possible in a change; got: %s", body)

			w := parityS051Do(t, api, http.MethodGet, "/api/v1/tasks", "", "person")
			require.Equal(t, http.StatusOK, w.Code, "got: %s", w.Body.String())
			var listed []json.RawMessage
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed), "got: %s", w.Body.String())
			require.Len(t, listed, 2)
			for _, raw := range listed {
				message, broken := validateBodyAgainstSchema("Task", raw)
				require.False(t, broken, "the contract's Task can be used: %s", message)
				require.Empty(t, message, "a client that checks the answer can read it")
				var read struct {
					ApprovedLogins []json.RawMessage `json:"approved_logins"`
				}
				require.NoError(t, json.Unmarshal(raw, &read))
				require.Len(t, read.ApprovedLogins, most)
			}
		})
	}
}
