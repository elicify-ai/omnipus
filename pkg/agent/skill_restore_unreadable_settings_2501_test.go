//go:build goolm && stdjson

package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSkillRestorePartC2501UnreadableSettingsStillAnswers(t *testing.T) {
	const (
		slug       = "lavender-swatch-notes"
		marker     = "SYNTHETIC_LAVENDER_INSTRUCTION_WITNESS"
		loadID     = "lavender-settings-load"
		loadInput  = "Open the lavender swatch notes."
		nextInput  = "Which paper sample goes first?"
		wantAnswer = "The violet paper sample goes first."
	)
	// Put the marker beyond the ordinary breadcrumb snippet, not in the slug,
	// query, or fixture metadata. Its presence would witness saved instructions.
	body := strings.Repeat("Arrange the paper swatches by shade. ", 12) + "\n" + marker + "\n"
	w := newPartCWorld(t, 95_000, 0, partCSkill{slug, body})
	cb := w.inst.ContextBuilder
	menu, err := cb.readSkillMenuView(w.ws)
	require.NoError(t, err, "setup: current skill settings initially readable")
	require.NotEqual(t, config.VisibilityFull, menu.Level(config.NormalizeSkillKey(slug)), "setup: not a Full skill")

	loadAttempt := 0
	rounds := w.turn(t, loadInput, func(r partCRequest) (*providers.LLMResponse, error) {
		loadAttempt++
		if loadAttempt == 1 {
			return partCCall(r, partCLoad(loadID, slug, 0))
		}
		return partCStop()
	})
	require.Equal(t, 2, len(rounds), "setup: one load request and its follow-up")
	result, found := partCFindTool(rounds[1], loadID)
	require.True(t, found && strings.Contains(result.Content, marker), "setup: real Skill call sent the invented instructions to the provider")
	from, end := rounds[0].window.State.Count, rounds[1].window.State.Count
	require.Greater(t, end, from, "setup: the load wrote archive positions")
	var saved session.ModelSlot
	hits := 0
	require.NoError(t, w.store.ReadModelSlots(t.Context(), w.provider.key, from, end-1, func(slot session.ModelSlot, _ []byte) error {
		if slot.Message.Role == "tool" && slot.Message.ToolCallID == loadID {
			saved = slot
			hits++
		}
		return nil
	}))
	require.Equal(t, 1, hits, "setup: exact issuing round saved one matching result")
	require.NotNil(t, saved.SkillPart, "setup: successful text-bearing load is attested")
	require.Equal(t, session.SkillPart{Name: slug, Offset: 0}, *saved.SkillPart)
	require.True(t, strings.Contains(saved.Message.Content, marker), "setup: correct instructions really persisted")
	w.evictEarlierTurns(t)
	partCEvicted(t, w.view(t), saved)

	// Keep the synthetic agent record, but put a directory at its read path.
	// Unlike permissions on a file, this yields a read error even as root.
	path := filepath.Join(agentstore.RecordsDir(w.home), w.inst.ID+".json")
	require.NoError(t, os.Rename(path, path+".readable-fixture"))
	require.NoError(t, os.Mkdir(path, 0o700))
	resolved, found := cb.ResolveSkillFullForWorkspace(w.ws, slug)
	require.True(t, found && resolved.Slug == slug, "setup: the same invented skill still resolves")
	allowed, err := w.al.canUseResolvedSkill(w.inst.ID, w.ws, resolved)
	require.NoError(t, err, "setup: normal skill permission lookup still works")
	require.True(t, allowed, "setup: omission is not explained by a denied skill")
	_, err = cb.readSkillMenuView(w.ws)
	var fault *os.PathError
	require.True(t, errors.As(err, &fault) && fault.Path == path && !errors.Is(err, os.ErrNotExist),
		"setup: the real skill settings lookup must encounter an I/O error at the intended record, not a missing entry")

	p := w.provider
	p.mu.Lock()
	p.requests = nil
	p.reply = func(partCRequest) (*providers.LLMResponse, error) {
		return &providers.LLMResponse{Content: wantAnswer, FinishReason: "stop"}, nil
	}
	p.mu.Unlock()
	readLog := captureLogFile(t, logger.WARN)
	answer, turnErr := w.al.runAgentLoop(t.Context(), w.inst, processOptions{
		SessionKey: p.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws,
		UserMessage: nextInput, DefaultResponse: defaultResponse, SendResponse: false,
	})
	var turnFault *os.PathError
	settingsReadEscaped := errors.As(turnErr, &turnFault) && turnFault.Path == path && errors.Is(turnErr, fault.Err)
	require.True(t, turnErr == nil, "unreadable skill settings must not abort the next ordinary turn (error type %T, settings read error propagated: %t)", turnErr, settingsReadEscaped)
	assert.True(t, answer == wantAnswer, "next ordinary turn returns the exact scripted answer")
	p.mu.Lock()
	requests := slices.Clone(p.requests)
	p.mu.Unlock()
	require.Equal(t, 1, len(requests), "the next turn reached the scripted provider exactly once")
	request := requests[0]
	partCEvicted(t, request.window, saved)
	require.Equal(t, freshSkillModel, request.model)
	require.True(t, slices.ContainsFunc(request.messages, func(m providers.Message) bool {
		return m.Role == "user" && m.Content == nextInput
	}), "provider received the expected final turn")
	require.NotEmpty(t, request.messages)
	require.Equal(t, "system", request.messages[0].Role)
	require.True(t, strings.Contains(request.earlier(), loadInput) && strings.Contains(request.messages[0].Content, loadInput),
		"the ordinary archived breadcrumb still reaches both prompt representations")
	bodySeen, adviceSeen := false, false
	checkPrompt := func(text string) {
		bodySeen = bodySeen || strings.Contains(text, marker)
		adviceSeen = adviceSeen || partCLineHas(text, slug, "the part from offset") || partCLineHas(text, slug, "load it again")
	}
	for _, m := range request.messages {
		checkPrompt(m.Content)
		for _, part := range m.SystemParts {
			checkPrompt(part.Text)
		}
	}
	assert.False(t, bodySeen, "unreadable settings must omit the saved instructions from the provider attempt")
	assert.False(t, adviceSeen, "unreadable settings must omit this skill's reload advice from the provider attempt")

	assertPartC2501UnreadableSettingsDiagnostic(t, readLog(), marker, slug)
}

