package browser

// parity_s011_network_test.go — FR-011 / S-011.1 to .5, the network-list rows
// of this author (REST). Expected values come from the spec
// (browser-agent-parity-spec.md, FR-011, the message list, the scenario
// table) — never from today's behaviour.
//
//	FR-011: browser_get_text MUST accept source: "network" and list the
//	newest 200 requests of the page: number, method, address, answer code or
//	reason of failure, kind, size, duration. request: <number> returns the
//	text of that answer, at most 4,000 characters. No longer held: M-22.
//	Pictures and other files have no text: the result says so.
//
// Planted mistake per row is named above each test.

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// networkListWaitBasket polls the network list until /broken's failed
// /api/basket request is listed with its 404, and returns that list text
// (S-011.1, .2, .5). The page fires the request from a script of its own, so
// a single list read right after the navigation can still precede them — the
// rows wait instead of guessing a sleep. The rows' own assertions after the
// wait stay the oracle; this helper only decides when the list is ready to
// be read.
func networkListWait(t *testing.T, registry *tools.ToolRegistry, extra map[string]any,
	want func(string) bool, describe string) string {
	t.Helper()
	const limit = 10 * time.Second
	deadline := time.Now().Add(limit)
	args := map[string]any{"source": "network"}
	for k, v := range extra {
		args[k] = v
	}
	var last string
	for {
		res := parityExec(t, registry, "browser_get_text", args)
		require.NotNil(t, res)
		require.False(t, res.IsError, "reading the network list must succeed; got: %s", res.ForLLM)
		last = res.ForLLM
		if want(last) {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("the network list never showed %s within %s; last list: %s", describe, limit, last)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// networkFinished returns the line of one request in the network list, or ""
// while the request is not listed or not finished. Until then the browser has no
// text of its answer. The address is the whole one, as the list shows it.
func networkFinished(t *testing.T, list, method, address string) string {
	t.Helper()
	text, _ := decodeJSON(t, list)["text"].(string)
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, " "+method+" "+address+" ") && !strings.Contains(line, ", not finished") {
			return line
		}
	}
	return ""
}

// networkListWaitBasket waits until the /api/basket request stands with its
// 404 and is finished.
func networkListWaitBasket(t *testing.T, registry *tools.ToolRegistry) string {
	t.Helper()
	return networkListWait(t, registry, nil, func(list string) bool {
		return strings.Contains(networkFinished(t, list, "GET", "/api/basket"), " 404 ")
	}, "the /api/basket request finished with its 404")
}

// networkListWaitLineFinished waits until the named request's line stands
// without "not finished" — the page fires its fetches from its own script,
// so a read right after the navigation can still meet the request in flight
// ("200, not finished"), and reading an unfinished request is rightly
// refused.
func networkListWaitLineFinished(t *testing.T, registry *tools.ToolRegistry, address string) string {
	t.Helper()
	return networkListWait(t, registry, map[string]any{"level": "all"}, func(list string) bool {
		return networkFinished(t, list, "GET", address) != ""
	}, "the "+address+" request finished")
}

// networkRequestNumber finds the number the network list gave one request:
// the "<n> <METHOD> <address>" line of the named address. A row that found no
// such line has a different failure to report first.
func networkRequestNumber(t *testing.T, networkList, method, address string) int {
	t.Helper()
	re := regexp.MustCompile(`(\d+)\s+` + regexp.QuoteMeta(method) + `\s+` + regexp.QuoteMeta(address))
	m := re.FindStringSubmatch(networkList)
	require.NotNil(t, m,
		"the network list must carry a %s line for %s; got: %s", method, address, networkList)
	n, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	return n
}

// TestParity_S011_1_NetworkListShowsTheFailedRequest — S-011.1 happy: /broken;
// the network list shows the failed /api/basket request with its method,
// address, the 404 code, a size and a duration.
//
// Planted mistake that turns it red: the failed request is missing from the
// list, or its line lacks the code, the size or the duration.
func TestParity_S011_1_NetworkListShowsTheFailedRequest(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/broken"))

	// The request is fired from a script of its own after the page opens:
	// wait until it is listed (with its 404) before reading the list (G).
	list := networkListWaitBasket(t, registry)

	require.Contains(t, list, "GET", "the method must be listed; got: %s", list)
	require.Contains(t, list, "/api/basket", "the address must be listed; got: %s", list)
	require.Contains(t, list, "404", "the answer code must be listed; got: %s", list)
	require.Contains(t, list, "bytes", "the size must be listed (FR-011); got: %s", list)
	require.Contains(t, list, "ms", "the duration must be listed (FR-011); got: %s", list)
}

// TestParity_S011_2_RequestAnswerText — S-011.2 happy: the same /broken page;
// request: <its number> returns the answer text {"error":"basket gone"}.
//
// Planted mistake: the answer text of the wrong request is returned, or no
// answer text is held at all.
func TestParity_S011_2_RequestAnswerText(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/broken"))

	// Wait for the request first (G): the page fires it from its own script.
	list := networkListWaitBasket(t, registry)

	n := networkRequestNumber(t, list, "GET", "/api/basket")

	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"source": "network", "request": float64(n)})
	require.NotNil(t, res)
	require.False(t, res.IsError, "request %d was answered, its text must be returned; got: %s", n, res.ForLLM)
	// The result is JSON, and its "text" field HOLDS the answer — the
	// answer's own quotes arrive escaped, so a literal Contains on the raw
	// result can never match. Decode the result, then compare the
	// answer text itself.
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	require.Contains(t, text, `{"error":"basket gone"}`,
		"the answer text of request %d must be returned (S-011.2); got: %s", n, res.ForLLM)
}

