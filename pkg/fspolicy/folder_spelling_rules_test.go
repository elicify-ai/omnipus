//go:build linux || darwin

package fspolicy

// Folder-name spelling rules: separate folders on Linux, protected files and
// folders closed in both spellings, and a refusal when the filesystem cannot
// answer whether two names are the same folder.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	ruleBueroNFC = "B\u00fcro"
	ruleBueroNFD = "B\u0075\u0308ro"
)

func folderRulePolicy(home, work string) FSPolicy {
	guard := BaseHomeGuard(home)
	guard.Allow = append(guard.Allow, AllowRoot{Path: home, Writable: true})
	return FSPolicy{
		WorkDir:   work,
		Scope:     FSScopeConfined,
		CarveOuts: buildCarveOuts(home),
		HomeGuard: guard,
	}
}

func TestFolderSpellingRule_ProtectedStaysClosedBothSpellings(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	userRoot := filepath.Join(base, ruleBueroNFC)
	home := filepath.Join(userRoot, "omnipus")
	work := filepath.Join(home, "workspaces", "w-1", "work")
	require.NoError(t, os.MkdirAll(work, 0o755))
	for rel, body := range map[string]string{
		"master.key":        "KEY",
		"config.json":       "CONFIG",
		"logs/gateway.txt":  "LOG",
		"system/state.json": "STATE",
		"ordinary.txt":      "ORDINARY",
	} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	aliasRoot := filepath.Join(base, "links", ruleBueroNFD)
	require.NoError(t, os.MkdirAll(filepath.Dir(aliasRoot), 0o755))
	require.NoError(t, os.Symlink(userRoot, aliasRoot))
	policy := folderRulePolicy(home, work)
	aliasHome := filepath.Join(aliasRoot, "omnipus")

	for _, rel := range []string{
		"master.key", "config.json", "logs", "logs/gateway.txt",
		"logs/new.txt", "system", "system/state.json", "system/new.txt",
	} {
		storedPath := filepath.Join(home, filepath.FromSlash(rel))
		aliasPath := filepath.Join(aliasHome, filepath.FromSlash(rel))
		require.Truef(t, IsCarveOut(storedPath, policy), "protected path must stay closed: %s", storedPath)
		require.Truef(t, IsCarveOut(aliasPath, policy), "protected path must stay closed through the other spelling: %s", aliasPath)
	}
	require.False(t, IsCarveOut(filepath.Join(home, "ordinary.txt"), policy))
	require.False(t, IsCarveOut(filepath.Join(aliasHome, "ordinary.txt"), policy))
}

func TestFolderSpellingRule_AgentOwnFolderStaysClosedBothSpellings(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	userRoot := filepath.Join(base, ruleBueroNFC)
	home := filepath.Join(userRoot, "omnipus")
	agentHome := filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentHome, 0o755))
	for rel, body := range map[string]string{
		"SOUL.md":              "SOUL",
		"AGENT.md":             "AGENT",
		"MEMORY.md":            "MEMORY",
		"memory/private.txt":   "MEMORY-DATA",
		"sessions/private.txt": "SESSION-DATA",
		"skills/demo/SKILL.md": "SKILL-DATA",
		".omnipus/last.md":     "LAST-DATA",
		"ordinary.txt":         "ORDINARY",
	} {
		p := filepath.Join(agentHome, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	aliasRoot := filepath.Join(base, "links", ruleBueroNFD)
	require.NoError(t, os.MkdirAll(filepath.Dir(aliasRoot), 0o755))
	require.NoError(t, os.Symlink(userRoot, aliasRoot))
	aliasAgent := filepath.Join(aliasRoot, "omnipus", "agents", "self")
	policy := folderRulePolicy(home, agentHome)

	for _, rel := range []string{
		"SOUL.md", "AGENT.md", "MEMORY.md", "HEARTBEAT.md",
		"memory/private.txt", "memory/new.txt",
		"sessions/private.txt", "sessions/new.txt",
		"skills/demo/SKILL.md", "skills/new/SKILL.md",
		".omnipus/last.md", ".omnipus/new.md",
	} {
		storedPath := filepath.Join(agentHome, filepath.FromSlash(rel))
		aliasPath := filepath.Join(aliasAgent, filepath.FromSlash(rel))
		require.Truef(t, IsCarveOut(storedPath, policy), "own folder path must stay closed: %s", storedPath)
		require.Truef(t, IsCarveOut(aliasPath, policy), "own folder path must stay closed through the other spelling: %s", aliasPath)
	}
	require.False(t, IsCarveOut(filepath.Join(agentHome, "ordinary.txt"), policy))
	require.False(t, IsCarveOut(filepath.Join(aliasAgent, "ordinary.txt"), policy))
}

func TestFolderSpellingRule_UnreadableFolderStaysClosed(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "home", "omnipus")
	work := filepath.Join(home, "workspaces", "w-1", "work")
	require.NoError(t, os.MkdirAll(work, 0o755))
	policy := folderRulePolicy(home, work)

	root := filepath.Join(base, "unreadable", ruleBueroNFC)
	require.NoError(t, os.MkdirAll(root, 0o755))
	alias := filepath.Join(base, "unreadable-links", ruleBueroNFD)
	require.NoError(t, os.MkdirAll(filepath.Dir(alias), 0o755))
	require.NoError(t, os.Symlink(root, alias))
	probe := filepath.Join(root, "probe.txt")
	require.NoError(t, os.WriteFile(probe, []byte("probe"), 0o600))
	require.NoError(t, os.Chmod(root, 0o000))
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	if _, statErr := os.Stat(filepath.Join(alias, "probe.txt")); statErr == nil {
		t.Skip("not run: an unreadable folder is still readable for this user")
	}
	require.True(t, IsCarveOut(filepath.Join(home, "logs", "gateway.txt"), policy),
		"a protected path stays closed when the filesystem cannot help")
}
