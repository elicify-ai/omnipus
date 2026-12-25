/**
 * assemble_provider_message_test.go — provider-messages spec RED tests:
 * TDD rows 7 (A-5), 10b (C-16/MAJ-110 identity → template), 13 (DG-8),
 * 11 (C-13/MAJ-001/MAJ-104 transcript), AU-2 (identity-absent → catalogue).
 *
 * Oracles come from the SPEC ONLY:
 *   - §6: the terminal rate_limited sentence is
 *     "{provider} is busy right now. You can retry the turn." — the LIVE line
 *     ("Retrying automatically in {countdown}") is CLIENT-assembled and must
 *     never exist in a server catalogue (A-5, C-1).
 *   - C-16/MAJ-110: the template's {provider} is the FAILING ATTEMPT's
 *     identity — a chain that skipped the primary and failed on the fallback
 *     names the FALLBACK (FailoverError.Provider/Model, populated by the real
 *     FallbackChain.Execute from the run closure — no HandleErrorResponse
 *     change). Identity-absent errors keep the facts-absent catalogue copy
 *     (AU-2), which must itself be unchanged.
 *   - DG-8 (row 13): the channel-reply translator renders the same
 *     facts-aware sentence.
 *   - C-13/MAJ-001/MAJ-104 (row 11): the assembled sentence persists in the
 *     transcript (trusted-set extension) — never replaced by
 *     defaultUserMessage(code) — and the persisted entry carries the
 *     provider_message subtype (the flag half is BLOCKED: no field exists
 *     on the persisted shape yet; see the placeholder test).
 *
 * COMPILE-RED (CodeQuotaBilling) plus ASSERTION-RED (template substitution
 * and transcript persistence do not exist yet).
 */

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// boundaryErr builds the error a provider HTTP boundary produces, via the
// real HandleErrorResponse.
func boundaryErr(t *testing.T, status int, body string) error {
	t.Helper()
	header := http.Header{"Content-Type": []string{"application/json"}}
	resp := &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	err := common.HandleErrorResponse(resp, "https://api.example.com")
	if err == nil {
		t.Fatalf("HandleErrorResponse returned nil for status %d", status)
	}
	return err
}

// exhaustedFromChain drives the REAL FallbackChain.Execute: primary skipped
// via a pre-set cooldown, fallback failing with the given status/body, both
// candidates then exhausted. Returns the exhaustion error.
func exhaustedFromChain(t *testing.T, failStatus int, failBody string) error {
	t.Helper()
	ct := providers.NewCooldownTracker()
	ct.MarkFailure(providers.ModelKey("openrouter", "model-a"), providers.FailoverRateLimit)
	fc := providers.NewFallbackChain(ct)
	failErr := boundaryErr(t, failStatus, failBody)
	_, err := fc.Execute(context.Background(),
		[]providers.FallbackCandidate{
			{Provider: "openrouter", Model: "model-a"},
			{Provider: "anthropic", Model: "claude-x"},
		},
		func(ctx context.Context, provider, model string) (*providers.LLMResponse, error) {
			return nil, failErr
		})
	return err
}

// ── Row 7 (A-5): terminal line in the catalogue, live line client-only ─────

func TestCatalogue_TerminalLineOnly_A5(t *testing.T) {
	// Exact §6 terminal sentence.
	if got, want := generated.LLMErrorProviderMessages["rate_limited"], "{provider} is busy right now. You can retry the turn."; got != want {
		t.Fatalf("terminal rate_limited provider_message = %q, want %q (§6, A-5)", got, want)
	}
	// The live retry line is CLIENT-assembled (C-1/C-15): no server entry may
	// carry it.
	for code, tmpl := range generated.LLMErrorProviderMessages {
		if strings.Contains(tmpl, "Retrying automatically") {
			t.Fatalf("catalogue entry %q carries the live retry line %q — that line is client-assembled from provider_retry facts (A-5/C-1)", code, tmpl)
		}
		if strings.Contains(tmpl, "{countdown}") {
			t.Fatalf("catalogue entry %q carries {countdown} — a client-side slot that must never exist server-side (A-5)", code)
		}
	}
}

