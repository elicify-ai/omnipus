package systools_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// Publication of a named operation (Skills & Tools spec C-19 "System-agent
// saves are named operations" and "Rejection and publication"). The system
// agent's config tools no longer edit the live config and roll it back: an
// operation edits the document stored in config.json inside the writer, and
// Deps.WithConfigOperation then replaces the live config with the converted
// view of the stored bytes (a committed save, or a no-op) or publishes nothing
// (a refused or not-saved operation). These tests keep the defect classes the
// removed rollback tests guarded (map merge, omitempty scalar, runtime-only
// state, an unwired dependency) against that publication step.

// publishDeps builds a Deps whose writer is the one the gateway wires
// (config.UpdateConfigFile) on a config.json in a temp dir, holding cfg, and
// whose live config is cfg. It returns the Deps, the live-config reader (the
// fixture's GetConfig half — publication swaps the published pointer, so
// tests must read the live config through it, never a captured variable) and
// the config path.
//
// The pair is booted the way the gateway boots it: one no-op named operation
// heals the seeded file and installs its stored view, so file and live config
// start equal. A second no-op is the fixture's own control: it must leave the
// file byte for byte as the first left it, otherwise a test of "a refusal
// leaves the stored bytes unchanged" could not tell the fixture's rewrite from
// the product's.
func publishDeps(t *testing.T, cfg *config.Config) (*systools.Deps, func() *config.Config, string) {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	if err := cfgfile.Save(path, cfg); err != nil {
		t.Fatalf("fixture config: %v", err)
	}
	src, getCfg := newTestCfgSource(cfg)
	deps := &systools.Deps{
		Home:               home,
		ConfigPath:         path,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfig(src),
		UpdateConfigLocked: cfgfile.UpdateLocked(path, getCfg),
	}
	noop := func(map[string]any) error { return nil }
	if err := deps.WithConfigOperation(noop); err != nil {
		t.Fatalf("fixture: the boot no-op operation failed: %v", err)
	}
	settled := readStoredConfig(t, path)
	if err := deps.WithConfigOperation(noop); err != nil {
		t.Fatalf("fixture: the second no-op operation failed: %v", err)
	}
	if !bytes.Equal(settled, readStoredConfig(t, path)) {
		t.Fatal("fixture: a no-op named operation rewrote config.json after the boot no-op; " +
			"this fixture cannot show that a refusal leaves the stored bytes unchanged")
	}
	return deps, getCfg, path
}

// readStoredConfig returns the bytes of config.json at path.
func readStoredConfig(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the stored config: %v", err)
	}
	return raw
}

// testDocObject returns the nested object at keys in the document an
// operation edits; a missing member is a fixture failure.
func testDocObject(t *testing.T, m map[string]any, keys ...string) map[string]any {
	t.Helper()
	cur := m
	for _, k := range keys {
		next, ok := cur[k].(map[string]any)
		if !ok {
			t.Fatalf("fixture: the stored document has no object at %q", strings.Join(keys, "."))
		}
		cur = next
	}
	return cur
}

// setGatewayPort sets gateway.port in the document an operation edits. It
// takes no *testing.T so goroutines may call it.
func setGatewayPort(m map[string]any, port float64) {
	gateway, _ := m["gateway"].(map[string]any)
	if gateway == nil {
		gateway = map[string]any{}
		m["gateway"] = gateway
	}
	gateway["port"] = port
}

// TestWithConfigOperation_RemovedMapKeyDoesNotSurvivePublication guards the
// encoding/json map-merge trap on the publication step: unmarshalling the stored
// view into a live map EXTENDS it, so a key an operation removed would stay in
// the live config while the file no longer holds it.
//
// Oracle: C-19 "Rejection and publication": a committed save replaces the live
// config with the converted view of ConfigWrite.Bytes (replaced, not merged).
// Traces to: silent-failure-hunter round 3 finding #2 (the same class, on the
// removed rollback).
func TestWithConfigOperation_RemovedMapKeyDoesNotSurvivePublication(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ChannelPolicies = map[string]config.OmnipusChannelPolicy{
		"removed-channel": {},
		"kept-channel":    {},
	}
	deps, live, _ := publishDeps(t, cfg)

	err := deps.WithConfigOperation(func(m map[string]any) error {
		policies := testDocObject(t, m, "channel_policies")
		if _, ok := policies["removed-channel"]; !ok {
			t.Fatalf("fixture: the stored document lacks channel_policies.removed-channel")
		}
		delete(policies, "removed-channel")
		return nil
	})
	if err != nil {
		t.Fatalf("the operation must be saved: %v", err)
	}
	if _, found := live().ChannelPolicies["removed-channel"]; found {
		t.Error("channel_policies.removed-channel survived publication: the stored view was merged into the live map instead of replacing it")
	}
	if _, found := live().ChannelPolicies["kept-channel"]; !found {
		t.Error("control: channel_policies.kept-channel was lost by publication")
	}
}

