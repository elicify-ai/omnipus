package preview

// AD-4 shape 1, founder Q1 A (2026-12-05): Office's Chrome start must use
// the same writer exclusion as the child renderer, from one shared start
// check, not a second implementation. The runtime rows are in the external
// Linux test file so they can install browser.NewOfficeRenderer without an
// import cycle. These helpers expose assertions/restoration only to tests;
// they are not production stubs and replace no code under test.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func AD4InstallOfficeRendererForTest(t *testing.T, r OfficeRenderer) {
	t.Helper()
	previous := currentOfficeRenderer()
	SetOfficeRenderer(r)
	t.Cleanup(func() { SetOfficeRenderer(previous) })
}

func AD4AssertChromeWriterRefusal(t *testing.T, err error, grant string) {
	t.Helper()
	var refused *failure
	require.ErrorAs(t, err, &refused, "AD-4 shape 1: a writer must cause the existing preview refusal, not a text-only success or spawn error")
	require.Equal(t, failDocument, refused.Kind, "AD-4: the refusal has the same document-failure kind as the child-program writer exclusion")
	// Shape 1 preserves the refusal's meaning, not a new Chrome-specific
	// sentence. Pin the cause, overlapping authority and recovery instruction.
	require.Contains(t, refused.Message, "agent can write")
	require.Contains(t, refused.Message, grant)
	require.Contains(t, refused.Message, "disabled until that access is removed")
}

const ad4Module = "github.com/elicify-ai/omnipus/"

type ad4StartSource struct {
	calls  []string
	checks int
}

type ad4StartGraph map[string]*ad4StartSource

// This is a STRUCTURAL assertion, not a claim of runtime dominance or a
// complete Go call graph. It follows named calls and assigned function
// values in the preview/browser start packages. An unresolved method is
// conservatively linked by its name; branches, loops, build constraints and
// interface dispatch are not evaluated. Runtime rows independently prove
// refusal before any executable invocation and the allowed render path.
// A future move outside these packages needs test-author reconciliation.
func TestOfficeChromeProgramCheck_UsesOneSharedStartCheck(t *testing.T) {
	graph := ad4StartGraph{}
	for _, dir := range []string{
		".", "component", "launcher",
		filepath.Join("..", "tools", "browser"),
		filepath.Join("..", "tools", "browser", "cdppipe"),
	} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		packagePath := ad4Module + filepath.ToSlash(filepath.Clean(filepath.Join("pkg", "preview", dir)))
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			require.NoError(t, parseErr)
			ad4AddStartSource(t, graph, packagePath, file)
		}
	}
	// CA D2 (2026-12-05): the child check may remain upstream of run.
	// Compare its existing pre-start path with Chrome, without prescribing
	// relocation; runtime rows, not this graph, establish before-start order.
	child := ad4Module + "pkg/preview:Service.rendererComponent"
	chrome := ad4Module + "pkg/tools/browser:OfficeRenderer.RenderOffice"
	require.Contains(t, graph, child, "instrument: the existing child-renderer pre-start check entry must be found")
	require.Contains(t, graph, chrome, "instrument: the production Office Chrome entry must be found")
	require.Contains(t, graph, ad4Module+"pkg/preview/component:FirstOverlap", "instrument: the existing writer predicate must be found")
	childChecks := graph.reachableChecks(child, map[string]bool{})
	chromeChecks := graph.reachableChecks(chrome, map[string]bool{})
	require.NotEmpty(t, childChecks, "instrument: the existing child-renderer path must reach a writer predicate")
	if len(chromeChecks) == 0 {
		t.Fatal("BLOCKED: Office Chrome does not reach the existing child-renderer writer exclusion — required by #2054 AD-4 shape 1 (founder Q1 A, CA D2)")
	}
	require.Equal(t, childChecks, chromeChecks, "AD-4 shape 1: Chrome and the child renderer must reach the SAME exclusion helper, not copied checks")
	require.Len(t, childChecks, 1, "AD-4 shape 1: exactly one shared function owns the start-time writer predicate")
	for helper, calls := range childChecks {
		require.Equal(t, 1, calls, "AD-4: %s must call the writer predicate once", helper)
		// Count at the shared function, not across the whole Office call:
		// the version probe and pipe launch are separate executable starts.
		require.Equal(t, 1, graph.checkPaths(helper, map[string]bool{}), "AD-4: the shared check function has one syntactic exclusion call, including its callees")
	}
}

