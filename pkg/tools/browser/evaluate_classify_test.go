// Tests of the result formatter browser_evaluate actually calls. Script values
// enter here after the browser has supplied plain JSON data or a named kind
// that cannot be passed on. FR-028 keeps those different from intentional null.

package browser

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decodeEvalResult parses the ForLLM JSON string and returns the map.
func decodeEvalResult(t *testing.T, forLLM string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(forLLM), &m), "ForLLM must be valid JSON: %s", forLLM)
	return m
}

// TestClassifyEvalResult_NilRaw retains the distinction between a named non-data
// result and intentional null. The formatter receives the kind, not nil bytes.
func TestClassifyEvalResult_NilRaw(t *testing.T) {
	result := scriptResult(context.Background(), "browser_evaluate", scriptValue{kind: "an element <div>"})
	require.NotNil(t, result)
	assert.False(t, result.IsError,
		"non-serializable value must NOT set IsError (it is not a JS exception)")

	m := decodeEvalResult(t, result.ForLLM)
	resultVal, hasResult := m["result"]
	assert.True(t, hasResult, "response must contain 'result' key")
	assert.Nil(t, resultVal, "result must be null for non-serializable values")
	note, hasNote := m["note"].(string)
	assert.True(t, hasNote, "response must contain 'note' string field for non-serializable values")
	assert.Equal(t, "browser_evaluate: the script returned an element <div>, which can't be passed on. Return its text or single values.", note,
		"M-48 must name the kind that cannot be passed on")
}

// Intentional JavaScript null has no non-data note (FR-028).
func TestClassifyEvalResult_GenuineNull(t *testing.T) {
	result := scriptResult(context.Background(), "browser_evaluate", scriptValue{data: []byte("null")})
	require.NotNil(t, result)
	assert.False(t, result.IsError, "genuine null must not be an error")
	m := decodeEvalResult(t, result.ForLLM)
	resultVal, hasResult := m["result"]
	assert.True(t, hasResult, "response must contain 'result' key")
	assert.Nil(t, resultVal, "genuine JS null must deserialize to Go nil")
	_, hasNote := m["note"]
	assert.False(t, hasNote,
		"genuine null must NOT have a 'note' field (only non-serializable values get the note)")
}

func TestClassifyEvalResult_StringValue(t *testing.T) {
	raw, err := json.Marshal("Execute E2E Fixture")
	require.NoError(t, err)
	result := scriptResult(context.Background(), "browser_evaluate", scriptValue{data: raw})
	require.NotNil(t, result)
	assert.False(t, result.IsError, "string value must not be an error")
	m := decodeEvalResult(t, result.ForLLM)
	resultVal, hasResult := m["result"]
	assert.True(t, hasResult, "response must contain 'result' key")
	assert.Equal(t, "Execute E2E Fixture", resultVal, "string value must round-trip correctly")
	_, hasNote := m["note"]
	assert.False(t, hasNote, "serializable string must not have a 'note' field")
}

func TestClassifyEvalResult_NumberValue(t *testing.T) {
	result := scriptResult(context.Background(), "browser_evaluate", scriptValue{data: []byte("42")})
	require.NotNil(t, result)
	assert.False(t, result.IsError)
	m := decodeEvalResult(t, result.ForLLM)
	resultVal, ok := m["result"].(float64)
	assert.True(t, ok, "number must deserialize as float64, got %T: %v", m["result"], m["result"])
	assert.Equal(t, float64(42), resultVal)
}

func TestClassifyEvalResult_ObjectValue(t *testing.T) {
	result := scriptResult(context.Background(), "browser_evaluate", scriptValue{data: []byte(`{"x":1,"y":2}`)})
	require.NotNil(t, result)
	assert.False(t, result.IsError)
	m := decodeEvalResult(t, result.ForLLM)
	obj, ok := m["result"].(map[string]any)
	assert.True(t, ok, "object must deserialize as map, got %T", m["result"])
	assert.Equal(t, float64(1), obj["x"])
	assert.Equal(t, float64(2), obj["y"])
	assert.Equal(t, map[string]any{"x": float64(1), "y": float64(2)}, obj, "plain data must pass on unchanged (FR-028)")
}

func TestClassifyEvalResult_BoolValue(t *testing.T) {
	for _, b := range []bool{true, false} {
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		result := scriptResult(context.Background(), "browser_evaluate", scriptValue{data: raw})
		require.NotNil(t, result)
		assert.False(t, result.IsError, "bool must not be an error")
		m := decodeEvalResult(t, result.ForLLM)
		got, ok := m["result"].(bool)
		assert.True(t, ok, "bool must deserialize as bool, got %T: %v", m["result"], m["result"])
		assert.Equal(t, b, got)
	}
}

// Unreadable internal data is a failed call, never null as the page's answer.
func TestClassifyEvalResult_MalformedJSON(t *testing.T) {
	result := scriptResult(context.Background(), "browser_evaluate", scriptValue{data: []byte("{not valid json")})
	require.NotNil(t, result)
	require.True(t, result.IsError, "a result that could not be handled must be an error; got: %s", result.ForLLM)
	assert.Regexp(t, `(?i)\b(failed|cannot|could not|can't|couldn't|unable)\b[^\n]*\b(result|data|json)\b|\b(result|data|json)\b[^\n]*\b(failed|cannot|could not|can't|couldn't|unable)\b`, result.ForLLM,
		"the error must say that handling the result failed")
	assert.NotRegexp(t, `"result"\s*:\s*null`, result.ForLLM,
		"unreadable data must not be presented as null returned by the page")
}
