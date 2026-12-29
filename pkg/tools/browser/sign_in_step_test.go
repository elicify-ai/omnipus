package browser

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const testCode = "481516"

// testCard stands in for the card in the chat. open is what the person does once
// they see it; what it returns is their answer, nil for none.
type testCard struct {
	*j5LoginResolver
	open   func() *tools.SignInAnswer
	asked  []tools.SignInAsk
	answer chan tools.SignInAnswer
	closed []tools.SignInEnd
}

func (c *testCard) OpenSignInCard(_ context.Context, ask tools.SignInAsk) (tools.SignInCard, error) {
	c.asked, c.answer, c.closed = append(c.asked, ask), make(chan tools.SignInAnswer, 1), nil
	if answer := c.open(); answer != nil {
		c.answer <- *answer
	}
	return c, nil
}

func (c *testCard) Answer() <-chan tools.SignInAnswer { return c.answer }

func (c *testCard) Close(end tools.SignInEnd) tools.SignInEnd {
	c.closed = append(c.closed, end)
	return c.closed[0]
}

func answered(end tools.SignInEnd, code string) func() *tools.SignInAnswer {
	return func() *tools.SignInAnswer {
		answer := tools.NewSignInAnswer(end, 10*time.Minute, code)
		return &answer
	}
}

// signInTest is a browser on a page, with the person's part in the test's hands.
type signInTest struct {
	registry *tools.ToolRegistry
	mgr      *BrowserManager
	card     *testCard
	pages    *a16Pages
	opened   []string
}

func newSignInTest(t *testing.T, html string) *signInTest {
	t.Helper()
	s := &signInTest{registry: tools.NewToolRegistry(), pages: a16PageServer(t)}
	cfg := parityCfg(t)
	cfg.TakeControlEnabled = true
	s.mgr = registerToolsForTestAs(t, s.registry, cfg, security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}),
		func(mgr *BrowserManager) ManagerResolver {
			s.card = &testCard{j5LoginResolver: &j5LoginResolver{fixedResolver: newFixedResolver(mgr)}}
			return s.card
		})
	parityNavigate(t, s.registry, s.pages.serveAt(t, "/step", "<!doctype html>"+html))
	return s
}

func (s *signInTest) eval(t *testing.T, js string) string {
	t.Helper()
	res := parityExec(t, s.registry, "browser_evaluate", map[string]any{"js": js})
	require.False(t, res.IsError, res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	return text
}

// does is a person who changes the page and doesn't answer.
func (s *signInTest) does(t *testing.T, js string) func() *tools.SignInAnswer {
	return func() *tools.SignInAnswer { s.eval(t, js); return nil }
}

func askCode(more map[string]any) map[string]any {
	args := map[string]any{"selector": "#code", "ask_person": "The code from the text message"}
	for name, value := range more {
		args[name] = value
	}
	return args
}

func TestSignInStep_Code_GoesIntoTheField(t *testing.T) {
	s := newSignInTest(t, `<input id="code" value="old">`)
	// Another call works while the card is open.
	s.card.open = func() *tools.SignInAnswer { s.eval(t, "'x'"); return answered(tools.SignInAnswered, testCode)() }
	res := parityExec(t, s.registry, "browser_type", askCode(nil))

	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, testCode, s.eval(t, "code.value"))
	got := decodeJSON(t, res.ForLLM)
	require.Equal(t, "filled", got["state"])
	require.NotContains(t, got, "note")
	require.Empty(t, res.Hint)
	require.NotContains(t, res.ForLLM, testCode)
	require.Equal(t, tools.SignInAnswered, s.card.closed[0])
	require.Equal(t, []tools.SignInAsk{{Site: s.pages.url, Words: "The code from the text message", Field: true}}, s.card.asked)
}

func TestSignInStep_Code_SixBoxes(t *testing.T) {
	for _, tc := range []struct {
		name, box string
		args      map[string]any
	}{
		{"for one character", `<input maxlength="1">`, nil},
		{"without a mark, slowly", `<input>`, map[string]any{"slowly": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, strings.Repeat(tc.box, 6)+`<script>
var boxes = [...document.querySelectorAll('input')];
boxes[0].id = 'code';
boxes.forEach((box, i) => box.addEventListener('input', () => { if (box.value && boxes[i + 1]) { boxes[i + 1].focus(); } }));
</script>`)
			s.card.open = answered(tools.SignInAnswered, testCode)
			res := parityExec(t, s.registry, "browser_type", askCode(tc.args))
			require.False(t, res.IsError, res.ForLLM)
			require.Equal(t, "4,8,1,5,1,6", s.eval(t, "boxes.map(box => box.value).join()"))
		})
	}
}

