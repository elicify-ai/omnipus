package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

const uploadAgainTool = "browser_upload_file"
const uploadAgainReport = "The site did not confirm the upload."

var uploadAgainReceipt = browserpages.UploadReceipt{Field: "photo", Files: []string{"cat.png 3"}}

func uploadAgainWant(site string) string {
	return fmt.Sprintf(`browser_upload_file: "cat.png" was already handed to %s less than a minute ago, and the site may have received it. No file was attached now. Call again only if the person asked for it again or the page shows that it rejected the file. Otherwise tell the person that the site did not confirm it.`, site)
}

// uploadAgainForModel puts the message inside the exact untrusted-content
// frame that PromptGuard documents and puts around every result of an
// untrusted tool such as browser_upload_file (pkg/security/promptguard.go:
// opening mark, newline, content, newline, closing mark).
func uploadAgainForModel(site string) string {
	return "[UNTRUSTED_CONTENT]\n" + uploadAgainWant(site) + "\n[/UNTRUSTED_CONTENT]"
}

func uploadAgainStep(p *testutil.ScenarioProvider, id, name, args string) *testutil.ScenarioProvider {
	return p.WithToolCalls([]providers.ToolCall{autoToolCall(id, name, args)})
}

func newUploadAgainLoop(t *testing.T, p *testutil.ScenarioProvider) *AgentLoop {
	t.Helper()
	names := []string{"browser_navigate", uploadAgainTool, tools.AskUserQuestionToolName, "goal_claim"}
	al, _ := parityS022Loop(t, p, false, true, func(cfg *config.Config) {
		cfg.Planning.GoalMaxRounds = 1
		cfg.Sandbox.ToolPolicies = make(map[string]string, len(names))
		for _, name := range names {
			cfg.Sandbox.ToolPolicies[name] = "allow"
		}
	})
	policy := make(map[string]config.ToolPolicy, len(names))
	for _, name := range names {
		policy[name] = config.ToolPolicyAllow
	}
	parityS022Allow(t, al, policy)
	offerToolLevels(al.GetConfig(), names...)
	work, err := workspace.EnsureWorkDir(omnipusHome(), testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(work, "cat.png"), []byte("cat"), 0o600))
	return al
}

func uploadAgainResult(t *testing.T, p *testutil.ScenarioProvider, id string) string {
	t.Helper()
	for _, request := range p.AllRequests() {
		for _, message := range request {
			if message.Role == "tool" && message.ToolCallID == id {
				return message.Content
			}
		}
	}
	t.Fatalf("no tool result for %s reached the model", id)
	return ""
}

