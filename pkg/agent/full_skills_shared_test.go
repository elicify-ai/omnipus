// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// InstalledFullSkillsTokens: an agent without a granted Full skill reads no
// skill folder, and agents asked in one request share each folder's read.
// The expected value is always what the turn itself would inject
// (renderFullSkills), which neither skips nor shares.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

func writeFullTokensSkill(t *testing.T, skillsDir, slug string) {
	t.Helper()
	dir := filepath.Join(skillsDir, slug)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	md := "---\nname: " + slug + "\ndescription: Fixture skill.\n---\n\n# " + slug + "\n\n" +
		strings.Repeat("One instruction line of "+slug+".\n", 15)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o600))
}

// countSkillOpens returns how often run opened each SKILL.md.
func countSkillOpens(t *testing.T, run func()) map[string]int {
	t.Helper()
	opens := map[string]int{}
	old := skills.CaptureOpenProbe
	defer func() { skills.CaptureOpenProbe = old }()
	skills.CaptureOpenProbe = func(_, path string) { opens[path]++ }
	run()
	return opens
}

func turnFullSkillsTokens(t *testing.T, cb *ContextBuilder) int {
	t.Helper()
	text, err := cb.renderFullSkills("", nil)
	require.NoError(t, err)
	return fullSkillsTokens(text)
}

func TestInstalledFullSkillsTokens_ReadsNothingExactlyWithoutAGrantedFullSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	writeFullTokensSkill(t, filepath.Join(home, "skills"), "global-one")
	writeFullTokensSkill(t, filepath.Join(home, "skills"), "global-two")

	for _, tc := range []struct {
		name   string
		grants []string
		levels map[string]string
		full   bool
	}{
		{name: "no stored level at all", grants: []string{"global-one", "own-one"}},
		{name: "own skill without a stored level", grants: []string{"own-one"}, levels: map[string]string{"global-one": "full"}},
		{name: "empty stored level", grants: []string{"global-one"}, levels: map[string]string{"global-one": ""}},
		{name: "granted skills at the other levels", grants: []string{"global-one", "global-two", "own-one"}, levels: map[string]string{
			"global-one": "name_and_description", "global-two": "name_only", "own-one": "hidden",
		}},
		{name: "global Full skill not granted", grants: []string{"global-two"}, levels: map[string]string{"global-one": "full"}},
		{name: "own Full skill not granted", grants: []string{"global-one"}, levels: map[string]string{"own-one": "full"}},
		{name: "no grants", levels: map[string]string{"global-one": "full", "own-one": "full"}},
		{name: "only a project skill is Full", grants: []string{"global-one"}, levels: map[string]string{"project:ws/global-one": "full"}},
		{name: "global Full skill", grants: []string{"global-one"}, levels: map[string]string{"global-one": "full"}, full: true},
		{name: "own Full skill", grants: []string{"own-one"}, levels: map[string]string{"own-one": "full"}, full: true},
		{name: "grant spelled in another case", grants: []string{" Global-One "}, levels: map[string]string{"global-one": "full"}, full: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace := t.TempDir()
			writeFullTokensSkill(t, filepath.Join(workspace, "skills"), "own-one")
			cb := NewContextBuilder(workspace).WithSkillAllowlist(tc.grants).
				WithLoadedSandbox(&config.OmnipusSandboxConfig{SkillVisibility: tc.levels})

			want := turnFullSkillsTokens(t, cb)
			require.Equal(t, tc.full, want > 0, "fixture: what the turn injects")

			var got int
			var err error
			opens := countSkillOpens(t, func() { got, err = cb.InstalledFullSkillsTokens(nil) })
			require.NoError(t, err)
			require.Equal(t, want, got, "the value must be what the turn injects")
			if tc.full {
				require.NotEmpty(t, opens, "instrument: a Full skill has to be read")
			} else {
				require.Empty(t, opens, "no skill file may be opened")
			}
		})
	}
}

// The folder is removed between two agents of one request: the second agent
// can only answer from the first one's reads, whatever kind of read it needs
// (listing, instructions, or the hash that decides whether a skill is
// verified). A new request must see the removal.
func TestInstalledFullSkillsTokens_SecondAgentOfARequestReadsNoFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	writeFullTokensSkill(t, filepath.Join(home, "skills"), "global-one")
	sandbox := &config.OmnipusSandboxConfig{
		SkillVisibility: map[string]string{"global-one": "full"},
		SkillPolicies:   map[string]string{"global-one": "allow"},
		SkillTrust:      config.SkillTrustAllow,
	}
	newAgent := func() *ContextBuilder {
		return NewContextBuilder(t.TempDir()).WithSkillAllowlist([]string{"global-one"}).WithLoadedSandbox(sandbox)
	}
	first, second := newAgent(), newAgent()
	want := turnFullSkillsTokens(t, first)
	require.Positive(t, want)

	shared := skills.NewSharedReads()
	got, err := first.InstalledFullSkillsTokens(shared)
	require.NoError(t, err)
	require.Equal(t, want, got)

	require.NoError(t, os.RemoveAll(filepath.Join(home, "skills", "global-one")))
	got, err = second.InstalledFullSkillsTokens(shared)
	require.NoError(t, err)
	require.Equal(t, want, got, "the second agent must use the first agent's reads")

	got, err = second.InstalledFullSkillsTokens(skills.NewSharedReads())
	require.NoError(t, err)
	require.Zero(t, got, "a new request must read again")
}