// TestParity_S011_3_AnswerTextCutAt4000AndPictureHasNoText — S-011.3 happy:
// a request with code 200 whose text is longer than 4,000 characters is cut
// at 4,000; a picture request "has no text".
//
// The fixture page fetches /bigtext (a 5,000-character answer; its end marker
// sits beyond character 4,000) and /pic.png; level: "all" shows the picture
// row, which the default list leaves out.
//
// Planted mistake: the answer text is not cut (the end marker appears), or the
// picture's bytes are passed back as text (no "no text" note).
func TestParity_S011_3_AnswerTextCutAt4000AndPictureHasNoText(t *testing.T) {
	registry, _ := parityRegistry(t)
	rp := restStart(t)

	parityNavigate(t, registry, rp.URL("/fetchpage?to=/bigtext&also=/pic.png"))

	// The page fires its fetches from its own script: wait until both stand
	// finished in the list (G) — one read right after the navigation can
	// still meet the big answer in flight ("200, not finished").
	networkListWaitLineFinished(t, registry, "/bigtext")
	list := networkListWaitLineFinished(t, registry, "/pic.png")

	big := networkRequestNumber(t, list, "GET", "/bigtext")
	text := parityExec(t, registry, "browser_get_text",
		map[string]any{"source": "network", "request": float64(big)})
	require.NotNil(t, text)
	require.False(t, text.IsError, "request %d was answered, its text must be returned; got: %s", big, text.ForLLM)
	require.Contains(t, text.ForLLM, "BIG-START-",
		"the beginning of the answer text must be there; got: %s", text.ForLLM)
	require.NotContains(t, text.ForLLM, "BIG-END",
		"the answer text must be cut at 4,000 characters (FR-011) — the end marker sits beyond it; got: %s", text.ForLLM)
	require.Contains(t, text.ForLLM, "4,000",
		"the cut must say its limit (at most 4,000 characters, FR-011); got: %s", text.ForLLM)

	pic := networkRequestNumber(t, list, "GET", "/pic.png")
	noText := parityExec(t, registry, "browser_get_text",
		map[string]any{"source": "network", "request": float64(pic)})
	require.NotNil(t, noText)
	require.False(t, noText.IsError, "a picture answer is not an error; got: %s", noText.ForLLM)
	require.Contains(t, noText.ForLLM, "no text",
		"the result must say the picture has no text (FR-011); got: %s", noText.ForLLM)
}

// TestParity_S011_4_NoConnectionNamed — S-011.4 happy: a request to a port
// where nobody answers is listed with the failure reason "no connection".
//
// Planted mistake: the failed request is missing from the list, or named with
// a code (404/500) instead of the real reason.
func TestParity_S011_4_NoConnectionNamed(t *testing.T) {
	registry, _ := parityRegistry(t)
	rp := restStart(t)
	port := deadPort(t)

	parityNavigate(t, registry, rp.URL("/fetchpage?port="+strconv.Itoa(port)))

	// The page fires its fetch from its own script (G): wait until the list
	// names the failure instead of reading once.
	res := networkListWait(t, registry, nil, func(list string) bool {
		return strings.Contains(list, "no connection")
	}, "a failed request named no connection")
	require.Contains(t, res, "no connection",
		"a request to a dead port must be listed as failed: no connection (FR-011); got: %s", res)
}

// TestParity_S011_5_AnswerGoneAfterReloadM22 — S-011.5 edge: the page
// reloaded, so the browser no longer holds the answer of a request from
// before; request: <its number> is refused with M-22.
//
// Planted mistake: stale answers are served after the reload (no M-22), or
// the refusal does not name the request number.
func TestParity_S011_5_AnswerGoneAfterReloadM22(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/broken"))

	// Wait for the request first (G): the reload row needs the request of
	// before to have really existed, listed with its 404.
	list := networkListWaitBasket(t, registry)
	n := networkRequestNumber(t, list, "GET", "/api/basket")

	// A navigation reloads the page: the browser no longer holds the old
	// answers (FR-010's log is per page load, FR-011 with it).
	parityNavigate(t, registry, pages.MainURL("/a"))

	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"source": "network", "request": float64(n)})
	require.NotNil(t, res)
	require.True(t, res.IsError, "an answer the browser no longer holds must be refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_get_text:",
		"every message starts with the tool's name and a colon (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "is no longer available. Repeat the action and ask again.",
		"M-22's exact fixed part must be the refusal (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, strconv.Itoa(n),
		"M-22 names the request <n>; got: %s", res.ForLLM)
}
