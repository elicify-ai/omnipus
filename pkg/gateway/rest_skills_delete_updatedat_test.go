package gateway

// #1094, CA ruling 232 addendum and the lead's corrected stamp-gap brief:
// normal skill deletion must advance stored updated_at on changed agents
// and must not rewrite agents without that grant.
// Expectations come from that rule, not the CHECK scratch probe's output.
//
// KNOWN DEBT (not asserted): live GET stays stale after a normal skill delete
// until a roster reload; see debt-list-1094.md.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	skillDeleteStampChanged = "coverage-main"
	skillDeleteStampControl = "coverage-worker"
	skillDeleteStampDoomed  = "stamp-doomed"
	skillDeleteStampKeeper  = "stamp-keeper"
	skillDeleteStampG1      = "11111111-2222-3333-4444-555555555555"
	skillDeleteStampG2      = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

// Test fixture only; not a wire-format type.
type skillDeleteStampFixture struct {
	api          *restAPI
	t0           time.Time
	revision     string
	before       map[string]config.AgentConfig
	controlBytes []byte
}

func readSkillDeleteStampRecord(t *testing.T, api *restAPI, id string) (config.AgentConfig, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(agentstore.RecordsDir(api.homePath), id+".json"))
	require.NoError(t, err, "read durable agent record %s independently of the live roster", id)
	var record config.AgentConfig
	require.NoError(t, json.Unmarshal(raw, &record))
	return record, raw
}

func newSkillDeleteStampFixture(t *testing.T) *skillDeleteStampFixture {
	t.Helper()
	api := l1WU2WiredPermissionAPI(t)
	f9Skill(t, api.homePath, skillDeleteStampDoomed, skillDeleteStampG1)
	f9Skill(t, api.homePath, skillDeleteStampKeeper, skillDeleteStampG2)
	// The brief permits seeded records. A fixed, nonzero T0 must be present
	// before delete, so a nil-to-now stamp cannot substitute for advancement.
	f := &skillDeleteStampFixture{
		api: api, t0: time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
		before: make(map[string]config.AgentConfig),
	}
	store := agentstore.New(api.homePath)
	cfg := *api.agentLoop.GetConfig()
	cfg.Agents.List = append([]config.AgentConfig(nil), cfg.Agents.List...)
	for _, id := range []string{skillDeleteStampChanged, skillDeleteStampControl} {
		names := []string{skillDeleteStampKeeper}
		bindings := map[string]string{skillDeleteStampKeeper: skillDeleteStampG2}
		if id == skillDeleteStampChanged {
			names = []string{skillDeleteStampDoomed, skillDeleteStampKeeper}
			bindings[skillDeleteStampDoomed] = skillDeleteStampG1
		}
		_, err := store.Update(id, func(a *config.AgentConfig) error {
			a.Skills = names
			a.UpdatedAt = &f.t0
			return nil
		})
		require.NoError(t, err, "seed the initial agent %s", id)
		before, raw := readSkillDeleteStampRecord(t, api, id)
		require.Equal(t, &f.t0, before.UpdatedAt, "fixture: known stored T0")
		require.Equal(t, names, before.Skills, "fixture: changed/control skill names")
		require.Equal(t, bindings, before.SkillGrants, "fixture: real generation bindings")
		f.before[id] = before
		if id == skillDeleteStampControl {
			f.controlBytes = raw
		}
		found := false
		for i := range cfg.Agents.List {
			if cfg.Agents.List[i].ID == id {
				cfg.Agents.List[i] = before
				found = true
			}
		}
		require.True(t, found, "fixture: seeded agent %s exists in the initial roster", id)
	}
	// Establish a consistent starting view BEFORE deletion. There is deliberately
	// no reload or manual roster repair between delete and the final disk checks.
	require.NoError(t, api.agentLoop.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, &cfg))
	for _, id := range []string{skillDeleteStampChanged, skillDeleteStampControl} {
		detail := getAgentResp(t, api, id)
		require.Equal(t, &f.t0, detail.UpdatedAt, "fixture: GET starts at the same known T0 as disk")
		require.NotNil(t, detail.Skills)
		require.Equal(t, f.before[id].Skills, *detail.Skills, "fixture: GET sees the initial grant list")
	}
	var err error
	f.revision, err = skills.NewSkillWriter(filepath.Join(api.homePath, "skills")).SkillRevision(skillDeleteStampDoomed)
	require.NoError(t, err)
	require.NotEmpty(t, f.revision, "fixture: delete has a real reviewed skill revision")
	return f
}

