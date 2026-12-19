package agentstore

// #1094, CA ruling 232 addendum and the test-author stamp-gap brief:
// a skill-grant write changing a kept agent must persist a strictly newer
// updated_at; a no-op must leave the entire stored record unchanged.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const skillStampAgentID = "stamp-agent"

func readSkillStampRecord(t *testing.T, s *Store) (config.AgentConfig, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.Dir(), skillStampAgentID+".json"))
	require.NoError(t, err, "read the durable record independently of Store.Get")
	var record config.AgentConfig
	require.NoError(t, json.Unmarshal(raw, &record))
	return record, raw
}

func newSkillStampStore(t *testing.T, at time.Time, bindTarget bool) *Store {
	t.Helper()
	s := newTestStore(t)
	t.Setenv(config.EnvHome, s.home)
	sd30Folder(t, s.home, "stamp-keeper", sd30G2)
	if bindTarget {
		sd30Folder(t, s.home, "stamp-target", sd30G1)
	}
	require.NoError(t, s.Create(skillStampAgentID, &config.AgentConfig{
		ID: skillStampAgentID, Name: "Skill stamp fixture", Description: "Keep unrelated agent fields",
		Skills: []string{"stamp-target", "stamp-keeper"}, UpdatedAt: &at,
	}))
	before, _ := readSkillStampRecord(t, s)
	require.Equal(t, &at, before.UpdatedAt, "fixture: known T0 must already be stored")
	require.Equal(t, []string{"stamp-target", "stamp-keeper"}, before.Skills)
	wantBindings := map[string]string{"stamp-keeper": sd30G2}
	if bindTarget {
		wantBindings["stamp-target"] = sd30G1
	}
	require.Equal(t, wantBindings, before.SkillGrants, "fixture: the target binding is present only when requested")
	return s
}

func checkSkillStampBindingAdded(t *testing.T, before, after config.AgentConfig) {
	t.Helper()
	require.NotNil(t, after.UpdatedAt, "CA232: a real binding write persists updated_at")
	require.True(t, after.UpdatedAt.After(*before.UpdatedAt),
		"CA232: binding must persist updated_at strictly after stored T0: before=%s after=%s",
		before.UpdatedAt.Format(time.RFC3339Nano), after.UpdatedAt.Format(time.RFC3339Nano))
	want := before
	want.SkillGrants = map[string]string{"stamp-target": sd30G1, "stamp-keeper": sd30G2}
	// The dynamic timestamp was checked independently above; every other field
	// must equal the before-image with only the requested binding added.
	want.UpdatedAt = after.UpdatedAt
	assert.Equal(t, want, after, "adding one binding changes no unrelated agent field")
}

func TestAddSkillBindings_ChangedAgentUpdatedAtStrictlyNewer(t *testing.T) {
	// A fixed past T0 avoids relying on the resolution of two adjacent clock reads.
	t0 := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	s := newSkillStampStore(t, t0, false)
	before, _ := readSkillStampRecord(t, s)

	added, err := s.AddSkillBindings(skillStampAgentID, map[string]string{"stamp-target": sd30G1})

	require.NoError(t, err)
	require.Equal(t, map[string]string{"stamp-target": sd30G1}, added, "the missing binding really was added")
	after, _ := readSkillStampRecord(t, s)
	checkSkillStampBindingAdded(t, before, after)
}

func TestAddSkillBindings_NoMissingBindingPreservesStoredRecord(t *testing.T) {
	t0 := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	s := newSkillStampStore(t, t0, true)
	before, beforeBytes := readSkillStampRecord(t, s)

	added, err := s.AddSkillBindings(skillStampAgentID, map[string]string{"stamp-target": sd30G1})

	require.NoError(t, err)
	assert.Empty(t, added, "an already-bound skill adds nothing")
	after, afterBytes := readSkillStampRecord(t, s)
	assert.Equal(t, beforeBytes, afterBytes, "no missing binding means the stored record stays byte-identical")
	assert.Equal(t, &t0, after.UpdatedAt, "a no-op must not stamp updated_at")
	assert.Equal(t, before, after, "no-op binding preserves every agent field")
}

func TestRemoveSkillGrant_AbsentGrantPreservesStoredRecord(t *testing.T) {
	t0 := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	s := newSkillStampStore(t, t0, true)
	before, beforeBytes := readSkillStampRecord(t, s)
	require.NotContains(t, before.Skills, "stamp-absent", "fixture: no target name is held")
	require.NotContains(t, before.SkillGrants, "stamp-absent", "fixture: no target binding is held")

	changed, err := s.RemoveSkillGrant(skillStampAgentID, "stamp-absent")

	require.NoError(t, err)
	assert.False(t, changed, "removing an absent grant changes nothing")
	after, afterBytes := readSkillStampRecord(t, s)
	assert.Equal(t, beforeBytes, afterBytes, "absent grant removal must leave the record byte-identical")
	assert.Equal(t, &t0, after.UpdatedAt, "absent grant removal must not stamp updated_at")
	assert.Equal(t, before, after, "absent grant removal preserves every agent field")
}

func TestRemoveSkillGrant_FutureUpdatedAtStillAdvances(t *testing.T) {
	// The brief's +1h boundary forces the stored-time guard, without a sleep.
	t0 := time.Now().UTC().Add(time.Hour)
	s := newSkillStampStore(t, t0, true)
	before, _ := readSkillStampRecord(t, s)
	require.True(t, t0.After(time.Now().UTC()), "fixture: stored T0 is still ahead of the clock")

	changed, err := s.RemoveSkillGrant(skillStampAgentID, "stamp-target")

	require.NoError(t, err)
	require.True(t, changed, "the held grant really was removed")
	after, _ := readSkillStampRecord(t, s)
	require.NotNil(t, after.UpdatedAt, "CA232: a real removal persists updated_at")
	require.True(t, after.UpdatedAt.After(t0),
		"CA232: removal must advance even a future stored T0: before=%s after=%s",
		t0.Format(time.RFC3339Nano), after.UpdatedAt.Format(time.RFC3339Nano))
	want := before
	want.Skills = []string{"stamp-keeper"}
	want.SkillGrants = map[string]string{"stamp-keeper": sd30G2}
	want.UpdatedAt = after.UpdatedAt
	assert.Equal(t, want, after, "only the target grant and timestamp change")
}

func TestAddSkillBindings_FutureUpdatedAtStillAdvances(t *testing.T) {
	// Same boundary through the other public writer, not a direct helper call.
	t0 := time.Now().UTC().Add(time.Hour)
	s := newSkillStampStore(t, t0, false)
	before, _ := readSkillStampRecord(t, s)
	require.True(t, t0.After(time.Now().UTC()), "fixture: stored T0 is still ahead of the clock")

	added, err := s.AddSkillBindings(skillStampAgentID, map[string]string{"stamp-target": sd30G1})

	require.NoError(t, err)
	require.Equal(t, map[string]string{"stamp-target": sd30G1}, added)
	after, _ := readSkillStampRecord(t, s)
	checkSkillStampBindingAdded(t, before, after)
}
