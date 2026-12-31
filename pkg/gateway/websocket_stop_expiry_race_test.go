// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	// #2486 B7 release/deadline race asks for 100 repetitions. The variable
	// raises an ordinary run to that number; without it one round runs.
	wsStopRaceRepetitionsEnv = "OMNIPUS_STOP_RACE_REPETITIONS"
	// Chats that share one gateway and overlap in time, and so also the
	// smallest and the default number of repetitions.
	wsStopRaceLanes = 10
	// #2486 B7: the cut waits 3 s from the hard cut for an admitted save.
	wsStopRaceCutLimit = 3 * time.Second
	// The release moves between this much before and after the deadline.
	wsStopRaceSpread = 400 * time.Millisecond
	// Only bounds the wait for a missing done; it is not a product limit.
	wsStopRaceDoneBound = 10 * time.Second
	// The scripted reply reports 2 + 1 tokens. It is the chat's only model
	// call, so the known session total in an ordinary done is 3.
	wsStopRaceTokens = 3
	// The chat store has 64 locks, picked by a hash of the chat's id. A held
	// save keeps its lock, so overlapping chats need different ones.
	wsStopRaceStoreLocks = 64
)

const (
	wsStopRaceExpiry  = "expiry"
	wsStopRaceRelease = "release"
	wsStopRaceNobody  = "nobody"
)

// The provider's time-limit sentence starts "The model provider". No ending
// of a stopped turn may blame the provider for a save that took too long.
const wsStopRaceProviderText = "model provider"

// TestWSStopExpiryRace_ReleaseAtTheDeadline_EndsTheOldTurnExactlyOnce releases
// an admitted end save around the hard-cut deadline. In every repetition the
// browser gets one done for the stopped turn, whichever side ends it, and
// over all repetitions each side must have ended at least one turn.
func TestWSStopExpiryRace_ReleaseAtTheDeadline_EndsTheOldTurnExactlyOnce(t *testing.T) {
	total := wsStopRaceRepetitions(t)
	wins := make(map[string]int, 3)
	for first := 0; first < total; first += wsStopRaceLanes {
		last := min(first+wsStopRaceLanes, total)
		t.Run(fmt.Sprintf("repetitions_%d_to_%d", first+1, last), func(t *testing.T) {
			runWSStopRaceRound(t, first, last, total, wins)
		})
	}
	t.Logf("B7_RACE repetitions=%d expiry=%d release=%d nobody=%d", total,
		wins[wsStopRaceExpiry], wins[wsStopRaceRelease], wins[wsStopRaceNobody])
	if wins[wsStopRaceExpiry] == 0 || wins[wsStopRaceRelease] == 0 {
		t.Errorf("B7 race: did not witness both orders in %d repetitions: expiry won %d, release won %d; all outcomes: %v",
			total, wins[wsStopRaceExpiry], wins[wsStopRaceRelease], wins)
	}
}

func wsStopRaceRepetitions(t *testing.T) int {
	t.Helper()
	text := os.Getenv(wsStopRaceRepetitionsEnv)
	if text == "" {
		return wsStopRaceLanes
	}
	n, err := strconv.Atoi(text)
	require.NoError(t, err, "%s must be a whole number", wsStopRaceRepetitionsEnv)
	require.GreaterOrEqual(t, n, wsStopRaceLanes, "%s is too small to witness both orders", wsStopRaceRepetitionsEnv)
	return n
}

// wsStopRaceOffset spreads the releases around the deadline: even repetitions
// before it, odd ones after it. The cube puts most of them close to zero.
func wsStopRaceOffset(repetition, total int) time.Duration {
	steps := (total + 1) / 2
	part := float64(repetition/2+1) / float64(steps)
	offset := time.Duration(part * part * part * float64(wsStopRaceSpread))
	if repetition%2 == 0 {
		return -offset
	}
	return offset
}

// wsStopRaceChat is one repetition: its own chat, socket, fetches and hold.
type wsStopRaceChat struct {
	number   int // counted from 1, as in every message
	offset   time.Duration
	sid      string
	prompt   string
	turn     string
	a, b     *wsStopExpiryBody
	conn     *websocket.Conn
	read     *wsStopExpiryRead
	start    int // first frame after the attach
	hold     *wsStopExpiryHold
	stopSent time.Time
	deadline time.Time // hard frame seen + 3 s; at or just after the real one
	timer    *time.Timer
	released chan time.Time
	// Saves of B's end that have begun. They are counted, never held.
	secondSaves atomic.Int32
}

