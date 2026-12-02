// notifications_system_lines_contract_test.go — landing-2 contract fixtures
// (T-48; spec docs/internal/specs/notifications-spec.md a194b2d98 §7.4 table,
// §7.5, §7.6, §20.1 DS-FRAME rows 11 and 17–19). Sibling of the landing-1
// centre fixture test in this package.
//
// Contract-first (Hard Constraint #8): WP-0 for landing 2 has not run, so the
// generated types these fixtures validate do not exist yet. The probe below is
// the RED gate — until `scripts/gen-contracts.sh` emits them, the tests fail
// with BLOCKED naming every missing generated symbol and the schema yaml that
// must declare it. The fixture matrix behind the probe is written from the
// spec's shapes (never from code) with raw JSON values, so this file compiles
// today and the fixtures run as soon as the types land.
package generated

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// landing2GeneratedTypes lists every generated symbol landing 2 needs and the
// contract file that must declare it (§7.4 table, §7.5).
var landing2GeneratedTypes = []struct{ symbol, schema string }{
	{"type SystemLine struct", "contracts/components/schemas/SystemLine.yaml (new — §7.5 content table)"},
	{"type SystemLineAction struct", "contracts/components/schemas/SystemLine.yaml (action, §7.6 required ids)"},
	{"type SystemLineFrame struct", "contracts/components/schemas/SystemLineFrame.yaml (new) + the asyncapi frame oneOf"},
	{"WsFrameTypeSystemLine", "contracts/asyncapi.yaml WsFrameType enum gains system_line (§7.4 last row)"},
	{"ProviderSays", "LLMError.yaml provider_says (≤ 2,000 bytes, persisted + replayed); also ProviderRetryFrame, ProviderFallbackFrame, ProviderFallbackNote, Message"},
	{"FailureClass", "LLMError.yaml failure_class enum network|api; also ProviderRetryFrame, ProviderFallbackFrame, ProviderFallbackNote, Message"},
	{"MessageAssembled", "LLMError.yaml message_assembled (replaces provider_message — greenfield, no alias §7.4); also LLMErrorReplay.yaml and ReplayErrorPayload/ReplayErrorFrame"},
	{"ProviderRetryFrame", "ProviderRetryFrame.yaml new required text 1…4,096 (DS-FRAME 17, R2-MAJ-006)"},
	{"ProviderFallbackFrame", "ProviderFallbackFrame.yaml new required text (DS-FRAME 18) + its hand-synced inline copy in contracts/asyncapi.yaml"},
	{"ProviderFallbackNote", "ProviderFallbackNote.yaml new optional provider_says/failure_class + its hand-synced inline copy in contracts/asyncapi.yaml"},
}

// generatedTypeBlock returns the generated source block declaring typeName —
// "" when no generated file declares it. Tests in this package run with the
// package directory as cwd.
func generatedTypeBlock(t *testing.T, typeName string) string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("SETUP: read generated package dir: %v", err)
	}
	needle := "type " + typeName + " struct"
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", e.Name()))
		if err != nil {
			t.Fatalf("SETUP: read %s: %v", e.Name(), err)
		}
		text := string(src)
		idx := strings.Index(text, needle)
		if idx < 0 {
			continue
		}
		rest := text[idx:]
		if end := strings.Index(rest[1:], "\ntype "); end >= 0 {
			rest = rest[:end+1]
		}
		return rest
	}
	return ""
}

