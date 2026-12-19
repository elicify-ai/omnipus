//go:build goolm && stdjson

package tools

// R8 RED tests — V-6 (Mac hands-on 2dc3042ad, fix round R8): a refused
// installed skill folder shows the generic carve-out text ("access denied:
// path is a protected carve-out ..."), which names no setting. C-25 words
// the project-skill gate "refused naming the setting, as for installed
// skills" — so installed skills are expected to name the setting too, and
// the lead's steer fixes the sentences: the existing skill texts, with the
// project skill's tail and its ask text minus the word "project":
//
//	Deny:  "`<slug>` is set to Deny in Skills & Tools. Change its permission there to use it."
//	Ask:   "`<slug>` is a skill this agent may not use yet. Approve it when it is loaded, or change its permission in Skills & Tools."
//
// Oracle: C-25 "What is gated" row (read + helper run), C-11/C-3 wording,
// ST-19 (skill reads and helper runs refused, ordinary files and the editor
// exception keep working). Sentences are the steer's literals, never read
// off the code's current refusal.
//
// RED today: the installed shelf refuses through fspolicy.ErrCarveOut with
// the generic sentence; no installed-skill gate with a reason exists.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	r8DenySentence = "`demo` is set to Deny in Skills & Tools. Change its permission there to use it."
	r8AskSentence  = "`demo` is a skill this agent may not use yet. Approve it when it is loaded, or change its permission in Skills & Tools."
)

// r8PatchSkillGate patches the persisted config of an existing read-boundary
// fixture with a global skill permission for `demo` (trust Allow, so the
// permission value alone decides, as writeD14Permission does). The document
// is patched, never replaced: the fixture's agents list stays exactly as the
// pack persisted it.
func r8PatchSkillGate(t *testing.T, home, permission string) {
	t.Helper()
	path := filepath.Join(home, "config.json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, json.Unmarshal(raw, &document))
	sb, hasSandbox := document["sandbox"].(map[string]any)
	require.True(t, hasSandbox, "the persisted config carries a sandbox object: %s", raw)
	sb["skill_policies"] = map[string]string{"demo": permission}
	sb["skill_trust"] = "allow" // isolate the raw permission; demo stays unverified
	raw, err = json.Marshal(document)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

// r8SeedInstalledGate seeds the granted installed `demo` skill of the
// read-boundary pack with a global skill permission.
func r8SeedInstalledGate(t *testing.T, permission string) *rbFixture {
	t.Helper()
	f, _, _ := newRBSkillsFixture(t, true, false) // granted, non-editor (edit_skill deny)
	r8PatchSkillGate(t, f.home, permission)
	return f
}

// r8RefusalFields reads path with the real read_file tool and returns the
// reason and message of the PermissionDenied refusal it must produce.
func r8RefusalFields(t *testing.T, f *rbFixture, path string) []string {
	t.Helper()
	reader := NewReadFileTool(filepath.Join(f.home, "agents", rbAgentID), true, MaxReadFileSize)
	result := reader.Execute(f.ctx, map[string]any{"path": path})
	require.True(t, result.IsError, "the gated installed skill folder is refused: %s", result.ForLLM)
	var refusal gen.PermissionDenied
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &refusal), "the refusal uses the PermissionDenied carrier: %s", result.ForLLM)
	assert.NotContains(t, result.ForLLM, "needle-instruction-", "no byte of the refused skill reaches the agent")
	return []string{refusal.Reason, refusal.Message}
}

// TestInstalledSkillRefusal_NamesTheSetting is the V-6 pin.
func TestInstalledSkillRefusal_NamesTheSetting(t *testing.T) {
	t.Run("a Deny refusal names Skills & Tools", func(t *testing.T) {
		f := r8SeedInstalledGate(t, "deny")
		assert.Contains(t, r8RefusalFields(t, f, filepath.Join(f.home, "skills", "demo", "SKILL.md")), r8DenySentence)
	})

	t.Run("an unapproved Ask names the skill without the word project", func(t *testing.T) {
		f := r8SeedInstalledGate(t, "ask")
		got := r8RefusalFields(t, f, filepath.Join(f.home, "skills", "demo", "SKILL.md"))
		assert.Contains(t, got, r8AskSentence)
		assert.NotContains(t, got[0]+got[1], "project skill",
			"the installed-skill ask sentence is the C-25 ask text without the word project")
	})

	t.Run("a helper run carries the same sentence", func(t *testing.T) {
		f := r8SeedInstalledGate(t, "deny")
		helper := filepath.Join(f.home, "skills", "demo", "helper.sh")
		rbWrite(t, helper, "#!/bin/sh\nprintf 'R8-HELPER-RAN\\n'\n")
		// Instrument: the exact bytes are executable outside the tool, so a
		// refusal is the gate's answer, not a broken fixture.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, "/bin/sh", helper).CombinedOutput()
		require.NoError(t, ctx.Err(), "fixture deadline is not a permission result")
		require.NoError(t, err, "fixture helper is runnable: %s", output)

		execTool, err := NewExecTool(filepath.Join(f.home, "agents", rbAgentID), true)
		require.NoError(t, err)
		result := execTool.Execute(f.ctx, map[string]any{"command": "/bin/sh " + d14Quote(helper), "timeout_seconds": float64(5)})
		require.True(t, result.IsError, "the helper run is refused: %s", result.ForLLM)
		assert.Contains(t, result.ForLLM, r8DenySentence, "the helper-run refusal names the setting too")
		assert.NotContains(t, result.ForLLM, "R8-HELPER-RAN")
	})

	t.Run("control: the editor exception keeps the folder readable", func(t *testing.T) {
		f, _, demo := newRBSkillsFixture(t, true, true) // granted editor (edit_skill ask)
		r8PatchSkillGate(t, f.home, "deny")
		reader := NewReadFileTool(filepath.Join(f.home, "agents", rbAgentID), true, MaxReadFileSize)
		result := reader.Execute(f.ctx, map[string]any{"path": filepath.Join(demo, "SKILL.md")})
		assert.False(t, result.IsError, "C-11 editor exception: an agent that may edit_skill reads a denied skill's files: %s", result.ForLLM)
	})
}