func (c *wsStopRaceChat) releaseAll() {
	c.a.release()
	c.b.release()
	if c.hold != nil {
		c.hold.release()
	}
}

func runWSStopRaceRound(t *testing.T, first, last, total int, wins map[string]int) {
	t.Helper()
	r := startWSStopRace(t, first, last, total)
	for _, c := range r.chats {
		c.stopWithHeldSave(t)
	}
	for _, c := range r.chats {
		c.scheduleRelease(t)
	}
	awaitWSStopRaceContenders(t, r)
	for _, c := range r.chats {
		wins[c.judge(t, r.provider)]++
	}
}

// wsStopRaceRound is one gateway whose chats all have two open fetches and a
// hold armed for the save of the first one's end.
type wsStopRaceRound struct {
	h        *WSHandler
	finish   func()
	provider *wsStopRaceProvider
	chats    []*wsStopRaceChat
}

func startWSStopRace(t *testing.T, first, last, total int) *wsStopRaceRound {
	t.Helper()
	mux := http.NewServeMux()
	fetchOrigin := httptest.NewServer(mux)
	t.Cleanup(fetchOrigin.Close)
	provider := &wsStopRaceProvider{urls: make(map[string][2]string, last-first), calls: make(map[string]int, last-first)}
	chats := make([]*wsStopRaceChat, 0, last-first)
	for i := first; i < last; i++ {
		c := &wsStopRaceChat{
			number: i + 1, offset: wsStopRaceOffset(i, total), prompt: fmt.Sprintf("B7 race %d: run the two fetches", i+1),
			a: newWSStopExpiryBody(), b: newWSStopExpiryBody(), released: make(chan time.Time, 1),
		}
		pathA, pathB := fmt.Sprintf("/%d/a", c.number), fmt.Sprintf("/%d/b", c.number)
		mux.Handle(pathA, c.a)
		mux.Handle(pathB, c.b)
		provider.urls[c.prompt] = [2]string{fetchOrigin.URL + pathA, fetchOrigin.URL + pathB}
		chats = append(chats, c)
	}
	releaseAll := func() {
		for _, c := range chats {
			c.releaseAll()
		}
	}
	t.Cleanup(releaseAll)
	h, finish, cookie := newWSStopExpiryHandler(t, provider)
	t.Cleanup(releaseAll)
	store := h.agentLoop.GetSessionStore()
	require.NotNil(t, store, "SETUP OPEN: real shared chat store")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	t.Cleanup(h.Wait)
	newWSStopRaceSessions(t, store, chats)
	browser := &sendOriginSrv{srv: srv, cookie: cookie}
	for _, c := range chats {
		c.startOldTurn(t, browser)
	}
	armWSStopRaceHolds(t, store, chats)
	// Release everything before socket/runtime cleanup even after a failure.
	t.Cleanup(releaseAll)
	return &wsStopRaceRound{h: h, finish: finish, provider: provider, chats: chats}
}

// newWSStopRaceSessions gives overlapping chats different store locks, so that
// one held save cannot delay another repetition. If the store picks its locks
// differently one day, this only stops avoiding such delays.
func newWSStopRaceSessions(t *testing.T, store *session.UnifiedStore, chats []*wsStopRaceChat) {
	t.Helper()
	owner := wsStopExpiryUser
	used := make(map[uint32]bool, len(chats))
	for _, c := range chats {
		for c.sid == "" {
			meta, err := store.NewSession(session.SessionTypeChat, "webchat", wsStopExpiryAgent)
			require.NoError(t, err)
			hash := fnv.New32a()
			_, _ = hash.Write([]byte(meta.ID))
			if lock := hash.Sum32() % wsStopRaceStoreLocks; !used[lock] {
				used[lock], c.sid = true, meta.ID
			}
		}
		require.NoError(t, store.SetMeta(c.sid, session.MetaPatch{Owner: &owner}))
	}
}

func (c *wsStopRaceChat) startOldTurn(t *testing.T, browser *sendOriginSrv) {
	t.Helper()
	c.conn = browser.dialBrowserConn(t)
	c.read = startWSStopExpiryRead(t, c.conn)
	c.read.mustWait(time.Now().Add(busDeliveryTimeout), c.setup("authenticate the socket"), wsStopExpiryKind("session_state"))
	require.NoError(t, c.conn.WriteJSON(generated.AttachSessionFrame{Type: "attach_session", SessionId: c.sid}))
	c.read.mustWait(time.Now().Add(busDeliveryTimeout), c.setup("attach the socket"), wsStopExpiryKind("catch_up_complete"))
	c.start = len(c.read.frames)
	sendWSStopExpiryMessage(t, c.conn, c.sid, uuid.NewString(), c.prompt)
	c.turn = wsStopExpiryTurn(t, c.read, c.sid, c.setup("start the turn to stop"))
	for _, body := range []*wsStopExpiryBody{c.a, c.b} {
		select {
		case <-body.entered:
		case <-time.After(busDeliveryTimeout):
			t.Fatal(c.setup("both fetch bodies must have entered"))
		}
	}
}