// requireLanding2GeneratedSymbols is the BLOCKED gate: every landing-2 wire
// symbol must exist before the fixtures can validate. It fails loudly naming
// what is missing and which schema yaml must declare it, never silently.
func requireLanding2GeneratedSymbols(t *testing.T) {
	t.Helper()
	var missing []string
	for _, want := range landing2GeneratedTypes {
		if want.symbol == "ProviderRetryFrame" || want.symbol == "ProviderFallbackFrame" || want.symbol == "ProviderFallbackNote" {
			// These three exist today; landing 2 adds fields to them. The
			// field probes below carry the RED for those.
			continue
		}
		if generatedTypeBlock(t, strings.TrimPrefix(strings.TrimPrefix(want.symbol, "type "), "WsFrameType")) == "" &&
			generatedTypeBlock(t, strings.TrimPrefix(want.symbol, "type ")) == "" {
			missing = append(missing, "  - "+want.symbol+"  ←  "+want.schema)
			continue
		}
	}
	// Field-level probes on the structs that already exist.
	if retry := generatedTypeBlock(t, "ProviderRetryFrame"); !strings.Contains(retry, `"text"`) {
		missing = append(missing, "  - ProviderRetryFrame.text (required, 1…4,096 — R2-MAJ-006)  ←  ProviderRetryFrame.yaml")
	}
	if fb := generatedTypeBlock(t, "ProviderFallbackFrame"); !strings.Contains(fb, `"text"`) {
		missing = append(missing, "  - ProviderFallbackFrame.text (required — DS-FRAME 18)  ←  ProviderFallbackFrame.yaml")
	}
	if note := generatedTypeBlock(t, "ProviderFallbackNote"); !strings.Contains(note, `"text"`) {
		missing = append(missing, "  - ProviderFallbackNote.text  ←  ProviderFallbackNote.yaml")
	}
	if llm := generatedTypeBlock(t, "LLMError"); llm != "" {
		for _, probe := range []struct{ tag, why string }{
			{`"provider_says"`, "LLMError.yaml provider_says"},
			{`"failure_class"`, "LLMError.yaml failure_class enum network|api"},
			{`"message_assembled"`, "LLMError.yaml message_assembled (replaces provider_message)"},
			{`"host"`, "LLMError.yaml facts.host (≤ 253)"},
			{`"http_status"`, "LLMError.yaml facts.http_status (live-only)"},
		} {
			if !strings.Contains(llm, probe.tag) {
				missing = append(missing, "  - LLMError field with json tag "+probe.tag+"  ←  "+probe.why)
			}
		}
		if strings.Contains(llm, `"provider_message"`) {
			missing = append(missing, "  - removal of LLMError.provider_message (replaced by message_assembled, no alias)  ←  LLMError.yaml")
		}
	}
	if len(missing) == 0 {
		return
	}
	t.Fatalf("BLOCKED: landing-2 generated wire types not implemented — required by notifications-spec §7.4/§7.5 (WP-0 contract-first has not run). Run scripts/gen-contracts.sh after adding the schemas; missing:\n%s",
		strings.Join(missing, "\n"))
}

func landing2SystemLineMap() map[string]any {
	// CA spec check 2026-12-02 17:20Z §1: the wire SystemLine is trimmed to
	// the fields its two producers use — line_id, line_type, text, min_level,
	// created_at, plus optional details. The other §7.5 fields (in_progress,
	// replaces_line_id, action, provider_says) are added when a producer
	// needs them; a frame carrying one today must FAIL validation.
	return map[string]any{
		"line_id":    "sl-1",
		"line_type":  "warning",
		"text":       "Stop did not take effect.",
		"min_level":  "normal",
		"created_at": "2026-12-02T10:00:00Z",
	}
}

