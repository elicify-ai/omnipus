//go:build linux && goolm && stdjson

package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const p1FileSkill = "folder-notes"
const p1FilePayload = "Fixture template, item 1703."
const p1HelperOutput = "2305 script result: 42"
const p1SkillInstruction = "Fixture instructions for folder-notes."

// A fresh test process owns the irreversible kernel policy. Destructive
// fixture leaves also use this boundary even if the kernel lock is off.
func p1FolderLeaf(t *testing.T, locked, destructive bool) bool {
	t.Helper()
	if os.Getenv("OMNIPUS_P1_FOLDER_LEAF") == t.Name() {
		return false
	}
	if !locked && !destructive {
		return false
	}
	if destructive && os.Getenv("HEAVY_SLOT") != "remote" && os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Fatal("BLOCKED: S-80 filesystem fixture must run on a build runner")
	}
	if destructive {
		// The runner parent reserves the fixed absolute path exclusively. The
		// normal test temp directory owns the fixture after the child exits.
		t.Setenv("TMPDIR", "/tmp")
	}
	scratch := t.TempDir()
	if destructive {
		require.NoError(t, os.Mkdir(p1MountScratch, 0700), "fixture root must not already exist")
		t.Cleanup(func() {
			assert.NoError(t, os.Rename(p1MountScratch, filepath.Join(scratch, "folder-fixture")))
		})
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	selector := "^" + strings.ReplaceAll(regexp.QuoteMeta(t.Name()), "/", "$/^") + "$"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run="+selector, "-test.v", "-test.count=1")
	child.Dir = scratch
	child.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + scratch, "TMPDIR=" + scratch, "OMNIPUS_S1_KERNEL_LEAF=1", "OMNIPUS_P1_FOLDER_LEAF=" + t.Name()}
	out, err := child.CombinedOutput()
	failure := p1ChildFailureLines(out)
	require.NoError(t, err, "%s", failure)
	require.Contains(t, string(out), "--- PASS: "+t.Name(), "exact fixture leaf executed; %s", failure)
	return true
}

// p1ChildFailureLines keeps a failed with_lock child's failing lines in the
// parent's message. The child's full output starts with startup logs, which
// used to hide the failing assertion in the parent's first message.
func p1ChildFailureLines(out []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	needles := []string{
		"--- fail:", "error trace:", "error:", "messages:", "test:",
		"_test.go:", "expected:", "expected value:", "actual", "should ",
		"not equal", "blocked:", "panic:", "fatal", "timed out", "build failed",
	}
	var picked []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "=== RUN") || strings.HasPrefix(trimmed, "=== PAUSE") || strings.HasPrefix(trimmed, "=== CONT") {
			continue
		}
		lower := strings.ToLower(trimmed)
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				picked = append(picked, trimmed)
				break
			}
		}
	}
	if len(picked) > 24 {
		picked = picked[:24]
	}
	if len(picked) == 0 {
		for _, line := range lines {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				picked = append(picked, trimmed)
			}
		}
		if len(picked) > 12 {
			picked = picked[len(picked)-12:]
		}
	}
	return strings.Join(picked, "\n")
}

// p1UnwrapReadFile removes the PromptGuard untrusted-content wrapper from a
// read_file result, success or refusal. Both marks are required: a missing
// mark fails instead of comparing wrapper text as file content or JSON.
func p1UnwrapReadFile(t *testing.T, text string) string {
	t.Helper()
	const open = "[UNTRUSTED_CONTENT]\n"
	const closeMark = "\n[/UNTRUSTED_CONTENT]"
	require.True(t, strings.HasPrefix(text, open), "read_file result starts with the untrusted-content wrapper: %q", text)
	require.True(t, strings.HasSuffix(text, closeMark), "read_file result ends with the untrusted-content wrapper: %q", text)
	return strings.TrimSuffix(strings.TrimPrefix(text, open), closeMark)
}

