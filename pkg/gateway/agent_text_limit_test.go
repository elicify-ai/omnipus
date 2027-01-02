package gateway

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
)

func TestRESTAgentTextLimit(t *testing.T) {
	const limit = 1 << 20
	// JSON decoding replaces each invalid byte with a three-byte UTF-8 character.
	large := strings.Repeat("\xff", 400000)
	exact := strings.Repeat("\xff", 349525) + "a"
	want := strings.Repeat("\uFFFD", 349525) + "a"
	require.Len(t, want, limit)
	// The existing request body limit returns 413 independently of the store check.
	oversizedBody := strings.Repeat("x", limit+1)
	refusal := map[string]any{"field": "soul", "error": "soul is too long: the limit is 1 MiB (1,048,576 bytes). Shorten the text and save again."}

	t.Run("create", func(t *testing.T) {
		api := buildExecutorTestAPI(t)
		before := createBoundaryRoster(t, api)
		agentDirs := filepath.Join(api.homePath, "agents")
		dirs, err := filepath.Glob(filepath.Join(agentDirs, "*"))
		require.NoError(t, err)
		checkUnchanged := func() {
			t.Helper()
			require.Equal(t, before, createBoundaryRoster(t, api))
			after, globErr := filepath.Glob(filepath.Join(agentDirs, "*"))
			require.NoError(t, globErr)
			require.Equal(t, dirs, after)
		}
		body := func(soul string) string {
			return `{"name":"Boundary","type":"Main","soul":"` + soul + `"}`
		}
		require.Less(t, len(body(large)), limit)
		rec := postCreateAgent(api, body(large))
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, refusal, decodeObject(t, rec.Body.Bytes()))
		checkUnchanged()

		rec = postCreateAgent(api, body(oversizedBody))
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		checkUnchanged()

		rec = postCreateAgent(api, body(exact))
		require.Equal(t, http.StatusCreated, rec.Code)
		created := decodeAgentResp(t, rec.Body.Bytes())
		state, err := agentstore.New(api.homePath).ReadState(created.Id)
		require.NoError(t, err)
		require.Equal(t, want, state.Soul)
	})

	t.Run("update", func(t *testing.T) {
		api := buildExecutorTestAPI(t)
		store := agentstore.New(api.homePath)
		const id = "test-agent"
		before, err := store.ReadRaw(id)
		require.NoError(t, err)
		body := func(soul string) string {
			return `{"revision":"` + before.Revision + `","description":"changed","soul":"` + soul + `"}`
		}
		require.Less(t, len(body(large)), limit)
		rec := putAgent(t, api, id, body(large))
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, refusal, decodeObject(t, rec.Body.Bytes()))
		after, err := store.ReadRaw(id)
		require.NoError(t, err)
		require.Equal(t, before, after)

		rec = putAgent(t, api, id, body(oversizedBody))
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		after, err = store.ReadRaw(id)
		require.NoError(t, err)
		require.Equal(t, before, after)

		rec = putAgent(t, api, id, body(exact))
		require.Equal(t, http.StatusOK, rec.Code)
		state, err := store.ReadState(id)
		require.NoError(t, err)
		require.Equal(t, want, state.Soul)
	})
}