func assertPartC2501UnreadableSettingsDiagnostic(t *testing.T, logged, marker, slug string) {
	t.Helper()
	// The capture starts after setup and is limited to operator-level logs.
	assert.False(t, strings.Contains(logged, marker), "the operator diagnostic must not include the saved instructions marker")
	var restorationDiagnostic bool
	for line := range strings.SplitSeq(logged, "\n") {
		if line == "" {
			continue
		}
		var event struct {
			Level     string `json:"level"`
			Component string `json:"component"`
			Skill     string `json:"skill"`
			Reason    string `json:"reason"`
		}
		require.True(t, json.Unmarshal([]byte(line), &event) == nil, "captured logger record is valid JSON")
		if event.Level == "warn" && event.Component == "agent" &&
			event.Skill == slug && event.Reason == "skill_access_read_failed" {
			restorationDiagnostic = true
		}
	}
	assert.True(t, restorationDiagnostic, "one agent warning must identify the exact skill and the skill_access_read_failed reason")
}

// partCLoadSkillAndSavedSlot drives one real scripted Skill load through the
// turn loop and returns the saved tool result slot that carries the invented
// instructions and its SkillPart attestation.
func partCLoadSkillAndSavedSlot(t *testing.T, w *partCWorld, slug, marker, loadID, loadInput string) session.ModelSlot {
	t.Helper()
	loadAttempt := 0
	rounds := w.turn(t, loadInput, func(r partCRequest) (*providers.LLMResponse, error) {
		loadAttempt++
		if loadAttempt == 1 {
			return partCCall(r, partCLoad(loadID, slug, 0))
		}
		return partCStop()
	})
	require.Equal(t, 2, len(rounds), "setup: one load request and its follow-up")
	result, found := partCFindTool(rounds[1], loadID)
	require.True(t, found && strings.Contains(result.Content, marker), "setup: real Skill call sent the invented instructions to the provider")
	from, end := rounds[0].window.State.Count, rounds[1].window.State.Count
	require.Greater(t, end, from, "setup: the load wrote archive positions")
	var saved session.ModelSlot
	hits := 0
	require.NoError(t, w.store.ReadModelSlots(t.Context(), w.provider.key, from, end-1, func(slot session.ModelSlot, _ []byte) error {
		if slot.Message.Role == "tool" && slot.Message.ToolCallID == loadID {
			saved = slot
			hits++
		}
		return nil
	}))
	require.Equal(t, 1, hits, "setup: exact issuing round saved one matching result")
	require.NotNil(t, saved.SkillPart, "setup: successful text-bearing load is attested")
	require.Equal(t, session.SkillPart{Name: slug, Offset: 0}, *saved.SkillPart)
	require.True(t, strings.Contains(saved.Message.Content, marker), "setup: correct instructions really persisted")
	return saved
}

