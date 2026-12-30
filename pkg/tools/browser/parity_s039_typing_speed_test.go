package browser

// parity_s039_typing_speed_test.go — FR-039, the typing-speed rows
// (S-039.1 to .6). Oracles: FR-039 ("browser_type MUST put text in at once,
// whatever its length, with the events a page expects (beforeinput, input,
// and change when the field is left, as today), so 5,000 characters take
// under 1 second"), the option slowly ("types every text of the call with
// real key events"), and the rows of the FR-039 table — never the type
// code's own behaviour.
//
// RED today if the tool still presses one key per character: 5,000 key
// presses cannot be under 1 second. The exact-text and input-event legs are
// judged in the page itself, so the oracle is the page's own state, not the
// result text.
//
// Planted mistake across the rows: per-character typing where text goes in
// at once, text put in without the events a page expects, a slowly call
// that never presses a real key, a line break that submits the form, or a
// field that shows something else without the result saying so.

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// TestParity_S039_1_Type5000Chars_Under1s_Exact_InputEvent — a text area;
// type 5,000 characters → within 1 s; the exact text; the page saw an input
// event.
func TestParity_S039_1_Type5000Chars_Under1s_Exact_InputEvent(t *testing.T) {
	registry, _, _ := parityS050Registry(t)
	rp := restStart(t)

	parityNavigate(t, registry, rp.URL("/textarea"))

	// Exactly 5,000 characters, with markers at both ends so a shortened or
	// reordered delivery cannot pass by accident.
	typed := "S039-START-" + strings.Repeat("a", 4980) + "-S039-END"
	require.Len(t, typed, 5000)

	// A context guard so a slow per-character tool still returns and the
	// timing assertion reports the miss instead of running for minutes.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	began := time.Now()
	res := parityExecCtx(t, registry, "browser_type", ctx, map[string]any{"selector": "#ta", "text": typed})
	elapsed := time.Since(began)

	require.NotNil(t, res)
	require.False(t, res.IsError, "the type must succeed; got: %s", res.ForLLM)
	require.Less(t, elapsed, time.Second,
		"5,000 characters must be put in at once — under 1 second (FR-039); took %v", elapsed)

	// The exact text, judged inside the page: an equality against the very
	// string that was sent (JSON-quoted, so the literal is JS-safe).
	quoted, err := json.Marshal(typed)
	require.NoError(t, err, "the typed text must marshal as a JS string literal; err: %v", err)
	eq := parityExec(t, registry, "browser_evaluate", map[string]any{
		"js": "document.getElementById('ta').value === " + string(quoted),
	})
	require.NotNil(t, eq)
	require.False(t, eq.IsError, "the value read-back must succeed; got: %s", eq.ForLLM)
	require.Contains(t, eq.ForLLM, "true",
		"the text area must hold the exact 5,000 characters that were typed (S-039.1); got: %s", eq.ForLLM)

	// The page saw an input event: the page counts them itself.
	saw := parityExec(t, registry, "browser_evaluate", map[string]any{
		"js": "String(window.__inputs >= 1)",
	})
	require.NotNil(t, saw)
	require.False(t, saw.IsError, "the event counter read-back must succeed; got: %s", saw.ForLLM)
	require.Contains(t, saw.ForLLM, "true",
		"the page must have seen an input event (FR-039: the events a page expects); got: %s", saw.ForLLM)
}

// s039Edits counts the page's own records of one edit-event kind for one
// target (the per-call event counts of FR-039).
func s039Edits(srv *browserpages.Server, kind, target string) int {
	n := 0
	for _, r := range srv.Of("edit") {
		typ, _ := r.Det["type"].(string)
		tgt, _ := r.Det["target"].(string)
		if typ == kind && tgt == target {
			n++
		}
	}
	return n
}

// s039Events collects the key and input records of the page in the order
// the events fired (each record carries the page's own sequence number).
type s039Event struct {
	kind, what, key string
	seq             float64
}

