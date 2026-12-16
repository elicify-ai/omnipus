package agent

// Oracle: issue #2181 B12 and the CA ruling of 16 Dec 12:32Z: the wait
// sentence ("The provider call waited N <unit>.") is the LAST timed-out
// call's wait, not the first call's and not the sum. The shared fixtures time
// the primary and the fallback at the same 1 s, so a first-versus-last scan
// cannot be told apart there. This leaf gives the two attempts different
// operator request_timeouts (primary 1 s, fallback 2 s) and requires the
// rendered chat wait to be the fallback's. Only the provider HTTP boundary is
// scripted, as in the rest of the f3 family.

import (
	"net/http"
	"strings"
	"testing"
)

func TestIssue2181F3LastWait(t *testing.T) {
	t.Run("Q4_wait_is_last_attempt_not_first", issue2181F3LastWaitAsymmetric)
	t.Run("Q4_wait_is_last_attempt_not_max_or_sum", issue2181F3LastWaitReversed)
}

// issue2181F3LastWaitReversed makes the LAST attempt the shorter one
// (primary 2 s, fallback 1 s). A first scan reads 2 s, a max scan 2 s and a
// sum 3 s; only the true last-attempt wait reads 1 second.
func issue2181F3LastWaitReversed(t *testing.T) {
	stall := func(_ http.ResponseWriter, r *http.Request, _ map[string]any, _ int) { <-r.Context().Done() }
	primary, primaryURL := issue2181F3Endpoint(t, stall)
	backup, backupURL := issue2181F3Endpoint(t, stall)
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 1)
	cfg := f.al.cfg
	if len(cfg.Providers) != 2 {
		t.Fatalf("premise: fixture configured %d provider rows, want 2", len(cfg.Providers))
	}
	cfg.Providers[0].RequestTimeout = 2
	cfg.Providers[1].RequestTimeout = 1
	agent := f.rt.ts.agent
	agent.storeProviderPoolBuild(buildProviderPool(cfg, f.rt.activeCandidates, agent.ID))
	f.rt.activeProvider, f.rt.providerSelectionErr = agent.providerForTurnCandidate(f.rt.activeCandidates[0], false)
	if f.rt.providerSelectionErr != nil {
		t.Fatalf("premise: primary route unavailable after rebuild: %v", f.rt.providerSelectionErr)
	}
	f.rf.response, f.rf.err = f.rt.callProviderOnce(f.rf.callMessages, nil)
	if f.rf.err == nil || f.rf.response != nil || len(primary.snapshot()) != 1 || len(backup.snapshot()) != 1 {
		t.Fatalf("premise: response=%+v err=%v primary=%d fallback=%d; want both attempts timed out once",
			f.rf.response, f.rf.err, len(primary.snapshot()), len(backup.snapshot()))
	}
	payload, entry := issue2181F3Notice(t, f)
	const wantWait = "The provider call waited 1 second."
	for surface, text := range map[string]string{"live chat error": payload.Message, "saved chat line": entry.Content} {
		if !strings.Contains(text, wantWait) {
			t.Errorf("Q4/B12: %s must report the LAST (fallback, 1 s) call's wait %q; got %q", surface, wantWait, text)
		}
		if strings.Contains(text, "waited 2 seconds") || strings.Contains(text, "waited 3 seconds") {
			t.Errorf("Q4/B12: %s carries the first/max (2 s) or summed (3 s) wait instead of the last call's; got %q", surface, text)
		}
	}
}

func issue2181F3LastWaitAsymmetric(t *testing.T) {
	stall := func(_ http.ResponseWriter, r *http.Request, _ map[string]any, _ int) { <-r.Context().Done() }
	primary, primaryURL := issue2181F3Endpoint(t, stall)
	backup, backupURL := issue2181F3Endpoint(t, stall)
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 1)

	// Give the fallback route its own, longer request_timeout (2 s) and
	// rebuild the provider routes through the real pool constructor.
	cfg := f.al.cfg
	if len(cfg.Providers) != 2 {
		t.Fatalf("premise: fixture configured %d provider rows, want 2 (primary + fallback)", len(cfg.Providers))
	}
	cfg.Providers[0].RequestTimeout = 1
	cfg.Providers[1].RequestTimeout = 2
	agent := f.rt.ts.agent
	agent.storeProviderPoolBuild(buildProviderPool(cfg, f.rt.activeCandidates, agent.ID))
	f.rt.activeProvider, f.rt.providerSelectionErr = agent.providerForTurnCandidate(f.rt.activeCandidates[0], false)
	if f.rt.providerSelectionErr != nil {
		t.Fatalf("premise: primary route unavailable after rebuild: %v", f.rt.providerSelectionErr)
	}

	f.rf.response, f.rf.err = f.rt.callProviderOnce(f.rf.callMessages, nil)
	if f.rf.err == nil || f.rf.response != nil || len(primary.snapshot()) != 1 || len(backup.snapshot()) != 1 {
		t.Fatalf("premise: response=%+v err=%v primary=%d fallback=%d; want both attempts timed out once",
			f.rf.response, f.rf.err, len(primary.snapshot()), len(backup.snapshot()))
	}
	payload, entry := issue2181F3Notice(t, f)

	// The fallback (last) attempt ran 2 s; the primary ran 1 s. The chat
	// error must say 2 seconds and must not carry the primary's 1 second.
	const wantWait = "The provider call waited 2 seconds."
	if !strings.Contains(payload.Message, wantWait) {
		t.Errorf("Q4/B12: live chat error must report the LAST (fallback, 2 s) call's wait %q; got %q", wantWait, payload.Message)
	}
	if strings.Contains(payload.Message, "waited 1 second") {
		t.Errorf("Q4/B12: live chat error carries the FIRST (primary, 1 s) call's wait; got %q", payload.Message)
	}
	if !strings.Contains(entry.Content, wantWait) || strings.Contains(entry.Content, "waited 1 second") {
		t.Errorf("Q4/B12: saved chat line must carry the last call's wait %q and not the primary's; got %q", wantWait, entry.Content)
	}
}
