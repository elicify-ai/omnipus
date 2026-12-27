// One agents list request reads each skill folder once, however many agents
// there are, and answers the same values as the single-agent request.
// skills.CaptureOpenProbe fires when a listing or an instruction read opens a
// SKILL.md. It does not see the hash that decides whether a skill is verified;
// TestListAgents_FullSkillsTokens_OneVerificationPerRequest covers that read.

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// Skill slugs of the fixture. shared-alpha is the skill set to Full;
// shared-beta and shared-gamma are granted but never Full; own-skill exists
// only in one agent's workspace skills folder.
const (
	fstSkillAlpha = "shared-alpha"
	fstSkillBeta  = "shared-beta"
	fstSkillGamma = "shared-gamma"
	fstSkillOwn   = "own-skill"
)

// fstWriteSkill writes one skill folder with a frontmatter block and a body
// whose size gives the token estimator a real input.
func fstWriteSkill(t *testing.T, skillsDir, slug, bodyLine string) {
	t.Helper()
	dir := filepath.Join(skillsDir, slug)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	md := "---\nname: " + slug + "\ndescription: Fixture skill " + slug + " for the agents list read count.\n---\n\n# " + slug + "\n\n" +
		strings.Repeat(bodyLine+"\n", 20)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".omnipus-identity"), []byte("gen-"+slug+"\n"), 0o600))
}