// assertPartC2501RestorationAbsent verifies the next provider attempt still
// carries the ordinary breadcrumb and user turn, but neither the saved skill
// instructions nor that skill's reload advice.
func assertPartC2501RestorationAbsent(t *testing.T, request partCRequest, saved session.ModelSlot, loadInput, nextInput, marker, slug, label string) {
	t.Helper()
	partCEvicted(t, request.window, saved)
	require.Equal(t, freshSkillModel, request.model)
	require.True(t, slices.ContainsFunc(request.messages, func(m providers.Message) bool {
		return m.Role == "user" && m.Content == nextInput
	}), "provider received the expected final turn")
	require.NotEmpty(t, request.messages)
	require.Equal(t, "system", request.messages[0].Role)
	require.True(t, strings.Contains(request.earlier(), loadInput) && strings.Contains(request.messages[0].Content, loadInput),
		"the ordinary archived breadcrumb still reaches both prompt representations")
	bodySeen, adviceSeen := false, false
	checkPrompt := func(text string) {
		bodySeen = bodySeen || strings.Contains(text, marker)
		adviceSeen = adviceSeen || partCLineHas(text, slug, "the part from offset") || partCLineHas(text, slug, "load it again")
	}
	for _, m := range request.messages {
		checkPrompt(m.Content)
		for _, part := range m.SystemParts {
			checkPrompt(part.Text)
		}
	}
	assert.False(t, bodySeen, "%s must omit the saved instructions from the provider attempt", label)
	assert.False(t, adviceSeen, "%s must omit this skill's reload advice from the provider attempt", label)
}

// assertPartC2501AccessWarning verifies the operator diagnostic for an
// unreadable skill access record: exactly one agent warning per restoration
// pass for the exact skill, with the exact agent_id, a non-empty error and the
// skill_access_read_failed reason, and never the saved instructions text.
func assertPartC2501AccessWarning(t *testing.T, logged, marker, slug, agentID, label string) {
	t.Helper()
	assert.False(t, strings.Contains(logged, marker), "the operator diagnostic must not include the saved instructions marker")
	type warningEvent struct {
		Level     string `json:"level"`
		Component string `json:"component"`
		Skill     string `json:"skill"`
		AgentID   string `json:"agent_id"`
		Error     string `json:"error"`
		Reason    string `json:"reason"`
	}
	var warnings []warningEvent
	for line := range strings.SplitSeq(logged, "\n") {
		if line == "" {
			continue
		}
		var event warningEvent
		require.True(t, json.Unmarshal([]byte(line), &event) == nil, "captured logger record is valid JSON: %s", line)
		if event.Level == "warn" && event.Component == "agent" && event.Skill == slug {
			warnings = append(warnings, event)
		}
	}
	require.Len(t, warnings, 1, "%s: exactly one agent warning per pass must be logged for the exact skill %q (captured: %+v)", label, slug, warnings)
	warning := warnings[0]
	assert.Equal(t, "skill_access_read_failed", warning.Reason, "%s: the warning reason must be skill_access_read_failed", label)
	assert.Equal(t, agentID, warning.AgentID, "%s: the warning names the exact agent_id", label)
	assert.NotEmpty(t, warning.Error, "%s: the warning carries a non-empty error", label)
}

