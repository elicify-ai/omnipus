// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// A GUARD for the MutateConfig contract (Skills & Tools #1963; qa-lead
// finding F3, rounds 20-21). The coordinator ruling on round 22 settled F3 as
// a TEST-FIXTURE defect, not a production defect: production wires
// Deps.MutateConfig to AgentLoop.MutateConfig (pkg/gateway/gateway.go), whose
// mutateConfigLocked (pkg/agent/loop_config.go::mutateConfigLocked) deep-clones
// the config, runs fn on the clone and publishes by pointer swap — so
// installStoredView/restoreConfig only ever write a private clone, and the
// unlocked knownToolPolicies read (agent_inventory.go:117) of an earlier
// GetCfg pointer is race-free. This test keeps that settlement guarded: if the
// fixture (testMutateConfig, agent_test.go) regresses to handing fn the live
// pointer, or any code path starts mutating a config object a GetCfg caller
// already holds, the race detector fires here again.
//
// History: committed red as 2b47a3beb against the then-current fixture; the
// fixture now follows the contract (clone, fn on the clone, publish) and the
// test passes at -race -count=3. It stays as the contract's regression guard.
//
// Shape: the three tools whose code paths call knownToolPolicies (create
// agent.go:484, update agent_update_adr090.go:153, permissions
// agent_permissions.go:139) read in tight loops while 250 named config saves
// publish. The update and permissions calls use format-valid ids that exist
// nowhere (validateID, deps.go:521, is format-only): their knownToolPolicies
// read happens BEFORE store.MutateState fails on the unknown id, so every call
// reaches the read without writing any file.
//
// Oracle: the race detector. A passing run reports no data race; a failing
// run's report names the racing pair — report it separately and never widen
// the fixture to absorb it. The behavioural requirement behind the contract is
// the C-19 lock discipline (frozen spec a6fff3715): an operation publishes
// "inside MutateConfig's callback under the already-held loop lock", and
// readers take GetConfig's lock when they acquire the pointer.

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

func TestAgentTools_KnownPoliciesReads_ConcurrentWithNamedConfigSave(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	src, getCfg := newTestCfgSource(config.DefaultConfig())
	deps := &systools.Deps{
		Home:               dir,
		ConfigPath:         cfgPath,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfig(src),
		UpdateConfigLocked: cfgfile.UpdateLocked(cfgPath, getCfg),
		CredStore:          nil,
	}
	createTool := systools.NewAgentCreateTool(deps)
	updateTool := systools.NewAgentUpdateTool(deps)
	permTool := systools.NewAgentPermissionsTool(deps)

	// Reach proof for the create reader: at least one create must succeed
	// (its success path runs through the knownToolPolicies read at
	// agent.go:484). The update/permissions readers reach the read by
	// construction — format-valid id, one field name, read before MutateState
	// refuses the unknown id.
	var created int32
	const minCreates = 1

	const saves = 250
	stop := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(stop)
		for i := 0; i < saves; i++ {
			_ = deps.WithConfigOperation(func(m map[string]any) error {
				setGatewayPort(m, float64(8080+i%100))
				return nil
			})
		}
	}()

	readers := []struct {
		name string
		call func()
	}{
		{"create", func() {
			n := atomic.AddInt32(&created, 1)
			createTool.Execute(context.Background(), map[string]any{
				"name":        fmt.Sprintf("race-probe-%d", n),
				"description": "test",
				"soul":        "test",
				"model":       "test/model",
				"color":       "#6E8BA8",
			})
		}},
		{"update", func() {
			updateTool.Execute(context.Background(), map[string]any{
				"id":          "race-probe-agent",
				"revision":    "1",
				"description": "concurrent with a named config save",
			})
		}},
		{"permissions", func() {
			permTool.Execute(context.Background(), map[string]any{
				"id":                  "race-probe-agent",
				"revision":            "1",
				"tool_policy_changes": map[string]any{"bash": "ask"},
			})
		}},
	}
	for _, r := range readers {
		wg.Add(1)
		go func(name string, call func()) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					call()
				}
			}
		}(r.name, r.call)
	}
	wg.Wait()

	if got := atomic.LoadInt32(&created); got < minCreates {
		t.Fatalf("create reader never ran its success path (%d creates); the test cannot have exercised the knownToolPolicies read on agent.go:484", got)
	}
}
