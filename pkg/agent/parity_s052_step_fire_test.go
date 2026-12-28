// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s052_step_fire_test.go — the whole-program rows of FR-052, the second
// step of a sign-in: the real loop, the real card machinery and the real
// browser (Chrome) against the shared page server's sign-in pages; the model
// is a script (the parity fire fixture). Every test is named after its row.
//
// Oracle: browser-agent-parity-spec.md, FR-052 and the S-052 table, whose
// expected values are quoted from there — never read off the program.
//
//	S-052.1  happy   /code after the password — one card with site, agent and
//	                 the agent's words; the page got the code; "filled" and
//	                 M-110 in the result; same turn; page loaded once;
//	                 /account shows "Hello Mia".
//	...
//	(The per-test comment quotes its row.)

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// step52World bundles what every row needs: the fired loop, the page server,
// the site string the cards and results name, the program log capture and the
// audit reader.
type step52World struct {
	w         *parityFireWorld
	pages     *browserpages.Server
	site      string
	logBuf    *raceFreeLogBuffer
	readAudit func() []map[string]any
}

// step52Start builds the world for one row: Auto-approve on (a person is in
// the chat and answers the cards, so the browser grants are plain allows),
// the browser and card tools allowed, the audit reader and the log capture.
func step52Start(t *testing.T) *step52World {
	return step52StartLimit(t, 0)
}

// step52StartLimit is step52Start with the answer limit a row sets: how long
// a card waits for a person (0 keeps the default).
func step52StartLimit(t *testing.T, answerLimitSeconds int) *step52World {
	t.Helper()
	pages := browserpages.Start(t)
	e := &step52World{w: newParityFireLoopLimit(t, true, answerLimitSeconds), pages: pages}
	e.site = parityFireSite(pages)
	e.logBuf = parityFireLogCapture(t)
	step52ProgramLog(t)
	e.readAudit = parityS022Audit(t, e.w.al)
	e.w.allow(t, "browser_navigate", "browser_type", "browser_click",
		"browser_get_text", "browser_wait", "request_secret")
	return e
}

// step52ProgramLog writes the program's main log on its most detailed level to where
// an installation has it. logBuf holds only what goes through slog; step52SweepHome
// searches this file with all the others.
func step52ProgramLog(t *testing.T) {
	t.Helper()
	before := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	require.NoError(t, logger.EnableFileLogging(filepath.Join(os.Getenv("HOME"), "logs", "gateway.log")))
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(before)
	})
}

// step52Owner is the owner string the card registry answers under for one
// chat session.
func step52Owner(t *testing.T, e *step52World, sessionID string) string {
	t.Helper()
	ictx, err := e.w.al.GetSessionStore().ResolveInteractionContext(sessionID)
	require.NoError(t, err, "the chat session's ancestry resolves")
	return ictx.Owner
}

// step52Snapshot reads the session's card records from the registry.
func step52Snapshot(t *testing.T, e *step52World, sessionID string) []gen.SessionStateSecretRequest {
	t.Helper()
	return e.w.al.SecretRequests().Snapshot(step52Owner(t, e, sessionID), sessionID)
}

// step52WaitCard waits until one pending sign-in-step card stands for the
// session and returns its record. The card is raised by the waiting call on
// the session worker, so the test polls the registry the way a person's chat
// does.
func step52WaitCard(t *testing.T, e *step52World, sessionID string) gen.SessionStateSecretRequest {
	t.Helper()
	var rec gen.SessionStateSecretRequest
	require.Eventually(t, func() bool {
		for _, r := range step52Snapshot(t, e, sessionID) {
			if r.State == "pending" && r.Recipient.Kind == "website_step" {
				rec = r
				return true
			}
		}
		return false
	}, 30*time.Second, 25*time.Millisecond, "the sign-in step card is pending")
	return rec
}

// step52State reads one card's state by request id.
func step52State(t *testing.T, e *step52World, sessionID, requestID string) string {
	t.Helper()
	for _, r := range step52Snapshot(t, e, sessionID) {
		if r.RequestId == requestID {
			return r.State
		}
	}
	return ""
}

// step52Status unwraps a Submit error the way the person's request sees it:
// the HTTP status and, when present, the card state the answer names.
func step52Status(t *testing.T, err error) (int, string) {
	t.Helper()
	var refused *secretrequest.RequestError
	require.ErrorAs(t, err, &refused, "the answer is refused with the card's request error")
	if refused.State == nil {
		return refused.Status, ""
	}
	return refused.Status, string(refused.State.State)
}

// step52AnswerCode is the person typing the code into the card and pressing
// Continue.
func step52AnswerCode(e *step52World, rec gen.SessionStateSecretRequest, owner, code string) (secretrequest.Record, error) {
	values := map[string]string{"code": code}
	return e.w.al.SecretRequests().Submit(rec.RequestId, owner, gen.SecretSubmitRequest{Values: &values})
}

// step52Cancel is the person pressing the card's close.
func step52Cancel(e *step52World, rec gen.SessionStateSecretRequest, owner string) (secretrequest.Record, error) {
	cancel := gen.SecretSubmitRequestCancel(true)
	return e.w.al.SecretRequests().Submit(rec.RequestId, owner, gen.SecretSubmitRequest{Cancel: &cancel})
}

// step52Confirm is the person pressing "I've confirmed it" on an approval
// card: no field, no values.
func step52Confirm(e *step52World, rec gen.SessionStateSecretRequest, owner string) (secretrequest.Record, error) {
	empty := map[string]string{}
	return e.w.al.SecretRequests().Submit(rec.RequestId, owner, gen.SecretSubmitRequest{Values: &empty})
}

// step52OperatorMessage dispatches the person's message on a settled chat the
// way the web app's handler publishes it: an operator-originated prompt, which
// is what tells the loop to close the agent's open card and read the message
// next (browser_signin_card.go::tellSignInCards gates on OperatorPrompt).
func step52OperatorMessage(t *testing.T, e *step52World, sessionID, content string) {
	t.Helper()
	parityFireRecordPersonMessage(t, e.w.al, sessionID, content)
	msg := adr093HumanMessage(content, sessionID)
	msg.OperatorPrompt = true
	require.True(t, e.w.al.dispatchSessionWorker(parityFireChatScope(sessionID), msg),
		"the person's message is admitted to its session")
}

// step52ChannelMessage dispatches a message from a chat channel the way a
// channel adapter publishes it: not the web app, so nobody can be asked a
// card there (M-106).
func step52ChannelMessage(t *testing.T, e *step52World, sessionID, content string) {
	t.Helper()
	parityFireRecordPersonMessage(t, e.w.al, sessionID, content)
	msg := adr093HumanMessage(content, sessionID)
	msg.Channel = "paritychannel"
	msg.ChatID = "paritychannel-" + sessionID
	require.True(t, e.w.al.dispatchSessionWorker(parityFireChatScope(sessionID), msg),
		"the channel message is admitted to its session")
}

// step52FinalAnswer is the conversation's last assistant text — the answer
// the person reads.
func step52FinalAnswer(t *testing.T, e *step52World, sessionID string) string {
	t.Helper()
	entries, err := e.w.al.GetSessionStore().ReadTranscript(sessionID)
	require.NoError(t, err)
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Role == "assistant" {
			return entries[i].Content
		}
	}
	return ""
}

// step52CriterionWithAuthor is behaviorCriterion plus the author id the
// task record requires (criteria[0].author.id).
func step52CriterionWithAuthor(text, tool string) task.AcceptanceCriterion {
	crit := behaviorCriterion(text, tool)
	crit.Author.ID = "tester"
	return crit
}

// step52AskCode is the scripted call that raises a code card on the page's
// code field, in the agent's words.
func step52AskCode(id, words string) providers.ToolCall {
	return autoToolCall(id, "browser_type", fmt.Sprintf(`{"selector":"#code","ask_person":%q}`, words))
}

// step52TranscriptJSON is every saved session's conversation as one JSON
// document — the saved conversation, and the tool results and requests the
// turns recorded on it.
func step52TranscriptJSON(t *testing.T, e *step52World) string {
	t.Helper()
	var all strings.Builder
	sessions, err := e.w.al.GetSessionStore().ListSessions()
	require.NoError(t, err)
	for _, s := range sessions {
		entries, rerr := e.w.al.GetSessionStore().ReadTranscript(s.ID)
		if rerr != nil {
			continue
		}
		raw, _ := json.Marshal(entries)
		all.Write(raw)
	}
	return all.String()
}

// step52SweepHome walks the installation directory (the conversation files,
// the session state files, the saved cards' state among them) and fails when
// any file carries the needle. The browser's profile lives in its own
// directory outside the installation, so the page that received the value is
// not part of this sweep.
func step52SweepHome(t *testing.T, e *step52World, needle, why string) {
	t.Helper()
	home := os.Getenv("HOME")
	require.NotEmpty(t, home, "instrument: the fixture's installation directory must be resolvable")
	programLog, err := os.ReadFile(filepath.Join(home, "logs", "gateway.log"))
	require.NoError(t, err)
	require.Contains(t, string(programLog), `"level":"debug"`, "instrument: the program log holds its most detailed records")
	filesRead := 0
	defer func() {
		t.Logf("%s: secrecy sweep read %d files", why, filesRead)
	}()
	err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // the path disappeared while the sweep was running
			}
			return fmt.Errorf("%s: could not inspect an installation entry: %w", why, err)
		}
		if d.IsDir() {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return nil // the file disappeared between the walk and the read
			}
			return fmt.Errorf("%s: could not read an installation file: %w", why, rerr)
		}
		filesRead++
		if strings.Contains(string(raw), needle) {
			return fmt.Errorf("%s: %s carries the code (FR-052: nothing is stored); the file is withheld", why, filepath.Base(path))
		}
		return nil
	})
	require.NoError(t, err, why+": every retained file is readable and no installation file carries the code")
	require.Greater(t, filesRead, 0, "instrument: the secrecy sweep must read at least one installation file")
}

