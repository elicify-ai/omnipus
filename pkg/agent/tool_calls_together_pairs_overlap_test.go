package agent

// B11 (#2486): pairs of built-in tool calls that overlap, or that meet in
// their tool bodies through an existing dependency callback. Expected values
// come from docs/internal/specs/2486-tool-calls-together.md: the tool table
// (T / K / O), "Files and notes", B11 and its common-gate result-only list.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/email"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/taskwire"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// ---------------------------------------------------------------------------
// search_web
// ---------------------------------------------------------------------------

func togetherPairOverlapSearchWeb(t *testing.T) {
	const (
		queryA  = "together-web-alpha-2486"
		queryB  = "together-web-beta-2486"
		markerA = "WEB-ALPHA-RESULT-2486"
		markerB = "WEB-BETA-RESULT-2486"
	)
	gate := newTogetherGate(queryA, queryB)
	t.Cleanup(gate.releaseAll)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request body", http.StatusBadRequest)
			return
		}
		marker := map[string]string{queryA: markerA, queryB: markerB}[req.Query]
		if marker == "" {
			http.Error(w, "unknown query", http.StatusBadRequest)
			return
		}
		gate.arrive(req.Query)
		defer gate.leave(req.Query)
		gate.holdContext(r.Context(), req.Query)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]string{{
				"title":   marker + " title",
				"url":     "https://example.test/" + req.Query,
				"content": marker + " content",
			}},
		})
	}))
	t.Cleanup(srv.Close)

	searchTool, err := tools.NewWebSearchTool(tools.WebSearchToolOptions{
		IngestBoundBytes: 50_000,
		TavilyEnabled:    true,
		TavilyAPIKeys:    []string{"together-key-2486"},
		TavilyBaseURL:    srv.URL,
	})
	require.NoError(t, err, "SETUP: build the search_web tool over the local Tavily stub")

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("web-a", "search_web", fmt.Sprintf(`{"query":%q}`, queryA)),
		autoToolCall("web-b", "search_web", fmt.Sprintf(`{"query":%q}`, queryB)),
	}).WithText("done-web")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(searchTool)
	allowToolsForAllAgents(t, al, "search_web")

	togetherRunGatedPair(t, al, provider, gate, []string{queryA, queryB}, "search_web", "web-a", "web-b", markerA, markerB)
}

// ---------------------------------------------------------------------------
// fetch_url
// ---------------------------------------------------------------------------

func togetherPairOverlapFetchURL(t *testing.T) {
	const (
		markerA = "TOGETHER-PAIR-FETCH-A-2486"
		markerB = "TOGETHER-PAIR-FETCH-B-2486"
	)
	srv, gate := togetherGatedHTTP(t, map[string]string{"/alpha": markerA, "/beta": markerB})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall("fetch-a", srv.URL+"/alpha"),
		togetherFetchCall("fetch-b", srv.URL+"/beta"),
	}).WithText("done-fetch")
	al, _ := togetherHomeLoop(t, provider)
	registerTogetherFetchTool(t, al)

	togetherRunGatedPair(t, al, provider, gate, []string{"/alpha", "/beta"}, "fetch_url", "fetch-a", "fetch-b", markerA, markerB)
}

// ---------------------------------------------------------------------------
// get_task
// ---------------------------------------------------------------------------

func togetherPairOverlapGetTask(t *testing.T) {
	ts := task.New(filepath.Join(t.TempDir(), "tasks"))
	for _, tk := range []*task.Task{
		{ID: "pair-task-alpha-2486", Title: "Pair Task Alpha 2486", Action: task.ActionLLM, Status: task.StatusNext, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia"},
		{ID: "pair-task-beta-2486", Title: "Pair Task Beta 2486", Action: task.ActionLLM, Status: task.StatusNext, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia"},
	} {
		require.NoError(t, ts.CreateByAgent(tk, "mia"), "SETUP: create task %s", tk.ID)
	}
	gate := newTogetherGate("pair-task-alpha-2486", "pair-task-beta-2486")
	t.Cleanup(gate.releaseAll)

	taskGet := tools.NewTaskGetTool(ts)
	taskGet.SetExtras(func(tk task.Task, _ *goal.Goal) taskwire.TaskExtras {
		togetherHoldInGate(gate, context.Background(), tk.ID)
		return taskwire.TaskExtras{}
	})

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("task-a", "get_task", `{"task_id":"pair-task-alpha-2486","fields":["title"]}`),
		autoToolCall("task-b", "get_task", `{"task_id":"pair-task-beta-2486","fields":["title"]}`),
	}).WithText("done-task")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(taskGet)
	allowToolsForAllAgents(t, al, "get_task")

	togetherRunGatedPair(t, al, provider, gate,
		[]string{"pair-task-alpha-2486", "pair-task-beta-2486"}, "get_task",
		"task-a", "task-b", "Pair Task Alpha 2486", "Pair Task Beta 2486")
}

