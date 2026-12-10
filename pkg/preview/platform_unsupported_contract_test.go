// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

// RED tests - Stage 3 review item 1 (lane XT1), Chief Architect ruling
// decisions/2026-12-06-ca-2054-stage3-map-and-spec-check.md lines 133-137:
// MediaPreview.unavailable_reason gains one value, platform_unsupported, for
// "Office page pictures are not drawn on this operating system in this version
// (Windows, #2054 Windows C); the model received text only (no Retry)".
// Contract-first, same shape as browser_missing (browser_missing_contract_test.go).
//
// RED expectation (head d15181cf5): the value exists nowhere, so every
// assertion below fails. browser_missing must stay in every copy (Linux and
// macOS keep the true "no browser" cause), which the first test also pins.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// platformUnsupportedReason is the literal from the CA ruling, pinned as a
// string so this file compiles before the Go constant exists.
const platformUnsupportedReason = "platform_unsupported"

func TestPlatformUnsupported_ValueInEveryUnavailableReasonCopy(t *testing.T) {
	root := repoRootFromPreview(t)
	copies := []struct {
		name string
		path string
	}{
		{"contracts/components/schemas/MediaPreview.yaml", filepath.Join(root, "contracts", "components", "schemas", "MediaPreview.yaml")},
		{"contracts/asyncapi.yaml (inline copy)", filepath.Join(root, "contracts", "asyncapi.yaml")},
		{"pkg/gateway/inboundschemas/MediaPreview.yaml", filepath.Join(root, "pkg", "gateway", "inboundschemas", "MediaPreview.yaml")},
	}
	for _, tc := range copies {
		t.Run(tc.name, func(t *testing.T) {
			values := contractEnum(t, tc.path)
			for _, keep := range append(append([]string{}, existingReasonValues...), browserMissingReason) {
				requireContains(t, values, keep, "existing reason "+keep+" must stay; one value is added, none renamed")
			}
			requireContains(t, values, platformUnsupportedReason,
				"CA ruling 23:50Z item 1 adds platform_unsupported to every unavailable_reason copy")
		})
	}
}

// The value must be described next to the other reasons, and the description
// must say what it means (operating system, text only, no Retry), not only
// list the name.
func TestPlatformUnsupported_SchemaDescribesTheValue(t *testing.T) {
	root := repoRootFromPreview(t)
	data, err := os.ReadFile(filepath.Join(root, "contracts", "components", "schemas", "MediaPreview.yaml"))
	requireFileExists(t, "contracts/components/schemas/MediaPreview.yaml", err)
	m := regexp.MustCompile(`(?s)unavailable_reason:.*`).FindSubmatch(data)
	if m == nil {
		t.Fatal("unavailable_reason block not found in MediaPreview.yaml (instrument check)")
	}
	block := string(m[0])
	idx := strings.Index(block, "platform_unsupported:")
	if idx < 0 {
		t.Fatal("the description does not carry a \"platform_unsupported:\" sentence (same shape as the browser_missing: sentence)")
	}
	// Folded YAML text wraps lines; compare with whitespace collapsed.
	sentence := strings.ToLower(strings.Join(strings.Fields(block[idx:]), " "))
	for _, phrase := range []string{"operating system", "text only", "no retry"} {
		if !strings.Contains(sentence, phrase) {
			t.Errorf("the platform_unsupported description must mention %q (CA ruling wording)", phrase)
		}
	}
}

// Generated artifacts are regenerated from the contract, never hand-edited:
// the SPA files carry the enum value, and the generated Go type (whose field
// comment is built from the asyncapi.yaml description) names it.
func TestPlatformUnsupported_GeneratedTypesCarryTheValue(t *testing.T) {
	root := repoRootFromPreview(t)
	generated := []string{
		filepath.Join(root, "pkg", "api", "generated", "asyncapi_types.gen.go"),
	}
	if _, err := os.Stat(filepath.Join(root, "src", "lib", "api", "generated")); err == nil {
		for _, f := range []string{"ws-schemas.ts", "_asyncapi-zod-schemas.generated.ts", "asyncapi-types.ts", "schemas.ts"} {
			generated = append(generated, filepath.Join(root, "src", "lib", "api", "generated", f))
		}
	}
	for _, path := range generated {
		data, err := os.ReadFile(path)
		requireFileExists(t, path, err)
		if !strings.Contains(string(data), platformUnsupportedReason) {
			t.Errorf("%s does not carry %q: regenerate the contracts after the schema change (never hand-edit)", filepath.Base(path), platformUnsupportedReason)
		}
	}
}

// The Go consumer constant sits next to ReasonBrowserMissing (office_chrome.go)
// so the Windows renderer's record carries exactly the contract value.
func TestPlatformUnsupported_GoReasonConstantExists(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	re := regexp.MustCompile(`= "platform_unsupported"`)
	entries, err := os.ReadDir(wd)
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(wd, e.Name()))
		if readErr != nil {
			t.Fatalf("read %s: %v", e.Name(), readErr)
		}
		if re.Match(data) {
			return
		}
	}
	t.Fatal("no non-test Go file in pkg/preview declares the reason value \"platform_unsupported\" (add it next to ReasonBrowserMissing)")
}
