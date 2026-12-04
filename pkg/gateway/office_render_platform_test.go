// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestOfficeRendererPlatform_ImplementationRequired makes the missing Windows C
// implementation loud, as the qa-lead RED rules require. These are blocking
// markers, NOT behavioural tests. The same test author must replace them with
// real assertions once the lead resolves the brief's conflicting request for an
// undefined-symbol compile failure. Do not delete, skip or turn them green by
// only checking that the production file exists.
//
// Oracle: #2054 Windows C, brief-wc-testauthor.md, Design and Tests 1-3.
func TestOfficeRendererPlatform_ImplementationRequired(t *testing.T) {
	t.Run("support_matrix", func(t *testing.T) {
		// Pending table: windows=false; linux/darwin/freebsd/empty/unknown=true.
		// "Windows" is not runtime.GOOS: the agreed test choice is an exact
		// lowercase match, so the capitalised input must return true.
		t.Fatal("BLOCKED: officeRendererSupported not implemented — required by #2054 Windows C design and test item 1")
	})
	t.Run("windows_stand_in", func(t *testing.T) {
		// Assumed future type: windowsOfficeRenderer, with RenderOffice (the
		// real preview.OfficeRenderer method). Nil/empty input must not panic;
		// no pictures, and *preview.BrowserMissingError must explain Windows,
		// this version's picture unavailability, and text being shown.
		t.Fatal("BLOCKED: Windows OfficeRenderer stand-in not implemented — required by #2054 Windows C design and test item 2")
	})
	t.Run("text_only_docx_preview", func(t *testing.T) {
		// Reuse officePdfData for the real OOXML fixture. The real preview
		// service must keep its text with browser_missing and the Windows
		// sentence, without pictures. A previous-renderer restoration seam
		// is also unresolved: SetOfficeRenderer has no return value and
		// currentOfficeRenderer is private to package preview.
		t.Fatal("BLOCKED: Windows stand-in and an agreed previous-renderer restoration seam not implemented — required by #2054 Windows C test item 3")
	})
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
		}
		return true
	})
	if calls != 1 || runtimeCalls != 1 {
		t.Fatalf("startDocumentPreview must call officeRendererSupported(runtime.GOOS) exactly once; got %d support calls, %d with runtime.GOOS (#2054 Windows C)", calls, runtimeCalls)
	}
}
