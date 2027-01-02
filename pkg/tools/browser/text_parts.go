package browser

// text_parts.go: long texts in parts. browser_get_text, browser_snapshot and
// browser_evaluate return at most one part. Reading goes on with "from", and
// "find" names the places of some words.
//
// Positions and limits count characters (Unicode code points), never bytes, so
// a cut never splits a character.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// maxPartChars is the size of one part. An agent with little room gets
	// smaller ones (fitText).
	maxPartChars = config.DefaultBuiltinSuccessCap
	// maxPlaces is how many places a search shows. It counts all of them.
	maxPlaces = 20
	// placeChars is how much text a place shows on either side of the words.
	placeChars = 100
)

// textPart is a piece of a text.
type textPart struct {
	text string
	// from is the position of the first character, next the one after the last.
	from, next int
	// total is the length of the whole text.
	total int
}

// partOf returns the part of text that starts at the position from and has at
// most limit characters.
func partOf(tool, text string, from, limit int) (textPart, error) {
	total := utf8.RuneCountInString(text)
	if from < 0 {
		return textPart{}, fmt.Errorf("%s: there is no option or value \"from: %d\". Possible: 0 to %d.", tool, from, total)
	}
	if from > total {
		return textPart{}, fmt.Errorf("%s: position %d does not exist: the text has %d characters. If the page has changed, read it again from the start.",
			tool, from, total)
	}
	next := min(from+limit, total)
	rest := text[byteOffset(text, from):]
	return textPart{text: rest[:byteOffset(rest, next-from)], from: from, next: next, total: total}, nil
}

// byteOffset returns where the character number n of text starts.
func byteOffset(text string, n int) int {
	if n <= 0 {
		return 0
	}
	for at := range text {
		if n == 0 {
			return at
		}
		n--
	}
	return len(text)
}

// cut reports whether the part is not the whole text.
func (p textPart) cut() bool { return p.next-p.from < p.total }

// addTo puts the part into the result of a tool. A cut one says which part it
// is and where to go on.
func (p textPart) addTo(result map[string]any) map[string]any {
	result["text"] = p.text
	if p.cut() {
		result["truncated"] = true
		result["total"] = p.total
		result["part"] = p.name()
	}
	return result
}

// name says which part it is and where to go on.
func (p textPart) name() string {
	if p.next == p.from {
		return fmt.Sprintf("nothing after position %d; that was the end", p.from)
	}
	name := fmt.Sprintf("characters %d to %d of %d", p.from, p.next-1, p.total)
	if p.next < p.total {
		return name + fmt.Sprintf("; go on with from: %d", p.next)
	}
	return name + "; this is the end"
}

// textPlace is one place where the words of a search occur.
type textPlace struct {
	Position int `json:"position"`
	// Text is the words with the text around them.
	Text string `json:"text"`
}

// findIn returns the first places of words in text, ignoring case, and how many
// there are. text is not empty-checked: a page without text has no places.
func findIn(tool, text, words string) (places []textPlace, count int, err error) {
	runes := []rune(text)
	each(text, words, func(at, length int) {
		if count++; count > maxPlaces {
			return
		}
		from, to := max(at-placeChars, 0), min(at+length+placeChars, len(runes))
		places = append(places, textPlace{Position: at, Text: string(runes[from:to])})
	})
	if count == 0 {
		return nil, 0, notFoundIn(tool, words, len(runes))
	}
	return places, count, nil
}

// notFoundIn is the refusal for words that don't occur.
func notFoundIn(tool, words string, total int) error {
	return fmt.Errorf("%s: %q does not occur. The text has %d characters.", tool, words, total)
}

// each calls visit with the position and the length of every place of words in
// text, ignoring case. Places don't overlap.
func each(text, words string, visit func(at, length int)) {
	words = ignoreCase(words)
	length := utf8.RuneCountInString(words)
	if length == 0 {
		return
	}
	at, rest := 0, ignoreCase(text)
	for {
		i := strings.Index(rest, words)
		if i < 0 {
			return
		}
		at += utf8.RuneCountInString(rest[:i])
		visit(at, length)
		at += length
		rest = rest[i+len(words):]
	}
}

// ignoreCase makes texts equal that differ only in case. It replaces every
// character by exactly one, so positions stay valid.
func ignoreCase(text string) string {
	return strings.Map(func(r rune) rune {
		if r < utf8.RuneSelf {
			if 'A' <= r && r <= 'Z' {
				r += 'a' - 'A'
			}
			return r
		}
		// The smallest of all forms of the letter stands for it. Those of k and s
		// are in the first block and get their small form.
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		if 'A' <= least && least <= 'Z' {
			least += 'a' - 'A'
		}
		return least
	}, text)
}

// shorten cuts text to at most limit characters. The end shows that it was cut.
func shorten(text string, limit int) string {
	if len(text) <= limit || utf8.RuneCountInString(text) <= limit {
		return text
	}
	return text[:byteOffset(text, limit-3)] + "..."
}

// fitText returns the result that build makes with as much text as the call may
// return. build gets the most characters of text to put in, and says how many it
// did put in. It runs again with fewer when the whole result is too long for the
// agent: quotes and line breaks take more room in a result than in the text.
func fitText(
	ctx context.Context, build func(limit int) (result *tools.ToolResult, chars int, err error),
) (*tools.ToolResult, error) {
	limits := tools.ToolTextLimits(ctx)
	limit := maxPartChars
	if limits.Text > 0 {
		limit = min(limit, limits.Text)
	}
	for {
		result, chars, err := build(limit)
		if err != nil {
			return nil, err
		}
		size := utf8.RuneCountInString(result.ForLLM)
		// chars > limit: build has nothing shorter.
		if limits.Message <= 0 || size <= limits.Message || chars <= 1 || chars > limit {
			if !result.IsError {
				cut := result.CutText != nil && result.CutText.Cut
				result.CutText = &tools.CutText{Around: size - chars, Cut: cut}
			}
			return result, nil
		}
		// A little less than the share that would fit, as the rest is not spread
		// evenly over the text.
		limit = max(chars*limits.Message/size*49/50, 1)
	}
}

// markCut notes for fitText that build left something out.
func markCut(result *tools.ToolResult, cut bool) *tools.ToolResult {
	result.CutText = &tools.CutText{Cut: cut}
	return result
}

// onOneLine puts a name or a title from a page on one line.
func onOneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// textResult is jsonResult for a result with a long text. It leaves <, > and &
// as they are; jsonResult writes six characters for each.
func textResult(result map[string]any) *tools.ToolResult {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(result); err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser: failed to marshal result: %s", err))
	}
	return tools.SilentResult(strings.TrimSuffix(out.String(), "\n"))
}

// pageError is the message when a page could not be read. When it didn't answer,
// a dialog in the tab that the call started on is the reason.
func (c tabCall) pageError(sessionID, tool string, err error) string {
	if isCDPTimeout(err) {
		if dlg := c.mgr.PendingDialogOnTab(sessionID, c.tab); dlg != nil {
			return dialogBlockedError(tool, dlg).Error()
		}
		return stuckTabError(c.mgr, sessionID, c.tab, tool).Error()
	}
	return withToolName(tool, err)
}

// withToolName returns the text of an error with the name of the tool in front,
// once.
func withToolName(tool string, err error) string {
	if text := err.Error(); strings.HasPrefix(text, tool+":") {
		return text
	}
	return tool + ": " + err.Error()
}
