package systools_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/entity"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

func TestAgentToolTextLimit(t *testing.T) {
	systools.UseNameKeyedAgentIDsForTest(t)
	deps, home := newTestDepsWithHome(t)
	store := agentstore.New(home)
	const id = "disk-bot"
	dir := filepath.Join(home, "agents", id)
	limit := strings.Repeat("x", 1<<20)
	large := limit + "x"
	checkRefusal := func(body, field string) {
		t.Helper()
		code, message := toolErrorCode(t, body)
		require.Equal(t, "INVALID_INPUT", code)
		require.Equal(t, field+" is too long: the limit is 1 MiB (1,048,576 bytes). Shorten the text and save again.", message)
	}

	create := systools.NewAgentCreateTool(deps)
	args := createNativeArgs("Disk Bot")
	args["soul"] = large
	result := create.Execute(context.Background(), args)
	require.True(t, result.IsError)
	checkRefusal(result.ForLLM, "soul")
	_, err := store.Get(id)
	require.ErrorIs(t, err, entity.ErrNotFound)
	require.NoDirExists(t, dir)

	args["soul"] = limit
	result = create.Execute(context.Background(), args)
	require.False(t, result.IsError, result.ForLLM)
	before, err := store.ReadRaw(id)
	require.NoError(t, err)
	require.Equal(t, limit, string(before.Soul.Bytes))

	update := systools.NewAgentUpdateTool(deps)
	for _, field := range []string{"soul", "agent_md"} {
		result = update.Execute(context.Background(), map[string]any{"id": id, "revision": before.Revision, field: large})
		require.True(t, result.IsError)
		checkRefusal(result.ForLLM, field)
		after, readErr := store.ReadRaw(id)
		require.NoError(t, readErr)
		require.Equal(t, before, after)
	}

	soul := strings.Repeat("y", 1<<20)
	result = update.Execute(context.Background(), map[string]any{"id": id, "revision": before.Revision, "soul": soul})
	require.False(t, result.IsError, result.ForLLM)
	revision := currentAgentRevision(t, deps, id)
	result = update.Execute(context.Background(), map[string]any{"id": id, "revision": revision, "agent_md": limit})
	require.False(t, result.IsError, result.ForLLM)
	after, err := store.ReadRaw(id)
	require.NoError(t, err)
	require.Equal(t, soul, string(after.Soul.Bytes))
	require.Equal(t, limit, string(after.AgentMD.Bytes))
}
