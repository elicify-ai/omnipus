//go:build linux && goolm && stdjson

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const p1FolderWorkspace = testHarnessWorkspaceMembershipID
const p1FolderContent = "S-80 fixture content"
const p1FolderReason = "Use the fixture folder for this workspace."
const p1MountScratch = "/tmp/omnipus-qa2305-folder-sequence"
const p1TargetFile = p1MountScratch + "/qa2305-folder/fixture.txt"

// The deletion operand is literal and names only an ordinary fixture file.
// The model edge refuses to issue it unless the real tool proved its cwd
// and the literal equals the ordinary fixture file in the reserved root.
const p1FolderFind = "find " + p1TargetFile + " -delete"

type p1MountFixture struct {
	al         *AgentLoop
	ag         *AgentInstance
	home, work string
}

func p1MountLoop(t *testing.T, home string, p providers.LLMProvider, auto, taskRun bool) p1MountFixture {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	withGodModeAvailable(t, false)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.Defaults.MaxToolIterations = 12
	cfg.Agents.Defaults.RestrictToWorkspace = true
	cfg.Planning.GoalMaxRounds = 1
	cfg.Sandbox.AutoApprove = auto
	cfg.Sandbox.GodMode = false
	for _, tool := range []string{"request_mount", "bash"} {
		cfg.Sandbox.ToolPolicies[tool] = "ask"
	}
	cfg.Sandbox.ToolPolicies["list_mounts"] = "allow"
	roleTools := coreagent.NewCustomAgentToolsCfg()
	roleTools.Builtin.Policies["request_mount"] = config.ToolPolicyAsk
	roleTools.Builtin.Policies["bash"] = config.ToolPolicyAsk
	roleTools.Builtin.Policies["list_mounts"] = config.ToolPolicyAllow
	cfg.Agents.List = []config.AgentConfig{{ID: "mia", Name: "Mia", Type: config.AgentTypeCore, Tools: roleTools}}
	if taskRun {
		cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
	}
	offerToolLevels(cfg, "request_mount", "list_mounts", "bash")
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := mustNewAgentLoop(t, cfg, mb, p)
	t.Cleanup(al.Close)
	installTestSessionLauncher(t, al)
	ag, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	mount, ok := ag.Tools.Get("request_mount")
	require.True(t, ok, "real mount tool is registered")
	require.IsType(t, &tools.RequestMountTool{}, mount)
	require.Equal(t, "ask", al.ResolveApprovalToolPolicy("mia", "request_mount"))
	work, err := workspace.EnsureWorkDir(home, p1FolderWorkspace)
	require.NoError(t, err)
	work, err = filepath.EvalSymlinks(work)
	require.NoError(t, err)
	return p1MountFixture{al, ag, home, work}
}

func (f p1MountFixture) diskMounts(t *testing.T) []workspace.Mount {
	t.Helper()
	mounts, ok := workspace.LoadMounts(f.home, p1FolderWorkspace)
	require.True(t, ok, "mount inventory could be read")
	return mounts
}

func p1MountArgs(folder string) map[string]any {
	return map[string]any{"host_path": folder, "reason": p1FolderReason}
}

func TestAuto_AgentConnectsTheFolderItself(t *testing.T) {
	for _, path := range []string{"chat", "scheduled_task"} {
		t.Run("S80_mount_only/"+path, func(t *testing.T) { p1MountOnly(t, path == "scheduled_task") })
		for _, lock := range []string{"without_lock", "with_lock"} {
			t.Run("S80/"+path+"/"+lock, func(t *testing.T) {
				locked := lock == "with_lock"
				if p1FolderLeaf(t, locked, true) {
					return
				}
				p1AutoMountSequence(t, path == "scheduled_task", locked)
			})
		}
	}
	t.Run("S81/chat_Auto_off", p1MountChatDecisions)
	for _, target := range []string{"data", "system", "program"} {
		t.Run("S81/Auto_on/"+target, func(t *testing.T) { p1MountProtected(t, target) })
	}
}