// The card belongs to one element on one website. When that is gone, nothing is
// typed, before the answer and after it.
func TestSignInStep_Code_ThePageChanges(t *testing.T) {
	elsewhere := a16PageServer(t)
	other := strings.Replace(elsewhere.serveAt(t, "/step", `<!doctype html><input id="code">`), "127.0.0.1", "localhost", 1)
	for name, change := range map[string]string{
		"another website": fmt.Sprintf("setTimeout(() => { location.href = %q }, 50); 'x'", other),
		"another field":   "code.outerHTML = '<input id=\"code\">'; 'x'",
		"no field":        "code.remove(); 'x'",
	} {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, after the answer %v", name, late), func(t *testing.T) {
				s := newSignInTest(t, `<input id="code">`)
				s.card.open = s.does(t, change)
				if late {
					s.card.open = func() *tools.SignInAnswer {
						s.eval(t, change)
						time.Sleep(700 * time.Millisecond)
						return answered(tools.SignInAnswered, testCode)()
					}
				}
				started := time.Now()
				res := parityExec(t, s.registry, "browser_type", askCode(nil))
				require.True(t, res.IsError, res.ForLLM)
				require.Contains(t, res.ForLLM, "the page has changed since the card was shown (now: http://")
				require.NotContains(t, res.ForLLM, testCode)
				require.Less(t, time.Since(started), 5*time.Second)
				require.Equal(t, tools.SignInPageChanged, s.card.closed[0])
				require.NotContains(t, s.eval(t, "[...document.querySelectorAll('input')].map(e => e.value).join() + '.'"), "4")
			})
		}
	}
}

func TestSignInStep_TheCardEndsWithoutAnAnswer(t *testing.T) {
	s := newSignInTest(t, `<input id="code">`)
	for end, says := range map[tools.SignInEnd]string{
		tools.SignInCancelled: "browser_type: the person closed the card, so nothing was entered. Say in your answer what the website " +
			"still needs and that you can show the card again, and end your turn. Never ask for the code in the chat. " +
			"Ask again only after the person has written.",
		tools.SignInExpired:           "browser_type: nobody answered the card within 10 minutes, so nothing was entered.",
		tools.SignInPersonWrote:       "browser_type: the person wrote a message instead of answering the card, so I closed it.",
		tools.SignInNobodyInRun:       s.pages.url + " asks for a second step, and nobody can be asked in this run.",
		tools.SignInNobodyFromChannel: "nobody can be asked from this channel.",
		tools.SignInAlreadyOpen:       "browser_type: a secure card of yours is still open in this chat",
	} {
		s.card.open = answered(end, "")
		res := parityExec(t, s.registry, "browser_type", askCode(nil))
		require.True(t, res.IsError, end)
		require.Contains(t, res.ForLLM, says)
	}
	require.Empty(t, s.eval(t, "code.value"))
}

func TestSignInStep_APersonTakesTheWheel(t *testing.T) {
	s := newSignInTest(t, `<input id="code">`)
	s.card.open = func() *tools.SignInAnswer {
		s.mgr.Live().SetHandoverPending(testSessionID, "test")
		return nil
	}
	res := parityExec(t, s.registry, "browser_type", askCode(nil))
	require.Contains(t, res.ForLLM, personDrivingReason)
	require.NotNil(t, res.Deferred)
	require.Equal(t, tools.SignInPersonDrives, s.card.closed[0])

	// They still hold it, so there is no second card.
	res = parityExec(t, s.registry, "browser_type", askCode(nil))
	require.Contains(t, res.ForLLM, personDrivingReason)
	require.Len(t, s.card.asked, 1)
}

func TestSignInStep_NobodyIsAskedForNothing(t *testing.T) {
	s := newSignInTest(t, `<input id="code" disabled><input id="fixed" readonly><button id="go">Go</button>`)
	for _, tc := range []struct {
		tool string
		args map[string]any
		says string
	}{
		{"browser_type", askCode(nil), `element "#code" is switched off (disabled). Nothing was done to it. ` +
			"Read the page to see what it still needs. If it only needs time, try again."}, // M-151
		{"browser_type", askCode(map[string]any{"selector": "#fixed"}), "can't be edited right now (it is read-only or disabled), so nobody was asked"},
		{"browser_type", askCode(map[string]any{"selector": "#go"}), "this is not a text field, so nobody was asked"},
		{"browser_type", askCode(map[string]any{"text": "a"}), "ask_person and text can't be used together. Nothing was done."},
		{"browser_type", askCode(map[string]any{"saved_login": "password"}), "ask_person and saved_login can't be"},
		{"browser_type", askCode(map[string]any{"ask_person": " "}), "in 1 to 500 characters"},
		{"browser_wait", map[string]any{"ask_person": "Tap 47", "state": "download"}, `ask_person and state "download" can't be`},
	} {
		res := parityExec(t, s.registry, tc.tool, tc.args)
		require.True(t, res.IsError, "%v", tc.args)
		require.Contains(t, res.ForLLM, tc.says)
	}
	require.Empty(t, s.card.asked)
}

