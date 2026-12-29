package browser

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// editorPage has an editor that rebuilds what was typed the way build says. The
// lines that build gets are those that Chrome put in.
const editorPage = `<!doctype html><html><body><div id="doc" contenteditable="true"></div><script>
var build = BUILD, rebuilt = false;
var doc = document.getElementById('doc');
function blocks(tag) {
  return function(lines) {
    return lines.map(function(l) { return '<' + tag + '>' + (l || '<br>') + '</' + tag + '>'; }).join('');
  };
}
if (build) {
  doc.addEventListener('input', function() {
    if (rebuilt) { return; }
    rebuilt = true;
    doc.innerHTML = build(Array.from(doc.childNodes).map(function(n) { return n.textContent; }));
  });
}
</script></body></html>`

func TestTypeIntoEditor_EmptyLinesCount(t *testing.T) {
	const (
		asChrome  = `null`
		blocks    = `blocks('div')`
		paragraph = `blocks('p')` // with a space between them
		breaks    = `function(lines) { return lines.join('<br>'); }`
		oneText   = `function(lines) { doc.style.whiteSpace = 'pre-wrap'; return lines.join('\n'); }`
		drops     = `function(lines) { return BLOCKS(lines.filter(Boolean)); }`
		doubles   = `function(lines) { return BLOCKS(lines.concat(lines.pop() && ['', 'b'])); }`
	)
	in := func(build, tag string) string {
		return strings.ReplaceAll(build, "BLOCKS", "blocks('"+tag+"')")
	}
	for name, row := range map[string]struct {
		build, text string
		shows       string // "" when the editor holds what was typed
	}{
		"as Chrome puts it in, one break":  {asChrome, "a\nb", ""},
		"as Chrome puts it in, empty line": {asChrome, "a\n\nb", ""},
		"as Chrome puts it in, two empty":  {asChrome, "a\n\n\nb", ""},
		"empty line at the end":            {asChrome, "a\n", ""},
		"blocks, one break":                {blocks, "a\nb", ""},
		"blocks, empty line":               {blocks, "a\n\nb", ""},
		"paragraphs, one break":            {paragraph, "a\nb", ""},
		"paragraphs, empty line":           {paragraph, "a\n\nb", ""},
		"line breaks, one":                 {breaks, "a\nb", ""},
		"line breaks, empty line":          {breaks, "a\n\nb", ""},
		"one text, empty line":             {oneText, "a\n\nb", ""},
		"blocks, empty line lost":          {in(drops, "div"), "a\n\nb", "a\nb"},
		"paragraphs, empty line lost":      {in(drops, "p"), "a\n\nb", "a\nb"},
		"blocks, empty line added":         {in(doubles, "div"), "a\n\nb", "a\n\n\nb"},
		"paragraphs, empty line added":     {in(doubles, "p"), "a\nb", "a\n\nb"},
	} {
		t.Run(name, func(t *testing.T) {
			registry, _ := parityRegistry(t)
			pages := a16PageServer(t)
			parityNavigate(t, registry, pages.serveAt(t, "/editor", strings.ReplaceAll(editorPage, "BUILD", row.build)))
			res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#doc", "text": row.text})
			require.False(t, res.IsError, res.ForLLM)
			held := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "doc.innerHTML"})
			got := map[string]any{}
			require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &got))
			if row.shows == "" {
				require.NotContains(t, got, "shows", "the editor holds %s; got: %s", held.ForLLM, res.ForLLM)
			} else {
				require.Equal(t, row.shows, got["shows"], "the editor holds %s; got: %s", held.ForLLM, res.ForLLM)
			}
		})
	}
}

// Text that is already there keeps its empty lines too.
func TestTypeIntoEditor_AddsToTextWithAnEmptyLine(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/editor",
		`<div id="doc" contenteditable="true"><p>one</p><p><br></p><p>two</p></div>`))
	res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#doc", "text": " more\n\nend"})
	require.False(t, res.IsError, res.ForLLM)
	require.NotContains(t, decodeJSON(t, res.ForLLM), "shows", "got: %s", res.ForLLM)
}
