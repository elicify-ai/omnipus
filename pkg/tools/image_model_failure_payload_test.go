package tools

import (
	"encoding/json"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/stretchr/testify/require"
)

// T-34: enumerate actual FailureKind declarations, not the producer's
// lookup table. Check constants (including inferred types and aliases) without
// loading unrelated runtime code or starting a second Go build.
func imageModelDeclaredFailureKinds(t *testing.T) map[string]images.FailureKind {
	t.Helper()
	dir := filepath.Join("..", "providers", "images")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	fset := token.NewFileSet()
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, parseErr := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr)
		if source.Name.Name != "images" {
			continue
		}
		var decls []ast.Decl
		usedImports := make(map[string]bool)
		for _, decl := range source.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			switch group.Tok {
			case token.CONST:
				decls = append(decls, group)
				ast.Inspect(group, func(n ast.Node) bool {
					if selector, isSelector := n.(*ast.SelectorExpr); isSelector {
						if name, isName := selector.X.(*ast.Ident); isName {
							usedImports[name.Name] = true
						}
					}
					return true
				})
			case token.TYPE:
				for _, spec := range group.Specs {
					typ, isType := spec.(*ast.TypeSpec)
					if !isType {
						continue
					}
					// Only local names or built-ins can define these constant types.
					if _, named := typ.Type.(*ast.Ident); named {
						decls = append(decls, &ast.GenDecl{Tok: token.TYPE, Specs: []ast.Spec{typ}})
					}
				}
			}
		}
		for _, spec := range source.Imports {
			alias := filepath.Base(strings.Trim(spec.Path.Value, `"`))
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			if usedImports[alias] {
				decls = append([]ast.Decl{&ast.GenDecl{Tok: token.IMPORT, Specs: []ast.Spec{spec}}}, decls...)
			}
		}
		source.Decls = decls
		files = append(files, source)
	}
	cfg := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := cfg.Check("images", fset, files, nil)
	require.NoError(t, err, "type-check the provider constant declarations")
	kind := pkg.Scope().Lookup("FailureKind")
	require.NotNil(t, kind)
	out := make(map[string]images.FailureKind)
	for _, name := range pkg.Scope().Names() {
		c, ok := pkg.Scope().Lookup(name).(*types.Const)
		if ok && types.Identical(c.Type(), kind.Type()) {
			require.Equal(t, constant.String, c.Val().Kind(), name)
			out[name] = images.FailureKind(constant.StringVal(c.Val()))
		}
	}
	return out
}

func TestLaneB22310ImageModelPayloadCoversEveryProviderFailureKind(t *testing.T) {
	kinds := imageModelDeclaredFailureKinds(t)
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			// The runtime fallback is a valid other payload, not proof of an
			// explicit mapping. Every declared kind must have its own entry.
			_, mapped := imageFailedKinds[kind]
			require.True(t, mapped, "provider failure kind %q has no explicit image failure mapping", kind)
			const reason, message = "No picture was made.", "Do not retry without asking."
			payload, err := ImageFailedPayload(kind, reason, message)
			require.NoError(t, err)
			var got generated.ImageFailed
			require.NoError(t, json.Unmarshal(payload, &got))
			require.Equal(t, generated.ImageFailed{Error: "image_failed", Kind: string(kind), Reason: reason, Message: message, Tool: "create_image"}, got)
		})
	}
	// The wire contract has seven kinds, with one definition and mapping each.
	require.Len(t, kinds, 7)
	require.Len(t, imageFailedKinds, 7)
}

func TestLaneB22310ImageModelPayloadShortensReasonBeforeMessage(t *testing.T) {
	const message = "The picture may already be charged; do not retry."
	reason := strings.Repeat(`A picture & <tag> "escaped" \\`, 400)
	payload, err := ImageFailedPayload(images.KindNoCredit, reason, message)
	require.NoError(t, err)
	require.LessOrEqual(t, utf8.RuneCount(payload), 2000, "T-34 downstream wire budget")
	var got generated.ImageFailed
	require.NoError(t, json.Unmarshal(payload, &got))
	require.Equal(t, "image_failed", got.Error)
	require.Equal(t, "create_image", got.Tool)
	require.Equal(t, "no_credit", got.Kind)
	require.Equal(t, message, got.Message)
	assertImageFailureShortenedText(t, reason, got.Reason)
}

// The T-34 budget rule does not prescribe which end to keep. Check all
// retained text, not just an arbitrary prefix, and allow a truncation mark.
func assertImageFailureShortenedText(t *testing.T, original, shortened string) {
	t.Helper()
	require.Less(t, utf8.RuneCountInString(shortened), utf8.RuneCountInString(original))
	retained := strings.Trim(shortened, "…")
	require.NotEmpty(t, retained, "shortening must preserve some of the original text")
	require.Contains(t, original, retained, "all retained text must come from the original")
}

func TestLaneB22310ImageModelPayloadAlsoShortensMessageWhenItAloneExceedsTheBudget(t *testing.T) {
	reason := strings.Repeat("The account could not make this picture. ", 80)
	message := strings.Repeat("Ask the person to check this connection before trying again. ", 90)
	payload, err := ImageFailedPayload(images.KindNoCredit, reason, message)
	require.NoError(t, err)
	require.LessOrEqual(t, utf8.RuneCount(payload), 2000, "T-34 downstream wire budget")
	var got generated.ImageFailed
	require.NoError(t, json.Unmarshal(payload, &got))
	require.Equal(t, "image_failed", got.Error)
	require.Equal(t, "create_image", got.Tool)
	require.Equal(t, "no_credit", got.Kind)
	require.NotEmpty(t, got.Reason, "the contract requires a nonempty reason even at budget")
	require.Less(t, utf8.RuneCountInString(got.Reason), utf8.RuneCountInString(reason))
	assertImageFailureShortenedText(t, message, got.Message)
}