func TestSkillRestorePartC2501UnreadableApprovalStillAnswers(t *testing.T) {
	const (
		slug       = "lavender-approval-notes"
		marker     = "SYNTHETIC_LAVENDER_APPROVAL_WITNESS"
		loadID     = "lavender-approval-load"
		loadInput  = "Open the approved lavender notes."
		nextInput  = "Which paper sample goes first?"
		wantAnswer = "The violet paper sample goes first."
	)
	body := strings.Repeat("Arrange the paper swatches by shade. ", 12) + "\n" + marker + "\n"
	w := newPartCWorld(t, 95_000, 0, partCSkill{slug, body})
	skillsDir := filepath.Join(w.home, "skills")
	key := config.NormalizeSkillKey(slug)
	// An upgraded install carries stored skill values, so the restoration
	// access check consults the invented skill's stored trust approval.
	w.cfg.Sandbox.SkillPolicies = map[string]string{key: string(config.ToolPolicyAllow)}
	require.NotNil(t, w.al.GetConfig().Sandbox.SkillPolicies, "setup: the running loop reads the stored skill values just configured")
	revision, err := skills.ContentRevision(filepath.Join(skillsDir, slug))
	require.NoError(t, err, "setup: invented skill folder has a content revision")
	require.NoError(t, skills.RecordTrustApproval(skillsDir, skills.TrustApproval{
		Key: key, Revision: revision, ApprovedBy: "fixture-operator", ApprovedAt: time.Unix(1_700_000_000, 0).UTC(),
	}), "setup: store a real trust approval of the invented skill revision")

	cb := w.inst.ContextBuilder
	menu, err := cb.readSkillMenuView(w.ws)
	require.NoError(t, err, "setup: current skill settings initially readable")
	require.NotEqual(t, config.VisibilityFull, menu.Level(key), "setup: not a Full skill")

	saved := partCLoadSkillAndSavedSlot(t, w, slug, marker, loadID, loadInput)
	w.evictEarlierTurns(t)
	partCEvicted(t, w.view(t), saved)

	resolved, found := cb.ResolveSkillFullForWorkspace(w.ws, slug)
	require.True(t, found && resolved.Slug == slug, "setup: the same invented skill still resolves")
	allowed, err := w.al.canUseResolvedSkill(w.inst.ID, w.ws, resolved)
	require.NoError(t, err, "setup: normal skill approval lookup still works")
	require.True(t, allowed, "setup: omission is not explained by a denied skill")

	// Keep the stored approval file's real bytes beside its path, but put a
	// directory at its read path: this yields an I/O error even as root.
	approvalPath := filepath.Join(w.home, "system", "skill-trust-approvals.json")
	require.NoError(t, os.Rename(approvalPath, approvalPath+".readable-fixture"))
	require.NoError(t, os.Mkdir(approvalPath, 0o700))
	_, err = cb.readSkillMenuView(w.ws)
	require.NoError(t, err, "setup: the skill settings path stays readable; only the stored approval read fails")
	_, err = skills.TrustApproved(skillsDir, key, revision)
	var fault *os.PathError
	require.True(t, errors.As(err, &fault) && fault.Path == approvalPath && !errors.Is(err, os.ErrNotExist),
		"setup: the real stored approval lookup must encounter an I/O error at the intended approval file, not a missing entry")

	p := w.provider
	p.mu.Lock()
	p.requests = nil
	p.reply = func(partCRequest) (*providers.LLMResponse, error) {
		return &providers.LLMResponse{Content: wantAnswer, FinishReason: "stop"}, nil
	}
	p.mu.Unlock()
	readLog := captureLogFile(t, logger.WARN)
	answer, turnErr := w.al.runAgentLoop(t.Context(), w.inst, processOptions{
		SessionKey: p.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws,
		UserMessage: nextInput, DefaultResponse: defaultResponse, SendResponse: false,
	})
	var turnFault *os.PathError
	approvalReadEscaped := errors.As(turnErr, &turnFault) && turnFault.Path == approvalPath && errors.Is(turnErr, fault.Err)
	require.True(t, turnErr == nil,
		"unreadable skill approval must not abort the next ordinary turn: the turn ended with the approval read error at %s (escaped=%t, turn error: %v)",
		approvalPath, approvalReadEscaped, turnErr)
	assert.Equal(t, wantAnswer, answer, "next ordinary turn returns the exact scripted answer")
	p.mu.Lock()
	requests := slices.Clone(p.requests)
	p.mu.Unlock()
	require.Equal(t, 1, len(requests), "the next turn reached the scripted provider exactly once")
	assertPartC2501RestorationAbsent(t, requests[0], saved, loadInput, nextInput, marker, slug, "unreadable approval")
	assertPartC2501AccessWarning(t, readLog(), marker, slug, w.inst.ID, "unreadable approval")
}

