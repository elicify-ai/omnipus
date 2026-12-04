package gateway

// CA ruling 87 corrects ruling 86's unverified default-home premise. This
// separate file can travel independently of C-4: export/runtime home parity
// and the custom-home agent's own files each have a real, independent oracle.
// Import destinations are intentionally not changed or tested here.

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agenthome"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func b5HomePut(t *testing.T, home, file, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(home, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, file), []byte(body), 0o600))
}

func TestPackagesB5MemoryHomeParity(t *testing.T) {
	for _, homeKind := range []string{"default", "custom"} {
		t.Run(homeKind, func(t *testing.T) {
			api := packageAPI(t)
			t.Setenv("OMNIPUS_HOME", api.homePath)
			ac := config.AgentConfig{ID: "b5-home-agent", Name: "Writer", Type: "custom", Description: "Writes notes"}
			wantHome := filepath.Join(api.homePath, "agents", ac.ID)
			if homeKind == "custom" {
				ac.Home = t.TempDir() // outside this install's agents/<id>, deliberately
				wantHome = ac.Home
			}
			seedListedAgent(t, api, ac)
			cfg := api.agentLoop.GetConfig()
			// Ruling 87: exactly the resolver used by pkg/agent::resolveAgentHome,
			// plus an independent literal fixture path (not just two equal bugs).
			runtimeHome := agenthome.Resolve(&ac, &cfg.Agents.Defaults)
			require.Equal(t, wantHome, runtimeHome, "runtime fixture/control must resolve its declared home")
			wantRoom := filepath.Join(wantHome, ".omnipus")
			require.Equal(t, wantRoom, memrooms.ResolveAgentPrivateRoom(runtimeHome).Root)

			t.Run("export_source", func(t *testing.T) {
				got, err := (&packageExportSource{a: api}).AgentHomeDir(ac.ID)
				require.NoError(t, err)
				assert.Equal(t, wantHome, got, "CA 87: export and runtime must resolve the same folder; default-home-only export loses custom-home files/memory")
				assert.Equal(t, wantRoom, memrooms.ResolveAgentPrivateRoom(got).Root,
					"CA 86/87: memory room derives from the same home the runtime actually uses")
			})
			t.Run("host", func(t *testing.T) {
				h := &packageHost{a: api, run: &omnpkg.RunContext{Op: omnpkg.RunOpReview}}
				got, err := h.AgentHomeDir(ac.ID)
				if omnpkg.CodeOf(err) == omnpkg.CodeNotBuilt {
					t.Fatalf("BLOCKED: Host.AgentHomeDir not implemented — required by CA 86/87; %s home: %v", homeKind, err)
				}
				require.NoError(t, err)
				assert.Equal(t, wantHome, got, "CA 87: Host and runtime resolve the same folder")
			})
		})
	}
}

func TestPackagesB5CustomHomeAgentFiles(t *testing.T) {
	// Ruling 87's second named item: this goes through the landed export
	// route with memory off. Missing memory rows cannot cause this failure.
	for _, homeKind := range []string{"default", "custom"} {
		t.Run(homeKind, func(t *testing.T) {
			usePackageSeams(t)
			api := packageAPI(t)
			t.Setenv("OMNIPUS_HOME", api.homePath)
			ac := config.AgentConfig{
				ID: "b5-files-agent", Name: "Writer", Type: "custom", Description: "Writes notes",
				Model: &config.AgentModelConfig{Primary: "m-1", Provider: "openrouter"},
			}
			defaultHome := filepath.Join(api.homePath, "agents", ac.ID)
			wantHome := defaultHome
			if homeKind == "custom" {
				ac.Home = t.TempDir()
				wantHome = ac.Home
			}
			seedListedAgent(t, api, ac)
			b5HomePut(t, defaultHome, "SOUL.md", "DECOY default-home prompt\n")
			b5HomePut(t, defaultHome, "AGENT.md", "DECOY default-home instructions\n")
			const soul = "The agent's actual prompt from its declared home.\n"
			const instructions = "The agent's actual instructions from its declared home.\n"
			b5HomePut(t, wantHome, "SOUL.md", soul)
			b5HomePut(t, wantHome, "AGENT.md", instructions)
			got := callPackageExport(t, api, `{"agent_ids":["`+ac.ID+`"]}`)
			require.Equal(t, http.StatusOK, got.Code, "ruling 87: agent's own-file export is built independently of memory; body=%s", got.Body)
			_, payload, err := omnpkg.ReadPackage(bytes.NewReader(got.Body))
			require.NoError(t, err, "inspect actual exported payload, not the review's claim")
			prefix := "omnipus/agents/" + ac.ID + "/"
			assert.Equal(t, []byte(soul), payload[prefix+"SOUL.md"],
				"CA 87: a custom-home agent's own SOUL.md comes from its custom home, never agents/<id> decoy")
			assert.Equal(t, []byte(instructions), payload[prefix+"AGENT.md"],
				"CA 87: a custom-home agent's own AGENT.md comes from its custom home, never agents/<id> decoy")
		})
	}
}