// TestWithConfigOperation_ClearedOmitemptyScalarDoesNotSurvivePublication: an
// operation that clears an omitempty scalar removes its key from the stored
// document, so the stored view omits it; publication must reset the live value
// to empty, not leave the old one (an Unmarshal into the live struct leaves a
// field alone when the key is absent).
//
// Oracle: C-19 "Rejection and publication" (the live config equals the stored
// file after a committed save).
func TestWithConfigOperation_ClearedOmitemptyScalarDoesNotSurvivePublication(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.ImageModel = "writer"
	wantMaxTokens := cfg.Agents.Defaults.MaxTokens // the shipped default, read from the fixture, not from the code under test
	deps, live, _ := publishDeps(t, cfg)

	err := deps.WithConfigOperation(func(m map[string]any) error {
		defaults := testDocObject(t, m, "agents", "defaults")
		if defaults["image_model"] != "writer" {
			t.Fatalf("fixture: the stored agents.defaults.image_model is %v, want writer", defaults["image_model"])
		}
		delete(defaults, "image_model")
		return nil
	})
	if err != nil {
		t.Fatalf("the operation must be saved: %v", err)
	}
	if live().Agents.Defaults.ImageModel != "" {
		t.Errorf("image_model = %q after the stored key was removed, want empty", live().Agents.Defaults.ImageModel)
	}
	if live().Agents.Defaults.MaxTokens != wantMaxTokens {
		t.Errorf("control: an untouched value changed on publication: max_tokens = %d, want %d",
			live().Agents.Defaults.MaxTokens, wantMaxTokens)
	}
}

// TestWithConfigOperation_PublicationKeepsRuntimeOnlyState: the runtime-only
// state the spec enumerates belongs to the running config and survives the
// publication of a saved operation, while the operation's own change is
// published.
//
// Oracle: C-19 "Rejection and publication" (spec line 436): the clone is
// replaced by the converted view "with the clone's runtime-only state carried
// over as config.Clone does (agent roster, sensitive-value sources,
// channel-order state)". The roster and the channel-order generation are
// asserted here; the sensitive-value sources are unexported func fields with
// no getter, so this external test package cannot read them (recorded gap).
//
// SkippedAgentIDs is deliberately NOT asserted: it is json:"-" runtime state,
// but the spec's carry enumeration does not include it and config.Clone
// drops it (its JSON round-trip cannot see a "-" field it does not
// explicitly carry). An earlier revision of this test expected it to
// survive; that expectation over-generalized the spec clause and was
// withdrawn in round 21. The consumer-side concern it hinted at (the
// ADR-054 D7 fail-closed routing set emptied by a published save, then read
// by a resolver rebuilt from the swapped config) is reported to team-lead as
// a finding, not asserted here — the Skills & Tools spec does not require
// the field to survive publication.
func TestWithConfigOperation_PublicationKeepsRuntimeOnlyState(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.CarryChannelOrderGeneration("slack", 7)
	cfg.Agents.List = []config.AgentConfig{{ID: "live-roster"}}
	deps, live, _ := publishDeps(t, cfg)

	err := deps.WithConfigOperation(func(m map[string]any) error {
		testDocObject(t, m, "agents", "defaults")["image_model"] = "writer"
		return nil
	})
	if err != nil {
		t.Fatalf("the operation must be saved: %v", err)
	}
	if live().Agents.Defaults.ImageModel != "writer" {
		t.Errorf("control: the operation's change was not published: image_model = %q", live().Agents.Defaults.ImageModel)
	}
	if gen, ok := live().ChannelOrderGeneration("slack"); !ok || gen != 7 {
		t.Errorf("channel-order generation for slack = (%d, %v) after publication, want (7, true)", gen, ok)
	}
	if len(live().Agents.List) != 1 || live().Agents.List[0].ID != "live-roster" {
		t.Errorf("json:\"-\" Agents.List=%v, want live-roster preserved", live().Agents.List)
	}
}

