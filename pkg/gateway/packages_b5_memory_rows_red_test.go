package gateway

// C-4, CA 55/62/83/85: the names are server data, not frontend guesses.
// Spec: spec-b5-memory.md B5-01/06/26, B5-T06; generated wire types only.
// Real registered routes are exercised; neither kind nor capture is mocked.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func b5MemoryRowsGateway(t *testing.T, ownerType string) (*restAPI, string, string, string) {
	t.Helper()
	usePackageSeams(t)
	api := packageAPI(t)
	t.Setenv("OMNIPUS_HOME", api.homePath)
	id, name := "b5-writer", "Agent memory"
	room := filepath.Join(api.homePath, "agents", id, ".omnipus")
	if ownerType == "agent" {
		seedListedAgent(t, api, config.AgentConfig{
			ID: id, Name: "Writer", Type: "custom", Description: "Writes notes",
			Model: &config.AgentModelConfig{Primary: "m-1", Provider: "openrouter"},
		})
	} else {
		id, name = "b5-workspace", "Shared memory"
		require.NoError(t, workspace.SaveRecord(api.homePath, workspace.Workspace{
			ID: id, Name: "Acme", Status: "active", CoreTeam: []string{},
		}))
		require.NoError(t, workspace.SaveDelegation(api.homePath, id, []workspace.DelegationEdge{}))
		require.NoError(t, workspace.WriteInstructions(api.homePath, id, "# Acme\n"))
		room = filepath.Join(api.homePath, "workspaces", id, ".omnipus")
	}
	require.NoError(t, os.MkdirAll(filepath.Join(room, "memories"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(room, "memories", "n1.md"),
		[]byte("---\nid: n1\ntitle: Saved fact\ntype: fact\ntags: []\nconfidence: 0.5\nstatus: active\nsupersedes: \"\"\nauthor: b5-writer\nborn_in: \"\"\n---\nA remembered fact.\n"), 0o600))
	return api, id, ownerType + ":" + id, name
}

func TestPackagesB5MemoryRows(t *testing.T) {
	for _, ownerType := range []string{"agent", "workspace"} {
		t.Run(ownerType, func(t *testing.T) {
			t.Run("export_plan", func(t *testing.T) {
				api, id, ownerRef, wantName := b5MemoryRowsGateway(t, ownerType)
				body := `{"scope":"agents","agent_ids":["` + id + `"],"types":["memory"]}`
				if ownerType == "workspace" {
					body = `{"scope":"workspace","agent_ids":[],"roots":[{"type":"workspace","id":"` + id + `"}],"types":["memory"]}`
				}
				got := callPackagePlanCreate(t, api, body)
				if got.Code == http.StatusNotImplemented ||
					(got.Code == http.StatusBadRequest && (strings.Contains(string(got.Body), "not accepted yet") ||
						strings.Contains(string(got.Body), `scope is required`))) {
					t.Fatalf("BLOCKED: memory-aware export-plan route not implemented — required by B5-T06/CA 83/85; HTTP %d: %s", got.Code, got.Body)
				}
				require.Equal(t, http.StatusCreated, got.Code, "B5-T06: real memory-selected review; body=%s", got.Body)
				var plan gen.PackageExportPlan
				require.NoError(t, json.Unmarshal(got.Body, &plan))
				require.NotNil(t, plan.Items, "CA 85: review must carry owned memory rows; items absent")
				var memory []gen.PackageItemRow
				ownerPosition, memoryPosition := -1, -1
				// CA 89(2): PackageExportPlan.yaml lines 218–220 orders owned
				// parts right after their owner; PackageItemRow.yaml line 6 nests them.
				for i, row := range *plan.Items {
					if row.Ref == ownerRef {
						ownerPosition = i
					}
					if row.Kind == "agent_memory" {
						memory = append(memory, row)
						memoryPosition = i
					}
				}
				require.Len(t, memory, 1, "B5-06/26: exactly one memory row for this owner; rows absent")
				row := memory[0]
				assert.Equal(t, "agent_memory:"+ownerRef, row.Ref)
				assert.Equal(t, ownerRef, row.SourceId)
				require.NotNil(t, row.Owner, "CA 55/89(2): owned child, never a root")
				assert.Equal(t, ownerRef, *row.Owner, "CA 89(2): memory row names its actual owner ref")
				assert.Equal(t, wantName, row.Name, "CA 83/85: PackageItemRow.name is owner-dependent server wording")
				assert.Equal(t, "export", string(row.Action))
				require.GreaterOrEqual(t, ownerPosition, 0, "owner row must also be present")
				assert.Equal(t, ownerPosition+1, memoryPosition,
					"CA 89(2)/PackageExportPlan.items: memory row is right after its owner")
			})

			t.Run("catalog", func(t *testing.T) {
				api, _, ownerRef, wantName := b5MemoryRowsGateway(t, ownerType)
				got := serveRegisteredPackage(t, api, packageAuthRequest(t, http.MethodGet, "/api/v1/packages/catalog", nil))
				if got.Code == http.StatusNotImplemented {
					t.Fatalf("BLOCKED: package catalog not implemented — required by CA 83/85; HTTP %d: %s", got.Code, got.Body)
				}
				require.Equal(t, http.StatusOK, got.Code, "real package catalog; body=%s", got.Body)
				var catalog gen.PackageCatalog
				require.NoError(t, json.Unmarshal(got.Body, &catalog))
				count := 0
				for _, item := range catalog.Items {
					if item.Ref != "agent_memory:"+ownerRef {
						continue
					}
					count++
					assert.Equal(t, "agent_memory", item.Kind)
					assert.Equal(t, ownerRef, item.Id)
					require.NotNil(t, item.Owner, "CA 55: memory catalog row has an owner")
					assert.Equal(t, ownerRef, *item.Owner)
					assert.Equal(t, wantName, item.Name, "CA 83/85: catalog items[].name is not the owner's name or generic Memory")
					assert.True(t, item.Exportable)
				}
				assert.Equal(t, 1, count, "CA 85: exactly one named memory catalog child; rows absent")
			})
		})
	}
}