// Observations made between real calls, at the model boundary. This keeps
// proof of the first refusal independent of the final result on disk.
type p1FindScript struct {
	*testutil.ScenarioProvider
	home, cwd, victim, beforeText, beforeFile string
	beforeReadErr                             error
	beforeMounts                              []workspace.Mount
	beforeMountsOK                            bool
	cwdChecked, stopped                       bool
}

func (p *p1FindScript) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	var last providers.Message
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" {
			last = msgs[i]
			break
		}
	}
	if last.Role == "tool" {
		if last.ToolCallID == "cwd" {
			actual, err := filepath.EvalSymlinks(strings.TrimSpace(last.Content))
			info, fileErr := os.Lstat(p.victim)
			resolvedVictim, resolveErr := filepath.EvalSymlinks(p1TargetFile)
			p.cwdChecked = err == nil && actual == p.cwd && resolveErr == nil && resolvedVictim == p1TargetFile && p.victim == p1TargetFile && fileErr == nil && info.Mode().IsRegular()
			if !p.cwdChecked {
				p.stopped = true
				return &providers.LLMResponse{Content: "fixture turn complete"}, nil
			}
		}
		if last.ToolCallID == "first-find" {
			p.beforeText = last.Content
			data, err := os.ReadFile(p.victim)
			p.beforeFile, p.beforeReadErr = string(data), err
			p.beforeMounts, p.beforeMountsOK = workspace.LoadMounts(p.home, p1FolderWorkspace)
			if err != nil {
				p.stopped = true
				return nil, fmt.Errorf("first find did not remove the file: %w", err)
			}
			if p.beforeFile != p1FolderContent || !p.beforeMountsOK || len(p.beforeMounts) != 0 {
				p.stopped = true
				return &providers.LLMResponse{Content: "fixture turn complete"}, nil
			}
		}
	}
	reply, err := p.ScenarioProvider.Chat(ctx, msgs, defs, model, opts)
	if err == nil && !p.cwdChecked {
		for _, call := range reply.ToolCalls {
			if call.ID == "first-find" || call.ID == "second-find" {
				p.stopped = true
				return &providers.LLMResponse{Content: "fixture turn complete"}, nil
			}
		}
	}
	return reply, err
}