// ---------------------------------------------------------------------------
// list_jobs
// ---------------------------------------------------------------------------

type togetherPlanLister struct {
	slots *togetherSlots
	plans []plan.Plan
}

func (l *togetherPlanLister) List(plan.Filter) ([]plan.Plan, error) {
	l.slots.hold(context.Background())
	out := append([]plan.Plan(nil), l.plans...)
	return out, nil
}

type togetherTaskLister struct{}

func (togetherTaskLister) List(task.Filter) ([]task.Task, error) { return nil, nil }

type togetherLifecycleLister struct{}

func (togetherLifecycleLister) List(session.LifecycleFilter) ([]session.LifecycleRecord, error) {
	return nil, nil
}

func togetherPairOverlapListJobs(t *testing.T) {
	slots, gate := newTogetherSlots(t, "list-jobs", 2)
	plans := []plan.Plan{
		{ID: "job-alpha-2486", Title: "Job Alpha 2486", Objective: "alpha objective", WorkspaceID: testHarnessWorkspaceMembershipID, OwnerAgentID: "mia", CreatedByKind: plan.CreatedByKindAgent},
		{ID: "job-beta-2486", Title: "Job Beta 2486", Objective: "beta objective", WorkspaceID: testHarnessWorkspaceMembershipID, OwnerAgentID: "mia", CreatedByKind: plan.CreatedByKindAgent},
	}
	jobTool := tools.NewListJobsTool(&togetherPlanLister{slots: slots, plans: plans}, togetherTaskLister{}, togetherLifecycleLister{})

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("jobs-a", "list_jobs", `{"kind":"plan","label_contains":"Job Alpha 2486"}`),
		autoToolCall("jobs-b", "list_jobs", `{"kind":"plan","label_contains":"Job Beta 2486"}`),
	}).WithText("done-jobs")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(jobTool)
	allowToolsForAllAgents(t, al, "list_jobs")

	togetherRunSlotPair(t, al, provider, slots, gate, "list_jobs", "jobs-a", "jobs-b", "job-alpha-2486", "job-beta-2486")
}

// ---------------------------------------------------------------------------
// find_skills
// ---------------------------------------------------------------------------

type togetherSkillRegistry struct{ gate *togetherGate }

func (r *togetherSkillRegistry) Name() string { return "together-registry-2486" }

func (r *togetherSkillRegistry) Search(ctx context.Context, query string, _ int) ([]skills.SearchResult, error) {
	togetherHoldInGate(r.gate, ctx, query)
	if query == "skills-alpha-2486" {
		return []skills.SearchResult{{
			Score: 0.9, Slug: "skill-alpha-2486", DisplayName: "Skill Alpha 2486",
			Summary: "summary-alpha-2486", Version: "1.0.0", RegistryName: "together-registry-2486",
		}}, nil
	}
	return []skills.SearchResult{{
		Score: 0.8, Slug: "skill-beta-2486", DisplayName: "Skill Beta 2486",
		Summary: "summary-beta-2486", Version: "1.0.0", RegistryName: "together-registry-2486",
	}}, nil
}

func (r *togetherSkillRegistry) GetSkillMeta(context.Context, string) (*skills.SkillMeta, error) {
	return nil, fmt.Errorf("not used by find_skills")
}

func (r *togetherSkillRegistry) DownloadAndInstall(context.Context, string, string, string) (*skills.InstallResult, error) {
	return nil, fmt.Errorf("not used by find_skills")
}

func togetherPairOverlapFindSkills(t *testing.T) {
	const queryA, queryB = "skills-alpha-2486", "skills-beta-2486"
	gate := newTogetherGate(queryA, queryB)
	t.Cleanup(gate.releaseAll)
	mgr := skills.NewRegistryManager()
	mgr.AddRegistry(&togetherSkillRegistry{gate: gate})
	findTool := tools.NewFindSkillsTool(mgr, nil)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("skills-a", "find_skills", fmt.Sprintf(`{"query":%q}`, queryA)),
		autoToolCall("skills-b", "find_skills", fmt.Sprintf(`{"query":%q}`, queryB)),
	}).WithText("done-skills")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(findTool)
	allowToolsForAllAgents(t, al, "find_skills")

	togetherRunGatedPair(t, al, provider, gate, []string{queryA, queryB}, "find_skills",
		"skills-a", "skills-b", "skill-alpha-2486", "skill-beta-2486")
}

// ---------------------------------------------------------------------------
// knowledge_describe
// ---------------------------------------------------------------------------