func (c *wsStopRaceChat) setup(what string) string {
	return fmt.Sprintf("SETUP OPEN: repetition %d: %s", c.number, what)
}

// armWSStopRaceHolds parks each chat's own first settlement of A. The seam is
// one callback for the whole process, so it picks the hold by the chat's id.
func armWSStopRaceHolds(t *testing.T, store *session.UnifiedStore, chats []*wsStopRaceChat) {
	t.Helper()
	bySession := make(map[string]*wsStopRaceChat, len(chats))
	for _, c := range chats {
		target, running, found, err := store.LocateChatToolCall(c.sid, wsStopExpiryA)
		require.NoError(t, err)
		require.True(t, found, c.setup("A must have a saved running record"))
		require.Equal(t, "running", running.Status, c.setup("A has not been released"))
		c.hold = &wsStopExpiryHold{
			want:  wsStopExpiryWitness{store, c.sid, target, wsStopExpiryA, "success"},
			first: make(chan wsStopExpiryWitness, 1), unblock: make(chan struct{}),
		}
		c.hold.release = sync.OnceFunc(func() { close(c.hold.unblock) })
		bySession[c.sid] = c
	}
	session.SetToolCallSettleHoldForTest(func(s *session.UnifiedStore, chat string, addr session.ArchiveAddress, id session.ToolCallID, status string) {
		c := bySession[chat]
		if c == nil || s != store {
			return
		}
		if id == wsStopExpiryB {
			c.secondSaves.Add(1)
			return
		}
		if id != wsStopExpiryA {
			return
		}
		h := c.hold
		got := wsStopExpiryWitness{s, chat, addr, id, status}
		if h.observed.Add(1) != 1 {
			return
		}
		h.first <- got
		if got == h.want {
			<-h.unblock
		}
	})
	t.Cleanup(func() { session.SetToolCallSettleHoldForTest(nil) })
}

// stopWithHeldSave presses Stop, then lets A finish, so its ordinary save is
// admitted before the hard cut and is parked inside the store append.
func (c *wsStopRaceChat) stopWithHeldSave(t *testing.T) {
	t.Helper()
	_, c.stopSent = sendWSStopExpiryCancel(t, c.conn, c.read, c.sid, c.turn)
	hardCut := c.stopSent.Add(wsStopExpiryGrace)
	// The Pong proves that the synchronous Stop handler returned. The held
	// save therefore cannot block this socket.
	require.NoError(t, c.conn.WriteJSON(generated.PingFrame{Type: "ping"}))
	c.read.mustWait(hardCut, c.setup("the Stop handler must return before the hard cut"), wsStopExpiryKind("pong"))
	c.a.release()
	c.hold.await(t, hardCut)
}

// awaitHardCut finds the deadline of this chat's own cut. The "hard" frame is
// published right after the cut starts its 3 s, so the noted deadline is late
// by the frame's delivery time only, and never early.
func (c *wsStopRaceChat) awaitHardCut(t *testing.T) {
	t.Helper()
	hard := c.read.mustWait(c.stopSent.Add(wsStopExpiryGrace+wsStopRaceCutLimit-wsStopRaceSpread),
		c.setup("the hard cut must show well before its deadline"), func(f wsStopExpiryFrame) bool {
			return f.kind == "cancel_stage" && decodeWSStopExpiry[generated.CancelStageFrame](t, f).Stage == "hard"
		})
	c.deadline = hard.at.Add(wsStopRaceCutLimit)
}

// scheduleRelease aims at that deadline plus the planned offset; the spread
// covers the small lateness on both sides.
func (c *wsStopRaceChat) scheduleRelease(t *testing.T) {
	t.Helper()
	c.awaitHardCut(t)
	c.timer = time.AfterFunc(time.Until(c.deadline.Add(c.offset)), func() {
		c.released <- time.Now()
		c.hold.release()
	})
	t.Cleanup(func() { c.timer.Stop() })
}