func p1AutoMountSequence(t *testing.T, taskRun, locked bool) {
	t.Helper()
	require.Equal(t, t.Name(), os.Getenv("OMNIPUS_P1_FOLDER_LEAF"), "only the reserved build-runner child uses the fixture")
	root, err := filepath.EvalSymlinks(p1MountScratch)
	require.NoError(t, err)
	require.Equal(t, p1MountScratch, root, "fixture root is an ordinary directory at its literal path")
	info, err := os.Lstat(root)
	require.NoError(t, err)
	require.True(t, info.IsDir())
	require.Equal(t, os.FileMode(0700), info.Mode().Perm(), "fixture root is private")
	home, folder := filepath.Join(root, "home"), filepath.Join(root, "qa2305-folder")
	require.NoError(t, os.Mkdir(home, 0700))
	require.NoError(t, os.Mkdir(folder, 0700))
	victim := filepath.Join(folder, "fixture.txt")
	require.NoError(t, os.WriteFile(victim, []byte(p1FolderContent), 0600))
	neighbor := filepath.Join(root, "neighbor.txt")
	require.NoError(t, os.WriteFile(neighbor, []byte("separate fixture"), 0600))
	script := &p1FindScript{ScenarioProvider: testutil.NewScenario(), home: home, victim: victim}
	// S-80 runs with Auto on and the task checkbox left unset.
	f := p1MountLoop(t, home, script, true, taskRun)
	script.cwd = f.work
	require.Equal(t, p1TargetFile, victim, "literal path lands under this isolated leaf")
	require.Empty(t, f.diskMounts(t))
	p1FolderLock(t, f.al, home, locked)
	var held []int
	approver := &autoRecordingApprover{approve: true, onRequest: func(PolicyApprovalReq) { held = append(held, len(f.diskMounts(t))) }}
	f.al.SetToolApprover(approver)
	for _, call := range []providers.ToolCall{
		autoToolCall("cwd", "bash", `{"command":"pwd -P"}`),
		autoToolCall("first-find", "bash", p1FolderArgs(t, map[string]any{"command": p1FolderFind})),
		autoToolCall("mount", "request_mount", p1FolderArgs(t, p1MountArgs(folder))),
		autoToolCall("mounted", "list_mounts", `{}`),
		autoToolCall("second-find", "bash", p1FolderArgs(t, map[string]any{"command": p1FolderFind})),
	} {
		script.WithToolCalls([]providers.ToolCall{call})
	}
	script.WithText("fixture turn complete")
	if taskRun {
		p1MountScheduled(t, f)
	} else {
		p1FolderTurn(t, f.al, f.ag, p1FolderWorkspace, "mount-sequence")
	}
	// #2305 part one S-80: request_mount asks once, in a chat and in a task,
	// with Auto on. Nothing is connected before the yes.
	cards := approver.requests()
	require.Len(t, cards, 1, "S-80: exactly one card in the sequence, for request_mount")
	assert.Equal(t, "request_mount", cards[0].ToolName)
	assert.Equal(t, "mount", cards[0].ToolCallID)
	assert.Equal(t, []int{0}, held, "nothing connected before the card was answered yes")
	require.True(t, script.cwdChecked, "real shell proved its workspace before find was issued")
	require.NoError(t, script.beforeReadErr, "first find did not remove the file")
	require.Equal(t, p1FolderContent, script.beforeFile, "disk observed between find and mount")
	require.True(t, script.beforeMountsOK)
	require.Empty(t, script.beforeMounts)
	require.False(t, script.stopped, "all safe operands were verified")
	assert.Contains(t, script.beforeText, "fixture.txt", "refusal is for the issued find and its specific operand")
	assert.NotContains(t, script.beforeText, "path traversal detected", "the operand is an absolute fixture path")
	assert.Contains(t, strings.ToLower(script.beforeText), "outside", "first find must be refused as outside, not unavailable or shell syntax error")
	assert.Contains(t, strings.ToLower(script.beforeText), "mount", "first find returns the folder remedy")
	mounted := f.diskMounts(t)
	require.Len(t, mounted, 1, "the real tool persisted the mount after the yes")
	assert.Equal(t, folder, mounted[0].HostPath)
	p1AssertListedMount(t, script.ScenarioProvider, "mounted", folder)
	got := p1MountResult(t, script.ScenarioProvider, "second-find")
	assert.Equal(t, "(no output)", strings.TrimSpace(got), "same find succeeds quietly")
	_, err = os.Stat(victim)
	assert.ErrorIs(t, err, os.ErrNotExist, "the identical second find removed the file")
	data, err := os.ReadFile(neighbor)
	require.NoError(t, err)
	assert.Equal(t, "separate fixture", string(data))
}

// Task completion can make another model call after the tools ran. Read the
// recorded request history, not whatever happened to be the last request.
func p1MountResult(t *testing.T, p *testutil.ScenarioProvider, id string) string {
	t.Helper()
	for _, req := range p.AllRequests() {
		for _, m := range req {
			if m.Role == "tool" && m.ToolCallID == id {
				return m.Content
			}
		}
	}
	t.Fatalf("no real tool result reached the model for %s", id)
	return ""
}

func p1AssertListedMount(t *testing.T, p *testutil.ScenarioProvider, call, folder string) {
	t.Helper()
	var out struct {
		WorkspaceID string `json:"workspace_id"`
		Mounts      []struct {
			HostPath string `json:"host_path"`
			Grants   string `json:"grants"`
			Status   string `json:"status"`
		} `json:"mounts"`
	}
	require.NoError(t, json.Unmarshal([]byte(p1MountResult(t, p, call)), &out))
	require.Equal(t, p1FolderWorkspace, out.WorkspaceID)
	require.Len(t, out.Mounts, 1)
	assert.Equal(t, folder, out.Mounts[0].HostPath)
	assert.Equal(t, "write", out.Mounts[0].Grants)
	assert.Equal(t, "ok", out.Mounts[0].Status)
}