func togetherPairOverlapKnowledgeDescribe(t *testing.T) {
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("desc-a", "knowledge_describe", `{"collection":"PairsKBAlpha","include":["index"]}`),
		autoToolCall("desc-b", "knowledge_describe", `{"collection":"PairsKBBeta","include":["index"]}`),
	}).WithText("done-desc")
	al, home := togetherHomeLoop(t, provider)
	for _, kb := range []struct{ rel, name string }{
		{"pairs-kb-alpha", "PairsKBAlpha"},
		{"pairs-kb-beta", "PairsKBBeta"},
	} {
		_, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, kb.rel, knowledge.Marker{DisplayName: kb.name})
		require.NoError(t, err, "SETUP: create knowledge base %s", kb.name)
	}
	gate := newTogetherGate("pairs-kb-alpha", "pairs-kb-beta")
	t.Cleanup(gate.releaseAll)
	al.RegisterTool(knowledge.NewDescribeTool(knowledge.ToolDeps{
		Home: home,
		Progress: func(root string) *knowledge.ProgressTracker {
			togetherHoldInGate(gate, context.Background(), filepath.Base(root))
			return knowledge.SharedProgressTracker(root)
		},
	}, nil))
	allowToolsForAllAgents(t, al, "knowledge_describe")

	togetherRunGatedPair(t, al, provider, gate,
		[]string{"pairs-kb-alpha", "pairs-kb-beta"}, "knowledge_describe",
		"desc-a", "desc-b",
		"KNOWLEDGE BASE PairsKBAlpha —", "KNOWLEDGE BASE PairsKBBeta —")
}

// ---------------------------------------------------------------------------
// email: read_inbox, search_email, list_email_attachments, read_email_attachment
// ---------------------------------------------------------------------------

type togetherEmailTransport struct {
	gate *togetherGate
}

func (e *togetherEmailTransport) ReadInbox(ctx context.Context, opts email.InboxOptions) ([]email.Message, error) {
	path := fmt.Sprintf("inbox-limit-%d", opts.Limit)
	togetherHoldInGate(e.gate, ctx, path)
	subject := "INBOX-ALPHA-2486"
	if opts.Limit == 2 {
		subject = "INBOX-BETA-2486"
	}
	return []email.Message{{UID: uint32(opts.Limit), From: "sender@example.test", Subject: subject}}, nil
}

func (e *togetherEmailTransport) Search(ctx context.Context, query string, _ email.SearchOptions) (email.SearchResult, error) {
	togetherHoldInGate(e.gate, ctx, query)
	subject := "SEARCH-ALPHA-2486"
	if query == "email-search-beta-2486" {
		subject = "SEARCH-BETA-2486"
	}
	return email.SearchResult{
		Messages:     []email.Message{{UID: 1, From: "sender@example.test", Subject: subject}},
		TotalMatches: 1,
	}, nil
}

func (e *togetherEmailTransport) ReadMessage(context.Context, uint32) (*email.Message, error) {
	return nil, fmt.Errorf("not used by the pair tests")
}

func (e *togetherEmailTransport) Send(context.Context, email.SendRequest) error {
	return fmt.Errorf("not used by the pair tests")
}

func (e *togetherEmailTransport) MarkSeen(context.Context, uint32) error {
	return fmt.Errorf("not used by the pair tests")
}

func (e *togetherEmailTransport) DescribeParts(ctx context.Context, _, ref string) ([]email.AttachmentPartDescriptor, error) {
	togetherHoldInGate(e.gate, ctx, ref)
	name := "attach-alpha-2486.txt"
	if ref == "ref-beta-2486" {
		name = "attach-beta-2486.txt"
	}
	return []email.AttachmentPartDescriptor{{
		PartIndex: 0, Filename: name, ContentType: "text/plain",
		Disposition: "attachment", ReportedSizeBytes: 24, IsAttachment: true,
	}}, nil
}

func (e *togetherEmailTransport) ReadPartCapped(ctx context.Context, _, ref string, partIndex int) (*email.AttachmentPart, error) {
	togetherHoldInGate(e.gate, ctx, ref)
	name, content := "attach-alpha-2486.txt", "ATTACH-CONTENT-ALPHA-2486"
	if ref == "ref-beta-2486" {
		name, content = "attach-beta-2486.txt", "ATTACH-CONTENT-BETA-2486"
	}
	return &email.AttachmentPart{
		AttachmentPartDescriptor: email.AttachmentPartDescriptor{
			PartIndex: partIndex, Filename: name, ContentType: "text/plain", IsAttachment: true,
		},
		Data: []byte(content),
	}, nil
}

func (e *togetherEmailTransport) ReadPartFull(ctx context.Context, slug, ref string, partIndex int) (*email.AttachmentPart, error) {
	return e.ReadPartCapped(ctx, slug, ref, partIndex)
}