// TestWithConfigOperation_RefusedOperationPublishesNothing: an operation that
// edits the document and then refuses leaves the live config and the stored
// bytes as they were, and its own error comes back.
//
// Oracle: C-19 "Rejection and publication": "Refused ... the callback returns
// the error and the clone is discarded, so nothing of the rejected change is
// published"; "every write applies only its own operation ... or writes
// nothing".
func TestWithConfigOperation_RefusedOperationPublishesNothing(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ChannelPolicies = map[string]config.OmnipusChannelPolicy{}
	cfg.CarryChannelOrderGeneration("slack", 7)
	deps, live, path := publishDeps(t, cfg)
	storedBefore := readStoredConfig(t, path)
	portBefore := cfg.Gateway.Port

	refusal := errors.New("the operation refuses")
	err := deps.WithConfigOperation(func(m map[string]any) error {
		policies, _ := m["channel_policies"].(map[string]any)
		if policies == nil {
			policies = map[string]any{}
			m["channel_policies"] = policies
		}
		policies["injected-channel"] = map[string]any{}
		setGatewayPort(m, 9999)
		return refusal
	})
	if !errors.Is(err, refusal) {
		t.Fatalf("the operation's own error must come back, got %v", err)
	}
	if _, found := live().ChannelPolicies["injected-channel"]; found {
		t.Error("channel_policies.injected-channel was published by a refused operation")
	}
	if live().Gateway.Port != portBefore {
		t.Errorf("gateway.port = %d after a refusal, want the unchanged %d", live().Gateway.Port, portBefore)
	}
	// The refusal still installs the stored (untouched) view with the LIVE
	// config's runtime-only state carried, never the rejected clone's
	// (spec line 436): the channel-order generation of the live config at
	// that moment must survive the install. (SkippedAgentIDs was asserted
	// here before round 21; see PublicationKeepsRuntimeOnlyState for why the
	// spec's carry enumeration does not include it.)
	if gen, ok := live().ChannelOrderGeneration("slack"); !ok || gen != 7 {
		t.Errorf("channel-order generation for slack = (%d, %v) after a refusal, want (7, true)", gen, ok)
	}
	if !bytes.Equal(storedBefore, readStoredConfig(t, path)) {
		t.Error("a refused operation changed the stored config.json bytes")
	}
}

// TestWithConfigOperation_UnwiredSaveRefusesAndChangesNothing: a Deps whose
// config writer is not wired must refuse and change nothing, never panic and
// never report a save that did not happen.
//
// Oracle: C-19 ("Deps.SaveConfigLocked becomes Deps.UpdateConfigLocked, wired to
// UpdateConfigFile"; a refused or not-saved operation publishes nothing). The
// spec does not fix the refusal's wording, so none is pinned here (Q-WITHCONFIG-
// ROLLBACK in the hand-off): the error, the unchanged live config and the
// unchanged stored bytes are the oracle.
func TestWithConfigOperation_UnwiredSaveRefusesAndChangesNothing(t *testing.T) {
	cfg := config.DefaultConfig()
	deps, live, path := publishDeps(t, cfg)
	deps.UpdateConfigLocked = nil
	storedBefore := readStoredConfig(t, path)
	portBefore := cfg.Gateway.Port

	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("WithConfigOperation panicked with an unwired writer: %v", r)
			}
		}()
		err = deps.WithConfigOperation(func(m map[string]any) error {
			setGatewayPort(m, 9999)
			return nil
		})
	}()
	if err == nil {
		t.Fatal("expected an error when UpdateConfigLocked is nil")
	}
	if live().Gateway.Port != portBefore {
		t.Errorf("gateway.port = %d after the refusal, want the unchanged %d", live().Gateway.Port, portBefore)
	}
	if !bytes.Equal(storedBefore, readStoredConfig(t, path)) {
		t.Error("an unwired writer changed the stored config.json bytes")
	}
}