func checkSkillDeleteStampResult(t *testing.T, f *skillDeleteStampFixture) {
	t.Helper()
	_, err := os.Stat(filepath.Join(f.api.homePath, "skills", skillDeleteStampDoomed))
	require.ErrorIs(t, err, os.ErrNotExist, "normal delete removes the user skill folder")

	after, _ := readSkillDeleteStampRecord(t, f.api, skillDeleteStampChanged)
	require.NotNil(t, after.UpdatedAt, "CA232: delete persists updated_at on the agent it changes")
	assert.True(t, after.UpdatedAt.After(f.t0),
		"CA232: changed agent disk updated_at must be strictly after pre-delete T0: before=%s after=%s",
		f.t0.Format(time.RFC3339Nano), after.UpdatedAt.Format(time.RFC3339Nano))
	want := f.before[skillDeleteStampChanged]
	want.Skills = []string{skillDeleteStampKeeper}
	want.SkillGrants = map[string]string{skillDeleteStampKeeper: skillDeleteStampG2}
	// Timestamp ordering is asserted above; all other fields remain exact.
	want.UpdatedAt = after.UpdatedAt
	assert.Equal(t, want, after, "delete changes only the target grant and updated_at")

	control, controlBytes := readSkillDeleteStampRecord(t, f.api, skillDeleteStampControl)
	assert.Equal(t, f.controlBytes, controlBytes, "an agent without the deleted grant must remain byte-identical")
	assert.Equal(t, &f.t0, control.UpdatedAt, "control agent must not be stamped")
	assert.Equal(t, f.before[skillDeleteStampControl], control, "all control fields remain unchanged")

	// The corrected brief requires the stored result, not a refreshed live GET.
	// Cross-check the public store reader against the independently read disk file.
	store := agentstore.New(f.api.homePath)
	stored, err := store.Get(skillDeleteStampChanged)
	require.NoError(t, err, "read the changed agent's stored record after delete")
	require.NotNil(t, stored)
	assert.Equal(t, []string{skillDeleteStampKeeper}, stored.Skills, "stored record must no longer contain the deleted grant")
	require.NotNil(t, stored.UpdatedAt, "stored record must contain the changed agent's timestamp")
	assert.True(t, stored.UpdatedAt.After(f.t0),
		"CA232: changed agent stored updated_at must be strictly after pre-delete T0: before=%s after=%s",
		f.t0.Format(time.RFC3339Nano), stored.UpdatedAt.Format(time.RFC3339Nano))
	assert.Equal(t, after.UpdatedAt, stored.UpdatedAt, "stored timestamp must equal the durable changed record")
	controlStored, err := store.Get(skillDeleteStampControl)
	require.NoError(t, err, "read the control agent's stored record after delete")
	require.NotNil(t, controlStored)
	assert.Equal(t, []string{skillDeleteStampKeeper}, controlStored.Skills, "stored record retains the control's unrelated grant")
	assert.Equal(t, &f.t0, controlStored.UpdatedAt, "stored control must retain its pre-delete timestamp")
}

func TestRESTSkillDelete_StampsOnlyChangedAgentsUpdatedAt(t *testing.T) {
	f := newSkillDeleteStampFixture(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete,
		"/api/v1/skills/"+skillDeleteStampDoomed+"?revision="+url.QueryEscape(f.revision), nil)

	f.api.HandleSkills(w, r)

	require.Equal(t, http.StatusOK, w.Code, "real REST skill delete must commit: %s", w.Body.String())
	checkSkillDeleteStampResult(t, f)
}

func TestEditSkillDelete_StampsOnlyChangedAgentsUpdatedAt(t *testing.T) {
	f := newSkillDeleteStampFixture(t)
	rc := &runContextWithOptions{
		homePath: f.api.homePath, configPath: f.api.configPath(),
		cfg: f.api.agentLoop.GetConfig(), agentLoop: f.api.agentLoop,
		runningServices: &services{restAPIRef: f.api}, centralMCPReg: tools.NewMCPRegistry(),
	}
	rc.wireSystemTools() // Real boot wiring supplies the skill-grant editor.
	tool, ok := rc.centralBuiltinReg.Get("edit_skill")
	require.True(t, ok, "fixture: edit_skill is registered through production wiring")
	const session = "skill-delete-stamp-session"
	skills.RecordSeen(session, skillDeleteStampDoomed, f.revision)
	ctx := tools.WithTranscriptSessionID(tools.WithAgentID(context.Background(), skillDeleteStampChanged), session)

	result := tool.Execute(ctx, map[string]any{"action": "delete", "skill": skillDeleteStampDoomed})

	require.False(t, result.IsError, "real edit_skill delete must commit: %s", result.ForLLM)
	checkSkillDeleteStampResult(t, f)
}
