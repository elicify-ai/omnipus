// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1050 reproduction, #1979 spec FR-021 / test row 9
// (environment_setup_isolated_repro), scenario "Isolated sibling installs are
// separate": two isolated siblings each run environment_setup for the same
// tool; each install lands in its own copy's installed-programs folder, kept
// beside the copy in the data folder, and never under the sibling's.

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestEnvironmentSetupIsolatedRepro1979(t *testing.T) {
	f := geRow17Loop(t)
	wireSteerCompletionDeps(t, f.al)
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("test agent is not registered")
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"bash": config.ToolPolicyAllow, "environment_setup": config.ToolPolicyAllow,
	}})

	siblings := []string{"first", "second"}
	task := func(name string) string { return "repro1050 sibling " + name + " installs the same tool" }
	var mu sync.Mutex
	asked := map[string]bool{}
	searched := map[string]bool{}
	answers := map[string]string{}
	// The helpers' last answer waits until both installs were seen: a helper
	// that ends has its copy and the copy's installed programs removed.
	seen := make(chan struct{})
	release := sync.OnceFunc(func() { close(seen) })
	t.Cleanup(release)
	f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		name := ""
		for _, m := range msgs {
			for _, s := range siblings {
				if m.Role == "user" && strings.Contains(m.Content, task(s)) {
					name = s
				}
			}
		}
		if name == "" || len(defs) == 0 {
			return nil
		}
		mu.Lock()
		if asked[name] {
			for _, m := range msgs {
				if m.Role == "tool" {
					answers[name] = m.Content
				}
			}
			mu.Unlock()
			<-seen
			return &providers.LLMResponse{Content: "installed"}
		}
		defer mu.Unlock()
		offered := false
		for _, d := range defs {
			if d.Function.Name == "environment_setup" {
				offered = true
			}
		}
		if !offered && !searched[name] {
			searched[name] = true
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "repro1050-load-" + name, Type: "function", Name: "ToolSearch",
				Arguments: map[string]any{"names": []any{"environment_setup"}},
				Function:  &providers.FunctionCall{Name: "ToolSearch", Arguments: `{"names":["environment_setup"]}`},
			}}}
		}
		asked[name] = true
		args := map[string]any{
			"command": `printf installed > "$OMNIPUS_ENV_PREFIX/repro1050-` + name + `"`,
			"purpose": "install the same tool",
		}
		raw, err := json.Marshal(args)
		if err != nil {
			panic(err)
		}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "repro1050-" + name, Type: "function", Name: "environment_setup", Arguments: args,
			Function: &providers.FunctionCall{Name: "environment_setup", Arguments: string(raw)},
		}}}
	}

	ids := map[string]string{}
	for _, name := range siblings {
		res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: f.steerer, TargetAgentID: testDefaultAgentID, Task: task(name),
			Origin:    steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-repro1050-" + name},
			Isolation: &steer.IsolationRequest{Repo: "work/proj"},
		})
		if err != nil {
			t.Fatalf("Launch %s: %v", name, err)
		}
		if _, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation); err != nil {
			t.Fatalf("Dispatch %s: %v", name, err)
		}
		ids[name] = res.SessionID
	}

	// found returns every installed marker file of name under the test home.
	found := func(name string) []string {
		var out []string
		if err := filepath.WalkDir(f.home, func(p string, d fs.DirEntry, err error) error {
			// A folder that vanishes during the walk is not the marker.
			if err == nil && !d.IsDir() && d.Name() == "repro1050-"+name {
				out = append(out, p)
			}
			return nil
		}); err != nil {
			t.Fatalf("walk: %v", err)
		}
		return out
	}
	// The paths seen during the wait are the ones checked: a helper that ends
	// afterwards has its copy removed, and a second search would find nothing.
	installed := map[string][]string{}
	deadline := time.Now().Add(90 * time.Second)
	for len(installed) < len(siblings) {
		for _, name := range siblings {
			if paths := found(name); len(paths) > 0 {
				installed[name] = paths
			}
		}
		if len(installed) == len(siblings) {
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			defer mu.Unlock()
			t.Fatalf("PRECONDITION: both installs did not finish: seen %v; tool results %v", installed, answers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The helpers are still held, so both copies still exist.
	own := map[string]string{}
	for _, name := range siblings {
		key, err := environmentsetup.WorkdirKey(f.home, isolationCopyDir(f.home, geRow17WSID, ids[name]))
		if err != nil {
			t.Fatalf("the %s sibling's copy: %v", name, err)
		}
		own[name] = filepath.Join(f.home, filepath.FromSlash(environmentsetup.InstalledProgramsRel(key))) +
			string(os.PathSeparator)
	}
	release()
	for _, name := range siblings {
		if len(installed[name]) == 0 {
			t.Fatalf("no install path to check for the %s sibling", name)
		}
		for _, p := range installed[name] {
			t.Logf("%s sibling installed %s", name, p)
			if !strings.HasPrefix(p, own[name]) {
				t.Errorf("the %s sibling's install landed at %s, want it in its own copy's installed-programs folder %s",
					name, p, own[name])
			}
		}
	}
}