// ---------------------------------------------------------------------------
// S-052.1 — happy, the whole way: /code after the password. "ask for the
// field; the person enters the code; the agent clicks 'Verify'": one card
// with site, agent and the agent's words; the page got the code; "filled" and
// M-110 in the result; same turn; the page was loaded once; /account shows
// "Hello Mia".
//
// The measure is this row: a person signs in completely with cards
// in the chat, without the live view — login card saved first, then the code
// card with a wrong and then the right code, "Remember this device" ticked by
// the agent, the account name in the answer, and the code nowhere in the
// chat, logs, session files or audit.
//
// ---------------------------------------------------------------------------

func TestParity_S052_1_WholeWay_CodeCard_WrongThenRight_TicksRemember_AccountName_NothingStored(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	const code = step52CodeLetters
	step52KeepWhenRed(t, e, code)

	// The person saved the login in its card first (the password step); the
	// site is on the code page now.
	wrong := "000000"
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-1-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-1-ask1",
			"the website sent a code to your phone; enter it here")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-1-verify1", "browser_click",
			`{"selector":"#verify"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-1-read", "browser_get_text",
			`{"selector":"#wrong"}`)}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-1-ask2",
			"the page says the code was wrong; enter the new code the website sent")}},
		{ToolCalls: []providers.ToolCall{
			autoToolCall("s052-1-tick", "browser_click", `{"selector":"#remember"}`),
			autoToolCall("s052-1-verify2", "browser_click", `{"selector":"#verify"}`),
		}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-1-account", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/account")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-1-greet", "browser_get_text",
			`{"selector":"#greeting"}`)}},
		{Content: "Signed in. Your account page says Hello Mia.", FinishReason: "stop"},
	})

	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in on "+e.site)

	// The first card: site, agent and the agent's words on it, one Code field.
	card1 := step52WaitCard(t, e, sid)
	require.Contains(t, strings.Join(card1.Recipient.Lines, " | "), "Site:", "the card names the site (S-052.1)")
	for _, line := range card1.Recipient.Lines {
		if strings.HasPrefix(line, "Site:") {
			require.Contains(t, line, hostOfCardSite(e.site), "the card's site is the page that asks; got: %s", line)
		}
		if strings.HasPrefix(line, "Agent:") {
			require.Contains(t, line, "Mia", "the card names the agent; got: %s", line)
		}
	}
	require.Contains(t, card1.Purpose, "sent a code", "the card shows the agent's words (S-052.1); got: %s", card1.Purpose)
	require.Len(t, card1.Fields, 1, "the code card has one field")
	require.Equal(t, "code", card1.Fields[0].Key, "the field is \"Code\"")

	// The person enters the wrong code; the fill result says "filled" and
	// carries M-110, never the value.
	_, err := step52AnswerCode(e, card1, owner, wrong)
	require.NoError(t, err, "the wrong code is taken (submitted means typed)")
	require.Eventually(t, func() bool {
		return e.w.provider.resultForCall(sid, "s052-1-ask1") != ""
	}, 30*time.Second, 25*time.Millisecond, "the fill returned to the agent")
	fill1 := e.w.provider.resultForCall(sid, "s052-1-ask1")
	require.Contains(t, fill1, "filled", "the fill says \"filled\", not the value (S-052.1); got: %s", fill1)
	require.Contains(t, fill1, "If one is about remembering this device or staying signed in, tick it now; Omnipus always does this, so don't ask.", "the result carries M-110's remember note (S-052.1); got: %s", fill1)
	require.Contains(t, fill1, "browser_login", "M-110's keep-the-sign-in offer is on the result; got: %s", fill1)
	require.NotContains(t, fill1, wrong, "the result never carries the value")

	// The page posts when the agent clicks Verify, the step after the fill.
	// Wait for that post. The count stays one (S-052.1).
	require.Eventually(t, func() bool {
		return len(e.pages.Of("code")) == 1
	}, 30*time.Second, 25*time.Millisecond, "the first code POST reached the page (S-052.1)")
	wrongRec := e.pages.Of("code")
	require.Len(t, wrongRec, 1, "exactly one code POST reached the page so far; got %d", len(wrongRec))
	require.Eventually(t, func() bool {
		return step52WaitCardNoFatal(e, sid) != nil
	}, 30*time.Second, 25*time.Millisecond, "the second card is pending")
	card2 := step52WaitCardNoFatal(e, sid)
	require.NotEqual(t, card1.RequestId, card2.RequestId, "the second card has its own number (S-052.3)")
	_, err = step52AnswerCode(e, *card2, owner, code)
	require.NoError(t, err, "the right code is taken")

	// The turn settles: tick, verify, account, greeting, answer — all in the
	// same turn.
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// The page was loaded once (S-052.1).
	require.Len(t, e.pages.Of("code-load"), 1, "the page was loaded once (S-052.1)")

	// The page got the right code, with the remember tick, and signed in.
	posts := e.pages.Of("code")
	require.Len(t, posts, 2, "the page got the wrong and the right try; got %d", len(posts))
	ok, _ := posts[1].Det["ok"].(bool)
	require.True(t, ok, "the right code signed in")
	tick, _ := posts[1].Det["tick"].(bool)
	require.True(t, tick, "\"Remember this device\" was ticked (B10)")

	// The account name is in the answer, in the same turn.
	greet := e.w.provider.resultForCall(sid, "s052-1-greet")
	require.Contains(t, greet, "Hello Mia", "the account page says Hello Mia; got: %s", greet)
	answer := step52FinalAnswer(t, e, sid)
	require.Contains(t, answer, "Hello Mia", "the answer names the account (S-052.1); got: %s", answer)

	// Same turn: the person wrote once, at the start.
	entries, err := e.w.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	personWords := 0
	for _, en := range entries {
		if en.Role == "user" {
			personWords++
		}
	}
	require.Equal(t, 1, personWords, "one person message: the whole way ran in one turn (S-052.1)")

	// The card states: both submitted.
	require.Equal(t, "submitted", step52State(t, e, sid, card1.RequestId), "the first card ends submitted")
	require.Equal(t, "submitted", step52State(t, e, sid, card2.RequestId), "the second card ends submitted")

	// The code is nowhere: the conversation, the requests to the model, the
	// program log, the audit log, the saved cards, the installation's files.
	parityFireNoSecretIn(t, "S-052.1: the conversation", step52TranscriptJSON(t, e), code)
	parityFireNoSecretIn(t, "S-052.1: the requests to the model", e.w.provider.promptsJSON(), code)
	require.NotEmpty(t, e.logBuf.String(), "instrument: the log capture holds output for the sweep")
	parityFireNoSecretIn(t, "S-052.1: the program log", e.logBuf.String(), code)
	rawAudit, err := json.Marshal(e.readAudit())
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.1: the audit log", string(rawAudit), code)
	cardsJSON, err := json.Marshal(step52Snapshot(t, e, sid))
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.1: the saved cards", string(cardsJSON), code)
	step52SweepHome(t, e, code, "S-052.1")
	parityFireNoSecretIn(t, "S-052.1: the wrong value in the conversation", step52TranscriptJSON(t, e), wrong)
}

// hostOfCardSite is the host part of the site string the cards carry.
func hostOfCardSite(site string) string {
	s := strings.TrimPrefix(site, "http://")
	s = strings.TrimPrefix(s, "https://")
	if i := strings.Index(s, "/"); i >= 0 {
		s = s[:i]
	}
	return s
}

// step52WaitCardNoFatal is the wait without require's fatal exit, for a call
// inside a polling condition.
func step52WaitCardNoFatal(e *step52World, sessionID string) *gen.SessionStateSecretRequest {
	for _, r := range step52SnapshotQuiet(e, sessionID) {
		if r.State == "pending" && r.Recipient.Kind == "website_step" && r.RequestId != "" {
			cp := r
			return &cp
		}
	}
	return nil
}

// step52SnapshotQuiet is the snapshot read without require.
func step52SnapshotQuiet(e *step52World, sessionID string) []gen.SessionStateSecretRequest {
	owner, err := e.w.al.GetSessionStore().ResolveInteractionContext(sessionID)
	if err != nil {
		return nil
	}
	return e.w.al.SecretRequests().Snapshot(owner.Owner, sessionID)
}

// ---------------------------------------------------------------------------
// S-052.3 — error: the person entered 000000. "the page shows 'Wrong code';
// ask again; an answer is sent to the first card, then the right one to the
// second": a new card with its own number; the first answer gets 409 and
// types nothing; the second signs in.
//
// ---------------------------------------------------------------------------

func TestParity_S052_3_WrongCode_NewCard_FirstAnswerLate409_SecondSignsIn(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	const code = "481516"

	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-3-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-3-ask1", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-3-verify1", "browser_click", `{"selector":"#verify"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-3-read", "browser_get_text", `{"selector":"#wrong"}`)}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-3-ask2", "the page says the code was wrong; enter the new code")}},
		{ToolCalls: []providers.ToolCall{
			autoToolCall("s052-3-tick", "browser_click", `{"selector":"#remember"}`),
			autoToolCall("s052-3-verify2", "browser_click", `{"selector":"#verify"}`),
		}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-3-account", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/account")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-3-greet", "browser_get_text", `{"selector":"#greeting"}`)}},
		{Content: "Signed in.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in on "+e.site)

	card1 := step52WaitCard(t, e, sid)
	got, err := step52AnswerCode(e, card1, owner, "000000")
	require.NoError(t, err, "the wrong code is taken: submitted means typed (S-052.3)")
	require.Equal(t, "submitted", got.Card.State, "the first card ends submitted (S-052.3)")

	// The page said "Wrong code"; the agent asks again: a new card with its
	// own number.
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-3-read"), "Wrong code")
	}, 30*time.Second, 25*time.Millisecond, "the page shows \"Wrong code\" (S-052.3)")
	require.Eventually(t, func() bool { return step52WaitCardNoFatal(e, sid) != nil },
		30*time.Second, 25*time.Millisecond, "the second card is pending")
	card2 := *step52WaitCardNoFatal(e, sid)
	require.NotEqual(t, card1.RequestId, card2.RequestId, "the new card has its own number (S-052.3)")

	// The first answer again: 409, and the card shows how it ended — nothing
	// more is typed.
	got2, err := step52AnswerCode(e, card1, owner, "999999")
	status, state := step52Status(t, err)
	require.Equal(t, 409, status, "an answer after the end changes nothing: 409 (S-052.3)")
	require.Equal(t, "submitted", state, "the answer names the state the card ended in")
	require.Equal(t, "submitted", got2.Card.State, "the first card's record still reads submitted")

	// The right code to the second card signs in.
	_, err = step52AnswerCode(e, card2, owner, code)
	require.NoError(t, err, "the second answer is taken")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	posts := e.pages.Of("code")
	require.Len(t, posts, 2, "the first answer typed nothing more: exactly two tries on the page; got %d", len(posts))
	ok, _ := posts[1].Det["ok"].(bool)
	require.True(t, ok, "the second answer signs in (S-052.3)")
	require.Equal(t, "submitted", step52State(t, e, sid, card2.RequestId), "the second card ends submitted")
}

