package tools

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// At the tool boundary, the exact same instance must describe
// itself independently of the selection and must re-read it for every call.
// This does not exercise production agent registration.
func TestLaneB22310CreateImageReadsSelectionOnEveryCallWithoutChangingItsOffer(t *testing.T) {
	a := a1NewRig(t)
	a.choice = nil
	tool := NewCreateImageTool(a.deps)
	name, description, params := tool.Name(), tool.Description(), tool.Parameters()
	require.Equal(t, "create_image", name)
	require.Contains(t, description, "Create a picture")
	require.Equal(t, []string{"prompt"}, params["required"])
	require.Zero(t, a.settingReads, "metadata must not consult whether a model was chosen")

	a1Failure(t, tool.Execute(a.ctx, a.args()), "not_set_up", a1NoModel, a1BeforeMessage("not_set_up"))
	a.noSend(0, 0)

	const newModel = "newly-selected-picture-model"
	a.choice = &config.ImageCreationModel{Provider: a1Provider, Model: newModel}
	require.Equal(t, name, tool.Name())
	require.Equal(t, description, tool.Description())
	require.Equal(t, params, tool.Parameters())
	require.Equal(t, 1, a.settingReads, "only the first Execute should have consulted the setting")
	res := tool.Execute(a.ctx, a.args())
	require.NotNil(t, res)
	require.False(t, res.IsError, res.ForLLM)
	require.NotNil(t, res.CreatedPicture)
	require.Len(t, a.requests, 1)
	require.Equal(t, newModel, a.requests[0].Model)
	require.Len(t, a.records, 1)
	require.Equal(t, newModel, a.records[0].Model)

	a.choice = nil
	a1Failure(t, tool.Execute(a.ctx, a.args()), "not_set_up", a1NoModel, a1BeforeMessage("not_set_up"))
	require.Len(t, a.requests, 1, "clearing the pair must prevent a second picture request")
	require.Len(t, a.records, 1, "clearing the pair must not add another picture record")
	require.Equal(t, 1, a.built)
	require.Equal(t, 3, a.settingReads)
	require.Equal(t, description, tool.Description())
	require.Equal(t, params, tool.Parameters())
}
