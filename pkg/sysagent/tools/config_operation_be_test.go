// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// asT is a checked type assertion for test documents.
func asT[T any](t *testing.T, v any) T {
	t.Helper()
	got, ok := v.(T)
	if !ok {
		t.Fatalf("want %T, got %T", got, v)
	}
	return got
}

func decodeDocT(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const opDocBase = `{"version": 1, "gateway": {"host": "127.0.0.1", "port": 5000, "x_unknown": "kept"},
 "providers": [{"provider": " openai ", "model": "gpt", "x_row_unknown": 7}]}`

func TestSetConfigOperationWritesOnlyTheKey(t *testing.T) {
	m := decodeDocT(t, strings.Replace(opDocBase, `"version": 1`, `"version": `+mustJSON(t, config.CurrentVersion), 1))
	err := setConfigOperation(m, "gateway.log_level", func(cfg *config.Config) error {
		return dotSet(cfg, "gateway.log_level", "debug")
	})
	if err != nil {
		t.Fatalf("setConfigOperation: %v", err)
	}
	gw := asT[map[string]any](t, m["gateway"])
	if gw["log_level"] != "debug" {
		t.Fatalf("log_level not written: %v", gw)
	}
	if gw["x_unknown"] != "kept" {
		t.Fatalf("unknown member lost: %v", gw)
	}
	if _, filled := gw["hot_reload"]; filled {
		t.Fatalf("a default the load fills in was written: %v", gw)
	}
	if _, filled := m["agents"]; filled {
		t.Fatalf("a member outside the key was written: %v", m)
	}
	row := asT[map[string]any](t, asT[[]any](t, m["providers"])[0])
	if row["provider"] != " openai " || row["x_row_unknown"] != float64(7) {
		t.Fatalf("a provider row outside the key changed: %v", row)
	}
}

func TestSetConfigOperationRefusesListWithHiddenMembers(t *testing.T) {
	m := decodeDocT(t, strings.Replace(opDocBase, `"version": 1`, `"version": `+mustJSON(t, config.CurrentVersion), 1))
	before := mustJSON(t, m)
	err := setConfigOperation(m, "providers", func(cfg *config.Config) error {
		return dotSet(cfg, "providers", []any{map[string]any{"provider": "anthropic", "model": "claude"}})
	})
	var unshown *config.UnshownFieldsError
	if !errors.As(err, &unshown) {
		t.Fatalf("want UnshownFieldsError, got %v", err)
	}
	if !strings.Contains(err.Error(), "Use configure_provider to change one provider") {
		t.Fatalf("providers sentence missing: %q", err.Error())
	}
	if mustJSON(t, m) != before {
		t.Fatalf("a refused save changed the document")
	}
}

func TestUnshownFieldsErrorSentence(t *testing.T) {
	got := (&config.UnshownFieldsError{Key: "channels.telegram"}).Error()
	want := "Not saved: some saved settings in channels.telegram can't be carried over by this change, so saving it would delete or change them. Change channels.telegram in config.json while Omnipus is stopped."
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestConfigureProviderRowsEditsMatchingRowsOnly(t *testing.T) {
	m := decodeDocT(t, opDocBase)
	in := providerConfigureInput{name: "openai", apiKeyRef: "ref_a"}
	if err := configureProviderRows(m, in); err != nil {
		t.Fatal(err)
	}
	rows := asT[[]any](t, m["providers"])
	if len(rows) != 1 {
		t.Fatalf("rows: %v", rows)
	}
	row := asT[map[string]any](t, rows[0])
	if row["api_key_ref"] != "ref_a" || row["provider"] != " openai " || row["x_row_unknown"] != float64(7) {
		t.Fatalf("row not edited in place: %v", row)
	}
	if err := configureProviderRows(m, providerConfigureInput{name: "groq", apiBase: "https://x.example/v1"}); err != nil {
		t.Fatal(err)
	}
	rows = asT[[]any](t, m["providers"])
	added := asT[map[string]any](t, rows[len(rows)-1])
	if len(rows) != 2 || added["provider"] != "groq" || added["model"] != "groq" || added["api_base"] != "https://x.example/v1" {
		t.Fatalf("append: %v", rows)
	}
}

func TestConfigureProviderRowsWritesDefaultsWhenNoList(t *testing.T) {
	m := map[string]any{"version": float64(config.CurrentVersion)}
	if err := configureProviderRows(m, providerConfigureInput{name: "openai", apiKeyRef: "ref_a"}); err != nil {
		t.Fatal(err)
	}
	rows, _ := m["providers"].([]any)
	if len(rows) < len(config.DefaultProviderRows()) {
		t.Fatalf("defaults not written: %d rows", len(rows))
	}
	empty := map[string]any{"providers": []any{}}
	if err := configureProviderRows(empty, providerConfigureInput{name: "openai", apiKeyRef: "ref_a"}); err != nil {
		t.Fatal(err)
	}
	if n := len(asT[[]any](t, empty["providers"])); n != 1 {
		t.Fatalf("an explicit [] must get one row, got %d", n)
	}
}

func TestWriteMCPServerEntryKeepsUnknownMembers(t *testing.T) {
	m := decodeDocT(t, `{"tools": {"mcp": {"servers": {"s": {"command": "old", "args": ["a"], "deferred": true}}}}}`)
	if err := writeMCPServerEntry(m, "s", config.MCPServerConfig{Command: "new", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	s := asT[map[string]any](t, asT[map[string]any](t, asT[map[string]any](t, asT[map[string]any](t, m["tools"])["mcp"])["servers"])["s"])
	if s["command"] != "new" || s["enabled"] != true || s["deferred"] != true {
		t.Fatalf("entry: %v", s)
	}
	if _, ok := s["args"]; ok {
		t.Fatalf("a member that now marshals absent stayed: %v", s)
	}
}

func TestWithConfigOperationPublishesStoredViewAfterRefusal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	stored := `{"version": ` + mustJSON(t, config.CurrentVersion) + `, "gateway": {"host": "127.0.0.1", "port": 5000, "log_level": "warn"}}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	live := &config.Config{}
	live.Gateway.LogLevel = "stale"
	calls := 0
	d := &Deps{
		ConfigPath: path,
		GetCfg:     func() *config.Config { return live },
		MutateConfig: func(fn func(*config.Config) error) error {
			calls++
			clone, err := live.Clone()
			if err != nil {
				return err
			}
			if err := fn(clone); err != nil {
				return err
			}
			live = clone
			return nil
		},
		UpdateConfigLocked: func(change func(map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
			return config.UpdateConfigFile(path, change, opts...)
		},
	}
	refusal := errors.New("refused by the operation")
	err := d.WithConfigOperation(func(map[string]any) error { return refusal })
	if !errors.Is(err, refusal) {
		t.Fatalf("want the refusal, got %v", err)
	}
	if calls != 2 || live.Gateway.LogLevel != "warn" {
		t.Fatalf("stored view not installed after the refusal: calls=%d log_level=%q", calls, live.Gateway.LogLevel)
	}

	err = d.WithConfigOperation(func(m map[string]any) error {
		gw, ok := m["gateway"].(map[string]any)
		if !ok {
			return errors.New("gateway is not an object")
		}
		gw["log_level"] = "debug"
		return nil
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if live.Gateway.LogLevel != "debug" {
		t.Fatalf("committed view not published: %q", live.Gateway.LogLevel)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"debug"`) {
		t.Fatalf("not written: %s", raw)
	}
}
