package omnpkg

// B4C-03 / dataset D-B4-4 — the connector field table covers every field of
// config.MCPServerConfig, and the coverage instrument itself can fail.
// Traces to: /workspace/logs/1094/spec-b4-connectors.md "Connector field
// table" (11 rows), B4C-03, D-B4-4.

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// TestB4FieldTableCoversMCPServerConfig: every struct field has exactly one
// row and every row names a struct field.
func TestB4FieldTableCoversMCPServerConfig(t *testing.T) {
	missing, unknown := connectorFieldCoverage(reflect.TypeOf(config.MCPServerConfig{}))
	assert.Empty(t, missing, "fields without a row in ConnectorFieldTable")
	assert.Empty(t, unknown, "rows naming no field")
	assert.Len(t, ConnectorFieldTable, 11, "spec F1: 11 fields")

	// The spec's classification: values that never travel.
	secret := map[string]bool{}
	for _, r := range ConnectorFieldTable {
		secret[r.Field] = r.Secret
	}
	for _, f := range []string{"Env", "EnvRefs", "EnvFile", "Headers", "HeaderRefs"} {
		assert.True(t, secret[f], "%s values never travel", f)
	}
	for _, f := range []string{"Enabled", "Deferred", "Type", "Command", "Args", "URL"} {
		assert.False(t, secret[f], "%s travels (cleaned where the table says)", f)
	}
}

// TestB4FieldTableSelfCheck: a 12th field must make the coverage check fail,
// and a dropped field must show as an unknown row.
func TestB4FieldTableSelfCheck(t *testing.T) {
	type plus struct {
		Enabled, Command, Type, URL, EnvFile, Extra string
		Deferred                                    *bool
		Args                                        []string
		Env, EnvRefs, Headers, HeaderRefs           map[string]string
	}
	missing, unknown := connectorFieldCoverage(reflect.TypeOf(plus{}))
	assert.Equal(t, []string{"Extra"}, missing)
	assert.Empty(t, unknown)

	type fewer struct {
		Enabled, Command, Type, URL, EnvFile string
		Deferred                             *bool
		Args                                 []string
		Env, EnvRefs, Headers                map[string]string
	}
	missing, unknown = connectorFieldCoverage(reflect.TypeOf(fewer{}))
	assert.Empty(t, missing)
	assert.Equal(t, []string{"HeaderRefs"}, unknown)
}
