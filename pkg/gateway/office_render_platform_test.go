// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// Oracle: #2054 Windows C, brief-wc-testauthor.md, Design and test item 1.
// Only the exact runtime.GOOS value "windows" disables agent page pictures.
func TestOfficeRendererPlatform_RejectsOnlyLowercaseWindows(t *testing.T) {
	cases := []struct {
		name string
		goos string
		want bool
	}{
		{name: "windows", goos: "windows", want: false},
		{name: "linux", goos: "linux", want: true},
		{name: "darwin", goos: "darwin", want: true},
		// An input string, not an added supported build platform.
		{name: "freebsd", goos: "freebsd", want: true},
		{name: "empty", goos: "", want: true},
		{name: "unknown", goos: "unknown-os", want: true},
		// "Windows" is not runtime.GOOS: choose the brief's recommended
		// exact lowercase match rather than case-insensitive rejection.
		{name: "capitalised_Windows", goos: "Windows", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := officeRendererSupported(tc.goos); got != tc.want {
				t.Errorf("officeRendererSupported(%q) = %t; want %t (#2054 Windows C)", tc.goos, got, tc.want)
			}
		})
	}
}

// Oracle: #2054 Windows C, Design and test item 2. Call the real stand-in;
// a panic on a nil Data/Select or empty input fails the test without recovery.
func TestOfficeRendererPlatform_WindowsStandInExplainsTextOnly(t *testing.T) {
	cases := []struct {
		name string
		req  preview.OfficeRenderRequest
	}{
		{name: "zero_value_request", req: preview.OfficeRenderRequest{}},
		{name: "empty_input", req: preview.OfficeRenderRequest{
			Name: "empty.docx", Ext: ".docx", Data: []byte{},
		}},
		{name: "real_docx_input", req: preview.OfficeRenderRequest{
			Name: "windows.docx", Ext: ".docx", Data: officePdfData(t, "Windows text stays readable."),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := (windowsOfficeRenderer{}).RenderOffice(context.Background(), tc.req)
			if out != nil && len(out.Pages) != 0 {
				t.Errorf("Windows stand-in returned %d page pictures; want none", len(out.Pages))
			}
			var missing *preview.BrowserMissingError
			if !errors.As(err, &missing) || missing == nil {
				t.Fatalf("Windows stand-in error = %T (%v); want *preview.BrowserMissingError", err, err)
			}
			assertWindowsOfficeUnavailableSentence(t, missing.Detail)
			assertWindowsOfficeUnavailableSentence(t, err.Error())
		})
	}
}

