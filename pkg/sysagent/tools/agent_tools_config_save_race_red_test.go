// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// RED for qa-lead finding F3 (Skills & Tools #1963, round 20): the agent
// create, update and permissions tools read the live config OUTSIDE the
// config-write lock — knownToolPolicies (agent_inventory.go:111) ranges
// cfg.Sandbox.ToolPolicies via d.GetCfg() with no lock — while a named
// config operation's publication (WithConfigOperation → installStoredView →
// restoreConfig, config_operation.go) rewrites that same live config. The
// behavioural requirement is the C-19 lock discipline (frozen spec
// a6fff3715): config writes run "under the config writer lock … the
// path-keyed in-process mutex", and an operation publishes "inside
// MutateConfig's callback under the already-held loop lock" — an unlocked
// read of the same live config is a data race (undefined behaviour), proven
// by the race detector, not by output assertions.
//
// Why this test exists: TestConcurrentRESTAndSysagentConfigWrite (U157,
// ta/multi/U157/) reproduces exactly this race — read side
// agent_inventory.go:117, write side restoreConfig/installStoredView — but
// only in 1 of 3 -count=3 runs: its create-only reader loop collides with
// the save's install window too rarely. This test widens the window: the
// three tools whose code paths call knownToolPolicies (create agent.go:484,
// update agent_update_adr090.go:153, permissions agent_permissions.go:139)
// read in tight loops while 250 named config saves publish. The update and
// permissions calls use format-valid ids that exist nowhere
// (validateID, deps.go:521, is format-only): their knownToolPolicies read
// happens BEFORE store.MutateState fails on the unknown id, so every call
// reaches the racing read without writing any file.
//
// Oracle: the race detector. A passing run reports no data race; a failing
// run's report must name agent_inventory.go (knownToolPolicies) on one side
// and config_operation.go (installStoredView/restoreConfig) on the other.
// A race naming any other pair is reported separately, not as F3 evidence.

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
	cfg := config.DefaultConfig()
	var mu sync.Mutex
	getCfg := func() *config.Config { return cfg }
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	deps := &systools.Deps{
		Home:               dir,
		ConfigPath:         cfgPath,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfig(&mu, getCfg),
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