// TestLanding2SystemLineContractFixtures validates the §7.5 content and
// transport shapes: one positive and one negative per new schema/field
// (§19.1 T-48), including DS-FRAME row 11.
func TestLanding2SystemLineContractFixtures(t *testing.T) {
	requireLanding2GeneratedSymbols(t)

	// §7.5: a well-formed SystemLine validates.
	mustPassAsyncAPI(t, "SystemLine", landing2SystemLineMap())

	// line_type is the closed five-value enum (R-SL-3).
	for _, bad := range []string{"fatal", "note", ""} {
		line := landing2SystemLineMap()
		line["line_type"] = bad
		mustFailAsyncAPI(t, "SystemLine", line, "line_type must be info|warning|error|resolved|needs_you, got "+bad)
	}

	// min_level is normal|verbose (R-SL-5: record lines are verbose; there
	// is no debug value — Debug shows everything Verbose shows).
	for _, bad := range []string{"debug", ""} {
		line := landing2SystemLineMap()
		line["min_level"] = bad
		mustFailAsyncAPI(t, "SystemLine", line, "min_level must be normal|verbose, got "+bad)
	}

	// text is required and non-empty (§7.5 field table).
	noText := landing2SystemLineMap()
	delete(noText, "text")
	mustFailAsyncAPI(t, "SystemLine", noText, "text is required")

	// CA trim: details is the one optional extra, legal when a producer
	// fills it.
	withDetails := landing2SystemLineMap()
	withDetails["details"] = "connection refused to 127.0.0.1"
	mustPassAsyncAPI(t, "SystemLine", withDetails)

	// CA spec check §1: the wire carries NO in_progress, replaces_line_id,
	// action or provider_says — neither of the two landing-2 lines uses them
	// (§11.2: in progress "no", action "—"). A frame with any of them fails.
	for field, value := range map[string]any{
		"in_progress":      false,
		"replaces_line_id": "sl-0",
		"action":           map[string]any{"kind": "retry_reply", "label": "Retry reply", "session_id": "s-1", "turn_id": "t-1"},
		"provider_says":    "upstream connect error",
	} {
		withField := landing2SystemLineMap()
		withField[field] = value
		mustFailAsyncAPI(t, "SystemLine", withField, "the trimmed wire SystemLine has no "+field+" field (CA 2026-12-02 17:20Z §1)")
	}

	// §7.6 line-action fixtures were removed with the CA trim: the wire
	// SystemLine has no action field in landing 2 — the required-ids-per-kind
	// rules apply when a producer that needs actions lands (the negative
	// fixtures above already refuse any action field).

	// DS-FRAME row 11: SystemLineFrame transport. A live copy carries seq; a
	// historical copy carries history_origin and no seq; a historical copy
	// without history_origin is invalid.
	frame := map[string]any{"type": "system_line", "session_id": "s-1", "seq": 7, "line": landing2SystemLineMap()}
	mustPassAsyncAPI(t, "SystemLineFrame", frame)
	historical := map[string]any{"type": "system_line", "session_id": "s-1", "line": landing2SystemLineMap(),
		"history_origin": map[string]any{"position": "cA=="}}
	mustPassAsyncAPI(t, "SystemLineFrame", historical)
	noOrigin := map[string]any{"type": "system_line", "session_id": "s-1", "line": landing2SystemLineMap()}
	mustFailAsyncAPI(t, "SystemLineFrame", noOrigin, "DS-FRAME 11: a historical copy without history_origin is invalid")
}