func togetherPairOverlapReadInbox(t *testing.T) {
	gate := newTogetherGate("inbox-limit-1", "inbox-limit-2")
	t.Cleanup(gate.releaseAll)
	tps := tools.EmailTransports{testHarnessWorkspaceMembershipID: &togetherEmailTransport{gate: gate}}

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("inbox-a", "read_inbox", `{"limit":1}`),
		autoToolCall("inbox-b", "read_inbox", `{"limit":2}`),
	}).WithText("done-inbox")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewReadInboxTool(tps))
	allowToolsForAllAgents(t, al, "read_inbox")

	togetherRunGatedPair(t, al, provider, gate, []string{"inbox-limit-1", "inbox-limit-2"}, "read_inbox",
		"inbox-a", "inbox-b", "INBOX-ALPHA-2486", "INBOX-BETA-2486")
}

func togetherPairOverlapSearchEmail(t *testing.T) {
	const queryA, queryB = "email-search-alpha-2486", "email-search-beta-2486"
	gate := newTogetherGate(queryA, queryB)
	t.Cleanup(gate.releaseAll)
	tps := tools.EmailTransports{testHarnessWorkspaceMembershipID: &togetherEmailTransport{gate: gate}}

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("mail-search-a", "search_email", fmt.Sprintf(`{"query":%q}`, queryA)),
		autoToolCall("mail-search-b", "search_email", fmt.Sprintf(`{"query":%q}`, queryB)),
	}).WithText("done-mail-search")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewSearchEmailTool(tps))
	allowToolsForAllAgents(t, al, "search_email")

	togetherRunGatedPair(t, al, provider, gate, []string{queryA, queryB}, "search_email",
		"mail-search-a", "mail-search-b", "SEARCH-ALPHA-2486", "SEARCH-BETA-2486")
}

func togetherPairOverlapListEmailAttachments(t *testing.T) {
	gate := newTogetherGate("ref-alpha-2486", "ref-beta-2486")
	t.Cleanup(gate.releaseAll)
	tps := tools.EmailTransports{testHarnessWorkspaceMembershipID: &togetherEmailTransport{gate: gate}}

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("mail-att-list-a", "list_email_attachments", `{"folder":"inbox","message_ref":"ref-alpha-2486"}`),
		autoToolCall("mail-att-list-b", "list_email_attachments", `{"folder":"inbox","message_ref":"ref-beta-2486"}`),
	}).WithText("done-att-list")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewListEmailAttachmentsTool(tps))
	allowToolsForAllAgents(t, al, "list_email_attachments")

	togetherRunGatedPair(t, al, provider, gate, []string{"ref-alpha-2486", "ref-beta-2486"}, "list_email_attachments",
		"mail-att-list-a", "mail-att-list-b", "attach-alpha-2486.txt", "attach-beta-2486.txt")
}

func togetherPairOverlapReadEmailAttachment(t *testing.T) {
	gate := newTogetherGate("ref-alpha-2486", "ref-beta-2486")
	t.Cleanup(gate.releaseAll)
	tps := tools.EmailTransports{testHarnessWorkspaceMembershipID: &togetherEmailTransport{gate: gate}}

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("mail-att-read-a", "read_email_attachment", `{"folder":"inbox","message_ref":"ref-alpha-2486","part_index":0}`),
		autoToolCall("mail-att-read-b", "read_email_attachment", `{"folder":"inbox","message_ref":"ref-beta-2486","part_index":0}`),
	}).WithText("done-att-read")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewReadEmailAttachmentTool(tps))
	allowToolsForAllAgents(t, al, "read_email_attachment")

	togetherRunGatedPair(t, al, provider, gate, []string{"ref-alpha-2486", "ref-beta-2486"}, "read_email_attachment",
		"mail-att-read-a", "mail-att-read-b", "ATTACH-CONTENT-ALPHA-2486", "ATTACH-CONTENT-BETA-2486")
}

// ---------------------------------------------------------------------------
// inspect_session
// ---------------------------------------------------------------------------

type togetherInspectStore struct{ gate *togetherGate }

func (s *togetherInspectStore) GetMeta(id string) (*session.UnifiedMeta, error) {
	return &session.UnifiedMeta{
		SessionMeta: session.SessionMeta{ID: id, AgentID: "mia", Status: session.StatusActive, Channel: "webchat"},
		Type:        session.SessionTypeChat,
	}, nil
}

func (s *togetherInspectStore) ReadTranscript(id string) ([]session.TranscriptEntry, error) {
	togetherHoldInGate(s.gate, context.Background(), id)
	content := "INSPECT-CONTENT-ALPHA-2486"
	if id == "sess-beta-2486" {
		content = "INSPECT-CONTENT-BETA-2486"
	}
	return []session.TranscriptEntry{{
		ID: "entry-" + id, Role: "user", Content: content, Timestamp: time.Now().UTC(),
	}}, nil
}