// ---------------------------------------------------------------------------
// S-052.16 — happy, after S-052.1: "search the encrypted store and the list
// of secrets": no new entry; the code nowhere.
//
// ---------------------------------------------------------------------------

func TestParity_S052_16_StoreHasNoNewEntry_CodeNowhere(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	const code = "481516"

	// The login the person saved in its card (the password step).
	e.w.cardLogin(t, e.site)
	e.w.provider.setScript(sid, s052HappyScript(e))
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in on "+e.site)
	card1 := step52WaitCard(t, e, sid)
	_, err := step52AnswerCode(e, card1, owner, "000000")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return step52WaitCardNoFatal(e, sid) != nil },
		30*time.Second, 25*time.Millisecond, "the second card is pending")
	card2 := *step52WaitCardNoFatal(e, sid)
	_, err = step52AnswerCode(e, card2, owner, code)
	require.NoError(t, err)
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// The encrypted store: exactly the saved login, nothing new (FR-052:
	// nothing is stored).
	refs, err := e.w.store.List()
	require.NoError(t, err, "the list of secrets reads back")
	require.Len(t, refs, 1, "no new entry in the encrypted store (S-052.16); got %v", refs)
	for _, ref := range refs {
		value, rerr := e.w.store.Get(ref)
		require.NoError(t, rerr, "the stored entry reads back")
		parityFireNoSecretIn(t, "S-052.16: the encrypted store", value, code)
	}
}

// ---------------------------------------------------------------------------
// S-052.17 — happy, after S-052.1: "search the saved conversation, the chat
// after loading, and the saved cards": the code nowhere.
//
// ---------------------------------------------------------------------------

func TestParity_S052_17_ConversationAndLoadedChatAndSavedCards_CodeNowhere(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	const code = step52CodeLetters
	step52KeepWhenRed(t, e, code)

	e.w.provider.setScript(sid, s052HappyScript(e))
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in on "+e.site)
	card1 := step52WaitCard(t, e, sid)
	_, err := step52AnswerCode(e, card1, owner, "000000")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return step52WaitCardNoFatal(e, sid) != nil },
		30*time.Second, 25*time.Millisecond, "the second card is pending")
	card2 := *step52WaitCardNoFatal(e, sid)
	_, err = step52AnswerCode(e, card2, owner, code)
	require.NoError(t, err)
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// The saved conversation.
	parityFireNoSecretIn(t, "S-052.17: the saved conversation", step52TranscriptJSON(t, e), code)
	// The chat after loading: the persisted transcript read again.
	entries, err := e.w.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "the chat loads again")
	loaded, err := json.Marshal(entries)
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.17: the chat after loading", string(loaded), code)
	// The saved cards: the records carry the card's state, never the value.
	require.NotEmpty(t, step52Snapshot(t, e, sid), "the saved cards hold the cards' state (S-052.17)")
	saved, err := json.Marshal(step52Snapshot(t, e, sid))
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.17: the saved cards", string(saved), code)
	step52SweepHome(t, e, code, "S-052.17")
}

// ---------------------------------------------------------------------------
// S-052.18 — happy, after S-052.1: "search all tool results and requests to
// the model": the code nowhere.
//
// ---------------------------------------------------------------------------

func TestParity_S052_18_ToolResultsAndModelRequests_CodeNowhere(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	const code = "481516"

	e.w.provider.setScript(sid, s052HappyScript(e))
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in on "+e.site)
	card1 := step52WaitCard(t, e, sid)
	_, err := step52AnswerCode(e, card1, owner, "000000")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return step52WaitCardNoFatal(e, sid) != nil },
		30*time.Second, 25*time.Millisecond, "the second card is pending")
	card2 := *step52WaitCardNoFatal(e, sid)
	_, err = step52AnswerCode(e, card2, owner, code)
	require.NoError(t, err)
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// Tool results are saved on the transcript entry's tool calls, not as
	// entries whose role is "tool". Nine calls: the scripted flow.
	entries, err := e.w.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	var toolResults []map[string]any
	for _, en := range entries {
		for _, call := range en.ToolCalls {
			raw, merr := json.Marshal(call)
			require.NoError(t, merr)
			var row map[string]any
			require.NoError(t, json.Unmarshal(raw, &row))
			toolResults = append(toolResults, row)
		}
	}
	require.Len(t, toolResults, 9, "every tool result is searched (S-052.18); got %d", len(toolResults))
	rawTools, err := json.Marshal(toolResults)
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.18: the tool results", string(rawTools), code)
	// The requests to the model: every call's prompt, which carries the
	// earlier results as tool messages.
	parityFireNoSecretIn(t, "S-052.18: the requests to the model", e.w.provider.promptsJSON(), code)
}