func s039Events(srv *browserpages.Server, target string) []s039Event {
	var out []s039Event
	for _, r := range srv.Of("key") {
		tgt, _ := r.Det["target"].(string)
		if tgt != target {
			continue
		}
		what, _ := r.Det["type"].(string)
		key, _ := r.Det["key"].(string)
		seq, _ := r.Det["seq"].(float64)
		out = append(out, s039Event{"key", what, key, seq})
	}
	for _, r := range srv.Of("edit") {
		tgt, _ := r.Det["target"].(string)
		typ, _ := r.Det["type"].(string)
		seq, _ := r.Det["seq"].(float64)
		if tgt == target && typ == "input" {
			out = append(out, s039Event{"edit", "input", "", seq})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

// TestParity_S039_2_TypeAtOnce_OneBeforeinputOneInput_NoKeyEvent_ChangeOnLeave —
// /keys, empty field; type "Anna" → exactly "Anna"; the page saw one
// beforeinput, one input and no key event; change when the field is left
// (spec S-039.2). RED on a tree that still presses one key per character:
// four letters of keys are four key events the page must not see.
func TestParity_S039_2_TypeAtOnce_OneBeforeinputOneInput_NoKeyEvent_ChangeOnLeave(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/keys"))

	needTool(t, registry, "browser_type", "FR-039/S-039.2")
	res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#area", "text": "Anna"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, "Anna", formValue(t, registry, "#area"),
		"the field holds exactly Anna (spec S-039.2)")

	// The page's own records travel from the page to the server after the
	// call, so each count is awaited.
	// The page names a target by its id, without the locator's mark.
	require.Eventually(t, func() bool { return s039Edits(srv, "beforeinput", "area") == 1 },
		3*time.Second, 25*time.Millisecond,
		"the page saw one beforeinput (FR-039); got %d", s039Edits(srv, "beforeinput", "area"))
	require.Eventually(t, func() bool { return s039Edits(srv, "input", "area") == 1 },
		3*time.Second, 25*time.Millisecond,
		"the page saw one input event (FR-039/S-039.2); got %d", s039Edits(srv, "input", "area"))
	require.Empty(t, srv.Of("key"),
		"the page saw no key event for text put in at once (spec S-039.2); got %d", len(srv.Of("key")))
	require.Zero(t, s039Edits(srv, "change", "area"),
		"change must not fire before the field is left (FR-039/S-039.2)")
	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#in"})
	require.False(t, res.IsError, "leaving the field must succeed; got: %s", res.ForLLM)
	require.Eventually(t, func() bool { return s039Edits(srv, "change", "area") == 1 },
		3*time.Second, 25*time.Millisecond,
		"change fires when the field is left (FR-039/S-039.2); got %d", s039Edits(srv, "change", "area"))
}

// TestParity_S039_3_Slowly_KeyDownInputKeyupPerLetter — /keys, empty field;
// type "Anna" with slowly: true → exactly "Anna"; the page saw keydown,
// input and keyup for each of the four letters, in this order (spec
// S-039.3). RED while the option is not known, or on a slowly that fires
// the events in another order.
func TestParity_S039_3_Slowly_KeyDownInputKeyupPerLetter(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/keys"))

	needTool(t, registry, "browser_type", "FR-039/S-039.3")
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#area", "text": "Anna", "slowly": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, "Anna", formValue(t, registry, "#area"),
		"the field holds exactly Anna (spec S-039.3)")

	// The full pattern per letter travels to the server before the call is
	// answered, so one wait covers all of it.
	require.Eventually(t, func() bool {
		return len(srv.Of("key")) == 8 && s039Edits(srv, "input", "area") == 4
	}, 5*time.Second, 25*time.Millisecond,
		"four letters of keydown, keyup and input; got %d key and %d input records",
		len(srv.Of("key")), s039Edits(srv, "input", "area"))

	events := s039Events(srv, "area")
	require.Len(t, events, 12, "four letters, three events each (spec S-039.3)")
	for i, letter := range []string{"A", "n", "n", "a"} {
		one := events[i*3 : i*3+3]
		require.Equal(t, "key", one[0].kind)
		require.Equal(t, "keydown", one[0].what, "letter %d starts with its keydown (spec S-039.3)", i+1)
		require.Equal(t, letter, one[0].key, "letter %d's keydown (spec S-039.3)", i+1)
		require.Equal(t, "edit", one[1].kind)
		require.Equal(t, "input", one[1].what, "letter %d's input event follows the keydown (spec S-039.3)", i+1)
		require.Equal(t, "key", one[2].kind)
		require.Equal(t, "keyup", one[2].what, "letter %d ends with its keyup (spec S-039.3)", i+1)
		require.Equal(t, letter, one[2].key, "letter %d's keyup (spec S-039.3)", i+1)
	}
}

// TestParity_S039_4_Suggest_AtOnceNoList_SlowlyOpens_ParisPicked — /suggest;
// type "Par" without slowly → "Par" and no list; then with clear and
// slowly, and a click on "Paris" → the list opens, the field holds "Paris"
// (spec S-039.4). RED on a tree that presses keys where text goes in at
// once (the first case would open the list), or while slowly is not known.
func TestParity_S039_4_Suggest_AtOnceNoList_SlowlyOpens_ParisPicked(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/suggest"))

	needTool(t, registry, "browser_type", "FR-039/S-039.4")
	res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#city", "text": "Par"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, "Par", formValue(t, registry, "#city"),
		"the field holds Par (spec S-039.4)")
	require.Never(t, func() bool { return len(srv.Of("suggest")) > 0 },
		1500*time.Millisecond, 100*time.Millisecond,
		"no list opened for text put in at once: the page opens it only on key events (spec S-039.4); got %d",
		len(srv.Of("suggest")))

	res = parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#city", "text": "Par", "clear": true, "slowly": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Eventually(t, func() bool {
		for _, r := range srv.Of("suggest") {
			part, _ := r.Det["part"].(string)
			matches, _ := r.Det["matches"].(string)
			if part == "list" && strings.Contains(matches, "Paris") {
				return true
			}
		}
		return false
	}, 5*time.Second, 25*time.Millisecond,
		"the list opened with the matches for Par (spec S-039.4)")

	click := parityExec(t, registry, "browser_click", map[string]any{"selector": "#city-Paris"})
	require.NotNil(t, click)
	require.False(t, click.IsError, "got: %s", click.ForLLM)
	require.Equal(t, "Paris", formValue(t, registry, "#city"),
		"the click put Paris into the field (spec S-039.4)")
}

