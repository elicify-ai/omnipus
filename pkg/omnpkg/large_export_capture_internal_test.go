package omnpkg

// large_export_capture_internal_test.go — ExportToFile's agent capture
// (large files LJ-05, DLJ-3; CA ruling 43 (b)): each agent is read under the
// source's entity lock (AgentLocker, agentstore.Store.CaptureForExport in the
// gateway) and its files go through the run's capture sink, so agent files
// beyond the 8 MiB memory budget live in the private store, not in memory.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// lockSource is an efSource that is also an AgentLocker: it records each
// CaptureAgent call and every store read made while the lock is held.
type lockSource struct {
	efSource
	st *lockState
}

type lockState struct {
	inside      bool
	calls       []string
	readInside  []string // "record:<id>" and "home:<id>" reads under the lock
	readOutside []string
	refuse      error // CaptureAgent returns it without calling read
	records     map[string]string
}

func (s lockSource) note(what string) {
	if s.st.inside {
		s.st.readInside = append(s.st.readInside, what)
	} else {
		s.st.readOutside = append(s.st.readOutside, what)
	}
}

func (s lockSource) AgentRecord(id string) ([]byte, error) {
	s.note("record:" + id)
	if r, ok := s.st.records[id]; ok {
		return []byte(r), nil
	}
	return s.efSource.AgentRecord(id)
}

func (s lockSource) AgentHomeDir(id string) (string, error) {
	s.note("home:" + id)
	return s.efSource.AgentHomeDir(id)
}

func (s lockSource) CaptureAgent(id string, read func() error) error {
	s.st.calls = append(s.st.calls, id)
	if s.st.refuse != nil {
		return s.st.refuse
	}
	s.st.inside = true
	defer func() { s.st.inside = false }()
	return read()
}

// ecWorld: n agents a00..a(n-1), each with a SOUL.md of soulSize bytes; no
// item kinds registered.
func ecWorld(t *testing.T, n, soulSize int) (efHost, efSource, []string) {
	t.Helper()
	withOnlyKinds(t)
	cfg := &config.Config{}
	src := efSource{resolveSource: resolveSource{names: map[string]string{}, core: map[string]bool{}}, homes: map[string]string{}}
	ids := make([]string, 0, n)
	for i := range n {
		id := fmt.Sprintf("a%02d", i)
		ids = append(ids, id)
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: id})
		src.names[id] = "agent " + id
		home := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(home, AgentSoulName), bytes.Repeat([]byte{'a' + byte(i%26)}, soulSize), 0o600))
		src.homes[id] = home
	}
	h := efHost{resolveHost: resolveHost{cfg: cfg, core: map[string]bool{}, builtins: map[string]bool{}}, rc: &RunContext{}}
	return h, src, ids
}