// awaitWSStopRaceContenders returns when both sides are finished in each chat:
// the terminal frame is out, the parked save is released, and drain is over.
func awaitWSStopRaceContenders(t *testing.T, r *wsStopRaceRound) {
	t.Helper()
	for _, c := range r.chats {
		// A missing done is reported by judge, together with all frames.
		c.read.wait(c.deadline.Add(wsStopRaceSpread+wsStopRaceDoneBound), wsStopExpiryKind("done"))
	}
	for _, c := range r.chats {
		select {
		case at := <-c.released:
			t.Logf("B7_RACE repetition=%d planned_offset=%s actual_offset=%s", c.number, c.offset, at.Sub(c.deadline))
		case <-time.After(busDeliveryTimeout):
			t.Fatal(c.setup("the planned release never ran"))
		}
	}
	r.drain(t)
}

// drain expects released saves. It lets B's late body return, waits until the
// stopped turns are gone and the turn workers have drained, and then reads
// each socket past a Pong and one more window, which would show a second done.
func (r *wsStopRaceRound) drain(t *testing.T) {
	t.Helper()
	sids := make([]string, 0, len(r.chats))
	for _, c := range r.chats {
		c.b.release()
		sids = append(sids, c.sid)
	}
	require.Empty(t, r.h.agentLoop.AwaitStoppedTurns(context.Background(), sids), "B7 race: a stopped turn still runs after its save was released")
	r.finish()
	for _, c := range r.chats {
		require.NoError(t, c.conn.WriteJSON(generated.PingFrame{Type: "ping"}), "repetition %d: socket must stay open", c.number)
		c.read.mustWait(time.Now().Add(busDeliveryTimeout), fmt.Sprintf("repetition %d: drain queued frames through a Pong", c.number), wsStopExpiryKind("pong"))
	}
	late := time.Now().Add(wsStopExpiryLateWindow)
	for _, c := range r.chats {
		c.read.wait(late, func(wsStopExpiryFrame) bool { return false })
	}
}

// judge reports every broken rule of one repetition and returns its winner.
func (c *wsStopRaceChat) judge(t *testing.T, provider *wsStopRaceProvider) string {
	t.Helper()
	frames := c.read.frames[c.start:]
	winner, problems := judgeWSStopRace(frames, c.sid, c.turn)
	if c.read.err != nil {
		problems = append(problems, fmt.Sprintf("the socket failed: %v", c.read.err))
	}
	if n := c.hold.observed.Load(); n != 1 {
		problems = append(problems, fmt.Sprintf("want one end save of A, got %d", n))
	}
	if n := provider.count(c.prompt); n != 1 {
		problems = append(problems, fmt.Sprintf("want one model call for the stopped turn, got %d", n))
	}
	dones := 0
	for _, f := range frames {
		if f.kind == "done" {
			dones++
		}
	}
	t.Logf("B7_RACE repetition=%d planned_offset=%s winner=%q done=%d problems=%d", c.number, c.offset, winner, dones, len(problems))
	if len(problems) > 0 {
		t.Errorf("B7 race: repetition %d (release planned %s from the deadline), winner %s: %s\nframes seen, timed from the deadline:\n%s",
			c.number, c.offset, winner, strings.Join(problems, "; "), describeWSStopRace(frames, c.deadline))
	}
	return winner
}