func TestSkillRestorePartC2501UnreadableArchiveEndsTurn(t *testing.T) {
	// Guard for existing required behaviour (§13): an unreadable read of the
	// chat's own archive still ends the turn instead of being skipped the way
	// an unreadable skill access record is. Expected GREEN on b146949f0a this
	// test is a guard and has never been observed red.
	const (
		slug       = "lavender-archive-notes"
		marker     = "SYNTHETIC_LAVENDER_ARCHIVE_WITNESS"
		loadID     = "lavender-archive-load"
		loadInput  = "Open the lavender archive notes."
		nextInput  = "Which paper sample goes first?"
		wantAnswer = "The violet paper sample goes first."
		// 80 quotes render through %q as ~162 runes, so each filler user entry
		// is about 200 runes and the newest 64-slot breadcrumb page fills the
		// ~3,800-rune budget before an older page is read. Evicting the load
		// turn and 33 filler turns leaves Skip at 70: page [6,69] holds only
		// filler turns, page [0,5] holds the loaded skill result.
		fillerTurns  = 35
		keepLiveSkip = 70
	)
	body := strings.Repeat("Arrange the paper swatches by shade. ", 12) + "\n" + marker + "\n"
	w := newPartCWorld(t, 95_000, 0, partCSkill{slug, body})
	saved := partCLoadSkillAndSavedSlot(t, w, slug, marker, loadID, loadInput)
	filler := strings.Repeat(`"`, 80)
	for i := 0; i < fillerTurns; i++ {
		w.turn(t, filler, nil)
	}
	for w.view(t).State.Skip < keepLiveSkip {
		w.trimOldTurn(t)
	}
	view := w.view(t)
	partCEvicted(t, view, saved)
	require.Less(t, saved.Ordinal, view.State.Skip-breadcrumbReadChunk,
		"setup: the evicted skill record lies older than the newest 64-slot page")

	archivePath := filepath.Join(w.store.BaseDir(), w.provider.key, "transcript.jsonl")
	raw, err := os.ReadFile(archivePath)
	require.NoError(t, err, "setup: the chat's own archive file is readable before the fault")
	lines := strings.Split(string(raw), "\n")
	corrupted := -1
	for i, line := range lines {
		if strings.Contains(line, `"skill_part"`) {
			require.Equal(t, -1, corrupted, "setup: exactly one archive record attests the skill part")
			corrupted = i
		}
	}
	require.NotEqual(t, -1, corrupted, "setup: the saved skill result record is in the archive")
	require.True(t, strings.Contains(lines[corrupted], marker), "setup: the attested record carries the saved instructions")
	require.True(t, strings.Contains(lines[corrupted], loadID), "setup: the attested record is the scripted load's tool result")
	lines[corrupted] = strings.Repeat("!", len(lines[corrupted]))
	require.NoError(t, os.WriteFile(archivePath, []byte(strings.Join(lines, "\n")), 0o600),
		"setup: replace only the saved skill result record, keeping every other byte offset")
	var decodeErr *json.SyntaxError
	probeErr := w.store.ReadModelSlots(t.Context(), w.provider.key, saved.Ordinal, saved.Ordinal, func(session.ModelSlot, []byte) error { return nil })
	require.True(t, errors.As(probeErr, &decodeErr),
		"setup: the real archive read of the saved skill record now fails to decode (got %v)", probeErr)

	p := w.provider
	p.mu.Lock()
	p.requests = nil
	p.reply = func(partCRequest) (*providers.LLMResponse, error) {
		return &providers.LLMResponse{Content: wantAnswer, FinishReason: "stop"}, nil
	}
	p.mu.Unlock()
	answer, turnErr := w.al.runAgentLoop(t.Context(), w.inst, processOptions{
		SessionKey: p.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws,
		UserMessage: nextInput, DefaultResponse: defaultResponse, SendResponse: false,
	})
	require.Error(t, turnErr, "a failed read of the chat's own archive during restoration must still end the turn")
	require.True(t, errors.As(turnErr, &decodeErr),
		"the turn must end with the archive read error from the saved skill record (turn error: %v)", turnErr)
	require.Contains(t, turnErr.Error(), "skill restoration:",
		"the archive read failure must come from the restoration path, not a swallowed skip (turn error: %v)", turnErr)
	assert.NotEqual(t, wantAnswer, answer, "no scripted answer may be returned after the archive read failed")
	p.mu.Lock()
	requests := slices.Clone(p.requests)
	p.mu.Unlock()
	require.Empty(t, requests, "the failed restoration must stop the turn before reaching the provider")
}