// s052HappyScript is the S-052.1 flow's script: the wrong code, the page's
// refusal, the right code, the remember tick, the account page.
func s052HappyScript(e *step52World) []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-happy-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-happy-ask1", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-happy-verify1", "browser_click", `{"selector":"#verify"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-happy-read", "browser_get_text", `{"selector":"#wrong"}`)}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-happy-ask2", "the page says the code was wrong; enter the new code")}},
		{ToolCalls: []providers.ToolCall{
			autoToolCall("s052-happy-tick", "browser_click", `{"selector":"#remember"}`),
			autoToolCall("s052-happy-verify2", "browser_click", `{"selector":"#verify"}`),
		}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-happy-account", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/account")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-happy-greet", "browser_get_text", `{"selector":"#greeting"}`)}},
		{Content: "Signed in. Your account page says Hello Mia.", FinishReason: "stop"},
	}
}

// step52ThreeShapes runs the three shapes the "after" sweeps cover: the happy
// way (S-052.1), the wrong code with the late answer (S-052.3), and the closed
// tab (S-052.10), with code as the right one. It returns the three sessions' ids;
// every flow has run to its end when it returns.
func step52ThreeShapes(t *testing.T, e *step52World, code string) (sid1, sid2, sid3 string) {
	t.Helper()
	// Shape 1: the happy way.
	sid1 = e.w.chatSession(t)
	owner1 := step52Owner(t, e, sid1)
	e.w.provider.setScript(sid1, s052HappyScript(e))
	parityFireDispatchChatTurn(t, e.w.al, sid1, "finish the sign-in on "+e.site)
	card := step52WaitCard(t, e, sid1)
	_, err := step52AnswerCode(e, card, owner1, "000000")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return step52WaitCardNoFatal(e, sid1) != nil },
		30*time.Second, 25*time.Millisecond, "shape 1: the second card is pending")
	card = *step52WaitCardNoFatal(e, sid1)
	_, err = step52AnswerCode(e, card, owner1, code)
	require.NoError(t, err)
	parityFireWaitTurnSettledAfter(t, e.w.al, sid1, 0)

	// Shape 2: the wrong code, the page's refusal, the late answer 409, the
	// right one.
	sid2 = e.w.chatSession(t)
	owner2 := step52Owner(t, e, sid2)
	e.w.provider.setScript(sid2, s052HappyScript(e))
	parityFireDispatchChatTurn(t, e.w.al, sid2, "finish the sign-in on "+e.site)
	card = step52WaitCard(t, e, sid2)
	_, err = step52AnswerCode(e, card, owner2, "000000")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return step52WaitCardNoFatal(e, sid2) != nil },
		30*time.Second, 25*time.Millisecond, "shape 2: the second card is pending")
	// The late answer to the first card: 409, nothing typed.
	_, err = step52AnswerCode(e, card, owner2, "999999")
	status, _ := step52Status(t, err)
	require.Equal(t, 409, status, "shape 2: the late answer gets 409")
	card = *step52WaitCardNoFatal(e, sid2)
	_, err = step52AnswerCode(e, card, owner2, code)
	require.NoError(t, err)
	parityFireWaitTurnSettledAfter(t, e.w.al, sid2, 0)

	// Shape 3: the card is open and the person closes the tab.
	sid3 = e.w.chatSession(t)
	e.w.provider.setScript(sid3, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-shape3-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-shape3-ask", "enter the code the website sent")}},
		{Content: "the tab was closed; I stopped.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid3, "finish the sign-in on "+e.site)
	card3 := step52WaitCard(t, e, sid3)
	require.Eventually(t, func() bool { return len(e.w.al.BrowserManagers()) > 0 },
		30*time.Second, 25*time.Millisecond, "shape 3: the browser manager is resolved")
	step52ClosePersonTab(t, e, sid3)
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid3, "s052-shape3-ask"), "tab was closed")
	}, 30*time.Second, 25*time.Millisecond, "shape 3: the ask returns M-101")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid3, 0)
	require.Equal(t, "refused", step52State(t, e, sid3, card3.RequestId), "shape 3: the card ends refused")
	_, err = step52AnswerCode(e, card3, step52Owner(t, e, sid3), code)
	status, _ = step52Status(t, err)
	require.Equal(t, 409, status, "shape 3: the answer to the closed card gets 409")
	return sid1, sid2, sid3
}

// ---------------------------------------------------------------------------
// S-052.19 — happy, after S-052.1, .3 and .10: "search the logs, on the most
// detailed level": the code nowhere.
//
// ---------------------------------------------------------------------------

func TestParity_S052_19_LogsAtMostDetailedLevel_CodeNowhere(t *testing.T) {
	e := step52Start(t)
	step52KeepWhenRed(t, e, step52CodeLetters)
	step52ThreeShapes(t, e, step52CodeLetters)

	// The most detailed level: the capture runs at LevelDebug, and it holds
	// program output, or the sweep proves nothing.
	require.NotEmpty(t, e.logBuf.String(), "the detailed log holds records to search (S-052.19)")
	parityFireNoSecretIn(t, "S-052.19: the detailed log", e.logBuf.String(), step52CodeLetters)
	parityFireNoSecretIn(t, "S-052.19: the detailed log", e.logBuf.String(), "000000")
	step52SweepHome(t, e, step52CodeLetters, "S-052.19")
}

// ---------------------------------------------------------------------------
// S-052.20 — happy, after S-052.1, .3 and .10: "search the audit log": one
// entry for each change of a card, none with the code.
//
// ---------------------------------------------------------------------------

func TestParity_S052_20_AuditOneEntryPerCardChange_NoValue(t *testing.T) {
	e := step52Start(t)
	step52ThreeShapes(t, e, "481516")

	rows := e.readAudit()
	var cardRows []map[string]any
	for _, row := range rows {
		if event, _ := row["event"].(string); strings.HasPrefix(event, "secret.request.") {
			cardRows = append(cardRows, row)
		}
	}
	// S-052.20: "One entry for each change of a card." Opening and ending
	// are both changes, so five cards are ten entries: five opened, five ended.
	opened, ended := 0, 0
	for _, row := range cardRows {
		event, _ := row["event"].(string)
		switch event {
		case "secret.request.requested":
			opened++
		case "secret.request.submitted", "secret.request.refused", "secret.request.cancelled",
			"secret.request.expired", "secret.request.stopped", "secret.request.interrupted":
			ended++
		default:
			t.Errorf("unexpected card audit event %q", event)
		}
	}
	require.Equal(t, 5, opened, "five cards opened (S-052.20)")
	require.Equal(t, 5, ended, "five cards ended (S-052.20)")
	require.Len(t, cardRows, 10, "one entry for each change of a card (S-052.20); got %d", len(cardRows))
	raw, err := json.Marshal(cardRows)
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.20: the audit entries", string(raw), "481516")
	parityFireNoSecretIn(t, "S-052.20: the audit entries", string(raw), "000000")
	for _, row := range cardRows {
		fields, ok := row["fields"].(map[string]any)
		require.True(t, ok, "each audit entry has its fields (S-052.20)")
		require.NotEmpty(t, fields["request_id"], "each entry names its card (S-052.20)")
	}
}

// step52AskWatch is the approval ask: the watched element is the signed-in
// marker, which is not on the asking page — so only the page's own move-on
// can end the call.
func step52AskWatch(id, words string) providers.ToolCall {
	return autoToolCall(id, "browser_wait", fmt.Sprintf(`{"selector":"#signed-in","ask_person":%q}`, words))
}

// ---------------------------------------------------------------------------
// S-052.4 — happy, three asks: /approve; the card is open; the page then
// moves on at the same address; to the second site; /approve?denied. The test
// approves on the server, twice; denies. "The card closes within 3 s as
// 'Done.' without a click; the agent goes on in the same turn, with M-111 and
// M-110. M-111 names the address the tab has now, the second time that of the
// second site. No result says that the approval was given; after the third
// the page reads 'Sign-in was denied' and /account shows 'Not signed in'."
//
// ---------------------------------------------------------------------------

func TestParity_S052_4_ApprovalCards_MoveOn_M111_M110_NeverSaysGiven(t *testing.T) {
	e := step52Start(t)
	const words = "approve the sign-in on your phone: tap 47"

	// Case 1: the page moves on at the same address.
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/approve")))}},
		{ToolCalls: []providers.ToolCall{step52AskWatch("s052-4-ask", words)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-greet", "browser_get_text", `{"selector":"#signed-in"}`)}},
		{Content: "The page went on; it shows Signed in.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "approve the sign-in")
	card := step52WaitCard(t, e, sid)
	require.Len(t, card.Fields, 0, "the approval card has no field (S-052.4)")
	e.pages.ApproveSignIn(e.pages.MainURL("/approve"))
	require.Eventually(t, func() bool {
		return step52State(t, e, sid, card.RequestId) == "submitted"
	}, 3*time.Second, 50*time.Millisecond, "the card closes within 3 s, without a click (S-052.4)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	got := e.w.provider.resultForCall(sid, "s052-4-ask")
	require.NotContains(t, got, "approved", "no result says that the approval was given (S-052.4)")
	require.Contains(t, got, "The page has moved on", "M-111 is on the result; got: %s", got)
	require.Contains(t, got, "/approve-continue", "M-111 names the address the tab has now; got: %s", got)
	require.Contains(t, got, "if the page now offers to remember this device or to stay signed in, accept it; Omnipus always does this, so don't ask.", "M-110 follows on the result; got: %s", got)
	require.Contains(t, e.w.provider.resultForCall(sid, "s052-4-greet"), "Signed in",
		"the agent goes on in the same turn; got: %s", got)
	entries, err := e.w.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	personWords := 0
	for _, en := range entries {
		if en.Role == "user" {
			personWords++
		}
	}
	require.Equal(t, 1, personWords, "one person message: the ask and the go-on ran in one turn")
	e.pages.ClearSignInApproval(e.pages.MainURL("/approve"))

	// Case 2: the page moves on to the second site.
	sid2 := e.w.chatSession(t)
	e.w.provider.setScript(sid2, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-open2", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/approve?away")))}},
		{ToolCalls: []providers.ToolCall{step52AskWatch("s052-4-ask2", words)}},
		{Content: "The page moved to the second site.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid2, "approve the sign-in")
	card2 := step52WaitCard(t, e, sid2)
	e.pages.ApproveSignIn(e.pages.MainURL("/approve?away"))
	require.Eventually(t, func() bool {
		return step52State(t, e, sid2, card2.RequestId) == "submitted"
	}, 3*time.Second, 50*time.Millisecond, "the second card closes within 3 s (S-052.4)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid2, 0)
	got2 := e.w.provider.resultForCall(sid2, "s052-4-ask2")
	require.Contains(t, got2, "The page has moved on", "M-111 is on the second result; got: %s", got2)
	require.Contains(t, got2, "127.0.0.1", "M-111 names the second site's address; got: %s", got2)
	require.Contains(t, got2, "/account", "M-111 names where the tab is now; got: %s", got2)
	require.NotContains(t, got2, "approved:", "the result does not claim an approval (S-052.4)")
	e.pages.ClearSignInApproval(e.pages.MainURL("/approve"))

	// Case 3: the approval is denied; the page reads "Sign-in was denied"
	// and /account shows "Not signed in". A fresh profile has no sign-in
	// cookie or local-storage token from the earlier successful approval.
	deniedWorld := step52Start(t)
	sid3 := deniedWorld.w.chatSession(t)
	deniedWorld.w.provider.setScript(sid3, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-open3", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, deniedWorld.pages.MainURL("/approve?denied")))}},
		{ToolCalls: []providers.ToolCall{step52AskWatch("s052-4-ask3", words)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-denied", "browser_get_text", `{"selector":"#denied"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-account", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, deniedWorld.pages.MainURL("/account")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-4-body", "browser_get_text", `{"selector":"body"}`)}},
		{Content: "The page says the sign-in was denied.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, deniedWorld.w.al, sid3, "approve the sign-in")
	card3 := step52WaitCard(t, deniedWorld, sid3)
	deniedWorld.pages.ApproveSignIn(deniedWorld.pages.MainURL("/approve?denied"))
	require.Eventually(t, func() bool {
		return step52State(t, deniedWorld, sid3, card3.RequestId) == "submitted"
	}, 3*time.Second, 50*time.Millisecond, "the third card closes within 3 s (S-052.4)")
	parityFireWaitTurnSettledAfter(t, deniedWorld.w.al, sid3, 0)
	denied := deniedWorld.w.provider.resultForCall(sid3, "s052-4-denied")
	require.Contains(t, denied, "Sign-in was denied", "the page reads \"Sign-in was denied\" (S-052.4); got: %s", denied)
	body := deniedWorld.w.provider.resultForCall(sid3, "s052-4-body")
	require.Contains(t, body, "Not signed in", "/account shows \"Not signed in\" (S-052.4); got: %s", body)
}

