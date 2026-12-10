package omnpkg_test

import (
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// CA155 Q3/Q4, CA156 H2/H3/H4. Reflection keeps absent production services
// loud without inventing types or preventing unrelated test collection.
func TestB8AgentKind_AccessContract(t *testing.T) {
	t.Run("Host_Agents", func(t *testing.T) {
		host := reflect.TypeOf((*omnpkg.Host)(nil)).Elem()
		method, ok := host.MethodByName("Agents")
		if !ok {
			t.Fatal("BLOCKED: omnpkg.Host.Agents() AgentAccess not implemented — required by CA155 Q3; generic agent Replace/Merge and recovery need the real store service")
		}
		require.Equal(t, "func() omnpkg.AgentAccess", method.Type.String())
		require.Equal(t, sorted(
			"ReadRaw func(string) (agentstore.RawState, error)",
			"MutateStateWithAgentMD func(string, string, func(*config.AgentConfig) error, *string, *string) (agentstore.MutationResult, error)",
			"AddAssignments func(string, string, map[string]string, []string) (agentstore.MutationResult, error)",
			"RestoreExact func(string, string, agentstore.RawState, func(string, agentstore.RawState) error) (agentstore.MutationResult, error)",
			"AgentFootprint func(string) (omnpkg.UndoParts, error)",
			"ToolPolicies func() (func(map[string]config.ToolPolicy, string) string, []string)",
			"MapAgent func([]uint8, string, omnpkg.ImportRenames) (*omnpkg.AgentPlan, error)",
		), methodSet(t, method.Type.Out(0)), "CA155/156 exact pass-through service, no copied resolver or second raw-store protocol")
	})
	t.Run("RunContext_Renames", func(t *testing.T) {
		field, ok := reflect.TypeOf(omnpkg.RunContext{}).FieldByName("Renames")
		if !ok {
			t.Fatal("BLOCKED: omnpkg.RunContext.Renames not implemented — required by CA156 H3; final all-kind renames must reach MapAgent at Write")
		}
		require.Equal(t, "omnpkg.ImportRenames", field.Type.String())
	})
	t.Run("RunContext_DestinationWorkspaceID", func(t *testing.T) {
		run := reflect.TypeOf(omnpkg.RunContext{})
		field, ok := run.FieldByName("DestinationWorkspaceID")
		require.True(t, ok, "CA159 Q2: the import destination must reach the agent kind")
		require.Equal(t, "string", field.Type.String())
		_, duplicate := run.FieldByName("JoinTargets")
		require.False(t, duplicate, "CA159 Q2: do not introduce a second join map on RunContext")
	})
	for name, signature := range map[string]string{
		"JoinTeam":  "func(string, string) (bool, error)",
		"LeaveTeam": "func(string, string, *omnpkg.UndoGuard) (omnpkg.WriteResult, error)",
	} {
		t.Run("WorkspaceAccess_"+name, func(t *testing.T) {
			method, ok := reflect.TypeOf((*omnpkg.WorkspaceAccess)(nil)).Elem().MethodByName(name)
			if !ok {
				t.Fatalf("BLOCKED: omnpkg.WorkspaceAccess.%s not implemented — required by CA159 Q4; added ownership and undo guard are decided inside the workspace lock", name)
			}
			require.Equal(t, signature, method.Type.String(), "CA159 Q4 exact membership service signature")
		})
	}
}
