// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// system_lines_contract_1604_test.go — notifications spec T-48 / DS-FRAME for
// the chat-line shapes of §7.4 and §7.5 (rows 11 and 17 to 19) and for the
// outage report of §7.3: one positive and one negative fixture per new frame
// variant and schema. Frames are validated against both hand-synced copies,
// the AsyncAPI inline copy (the generators' source) and the component file.
// Schemas are addressed by name, so this file compiles before the shapes exist
// and fails on each missing one.
package generated

import (
	"strings"
	"testing"
)

// bothCopies validates one fixture against the AsyncAPI inline copy and the
// component file of the same schema.
func bothCopies(t *testing.T, schema string, fixture any, valid bool, reason string) {
	t.Helper()
	if valid {
		mustPassAsyncAPI(t, schema, fixture)
		mustPassComponent(t, schema, fixture)
		return
	}
	mustFailAsyncAPI(t, schema, fixture, reason)
	mustFailComponent(t, schema, fixture, reason)
}

// with returns a copy of m with key set to value.
func with(m map[string]any, key string, value any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	out[key] = value
	return out
}

// without returns a copy of m with key removed.
func without(m map[string]any, key string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		if k != key {
			out[k] = v
		}
	}
	return out
}

const stopLineSentence = "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."

func systemLineFixture() map[string]any {
	return map[string]any{
		"line_id": "sl-1", "line_type": "warning", "text": stopLineSentence,
		"min_level": "normal", "created_at": "2026-01-05T09:00:00Z",
	}
}

func TestChatLineContract_SystemLine(t *testing.T) {
	line := systemLineFixture()
	bothCopies(t, "SystemLine", line, true, "")
	for _, lineType := range []string{"info", "warning", "error", "resolved", "needs_you"} {
		bothCopies(t, "SystemLine", with(line, "line_type", lineType), true, "")
	}
	bothCopies(t, "SystemLine", with(line, "min_level", "verbose"), true, "")

	for _, field := range []string{"line_id", "line_type", "text", "min_level", "created_at"} {
		bothCopies(t, "SystemLine", without(line, field), false, field+" is required")
	}
	bothCopies(t, "SystemLine", with(line, "line_type", "notice"), false, "not a line type of §7.5")
	bothCopies(t, "SystemLine", with(line, "min_level", "debug"), false, "a line is never Debug-only")
	bothCopies(t, "SystemLine", with(line, "text", ""), false, "a line has its final wording")
	bothCopies(t, "SystemLine", with(line, "colour", "red"), false, "no undeclared field")
}

func TestChatLineContract_SystemLineFrame(t *testing.T) {
	live := map[string]any{"type": "system_line", "session_id": "sess-1", "seq": 4, "line": systemLineFixture()}
	bothCopies(t, "SystemLineFrame", live, true, "")

	history := without(with(live, "history_origin", map[string]any{"position": "hp1_" + strings.Repeat("a", 43)}), "seq")
	bothCopies(t, "SystemLineFrame", history, true, "")

	// DS-FRAME row 11: a historical copy without history_origin is invalid.
	bothCopies(t, "SystemLineFrame", without(live, "seq"), false, "no seq and no history_origin")
	bothCopies(t, "SystemLineFrame", without(live, "line"), false, "line is required")
	bothCopies(t, "SystemLineFrame", without(live, "session_id"), false, "session_id is required")
	bothCopies(t, "SystemLineFrame", with(live, "type", "system"), false, "the frame type is system_line")

	mustPassAsyncAPI(t, "WsFrameType", "system_line")
}

func retryFrameFixture() map[string]any {
	return map[string]any{
		"type": "provider_retry", "session_id": "sess-1", "turn_id": "turn-1",
		"provider": "openrouter", "model": "deepseek/deepseek-v4.1-flash",
		"retry_at": "2026-01-05T09:00:08Z", "retry_after_seconds": 8, "sent_at": "2026-01-05T09:00:00Z",
		"attempt": 2, "max_attempts": 5, "error_code": "network", "seq": 7,
		"text": "I can't reach OpenRouter: connection refused.",
	}
}

func TestChatLineContract_ProviderRetryFrame(t *testing.T) {
	frame := retryFrameFixture()
	bothCopies(t, "ProviderRetryFrame", frame, true, "")
	full := with(with(with(frame, "reason", "connection_refused"), "http_status", 503), "provider_says", "upstream unavailable")
	bothCopies(t, "ProviderRetryFrame", full, true, "")
	bothCopies(t, "ProviderRetryFrame", with(frame, "text", strings.Repeat("a", 4096)), true, "")

	// DS-FRAME row 17 and §7.4: text is required, 1 to 4,096 characters.
	bothCopies(t, "ProviderRetryFrame", without(frame, "text"), false, "text is required")
	bothCopies(t, "ProviderRetryFrame", with(frame, "text", ""), false, "text is not empty")
	bothCopies(t, "ProviderRetryFrame", with(frame, "text", strings.Repeat("a", 4097)), false, "text is at most 4,096")
	bothCopies(t, "ProviderRetryFrame", with(frame, "provider_says", strings.Repeat("a", 2001)), false, "provider_says is at most 2,000")
}

