package agent

// Notifications spec §14.2 (one WARN line per failed provider attempt) and
// §11.3 with landing spec FR-L2-4 (one recovery record line, written where the
// turn learns that its own retries worked). Test plan T-29, first half, and
// scenarios S-52, S-80 and S-87.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const t29Message = "provider attempt failed"

// t29Lines returns the logged "provider attempt failed" lines.
func t29Lines(t *testing.T, log string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, raw := range strings.Split(log, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line), "log line is JSON: %q", raw)
		if line["message"] == t29Message {
			lines = append(lines, line)
		}
	}
	return lines
}

// t29Call makes one provider call of a turn whose provider fails with
// each error in turn and then answers.
func t29Call(t *testing.T, failures ...error) (*wu22Harness, int, error) {
	t.Helper()
	provider := &issue1478Provider{script: func(_ context.Context, call int) (*providers.LLMResponse, error) {
		if call <= len(failures) {
			return nil, failures[call-1]
		}
		return &providers.LLMResponse{Content: "back"}, nil
	}}
	h, _, err := issue1478Call(t, provider)
	return h, provider.calls, err
}

func t29Overloaded() error {
	return &common.ProviderError{Status: 503, Body: `{"error":{"message":"overloaded"}}`}
}

func t29ConnReset() error {
	return errors.New("read tcp 10.0.0.1:443: read: connection reset by peer")
}

func TestPerAttemptWarnLine(t *testing.T) {
	t.Run("one line per failed attempt names the failure", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)

		h, calls, err := t29Call(t, t29Overloaded(), t29Overloaded())

		require.NoError(t, err)
		require.Equal(t, 3, calls, "SETUP: two failures, then the answer")
		lines := t29Lines(t, readLog())
		require.Len(t, lines, 2, "one line for each failed attempt, none for the answer")
		for index, line := range lines {
			require.Equal(t, "warn", line["level"])
			require.Equal(t, "api", line["failure_class"])
			require.Equal(t, "http_status", line["reason"])
			require.Equal(t, "p", line["provider"])
			require.Equal(t, "m", line["model"])
			require.Equal(t, float64(503), line["http_status"])
			require.Equal(t, "overloaded", line["provider_says"])
			require.Equal(t, float64(index+1), line["attempt_seq"])
			require.Equal(t, float64(0), line["candidate"])
			require.Contains(t, line, "retry_round")
			require.Equal(t, h.sid, line["session_id"])
			require.Equal(t, h.ts.turnID, line["turn_id"])
			require.NotContains(t, line, "next", "what happens next is the next line")
		}
	})

	t.Run("a lost connection is a network failure without a status", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)

		_, _, err := t29Call(t, t29ConnReset())

		require.NoError(t, err)
		lines := t29Lines(t, readLog())
		require.Len(t, lines, 1)
		require.Equal(t, "network", lines[0]["failure_class"])
		require.Equal(t, "connection_dropped", lines[0]["reason"])
		require.NotContains(t, lines[0], "http_status")
	})

	t.Run("the provider's words are masked and at most 500 bytes", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)
		key := "sk-or-v1-0000000000000000synthetic"
		body := `{"error":{"message":"Incorrect API key provided: ` + key + ` ` + strings.Repeat("detail ", 100) + `"}}`

		_, _, err := t29Call(t, &common.ProviderError{Status: 503, Body: body})

		require.NoError(t, err)
		lines := t29Lines(t, readLog())
		require.Len(t, lines, 1)
		says, ok := lines[0]["provider_says"].(string)
		require.True(t, ok, "the provider's words are logged")
		require.LessOrEqual(t, len(says), 500)
		require.Contains(t, says, "[redacted]")
		require.NotContains(t, readLog(), key)
	})

	t.Run("an unclassified failure is logged as unknown", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)

		unbuildable := make([]error, 50)
		for index := range unbuildable {
			unbuildable[index] = errors.New("adapter could not build the request")
		}

		_, calls, err := t29Call(t, unbuildable...)

		require.Error(t, err)
		lines := t29Lines(t, readLog())
		require.Len(t, lines, calls, "one line for each dispatched attempt")
		require.Equal(t, "unknown", lines[0]["failure_class"])
	})

	t.Run("a successful call writes nothing", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)

		_, _, err := t29Call(t)

		require.NoError(t, err)
		require.Empty(t, t29Lines(t, readLog()))
	})
}