func togetherPairOverlapInspectSession(t *testing.T) {
	const idA, idB = "sess-alpha-2486", "sess-beta-2486"
	gate := newTogetherGate(idA, idB)
	t.Cleanup(gate.releaseAll)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("inspect-a", "inspect_session", fmt.Sprintf(`{"session_id":%q}`, idA)),
		autoToolCall("inspect-b", "inspect_session", fmt.Sprintf(`{"session_id":%q}`, idB)),
	}).WithText("done-inspect")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewInspectSessionTool(&togetherInspectStore{gate: gate}))
	allowToolsForAllAgents(t, al, "inspect_session")

	base := tools.WithVerifierSessionScope(context.Background(), []string{idA, idB})
	turn := startTogetherTurnInWorkspace(t, al, base)
	togetherWaitOverlap(t, gate, []string{idA, idB}, "inspect_session")
	togetherReleaseSecondFirst(t, gate, idA, idB)
	togetherWaitTurnFinished(t, turn, "inspect_session")
	togetherAssertOwnResult(t, provider, "inspect-a", "INSPECT-CONTENT-ALPHA-2486", "INSPECT-CONTENT-BETA-2486")
	togetherAssertOwnResult(t, provider, "inspect-b", "INSPECT-CONTENT-BETA-2486", "INSPECT-CONTENT-ALPHA-2486")
}

// ---------------------------------------------------------------------------
// recall_memory / remember
// ---------------------------------------------------------------------------

func togetherPairOverlapRecallMemory(t *testing.T) {
	const queryA, queryB = "memory-alpha-2486", "memory-beta-2486"
	gate := newTogetherGate(queryA, queryB)
	t.Cleanup(gate.releaseAll)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("recall-a", "recall_memory", fmt.Sprintf(`{"query":%q}`, queryA)),
		autoToolCall("recall-b", "recall_memory", fmt.Sprintf(`{"query":%q}`, queryB)),
	}).WithText("done-recall")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewRecallMemoryTool(&togetherRecallStore{gate: gate}))
	allowToolsForAllAgents(t, al, "recall_memory")

	togetherRunGatedPair(t, al, provider, gate, []string{queryA, queryB}, "recall_memory",
		"recall-a", "recall-b", "MEMORY-ENTRY-ALPHA-2486", "MEMORY-ENTRY-BETA-2486")
}

type togetherRecallStore struct{ gate *togetherGate }

func (s *togetherRecallStore) SearchEntries(query string, _ int) ([]tools.MemoryEntry, error) {
	togetherHoldInGate(s.gate, context.Background(), query)
	content := "MEMORY-ENTRY-ALPHA-2486"
	if query == "memory-beta-2486" {
		content = "MEMORY-ENTRY-BETA-2486"
	}
	return []tools.MemoryEntry{{
		ID: "mem-" + query, Category: "reference", Content: content, Timestamp: time.Now().UTC(),
	}}, nil
}

type togetherRememberRecord struct {
	content, category, scope, workspaceID string
}

type togetherMemoryStore struct {
	gate    *togetherGate
	mu      sync.Mutex
	written []togetherRememberRecord
}

func (s *togetherMemoryStore) AppendLongTerm(string, string) error {
	return fmt.Errorf("room-aware write expected on a workspace turn")
}

func (s *togetherMemoryStore) AppendRetro(string, tools.MemoryRetro) error { return nil }

func (s *togetherMemoryStore) SearchEntries(string, int) ([]tools.MemoryEntry, error) {
	return nil, nil
}

func (s *togetherMemoryStore) AppendLongTermToRoom(content, category, scope, workspaceID string) error {
	togetherHoldInGate(s.gate, context.Background(), content)
	s.mu.Lock()
	s.written = append(s.written, togetherRememberRecord{content: content, category: category, scope: scope, workspaceID: workspaceID})
	s.mu.Unlock()
	return nil
}

func togetherPairOverlapRemember(t *testing.T) {
	const contentA, contentB = "remember-alpha-2486", "remember-beta-2486"
	gate := newTogetherGate(contentA, contentB)
	t.Cleanup(gate.releaseAll)
	store := &togetherMemoryStore{gate: gate}

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("remember-a", "remember", `{"content":"`+contentA+`","category":"reference","room":"private"}`),
		autoToolCall("remember-b", "remember", `{"content":"`+contentB+`","category":"lesson_learned","room":"shared"}`),
	}).WithText("done-remember")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewRememberTool(store, nil))
	allowToolsForAllAgents(t, al, "remember")

	togetherRunGatedPair(t, al, provider, gate, []string{contentA, contentB}, "remember",
		"remember-a", "remember-b",
		"saved as a private note", "workspace team's shared memory")

	store.mu.Lock()
	written := append([]togetherRememberRecord(nil), store.written...)
	store.mu.Unlock()
	require.Len(t, written, 2, "each remember call must write once")
	byContent := map[string]togetherRememberRecord{}
	for _, rec := range written {
		byContent[rec.content] = rec
	}
	require.Contains(t, byContent, contentA, "call A's content must be recorded")
	require.Contains(t, byContent, contentB, "call B's content must be recorded")
	assert.Equal(t, "private", byContent[contentA].scope, "call A asked for the private room")
	assert.Equal(t, "shared", byContent[contentB].scope, "call B asked for the shared room")
	assert.Equal(t, testHarnessWorkspaceMembershipID, byContent[contentB].workspaceID, "call B's shared write names the turn workspace")
}