func fallbackFrameFixture() map[string]any {
	return map[string]any{
		"type": "provider_fallback", "session_id": "sess-1", "turn_id": "turn-1",
		"answered_model": "mock-model-b", "unavailable_model": "mock-model-a",
		"unavailable_code": "rate_limited", "seq": 9,
		"text": "mock-model-a is busy, so mock-model-b answered this reply.",
	}
}

func TestChatLineContract_ProviderFallback(t *testing.T) {
	frame := fallbackFrameFixture()
	quoted := with(with(frame, "provider_says", "Rate limit exceeded"), "failure_class", "api")
	bothCopies(t, "ProviderFallbackFrame", quoted, true, "")
	// DS-FRAME row 18: text is required.
	bothCopies(t, "ProviderFallbackFrame", without(frame, "text"), false, "text is required")
	bothCopies(t, "ProviderFallbackFrame", with(quoted, "failure_class", "unknown"), false, "failure_class is network or api")

	note := map[string]any{
		"type": "replay_provider_fallback", "session_id": "sess-1", "entry_id": "e-1",
		"timestamp": "2026-01-05T09:00:00Z", "message": "mock-model-a is busy, so mock-model-b answered this reply.",
		"provider_says": "Rate limit exceeded", "failure_class": "api",
	}
	bothCopies(t, "ProviderFallbackNote", note, true, "")
	bothCopies(t, "ProviderFallbackNote", with(note, "failure_class", "unknown"), false, "failure_class is network or api")
}

func llmErrorFixture() map[string]any {
	return map[string]any{
		"code": "network", "message": "I can't reach OpenRouter: connection refused.", "retryable": true,
		"provider_says": "upstream connect error", "failure_class": "network", "message_assembled": true,
	}
}

func TestChatLineContract_LLMError(t *testing.T) {
	live := with(llmErrorFixture(), "facts", map[string]any{
		"provider": "OpenRouter", "model": "deepseek/deepseek-v4.1-flash", "http_status": 503, "host": "openrouter.ai",
	})
	bothCopies(t, "LLMError", live, true, "")

	// DS-FRAME row 19: the removed trust flag is refused (renamed, no alias).
	bothCopies(t, "LLMError", with(live, "provider_message", true), false, "provider_message was renamed message_assembled")
	bothCopies(t, "LLMError", with(live, "failure_class", "unknown"), false, "failure_class is network or api")
	bothCopies(t, "LLMError", with(live, "provider_says", strings.Repeat("a", 2001)), false, "provider_says is at most 2,000")
	bothCopies(t, "LLMError", with(live, "facts", map[string]any{"host": strings.Repeat("h", 254)}), false, "host is at most 253")

	// §7.4: replay carries provider_says, failure_class, facts.host and
	// message_assembled; detail, facts.http_status and facts.request_id stay
	// live-only.
	replay := with(llmErrorFixture(), "facts", map[string]any{"host": "openrouter.ai"})
	bothCopies(t, "LLMErrorReplay", replay, true, "")
	bothCopies(t, "LLMErrorReplay", with(replay, "provider_message", true), false, "provider_message was renamed")
	bothCopies(t, "LLMErrorReplay", with(replay, "detail", "HTTP 503"), false, "detail stays live-only")
	bothCopies(t, "LLMErrorReplay", with(replay, "facts", map[string]any{"http_status": 503}), false, "http_status stays live-only")
	bothCopies(t, "LLMErrorReplay", with(replay, "facts", map[string]any{"request_id": "r-1"}), false, "request_id stays live-only")
}

func TestChatLineContract_MessageSystemLine(t *testing.T) {
	message := map[string]any{
		"id": "m-1", "timestamp": "2026-01-05T09:00:00Z", "agent_id": "mia",
		"type": "system", "system_subtype": "system_line", "system_line": systemLineFixture(),
	}
	mustPassComponent(t, "Message", message)
	mustFailComponent(t, "Message", with(message, "system_line", without(systemLineFixture(), "text")), "the line keeps its shape in history")
}

func TestChatLineContract_ConnectionOutageReport(t *testing.T) {
	report := map[string]any{
		"report_id": "8f14e45f-ceea-4123-9e7a-1234567890ab", "kind": "server_unreachable",
		"started_at": "2026-01-05T09:00:00Z", "last_confirmed_at": "2026-01-05T08:59:59Z",
		"ended_at": "2026-01-05T09:00:40Z", "reconnect_attempts": 3, "page_reloaded": false,
	}
	mustPassComponent(t, "ConnectionOutageReport", report)
	mustPassComponent(t, "ConnectionOutageReport", with(report, "kind", "offline"))
	for _, field := range []string{"report_id", "kind", "started_at", "last_confirmed_at", "ended_at", "reconnect_attempts", "page_reloaded"} {
		mustFailComponent(t, "ConnectionOutageReport", without(report, field), field+" is required")
	}
	mustFailComponent(t, "ConnectionOutageReport", with(report, "kind", "wifi_off"), "not an outage kind")
	mustFailComponent(t, "ConnectionOutageReport", with(report, "reconnect_attempts", -1), "attempts are not negative")
	mustFailComponent(t, "ConnectionOutageReport", with(report, "report_id", "abc"), "report_id is a UUID")
	mustFailComponent(t, "ConnectionOutageReport", with(report, "note", "user text"), "no free-text field")
}