// t29Turn prepares one turn whose primary model fails with each error in turn
// and then answers. With a backup, a second model follows the primary.
func t29Turn(t *testing.T, primary *issue1478Provider, backup *issue1478Provider) (*wu22Harness, *agentLoopRunTurn) {
	t.Helper()
	h := wu22NewHarness(t, primary)
	candidates := []providers.FallbackCandidate{{Provider: "p", Model: "m"}}
	pool := map[string]providers.LLMProvider{"p": primary}
	if backup != nil {
		candidates = append(candidates, providers.FallbackCandidate{Provider: "q", Model: "n"})
		pool["q"] = backup
	}
	h.agent.Model, h.agent.Candidates = "m", candidates
	h.agent.StoreProviderPool(pool)
	h.al.fallback = providers.NewFallbackChain(providers.NewCooldownTracker()).
		WithRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	rt := h.responseStage().rq.ri.rf.rt
	rt.activeCandidates, rt.activeProvider, rt.llmModel = candidates, primary, "m"
	return h, rt
}

// t29Failing fails the first n calls with a lost connection, then answers.
func t29Failing(n int) *issue1478Provider {
	return &issue1478Provider{script: func(_ context.Context, call int) (*providers.LLMResponse, error) {
		if call <= n {
			return nil, t29ConnReset()
		}
		return &providers.LLMResponse{Content: "back"}, nil
	}}
}

// t29Records returns the persisted system lines of the turn's own chat.
func t29Records(t *testing.T, h *wu22Harness) []map[string]any {
	t.Helper()
	return t29RecordsIn(t, h, h.sid)
}

// t29RecordsIn returns the persisted system lines of a chat as JSON.
func t29RecordsIn(t *testing.T, h *wu22Harness, sessionID string) []map[string]any {
	t.Helper()
	entries, err := h.store.ReadTranscript(sessionID)
	require.NoError(t, err)
	var records []map[string]any
	for _, entry := range entries {
		raw, err := json.Marshal(entry)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(raw, &fields))
		if fields["system_subtype"] != "system_line" {
			continue
		}
		line, ok := fields["system_line"].(map[string]any)
		require.True(t, ok, "a system_line entry carries the line: %s", raw)
		records = append(records, line)
	}
	return records
}