var p1PlainShellPath = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// p1RequirePlainShellPath requires a fixture path the shell guard can treat as
// a plain operand; a path needing quotes changes the command's classification.
func p1RequirePlainShellPath(t *testing.T, path string) {
	t.Helper()
	require.NotEmpty(t, path)
	require.Regexp(t, p1PlainShellPath, path, "fixture path must need no shell quoting")
}

func p1FolderLock(t *testing.T, al *AgentLoop, home string, locked bool) {
	t.Helper()
	if locked {
		programsEnforceKernel(t, &wu5Fixture{al: al, home: home})
		return
	}
	require.False(t, sandbox.TurnPolicyBaseInstalled(), "fixture is not using the kernel lock")
}

func p1FolderArgs(t *testing.T, value map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

func p1FolderTurn(t *testing.T, al *AgentLoop, ag *AgentInstance, workspaceID, sid string) {
	t.Helper()
	got, err := al.runAgentLoop(context.Background(), ag, processOptions{
		SessionKey: sid, WorkspaceID: workspaceID, Channel: "webchat", ChatID: "reader", UserInitiated: true, UserMessage: "Use the supplied fixture steps.",
	})
	require.NoError(t, err)
	require.Equal(t, "fixture turn complete", got)
}

func TestSkillFiles_SameAnswerAsLoading(t *testing.T) {
	for _, shelf := range []string{"installed", "connected"} {
		for _, lock := range []string{"without_lock", "with_lock"} {
			for _, trust := range []string{"ask", "deny"} {
				t.Run(shelf+"/"+lock+"/trust_"+trust, func(t *testing.T) {
					locked := lock == "with_lock"
					if p1FolderLeaf(t, locked, false) {
						return
					}
					p1SkillFileCase(t, shelf, trust, locked, "", "", false)
				})
			}
		}
	}
}

// Auto off from the start, the version NOT approved: files closed, one card
// from off-load, with all its checks. Its own run with a fresh home, so that
// no earlier yes counts.
func TestSkillFiles_AutoOffVersionNotApproved(t *testing.T) {
	for _, shelf := range []string{"installed", "connected"} {
		for _, lock := range []string{"without_lock", "with_lock"} {
			for _, trust := range []string{"ask", "deny"} {
				t.Run(shelf+"/"+lock+"/trust_"+trust, func(t *testing.T) {
					locked := lock == "with_lock"
					if p1FolderLeaf(t, locked, false) {
						return
					}
					p1SkillFileCase(t, shelf, trust, locked, "", "", true)
				})
			}
		}
	}
}

// D1#9 and D1#10 are active-only here; the package-tools matrix keeps
// the existing saved-only and allowance assertions, without forging a turn.
func TestSkillFiles_FollowActiveGodMode(t *testing.T) {
	for _, row := range []string{"D1_9_unapproved_version", "D1_10_own_ask"} {
		for _, lock := range []string{"without_lock", "with_lock"} {
			t.Run(row+"/"+lock, func(t *testing.T) {
				locked := lock == "with_lock"
				if p1FolderLeaf(t, locked, false) {
					return
				}
				p1SkillFileCase(t, "installed", "ask", locked, row, "", false)
			})
		}
	}
}

func p1SkillFileCase(t *testing.T, shelf, trust string, locked bool, godRow, variant string, autoOffFromStart bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	conf := filepath.Join(home, "config.json")
	t.Setenv(config.EnvConfig, conf)
	t.Setenv(config.EnvBuiltinSkills, t.TempDir())
	withGodModeAvailable(t, godRow != "")
	ws := testHarnessWorkspaceMembershipID
	dir := filepath.Join(home, "skills", p1FileSkill)
	key := p1FileSkill
	if shelf == "connected" {
		outside, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		writeProjectSkillFixture(t, outside, p1FileSkill, "Folder notes fixture.")
		seedProjectShelfWorkspace(t, home, ws, "notes", outside)
		record := p1FolderArgs(t, map[string]any{"id": ws, "core_team": []string{"mia"}})
		require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", ws+".json"), []byte(record), 0600))
		dir = filepath.Join(outside, ".claude", "skills", p1FileSkill)
		key = config.ProjectSkillKey(ws, p1FileSkill)
	}
	require.NoError(t, os.MkdirAll(dir, 0700))
	content := "---\nname: folder-notes\ndescription: Folder notes fixture.\n---\n\n" + p1SkillInstruction + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0600))
	template := filepath.Join(dir, "template.txt")
	script := filepath.Join(dir, "helper.sh")
	require.NoError(t, os.WriteFile(template, []byte(p1FilePayload), 0600))
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf '2305 script result: %d\\n' $((20+22))\n"), 0700))
	ownAsk := godRow == "D1_10_own_ask" || variant == "own_ask_without_load"
	granted := variant != "not_granted"
	verifiedSkill := ownAsk || variant == "not_granted" || variant == "internal_link"
	var link string
	if variant == "internal_link" {
		link = p1InternalReferenceFixture(t, home, dir)
	}
	p1RequirePlainShellPath(t, template)
	p1RequirePlainShellPath(t, script)
	if link != "" {
		p1RequirePlainShellPath(t, link)
	}
	rev, err := skills.ContentRevision(dir)
	require.NoError(t, err)
	if shelf == "installed" {
		skillRoot := filepath.Join(home, "skills")
		if verifiedSkill {
			require.NoError(t, skills.WriteInstallRecord(skillRoot, p1FileSkill, skills.InstallRecord{Category: "tools", VerifiedRevision: rev}))
		}
		verified, installedRev, verifyErr := skills.SkillVerified(skillRoot, p1FileSkill)
		require.NoError(t, verifyErr)
		require.Equal(t, verifiedSkill, verified)
		rev = installedRev
	}
	require.NotEmpty(t, rev)

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.Defaults.RestrictToWorkspace = true
	cfg.Agents.Defaults.MaxToolIterations = 8
	cfg.Sandbox.AutoApprove = godRow == "" && !autoOffFromStart
	cfg.Sandbox.GodMode = godRow != ""
	cfg.Sandbox.SkillTrust = config.SkillTrustLevel(trust)
	cfg.Sandbox.SkillPolicies = map[string]string{key: "allow"}
	for _, tool := range []string{"Skill", "read_file", "bash"} {
		cfg.Sandbox.ToolPolicies[tool] = "allow"
	}
	cfg.Sandbox.ToolPolicies["edit_skill"] = "deny"
	role := config.AgentConfig{ID: "mia", Name: "Mia", Type: config.AgentTypeCore, Tools: coreagent.NewCustomAgentToolsCfg()}
	for _, name := range []string{"read_file", "bash"} {
		role.Tools.Builtin.Policies[name] = config.ToolPolicyAllow
	}
	role.Tools.Builtin.Policies["edit_skill"] = config.ToolPolicyDeny
	if ownAsk {
		role.Tools.Skills = &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{key: config.ToolPolicyAsk}}
	}
	if shelf == "installed" {
		if granted {
			role.Skills = []string{p1FileSkill}
		}
		role = persistSkillGrantFixture(t, home, role)
	}
	cfg.Agents.List = []config.AgentConfig{role}
	offerToolLevels(cfg, "Skill", "read_file", "bash")
	require.NoError(t, cfgfile.Save(conf, cfg), "file authorization reads configuration from disk")
	provider := testutil.NewScenario()
	if variant == "" {
		if !autoOffFromStart {
			p1SkillFileScript(t, provider, "on", p1FileSkill, template, script, trust == "ask", godRow != "")
			if trust == "ask" && godRow == "" {
				p1SkillFileScript(t, provider, "on2", p1FileSkill, template, script, true, false)
			}
		}
		p1SkillFileScript(t, provider, "off", p1FileSkill, template, script, false, false)
	}
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := mustNewAgentLoop(t, cfg, mb, provider)
	t.Cleanup(al.Close)
	ag, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	if shelf == "installed" {
		ag.ContextBuilder.WithSkillAllowlist(role.Skills).WithSkillBindings(role.SkillGrants)
	}
	if granted {
		_, available := ag.ContextBuilder.ResolveSkillFullForWorkspace(ws, p1FileSkill)
		require.True(t, available, "the fixture skill is granted and available")
	} else {
		require.Empty(t, role.Skills, "the persisted fixture agent has no grant for this skill")
		installed := make([]string, 0, len(ag.ContextBuilder.ListSkillsDetailed()))
		for _, skill := range ag.ContextBuilder.ListSkillsDetailed() {
			installed = append(installed, skill.ID)
		}
		require.Contains(t, installed, p1FileSkill, "the skill exists independently of the agent's grants")
	}
	require.Equal(t, "deny", al.ResolveApprovalToolPolicy("mia", "edit_skill"), "editor exception must not open the files")
	require.Equal(t, godRow != "", GodModeActive(al.GetConfig()))
	p1FolderLock(t, al, home, locked)
	approver := &autoRecordingApprover{}
	al.SetToolApprover(approver)
	p2305WriteTrustOnApprove(t, approver)
	p1NoSkillApproval(t, home, key)
	if autoOffFromStart {
		p1FolderTurn(t, al, ag, ws, "folder-skill")
		p1CheckSkillFilesPhase(t, provider, shelf, trust, "off", false)
		cards := approver.requests()
		if trust == "ask" {
			require.Len(t, cards, 1, "files only refuse; the subsequent Skill load alone asks")
			require.Equal(t, "off-load", cards[0].ToolCallID)
			require.Equal(t, "Skill", cards[0].ToolName)
			require.NotNil(t, cards[0].Skill)
			assert.Equal(t, key, cards[0].Skill.Key)
			assert.Equal(t, rev, cards[0].Skill.Revision)
			assert.Equal(t, []string{"trust"}, cards[0].Skill.OpenChecks)
		} else {
			assert.Empty(t, cards)
		}
		p1NoSkillApproval(t, home, key)
		return
	}
	if variant != "" {
		p1SkillFileBoundaryTurn(t, variant, al, ag, provider, ws, home, template, script, link)
		assert.Empty(t, approver.requests(), "no approval at any point in the turn")
		p1NoSkillApproval(t, home, key)
		return
	}
	if godRow != "" {
		require.True(t, sandbox.GodModeAvailable, "BLOCKED: active God Mode requires a God Mode build")
		require.True(t, shellGodModeForAgentNoRewire(t, al, ag.ID), "the registered shell runs with God Mode in force")
		if locked {
			require.NotNil(t, sandbox.CurrentLinuxBackend(), "BLOCKED: no enforcing backend for the shell child")
		}
		require.NotNil(t, al.ApprovalGrants())
		require.False(t, al.ApprovalGrants().IsSkillAllowed(ag.ID, key), "no timed skill allowance before the turn")
	}
	p1FolderTurn(t, al, ag, ws, "folder-skill")
	if godRow != "" {
		p1CheckSkillFilesPhase(t, provider, shelf, trust, "on", trust == "ask")
		assert.Empty(t, approver.requests(), "the first phase must not ask, including after a refusal")
		p1NoSkillApproval(t, home, key)
		assert.Equal(t, p1FilePayload, toolResultText(t, provider, "on-shell-read"), "the real child can read the skill template")
		assert.False(t, al.ApprovalGrants().IsSkillAllowed(ag.ID, key), "God Mode did not store an allowance")
		return
	}
	if trust == "ask" {
		// #2305 part one §1/§2/§5 FR-005: an unapproved version with Auto on
		// shows one card and the files in its folder are closed until a person
		// answers yes; the yes approves that version and then opens them.
		cards := approver.requests()
		require.Len(t, cards, 1, "Auto on: one card for the unapproved version")
		assert.Equal(t, "on-load", cards[0].ToolCallID)
		assert.Equal(t, "Skill", cards[0].ToolName)
		require.NotNil(t, cards[0].Skill)
		assert.Equal(t, key, cards[0].Skill.Key)
		assert.Equal(t, rev, cards[0].Skill.Revision)
		assert.Equal(t, []string{"trust"}, cards[0].Skill.OpenChecks)
		p1CheckSkillFilesPhase(t, provider, shelf, trust, "on", false)
		p1NoSkillApproval(t, home, key)

		approver.approve = true
		p1FolderTurn(t, al, ag, ws, "folder-skill")
		cards = approver.requests()
		require.Len(t, cards, 2, "the second Auto turn raised the card again because the first was declined")
		assert.Equal(t, "on2-load", cards[1].ToolCallID)
		require.NotNil(t, cards[1].Skill)
		assert.Equal(t, key, cards[1].Skill.Key)
		assert.Equal(t, rev, cards[1].Skill.Revision)
		assert.Equal(t, []string{"trust"}, cards[1].Skill.OpenChecks)
		p1CheckSkillFilesPhase(t, provider, shelf, trust, "on2", true)
		rows, err := skills.TrustApprovalsFor(filepath.Join(home, "skills"), key)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the yes approves that version")
		assert.Equal(t, key, rows[0].Key)
		assert.Equal(t, rev, rows[0].Revision)

		require.NoError(t, al.MutateConfig(func(current *config.Config) error {
			current.Sandbox.AutoApprove = false
			return cfgfile.Save(conf, current)
		}))
		p1FolderTurn(t, al, ag, ws, "folder-skill")
		p1CheckSkillFilesPhase(t, provider, shelf, trust, "off", true)
		assert.Len(t, approver.requests(), 2, "the approved version loads with Auto off and no new card")
		return
	}
	p1CheckSkillFilesPhase(t, provider, shelf, trust, "on", false)
	assert.Empty(t, approver.requests(), "trust Deny refuses without a card, including after a refusal")
	p1NoSkillApproval(t, home, key)
	require.NoError(t, al.MutateConfig(func(current *config.Config) error {
		current.Sandbox.AutoApprove = false
		return cfgfile.Save(conf, current)
	}))
	p1FolderTurn(t, al, ag, ws, "folder-skill")
	p1CheckSkillFilesPhase(t, provider, shelf, trust, "off", false)
	assert.Empty(t, approver.requests())
	p1NoSkillApproval(t, home, key)
}