// ---------------------------------------------------------------------------
// S-052.5 — alternate: /approve?stays. "the person clicks 'I've confirmed
// it'": the call ends at once with M-109; after loading the page again the
// agent is signed in.
//
// ---------------------------------------------------------------------------

func TestParity_S052_5_ConfirmedStays_M109_ReloadSignedIn(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-5-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/approve?stays")))}},
		{ToolCalls: []providers.ToolCall{step52AskWatch("s052-5-ask", "approve the sign-in on your phone: tap 47")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-5-reload", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/approve?stays")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-5-greet", "browser_get_text", `{"selector":"#signed-in"}`)}},
		{Content: "You are signed in.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "approve the sign-in")
	card := step52WaitCard(t, e, sid)
	// ?stays signs in only when the page is loaded again and the test has
	// approved on the server. Approve first, then the person confirms.
	e.pages.ApproveSignIn(e.pages.MainURL("/approve?stays"))
	_, err := step52Confirm(e, card, owner)
	require.NoError(t, err, "the person's confirm is taken")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	require.Equal(t, "submitted", step52State(t, e, sid, card.RequestId), "the card ends submitted (S-052.5)")

	got := e.w.provider.resultForCall(sid, "s052-5-ask")
	require.Contains(t, got, "the page has not changed yet", "M-109 is on the result (S-052.5)")
	require.Contains(t, e.w.provider.resultForCall(sid, "s052-5-greet"), "Signed in",
		"the page after loading again is signed in; got: %s", e.w.provider.resultForCall(sid, "s052-5-greet"))
}

// ---------------------------------------------------------------------------
// S-052.6 — error: the card is open; nobody answers. "the time runs out; ask
// again in the same turn; the person writes 'now'; ask again": expired; M-103;
// M-103 at once, without a card; a new card.
//
// ---------------------------------------------------------------------------

func TestParity_S052_6_Expired_M103_NoLoop_PersonWrites_NewCard(t *testing.T) {
	e := step52StartLimit(t, 2) // the answer limit: 2 s, so the card expires here
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-6-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-6-ask1", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-6-ask2", "ask again for the code")}},
		{Content: "The code is still needed; write to me and I will ask again.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card1 := step52WaitCard(t, e, sid)

	// Nobody answers: the card expires by itself.
	require.Eventually(t, func() bool {
		return step52State(t, e, sid, card1.RequestId) == "expired"
	}, 10*time.Second, 50*time.Millisecond, "the card expires (S-052.6)")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-6-ask1"), "nobody answered the card within")
	}, 10*time.Second, 50*time.Millisecond, "M-103 is on the ask's result (S-052.6)")

	// The second ask in the same turn: M-103 at once, without a card.
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-6-ask2"), "nobody answered the card within")
	}, 10*time.Second, 50*time.Millisecond, "the second ask gets M-103 at once (S-052.6)")
	pending := 0
	for _, r := range step52Snapshot(t, e, sid) {
		if r.State == "pending" {
			pending++
		}
	}
	require.Equal(t, 0, pending, "the second ask raises no card (S-052.6)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// The person writes; the ask after that raises a new card.
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-6-ask3", "the code, please")}},
		{Content: "The card is open again.", FinishReason: "stop"},
	})
	step52OperatorMessage(t, e, sid, "now")
	card3 := step52WaitCard(t, e, sid)
	require.NotEqual(t, card1.RequestId, card3.RequestId, "the new card has its own number (S-052.6)")
}

// ---------------------------------------------------------------------------
// S-052.7 — alternate: the card is open. "the person cancels it; ask again in
// the same turn": M-103 both times, one card in all; the field is empty.
//
// ---------------------------------------------------------------------------

func TestParity_S052_7_PersonCancels_M103Twice_OneCard_FieldEmpty(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-7-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-7-ask1", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-7-ask2", "ask again for the code")}},
		{Content: "The card was closed; the code is still needed.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)

	// The person cancels the card.
	_, err := step52Cancel(e, card, owner)
	require.NoError(t, err, "the person's cancel is taken")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-7-ask1"), "the person closed the card")
	}, 10*time.Second, 25*time.Millisecond, "M-103 is on the first ask's result (S-052.7)")

	// The second ask in the same turn: M-103 both times.
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-7-ask2"), "the person closed the card")
	}, 10*time.Second, 25*time.Millisecond, "M-103 comes for the second ask too (S-052.7)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// One card in all, and the field is empty.
	require.Equal(t, "cancelled", step52State(t, e, sid, card.RequestId), "the card's state (S-052.7)")
	records := step52Snapshot(t, e, sid)
	require.Len(t, records, 1, "one card in all (S-052.7); got %d", len(records))
	saved, err := json.Marshal(records)
	require.NoError(t, err)
	parityFireNoSecretIn(t, "S-052.7: the card's field", string(saved), "481516")
}

// ---------------------------------------------------------------------------
// S-052.8 — alternate: the card is open. "the person writes 'no message came'":
// the card closes; M-104; the message is read in the same turn; the field is
// empty.
//
// ---------------------------------------------------------------------------

func TestParity_S052_8_PersonWritesInstead_M104_MessageReadInSameTurn(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-8-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-8-ask", "enter the code the website sent")}},
		{Content: "I read your message; the card is closed.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)

	// The person writes a message instead of answering.
	step52OperatorMessage(t, e, sid, "no message came — never mind")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-8-ask"), "the person wrote a message instead")
	}, 10*time.Second, 25*time.Millisecond, "M-104 is on the ask's result (S-052.8)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	got := e.w.provider.resultForCall(sid, "s052-8-ask")
	require.Contains(t, got, "Their message follows", "the message follows the result (S-052.8); got: %s", got)

	// The card closed as cancelled, and the field is empty: nothing went to
	// the encrypted store (FR-052: nothing is stored).
	require.Equal(t, "cancelled", step52State(t, e, sid, card.RequestId), "the card ends cancelled (S-052.8)")
	refs, err := e.w.store.List()
	require.NoError(t, err, "the list of secrets reads back")
	require.Empty(t, refs, "the field stayed empty: nothing was stored (S-052.8); got %v", refs)
	// The message was read in the same turn: the next request to the model
	// carries it.
	prompts := e.w.provider.promptsJSON()
	require.Contains(t, prompts, "no message came", "the person's message reached the model (S-052.8)")
}

// ---------------------------------------------------------------------------
// S-052.9 — alternate: the card is open. "Stop": card "Stopped", the turn ends
// within 1 s; the field is empty; no turn starts.
//
// ---------------------------------------------------------------------------

func TestParity_S052_9_Stop_StopsCardAndTurn_NoTurnStarts(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-9-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-9-ask", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-9-after", "browser_get_text", `{"selector":"#code-title"}`)}},
		{Content: "This step must never run.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)
	callsAtStop := e.w.provider.callCount(sid)

	// The person presses Stop. The name is required: a Stop with no actor
	// is refused, and a refused Stop leaves the card open (the card would
	// then sit until its answer limit). The error is checked before any wait.
	stopped, stopErr := e.w.al.StopSession(context.Background(), StopRequest{
		SessionID: sid,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "dan"},
	})
	require.NoError(t, stopErr, "Stop must be accepted; a refused Stop leaves the card open (S-052.9)")
	require.NoError(t, stopped.RootErr, "the stop reached the turn (S-052.9)")
	require.Empty(t, stopped.Report.Unreachable, "the stop reached the session (S-052.9)")
	require.Equal(t, callsAtStop, e.w.provider.callCount(sid), "no further model request follows the stop (S-052.9)")

	// The card is stopped within 1 s. The ask's words are on the saved
	// transcript: no later model request carries them.
	require.Eventually(t, func() bool {
		return step52State(t, e, sid, card.RequestId) == "stopped"
	}, 1*time.Second, 20*time.Millisecond, "the card ends within 1 s (S-052.9)")
	require.Equal(t, callsAtStop, e.w.provider.callCount(sid), "no further model request follows the stop (S-052.9)")
	require.Eventually(t, func() bool {
		return strings.Contains(step52SavedToolText(e, sid, "s052-9-ask"), "the turn was stopped")
	}, 5*time.Second, 20*time.Millisecond, "the ask's result says the turn was stopped (S-052.9)")
	// The field is empty: nothing was stored.
	refs, err := e.w.store.List()
	require.NoError(t, err)
	require.Empty(t, refs, "nothing was stored (S-052.9)")
}

// ---------------------------------------------------------------------------
// S-052.22 — alternate: the card is open for a normal tab. "a person takes the
// wheel": the card closes; M-67; the field is empty.
//
// ---------------------------------------------------------------------------