func TestLJExportToFileAgentCapture(t *testing.T) {
	ctx := context.Background()

	t.Run("agent_files_beyond_the_memory_budget_go_to_the_private_store", func(t *testing.T) {
		// 10 SOUL.md files of the 1 MiB per-file limit: 10 MiB of agent
		// files, more than the 8 MiB budget, with no other kind captured.
		h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
		dir := t.TempDir()
		got, err := ExportToFile(ctx, h, src, Selection{AgentIDs: ids}, dir, ExportOptions{})
		require.NoError(t, err)
		ents, err := os.ReadDir(filepath.Join(dir, ExportPrivateDir))
		require.NoError(t, err)
		require.NotEmpty(t, ents, "agent captures over the budget live in dir/private")
		require.Equal(t, ids, got.AgentIDs)
		require.Equal(t, map[string]int{ElementTypeAgent: 10}, got.Counts)

		// The bundle carries every SOUL.md with its bytes (extraction checks
		// each file's size and SHA-256 against the manifest).
		f, err := os.Open(got.Path)
		require.NoError(t, err)
		defer f.Close()
		payload := t.TempDir()
		rep, err := ExtractPackage(ctx, f, ExtractOptions{PayloadDir: payload})
		require.NoError(t, err)
		require.Len(t, rep.Manifest.Elements, 10)
		for i, el := range rep.Manifest.Elements {
			soul := agentSoulPath(ids[i])
			require.Contains(t, el.Files, soul)
			body, err := os.ReadFile(filepath.Join(payload, filepath.FromSlash(soul)))
			require.NoError(t, err)
			require.Equal(t, bytes.Repeat([]byte{'a' + byte(i%26)}, MaxAgentFileBytes), body)
		}
	})

	t.Run("each_agent_is_read_under_its_lock_once", func(t *testing.T) {
		h, src, _ := ecWorld(t, 2, 10)
		st := &lockState{}
		ls := lockSource{efSource: src, st: st}
		_, err := ExportToFile(ctx, h, ls, Selection{AgentIDs: []string{"a01", "a00"}}, t.TempDir(), ExportOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{"a00", "a01"}, st.calls, "one lock per agent, in resolved order")
		require.Equal(t, []string{"record:a00", "home:a00", "record:a01", "home:a01"}, st.readInside,
			"the record and the agent folder are read while the agent's lock is held")
	})

	t.Run("a_lock_refusal_passes_through_and_writes_no_bundle", func(t *testing.T) {
		h, src, _ := ecWorld(t, 2, 10)
		sentinel := errors.New("agent lock refused")
		ls := lockSource{efSource: src, st: &lockState{refuse: sentinel}}
		dir := t.TempDir()
		_, err := ExportToFile(ctx, h, ls, Selection{AgentIDs: []string{"a00", "a01"}}, dir, ExportOptions{})
		require.ErrorIs(t, err, sentinel)
		require.NotContains(t, efDirEntries(t, dir), ExportBundleName)
		require.NotContains(t, efDirEntries(t, dir), ExportPartName)
	})

	t.Run("left_out_and_needs_match_the_landed_export", func(t *testing.T) {
		h, src, _ := ecWorld(t, 2, 10)
		st := &lockState{records: map[string]string{
			"a00": `{"id":"a00","name":"agent a00","skills":["web"],"tools":{"mcp":{"servers":[{"id":"gh"}]}}}`,
			"a01": `{"id":"a01","name":"agent a01","subagents":{"executor":{"env_overrides":{"API_KEY":"value"}}}}`,
		}}
		ls := lockSource{efSource: src, st: st}
		sel := Selection{AgentIDs: []string{"a00", "a01"}}
		got, err := ExportToFile(ctx, h, ls, sel, t.TempDir(), ExportOptions{})
		require.NoError(t, err)
		agents, err := collectAgents(ctx, ls, []string{"a00", "a01"})
		require.NoError(t, err)
		want, err := bundleLeftOut(agents, effectiveTypes(sel, ScopeAgents))
		require.NoError(t, err)
		require.Equal(t, want, got.LeftOut, "bundle-wide rows, then each agent's own rows with its source_id")
		require.True(t, slices.ContainsFunc(got.LeftOut, func(r LeftOutItem) bool {
			return r.SourceID == "a00" && r.Type == LeftOutTypeSkill
		}), "a00's own skill row is carried with its source_id")
		require.Equal(t, []NeedsSecret{{Name: "API_KEY", UsedBy: "a01", Kind: NeedsSecretKindExecutorEnv}}, got.NeedsSecret)
		require.Equal(t, bundleNeedsSecrets(agents), got.NeedsSecret)
		m := efManifest(t, got.Path)
		require.Equal(t, want, m.LeftOut)
	})
}

// TestLJBundleLeftOutAgentCountTexts: the bundle-wide session and team rows
// use the one-agent texts for one agent and the plural texts for several, on
// the landed in-memory path (bundleLeftOut) and on ExportToFile alike.
func TestLJBundleLeftOutAgentCountTexts(t *testing.T) {
	ctx := context.Background()
	h, src, ids := ecWorld(t, 2, 10)
	rowText := func(rows []LeftOutItem, typ string) string {
		for _, r := range rows {
			if r.Type == typ && r.SourceID == "" {
				return r.Message
			}
		}
		return ""
	}
	for _, tc := range []struct {
		ids           []string
		session, team string
	}{
		{ids[:1], leftOutMsgSession, leftOutMsgTeam},
		{ids, leftOutMsgSessionMany, leftOutMsgTeamMany},
	} {
		agents, err := collectAgents(ctx, src, tc.ids)
		require.NoError(t, err)
		rows, err := bundleLeftOut(agents, nil)
		require.NoError(t, err)
		require.Equal(t, tc.session, rowText(rows, LeftOutTypeSession), "%d agents", len(tc.ids))
		require.Equal(t, tc.team, rowText(rows, LeftOutTypeTeam), "%d agents", len(tc.ids))
		h.rc = &RunContext{}
		got, err := ExportToFile(ctx, h, src, Selection{AgentIDs: tc.ids}, t.TempDir(), ExportOptions{})
		require.NoError(t, err)
		require.Equal(t, tc.session, rowText(got.LeftOut, LeftOutTypeSession), "%d agents", len(tc.ids))
		require.Equal(t, tc.team, rowText(got.LeftOut, LeftOutTypeTeam), "%d agents", len(tc.ids))
	}
}
