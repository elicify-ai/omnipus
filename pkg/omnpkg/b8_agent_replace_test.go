package omnpkg

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// B8T-03 / B8R-08a / CA145,148. Inventory expectations predate code. The
// model/MCP fixtures now use the existing stored types, not schematic fields.
func TestB8AgentReplace_FieldMatrix(t *testing.T) {
	cases := []struct{ field, target, bundle, want string }{
		{"id", `"w1"`, `"source"`, `"w1"`},
		{"name", `"Writer"`, `"writer"`, `"Writer"`},
		{"type", `"custom"`, `"custom"`, `"custom"`},
		{"created_at", `"2026-01-01T00:00:00Z"`, `"2026-02-01T00:00:00Z"`, `"2026-01-01T00:00:00Z"`},
		{"subagents.executor.kind", `"native"`, `"external-cli"`, `"native"`},
		{"subagents.executor.cli_path", `"/local/worker"`, `"/bundle/worker"`, `"/local/worker"`},
		{"subagents.executor.cli_args", `"--local"`, `"--bundle"`, `"--local"`},
		{"subagents.executor.env_overrides", `{"LOCAL":"credential-ref"}`, `{"BUNDLE":"other-ref"}`, `{"LOCAL":"credential-ref"}`},
		{"workspace", `"studio"`, `"other"`, `"studio"`},
		{"description", `"local description"`, `"bundle description"`, `"bundle description"`},
		{"model", `{"provider":"p1","primary":"m1"}`, `{"provider":"p2","primary":"m2"}`, `{"provider":"p2","primary":"m2"}`},
		{"fallback_models", `[{"model":"old","provider":"p1"}]`, `[{"model":"new","provider":"p2"}]`, `[{"model":"new","provider":"p2"}]`},
		{"max_tool_iterations", `7`, `9`, `9`},
		{"reasoning_effort", `"low"`, `"high"`, `"high"`},
		{"context_window_override", `4096`, `8192`, `8192`},
		{"memory_enabled", `true`, `true`, `true`},
		{"voice", `"local"`, `"bundle"`, `"bundle"`},
		{"figure", `"local"`, `"bundle"`, `"bundle"`},
		{"role", `"local"`, `"bundle"`, `"bundle"`},
		{"color", `"local"`, `"bundle"`, `"bundle"`},
		{"skills", `["old","shared"]`, `["shared","new"]`, `["old","shared","new"]`},
		{"tools.mcp.servers", `[{"id":"retained"},{"id":"shared"}]`, `[{"id":"shared"},{"id":"added"}]`, `[{"id":"retained"},{"id":"shared"},{"id":"added"}]`},
		{"description_omitted", `"local description"`, `<absent>`, `"local description"`},
		{"description_null", `"local description"`, `null`, `"local description"`},
		{"description_empty", `"local description"`, `""`, `"local description"`},
		{"model_omitted", `{"provider":"p1","primary":"m1"}`, `<absent>`, `{"provider":"p1","primary":"m1"}`},
		{"model_null", `{"provider":"p1","primary":"m1"}`, `null`, `{"provider":"p1","primary":"m1"}`},
		{"model_empty", `{"provider":"p1","primary":"m1"}`, `{}`, `{"provider":"p1","primary":"m1"}`},
		{"fallback_models_empty", `[{"model":"old"}]`, `[]`, `[{"model":"old"}]`},
		{"max_tool_iterations_zero", `7`, `0`, `7`},
		{"reasoning_effort_empty", `"low"`, `""`, `"low"`},
		{"memory_enabled_false", `true`, `false`, `false`},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			path := tc.field
			for _, suffix := range []string{"_omitted", "_null", "_empty", "_zero", "_false"} {
				path = strings.TrimSuffix(path, suffix)
			}
			target, _ := b8FieldRecord(t, path, tc.target)
			bundle, present := b8FieldRecord(t, path, tc.bundle)
			want, _ := b8FieldRecord(t, path, tc.want)
			got, err := replaceAgentRecord(target, bundle, present, b8PolicyResolver(nil), []string{"read_file"})
			require.NoError(t, err)
			require.Equal(t, want, got, "B8R-08a: whole stored record; only this field's specified rule applies")
		})
	}
}