// TestParity_S039_5_TenFields_OneCall_NoKeyEvents_ServerReceivesTen — /ten;
// ten fields with text, one of them 150 characters, then "Send" → one call;
// the server receives exactly the ten values; the page saw no key event
// before the click (spec S-039.5). RED on a tree that presses one key per
// character: the page counts the key events it never may see.
func TestParity_S039_5_TenFields_OneCall_NoKeyEvents_ServerReceivesTen(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/ten"))

	long := strings.Repeat("w", 150)
	fields := []any{
		map[string]any{"selector": "#fa", "text": "alpha"},
		map[string]any{"selector": "#fb", "text": "bravo"},
		map[string]any{"selector": "#fc", "text": "charlie"},
		map[string]any{"selector": "#fd", "text": "delta"},
		map[string]any{"selector": "#fe", "text": "echo"},
		map[string]any{"selector": "#ff", "text": "foxtrot"},
		map[string]any{"selector": "#fg", "text": "golf"},
		map[string]any{"selector": "#fh", "text": "hotel"},
		map[string]any{"selector": "#fi", "text": "india"},
		map[string]any{"selector": "#fj", "text": long},
	}
	needTool(t, registry, "browser_type", "FR-039/S-039.5")
	res := parityExec(t, registry, "browser_type", map[string]any{"fields": fields})
	require.NotNil(t, res)
	require.False(t, res.IsError, "one call for the whole form; got: %s", res.ForLLM)

	noKeys := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "window.__keys === 0"})
	require.NotNil(t, noKeys)
	require.False(t, noKeys.IsError, "got: %s", noKeys.ForLLM)
	require.Contains(t, noKeys.ForLLM, "true",
		"the page saw no key event while the whole form went in (spec S-039.5); got: %s", noKeys.ForLLM)

	click := parityExec(t, registry, "browser_click", map[string]any{"selector": "#send"})
	require.NotNil(t, click)
	require.False(t, click.IsError, "got: %s", click.ForLLM)

	require.Eventually(t, func() bool { return len(srv.Of("ten-form")) == 1 },
		3*time.Second, 25*time.Millisecond, "the server received the form (spec S-039.5)")
	vals, _ := srv.Of("ten-form")[0].Det["values"].(map[string]any)
	require.Len(t, vals, 10, "exactly the ten values (spec S-039.5); got %d", len(vals))
	require.Equal(t, "alpha", vals["fa"], "Field A's value arrived (spec S-039.5)")
	require.Equal(t, long, vals["fj"], "the 150-character value arrived whole (spec S-039.5)")
}