func TestRecoveryRecordLine(t *testing.T) {
	t.Run("a turn that waited records one resolved line", func(t *testing.T) {
		h, _, err := t29Call(t, t29ConnReset(), t29ConnReset())

		require.NoError(t, err)
		records := t29Records(t, h)
		require.Len(t, records, 1)
		record := records[0]
		require.Equal(t, "resolved", record["line_type"])
		require.Equal(t, "verbose", record["min_level"])
		require.Regexp(t, regexp.MustCompile(`^Connection to \S.* restored after 2 retries \(\d+ s\)\.$`), record["text"])
		require.NotEmpty(t, record["line_id"])
		require.NotEmpty(t, record["created_at"])
	})

	t.Run("a call that never waited records nothing", func(t *testing.T) {
		h, _, err := t29Call(t)

		require.NoError(t, err)
		require.Empty(t, t29Records(t, h))
	})

	t.Run("one retry is counted in the singular", func(t *testing.T) {
		h, _, err := t29Call(t, t29ConnReset())

		require.NoError(t, err)
		records := t29Records(t, h)
		require.Len(t, records, 1)
		require.Regexp(t, regexp.MustCompile(`^Connection to \S.* restored after 1 retry \(\d+ s\)\.$`), records[0]["text"])
		require.NotContains(t, records[0]["text"], "1 retries")
	})

	t.Run("a turn that ends in an error records no recovery", func(t *testing.T) {
		primary := t29Failing(50)
		h, rt := t29Turn(t, primary, nil)

		_, err := rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.Error(t, err, "SETUP: the provider never comes back")
		require.Greater(t, primary.calls, 1, "SETUP: the turn did retry")
		require.Empty(t, t29Records(t, h))
	})

	t.Run("a backup model that answers at its first try records no recovery", func(t *testing.T) {
		primary, backup := t29Failing(50), t29Failing(0)
		h, rt := t29Turn(t, primary, backup)

		_, err := rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.NoError(t, err)
		require.Positive(t, primary.calls, "SETUP: the first model was tried and failed")
		require.Equal(t, 1, backup.calls, "SETUP: the backup answered at its first try")
		require.Empty(t, t29Records(t, h))
	})

	t.Run("a helper records the recovery in its own chat", func(t *testing.T) {
		h, rt := t29Turn(t, t29Failing(2), nil)
		top, err := h.store.NewSession(session.SessionTypeChat, "webchat", h.agent.ID)
		require.NoError(t, err)
		h.ts.routingSessionID = session.RoutingSessionID(top.ID)
		require.NotEqual(t, h.sid, top.ID, "SETUP: the helper's chat is not the top chat")

		_, err = rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.NoError(t, err)
		require.Len(t, t29Records(t, h), 1, "the chat of the turn that waited carries the line")
		require.Empty(t, t29RecordsIn(t, h, top.ID), "the top chat carries no copy")
	})

	t.Run("a record that cannot be saved is still sent and logged once (FR-L2-2)", func(t *testing.T) {
		provider := &issue1478Provider{script: func(_ context.Context, call int) (*providers.LLMResponse, error) {
			if call <= 2 {
				return nil, t29ConnReset()
			}
			return &providers.LLMResponse{Content: "back"}, nil
		}}
		h := wu22NewHarness(t, provider)
		candidates := []providers.FallbackCandidate{{Provider: "p", Model: "m"}}
		h.agent.Model, h.agent.Candidates = "m", candidates
		h.agent.StoreProviderPool(map[string]providers.LLMProvider{"p": provider})
		h.al.fallback = providers.NewFallbackChain(providers.NewCooldownTracker()).
			WithRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
		rt := h.responseStage().rq.ri.rf.rt
		rt.activeCandidates, rt.activeProvider, rt.llmModel = candidates, provider, "m"
		// Bare slog records land in the same log as production (the bridge).
		previous := slog.Default()
		slog.SetDefault(slog.New(logger.NewSlogHandler()))
		t.Cleanup(func() { slog.SetDefault(previous) })
		// The fault is on the real transcript append: an earlier entry saves, then
		// the transcript path refuses writes.
		require.NoError(t, h.store.AppendTranscript(h.sid, session.TranscriptEntry{
			ID: "t29-before-fault", Type: session.EntryTypeSystem, Content: "saved before the fault",
		}), "SETUP: the transcript saves before the fault")
		restore := steeringReviewBlockTranscript(t, h.store, h.sid)
		require.Error(t, h.store.AppendTranscript(h.sid, session.TranscriptEntry{
			ID: "t29-during-fault", Type: session.EntryTypeSystem, Content: "refused by the fault",
		}), "SETUP: the transcript save returns an error")
		readLog := captureLogFile(t, logger.WARN)

		_, err := rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.NoError(t, err)
		restore()
		require.Empty(t, t29Records(t, h), "control: the line was not saved")
		var sent []string
		h.mu.Lock()
		for _, event := range h.events {
			raw, err := json.Marshal(event.Payload)
			require.NoError(t, err)
			if strings.Contains(string(raw), "restored after 2 retries") {
				sent = append(sent, string(raw))
			}
		}
		h.mu.Unlock()
		require.Len(t, sent, 1, "FR-L2-2: the line is still sent live")
		var failures []map[string]any
		for _, raw := range strings.Split(readLog(), "\n") {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			var line map[string]any
			require.NoError(t, json.Unmarshal([]byte(raw), &line))
			if line["level"] == "error" && line["line_id"] != nil {
				failures = append(failures, line)
			}
		}
		require.Len(t, failures, 1, "FR-L2-2: exactly one ERROR naming the unsaved line")
		require.Equal(t, h.sid, failures[0]["session_id"], "FR-L2-2: the ERROR names the session")
	})
}