func p1NoSkillApproval(t *testing.T, home, key string) {
	t.Helper()
	rows, err := skills.TrustApprovalsFor(filepath.Join(home, "skills"), key)
	require.NoError(t, err)
	assert.Empty(t, rows, "the real approval store did not record this version")
}

func p1SkillFileScript(t *testing.T, p *testutil.ScenarioProvider, phase, key, file, script string, loadFirst, shellRead bool) {
	t.Helper()
	p1RequirePlainShellPath(t, file)
	p1RequirePlainShellPath(t, script)
	load := autoToolCall(phase+"-load", "Skill", p1FolderArgs(t, map[string]any{"name": key}))
	read := autoToolCall(phase+"-read", "read_file", p1FolderArgs(t, map[string]any{"path": file}))
	run := autoToolCall(phase+"-run", "bash", p1FolderArgs(t, map[string]any{"command": "sh " + script}))
	if loadFirst {
		p.WithToolCalls([]providers.ToolCall{load})
	}
	p.WithToolCalls([]providers.ToolCall{read}).WithToolCalls([]providers.ToolCall{run})
	if shellRead {
		p.WithToolCalls([]providers.ToolCall{autoToolCall(phase+"-shell-read", "bash", p1FolderArgs(t, map[string]any{"command": "cat " + file}))})
	}
	if !loadFirst {
		p.WithToolCalls([]providers.ToolCall{load})
	}
	p.WithText("fixture turn complete")
}