// s039MeasureChildScript is the measurement child of S-039.6. `node -e`
// puts the extra arguments at process.argv[1..]: the playwright module, the
// page's address, the Chrome binary. It opens /ten once, then answers every
// "measure" line on stdin with one whole-form fill timing ("pw <ms>").
const s039MeasureChildScript = `
const { chromium } = require(process.argv[1]);
(async () => {
  const [url, exe] = process.argv.slice(2);
  const browser = await chromium.launch({ executablePath: exe, headless: true });
  const page = await browser.newPage();
  await page.goto(url, { waitUntil: 'load' });
  const sels = ['#fa','#fb','#fc','#fd','#fe','#ff','#fg','#fh','#fi','#fj'];
  const value = 'measurement-' + 'v'.repeat(59);
  const readline = require('readline').createInterface({ input: process.stdin });
  for await (const line of readline) {
    if (line.trim() !== 'measure') continue;
    const began = Date.now();
    for (const s of sels) { await page.locator(s).fill(value); }
    process.stdout.write('pw ' + (Date.now() - began) + '\n');
  }
  await browser.close();
})().catch((e) => { console.error('the measurement child failed: ' + ((e && e.message) || e)); process.exit(1); });
`

// s039TenFields builds the ten fields entries of one whole-form type, the
// same selectors and sizes the measurement gives Playwright.
func s039TenFields(value string) []any {
	out := make([]any, 0, 10)
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		out = append(out, map[string]any{"selector": "#f" + name, "text": value})
	}
	return out
}

// TestParity_S039_6_TenFieldsAtMostTwicePlaywright — /ten; ten fields with
// text, at least 5 times, taking turns with Playwright's whole-form fill of
// the same fields; the middle value is at most twice Playwright's (spec
// S-039.6, measured as in FR-038). The row runs only with
// OMNIPUS_BROWSER_TEST_MEASURE set (the gate for timing rows, like
// S-038.1's) and otherwise skips NAMING the gate.
func TestParity_S039_6_TenFieldsAtMostTwicePlaywright(t *testing.T) {
	if os.Getenv("OMNIPUS_BROWSER_TEST_MEASURE") == "" {
		t.Skip("S-039.6 is the measurement row of FR-039; it runs only with " +
			"OMNIPUS_BROWSER_TEST_MEASURE set (the gate for timing rows)")
	}
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/ten"))

	module := parityS038PlaywrightModule(t)
	chrome := requireBrowserOrFail(t)

	value := "measurement-" + strings.Repeat("v", 59)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	child := exec.Command("node", "-e", s039MeasureChildScript, module, srv.MainURL("/ten"), chrome)
	in, err := child.StdinPipe()
	require.NoError(t, err, "the measurement child's stdin; err: %v", err)
	outRaw, err := child.StdoutPipe()
	require.NoError(t, err, "the measurement child's stdout; err: %v", err)
	var errBuf strings.Builder
	child.Stderr = &errBuf
	require.NoError(t, child.Start(), "starting the measurement child; err: %v", err)
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = child.Process.Kill()
		<-done
	})

	stdin := bufio.NewWriter(in)
	out := bufio.NewScanner(outRaw)

	measureOurs := func() int {
		began := time.Now()
		res := parityExecCtx(t, registry, "browser_type", ctx, map[string]any{"fields": s039TenFields(value)})
		elapsed := time.Since(began)
		require.NotNil(t, res)
		require.False(t, res.IsError, "the whole-form type must succeed; got: %s", res.ForLLM)
		return int(elapsed.Milliseconds())
	}
	measurePlaywright := func() int {
		_, err := stdin.WriteString("measure\n")
		require.NoError(t, err, "asking the child for a round; err: %v", err)
		require.NoError(t, stdin.Flush(), "flushing the ask; err: %v", err)
		require.True(t, out.Scan(),
			"reading the child's timing; err: %v; child stderr: %s", out.Err(), errBuf.String())
		fields := strings.Fields(out.Text())
		require.Len(t, fields, 2, "the child answers 'pw <ms>'; got: %q", out.Text())
		require.Equal(t, "pw", fields[0], "the child answers 'pw <ms>'; got: %q", out.Text())
		ms, convErr := strconv.Atoi(fields[1])
		require.NoError(t, convErr, "the child's timing; got: %q", out.Text())
		return ms
	}

	// One warm-up round on both sides, so the timed rounds measure steady
	// work and not first-fill costs.
	_ = measureOurs()
	_ = measurePlaywright()

	const rounds = 5 // at least 5 each, taking turns (spec S-039.6)
	var ours, theirs []int
	for i := 0; i < rounds; i++ {
		ours = append(ours, measureOurs())
		theirs = append(theirs, measurePlaywright())
	}

	middle := func(durs []int) int {
		sorted := append([]int{}, durs...)
		sort.Ints(sorted)
		return sorted[len(sorted)/2]
	}
	require.LessOrEqual(t, middle(ours), 2*middle(theirs),
		"the whole-form type's middle value is at most twice Playwright's fill (FR-039): ours %d ms, theirs %d ms",
		middle(ours), middle(theirs))
}