// ── Row 10b (C-16/MAJ-110): the failing attempt's provider names the line ──

func TestTemplate_SubstitutesFailingAttemptProvider_C16(t *testing.T) {
	// The chain skips the cooling primary; the FALLBACK attempt (anthropic)
	// is the failing one — C-16 says the line names IT, never the primary.
	// The provider's words are known here, so the line quotes them, masked
	// (notifications spec §13.2, S-50).
	cases := []struct {
		name  string
		key   string   // the key as the provider echoes it
		shown []string // what the quoted words may show in its place
	}{
		// A whole key never appears: the token is replaced as one (§15.1
		// M4/M5; the key is DS-SEC row 1).
		{"a whole key", "sk-proj-abcdEFGH1234", []string{"[redacted]"}},
		// Accepted known limit (notifications-1604-landing2-spec.md §3.4): an
		// echo that arrives already partly starred may keep its unstarred last
		// characters. Masking the whole token stays valid too.
		{"a partly starred echo", "sk-proj-****abcd", []string{"[redacted]", "[redacted]****abcd"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := exhaustedFromChain(t, 401,
				`{"error":{"message":"Incorrect API key provided: `+tc.key+`"}}`)
			llm := TranslateTurnError(err)
			if llm.Code != CodeProviderAuthFailed {
				t.Fatalf("code = %q, want %q", llm.Code, CodeProviderAuthFailed)
			}
			// AU-3: the key prefix from the body never reaches the message.
			if strings.Contains(llm.Message, "sk-proj") {
				t.Fatalf("message leaks the key: %q (AU-3/C-19)", llm.Message)
			}
			want := make([]string, 0, len(tc.shown))
			for _, shown := range tc.shown {
				want = append(want, providers.DisplayName("anthropic")+
					` rejected the API key: "Incorrect API key provided: `+shown+`". Update the key in Settings → Providers.`)
			}
			if !slices.Contains(want, llm.Message) {
				t.Fatalf("message = %q, want the quoted line naming the failing attempt's provider, one of %q (C-16/MAJ-110)", llm.Message, want)
			}
		})
	}
}

// ── Row 13 (DG-8): the channel-reply translator is facts-aware ─────────────

func TestChannelReplyTranslator_FactsAware_DG8(t *testing.T) {
	err := exhaustedFromChain(t, 402,
		`{"error":{"message":"insufficient credits"}}`)
	llm := TranslateTurnError(err)
	if llm.Code != CodeQuotaBilling {
		t.Fatalf("code = %q, want %q (DG-8, B-1 scenario)", llm.Code, CodeQuotaBilling)
	}
	// Both candidates failed billing; the last failing attempt is the
	// fallback (anthropic) — the sentence names it and quotes its words
	// (notifications spec §13.2, the provider-words form).
	name := providers.DisplayName("anthropic")
	want := name + ` says your account is out of credit: "insufficient credits". Top up your ` +
		name + ` account, or switch to another provider.`
	if llm.Message != want {
		t.Fatalf("message = %q, want the quoted sentence naming the failing attempt: %q (DG-8/C-16)", llm.Message, want)
	}
	if llm.Retryable {
		t.Fatal("retryable = true, want false (B-1: no auto-retry for billing)")
	}
}

// ── AU-2: identity absent → facts-absent catalogue copy, unchanged ─────────

func TestIdentityAbsent_CatalogueCopyUnchanged_AU2(t *testing.T) {
	// A bare boundary error carries no FailoverError wrapper → no provider
	// identity → the facts-absent CATALOGUE sentence must render.
	err := boundaryErr(t, 402, `{"error":{"message":"insufficient credits"}}`)
	llm := TranslateTurnError(err)
	if llm.Code != CodeQuotaBilling {
		t.Fatalf("code = %q, want %q (AU-2: the code is still the verdict)", llm.Code, CodeQuotaBilling)
	}
	want := generated.LLMErrorUserMessages["quota_billing"]
	if llm.Message != want {
		t.Fatalf("message = %q, want the unchanged facts-absent catalogue copy %q (AU-2)", llm.Message, want)
	}
}