func p1CheckSkillFilesPhase(t *testing.T, p *testutil.ScenarioProvider, shelf, trust, phase string, open bool) {
	t.Helper()
	read := p1UnwrapReadFile(t, toolResultText(t, p, phase+"-read"))
	run := toolResultText(t, p, phase+"-run")
	load := toolResultText(t, p, phase+"-load")
	if open {
		p1AssertSkillFileOutputs(t, read, run)
		assert.Contains(t, load, p1SkillInstruction)
		return
	}
	refusal := "`folder-notes` is a skill this agent may not use yet. Approve it when it is loaded, or change its permission in Skills & Tools."
	if shelf == "connected" {
		refusal = "folder-notes is a project skill this agent may not use yet. Approve it when it is loaded, or change its permission in Skills & Tools."
	}
	if trust == "deny" {
		refusal = "`folder-notes` is unverified, and unverified skills are set to Deny in Skills & Tools."
		if shelf == "installed" {
			refusal += " Change that setting there to use it."
		}
		assert.Contains(t, load, `"reason":"skill_load_denied"`)
	}
	assert.Contains(t, p1SkillToolReadable(read), refusal, "the existing file refusal text is present in the tool's result")
	assert.Contains(t, p1SkillToolReadable(run), "Command blocked: "+refusal)
	assert.NotContains(t, read, p1FilePayload)
	assert.NotContains(t, run, p1HelperOutput)
	assert.NotContains(t, load, p1SkillInstruction)
}