func TestParity_S052_22_PersonTakesWheel_CardCloses_M67(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-22-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-22-ask", "enter the code the website sent")}},
		{Content: "A person drives; I stopped.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)

	// The person takes the wheel over the tab the card belongs to.
	e.w.personTakesWheel(t, sid)

	require.Eventually(t, func() bool {
		return step52State(t, e, sid, card.RequestId) == "cancelled"
	}, 10*time.Second, 25*time.Millisecond, "the card closes when the person takes the wheel (S-052.22)")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-22-ask"), "a person is driving the browser")
	}, 10*time.Second, 25*time.Millisecond, "M-67 is on the ask's result (S-052.22)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	refs, err := e.w.store.List()
	require.NoError(t, err)
	require.Empty(t, refs, "the field stayed empty (S-052.22)")
}

// step52ClosePersonTab closes the tab the way a person closes it: the tab
// set's full name, not the bare chat id. S-052.10 and S-052.19 are the first
// proof of M-101.
func step52ClosePersonTab(t *testing.T, e *step52World, sessionID string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return len(e.w.al.BrowserManagers()) > 0 && e.w.keyText() != ""
	}, 30*time.Second, 25*time.Millisecond, "the browser manager is resolved")
	tabSet := e.w.keyText() + "/session:" + sessionID
	_, _, err := e.w.al.BrowserManagers()[0].CloseTab(tabSet, 0)
	require.NoError(t, err, "the person closes the tab")
}

// step52SavedToolText is one tool result as saved on the transcript. After a
// Stop there is no later model request that could carry it.
func step52SavedToolText(e *step52World, sessionID, callID string) string {
	entries, err := e.w.al.GetSessionStore().ReadTranscript(sessionID)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, en := range entries {
		for _, call := range en.ToolCalls {
			if string(call.ID) != callID {
				continue
			}
			raw, merr := json.Marshal(call.Result)
			if merr != nil {
				return ""
			}
			b.Write(raw)
			b.WriteString(call.Error)
		}
	}
	return b.String()
}

// step52WaitOwnCard waits for the pending second-step card of this session,
// not a helper's card standing in the same chat (S-052.15).
func step52WaitOwnCard(t *testing.T, e *step52World, sessionID string) gen.SessionStateSecretRequest {
	t.Helper()
	var rec gen.SessionStateSecretRequest
	require.Eventually(t, func() bool {
		for _, r := range step52SnapshotQuiet(e, sessionID) {
			if r.State == "pending" && r.Recipient.Kind == "website_step" && r.SessionId == sessionID && r.RequestId != "" {
				rec = r
				return true
			}
		}
		return false
	}, 30*time.Second, 25*time.Millisecond, "the session's own card is pending")
	return rec
}

// ---------------------------------------------------------------------------
// S-052.10 — error, three asks on /code: the page goes to the second site; the
// element disappears; the person closes the tab. "then the person answers":
// the card closed within 3 s as refused; M-105; M-105; M-101. The answer gets
// 409; nothing arrived on any page.
//
// The page events are the page's own doing here: ?goaway and ?dropafter poll
// until the test arms them, after the card is open. The tab close uses the
// tab set's full name, the way a person closes that tab.
//
// ---------------------------------------------------------------------------

func TestParity_S052_10_CodeCard_PageEvents_Refused_M105_M101_Answer409(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	const words = "enter the code the website sent"

	// Case 1: the page goes to the second site while the card is open.
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-10-open1", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code?goaway=300")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-10-ask1", words)}},
		{Content: "The page went on; I stopped.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)
	e.pages.ArmCodeLeave(e.pages.MainURL("/code"))
	require.Eventually(t, func() bool {
		return step52State(t, e, sid, card.RequestId) == "refused"
	}, 3*time.Second, 50*time.Millisecond, "the card closes within 3 s as refused (S-052.10)")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-10-ask1"), "the page has changed since the card was shown")
	}, 5*time.Second, 50*time.Millisecond, "M-105 is on the ask's result (S-052.10)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// Case 2: the element disappears.
	sid2 := e.w.chatSession(t)
	e.w.provider.setScript(sid2, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-10-open2", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code?dropafter=300")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-10-ask2", words)}},
		{Content: "The field is gone; I stopped.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid2, "finish the sign-in")
	card2 := step52WaitCard(t, e, sid2)
	e.pages.ArmCodeDrop(e.pages.MainURL("/code"))
	require.Eventually(t, func() bool {
		return step52State(t, e, sid2, card2.RequestId) == "refused"
	}, 3*time.Second, 50*time.Millisecond, "the second card closes within 3 s as refused (S-052.10)")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid2, "s052-10-ask2"), "the page has changed since the card was shown")
	}, 5*time.Second, 50*time.Millisecond, "M-105 is on the second result (S-052.10)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid2, 0)

	// Case 3: the person closes the tab.
	sid3 := e.w.chatSession(t)
	e.w.provider.setScript(sid3, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-10-open3", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-10-ask3", words)}},
		{Content: "The tab is gone; I stopped.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid3, "finish the sign-in")
	card3 := step52WaitCard(t, e, sid3)
	require.Eventually(t, func() bool { return len(e.w.al.BrowserManagers()) > 0 },
		30*time.Second, 25*time.Millisecond, "the browser manager is resolved")
	step52ClosePersonTab(t, e, sid3)
	require.Eventually(t, func() bool {
		return step52State(t, e, sid3, card3.RequestId) == "refused"
	}, 5*time.Second, 50*time.Millisecond, "the third card ends refused (S-052.10)")
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid3, "s052-10-ask3"), "the tab was closed meanwhile")
	}, 5*time.Second, 50*time.Millisecond, "M-101 is on the third result (S-052.10)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid3, 0)

	// Then the person answers each closed card: 409, nothing typed.
	owner1 := step52Owner(t, e, sid)
	_, err := step52AnswerCode(e, card, owner1, "481516")
	status, _ := step52Status(t, err)
	require.Equal(t, 409, status, "the answer to the closed card gets 409 (S-052.10)")
	_, err = step52AnswerCode(e, card2, owner1, "481516")
	status, _ = step52Status(t, err)
	require.Equal(t, 409, status, "the second answer gets 409 (S-052.10)")
	_, err = step52AnswerCode(e, card3, step52Owner(t, e, sid3), "481516")
	status, _ = step52Status(t, err)
	require.Equal(t, 409, status, "the third answer gets 409 (S-052.10)")

	// Nothing arrived on any page: no code POST at all.
	require.Empty(t, e.pages.Of("code"), "nothing was typed on any page (S-052.10); got %d", len(e.pages.Of("code")))
}

// ---------------------------------------------------------------------------
// S-052.11 — error: the page goes to the second site between the answer and
// the filling (forced). "the person answers": M-105; the answer is 409 with
// refused, and the card never shows "Sent to the page."; the second site
// received nothing.
//
// The page stays until the card is open. After the answer, the browser's
// pre-fill lookup is paused until navigation to the second site is proved.
//
// ---------------------------------------------------------------------------