// TestListAgents_FullSkillsTokens_OneReadPerSkillFolder drives ONE
// GET /api/v1/agents list request over many agents and counts the SKILL.md
// opens CaptureOpenProbe sees: exactly one per folder, shared between the
// agents. No skill of this fixture needs a verification. It then
// checks the list values against the single-agent GET values: with a Full
// skill, without one, and with a skill of its own. An agent whose stored
// record is unreadable gets no value.
func TestListAgents_FullSkillsTokens_OneReadPerSkillFolder(t *testing.T) {
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	tmpDir := t.TempDir()
	t.Setenv(config.EnvHome, tmpDir)

	const (
		idFullA  = "01JXTESTAGENTFSTOKFA001" // granted shared-alpha, which is Full
		idFullB  = "01JXTESTAGENTFSTOKFB001" // granted shared-alpha and shared-gamma
		idNoFull = "01JXTESTAGENTFSTOKNF001" // granted shared-beta only: no Full skill
		idOwn    = "01JXTESTAGENTFSTOKOW001" // its own workspace skill, Full
		idPlain  = "01JXTESTAGENTFSTOKPL001" // granted shared-gamma only: no Full skill
		idBroken = "01JXTESTAGENTFSTOKBR001" // stored record unreadable
	)
	agents := []config.AgentConfig{
		{ID: idFullA, Name: "Full A", Type: config.AgentTypeCustom, Skills: []string{fstSkillAlpha}, Home: filepath.Join(tmpDir, "agents", idFullA)},
		{ID: idFullB, Name: "Full B", Type: config.AgentTypeCustom, Skills: []string{fstSkillAlpha, fstSkillGamma}, Home: filepath.Join(tmpDir, "agents", idFullB)},
		{ID: idNoFull, Name: "No Full", Type: config.AgentTypeCustom, Skills: []string{fstSkillBeta}, Home: filepath.Join(tmpDir, "agents", idNoFull)},
		{ID: idOwn, Name: "Own Skill", Type: config.AgentTypeCustom, Skills: []string{fstSkillOwn}, Home: filepath.Join(tmpDir, "agents", idOwn)},
		{ID: idPlain, Name: "Plain", Type: config.AgentTypeCustom, Skills: []string{fstSkillGamma}, Home: filepath.Join(tmpDir, "agents", idPlain)},
		{ID: idBroken, Name: "Broken Record", Type: config.AgentTypeCustom, Skills: []string{fstSkillAlpha}, Home: filepath.Join(tmpDir, "agents", idBroken)},
	}
	for i := range agents {
		agents[i].SkillGrants = map[string]string{}
		for _, slug := range agents[i].Skills {
			agents[i].SkillGrants[slug] = "gen-" + slug
		}
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         tmpDir,
				DefaultModel: config.DefaultModel{Model: "fst-model"},
				MaxTokens:    4096,
			},
			List: agents,
		},
	}
	// The stored levels: shared-alpha and own-skill are Full for every agent
	// that is granted them; nothing else is.
	cfg.Sandbox.SkillVisibility = map[string]string{fstSkillAlpha: "full", fstSkillOwn: "full"}
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"),
		[]byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`), 0o600))

	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		homePath:      tmpDir,
		taskStore:     task.New(tmpDir + "/tasks"),
		taskLock:      task.TaskFileLock,
	}
	t.Cleanup(func() { api.agentLoop.WaitForActiveRequests() })

	globalDir := filepath.Join(tmpDir, "skills")
	fstWriteSkill(t, globalDir, fstSkillAlpha, "Alpha full-skill instruction line with words to estimate.")
	fstWriteSkill(t, globalDir, fstSkillBeta, "Beta granted-but-not-full instruction line with words.")
	fstWriteSkill(t, globalDir, fstSkillGamma, "Gamma granted-but-not-full instruction line with words.")
	fstWriteSkill(t, filepath.Join(tmpDir, "agents", idOwn, "skills"), fstSkillOwn, "Own workspace full-skill instruction line with words.")

	for i := range agents {
		require.NoError(t, agentstore.New(tmpDir).Create(agents[i].ID, &agents[i]))
	}
	require.NoError(t, os.WriteFile(
		filepath.Join(agentstore.RecordsDir(tmpDir), idBroken+".json"), []byte("{not json"), 0o600))

	// Phase 1 — ONE list request, every SKILL.md open counted.
	opens := map[string]int{}
	oldProbe := skills.CaptureOpenProbe
	t.Cleanup(func() { skills.CaptureOpenProbe = oldProbe })
	skills.CaptureOpenProbe = func(_, path string) {
		if strings.HasSuffix(path, "SKILL.md") {
			opens[path]++
		}
	}
	w := httptest.NewRecorder()
	api.listAgents(w)
	skills.CaptureOpenProbe = oldProbe
	require.Equal(t, http.StatusOK, w.Code, "list request failed; body=%s", w.Body.String())
	var listed []gen.Agent
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed))
	require.Len(t, listed, len(agents))
	byID := make(map[string]gen.Agent, len(listed))
	for _, ag := range listed {
		byID[ag.Id] = ag
	}

	// Exactly one read per skill folder for the whole request: the three
	// global folders and the one own-workspace folder, each opened once.
	expectedOpens := map[string]int{
		filepath.Join(globalDir, fstSkillAlpha, "SKILL.md"):                       1,
		filepath.Join(globalDir, fstSkillBeta, "SKILL.md"):                        1,
		filepath.Join(globalDir, fstSkillGamma, "SKILL.md"):                       1,
		filepath.Join(tmpDir, "agents", idOwn, "skills", fstSkillOwn, "SKILL.md"): 1,
	}
	require.Equal(t, expectedOpens, opens,
		"one list request must open every skill folder exactly once, shared between the agents")

	// Phase 2 — the list values equal the single-agent GET values. The
	// single-agent request for idBroken fails as a whole: its record is
	// unreadable.
	for _, ac := range agents {
		if ac.ID == idBroken {
			continue
		}
		wSingle := httptest.NewRecorder()
		api.getAgent(wSingle, ac.ID)
		require.Equal(t, http.StatusOK, wSingle.Code, "GET agent %s failed; body=%s", ac.ID, wSingle.Body.String())
		var single gen.Agent
		require.NoError(t, json.Unmarshal(wSingle.Body.Bytes(), &single))

		got, want := byID[ac.ID].FullSkillsTokens, single.FullSkillsTokens
		require.NotNil(t, want, "agent %s: the single-agent answer must have a value", ac.ID)
		require.NotNil(t, got, "agent %s: list value must be present like the single-agent answer", ac.ID)
		require.Equal(t, *want, *got, "agent %s: list value must equal the single-agent value", ac.ID)
	}

	// And the values themselves: a real charge for the Full agents, 0 for the
	// agents without a granted Full skill, absent for the unreadable record.
	require.NotNil(t, byID[idFullA].FullSkillsTokens)
	require.Greater(t, *byID[idFullA].FullSkillsTokens, 0, "a Full skill must charge tokens")
	require.NotNil(t, byID[idFullB].FullSkillsTokens)
	require.Equal(t, *byID[idFullA].FullSkillsTokens, *byID[idFullB].FullSkillsTokens,
		"the same single Full skill must charge the same tokens")
	require.NotNil(t, byID[idOwn].FullSkillsTokens)
	require.Greater(t, *byID[idOwn].FullSkillsTokens, 0, "an own Full skill must charge tokens")
	require.NotEqual(t, *byID[idFullA].FullSkillsTokens, *byID[idOwn].FullSkillsTokens,
		"different Full skills must charge different tokens")
	for _, id := range []string{idNoFull, idPlain} {
		require.NotNil(t, byID[id].FullSkillsTokens, "agent %s: still reports a value", id)
		require.Equal(t, 0, *byID[id].FullSkillsTokens, "agent %s: no granted Full skill must charge 0", id)
	}
	require.Nil(t, byID[idBroken].FullSkillsTokens,
		"an unreadable stored record must report no value")
}

// fstListAPI returns the API over home for the given agents, listed in the
// given order. Every agent holds its skills as fstWriteSkill installed them.
func fstListAPI(t *testing.T, home string, sandbox config.OmnipusSandboxConfig, agents []config.AgentConfig) *restAPI {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	t.Setenv(config.EnvHome, home)
	for i := range agents {
		agents[i].Name, agents[i].Type = agents[i].ID, config.AgentTypeCustom
		agents[i].Home = filepath.Join(home, "agents", agents[i].ID)
		agents[i].SkillGrants = map[string]string{}
		for _, slug := range agents[i].Skills {
			agents[i].SkillGrants[slug] = "gen-" + slug
		}
		require.NoError(t, agentstore.New(home).Create(agents[i].ID, &agents[i]))
	}
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"),
		[]byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`), 0o600))
	api := &restAPI{
		agentLoop: mustAgentLoop(t, &config.Config{
			Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
			Agents: config.AgentsConfig{
				Defaults: config.AgentDefaults{
					Home:         home,
					DefaultModel: config.DefaultModel{Model: "fst-model"},
					MaxTokens:    4096,
				},
				List: agents,
			},
			Sandbox: sandbox,
		}, bus.NewMessageBus(), &restMockProvider{}),
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(filepath.Join(home, "tasks")),
		taskLock:      task.TaskFileLock,
	}
	t.Cleanup(func() { api.agentLoop.WaitForActiveRequests() })
	return api
}