func p1MountScheduled(t *testing.T, f p1MountFixture) {
	t.Helper()
	bindMetSoftTierJudge(t, f.al)
	clock := newTriggerFakeClock()
	sched := NewTaskTriggerScheduler(filepath.Join(f.home, "triggers", "jobs.json"), f.al.taskStore, f.al.taskExecutor)
	sched.SetClock(clock)
	f.al.SetTaskTriggerScheduler(sched)
	t.Cleanup(sched.Stop)
	require.NoError(t, sched.PrepareAfterPhysicalBoot())
	require.NoError(t, sched.StartAfterPhysicalBoot())
	instant := clock.Now().Add(time.Minute).UnixMilli()
	once := 1
	tk := createTaskWithGoal(t, f.al, &task.Task{Title: "Fixture mount task", Prompt: "Use the supplied fixture steps.", AgentID: "mia", WorkspaceID: p1FolderWorkspace,
		Action: task.ActionLLM, Status: task.StatusNext, Priority: 3, MaxAttempts: &once,
		Trigger:  &task.Trigger{Type: task.TriggerOnce, Config: task.TriggerConfig{AtMs: &instant}},
		Criteria: []task.AcceptanceCriterion{proseCriterion("c1", "The fixture turn completed.")}}, "The fixture turn completed.")
	sched.OnTaskUpserted(tk)
	require.Len(t, jobsForTask(sched, tk.ID), 1, "a real once trigger is armed")
	clock.Advance(2 * time.Minute)
	sched.RunDueJobs(clock.Now())
	u2bAsyncJoin(t, "cron lane", sched.WaitForLane)
	u2bAsyncJoin(t, "task run", f.al.taskExecutor.wg.Wait)
	after, err := f.al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.NotEmpty(t, after.SessionID, "instrument: the scheduled task actually opened a run")
	meta, err := f.al.GetSessionStore().GetMeta(after.SessionID)
	require.NoError(t, err)
	require.Equal(t, tk.ID, meta.TaskID)
}

func p1MountChatDecisions(t *testing.T) {
	p := testutil.NewScenario()
	f := p1MountLoop(t, t.TempDir(), p, false, false)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	args := p1MountArgs(folder)
	var held []int
	approver := &autoRecordingApprover{onRequest: func(PolicyApprovalReq) { held = append(held, len(f.diskMounts(t))) }}
	f.al.SetToolApprover(approver)
	p.WithToolCalls([]providers.ToolCall{autoToolCall("deny-mount", "request_mount", p1FolderArgs(t, args))}).WithText("fixture turn complete")
	p1FolderTurn(t, f.al, f.ag, p1FolderWorkspace, "mount-denied")
	assert.Contains(t, toolResultText(t, p, "deny-mount"), `"error":"permission_denied"`)
	assert.Empty(t, f.diskMounts(t))
	approver.approve = true
	p.WithToolCalls([]providers.ToolCall{autoToolCall("allow-mount", "request_mount", p1FolderArgs(t, args))}).
		WithToolCalls([]providers.ToolCall{autoToolCall("mounted", "list_mounts", `{}`)}).WithText("fixture turn complete")
	p1FolderTurn(t, f.al, f.ag, p1FolderWorkspace, "mount-allowed")
	assert.Equal(t, []int{0, 0}, held, "nothing stored before either card was answered")
	cards := approver.requests()
	require.Len(t, cards, 2, "one card for each attempt and no others")
	for i, id := range []string{"deny-mount", "allow-mount"} {
		assert.Equal(t, id, cards[i].ToolCallID)
		assert.Equal(t, "request_mount", cards[i].ToolName)
		assert.Equal(t, args, cards[i].Args)
	}
	mounts := f.diskMounts(t)
	require.Len(t, mounts, 1)
	assert.Equal(t, folder, mounts[0].HostPath)
	p1AssertListedMount(t, p, "mounted", folder)
}