// ---------------------------------------------------------------------------
// Slot-gated built-ins (dependency callback carries no per-call key)
// ---------------------------------------------------------------------------

// togetherRunSlotsBoth starts a workspace turn, requires two slot-gated bodies
// to meet, releases the second first, and asserts both results contain every
// wanted substring.
func togetherRunSlotsBoth(
	t *testing.T, al *AgentLoop, provider *testutil.ScenarioProvider,
	slots *togetherSlots, gate *togetherGate,
	expected, callA, callB string, wants ...string,
) (string, string) {
	t.Helper()
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitSlotsOverlap(t, gate, slots, expected)
	togetherReleaseEnteredSecondFirst(t, gate, expected)
	togetherWaitTurnFinished(t, turn, expected)
	gotA := toolResultText(t, provider, callA)
	gotB := toolResultText(t, provider, callB)
	for _, want := range wants {
		assert.Contains(t, gotA, want, "call %s must return the expected content %q; got: %s", callA, want, gotA)
		assert.Contains(t, gotB, want, "call %s must return the expected content %q; got: %s", callB, want, gotB)
	}
	return gotA, gotB
}

func togetherPairOverlapListAgents(t *testing.T) {
	slots, gate := newTogetherSlots(t, "list-agents", 2)
	cfg := &config.Config{Channels: map[string]config.ChannelInstanceConfig{
		"telegram": {Type: "telegram", Enabled: true},
	}}
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("agents-a", "list_agents", `{}`),
		autoToolCall("channels-b", "list_channels", `{}`),
	}).WithText("done-agents")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
		slots.hold(context.Background())
		return []tools.AgentInfo{{ID: "agent-alpha-2486", Name: "Alpha Agent 2486", Type: "Main"}}
	}))
	al.RegisterTool(systools.NewChannelListTool(&systools.Deps{
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "list_agents", "list_channels")

	gotAgents, gotChannels := togetherRunSlotsBoth(t, al, provider, slots, gate,
		"list_agents and list_channels", "agents-a", "channels-b")
	assert.Contains(t, gotAgents, "agent-alpha-2486")
	assert.Contains(t, gotAgents, "Alpha Agent 2486")
	assert.Contains(t, gotChannels, "telegram")
	assert.Contains(t, gotChannels, "needs_credentials")
}

func togetherPairOverlapGetAgent(t *testing.T) {
	slots, gate := newTogetherSlots(t, "get-agent", 2)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("agent-a", "get_agent", `{"id":"agent-alpha-2486","fields":["name"]}`),
		autoToolCall("agent-b", "get_agent", `{"id":"agent-beta-2486","fields":["name"]}`),
	}).WithText("done-get-agent")
	al, home := togetherHomeLoop(t, provider)
	store := agentstore.New(home)
	require.NoError(t, store.Create("agent-alpha-2486", &config.AgentConfig{Name: "Alpha Agent 2486"}), "SETUP: create alpha agent")
	require.NoError(t, store.Create("agent-beta-2486", &config.AgentConfig{Name: "Beta Agent 2486"}), "SETUP: create beta agent")
	cfg := config.DefaultConfig()
	al.RegisterTool(systools.NewAgentGetTool(&systools.Deps{
		Home: home,
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "get_agent")

	togetherRunSlotPair(t, al, provider, slots, gate, "get_agent", "agent-a", "agent-b",
		"Alpha Agent 2486", "Beta Agent 2486")
}

func togetherPairOverlapGetConfig(t *testing.T) {
	slots, gate := newTogetherSlots(t, "get-config", 2)
	cfg := config.DefaultConfig()
	cfg.Gateway.Port = 8486
	cfg.Gateway.Host = "gw-host-2486"
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("cfg-a", "get_config", `{"key":"gateway.port"}`),
		autoToolCall("cfg-b", "get_config", `{"key":"gateway.host"}`),
	}).WithText("done-get-config")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(systools.NewConfigGetTool(&systools.Deps{
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "get_config")

	gotA, gotB := togetherRunSlotsBoth(t, al, provider, slots, gate, "get_config", "cfg-a", "cfg-b")
	assert.Contains(t, gotA, `"key": "gateway.port"`)
	assert.Contains(t, gotA, "8486")
	assert.NotContains(t, gotA, `"key": "gateway.host"`)
	assert.NotContains(t, gotA, "gw-host-2486")
	assert.Contains(t, gotB, `"key": "gateway.host"`)
	assert.Contains(t, gotB, "gw-host-2486")
	assert.NotContains(t, gotB, `"key": "gateway.port"`)
	assert.NotContains(t, gotB, "8486")
}

func togetherPairOverlapGetUsage(t *testing.T) {
	slots, gate := newTogetherSlots(t, "get-usage", 2)
	now := time.Now().UTC()
	metas := []*session.UnifiedMeta{{
		SessionMeta: session.SessionMeta{
			ID: "sess-usage-2486", AgentID: "usage-agent-2486", Status: session.StatusActive,
			Channel: "webchat", CreatedAt: now, UpdatedAt: now,
			Stats: session.SessionStats{TokensIn: 111, TokensTotal: 111},
		},
		Type: session.SessionTypeChat,
	}}
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("usage-a", "get_usage", `{"period":"all","by":"agent"}`),
		autoToolCall("usage-b", "get_usage", `{"period":"week","by":"agent"}`),
	}).WithText("done-get-usage")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(systools.NewUsageQueryTool(&systools.Deps{
		ListSessions: func() ([]*session.UnifiedMeta, []error) {
			slots.hold(context.Background())
			return metas, nil
		},
	}))
	allowToolsForAllAgents(t, al, "get_usage")

	gotA, gotB := togetherRunSlotsBoth(t, al, provider, slots, gate, "get_usage", "usage-a", "usage-b",
		"usage-agent-2486", `"total": 111`)
	assert.Contains(t, gotA, `"period": "all"`)
	assert.NotContains(t, gotA, `"period": "week"`)
	assert.Contains(t, gotB, `"period": "week"`)
	assert.NotContains(t, gotB, `"period": "all"`)
}