// Oracle: #2054 Windows C, Design and test item 3. No mocked service or
// renderer: a real OOXML fixture goes through real admission and Preview.
func TestOfficeRendererPlatform_WindowsPreviewKeepsDOCXText(t *testing.T) {
	home := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find executable for the real preview service: %v", err)
	}
	svc, err := preview.New(preview.Config{
		Home: home, Self: self,
		Resolver: &component.Resolver{Home: home, Executable: self},
	})
	if err != nil {
		t.Fatalf("create the real preview service: %v", err)
	}

	// Do not run in parallel: the renderer is process-global. The lead
	// explicitly permits restoring the uninstalled state with nil cleanup.
	renderer := windowsOfficeRenderer{}
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })
	preview.SetOfficeRenderer(renderer)

	const paragraph = "Windows text-only preview preserves this DOCX paragraph."
	data := officePdfData(t, paragraph)
	ctx := context.Background()
	adm, err := svc.Admit(ctx, true)
	if err != nil {
		t.Fatalf("admit the real Office preview: %v", err)
	}
	defer adm.Release()
	result, err := svc.Preview(ctx, adm, preview.Request{
		Name: "windows.docx", Ext: ".docx", Data: data, Default: true,
	})
	if err != nil {
		t.Fatalf("preview must return readable text, not an error: %v", err)
	}
	if result == nil {
		t.Fatal("preview returned a nil result; want text-only DOCX content")
	}
	if len(result.Pages) != 0 {
		t.Errorf("Windows preview returned %d page pictures; want none", len(result.Pages))
	}
	if len(result.PDF) != 0 {
		t.Errorf("Windows preview returned %d PDF bytes; want text only", len(result.PDF))
	}
	if !result.OfficeText {
		t.Error("Windows preview did not mark the result as Office text")
	}
	if result.RenderReason != "platform_unsupported" {
		t.Errorf("Windows preview RenderReason = %q; want %q", result.RenderReason, "platform_unsupported")
	}
	assertWindowsOfficeUnavailableSentence(t, result.RenderDetail)
	if !strings.Contains(result.DocText, paragraph) {
		t.Errorf("Windows preview DocText = %q; want the fixture paragraph %q", result.DocText, paragraph)
	}
	if result.TextProblem != "" {
		t.Errorf("valid DOCX text extraction failed: %q", result.TextProblem)
	}

	// The detail must preserve the stand-in's actual error text, not replace
	// it with a generic no-browser sentence. This is a specification-derived
	// relationship, independently constrained by the wording assertions above.
	_, renderErr := renderer.RenderOffice(ctx, preview.OfficeRenderRequest{
		Name: "windows.docx", Ext: ".docx", Data: data,
	})
	var missing *preview.BrowserMissingError
	if !errors.As(renderErr, &missing) || missing == nil {
		t.Errorf("Windows stand-in error = %T (%v); want *preview.BrowserMissingError", renderErr, renderErr)
	} else if result.RenderDetail != renderErr.Error() {
		t.Errorf("preview RenderDetail = %q; want the stand-in error text %q", result.RenderDetail, renderErr.Error())
	}
}

// The brief specifies the sentence's meaning, not exact punctuation. These
// phrases independently require the platform, version, unavailable pictures and
// preserved text; none is derived from the implementation's observed output.
func assertWindowsOfficeUnavailableSentence(t *testing.T, detail string) {
	t.Helper()
	lower := strings.ToLower(detail)
	for _, phrase := range []string{"office page pictures", "not available", "windows", "this version", "text is shown"} {
		if !strings.Contains(lower, phrase) {
			t.Errorf("Windows Office detail %q must include %q (#2054 Windows C)", detail, phrase)
		}
	}
}

