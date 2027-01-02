// list_tabs_state_test.go — ADR-075 D1 tests 8, 9 and 11.
//
// The subject is one sentence: browser_list_tabs must stop conflating things
// that are not the same. It conflated two of them.
//
//   - WHAT is there. "No browser here at all" and "a browser with nothing
//     open" came back as the identical `nil, 0, nil`, so the model was told
//     "no tabs" in a case where the truthful answer was "I cannot see a
//     browser here" (FR-013).
//   - WHOSE they are. A browser holds one tab set per chat session plus the
//     operator's own; reporting one of them as "the tabs" is the ownership
//     confusion ADR-075 §1.1 records (FR-080).
//
// And one thing that is NOT a state: a policy-denied agent. ADR D1.12
// withdrew the "denied" member as unreachable — the tool never reaches that
// agent at all, and test 11 asserts that ABSENCE rather than a message.

package browser

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// declaredTabStateValues parses pkg/tools/browser's own source for every
// constant declared with type TabState and returns their string values.
//
// Source, not a hand-copied list: a hand-copied list would go stale the day
// someone adds a fourth member, which is precisely the day this assertion
// needs to fire.
func declaredTabStateValues(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, perr := parser.ParseFile(fset, filepath.Join(".", e.Name()), nil, parser.SkipObjectResolution)
		require.NoError(t, perr, e.Name())
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			var currentType string
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				if id, ok := vs.Type.(*ast.Ident); ok {
					currentType = id.Name
				}
				if currentType != "TabState" {
					continue
				}
				for _, v := range vs.Values {
					lit, ok := v.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					unq, uerr := strconv.Unquote(lit.Value)
					require.NoError(t, uerr)
					out = append(out, unq)
				}
			}
		}
	}
	require.NotEmpty(t, out, "no TabState constants found — the parse, not the code, is broken")
	return out
}

// --- test 9 (FR-015 + FR-034, corrected to the spec's own answers) ---------

// interimSharedBrowserLiteral is the RETIRED interim claim. Its last home was
// tool_type.go's `clear` parameter description of browser_list_tabs, and
// FR-036's tool table (row 14) removes that parameter outright — list_tabs
// takes NO parameters — so the claim has no site left to live on. It must
// appear in no product source.
const interimSharedBrowserLiteral = "the browser this workspace's agents share"

// thirdGroupLiteral is FR-017's wording for the extra-tab ability, as the
// descriptions must carry it (FR-036: the tool search reads only names and
// descriptions, so an ability's words must stand there): extra tabs stay
// listed as a third group until the turn ends.
const thirdGroupLiteral = "Extra tabs are listed as a third group in browser_list_tabs until the turn ends"

// The stage-P isolation sentence ("Each workspace has its own browser…") is
// retired with the final texts: this spec mandates no such sentence, and the
// descriptions it lived in were rewritten. What must stay true is the MECHANISM
// (pool.go, FR-037 — one Chrome process and one --user-data-dir per workspace,
// where before one Chrome served every workspace and the sentence would have
// been false, the exact defect ADR-075 §1.1 records, MAJ-107) and the absence
// of any shared-claim wording — asserted below.

// TestToolDescriptions_NoFalseSharedClaim — stage P form.
//
// The assertion that matters is the LAST one, and it is what stops this test
// from becoming decoration: the per-workspace wording is only permitted because
// pool.go exists. If the pool were deleted or reverted, the per-workspace tab
// sets the descriptions still name would be words over nothing, and every
// other assertion here would still pass.
func TestToolDescriptions_NoFalseSharedClaim(t *testing.T) {
	sources := packageGoSources(t)

	for name, src := range sources {
		assert.NotContains(t, src, "shared browser session",
			"%s still claims \"shared browser session\" — one browser is no longer shared by every "+
				"agent in the install, and the phrase says nothing about who shares what", name)
		// FR-036 tool table, row 14: browser_list_tabs takes NO parameters, so
		// the retired interim claim — whose last home was that tool's `clear`
		// parameter description — has no site left anywhere.
		assert.NotContains(t, src, interimSharedBrowserLiteral,
			"%s still carries the retired interim claim %q; FR-036 (row 14) removed the "+
				"`clear` parameter it lived in", name, interimSharedBrowserLiteral)
	}

	// FR-017 no longer has a third group. Test every registered tool's
	// description and parameter descriptions, as exposed to the model.
	mgr := newTestManagerWithFakeTabs(t)
	t.Cleanup(mgr.Shutdown)
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, t.TempDir(), true))
	for _, name := range parityS036ToolNames {
		_, ok := registry.Get(name)
		require.True(t, ok, "the wording guard must cover %s", name)
	}
	for _, tool := range registry.GetAll() {
		params, err := json.Marshal(tool.Parameters())
		require.NoError(t, err)
		text := strings.ToLower(tool.Description() + "\n" + string(params))
		for _, retired := range []string{"third group", "third set", "hidden tab", "extra tabs of the agent", "agent's own extra tabs"} {
			assert.NotContains(t, text, retired, "%s still claims a retired tab group: %q", tool.Name(), retired)
		}
	}
	for name, src := range sources {
		assert.NotContains(t, src, thirdGroupLiteral, "%s still carries the exact retired third-group wording", name)
	}

	// THE WORDS MUST NOT OUTLIVE THE MECHANISM.
	//
	// The descriptions still name this chat's tabs and the person's tabs.
	// What makes the workspace isolation claim true is
	// the pool: one Chrome process and one --user-data-dir per BrowsingKey
	// (FR-037). Assert the mechanism is present, so that removing it without
	// removing the wording turns this red instead of shipping a guarantee the
	// build does not honour.
	pool, ok := sources["pool.go"]
	require.True(t, ok,
		"pool.go is gone, but the tool descriptions still promise each workspace its own browser — "+
			"that claim is only true while the pool exists (FR-037 + FR-034a are one commit)")
	assert.Contains(t, pool, "func (p *BrowserPool) ProfileDirFor(",
		"the per-workspace profile directory is what gives a workspace its own logins")
	assert.Contains(t, pool, "func (p *BrowserPool) Acquire(",
		"the per-key Chrome launch is what gives a workspace its own browser")
}

// packageGoSources reads every non-test .go file in this package.
func packageGoSources(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, rerr := os.ReadFile(e.Name())
		require.NoError(t, rerr)
		out[e.Name()] = string(b)
	}
	require.NotEmpty(t, out)
	return out
}

func containsToolNamed(defs []tools.Tool, name string) bool {
	for _, d := range defs {
		if d.Name() == name {
			return true
		}
	}
	return false
}