// judgeWSStopRace applies the B7 rules to what one browser received.
//
// Expiry owns the ending whenever an end was unsaved at the deadline. That
// includes a first save that finished just before it, while the second had not
// begun: the first result may then precede the save error. Expiry ends the turn
// as failed and leaves the session total out.
//
// The ordinary finalization owns it only when every end was saved in time. It
// knows the total, and has no save error to show and no reason to be failed:
// the race never makes a save fail.
func judgeWSStopRace(frames []wsStopExpiryFrame, sid, turn string) (string, []string) {
	problems := make([]string, 0, 4)
	var dones, notices, doneIndex, noticeIndex int
	var done generated.DoneFrame
	var notice generated.ErrorFrame
	for i, f := range frames {
		switch f.kind {
		case "done":
			dones++
			doneIndex, done = i, generated.DoneFrame{}
			if err := json.Unmarshal(f.data, &done); err != nil {
				problems = append(problems, fmt.Sprintf("unreadable done: %v", err))
			}
			if done.SessionId != sid || wsStopExpiryValue(done.TurnId) != turn {
				problems = append(problems, fmt.Sprintf("a done names session %q turn %q, want session %q turn %q",
					done.SessionId, wsStopExpiryValue(done.TurnId), sid, turn))
			}
		case "error":
			notices++
			noticeIndex, notice = i, generated.ErrorFrame{}
			if err := json.Unmarshal(f.data, &notice); err != nil {
				problems = append(problems, fmt.Sprintf("unreadable error: %v", err))
			}
			if notice.Message != agent.MessageNotSavedReply || wsStopExpiryValue(notice.SessionId) != sid {
				problems = append(problems, fmt.Sprintf("want only the save error of session %q, got %q for session %q",
					sid, notice.Message, wsStopExpiryValue(notice.SessionId)))
			}
		default:
			if strings.Contains(string(f.data), wsStopRaceProviderText) {
				problems = append(problems, "a "+f.kind+" blames the model provider: "+string(f.data))
			}
		}
	}
	if dones != 1 {
		return wsStopRaceNobody, append(problems, fmt.Sprintf("want exactly one done for the stopped turn, got %d (and %d errors)", dones, notices))
	}
	if done.Stats == nil {
		return wsStopRaceNobody, append(problems, "the done has no stats: neither side's normal ending")
	}
	for _, f := range frames[doneIndex+1:] {
		switch f.kind {
		case "turn_started", "tool_call_start", "tool_call_result", "tool_result_projection", "token":
			problems = append(problems, "a late "+f.kind+" of the old turn followed its done")
		}
	}
	failed, total := wsStopExpiryValue(done.Stats.TurnFailed), done.Stats.SessionTokensTotal
	if failed && total == nil {
		if notices != 1 || noticeIndex >= doneIndex || wsStopExpiryValue(notice.Seq) <= 0 ||
			wsStopExpiryValue(notice.Seq) >= wsStopExpiryValue(done.Seq) {
			problems = append(problems, fmt.Sprintf("expiry must send exactly one save error before its failed done; got %d errors, last error seq %d, done seq %d",
				notices, wsStopExpiryValue(notice.Seq), wsStopExpiryValue(done.Seq)))
		}
		return wsStopRaceExpiry, problems
	}
	if total == nil || *total != wsStopRaceTokens {
		problems = append(problems, fmt.Sprintf("an ordinary done must carry the known session total %d, got %s", wsStopRaceTokens, wsStopRaceText(total)))
	}
	if failed || notices != 0 {
		problems = append(problems, fmt.Sprintf("an ordinary done means that every end was saved in time; got failed=%t with %d errors", failed, notices))
	}
	return wsStopRaceRelease, problems
}

func wsStopRaceText(n *int) string {
	if n == nil {
		return "none"
	}
	return strconv.Itoa(*n)
}