// fstGet answers one GET request into out.
func fstGet(t *testing.T, api *restAPI, path string, out any) {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleAgents(w, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, w.Code, "GET %s: %s", path, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
}

// fstListed is one GET /api/v1/agents: the value of every agent, after
// checking that the agents came in the given order and that each value is the
// one the agent's own GET, which shares nothing, answers.
func fstListed(t *testing.T, api *restAPI, agents []config.AgentConfig) map[string]int {
	t.Helper()
	var listed []gen.Agent
	fstGet(t, api, "/api/v1/agents", &listed)
	require.Len(t, listed, len(agents))
	values := map[string]int{}
	for i, ag := range listed {
		require.Equal(t, agents[i].ID, ag.Id, "the agents must be answered in the order under test")
		var own gen.Agent
		fstGet(t, api, "/api/v1/agents/"+ag.Id, &own)
		require.NotNil(t, own.FullSkillsTokens, "agent %s: own answer", ag.Id)
		require.NotNil(t, ag.FullSkillsTokens, "agent %s: list answer", ag.Id)
		require.Equal(t, *own.FullSkillsTokens, *ag.FullSkillsTokens,
			"agent %s: the list must give the value of the agent's own answer", ag.Id)
		values[ag.Id] = *ag.FullSkillsTokens
	}
	return values
}

// fstInBothOrders runs check with the agents in the given and in the reverse
// order, each in a home of its own.
func fstInBothOrders(t *testing.T, newAgents func() []config.AgentConfig, check func(t *testing.T, home string, agents []config.AgentConfig)) {
	t.Helper()
	t.Run("given order", func(t *testing.T) { check(t, t.TempDir(), newAgents()) })
	t.Run("reverse order", func(t *testing.T) {
		agents := newAgents()
		slices.Reverse(agents)
		check(t, t.TempDir(), agents)
	})
}

// fstRequireCharge checks that the values of two agents differ by exactly the
// difference between the two instruction texts they must be charged for (one
// token of rounding), so neither agent is charged for another text or twice.
func fstRequireCharge(t *testing.T, slug string, got int, line string, other int, otherLine string) {
	t.Helper()
	size := func(line string) int { return agent.FullSkillBlockTokens(slug, strings.Repeat(line+"\n", 20)) }
	require.InDelta(t, size(line)-size(otherLine), got-other, 1)
}

// fstApprove records a person's approval of the skill as it is now.
func fstApprove(t *testing.T, skillsDir, slug string) {
	t.Helper()
	_, revision, err := skills.SkillVerified(skillsDir, slug)
	require.NoError(t, err)
	require.NoError(t, skills.RecordTrustApproval(skillsDir, skills.TrustApproval{
		Key: slug, Revision: revision, ApprovedBy: "tester", ApprovedAt: time.Now(),
	}))
}

// Two agents have their own copy of a skill that is also installed for
// everyone. Each is charged for its own copy only, the third agent for the
// common one.
func TestListAgents_FullSkillsTokens_SameSkillInTwoWorkspaces(t *testing.T) {
	const (
		idShort  = "01JXTESTAGENTFSTWSSH001"
		idLong   = "01JXTESTAGENTFSTWSLO001"
		idCommon = "01JXTESTAGENTFSTWSCO001"
	)
	short := "Short."
	common := strings.Repeat("The common copy. ", 10)
	long := strings.Repeat("The long copy of one workspace. ", 40)

	fstInBothOrders(t, func() []config.AgentConfig {
		return []config.AgentConfig{
			{ID: idShort, Skills: []string{fstSkillAlpha}},
			{ID: idLong, Skills: []string{fstSkillAlpha}},
			{ID: idCommon, Skills: []string{fstSkillAlpha}},
		}
	}, func(t *testing.T, home string, agents []config.AgentConfig) {
		fstWriteSkill(t, filepath.Join(home, "skills"), fstSkillAlpha, common)
		fstWriteSkill(t, filepath.Join(home, "agents", idShort, "skills"), fstSkillAlpha, short)
		fstWriteSkill(t, filepath.Join(home, "agents", idLong, "skills"), fstSkillAlpha, long)
		api := fstListAPI(t, home, config.OmnipusSandboxConfig{
			SkillVisibility: map[string]string{fstSkillAlpha: "full"},
		}, agents)

		got := fstListed(t, api, agents)
		require.Positive(t, got[idShort])
		fstRequireCharge(t, fstSkillAlpha, got[idCommon], common, got[idShort], short)
		fstRequireCharge(t, fstSkillAlpha, got[idLong], long, got[idShort], short)
	})
}

// The same installed skill is allowed for one agent, denied for the next and
// an open question for a third; a second skill waits for a person's approval.
// Only an allowed, approved skill is charged, whoever is asked first.
func TestListAgents_FullSkillsTokens_EachAgentKeepsItsOwnDecision(t *testing.T) {
	const (
		idAllow   = "01JXTESTAGENTFSTDCAL001"
		idDeny    = "01JXTESTAGENTFSTDCDE001"
		idAsk     = "01JXTESTAGENTFSTDCAS001"
		idPending = "01JXTESTAGENTFSTDCPE001"
		idBoth    = "01JXTESTAGENTFSTDCBO001"
	)
	policy := func(p config.ToolPolicy) *config.AgentToolsCfg {
		return &config.AgentToolsCfg{Skills: &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{fstSkillAlpha: p}}}
	}

	fstInBothOrders(t, func() []config.AgentConfig {
		return []config.AgentConfig{
			{ID: idAllow, Skills: []string{fstSkillAlpha}, Tools: policy(config.ToolPolicyAllow)},
			{ID: idPending, Skills: []string{fstSkillBeta}},
			{ID: idAsk, Skills: []string{fstSkillAlpha}, Tools: policy(config.ToolPolicyAsk)},
			{ID: idBoth, Skills: []string{fstSkillAlpha, fstSkillBeta}},
			{ID: idDeny, Skills: []string{fstSkillAlpha}, Tools: policy(config.ToolPolicyDeny)},
		}
	}, func(t *testing.T, home string, agents []config.AgentConfig) {
		globalDir := filepath.Join(home, "skills")
		fstWriteSkill(t, globalDir, fstSkillAlpha, "An approved instruction line.")
		fstWriteSkill(t, globalDir, fstSkillBeta, "An instruction line nobody approved yet.")
		fstApprove(t, globalDir, fstSkillAlpha)
		api := fstListAPI(t, home, config.OmnipusSandboxConfig{
			SkillVisibility: map[string]string{fstSkillAlpha: "full", fstSkillBeta: "full"},
			SkillPolicies:   map[string]string{fstSkillAlpha: "allow", fstSkillBeta: "allow"},
			SkillTrust:      config.SkillTrustAsk,
		}, agents)

		got := fstListed(t, api, agents)
		charge := got[idAllow]
		require.Positive(t, charge)
		require.Equal(t, map[string]int{idAllow: charge, idBoth: charge, idDeny: 0, idAsk: 0, idPending: 0}, got)
	})
}