// s039NumberIn extracts the first integer of the result text.
func s039NumberIn(text string) (int, bool) {
	m := regexp.MustCompile(`-?\d+`).FindString(text)
	if m == "" {
		return 0, false
	}
	n, err := strconv.Atoi(m)
	if err != nil {
		return 0, false
	}
	return n, true
}

// TestParity_S039_7_Slowly_TimeUp_M102_CountNamed_StaysInField — the page
// limit is 3 s; type 20,000 characters with slowly: true → an error with
// M-102 when the limit is over, naming how many arrived; the field holds
// those characters, at most one more (the key that was on its way); the tab
// still answers (spec S-039.7). RED while slowly is not known.
func TestParity_S039_7_Slowly_TimeUp_M102_CountNamed_StaysInField(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistryPageLimit(t, 3*time.Second)
	parityNavigate(t, registry, srv.MainURL("/keys"))

	const total = 20000
	needTool(t, registry, "browser_type", "FR-039/S-039.7")
	res := parityExecCtx(t, registry, "browser_type",
		context.Background(),
		map[string]any{"selector": "#area", "text": strings.Repeat("x", total), "slowly": true})
	require.NotNil(t, res)
	require.True(t, res.IsError,
		"the time is up: the call is an error (spec S-039.7); got: %s", res.ForLLM)
	ref := refusalOf(t, res)
	require.Contains(t, ref, "the time was up after", "M-102 names the run-out; got: %s", ref)

	m := regexp.MustCompile(`the time was up after (\d+) of (\d+[.,]?\d*) characters`).FindStringSubmatch(ref)
	require.NotNil(t, m, "M-102 names how many arrived of the total; got: %s", ref)
	n, err := strconv.Atoi(m[1])
	require.NoError(t, err, "the arrived count; got: %q", m[1])
	totalNorm := strings.NewReplacer(",", "", ".", "").Replace(m[2])
	totalN, err := strconv.Atoi(totalNorm)
	require.NoError(t, err, "the total count; got: %q", m[2])
	require.Equal(t, total, totalN, "M-102 names this call's total; got: %s", ref)
	require.Less(t, n, totalN, "the time really ran out (spec S-039.7); got: %s", ref)
	require.Contains(t, ref, "They are in the field",
		"M-102 says the characters stay; got: %s", ref)

	// The field holds the first n characters, at most one more (the key that
	// was on its way). The count is read back from the page and compared as
	// a number, so a substring of a longer count cannot pass.
	held := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.getElementById('area').value.length"})
	require.NotNil(t, held)
	require.False(t, held.IsError, "reading the field length must succeed; got: %s", held.ForLLM)
	count, ok := s039NumberIn(held.ForLLM)
	require.True(t, ok, "the field length is a number; got: %s", held.ForLLM)
	require.LessOrEqual(t, count, n+1,
		"at most one more than M-102 names is in the field (the key on its way): M-102 says %d, field holds %d", n, count)
	require.GreaterOrEqual(t, count, n-1,
		"the field holds the characters M-102 names: M-102 says %d, field holds %d", n, count)

	tabs := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.NotNil(t, tabs)
	require.False(t, tabs.IsError, "the tab still answers (spec S-039.7); got: %s", tabs.ForLLM)
}