func describeWSStopRace(frames []wsStopExpiryFrame, deadline time.Time) string {
	lines := make([]string, 0, len(frames))
	for _, f := range frames {
		line := fmt.Sprintf("  %+dms %s", f.at.Sub(deadline).Milliseconds(), f.kind)
		if f.kind == "done" || f.kind == "error" || f.kind == "cancel_stage" {
			line += " " + string(f.data)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// wsStopRaceProvider scripts one reply per chat: the two fetches to be stopped.
type wsStopRaceProvider struct {
	urls  map[string][2]string // by prompt; not written after the setup
	mu    sync.Mutex
	calls map[string]int
}

func (*wsStopRaceProvider) GetDefaultModel() string { return terminalMessageModel }

func (p *wsStopRaceProvider) count(prompt string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[prompt]
}

func (p *wsStopRaceProvider) Chat(_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	var prompt string
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" && !messages[i].Volatile {
			prompt = messages[i].Content
			break
		}
	}
	p.mu.Lock()
	p.calls[prompt]++
	n := p.calls[prompt]
	p.mu.Unlock()
	urls, known := p.urls[prompt]
	if !known || n != 1 {
		return nil, fmt.Errorf("B7 race fixture: unexpected model request %d for %q", n, prompt)
	}
	return &providers.LLMResponse{
		FinishReason: "tool_calls",
		Usage:        &providers.UsageInfo{PromptTokens: 2, CompletionTokens: 1, TotalTokens: wsStopRaceTokens},
		ToolCalls: []providers.ToolCall{
			{ID: wsStopExpiryA, Function: &providers.FunctionCall{Name: wsStopExpiryTool, Arguments: fmt.Sprintf(`{"url":%q}`, urls[0])}},
			{ID: wsStopExpiryB, Function: &providers.FunctionCall{Name: wsStopExpiryTool, Arguments: fmt.Sprintf(`{"url":%q}`, urls[1])}},
		},
	}, nil
}

func (p *wsStopRaceProvider) ChatStream(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any, _ func(string), _ providers.OnToolCallProgress) (*providers.LLMResponse, error) {
	return p.Chat(ctx, messages, defs, model, opts)
}

// TestWSStopExpiryRace_JudgeRejectsEveryBrokenEnding feeds the rules above
// hand-written frames, so a green race cannot come from rules that accept all.
func TestWSStopExpiryRace_JudgeRejectsEveryBrokenEnding(t *testing.T) {
	const (
		expired     = `{"type":"done","session_id":"s","turn_id":"old","seq":9,"stats":{"turn_failed":true}}`
		ordinary    = `{"type":"done","session_id":"s","turn_id":"old","seq":9,"stats":{"tokens":3,"session_tokens_total":3}}`
		ordFailed   = `{"type":"done","session_id":"s","turn_id":"old","seq":9,"stats":{"session_tokens_total":3,"turn_failed":true}}`
		wrongTotal  = `{"type":"done","session_id":"s","turn_id":"old","seq":9,"stats":{"session_tokens_total":0}}`
		otherTurn   = `{"type":"done","session_id":"s","turn_id":"new","seq":9,"stats":{"session_tokens_total":3}}`
		bare        = `{"type":"done","session_id":"s","turn_id":"old","seq":9}`
		result      = `{"type":"tool_call_result","session_id":"s"}`
		blame       = `{"type":"token","session_id":"s","content":"The model provider didn’t answer this request in time."}`
		wrongNotice = `{"type":"error","session_id":"s","seq":8,"message":"something else"}`
	)
	saveError := fmt.Sprintf(`{"type":"error","session_id":"s","seq":8,"message":%q}`, agent.MessageNotSavedReply)
	for _, tc := range []struct {
		name, winner, problem string // an empty problem means a valid ending
		frames                []string
	}{
		{"expiry", wsStopRaceExpiry, "", []string{saveError, expired}},
		{"release", wsStopRaceRelease, "", []string{result, ordinary}},
		{"expiry after the first save finished in time", wsStopRaceExpiry, "", []string{result, saveError, expired}},
		{"release after a save error", wsStopRaceRelease, "failed=true with 1 errors", []string{saveError, ordFailed}},
		{"no done", wsStopRaceNobody, "exactly one done for the stopped turn, got 0", []string{saveError}},
		{"both sides end the turn", wsStopRaceNobody, "exactly one done for the stopped turn, got 2", []string{saveError, expired, ordinary}},
		{"another turn", wsStopRaceRelease, `turn "new"`, []string{otherTurn}},
		{"no stats", wsStopRaceNobody, "no stats", []string{bare}},
		{"expiry without its save error", wsStopRaceExpiry, "exactly one save error before", []string{expired}},
		{"expiry with two save errors", wsStopRaceExpiry, "exactly one save error before", []string{saveError, saveError, expired}},
		{"expiry with its save error after done", wsStopRaceExpiry, "exactly one save error before", []string{expired, saveError}},
		{"expiry with another error", wsStopRaceExpiry, "want only the save error", []string{wrongNotice, expired}},
		{"late result after expiry", wsStopRaceExpiry, "late tool_call_result", []string{saveError, expired, result}},
		{"late result after release", wsStopRaceRelease, "late tool_call_result", []string{ordinary, result}},
		{"reply that blames the provider", wsStopRaceRelease, "blames the model provider", []string{blame, ordinary}},
		{"release that is failed for no reason", wsStopRaceRelease, "failed=true with 0 errors", []string{ordFailed}},
		{"release that hides a save error", wsStopRaceRelease, "failed=false with 1 errors", []string{saveError, ordinary}},
		{"release with a wrong total", wsStopRaceRelease, "session total 3, got 0", []string{wrongTotal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := make([]wsStopExpiryFrame, 0, len(tc.frames))
			for _, text := range tc.frames {
				f := wsStopExpiryFrame{data: []byte(text)}
				require.NoError(t, json.Unmarshal(f.data, &f.raw))
				require.NoError(t, json.Unmarshal(f.raw["type"], &f.kind))
				frames = append(frames, f)
			}
			winner, problems := judgeWSStopRace(frames, "s", "old")
			require.Equal(t, tc.winner, winner)
			if tc.problem == "" {
				require.Empty(t, problems)
				return
			}
			require.Len(t, problems, 1)
			require.Contains(t, problems[0], tc.problem)
		})
	}
}
