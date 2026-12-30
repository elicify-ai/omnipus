package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Helpers extracted unchanged from old tests that were left out for the lead
// (wu23_grep_command_test.go, shell_skill_operands_uat1_f8_test.go), because
// other tests in this package still use them. Defined exactly once here.

type f8Fixture struct {
	home, agentHome, granted, other string
}

func f8Setup(t *testing.T) f8Fixture {
	t.Helper()
	home := realTempDir(t)
	t.Setenv(config.EnvHome, home)
	f := f8Fixture{home: home, agentHome: filepath.Join(home, "agents", "self")}
	for _, slug := range []string{"f8-granted", "f8-other"} {
		dir := filepath.Join(home, "skills", slug)
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "scripts"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+slug+"\ndescription: f8\n---\n\nBody.\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "scripts", "x.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	}
	for _, control := range []string{".staging", ".swap"} {
		require.NoError(t, os.MkdirAll(filepath.Join(home, "skills", control, "f8-granted"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(home, "skills", control, "f8-granted", "SKILL.md"), []byte("x"), 0o644))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(home, "system", "skill-history", "f8-granted", "versions"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, "system", "skill-history", "f8-granted", "versions", "v1.json"), []byte("{}"), 0o644))
	realTurnPolicy(t, home, "f8-granted", false) // persists agent "self" granted f8-granted, bound to a stamp
	f.granted = filepath.Join(home, "skills", "f8-granted")
	f.other = filepath.Join(home, "skills", "f8-other")
	return f
}

func f8Tool(t *testing.T, f f8Fixture, restrict bool) *ExecTool {
	t.Helper()
	tool, err := NewExecTool(f.agentHome, restrict)
	require.NoError(t, err)
	return tool
}

func f8Ctx() context.Context { return WithAgentID(context.Background(), "self") }

func wu23Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