// A skill is changed and approved again between two list requests: the second
// answers for the new text.
func TestListAgents_FullSkillsTokens_NextRequestSeesAChangedSkill(t *testing.T) {
	const id = "01JXTESTAGENTFSTNEXT001"
	before, after := "The first text.", strings.Repeat("The changed and longer text. ", 10)
	home := t.TempDir()
	globalDir := filepath.Join(home, "skills")
	fstWriteSkill(t, globalDir, fstSkillAlpha, before)
	fstApprove(t, globalDir, fstSkillAlpha)
	agents := []config.AgentConfig{{ID: id, Skills: []string{fstSkillAlpha}}}
	api := fstListAPI(t, home, config.OmnipusSandboxConfig{
		SkillVisibility: map[string]string{fstSkillAlpha: "full"},
		SkillPolicies:   map[string]string{fstSkillAlpha: "allow"},
		SkillTrust:      config.SkillTrustAsk,
	}, agents)

	first := fstListed(t, api, agents)[id]
	require.Positive(t, first)

	fstWriteSkill(t, globalDir, fstSkillAlpha, after)
	fstApprove(t, globalDir, fstSkillAlpha)
	second := fstListed(t, api, agents)[id]
	fstRequireCharge(t, fstSkillAlpha, second, after, first, before)
}