// TestLanding2ProviderFrameContractFixtures validates the §7.4 retry and
// fallback shapes: DS-FRAME rows 17 and 18 plus the new optional facts.
func TestLanding2ProviderFrameContractFixtures(t *testing.T) {
	requireLanding2GeneratedSymbols(t)

	retry := func() map[string]any {
		return map[string]any{
			"type": "provider_retry", "session_id": "s-1", "turn_id": "t-1",
			"provider": "openrouter", "model": "primary-m",
			"sent_at": "2026-12-02T10:00:00Z", "retry_at": "2026-12-02T10:00:08Z",
			"retry_after_seconds": 8, "attempt": 2, "max_attempts": 5,
			"error_code": "network",
			// R2-MAJ-006: the finished cause sentence WITHOUT the retry
			// clause — the browser appends the one fixed clause from the
			// typed facts.
			"text": "I can't reach OpenRouter: connection refused.",
		}
	}
	mustPassAsyncAPI(t, "ProviderRetryFrame", retry())

	noText := retry()
	delete(noText, "text")
	mustFailAsyncAPI(t, "ProviderRetryFrame", noText, "DS-FRAME 17: a retry frame without text is invalid")

	longText := retry()
	longText["text"] = strings.Repeat("x", 4097)
	mustFailAsyncAPI(t, "ProviderRetryFrame", longText, "text over 4,096 bytes is invalid")

	withFacts := retry()
	withFacts["provider_says"] = "upstream connect error"
	withFacts["failure_class"] = "network"
	withFacts["http_status"] = 502
	mustPassAsyncAPI(t, "ProviderRetryFrame", withFacts)

	fallback := func() map[string]any {
		return map[string]any{
			"type": "provider_fallback", "session_id": "s-1", "turn_id": "t-1",
			"answered_model": "final-x2", "unavailable_model": "primary-y",
			"unavailable_code": "rate_limited",
			// DS-FRAME 18: the finished note sentence, byte-identical to the
			// persisted note for that turn (§7.4).
			"text": "Answered by the Fallback model (final-x2) because primary-y was unavailable.",
		}
	}
	mustPassAsyncAPI(t, "ProviderFallbackFrame", fallback())
	fbNoText := fallback()
	delete(fbNoText, "text")
	mustFailAsyncAPI(t, "ProviderFallbackFrame", fbNoText, "DS-FRAME 18: a fallback frame without text is invalid")

	fbWithFacts := fallback()
	fbWithFacts["provider_says"] = "rate limit exceeded"
	fbWithFacts["failure_class"] = "api"
	mustPassAsyncAPI(t, "ProviderFallbackFrame", fbWithFacts)

	note := map[string]any{
		"type": "replay_provider_fallback", "session_id": "s-1", "message_id": "e-1",
		"message":       "Answered by the Fallback model (final-x2) because primary-y was unavailable.",
		"provider_says": "rate limit exceeded", "failure_class": "api",
	}
	mustPassAsyncAPI(t, "ProviderFallbackNote", note)
}

// TestLanding2LLMErrorContractFixtures validates the §7.4 LLMError changes:
// the four persisted fields, the facts additions, and DS-FRAME row 19 (the
// removed provider_message field).
func TestLanding2LLMErrorContractFixtures(t *testing.T) {
	requireLanding2GeneratedSymbols(t)

	llm := func() map[string]any {
		return map[string]any{
			"code": "provider_error", "message": "OpenRouter answered with an error.", "retryable": true,
			"message_assembled": true,
			"provider_says":     "upstream connect error",
			"failure_class":     "network",
			"facts": map[string]any{
				"provider": "openrouter", "model": "primary-m",
				"host": "127.0.0.1", "http_status": 502,
			},
		}
	}
	mustPassAsyncAPI(t, "LLMError", llm())

	// DS-FRAME row 19: provider_message was removed greenfield — carrying it
	// is invalid, there is no alias.
	withRemoved := llm()
	withRemoved["provider_message"] = true
	mustFailAsyncAPI(t, "LLMError", withRemoved, "DS-FRAME 19: provider_message was removed; message_assembled replaced it")

	// provider_says is capped at 2,000 bytes (§7.4).
	overlong := llm()
	overlong["provider_says"] = strings.Repeat("x", 2001)
	mustFailAsyncAPI(t, "LLMError", overlong, "provider_says over 2,000 bytes is invalid")

	// failure_class is the closed network|api enum (absent for non-provider
	// codes and unknown).
	badClass := llm()
	badClass["failure_class"] = "disk"
	mustFailAsyncAPI(t, "LLMError", badClass, "failure_class must be network|api")

	// facts.host is bounded by the hostname length limit (≤ 253).
	badHost := llm()
	facts := badHost["facts"].(map[string]any)
	facts["host"] = strings.Repeat("h", 254)
	mustFailAsyncAPI(t, "LLMError", badHost, "facts.host over 253 characters is invalid")

	// The replay twin carries the same persisted fields (§7.4 ReplayError
	// row) and stays live-only-field free.
	replay := map[string]any{
		"code": "provider_error", "message": "OpenRouter answered with an error.", "retryable": true,
		"message_assembled": true, "provider_says": "upstream connect error", "failure_class": "network",
	}
	mustPassAsyncAPI(t, "LLMErrorReplay", replay)
	withLive := replay
	withLive["detail"] = "opaque diagnostics"
	mustFailAsyncAPI(t, "LLMErrorReplay", withLive, "detail stays live-only; the replay shape refuses it")
}