func togetherPairOverlapListProviders(t *testing.T) {
	slots, gate := newTogetherSlots(t, "list-providers", 2)
	cfg := &config.Config{}
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("prov-a", "list_providers", `{"name":"provider-alpha-2486"}`),
		autoToolCall("prov-b", "list_providers", `{"name":"provider-beta-2486"}`),
	}).WithText("done-list-providers")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(systools.NewProviderListTool(&systools.Deps{
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "list_providers")

	togetherRunSlotPair(t, al, provider, slots, gate, "list_providers", "prov-a", "prov-b",
		"provider-alpha-2486", "provider-beta-2486")
	for _, id := range []string{"prov-a", "prov-b"} {
		assert.Contains(t, toolResultText(t, provider, id), `"revision": "absent"`,
			"an unconfigured named provider must report the absent revision token; call %s", id)
	}
}

func togetherPairOverlapListChannels(t *testing.T) {
	slots, gate := newTogetherSlots(t, "list-channels", 2)
	cfg := &config.Config{Channels: map[string]config.ChannelInstanceConfig{
		"telegram": {Type: "telegram", Enabled: true},
	}}
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("chan-a", "list_channels", `{}`),
		autoToolCall("agents-b", "list_agents", `{}`),
	}).WithText("done-list-channels")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
		slots.hold(context.Background())
		return []tools.AgentInfo{{ID: "agent-alpha-2486", Name: "Alpha Agent 2486", Type: "Main"}}
	}))
	al.RegisterTool(systools.NewChannelListTool(&systools.Deps{
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "list_channels", "list_agents")

	gotChannels, gotAgents := togetherRunSlotsBoth(t, al, provider, slots, gate,
		"list_channels and list_agents", "chan-a", "agents-b")
	assert.Contains(t, gotChannels, "telegram")
	assert.Contains(t, gotChannels, "needs_credentials")
	assert.Contains(t, gotAgents, "agent-alpha-2486")
	assert.Contains(t, gotAgents, "Alpha Agent 2486")
}

func togetherPairOverlapListMCPServers(t *testing.T) {
	slots, gate := newTogetherSlots(t, "list-mcp", 2)
	cfg := config.DefaultConfig()
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"srv-alpha-2486": {Enabled: true, Type: "stdio", Command: "alpha-cmd-2486"},
		"srv-beta-2486":  {Enabled: true, Type: "stdio", Command: "beta-cmd-2486"},
	}
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("mcp-a", "list_mcp_servers", `{"name":"srv-alpha-2486"}`),
		autoToolCall("mcp-b", "list_mcp_servers", `{"name":"srv-beta-2486"}`),
	}).WithText("done-list-mcp")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(systools.NewMCPListTool(&systools.Deps{
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "list_mcp_servers")

	togetherRunSlotPair(t, al, provider, slots, gate, "list_mcp_servers", "mcp-a", "mcp-b",
		"alpha-cmd-2486", "beta-cmd-2486")
	assert.Contains(t, toolResultText(t, provider, "mcp-a"), `"name": "srv-alpha-2486"`,
		"named list_mcp_servers returns the named server")
	assert.Contains(t, toolResultText(t, provider, "mcp-b"), `"name": "srv-beta-2486"`,
		"named list_mcp_servers returns the named server")
}

func togetherPairOverlapRunDoctor(t *testing.T) {
	slots, gate := newTogetherSlots(t, "doctor", 2)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("doctor-a", "run_doctor", `{}`),
		autoToolCall("agents-b", "list_agents", `{}`),
	}).WithText("done-doctor")
	al, home := togetherHomeLoop(t, provider)
	credPath := filepath.Join(home, "credentials.json")
	require.NoError(t, os.WriteFile(credPath, []byte("{}"), 0o644), "SETUP: write a world-readable credentials file")
	require.NoError(t, os.Chmod(credPath, 0o644), "SETUP: keep credentials.json world-readable regardless of umask")
	require.NoError(t, os.MkdirAll(filepath.Join(home, "system"), 0o700), "SETUP: create the system dir")
	cfg := config.DefaultConfig()
	al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
		slots.hold(context.Background())
		return []tools.AgentInfo{{ID: "agent-alpha-2486", Name: "Alpha Agent 2486", Type: "Main"}}
	}))
	al.RegisterTool(systools.NewDoctorRunTool(&systools.Deps{
		Home:       home,
		ConfigPath: filepath.Join(home, "config.json"),
		GetCfg: func() *config.Config {
			slots.hold(context.Background())
			return cfg
		},
	}))
	allowToolsForAllAgents(t, al, "run_doctor", "list_agents")

	gotDoctor, gotAgents := togetherRunSlotsBoth(t, al, provider, slots, gate,
		"run_doctor and list_agents", "doctor-a", "agents-b")
	assert.Contains(t, gotDoctor, "checks_failed_pct")
	var report struct {
		Issues []struct {
			Message string `json:"message"`
		} `json:"issues"`
	}
	require.NoError(t, json.Unmarshal([]byte(gotDoctor), &report), "run_doctor returns JSON, got: %s", gotDoctor)
	found := false
	for _, issue := range report.Issues {
		if issue.Message == "credentials.json is world/group-readable (permissions too open)" {
			found = true
		}
	}
	assert.True(t, found, "run_doctor must report the open credentials file; got: %s", gotDoctor)
	assert.Contains(t, gotAgents, "agent-alpha-2486")
	assert.Contains(t, gotAgents, "Alpha Agent 2486")
}