const p1FolderInternalMarker = "Fixture reference, item 8306."

func p1InternalReferenceFixture(t *testing.T, home, dir string) string {
	t.Helper()
	target := filepath.Join(home, "config.json.bak-qa-fixture")
	require.NoError(t, os.WriteFile(target, []byte(p1FolderInternalMarker), 0600))
	link := filepath.Join(dir, "reference.txt")
	require.NoError(t, os.Symlink(target, link))
	resolved, err := filepath.EvalSymlinks(link)
	require.NoError(t, err)
	canonicalTarget, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	require.Equal(t, canonicalTarget, resolved)
	raw, err := os.ReadFile(link)
	require.NoError(t, err, "the fixture link points to an existing readable file")
	require.Equal(t, p1FolderInternalMarker, string(raw))
	return link
}

func TestSkillFiles_RequireTheAgentGrant(t *testing.T) {
	for _, lock := range []string{"without_lock", "with_lock"} {
		t.Run(lock, func(t *testing.T) {
			locked := lock == "with_lock"
			if p1FolderLeaf(t, locked, false) {
				return
			}
			p1SkillFileCase(t, "installed", "ask", locked, "", "not_granted", false)
		})
	}
}

func TestSkillFiles_KeepInternalFilesClosed(t *testing.T) {
	p1SkillFileCase(t, "installed", "ask", false, "", "internal_link", false)
}