// The card has its own time, and the code replaces what the field held.
func TestSignInStep_OptionsWithoutEffect(t *testing.T) {
	s := newSignInTest(t, `<input id="code" value="old"><p id="wait">Approve on your phone</p>`)
	s.card.open = answered(tools.SignInAnswered, testCode)
	res := parityExec(t, s.registry, "browser_type", askCode(map[string]any{"clear": true}))
	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, testCode, s.eval(t, "code.value"))

	s.card.open = s.does(t, "setTimeout(() => document.getElementById('wait').remove(), 1500); 'x'")
	res = parityExec(t, s.registry, "browser_wait",
		map[string]any{"selector": "#wait", "state": "gone", "ask_person": "Tap 47", "timeout_ms": 100})
	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, true, decodeJSON(t, res.ForLLM)["gone"])
	require.Len(t, s.card.asked, 2)
}

func TestSignInStep_Approval(t *testing.T) {
	const page = `<p id="wait">Approve on your phone</p><p id="in" hidden>Signed in</p>`
	for _, tc := range []struct {
		name, state, selector string
		person                func(t *testing.T, s *signInTest) func() *tools.SignInAnswer
		result                map[string]any
		now                   string // the page afterwards, "" when it is as before
	}{
		{"the element comes", "visible", "#in", func(t *testing.T, s *signInTest) func() *tools.SignInAnswer {
			return s.does(t, "document.getElementById('in').hidden = false; 'x'")
		}, map[string]any{"found": true}, "/step"},
		{"the element goes", "gone", "#wait", func(t *testing.T, s *signInTest) func() *tools.SignInAnswer {
			return s.does(t, "document.getElementById('wait').remove(); 'x'")
		}, map[string]any{"gone": true}, "/step"},
		{"the page moves on", "visible", "#in", func(t *testing.T, s *signInTest) func() *tools.SignInAnswer {
			next := s.pages.serveAt(t, "/next", "<!doctype html>next")
			return s.does(t, fmt.Sprintf("setTimeout(() => { location.href = %q }, 50); 'x'", next))
		}, map[string]any{"moved_on": true}, "/next"},
		{"they say it is done", "visible", "#in", func(*testing.T, *signInTest) func() *tools.SignInAnswer {
			return answered(tools.SignInAnswered, "")
		}, map[string]any{"found": false}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, page)
			s.card.open = tc.person(t, s)
			res := parityExec(t, s.registry, "browser_wait",
				map[string]any{"selector": tc.selector, "state": tc.state, "ask_person": "Tap 47 on your phone"})
			require.False(t, res.IsError, res.ForLLM)
			got := decodeJSON(t, res.ForLLM)
			for name, want := range tc.result {
				require.Equal(t, want, got[name], res.ForLLM)
			}
			note := "The person says it is done, but the page has not changed yet. Look at the page before you go on."
			if tc.now != "" {
				note = "The page has moved on (now: " + s.pages.url + tc.now + "). That does not say whether the approval " +
					"was given or denied. Read the page."
			}
			require.Equal(t, note, got["note"])
			require.Empty(t, res.Hint)
			require.Len(t, s.card.asked, 1)
			require.False(t, s.card.asked[0].Field)
		})
	}
}

func TestSignInStep_ApprovalThatIsThereNeedsNobody(t *testing.T) {
	s := newSignInTest(t, `<p id="in">Signed in</p>`)
	for state, says := range map[string]string{
		"visible": "It was already there, so no card was shown.",
		"gone":    "It was not on the page when I looked first, so no card was shown.",
	} {
		selector := "#in"
		if state == "gone" {
			selector = "#never-there"
		}
		res := parityExec(t, s.registry, "browser_wait",
			map[string]any{"selector": selector, "state": state, "ask_person": "Tap 47"})
		require.False(t, res.IsError, res.ForLLM)
		require.Contains(t, decodeJSON(t, res.ForLLM)["note"], says)
	}
	require.Empty(t, s.card.asked)
}

// A tab that nobody uses is closed after a while, but not while a card is open.
func TestSignInStep_TheTabStaysOpen(t *testing.T) {
	s := newSignInTest(t, `<input id="code">`)
	s.mgr.cfg.IdleTTL = 2 * time.Second
	s.card.open = func() *tools.SignInAnswer {
		go func() {
			for range 5 {
				time.Sleep(time.Second)
				s.mgr.ReapIdleSessions()
			}
			s.card.answer <- *answered(tools.SignInAnswered, testCode)()
		}()
		return nil
	}
	res := parityExec(t, s.registry, "browser_type", askCode(nil))
	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, testCode, s.eval(t, "code.value"))
}