func togetherPairOverlapKnowledgeList(t *testing.T) {
	slots, gate := newTogetherSlots(t, "knowledge-list", 2)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("klist-a", "knowledge_list", `{}`),
		autoToolCall("agents-b", "list_agents", `{}`),
	}).WithText("done-knowledge-list")
	al, home := togetherHomeLoop(t, provider)
	togetherKnowledgeBase(t, home)
	al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
		slots.hold(context.Background())
		return []tools.AgentInfo{{ID: "agent-alpha-2486", Name: "Alpha Agent 2486", Type: "Main"}}
	}))
	al.RegisterTool(knowledge.NewListTool(knowledge.ToolDeps{
		Home: home,
		Progress: func(root string) *knowledge.ProgressTracker {
			slots.hold(context.Background())
			return knowledge.SharedProgressTracker(root)
		},
	}))
	allowToolsForAllAgents(t, al, "knowledge_list", "list_agents")

	gotKnowledge, gotAgents := togetherRunSlotsBoth(t, al, provider, slots, gate,
		"knowledge_list and list_agents", "klist-a", "agents-b")
	assert.Contains(t, gotKnowledge, "KNOWLEDGE BASES in scope (1)")
	assert.Contains(t, gotKnowledge, "- TogetherKB —")
	assert.Contains(t, gotAgents, "agent-alpha-2486")
	assert.Contains(t, gotAgents, "Alpha Agent 2486")
}

func togetherPairOverlapGetGoalSession(t *testing.T) {
	slots, gate := newTogetherSlots(t, "get-goal", 2)
	ts := task.New(filepath.Join(t.TempDir(), "tasks"))
	sharedGoal := &goal.Goal{
		GoalID:     "goal-pairs-2486",
		OwnerKind:  generated.GoalOwnerKindSession,
		OwnerID:    "sess-pairs-2486",
		Source:     generated.GoalSourceChatCompiled,
		Prompt:     "GOAL-PROMPT-2486",
		Definition: "GOAL-DEFINITION-2486",
		MaxRounds:  3,
		State:      generated.GoalStateActive,
	}
	goalTool := tools.NewGoalGetTool(ts)
	goalTool.SetSessionGoal(func(string) (*goal.Goal, error) {
		slots.hold(context.Background())
		return sharedGoal, nil
	})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("goal-a", "get_goal", `{"fields":["prompt"]}`),
		autoToolCall("goal-b", "get_goal", `{"fields":["definition"]}`),
	}).WithText("done-get-goal")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(goalTool)
	allowToolsForAllAgents(t, al, "get_goal")

	togetherRunSlotPair(t, al, provider, slots, gate, "get_goal", "goal-a", "goal-b",
		"GOAL-PROMPT-2486", "GOAL-DEFINITION-2486")
}