// ── Row 11 (C-13/MAJ-001): the assembled sentence persists ─────────────────

func TestTranscript_KeepsAssembledSentence_C13(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
	if err != nil {
		t.Fatalf("NewUnifiedStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	meta, err := store.NewSession(session.SessionTypeChat, "web", "main")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	ts := &turnState{
		turnID:              "turn-pm-1",
		agentID:             "main",
		transcriptSessionID: meta.ID,
		transcriptStore:     store,
	}

	assembled := templateWith("quota_billing", "openrouter")
	ts.writeErrorTranscriptWithAbandonment("error", "provider", assembled, CodeQuotaBilling, false)

	entries, err := store.ReadTranscript(meta.ID)
	if err != nil {
		t.Fatalf("ReadTranscript: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && e.Status == "error" {
			found = true
			if e.Content != assembled {
				t.Fatalf("persisted content = %q, want the assembled sentence %q (MAJ-001: the provider-named sentence persists, never defaultUserMessage)", e.Content, assembled)
			}
			if e.ErrorCode != string(CodeQuotaBilling) {
				t.Fatalf("persisted error_code = %q, want %q", e.ErrorCode, string(CodeQuotaBilling))
			}
		}
	}
	if !found {
		t.Fatal("no persisted error entry found — the assembled sentence was not written to the transcript (C-13)")
	}
}

// ── MAJ-104's persistence half — the real assertions ────────────────────────
//
// GREEN's seam: session.TranscriptEntry.ProviderMessage (daypartition.go) is
// the persisted marker; persistErrorTranscript sets it (the stage=="provider"
// belt, or the re-derived llm.ProviderMessage), and the replay path
// (pkg/gateway/replay.go::buildReplayErrorFrame) round-trips it — the
// gateway half of the round-trip is asserted in provider_messages_frames_test.go.
func TestTranscript_ProviderMessageSubtypePersisted_MAJ104(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
	if err != nil {
		t.Fatalf("NewUnifiedStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	meta, err := store.NewSession(session.SessionTypeChat, "web", "main")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	ts := &turnState{
		turnID:              "turn-pm-2",
		agentID:             "main",
		transcriptSessionID: meta.ID,
		transcriptStore:     store,
	}

	assembled := templateWith("quota_billing", "openrouter")

	t.Run("provider-stage entry persists provider_message=true", func(t *testing.T) {
		assertProviderStageEntryPersistsMAJ104(t, ts, store, meta.ID, assembled)
	})

	t.Run("own-limiter rate_limited row persists provider_message=false", func(t *testing.T) {
		// Mirrors loop.go's own-limiter write: appendClassifiedError with
		// kind=rate_limit, stage=rate_limit — the trusted path whose content
		// is the friendly own-limiter copy, never an assembled sentence.
		limiterMsg := "rate_limit: policyRule (retry after 30s)"
		ts.appendClassifiedError(EventKindRateLimit.String(), "rate_limit", LLMError{
			Code:    CodeAgentRequestLimit,
			Message: limiterMsg,
		})

		entries, err := store.ReadTranscript(meta.ID)
		if err != nil {
			t.Fatalf("ReadTranscript: %v", err)
		}
		found := false
		for _, e := range entries {
			if e.Type == session.EntryTypeSystem && e.Status == "error" && e.ErrorCode == string(CodeAgentRequestLimit) {
				found = true
				if e.Content != limiterMsg {
					t.Fatalf("content = %q, want %q (RG-2 oracle)", e.Content, limiterMsg)
				}
				if e.ProviderMessage {
					t.Fatal("own-limiter row persisted provider_message=true — the SPA would render it through the trust gate instead of catalogue copy (RG-2/MAJ-104)")
				}
			}
		}
		if !found {
			t.Fatal("no persisted agent_request_limit entry found")
		}
	})

	t.Run("persistence round-trips the flag through the transcript JSON", func(t *testing.T) {
		entries, err := store.ReadTranscript(meta.ID)
		if err != nil {
			t.Fatalf("ReadTranscript: %v", err)
		}
		// The JSONL is the persisted truth: marshal/unmarshal the entry the
		// replay path reads and confirm the marker survives the storage
		// format itself.
		roundTripped := 0
		for _, e := range entries {
			if e.Type != session.EntryTypeSystem || e.Status != "error" {
				continue
			}
			b, err := json.Marshal(e)
			if err != nil {
				t.Fatalf("Marshal entry: %v", err)
			}
			var back session.TranscriptEntry
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatalf("Unmarshal entry: %v", err)
			}
			if back.ProviderMessage != e.ProviderMessage {
				t.Fatalf("flag did not survive the persistence round-trip: wrote %v, read %v (wire key provider_message)",
					e.ProviderMessage, back.ProviderMessage)
			}
			if e.ProviderMessage {
				roundTripped++
			}
		}
		if roundTripped == 0 {
			t.Fatal("no provider_message=true entry exercised the round-trip — the first subtest's entry is missing")
		}
	})

	// Gate finding F7 negative: a provider-STAGE write whose LLMError never
	// carried a provider sentence must NOT be flagged — the old
	// `|| stage == "provider"` trust bit flagged these. Mirrors the pre-turn
	// provider-gate refusal (loop_run_turn.go): stage "provider", but a
	// local configuration verdict with no provider identity or sentence.
	t.Run("provider-stage write without a provider sentence stays unflagged", func(t *testing.T) {
		gateMsg := "the agent has no configured provider. Configure one in Settings."
		ts.appendClassifiedError(EventKindError.String(), "provider", LLMError{
			Code:            CodeNeedsProvider,
			Message:         gateMsg,
			ProviderMessage: false,
		})
		entries, err := store.ReadTranscript(meta.ID)
		if err != nil {
			t.Fatalf("ReadTranscript: %v", err)
		}
		found := false
		for _, e := range entries {
			if e.Type == session.EntryTypeSystem && e.Status == "error" && e.ErrorCode == string(CodeNeedsProvider) {
				found = true
				if e.ProviderMessage {
					t.Fatalf("provider_message = true for a non-provider-sentence entry — the stage string must not flag it (gate finding F7)")
				}
			}
		}
		if !found {
			t.Fatal("no persisted needs_provider entry found")
		}
	})
}

func assertProviderStageEntryPersistsMAJ104(t *testing.T, ts *turnState, store *session.UnifiedStore, sessionID, assembled string) {
	t.Helper()
	// Rewritten for gate finding F7: the flag no longer comes from the
	// stage string; it is threaded from the caller's already-classified
	// LLMError — exactly the shape loop_run_turn_response.go's LLM-failure
	// write passes (TranslateTurnError sets ProviderMessage when identity
	// was present and the Section-6 sentence was assembled).
	ts.appendClassifiedError(EventKindError.String(), "provider", LLMError{
		Code:            CodeQuotaBilling,
		Message:         assembled,
		ProviderMessage: true,
	})

	entries, err := store.ReadTranscript(sessionID)
	if err != nil {
		t.Fatalf("ReadTranscript: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && e.Status == "error" && e.ErrorCode == string(CodeQuotaBilling) {
			found = true
			if e.Content != assembled {
				t.Fatalf("content = %q, want %q (MAJ-001)", e.Content, assembled)
			}
			if !e.ProviderMessage {
				t.Fatal("persisted provider_message = false, want true — the assembled-sentence marker must survive persistence (MAJ-104/C-14)")
			}
		}
	}
	if !found {
		t.Fatal("no persisted quota_billing error entry found")
	}
}