// TestOfficeRendererPlatform_BootChecksRuntimeOnce is only a source wiring
// guard, not proof of executable Windows branch behaviour. Existing precedent:
// channels_wiring_test.go::TestNoHalfWiredChannels and
// knowledge_boot_wiring_test.go::TestStartKnowledgeLifecycle_IsCalledUNCONDITIONALLYFromBoot.
// Oracle: #2054 Windows C, Design and test item 4. Parse the syntax tree rather
// than matching text, so a comment naming the function cannot satisfy the guard.
func TestOfficeRendererPlatform_BootChecksRuntimeOnce(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "gateway_boot.go", nil, 0)
	if err != nil {
		t.Fatalf("parse gateway_boot.go for the Windows C boot wiring: %v", err)
	}

	var boot *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "startDocumentPreview" {
			boot = fn
			break
		}
	}
	if boot == nil || boot.Body == nil {
		t.Fatal("startDocumentPreview must exist with a body for the Windows C wiring guard")
	}

	var calls, runtimeCalls int
	var supportCall *ast.CallExpr
	ast.Inspect(boot.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		name, ok := call.Fun.(*ast.Ident)
		if !ok || name.Name != "officeRendererSupported" {
			return true
		}
		calls++
		if len(call.Args) != 1 {
			return true
		}
		arg, ok := call.Args[0].(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := arg.X.(*ast.Ident)
		if ok && pkg.Name == "runtime" && arg.Sel.Name == "GOOS" {
			runtimeCalls++
			supportCall = call
		}
		return true
	})
	if calls != 1 || runtimeCalls != 1 {
		t.Fatalf("startDocumentPreview must call officeRendererSupported(runtime.GOOS) exactly once; got %d support calls, %d with runtime.GOOS (#2054 Windows C)", calls, runtimeCalls)
	}

	unwrapParens := func(expr ast.Expr) ast.Expr {
		for {
			paren, ok := expr.(*ast.ParenExpr)
			if !ok {
				return expr
			}
			expr = paren.X
		}
	}

	// Bind the exact call node to the whole condition. Counting a call also
	// accepts discarded answers and conditions such as !supported || true.
	var windowsBranch *ast.BlockStmt
	ast.Inspect(boot.Body, func(node ast.Node) bool {
		stmt, ok := node.(*ast.IfStmt)
		if !ok {
			return true
		}
		condition := unwrapParens(stmt.Cond)
		if condition == supportCall {
			// With the positive support check, Windows selects the else block.
			if branch, ok := stmt.Else.(*ast.BlockStmt); ok {
				windowsBranch = branch
			}
		} else if negated, ok := condition.(*ast.UnaryExpr); ok && negated.Op == token.NOT && unwrapParens(negated.X) == supportCall {
			windowsBranch = stmt.Body
		}
		return true
	})
	if windowsBranch == nil {
		t.Fatal("the platform call must be the whole if condition, optionally negated with !, and select a Windows branch; compound conditions and discarded results are not allowed (#2054 Windows C)")
	}

	rendererSetter := func(node ast.Node) *ast.CallExpr {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return nil
		}
		target, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || target.Sel.Name != "SetOfficeRenderer" {
			return nil
		}
		pkg, ok := target.X.(*ast.Ident)
		if !ok || pkg.Name != "preview" {
			return nil
		}
		return call
	}

	// Count across the entire function, including the other branch and code
	// after the if/else chain, so a second stand-in cannot replace the renderer.
	var standInInstalls []*ast.CallExpr
	ast.Inspect(boot.Body, func(node ast.Node) bool {
		install := rendererSetter(node)
		if install == nil || len(install.Args) != 1 {
			return true
		}
		argument := unwrapParens(install.Args[0])
		if address, ok := argument.(*ast.UnaryExpr); ok && address.Op == token.AND {
			argument = unwrapParens(address.X)
		}
		literal, ok := argument.(*ast.CompositeLit)
		if !ok || len(literal.Elts) != 0 {
			return true
		}
		typeName, ok := literal.Type.(*ast.Ident)
		if ok && typeName.Name == "windowsOfficeRenderer" {
			standInInstalls = append(standInInstalls, install)
		}
		return true
	})
	if len(standInInstalls) != 1 {
		t.Fatalf("startDocumentPreview must have exactly one preview.SetOfficeRenderer call with windowsOfficeRenderer{} or &windowsOfficeRenderer{}; got %d (#2054 Windows C)", len(standInInstalls))
	}

	// Inspect every setter, even nested ones. The sole direct stand-in install
	// must also be the last renderer-touching statement; logging may follow it.
	var windowsSetters int
	ast.Inspect(windowsBranch, func(node ast.Node) bool {
		if rendererSetter(node) != nil {
			windowsSetters++
		}
		return true
	})
	if windowsSetters != 1 {
		t.Fatalf("the Windows branch must contain exactly one preview.SetOfficeRenderer call and no renderer override; got %d (#2054 Windows C)", windowsSetters)
	}
	var installsStandIn bool
	for _, statement := range windowsBranch.List {
		if stmt, ok := statement.(*ast.ExprStmt); ok && unwrapParens(stmt.X) == standInInstalls[0] {
			installsStandIn = true
		}
	}
	if !installsStandIn {
		t.Fatal("the branch selected for Windows must directly call preview.SetOfficeRenderer with the sole windowsOfficeRenderer{} or &windowsOfficeRenderer{} literal (#2054 Windows C)")
	}
}