func scriptFirstUpload(p *testutil.ScenarioProvider, site string) {
	uploadAgainStep(p, "open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, site))
	scriptUploadAgain(p, "first")
}

func scriptUploadAgain(p *testutil.ScenarioProvider, id string) {
	uploadAgainStep(p, id, uploadAgainTool, `{"path":"cat.png","selector":"#photo"}`)
}

type uploadQuestionSink struct{ opened atomic.Int64 }

func (s *uploadQuestionSink) EmitCard(set *askuser.PendingSet) {
	if set.Status == askuser.StatusPending {
		s.opened.Add(1)
	}
}

type uploadQuestionResume chan bus.InboundMessage

func (r uploadQuestionResume) DispatchResume(set *askuser.PendingSet, text string) error {
	msg := adr093HumanMessage(text, set.TranscriptSessionID)
	msg.ChatID = set.ChatID
	msg.UserInitiated = true
	msg.ContinuesChat = true
	msg.GatewayUserID = set.Owner
	msg.Provenance = StoredProvenance(set.ProvenanceOrigins)
	select {
	case r <- msg:
		return nil
	default:
		return fmt.Errorf("more than one resume for card %s", set.CardID)
	}
}

func TestParity_S001_18_AnsweringQuestionDoesNotBypassOneRefusal(t *testing.T) {
	site := browserpages.StartRepeatUploadSite(t, "")
	p := testutil.NewScenario()
	scriptFirstUpload(p, site.URL)
	uploadAgainStep(p, "question", tools.AskUserQuestionToolName,
		`{"questions":[{"header":"Upload","question":"Send the file again?","options":[{"label":"Yes"},{"label":"No"}],"recommended":"No"}]}`)
	scriptUploadAgain(p, "second")
	scriptUploadAgain(p, "third")
	const reply = "The upload was retried."
	p.WithText(reply)
	al := newUploadAgainLoop(t, p)
	resume := make(uploadQuestionResume, 1)
	sink := &uploadQuestionSink{}
	reg := askuser.NewRegistry(al.GetSessionStore(), resume, askuser.Options{Sink: sink})
	t.Cleanup(reg.Quiesce)
	al.SetAskUserRegistry(reg)

	sid := newTestSteeringSession(t, al, testHarnessWorkspaceMembershipID)
	msg := adr093HumanMessage("Send the file and check whether it should be retried.", sid)
	msg.UserInitiated = true
	msg.Provenance = bus.NewProvenance(bus.OriginWeb)
	parityFireRecordPersonMessage(t, al, sid, msg.Content)
	_, _, err := al.processMessage(t.Context(), msg)
	require.NoError(t, err)
	card, ok := reg.PendingForSession(sid)
	require.True(t, ok, "the question tool parked this chat on a card")
	require.EqualValues(t, 1, sink.opened.Load(), "one question card opened")
	require.Equal(t, []browserpages.UploadReceipt{uploadAgainReceipt}, site.Receipts(), "the first upload reached the website before the question")
	require.NoError(t, reg.Submit(card.CardID, sid, card.Owner,
		[]askuser.SubmittedAnswer{{Header: "Upload", Selected: []string{"Yes"}}}))
	select {
	case answer := <-resume:
		require.Equal(t, sid, answer.SessionID)
		require.Contains(t, answer.Content, "Yes")
		text, _, resumeErr := al.processMessage(t.Context(), answer)
		require.NoError(t, resumeErr)
		require.Equal(t, reply, text, "the resumed turn reaches its final reply")
	default:
		t.Fatal("submitting the answer did not dispatch the resumed turn")
	}
	require.Equal(t, []browserpages.UploadReceipt{uploadAgainReceipt, uploadAgainReceipt}, site.Receipts(), "the third call, not the second, attached again")
	assert.Equal(t, uploadAgainForModel(site.URL), uploadAgainResult(t, p, "second"), "answering yes does not bypass the first repeat refusal")
	require.Contains(t, uploadAgainResult(t, p, "third"), "Handed to the page; the site may already have received it.")
}

func TestParity_S001_32_ScheduledRunGetsSameRefusalAndFinishes(t *testing.T) {
	site := browserpages.StartRepeatUploadSite(t, "")
	p := testutil.NewScenario()
	scriptFirstUpload(p, site.URL)
	scriptUploadAgain(p, "second")
	uploadAgainStep(p, "claim", "goal_claim", fmt.Sprintf(`{"status":"met","evidence":%q}`, uploadAgainReport))
	// End the scripted turn with different text so only claim evidence can satisfy the stored result check.
	p.WithText("The scheduled upload check finished.")
	al := newUploadAgainLoop(t, p)
	sink := &uploadQuestionSink{}
	reg := askuser.NewRegistry(al.GetSessionStore(), nil, askuser.Options{Sink: sink})
	t.Cleanup(reg.Quiesce)
	al.SetAskUserRegistry(reg)

	one := 1
	store := GetTaskStore(al)
	run := &task.Task{
		Title: "Check the upload", Prompt: "Check the scheduled upload.", Status: task.StatusNext,
		AgentID: testDefaultAgentID, WorkspaceID: testHarnessWorkspaceMembershipID, Action: task.ActionLLM,
		MaxAttempts: &one, Criteria: []task.AcceptanceCriterion{behaviorCriterion("The upload tool ran", uploadAgainTool)},
	}
	require.NoError(t, store.Create(run), "create the scheduled task")
	stored, err := store.Get(run.ID)
	require.NoError(t, err, "reload the task with its stored criteria")
	dod := []task.AcceptanceCriterion{behaviorCriterion("The page was opened", "browser_navigate")}
	require.NoError(t, tools.SyncTaskGoalRecord(resolveGoalRecordStore(), stored, true, dod, true, nil),
		"pair the scheduled task with a goal whose criteria can be checked from tool calls")
	require.NoError(t, al.taskExecutor.ExecuteTask(tools.WithAutoDenyAsk(t.Context(), true), stored.ID, nil))
	final := waitForUnattendedRunEnd(t, al, stored.ID)
	require.Equal(t, []browserpages.UploadReceipt{uploadAgainReceipt}, site.Receipts(), "only the first call sent a file")
	assert.Equal(t, uploadAgainForModel(site.URL), uploadAgainResult(t, p, "second"), "the scheduled run receives M-150 word for word inside the untrusted-content frame")
	assert.EqualValues(t, 0, sink.opened.Load(), "no question card ever opened")
	assert.Zero(t, reg.PendingCount(), "no question card was left pending")
	assert.Equal(t, task.StatusDone, final.Status, "the scheduled run ended normally: %s", final.Result)
	assert.Equal(t, uploadAgainReport, final.Result, "the run result reports the lack of confirmation")
}

// Saving browser settings that reset the connection clears the upload
// memory while Chrome stays open: the same upload attaches again.
func TestRepeatUpload_SettingsChangeClearsMemory(t *testing.T) {
	site := browserpages.StartRepeatUploadSite(t, "")
	p := testutil.NewScenario()
	scriptFirstUpload(p, site.URL)
	p.WithText("First upload done.")
	uploadAgainStep(p, "open2", "browser_navigate", fmt.Sprintf(`{"url":%q}`, site.URL))
	scriptUploadAgain(p, "again")
	p.WithText("Second upload done.")
	al := newUploadAgainLoop(t, p)
	sink := &uploadQuestionSink{}
	reg := askuser.NewRegistry(al.GetSessionStore(), nil, askuser.Options{Sink: sink})
	t.Cleanup(reg.Quiesce)
	al.SetAskUserRegistry(reg)

	cfg, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg.Enabled = true
	cfg.Headless = true
	cfg.PageTimeout = 20 * time.Second
	cfg.TrustPathChrome = true
	cfg.ExecPath = parityS022ChromePath(t)
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	key, err := browser.ResolveBrowsingKeyForAgent(omnipusHome(), testDefaultAgentID, "")
	require.NoError(t, err)
	pool := al.BrowserPool()
	require.NotNil(t, pool, "the loop owns a shared workspace Chrome pool")
	rewire := func(settings browser.BrowserConfig) *browser.BrowserManager {
		pool.ApplyRuntimeConfig(settings)
		al.rewireBrowserManagerForKey(key, func(key browser.BrowsingKey) (*browser.BrowserManager, error) {
			mgr, newErr := browser.NewBrowserManager(settings, ssrf)
			if newErr != nil {
				return nil, newErr
			}
			mgr.AttachPool(pool, key)
			return mgr, nil
		})
		mgr, lookupErr := al.BrowserManagerForKey(t.Context(), key)
		require.NoError(t, lookupErr)
		return mgr
	}
	before := rewire(cfg)

	sid := newTestSteeringSession(t, al, testHarnessWorkspaceMembershipID)
	first := adr093HumanMessage("Open the page and upload the photo.", sid)
	first.UserInitiated = true
	first.Provenance = bus.NewProvenance(bus.OriginWeb)
	parityFireRecordPersonMessage(t, al, sid, first.Content)
	_, _, err = al.processMessage(t.Context(), first)
	require.NoError(t, err)
	require.Equal(t, []browserpages.UploadReceipt{uploadAgainReceipt}, site.Receipts(), "premise: the first upload reached the website")
	pidBefore := pool.PID(key)
	require.Positive(t, pidBefore, "premise: the first upload used a live shared Chrome process")

	// A settings save changes PageTimeout and nothing else.
	changed := cfg
	changed.PageTimeout = 21 * time.Second
	after := rewire(changed)
	require.NotSame(t, before, after, "the changed timeout replaces the browser manager")

	second := adr093HumanMessage("Upload the photo again on the same page.", sid)
	second.UserInitiated = true
	second.Provenance = bus.NewProvenance(bus.OriginWeb)
	parityFireRecordPersonMessage(t, al, sid, second.Content)
	_, _, err = al.processMessage(t.Context(), second)
	require.NoError(t, err)
	require.True(t, after.Started(), "the replacement manager drove Chrome on the second turn")
	require.Equal(t, pidBefore, pool.PID(key), "a settings save must not restart the shared Chrome process")
	require.Equal(t, []browserpages.UploadReceipt{uploadAgainReceipt, uploadAgainReceipt}, site.Receipts(), "after the settings change the same upload attaches again")
	require.Contains(t, uploadAgainResult(t, p, "again"), "Handed to the page; the site may already have received it.")
}