// b8FieldRecord only constructs valid input/expected fixtures. All values in
// the case table are independent literals; no production result is an oracle.
func b8FieldRecord(t *testing.T, path, value string) (config.AgentConfig, map[string]any) {
	t.Helper()
	record := map[string]any{"id": "w1", "name": "Writer", "type": "custom"}
	if value != "<absent>" {
		var leaf any
		require.NoError(t, json.Unmarshal([]byte(value), &leaf))
		parts, cursor := strings.Split(path, "."), record
		for _, part := range parts[:len(parts)-1] {
			next := map[string]any{}
			cursor[part] = next
			cursor = next
		}
		cursor[parts[len(parts)-1]] = leaf
	}
	data, err := json.Marshal(record)
	require.NoError(t, err)
	typed, present, err := decodeAgentRecord(data, "w1")
	require.NoError(t, err, "valid config.AgentConfig fixture, not a setup failure")
	return typed, present
}

// Reflection reads the independent schema, never an export allow-list or the
// production table. Atomic object rules (model, timestamps, model_params)
// may cover their nested members; tools/executor members have distinct rules.
func b8ReflectedAgentFields(typ reflect.Type, prefix string) []string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ == reflect.TypeOf(time.Time{}) {
		return []string{prefix}
	}
	var paths []string
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.PkgPath != "" {
			continue
		}
		if field.Anonymous {
			paths = append(paths, b8ReflectedAgentFields(field.Type, prefix)...)
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if prefix != "" {
			name = prefix + "." + name
		}
		paths = append(paths, b8ReflectedAgentFields(field.Type, name)...)
	}
	sort.Strings(paths)
	return paths
}

func b8UndecidedAgentFields(fields []string) []string {
	var missing []string
	for _, field := range fields {
		covered := false
		for key := field; key != ""; {
			if rule, ok := agentFieldRules[key]; ok {
				covered = rule == agentFieldPreserve || rule == agentFieldOverwrite || rule == agentFieldUnion || rule == agentFieldTighten
				break
			}
			at := strings.LastIndex(key, ".")
			if at < 0 {
				break
			}
			key = key[:at]
		}
		if !covered {
			missing = append(missing, field)
		}
	}
	return missing
}

func TestB8AgentReplace_FieldRuleCoverage(t *testing.T) {
	t.Run("every_carried_field_has_one_rule", func(t *testing.T) {
		fields := b8ReflectedAgentFields(reflect.TypeOf(config.AgentConfig{}), "")
		require.Contains(t, fields, "id", "reflection instrument sees a known root field")
		require.Contains(t, fields, "tools.builtin.policies", "reflection instrument reaches nested fields")
		require.Empty(t, b8UndecidedAgentFields(fields), "CA148: every stored AgentConfig field must have a rule")
	})
	t.Run("fake_new_carried_field_is_rejected", func(t *testing.T) {
		// not-wire-format: synthetic schema mutation, never sent or persisted.
		fixture := struct {
			config.AgentConfig
			Future string `json:"b8_future_undecided"`
		}{}
		fields := b8ReflectedAgentFields(reflect.TypeOf(fixture), "")
		require.Equal(t, []string{"b8_future_undecided"}, b8UndecidedAgentFields(fields), "positive control: a new field cannot disappear from coverage")
		_, err := replaceAgentRecord(config.AgentConfig{ID: "w1"}, config.AgentConfig{}, map[string]any{"b8_future_undecided": "new"}, b8PolicyResolver(nil), nil)
		require.Error(t, err, "B8R-08a: an undecided present field is refused")
	})
}