func TestParity_S039_7_Slowly_PersonStopReportsCanceled(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/keys"))

	// Stop cancels the caller's turn. Wait for an input event from real
	// Chrome so cancellation happens during typing, not before admission.
	turn, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-turn.Done():
				return
			case <-ticker.C:
				if s039Edits(srv, "input", "area") > 0 {
					stop()
					return
				}
			}
		}
	}()
	defer func() {
		stop()
		<-done
	}()

	res := parityExecCtx(t, registry, "browser_type", turn,
		map[string]any{"selector": "#area", "text": strings.Repeat("x", 20000), "slowly": true})
	require.ErrorIs(t, turn.Err(), context.Canceled, "fixture: Stop was issued during typing")
	ref := refusalOf(t, res)
	require.Contains(t, ref, `browser_type: element "#area": context canceled.`)
	require.NotContains(t, ref, "the time was up after")
}

// TestParity_S039_8_SlowlyWithSavedLogin_M13_NothingTyped — a login stored
// on /login's site; typing saved_login with slowly: true is refused with
// M-13, alone and inside fields, and nothing is typed (spec S-039.8). RED
// while slowly is not known, or on a tree that runs the pair anyway.
func TestParity_S039_8_SlowlyWithSavedLogin_M13_NothingTyped(t *testing.T) {
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	key := make([]byte, 32)
	for i := range key {
		key[i] = 0x71
	}
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)

	srv := parityPages(t)
	site, err := credentials.WebsiteOf(srv.MainURL("/login"))
	require.NoError(t, err, "fixture: the login page is a website")
	_, err = store.CommitCard("s039-8-req", "s039-8-session", []credentials.CardValue{{
		BaseName: "s039_8_login",
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     "", // the parity call carries no agent id
			WorkspaceID: testWorkspaceID,
			Site:        site,
			Label:       "Main account",
			Field:       "password",
		},
		Value:    j4PasswordValue,
		Username: "s039-8-user",
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the login")

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &j4LoginResolver{fixedResolver: newFixedResolver(mgr), store: store}
		})
	parityNavigate(t, registry, srv.MainURL("/login"))

	needTool(t, registry, "browser_type", "FR-039/S-039.8")
	wantM13 := func(res *tools.ToolResult, stage string) {
		t.Helper()
		require.NotNil(t, res)
		require.True(t, res.IsError, "%s must be refused (M-13); got: %s", stage, res.ForLLM)
		ref := refusalOf(t, res)
		require.Contains(t, ref, "can't be used together", "%s: M-13; got: %s", stage, ref)
		require.Contains(t, ref, "slowly", "%s: M-13 names the option; got: %s", stage, ref)
		require.Contains(t, ref, "saved_login", "%s: M-13 names the other option; got: %s", stage, ref)
		require.Contains(t, ref, "Nothing was done.", "%s: M-13; got: %s", stage, ref)
	}

	res := parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#password", "saved_login": "password", "login_label": "Main account",
		"slowly": true,
	})
	wantM13(res, "the saved_login alone")

	res = parityExec(t, registry, "browser_type", map[string]any{
		"fields": []any{
			map[string]any{"selector": "#username", "text": "Anna"},
			// A field entry carries the locator and one of the value options;
			// login_label is the whole call's option beside saved_login.
			map[string]any{"selector": "#password", "saved_login": "password"},
		},
		"slowly": true,
	})
	wantM13(res, "the fields call")

	require.Equal(t, "", formValue(t, registry, "#username"),
		"no text reached the user name (spec S-039.8)")
	require.Equal(t, "", formValue(t, registry, "#password"),
		"no login reached the password field (spec S-039.8)")
}

// TestParity_S039_9_LineBreak_OneLineShowsSpaceWithShows_TextareaKeepsIt —
// a form with a one-line field and a text area, both empty; type "a", line
// break, "b" into each → the one-line field shows "a b" and the result has
// it in shows; the text area holds the line break and has no shows; the
// form was not sent (spec S-039.9). RED on a tree that types the line break
// as the Enter key: the one-line field would submit the form and the text
// area would hold "ab".
func TestParity_S039_9_LineBreak_OneLineShowsSpaceWithShows_TextareaKeepsIt(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needTool(t, registry, "browser_type", "FR-039/S-039.9")
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#f-name", "text": "a\nb"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, "a b", m["shows"],
		"the one-line field shows a space for the line break, named in shows (spec S-039.9); got: %s", res.ForLLM)
	require.Equal(t, "a b", formValue(t, registry, "#f-name"),
		"the one-line field holds the space form (spec S-039.9)")

	res = parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#f-comment", "text": "a\nb"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m = decodeJSON(t, res.ForLLM)
	_, hasShows := m["shows"]
	require.False(t, hasShows,
		"the text area holds what was typed: no shows (spec S-039.9); got: %s", res.ForLLM)
	require.Equal(t, "a\nb", formValue(t, registry, "#f-comment"),
		"the text area keeps the line break (spec S-039.9)")

	require.Empty(t, srv.Of("form"),
		"the form was not sent (spec S-039.9); got %d", len(srv.Of("form")))
}