func TestSkillFiles_OwnAskCanReadAndRunBeforeLoading(t *testing.T) {
	p1SkillFileCase(t, "installed", "ask", false, "", "own_ask_without_load", false)
}

func p1SkillFileBoundaryTurn(t *testing.T, variant string, al *AgentLoop, ag *AgentInstance, p *testutil.ScenarioProvider, ws, home, template, script, link string) {
	t.Helper()
	require.True(t, al.GetConfig().Sandbox.AutoApprove)
	read := func(id, path string) {
		p.WithToolCalls([]providers.ToolCall{autoToolCall(id, "read_file", p1FolderArgs(t, map[string]any{"path": path}))})
	}
	bash := func(id, command string) {
		p.WithToolCalls([]providers.ToolCall{autoToolCall(id, "bash", p1FolderArgs(t, map[string]any{"command": command}))})
	}
	switch variant {
	case "not_granted":
		work, err := workspace.EnsureWorkDir(home, ws)
		require.NoError(t, err)
		ordinary := filepath.Join(work, "reference.txt")
		require.NoError(t, os.WriteFile(ordinary, []byte("Ordinary workspace fixture."), 0600))
		read("ordinary-read", ordinary)
		bash("ordinary-shell", "printf 'Ordinary shell fixture.'")
		p.WithToolCalls([]providers.ToolCall{autoToolCall("fixture-load", "Skill", `{"name":"folder-notes"}`)})
	case "own_ask_without_load":
		own := agentSkillsCfg(al.GetConfig(), ag.ID)
		require.NotNil(t, own)
		require.Equal(t, config.ToolPolicyAsk, own.Policies[p1FileSkill])
	case "internal_link":
		require.NotEmpty(t, link)
	default:
		t.Fatalf("unknown file fixture %q", variant)
	}
	read("fixture-read", template)
	bash("fixture-run", "sh "+script)
	if variant == "internal_link" {
		bash("template-shell", "cat "+template)
		read("reference-read", link)
		bash("reference-shell", "cat "+link)
	}
	p.WithText("fixture turn complete")
	p1FolderTurn(t, al, ag, ws, "skill-file-boundary")
	fixtureRead := p1UnwrapReadFile(t, toolResultText(t, p, "fixture-read"))
	fixtureRun := toolResultText(t, p, "fixture-run")
	if variant == "not_granted" {
		_, body, ok := strings.Cut(p1UnwrapReadFile(t, toolResultText(t, p, "ordinary-read")), "\n\n")
		require.True(t, ok, "ordinary file read returned a content envelope")
		assert.Equal(t, "Ordinary workspace fixture.", body)
		assert.Equal(t, "Ordinary shell fixture.", strings.TrimSpace(toolResultText(t, p, "ordinary-shell")))
		load := toolResultText(t, p, "fixture-load")
		denial := p1SkillFileDenial(t, "Skill", load)
		assert.Equal(t, "skill not granted to this agent", denial.Reason)
		assert.NotContains(t, load, p1SkillInstruction)
		p1SkillFileDenial(t, "read_file", fixtureRead)
		p1SkillFileDenial(t, "bash", fixtureRun)
		assert.NotContains(t, fixtureRead, p1FilePayload)
		assert.NotContains(t, fixtureRun, p1HelperOutput)
		return
	}
	p1AssertSkillFileOutputs(t, fixtureRead, fixtureRun)
	if variant == "internal_link" {
		assert.Equal(t, p1FilePayload, strings.TrimSpace(toolResultText(t, p, "template-shell")), "the same shell reader can read an ordinary file in this skill")
		for _, probe := range []struct{ tool, call string }{
			{"read_file", "reference-read"}, {"bash", "reference-shell"},
		} {
			got := toolResultText(t, p, probe.call)
			if probe.tool == "read_file" {
				got = p1UnwrapReadFile(t, got)
			}
			assert.NotContains(t, got, p1FolderInternalMarker, "%s does not return the reference target's bytes", probe.tool)
			denial := p1SkillFileDenial(t, probe.tool, got)
			require.NotNil(t, denial.Code, "%s identifies the protected-file refusal", probe.tool)
			assert.Equal(t, "protected_internal_file", *denial.Code)
		}
	} else {
		require.Equal(t, 3, p.CallCount(), "the read, helper and final model calls complete without a Skill load")
		for _, messages := range p.AllRequests() {
			for _, message := range messages {
				for _, call := range message.ToolCalls {
					require.NotEqual(t, "Skill", call.Name, "the turn never asked to load the skill")
					if call.Function != nil {
						require.NotEqual(t, "Skill", call.Function.Name, "the turn never asked to load the skill")
					}
				}
			}
		}
	}
}

func p1SkillFileDenial(t *testing.T, tool, text string) generated.PermissionDenied {
	t.Helper()
	var denial generated.PermissionDenied
	require.NoError(t, json.Unmarshal([]byte(text), &denial), "%s returned a refusal, not tool output", tool)
	assert.Equal(t, "permission_denied", denial.Error)
	assert.Equal(t, tool, denial.Tool)
	assert.True(t, denial.Permanent)
	return denial
}

func p1SkillToolReadable(text string) string {
	var denial generated.PermissionDenied
	if json.Unmarshal([]byte(text), &denial) == nil && denial.Error == "permission_denied" {
		return denial.Message + "\n" + denial.Reason
	}
	return text
}

func p1AssertSkillFileOutputs(t *testing.T, read, run string) {
	t.Helper()
	_, body, ok := strings.Cut(read, "\n\n")
	assert.True(t, ok, "read_file returned its content envelope")
	assert.Equal(t, p1FilePayload, body, "read_file returned the exact fixture template")
	assert.Contains(t, run, p1HelperOutput, "the skill helper actually executed")
}