// The hash that decides whether a skill is verified is taken once per request.
// A file is added to the approved skill's folder after the first agent was
// answered, at the moment the second agent's own skill is opened. A second
// hash would no longer match the approval, and the second agent would be
// charged nothing, as both agents are in the next request.
func TestListAgents_FullSkillsTokens_OneVerificationPerRequest(t *testing.T) {
	const (
		idFirst  = "01JXTESTAGENTFSTVERI001"
		idSecond = "01JXTESTAGENTFSTVERI002"
	)
	home := t.TempDir()
	globalDir := filepath.Join(home, "skills")
	ownDir := filepath.Join(home, "agents", idSecond, "skills")
	fstWriteSkill(t, globalDir, fstSkillAlpha, "An approved instruction line.")
	fstApprove(t, globalDir, fstSkillAlpha)
	fstWriteSkill(t, ownDir, fstSkillOwn, "A skill of the second agent.")
	agents := []config.AgentConfig{
		{ID: idFirst, Skills: []string{fstSkillAlpha}},
		{ID: idSecond, Skills: []string{fstSkillAlpha}},
	}
	api := fstListAPI(t, home, config.OmnipusSandboxConfig{
		SkillVisibility: map[string]string{fstSkillAlpha: "full"},
		SkillPolicies:   map[string]string{fstSkillAlpha: "allow"},
		SkillTrust:      config.SkillTrustAsk,
	}, agents)
	charge := fstListed(t, api, agents)[idFirst]
	require.Positive(t, charge)

	oldProbe := skills.CaptureOpenProbe
	t.Cleanup(func() { skills.CaptureOpenProbe = oldProbe })
	changes := 0
	var changeErr error
	skills.CaptureOpenProbe = func(_, path string) {
		if path == filepath.Join(ownDir, fstSkillOwn, "SKILL.md") {
			changes++
			changeErr = os.WriteFile(filepath.Join(globalDir, fstSkillAlpha, "added.md"), []byte("added"), 0o600)
		}
	}
	var listed []gen.Agent
	fstGet(t, api, "/api/v1/agents", &listed)
	skills.CaptureOpenProbe = oldProbe
	require.NoError(t, changeErr)
	require.Equal(t, 1, changes, "the folder must have changed once, during the request")
	require.Len(t, listed, len(agents))
	for i, ag := range listed {
		require.Equal(t, agents[i].ID, ag.Id)
		require.NotNil(t, ag.FullSkillsTokens)
		require.Equal(t, charge, *ag.FullSkillsTokens, "agent %s: the skill must not be verified again", ag.Id)
	}

	require.Equal(t, map[string]int{idFirst: 0, idSecond: 0}, fstListed(t, api, agents),
		"the added file must end the approval from the next request on")
}