// TestParity_S039_Show_SingleFieldReportsWhatItShows — a single field that
// shows something else than was typed is reported with what it shows now,
// in shows: "This holds for a single field too" (the shows sentence of the
// whole-form requirement; the /form phone field reformats "+48500100200"
// into "+48 500 100 200"). RED on a tree whose single-field result carries
// no shows.
func TestParity_S039_Show_SingleFieldReportsWhatItShows(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/form"))

	needTool(t, registry, "browser_type", "FR-020's shows sentence")
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#f-phone", "text": "+48500100200"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, "+48 500 100 200", m["shows"],
		"the single field's result reports what the field shows now, in shows; got: %s", res.ForLLM)
	require.Equal(t, "+48 500 100 200", formValue(t, registry, "#f-phone"),
		"the field really shows the reformatted number")
}

// s039ShowsHTML: a one-line search field in a form (the form reports a sent
// submit with a beacon), a text field that the page empties on every input
// event, and a password field that keeps only 4 characters (spec S-039.10).
const s039ShowsHTML = `<!doctype html><html><body>
<form id="search-form" action="#" onsubmit="navigator.sendBeacon('/record?id=search-sent'); return true;">
  <input id="search" type="text" name="q">
  <button id="search-go" type="submit">Search</button>
</form>
<input id="empties" type="text">
<input id="pw4" type="password">
<script>
(function () {
  var el = document.getElementById('empties');
  el.addEventListener('input', function (e) { e.target.value = ''; });
  var pw = document.getElementById('pw4');
  pw.addEventListener('input', function (e) {
    if (e.target.value.length > 4) e.target.value = e.target.value.slice(0, 4);
  });
})();
</script>
</body></html>`

// TestParity_S039_10_Show_IgnoresEmpty_QueryTrailingBreak_PasswordNone —
// three fields, three type calls. A field the page empties on every input
// event: shows is there and empty, "also when it shows nothing", not a bare
// success. A one-line search field in a form: query with a line break at
// the end shows as query ("nothing for one at the end"), and the form was
// not sent — the line break is part of the text, not the Enter key. A
// password field that keeps only 4 characters: no shows ("Never for a
// password field"), and the result has no part of the password (FR-041)
// (spec S-039.10). RED on a tree whose single-field result carries no
// shows and that presses one key per character: the line break would send
// the form and shows would be missing everywhere.
func TestParity_S039_10_Show_IgnoresEmpty_QueryTrailingBreak_PasswordNone(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s03910-shows", s039ShowsHTML))

	needTool(t, registry, "browser_type", "FR-020's shows sentence; FR-039/S-039.10")

	// 1) The page empties the field on the input event: the field shows
	// nothing, and the result names that in shows instead of succeeding
	// silently.
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#empties", "text": "Anna"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	_, hasShows := m["shows"]
	require.True(t, hasShows,
		"shows is there when the field shows nothing (spec S-039.10); got: %s", res.ForLLM)
	require.Equal(t, "", m["shows"],
		"shows is empty: the field holds nothing of what was typed (spec S-039.10); got: %s", res.ForLLM)
	require.Equal(t, "", formValue(t, registry, "#empties"),
		"the page emptied the field on the input event")

	// 2) The one-line search field in a form: the line break at the end
	// shows as nothing, the field shows query — and the form was not sent,
	// because the line break is part of the text, not the Enter key.
	res = parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#search", "text": "query\n"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m = decodeJSON(t, res.ForLLM)
	require.Equal(t, "query", m["shows"],
		"the one-line field shows query for query plus a line break at the end (spec S-039.10); got: %s", res.ForLLM)
	require.Equal(t, "query", formValue(t, registry, "#search"),
		"the field holds query, the break at the end shows as nothing")
	require.Equal(t, 0, pages.clickCount("search-sent"),
		"the line break is part of the text, not the Enter key: the form was not sent (spec S-039.10)")

	// 3) The password field keeps only 4 characters: no shows for a password
	// field, and no part of the password anywhere in the result (FR-041).
	res = parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#pw4", "text": "secret"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m = decodeJSON(t, res.ForLLM)
	_, hasShows = m["shows"]
	require.False(t, hasShows,
		"no shows for a password field (spec S-039.10, FR-020's shows sentence); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "secret",
		"the result carries no password (FR-041); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "secr",
		"the result carries no part of the password, not even the 4 kept characters (FR-041); got: %s", res.ForLLM)
	require.Equal(t, "secr", formValue(t, registry, "#pw4"),
		"the password field keeps only 4 characters (spec S-039.10)")
}