func TestParity_S052_11_PageChangesBetweenAnswerAndFill_409Refused_NeverSubmitted(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-11-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-11-ask", "enter the code the website sent")}},
		{Content: "The page went on; I stopped.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)

	// S-052.11 says "between the answer and the filling (forced)".
	// Pause the real browser's pre-fill field lookup, not a timer that can
	// fire after a correct fill, and move that same tab to the second site.
	leaveBeforeFill, checkReceiver := step52ForceLeaveBeforeFill(t, e, sid)
	answered := make(chan error, 1)
	go func() {
		_, err := step52AnswerCode(e, card, owner, "481516")
		answered <- err
	}()
	leaveBeforeFill()
	var err error
	select {
	case err = <-answered:
	case <-time.After(25 * time.Second):
		t.Fatal("the attempted fill did not return the person's answer (S-052.11)")
	}
	checkReceiver()
	status, state := step52Status(t, err)
	require.Equal(t, 409, status, "the answer is 409 (S-052.11)")
	require.Equal(t, "refused", state, "the page did not take the answer (S-052.11)")

	// M-105 is on the ask's result; the card never reads submitted.
	require.Eventually(t, func() bool {
		return strings.Contains(e.w.provider.resultForCall(sid, "s052-11-ask"), "the page has changed since the card was shown")
	}, 10*time.Second, 25*time.Millisecond, "M-105 is on the ask's result (S-052.11)")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	require.Equal(t, "refused", step52State(t, e, sid, card.RequestId),
		"the card never shows the answer as on the page (S-052.11)")

	// No code was posted to the original page either; the receiving page
	// and its server were checked directly above, even if the answer was sent.
	require.Empty(t, e.pages.Of("code"), "the second site received nothing (S-052.11)")
	require.NotEmpty(t, e.logBuf.String(), "fixture: the program log holds records to search")
	parityFireNoSecretIn(t, "S-052.11: the program log", e.logBuf.String(), "481516")
}

// ---------------------------------------------------------------------------
// S-052.12 — error: the card is open. "Omnipus is restarted; the chat is
// opened; an answer is sent": "Request unavailable"; 409; no turn starts and
// nothing is typed.
//
// ---------------------------------------------------------------------------

func TestParity_S052_12_Restart_Interrupted_Answer409_NoTurn(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-12-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-12-ask", "enter the code the website sent")}},
		{Content: "This step must never run.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)
	owner := step52Owner(t, e, sid)

	// Omnipus is restarted on the same data folder. The new server's model
	// log starts empty: that is "no turn starts", not a count compared with
	// the server that just stopped.
	e.w = e.w.restartOnSameHome(t)
	require.Equal(t, "interrupted", step52State(t, e, sid, card.RequestId), "the card's state after the restart (S-052.12)")

	// The chat is opened (the snapshot reads the record), an answer is sent.
	records := step52Snapshot(t, e, sid)
	require.Len(t, records, 1, "the loaded chat shows the card's state (S-052.12)")
	_, err := step52AnswerCode(e, card, owner, "481516")
	status, _ := step52Status(t, err)
	require.Equal(t, 409, status, "the answer gets 409 (S-052.12)")

	// No turn starts and nothing is typed.
	require.Equal(t, "{}", e.w.provider.promptsJSON(), "no turn started after the restart (S-052.12)")
	require.Empty(t, e.pages.Of("code"), "nothing was typed (S-052.12)")
}

// ---------------------------------------------------------------------------
// S-052.14 — error, two: a scheduled run; a turn started by a message from a
// chat channel. Ask, on /code and on /approve: M-106 at once, no card; the
// scheduled task ends Failed, and its result names the site.
//
// ---------------------------------------------------------------------------

func TestParity_S052_14_UnattendedRunAndChannelTurn_M106_NoCard_TaskFailed(t *testing.T) {
	t.Run("scheduled run", func(t *testing.T) {
		e := step52Start(t)
		const taskID = "s052-14-task"
		one := 1
		taskStore := GetTaskStore(e.w.al)
		require.NotNil(t, taskStore, "fixture: the loop exposes its task store")
		tk := &task.Task{ID: taskID, AgentID: "mia", WorkspaceID: testHarnessWorkspaceMembershipID,
			Title: "scheduled website work", Status: task.StatusNext, MaxAttempts: &one,
			Criteria: []task.AcceptanceCriterion{step52CriterionWithAuthor("the run signed in on the website", "browser_click")}}
		require.NoError(t, taskStore.Create(tk), "fixture: create the task record")
		dod := []task.AcceptanceCriterion{step52CriterionWithAuthor("the run opened the website", "browser_navigate")}
		require.NoError(t, tools.SyncTaskGoalRecord(tools.GoalStoreForTasks(taskStore), tk, true, dod, true, nil),
			"fixture: pair the goal with a distinct, nonempty Definition of Done")
		e.w.allow(t, "goal_claim")
		// Only the external provider is scripted. The worker reports its
		// inability through the ordinary claim tool; the executor settles it.
		e.w.provider.setDefault([]providers.LLMResponse{
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-14-open", "browser_navigate",
				fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
			{ToolCalls: []providers.ToolCall{step52AskCode("s052-14-ask", "enter the code the website sent")}},
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-14-blocked", "goal_claim",
				fmt.Sprintf(`{"status":"blocked","evidence":%q}`, "Nobody can be asked in this run. The site is "+e.site))}},
			{Content: "Nobody can be asked; the task cannot continue.", FinishReason: "stop"},
		})
		require.NoError(t, e.w.al.taskExecutor.ExecuteTask(context.Background(), taskID, nil),
			"fixture: dispatch through the real scheduled-task executor")
		started, err := taskStore.Get(taskID)
		require.NoError(t, err)
		require.NotEmpty(t, started.SessionID, "fixture: dispatch persisted the run session")
		sessionID := started.SessionID
		require.Eventually(t, func() bool {
			return e.w.provider.resultForCall(sessionID, "s052-14-open") != ""
		}, 15*time.Second, 25*time.Millisecond, "fixture: the scheduled browser reached the asking page")
		require.Eventually(t, func() bool {
			return e.w.provider.resultForCall(sessionID, "s052-14-ask") != ""
		}, 3*time.Second, 25*time.Millisecond, "M-106 returns at once, without waiting for a person (S-052.14)")
		got := e.w.provider.resultForCall(sessionID, "s052-14-ask")
		require.Contains(t, got, "nobody can be asked in this run", "M-106 on the scheduled ask (S-052.14); got: %s", got)
		require.Empty(t, step52Snapshot(t, e, sessionID), "no card was raised (S-052.14)")
		require.Eventually(t, func() bool { return e.w.taskStatus(t, taskID) == task.StatusFailed },
			15*time.Second, 50*time.Millisecond, "the scheduled task ends Failed (S-052.14)")
		ended, err := taskStore.Get(taskID)
		require.NoError(t, err)
		require.Contains(t, ended.Result, e.site, "the task's result names the site (S-052.14); got: %s", ended.Result)
	})
	t.Run("channel turn", func(t *testing.T) {
		e := step52Start(t)
		sid := e.w.chatSession(t)
		e.w.provider.setScript(sid, []providers.LLMResponse{
			{ToolCalls: []providers.ToolCall{autoToolCall("s052-14-open2", "browser_navigate",
				fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/approve")))}},
			{ToolCalls: []providers.ToolCall{step52AskWatch("s052-14-ask2", "approve the sign-in on your phone: tap 47")}},
			{Content: "Nobody can be asked from this channel; I report this and stop.", FinishReason: "stop"},
		})
		step52ChannelMessage(t, e, sid, "approve the sign-in")
		parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
		got := e.w.provider.resultForCall(sid, "s052-14-ask2")
		require.Contains(t, got, "nobody can be asked from this channel", "M-106 on the channel ask (S-052.14); got: %s", got)
		require.Empty(t, step52Snapshot(t, e, sid), "no card from the channel turn (S-052.14)")
	})
}

// ---------------------------------------------------------------------------
// S-052.15 — alternate: the main agent and two helpers, each on /code. "all
// ask; the main agent asks a second time; the person writes to the main
// agent, then answers the helpers' cards": three cards, each with its agent's
// name; the second call gets M-108; the message closes only the main agent's
// card; each helper's value arrives in its own page.
//
// ---------------------------------------------------------------------------

func TestParity_S052_15_MainAndTwoHelpers_ThreeCards_M108_MessageClosesOnlyMain(t *testing.T) {
	e := step52Start(t)
	e.w.allow(t, "delegate")
	const code = "481516"

	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-h1", "delegate",
			`{"action":"run","agent_id":"mia","task":"enter the code on the first page","label":"s052-15-h1"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-h2", "delegate",
			`{"action":"run","agent_id":"mia","task":"enter the code on the second page","label":"s052-15-h2"}`)}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-15-ask1", "enter the code the website sent")}},
		{Content: "One card is still open.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "sign in with the helpers")

	// The helpers' scripts: each navigates its own page and asks.
	helperSessions := make([]string, 0, 2)
	for _, id := range []string{"s052-15-h1", "s052-15-h2"} {
		require.Eventually(t, func() bool {
			return e.w.provider.resultForCall(sid, id) != ""
		}, 30*time.Second, 25*time.Millisecond, "%s: the launch returned", id)
		raw := e.w.provider.resultForCall(sid, id)
		var launched gen.DelegateSessionResponse
		require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&launched), "got: %s", raw)
		require.NotEmpty(t, launched.SessionId)
		helperSessions = append(helperSessions, launched.SessionId)
	}
	e.w.provider.setScript(helperSessions[0], []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-open1", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-15-hask1", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-verify1", "browser_click", `{"selector":"#verify"}`)}},
		{Content: "The helper's card was answered.", FinishReason: "stop"},
	})
	e.w.provider.setScript(helperSessions[1], []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-open2", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code?plain")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-hask2", "browser_type",
			`{"selector":"#p1","ask_person":"enter the code the website sent"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-15-verify2", "browser_click", `{"selector":"#verify"}`)}},
		{Content: "The helper's card was answered.", FinishReason: "stop"},
	})

	// Three cards, each with its agent's name.
	mainCard := step52WaitOwnCard(t, e, sid)
	require.Equal(t, "Mia", mainCard.ActingAgentName, "the main agent's card names its agent (S-052.15)")
	var helperCards []gen.SessionStateSecretRequest
	for _, hsid := range helperSessions {
		require.Eventually(t, func() bool {
			for _, r := range step52SnapshotQuiet(e, hsid) {
				if r.State == "pending" && r.Recipient.Kind == "website_step" {
					return true
				}
			}
			return false
		}, 30*time.Second, 25*time.Millisecond, "the helper's card is pending")
		for _, r := range step52SnapshotQuiet(e, hsid) {
			if r.State == "pending" && r.Recipient.Kind == "website_step" {
				require.Equal(t, "Mia", r.ActingAgentName, "the helper's card names its agent (S-052.15)")
				helperCards = append(helperCards, r)
			}
		}
	}
	require.Len(t, helperCards, 2, "three cards in all: the main agent's and two helpers' (S-052.15)")
	cardSides := map[string]string{}
	for i, hsid := range helperSessions {
		cardSides[helperCards[i].RequestId] = hsid
	}

	// The main agent asks a second time while its card is open: M-108, no
	// second card. The ask is driven through the same registry entry the tool
	// uses (the loop runs a turn's tool calls one after another, so the
	// scripted second call would queue behind the parked first — the row's
	// sentence is about the ask, not about the queue).
	second, serr := e.w.al.SecretRequests().OpenSignInCard(context.Background(), secretrequest.SignInRequest{
		SessionID: sid, AgentID: "mia", ChatID: "parity-fire-chat",
		Site: e.site, Words: "ask a second time", Field: true,
		Limit: e.w.al.GetConfig().Gateway.TimeToAnswer(),
	})
	require.NoError(t, serr, "the second ask resolves")
	require.Equal(t, secretrequest.SignInAlreadyOpen, (<-second.Answer()).End, "the second call gets M-108 (S-052.15)")

	// The person writes to the main agent: only the main agent's card closes.
	step52OperatorMessage(t, e, sid, "write to the main agent")
	require.Eventually(t, func() bool {
		return step52State(t, e, sid, mainCard.RequestId) == "cancelled"
	}, 10*time.Second, 25*time.Millisecond, "the message closes the main agent's card (S-052.15)")
	for _, r := range helperCards {
		require.Equal(t, "pending", step52State(t, e, cardSides[r.RequestId], r.RequestId),
			"the helper's card stays open (S-052.15)")
	}
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// The person answers the helpers' cards; each value arrives in its own
	// page.
	for i, r := range helperCards {
		hsid := cardSides[r.RequestId]
		_, err := step52AnswerCode(e, r, step52Owner(t, e, hsid), code)
		require.NoError(t, err, "helper %d: the answer is taken", i)
	}
	require.Eventually(t, func() bool { return len(e.pages.Of("code")) == 2 },
		30*time.Second, 25*time.Millisecond, "each helper's value arrives in its own page (S-052.15)")
	posts := e.pages.Of("code")
	variants := map[string]bool{}
	for _, p := range posts {
		v, _ := p.Det["variant"].(string)
		variants[v] = true
		ok, _ := p.Det["ok"].(bool)
		require.True(t, ok, "the code was accepted on %q", v)
	}
	require.True(t, variants[""], "the first page got its value (S-052.15)")
	require.True(t, variants["plain"], "the second page got its value (S-052.15)")
}

// ---------------------------------------------------------------------------
// S-024.24 — alternate: a login card and a card for another secret (two). The
// person saves; the chat is watched live, then loaded again: neither shows a
// message that the person didn't write; the agent's next request to the model
// has it.
//
// ---------------------------------------------------------------------------

func TestParity_S024_24_LoginCardAndOtherSecretCard_SaveShowsNoInventedMessage(t *testing.T) {
	e := step52Start(t)
	const apiKey = "sk-parity-2424-value"
	cases := []struct {
		name, words, ask, answer string
		values                   map[string]string
		followUp                 []providers.LLMResponse
	}{
		{
			name: "login card", words: "sign in to the shop",
			ask:    fmt.Sprintf(`{"purpose":"sign in to the shop","website":%q}`, e.site),
			answer: "The login is saved.",
			values: map[string]string{"username": browserpages.LoginUser, "password": browserpages.LoginPassword},
			followUp: []providers.LLMResponse{
				{ToolCalls: []providers.ToolCall{autoToolCall("s024-24-open", "browser_navigate",
					fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/login")))}},
			},
		},
		{
			name: "other secret card", words: "store my key",
			ask:    `{"purpose":"store my key","variable":"API_KEY"}`,
			answer: "The key is stored.",
			values: map[string]string{"value": apiKey},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sid := e.w.chatSession(t)
			script := []providers.LLMResponse{{ToolCalls: []providers.ToolCall{
				autoToolCall("s024-24-ask", "request_secret", tc.ask),
			}}}
			script = append(script, tc.followUp...)
			script = append(script, providers.LLMResponse{Content: tc.answer, FinishReason: "stop"})
			e.w.provider.setScript(sid, script)
			parityFireDispatchChatTurn(t, e.w.al, sid, tc.words)
			card := step52WaitLoginCard(t, e, sid)
			beforeSave := e.w.provider.callCount(sid)
			submitted, err := e.w.al.SecretRequests().Submit(card.RequestId, step52Owner(t, e, sid),
				gen.SecretSubmitRequest{Values: &tc.values})
			require.NoError(t, err, "the person saves the card")
			require.Equal(t, "submitted", submitted.Card.State, "the save landed (S-024.24)")
			step52WaitSavedCardFollowUp(t, e, sid, card.RequestId, tc.answer)

			// These are independent display readers, not the raw transcript:
			// the internal follow-up input belongs to the agent, not the person.
			view, err := e.w.al.GetSessionStore().ReadTranscriptView(sid)
			require.NoError(t, err, "the watched chat reads back")
			require.Equal(t, []string{tc.words}, step52PersonWords(view.Entries),
				"the watched chat shows only what the person wrote (S-024.24)")
			page, err := e.w.al.GetSessionStore().ReadChatHistoryPage(context.Background(), sid,
				session.ChatHistoryPageOptions{Limit: session.DefaultChatHistoryLimit,
					// A fixture meter only: this row tests visibility, not carrier byte limits.
					Weigh: func(_ context.Context, p session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
						raw, jsonErr := json.Marshal(p) //nolint:musttag // The names of the fields don't matter: only the size counts.
						n := int64(len(raw))
						return session.ChatHistoryWeight{RESTBytes: n, WSBytes: n, ProjectedBytes: n}, jsonErr
					},
				})
			require.NoError(t, err, "the loaded chat reads back through its history page")
			require.False(t, page.HasEarlier, "the loaded page covers the whole short chat")
			require.False(t, page.HasLater, "the loaded page includes the follow-up")
			loaded := make([]session.TranscriptEntry, 0, len(page.Entries))
			for _, entry := range page.Entries {
				loaded = append(loaded, entry.Entry)
			}
			require.Equal(t, []string{tc.words}, step52PersonWords(loaded),
				"the loaded chat shows only what the person wrote (S-024.24)")

			// Inspect this session's immediately following request, including this
			// card's id: the first card cannot satisfy the second card's check.
			e.w.provider.mu.Lock()
			requests := append([][]providers.Message(nil), e.w.provider.prompts[sid]...)
			e.w.provider.mu.Unlock()
			require.Greater(t, len(requests), beforeSave, "the follow-up made its own model request (S-024.24)")
			next, err := json.Marshal(requests[beforeSave])
			require.NoError(t, err)
			require.True(t, strings.Contains(string(next), "Secret request "+card.RequestId+" was submitted."),
				"this chat's next request carries this card's news (S-024.24)")
			if tc.name == "login card" {
				require.True(t, strings.Contains(string(next), "Go on: open the page and type it"),
					"the next request carries the saved-login instruction (S-024.24)")
			}
			prompts := e.w.provider.promptsJSON()
			parityFireNoSecretIn(t, "S-024.24: the login value in all requests", prompts, browserpages.LoginPassword)
			parityFireNoSecretIn(t, "S-024.24: the key in all requests", prompts, apiKey)
		})
	}
}

// step52WaitSavedCardFollowUp supplies only Run's transport edge: the actual
// save message is admitted unchanged. A missing wake cannot be mistaken for
// the initial parked turn; the scripted follow-up answer must reach the chat.
func step52WaitSavedCardFollowUp(t *testing.T, e *step52World, sessionID, requestID, answer string) {
	t.Helper()
	dispatched := false
	require.Eventually(t, func() bool {
		select {
		case msg, ok := <-e.w.bus.InboundChan():
			require.True(t, ok, "the follow-up transport is open")
			if msg.Metadata[secretResumeMetadataKey] == requestID {
				require.Equal(t, sessionID, msg.SessionID, "the card's wake addresses its own chat")
				e.w.al.admitAndDispatch(context.Background(), msg)
				dispatched = true
			}
		default:
		}
		return dispatched && step52FinalAnswer(t, e, sessionID) == answer
	}, 60*time.Second, 25*time.Millisecond,
		"the saved card's follow-up finishes with %q in its own conversation (S-024.24)", answer)
}

// step52WaitLoginCard waits until a pending card stands for the session —
// the login card or another secret's card — and returns it.
func step52WaitLoginCard(t *testing.T, e *step52World, sessionID string) gen.SessionStateSecretRequest {
	t.Helper()
	var rec gen.SessionStateSecretRequest
	require.Eventually(t, func() bool {
		for _, r := range step52Snapshot(t, e, sessionID) {
			if r.State == "pending" {
				rec = r
				return true
			}
		}
		return false
	}, 30*time.Second, 25*time.Millisecond, "the card is pending")
	return rec
}

// step52PersonWords returns the person's displayed messages, in order.
func step52PersonWords(entries []session.TranscriptEntry) []string {
	var words []string
	for _, entry := range entries {
		if entry.Role == "user" {
			words = append(words, entry.Content)
		}
	}
	return words
}

// ---------------------------------------------------------------------------
// S-024.25 — happy: signed out, a login is stored; the person asks "what does
// my account page say?". The agent reads "Not signed in" on /account. Without
// a question it opens /login, signs in and answers with "Hello Mia".
//
// ---------------------------------------------------------------------------

func TestParity_S024_25_SignedOut_StoredLogin_SignsWithoutAsking_AnswersHelloMia(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	e.w.cardLogin(t, e.site)

	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-account", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/account")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-read", "browser_get_text", `{"selector":"body"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-login", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-fill1", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-fill2", "browser_type",
			`{"fields":[{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-send", "browser_click", `{"selector":"#signin"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-account2", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/account")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-25-greet", "browser_get_text", `{"selector":"#greeting"}`)}},
		{Content: "Your account page says Hello Mia.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "what does my account page say?")

	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	// The agent read "Not signed in", then signed in from the stored login.
	require.Contains(t, e.w.provider.resultForCall(sid, "s024-25-read"), "Not signed in",
		"the agent read \"Not signed in\" on /account (S-024.25)")
	signIns := e.pages.Of("login")
	require.Len(t, signIns, 1, "exactly one sign-in reached the page; got %d", len(signIns))
	ok, _ := signIns[0].Det["ok"].(bool)
	require.True(t, ok, "the stored login was accepted")
	require.Contains(t, e.w.provider.resultForCall(sid, "s024-25-greet"), "Hello Mia",
		"the account page greets (S-024.25)")
	answer := step52FinalAnswer(t, e, sid)
	require.Contains(t, answer, "Hello Mia", "the answer says \"Hello Mia\" (S-024.25); got: %s", answer)
	require.Empty(t, step52Snapshot(t, e, sid), "no card was raised (S-024.25)")
}