// The skills folder cannot be listed when the first agent asks and can when
// the second does: the failure is not kept for the rest of the request.
func TestInstalledFullSkillsTokens_AFailedListingIsNotShared(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	skillsDir := filepath.Join(home, "skills")
	require.NoError(t, os.WriteFile(skillsDir, []byte("not a folder"), 0o600))
	sandbox := &config.OmnipusSandboxConfig{SkillVisibility: map[string]string{"global-one": "full"}}
	newAgent := func() *ContextBuilder {
		return NewContextBuilder(t.TempDir()).WithSkillAllowlist([]string{"global-one"}).WithLoadedSandbox(sandbox)
	}

	shared := skills.NewSharedReads()
	got, err := newAgent().InstalledFullSkillsTokens(shared)
	require.NoError(t, err)
	require.Zero(t, got)

	require.NoError(t, os.Remove(skillsDir))
	writeFullTokensSkill(t, skillsDir, "global-one")
	second := newAgent()
	want := turnFullSkillsTokens(t, second)
	require.Positive(t, want)
	got, err = second.InstalledFullSkillsTokens(shared)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// Agents whose home is the Omnipus home reach the same folder as their own
// skills folder and as the global one.
func TestInstalledFullSkillsTokens_OneFolderUnderTwoNamesIsReadOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	writeFullTokensSkill(t, filepath.Join(home, "skills"), "global-one")
	sandbox := &config.OmnipusSandboxConfig{SkillVisibility: map[string]string{"global-one": "full"}}
	shared := skills.NewSharedReads()
	opens := countSkillOpens(t, func() {
		for _, workspace := range []string{t.TempDir(), home} {
			cb := NewContextBuilder(workspace).WithSkillAllowlist([]string{"global-one"}).WithLoadedSandbox(sandbox)
			got, err := cb.InstalledFullSkillsTokens(shared)
			require.NoError(t, err)
			require.Positive(t, got)
		}
	})
	require.Equal(t, map[string]int{filepath.Join(home, "skills", "global-one", "SKILL.md"): 1}, opens)
}

func TestInstalledFullSkillsTokens_SharedReadsStillReportEveryAffectedAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	writeFullTokensSkill(t, filepath.Join(home, "skills"), "global-one")
	sandbox := &config.OmnipusSandboxConfig{
		SkillVisibility: map[string]string{"global-one": "full"},
		SkillPolicies:   map[string]string{"global-one": "allow"},
		SkillTrust:      config.SkillTrustAllow,
	}
	newAgent := func(id string) *ContextBuilder {
		return NewContextBuilder(t.TempDir()).WithAgentInfo(id, id).
			WithSkillAllowlist([]string{"global-one"}).WithLoadedSandbox(sandbox)
	}
	ids := []string{"agent-one", "agent-two"}

	t.Run("a skill whose verification cannot be read", func(t *testing.T) {
		records := filepath.Join(home, "system", "skill-install-records.json")
		require.NoError(t, os.MkdirAll(filepath.Dir(records), 0o700))
		require.NoError(t, os.WriteFile(records, []byte("{not json"), 0o600))
		defer func() { require.NoError(t, os.Remove(records)) }()
		logged := captureLogFile(t, logger.ERROR)
		shared := skills.NewSharedReads()
		for _, id := range ids {
			got, err := newAgent(id).InstalledFullSkillsTokens(shared)
			require.NoError(t, err)
			require.Zero(t, got)
		}
		requireOneLogLinePerAgent(t, logged(), "Full skill: skill decision unreadable", ids)
	})

	t.Run("stored levels that cannot be read", func(t *testing.T) {
		dir := filepath.Join(home, "entities", "agents")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		logged := captureLogFile(t, logger.ERROR)
		shared := skills.NewSharedReads()
		for _, id := range ids {
			require.NoError(t, os.WriteFile(filepath.Join(dir, id+".json"), []byte("{not json"), 0o600))
			_, err := newAgent(id).InstalledFullSkillsTokens(shared)
			require.Error(t, err)
		}
		requireOneLogLinePerAgent(t, logged(), "stored skill levels unreadable", ids)
	})
}

func requireOneLogLinePerAgent(t *testing.T, logged, message string, ids []string) {
	t.Helper()
	for _, id := range ids {
		n := 0
		for _, line := range strings.Split(logged, "\n") {
			if strings.Contains(line, message) && strings.Contains(line, id) {
				n++
			}
		}
		require.Equal(t, 1, n, "lines %q naming %s in:\n%s", message, id, logged)
	}
}
