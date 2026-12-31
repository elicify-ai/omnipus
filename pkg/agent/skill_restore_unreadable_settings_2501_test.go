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

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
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
			event.Skill == slug && event.Reason == "skill_settings_read_failed" {
			restorationDiagnostic = true
		}
	}
	assert.True(t, restorationDiagnostic, "one agent warning must identify the exact skill and the skill_settings_read_failed reason")
}
