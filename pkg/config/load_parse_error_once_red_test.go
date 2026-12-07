// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// qa-lead RED, Skills & Tools #1963 round 26 item 4. The load of a malformed
// config.json names its parse problem TWICE today: updateConfigLocked fails
// at decodeConfigObject ("config: parse config.json: ..."), loadConfigBytes
// then re-reads through ReadConfigView, which fails at the same decode with
// the same sentence, and config_file_write.go's errors.Join(err, readErr)
// concatenates the identical sentence with itself. An operator reading the
// boot error sees the same line doubled, which reads as two problems.
//
// The oracle is the load error naming the parse problem ONCE. It counts the
// JSON decoder's own detail ("unexpected end of JSON input" for the truncated
// fixture) rather than the "config: parse config.json:" wrapper, so the pin
// is on the count, not on a wording choice the fix is free to make.
//
// RED today: the sentence appears twice in the joined error.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const loadParseErrorDetail = "unexpected end of JSON input"

func TestLoadConfig_ParseErrorNamedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	// Truncated JSON: one deterministic decoder detail, no ambiguity about
	// which parse problem is being counted.
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,`), 0o600))

	_, err := LoadConfig(path)
	require.Error(t, err, "a truncated config.json must fail the load")
	msg := err.Error()
	require.Contains(t, msg, loadParseErrorDetail,
		"the load error must still name the parse problem itself, got: %s", msg)
	n := strings.Count(msg, loadParseErrorDetail)
	require.Equal(t, 1, n,
		"the load error must name the parse problem once, got it %d times:\n%s", n, msg)
}