// s039EditorHTML: a free-text editor, an editable part of the page.
const s039EditorHTML = `<!doctype html><html><body>
<div id="doc" contenteditable="true"></div>
</body></html>`

// TestParity_S039_EditorEmptyLine_NoShows_TextKept — a free-text editor
// with an empty line: "a", empty line, "b" typed at once. The line break is
// part of the text (the line-break paragraph of the typing requirement), so
// the editor shows what was typed and no shows appears — and the empty line
// stays exactly one empty line in what the editor holds: three laid-out
// lines, the middle one empty. This pins a fault seen on a tree in between:
// the reader of an editable part read an empty line back twice, so shows
// appeared although the text was right. That fault needs shows to exist at
// all, so the case cannot be red on a tree that still presses one key per
// character (there no shows existed); it was proven red against that
// in-between tree. A lost empty line is red too: the structure count sees
// two laid-out lines where three are required.
func TestParity_S039_EditorEmptyLine_NoShows_TextKept(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s039-editor", s039EditorHTML))

	needTool(t, registry, "browser_type", "FR-039's line-break paragraph; FR-020's shows sentence")
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#doc", "text": "a\n\nb"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	_, hasShows := m["shows"]
	require.False(t, hasShows,
		"the editor shows what was typed — no shows, also not for an empty line (FR-020's shows sentence); got: %s", res.ForLLM)

	// What the editor holds, judged inside the page as STRUCTURE, not as a
	// collapsed string: the laid-out lines are counted (a Range over the
	// whole content, one laid-out line per distinct top), and the first and
	// the last character are read off. Three lines with a ... b can only be
	// the typed text with the empty line in the middle — a lost empty line
	// lays out two lines, a doubled one four, and either fails. The line
	// break counts when typed and shown text are compared (spec FR-020's
	// comparison rule), so the structure must match, and no counting of
	// break runs stands in for it: that reading made "a, break, b" equal
	// "a, empty line, b" and a lost empty line would pass. The blocks are
	// carried in the answer so a red run shows what the editor really held.
	eq := parityExec(t, registry, "browser_evaluate", map[string]any{
		"js": "(function () { var doc = document.getElementById('doc');" +
			" var r = document.createRange(); r.selectNodeContents(doc);" +
			" var rects = r.getClientRects(); var tops = [];" +
			" for (var i = 0; i < rects.length; i++) { var top = Math.round(rects[i].top);" +
			"  if (tops.length === 0 || tops[tops.length - 1] !== top) { tops.push(top); } }" +
			" var text = doc.innerText;" +
			" return JSON.stringify({ lines: tops.length," +
			"  first: text.charAt(0), last: text.charAt(text.length - 1)," +
			"  blocks: Array.prototype.map.call(doc.children, function (c) { return c.textContent; }) }); })()",
	})
	require.NotNil(t, eq)
	require.False(t, eq.IsError, "the editor read-back must succeed; got: %s", eq.ForLLM)
	result, ok := decodeJSON(t, eq.ForLLM)["result"].(string)
	require.True(t, ok, "evaluate must return the editor's JSON string; got: %s", eq.ForLLM)
	var structure struct {
		Lines int    `json:"lines"`
		First string `json:"first"`
		Last  string `json:"last"`
	}
	require.NoError(t, json.Unmarshal([]byte(result), &structure), "the editor's structure must be JSON; got: %s", result)
	require.Equal(t, 3, structure.Lines,
		"the editor lays out three lines — a, one empty line, b; a lost empty line would lay out two (FR-039's line-break paragraph, FR-020's comparison rule); got: %s", result)
	require.Equal(t, "a", structure.First, "the first character stays a (FR-039); got: %s", result)
	require.Equal(t, "b", structure.Last, "the last character stays b (FR-039); got: %s", result)
}