func ad4AddStartSource(t *testing.T, graph ad4StartGraph, packagePath string, file *ast.File) {
	t.Helper()
	imports := map[string]string{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		require.NoError(t, err)
		name := filepath.Base(path)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		imports[name] = path
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		if fn.Recv != nil {
			receiver := fn.Recv.List[0].Type
			if pointer, ok := receiver.(*ast.StarExpr); ok {
				receiver = pointer.X
			}
			if receiverName, ok := receiver.(*ast.Ident); ok {
				name = receiverName.Name + "." + name
			}
		}
		key := packagePath + ":" + name
		if graph[key] == nil {
			graph[key] = &ad4StartSource{}
		}
		source := graph[key]
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				switch callee := n.Fun.(type) {
				case *ast.Ident:
					if callee.Name == "FirstOverlap" && packagePath == ad4Module+"pkg/preview/component" {
						source.checks++
					} else {
						source.calls = append(source.calls, packagePath+":"+callee.Name)
					}
				case *ast.SelectorExpr:
					if alias, named := callee.X.(*ast.Ident); named && imports[alias.Name] != "" {
						if imports[alias.Name] == ad4Module+"pkg/preview/component" && callee.Sel.Name == "FirstOverlap" {
							source.checks++
						} else {
							source.calls = append(source.calls, imports[alias.Name]+":"+callee.Sel.Name)
						}
					} else {
						// A method's receiver type is not inferred by this guard.
						source.calls = append(source.calls, ":"+callee.Sel.Name)
					}
				}
			case *ast.AssignStmt:
				for _, rhs := range n.Rhs {
					if name, named := rhs.(*ast.Ident); named {
						// RenderOffice selects launchManagedPipe through a local
						// function value; retain that explicit source reference.
						source.calls = append(source.calls, packagePath+":"+name.Name)
					}
				}
			}
			return true
		})
	}
}

func (g ad4StartGraph) targets(call string) []string {
	if !strings.HasPrefix(call, ":") {
		return []string{call}
	}
	var targets []string
	name := strings.TrimPrefix(call, ":")
	for key := range g {
		if strings.HasSuffix(key, ":"+name) || strings.HasSuffix(key, "."+name) {
			targets = append(targets, key)
		}
	}
	return targets
}

func (g ad4StartGraph) reachableChecks(key string, seen map[string]bool) map[string]int {
	found := map[string]int{}
	if seen[key] || g[key] == nil {
		return found
	}
	seen[key] = true
	source := g[key]
	if source.checks != 0 {
		found[key] = source.checks
	}
	for _, call := range source.calls {
		for _, target := range g.targets(call) {
			for helper, count := range g.reachableChecks(target, seen) {
				found[helper] = count
			}
		}
	}
	return found
}

func (g ad4StartGraph) checkPaths(key string, stack map[string]bool) int {
	if stack[key] || g[key] == nil {
		return 0
	}
	source := g[key]
	stack[key] = true
	defer func() { stack[key] = false }()
	count := source.checks
	for _, call := range source.calls {
		for _, target := range g.targets(call) {
			count += g.checkPaths(target, stack)
		}
	}
	return count
}

func TestOfficeChromeProgramCheck_SourceInstrumentDistinguishesZeroOneAndTwoCalls(t *testing.T) {
	// The guard must see an absent check and duplicate calls; mentioning the
	// predicate in a comment must not manufacture a passing source assertion.
	file, err := parser.ParseFile(token.NewFileSet(), "instrument.go", `package component
func absent() { /* FirstOverlap(root, roots) */ }
func single() { FirstOverlap(root, roots) }
func duplicate() { single(); single() }
func directDuplicate() { FirstOverlap(root, roots); FirstOverlap(root, roots) }
func nestedDuplicate() { FirstOverlap(root, roots); single() }
func indirect() { start := single; start() }
type starter struct{}
func (starter) start() { single() }
func method() { s := starter{}; s.start() }
`, parser.SkipObjectResolution)
	require.NoError(t, err)
	graph := ad4StartGraph{}
	pkg := ad4Module + "pkg/preview/component"
	ad4AddStartSource(t, graph, pkg, file)
	for name, want := range map[string]int{
		"absent": 0, "single": 1, "duplicate": 2, "directDuplicate": 2,
		"nestedDuplicate": 2, "indirect": 1, "method": 1,
	} {
		require.Equal(t, want, graph.checkPaths(pkg+":"+name, map[string]bool{}), "source instrument: %s", name)
	}
	require.Equal(t, map[string]int{pkg + ":single": 1}, graph.reachableChecks(pkg+":method", map[string]bool{}))
	require.Empty(t, graph.reachableChecks(pkg+":absent", map[string]bool{}))
}