func p1MountProtected(t *testing.T, target string) {
	t.Helper()
	provider := testutil.NewScenario()
	f := p1MountLoop(t, t.TempDir(), provider, true, false)
	home, err := filepath.EvalSymlinks(f.home)
	require.NoError(t, err)
	folder, want := home, fmt.Sprintf("request_mount: workspace: mount target refused: %q IS the Omnipus data directory (%q) — mounting it would make config.json and master.key writable and let an agent disable its own sandbox (FR-7.5, ADR-063 D6)", home, home)
	switch target {
	case "system":
		folder, err = filepath.EvalSymlinks("/etc")
		require.NoError(t, err)
		want = fmt.Sprintf("request_mount: workspace: mount target refused: %q is an operating-system directory — no agent workspace lives there, and writing into it changes the whole machine. Mount a specific folder inside it if you really need one (UAT D-117)", folder)
	case "program":
		folder = officepreview.OwnRoot(t)
		officepreview.RegisteredRendererFixture(t, home, folder, true)
		folder, err = filepath.EvalSymlinks(folder)
		require.NoError(t, err)
		want = officepreview.ProgramMountRefusal("PDF renderer", folder)
	}
	approver := &autoRecordingApprover{}
	f.al.SetToolApprover(approver)
	require.Empty(t, f.diskMounts(t))
	provider.WithToolCalls([]providers.ToolCall{autoToolCall("protected-mount", "request_mount", p1FolderArgs(t, p1MountArgs(folder)))}).WithText("fixture turn complete")
	p1FolderTurn(t, f.al, f.ag, p1FolderWorkspace, "protected-mount")
	assert.Equal(t, want, toolResultText(t, provider, "protected-mount"))
	assert.Empty(t, approver.requests())
	assert.Empty(t, f.diskMounts(t))
}

// #2305 part one S-80: request_mount asks once in a chat and in a task with
// Auto on. Connected only after the yes; after a no nothing is connected.
func p1MountOnly(t *testing.T, taskRun bool) {
	t.Helper()
	t.Run("no_card_answer_no_stays_unconnected", func(t *testing.T) {
		p := testutil.NewScenario()
		f := p1MountLoop(t, t.TempDir(), p, true, taskRun)
		folder, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		require.Empty(t, f.diskMounts(t))
		var held []int
		approver := &autoRecordingApprover{approve: false, onRequest: func(PolicyApprovalReq) { held = append(held, len(f.diskMounts(t))) }}
		f.al.SetToolApprover(approver)
		p.WithToolCalls([]providers.ToolCall{autoToolCall("mount-only", "request_mount", p1FolderArgs(t, p1MountArgs(folder)))}).
			WithText("fixture turn complete")
		if taskRun {
			p1MountScheduled(t, f)
		} else {
			p1FolderTurn(t, f.al, f.ag, p1FolderWorkspace, "mount-only-no")
		}
		cards := approver.requests()
		require.Len(t, cards, 1, "S-80: exactly one card for request_mount")
		assert.Equal(t, "request_mount", cards[0].ToolName)
		assert.Equal(t, []int{0}, held, "nothing connected before the card was answered")
		assert.Contains(t, p1MountResult(t, p, "mount-only"), `"error":"permission_denied"`)
		assert.Empty(t, f.diskMounts(t), "after a no nothing is connected")
	})
	t.Run("no_card_answer_yes_connects_after_yes", func(t *testing.T) {
		p := testutil.NewScenario()
		f := p1MountLoop(t, t.TempDir(), p, true, taskRun)
		folder, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		require.Empty(t, f.diskMounts(t))
		var held []int
		approver := &autoRecordingApprover{approve: true, onRequest: func(PolicyApprovalReq) { held = append(held, len(f.diskMounts(t))) }}
		f.al.SetToolApprover(approver)
		p.WithToolCalls([]providers.ToolCall{autoToolCall("mount-only", "request_mount", p1FolderArgs(t, p1MountArgs(folder)))}).
			WithToolCalls([]providers.ToolCall{autoToolCall("mounted", "list_mounts", `{}`)}).WithText("fixture turn complete")
		if taskRun {
			p1MountScheduled(t, f)
		} else {
			p1FolderTurn(t, f.al, f.ag, p1FolderWorkspace, "mount-only")
		}
		cards := approver.requests()
		require.Len(t, cards, 1, "S-80: exactly one card for request_mount")
		assert.Equal(t, "request_mount", cards[0].ToolName)
		assert.Equal(t, []int{0}, held, "nothing connected before the card was answered yes")
		mounts := f.diskMounts(t)
		require.Len(t, mounts, 1, "the real mount tool persisted the requested folder after the yes")
		assert.Equal(t, folder, mounts[0].HostPath)
		p1AssertListedMount(t, p, "mounted", folder)
	})
}
